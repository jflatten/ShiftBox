package guest

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

const agentPayloadLimit = 16 << 10

// AgentIdentity is the guest's persisted client identity and controller trust.
type AgentIdentity struct {
	Certificate  tls.Certificate
	Roots        *x509.CertPool
	PollEndpoint string
}

type agentIdentityFile struct {
	CertificatePEM string `json:"certificatePem"`
	KeyPEM         []byte `json:"keyPem"`
	CAPEM          string `json:"caPem"`
	PollEndpoint   string `json:"pollEndpoint"`
}

// EnrollAgent exchanges a recovery seed for a certificate. The guest retains
// its pending private key so a retry can recover a lost issuance response.
func EnrollAgent(ctx context.Context, directory string, input io.Reader, protocol, release string, now time.Time) (AgentIdentity, error) {
	var seed EnrollmentSeed
	if err := decodeAgentJSON(input, &seed); err != nil || !seed.valid() {
		return AgentIdentity{}, ErrInvalidEnrollmentSeed
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		return AgentIdentity{}, err
	}
	keyPath := filepath.Join(directory, "pending-key.json")
	digest := sha256.Sum256([]byte(seed.Grant))
	keyPEM, key, err := agentEnrollmentKey(keyPath, hex.EncodeToString(digest[:]))
	if err != nil {
		return AgentIdentity{}, err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		return AgentIdentity{}, err
	}
	client, err := enrollmentClient(seed.CAPEM)
	if err != nil {
		return AgentIdentity{}, err
	}
	defer client.CloseIdleConnections()
	certificate, err := requestAgentCertificate(ctx, client, seed.Endpoint, seed.Grant, protocol, release, csr)
	if err != nil {
		return AgentIdentity{}, err
	}
	record := agentIdentityFile{CertificatePEM: certificate, KeyPEM: keyPEM, CAPEM: seed.CAPEM, PollEndpoint: seed.PollEndpoint}
	return persistAgentEnrollment(directory, keyPath, record, now)
}

func enrollmentClient(ca string) (*http.Client, error) {
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(ca)) {
		return nil, ErrInvalidEnrollmentSeed
	}
	client := &http.Client{
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots}},
		Timeout:       20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return client, nil
}

func requestAgentCertificate(ctx context.Context, client *http.Client, endpoint, grant, protocol, release string, csr []byte) (string, error) {
	input := map[string]string{"grant": grant, "protocolVersion": protocol, "guestRelease": release,
		"csrPem": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csr}))}
	var result struct {
		ProtocolVersion string `json:"protocolVersion"`
		CertificatePEM  string `json:"certificatePem"`
	}
	if err := postEnrollmentJSON(ctx, client, endpoint, input, &result); err != nil {
		return "", err
	}
	if result.ProtocolVersion != protocol {
		return "", errors.New("invalid guest enrollment response")
	}
	return result.CertificatePEM, nil
}

func postEnrollmentJSON(ctx context.Context, client *http.Client, endpoint string, input, result any) error {
	body, err := json.Marshal(input)
	if err != nil {
		return err
	}
	defer clear(body)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return ErrInvalidEnrollmentSeed
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("guest enrollment HTTPS exchange failed")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return ErrEnrollmentDenied
	}
	return decodeAgentJSON(response.Body, result)
}

func persistAgentEnrollment(directory, keyPath string, record agentIdentityFile, now time.Time) (AgentIdentity, error) {
	identity, err := record.identity(now)
	if err != nil {
		return AgentIdentity{}, err
	}
	if err := record.save(directory); err != nil {
		return AgentIdentity{}, err
	}
	if err := os.Remove(keyPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return AgentIdentity{}, err
	}
	return identity, nil
}

// LoadAgentIdentity reopens a valid enrolled identity without recovery media.
func LoadAgentIdentity(directory string, now time.Time) (AgentIdentity, error) {
	record, err := readAgentIdentity(directory)
	if err != nil {
		return AgentIdentity{}, err
	}
	return record.identity(now)
}

func readAgentIdentity(directory string) (agentIdentityFile, error) {
	var record agentIdentityFile
	file, err := os.Open(filepath.Join(directory, "identity.json"))
	if err != nil {
		return record, err
	}
	defer file.Close()
	err = decodeAgentJSON(file, &record)
	return record, err
}

func (r agentIdentityFile) save(directory string) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return writePrivateState(filepath.Join(directory, "identity.json"), data)
}

// RenewAgentIdentity proves possession of the live identity and a fresh key,
// then replaces the stored key and certificate together.
func RenewAgentIdentity(ctx context.Context, directory string, now time.Time) (AgentIdentity, error) {
	record, err := readAgentIdentity(directory)
	if err != nil {
		return AgentIdentity{}, err
	}
	current, err := record.identity(now)
	if err != nil {
		return AgentIdentity{}, err
	}
	old := current.Certificate.Leaf
	if len(old.URIs) != 1 || now.Before(guestRenewAfter(old)) || !now.Before(old.NotAfter) {
		return AgentIdentity{}, ErrGuestUnauthorized
	}
	keyPath := filepath.Join(directory, "pending-renewal-key.json")
	keyPEM, key, err := agentEnrollmentKey(keyPath, old.SerialNumber.Text(16))
	if err != nil {
		return AgentIdentity{}, err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		return AgentIdentity{}, err
	}
	body, err := json.Marshal(map[string]string{
		"csrPem": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csr})),
	})
	if err != nil {
		return AgentIdentity{}, err
	}
	endpoint, err := url.Parse(current.PollEndpoint)
	if err != nil {
		return AgentIdentity{}, err
	}
	endpoint.Path, endpoint.RawPath = RenewalPath, ""
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return AgentIdentity{}, err
	}
	request.Header.Set("Content-Type", "application/json")
	client := current.pollClient("")
	defer client.CloseIdleConnections()
	response, err := client.Do(request)
	if err != nil {
		return AgentIdentity{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return AgentIdentity{}, errors.New("controller did not accept guest certificate renewal")
	}
	var result struct {
		CertificatePEM string `json:"certificatePem"`
	}
	if err := decodeAgentJSON(response.Body, &result); err != nil {
		return AgentIdentity{}, err
	}
	record.CertificatePEM, record.KeyPEM = result.CertificatePEM, keyPEM
	next, err := record.identity(time.Now())
	if err != nil {
		return AgentIdentity{}, err
	}
	leaf := next.Certificate.Leaf
	if len(leaf.URIs) != 1 || leaf.URIs[0].String() != old.URIs[0].String() ||
		leaf.SerialNumber.Cmp(old.SerialNumber) == 0 || !leaf.NotAfter.After(old.NotAfter) {
		return AgentIdentity{}, errors.New("invalid replacement guest identity")
	}
	if err := record.save(directory); err != nil {
		return AgentIdentity{}, err
	}
	// Leaving the pending file is harmless after a successful save. The next
	// renewal's predecessor serial will select a new pending key.
	_ = os.Remove(keyPath)
	return next, nil
}

func (r agentIdentityFile) identity(now time.Time) (AgentIdentity, error) {
	if !validPollEndpoint(r.PollEndpoint) {
		return AgentIdentity{}, errors.New("invalid stored guest poll endpoint")
	}
	pair, err := tls.X509KeyPair([]byte(r.CertificatePEM), r.KeyPEM)
	if err != nil || pair.Leaf == nil {
		return AgentIdentity{}, errors.New("invalid guest identity pair")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(r.CAPEM)) {
		return AgentIdentity{}, ErrInvalidEnrollmentSeed
	}
	if _, err := pair.Leaf.Verify(x509.VerifyOptions{Roots: roots, CurrentTime: now,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return AgentIdentity{}, errors.New("guest identity validation failed")
	}
	return AgentIdentity{Certificate: pair, Roots: roots, PollEndpoint: r.PollEndpoint}, nil
}

func agentEnrollmentKey(path, grantDigest string) ([]byte, *ecdsa.PrivateKey, error) {
	var pending struct {
		GrantDigest string `json:"grantDigest"`
		KeyPEM      []byte `json:"keyPem"`
	}
	file, err := os.Open(path)
	if err == nil {
		err = errors.Join(decodeAgentJSON(file, &pending), file.Close())
		if err != nil {
			return nil, nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	if pending.GrantDigest != grantDigest {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, nil, err
		}
		der, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			return nil, nil, err
		}
		data := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})
		pending.GrantDigest, pending.KeyPEM = grantDigest, data
		wire, err := json.Marshal(pending)
		if err != nil {
			return nil, nil, err
		}
		if err := writePrivateState(path, wire); err != nil {
			return nil, nil, err
		}
		return data, key, nil
	}
	block, _ := pem.Decode(pending.KeyPEM)
	if block == nil || block.Type != "EC PRIVATE KEY" {
		return nil, nil, errors.New("invalid pending guest key")
	}
	key, err := x509.ParseECPrivateKey(block.Bytes)
	if err != nil || key.Curve != elliptic.P256() {
		return nil, nil, errors.New("invalid pending guest key")
	}
	return pending.KeyPEM, key, nil
}

func decodeAgentJSON(input io.Reader, value any) error {
	return decodeAgentJSONLimit(input, value, agentPayloadLimit)
}

func decodeAgentJSONLimit(input io.Reader, value any, limit int64) error {
	raw, err := io.ReadAll(io.LimitReader(input, limit+1))
	if err != nil || int64(len(raw)) > limit {
		return errors.New("invalid guest payload")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil || decoder.Decode(new(any)) != io.EOF {
		return errors.New("invalid guest payload")
	}
	return nil
}

func writePrivateState(path string, data []byte) error {
	return replacePrivateState(path, func(file io.Writer) error {
		_, err := file.Write(data)
		return err
	})
}

func replacePrivateState(path string, write func(io.Writer) error) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".guest-state-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = write(file)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	directory, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}
