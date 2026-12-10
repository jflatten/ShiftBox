package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
)

const (
	helperExchangePath  = "/api/v1/ssh/helper/exchange"
	helperDiscoveryPath = "/api/v1/ssh/workspaces"
	helperCallbackPath  = "/callback"
	helperPairTimeout   = 5 * time.Minute
	helperPollInterval  = 30 * time.Second
)

var (
	errMacRefreshRestricted = errors.New("controller policy currently restricts this helper")
	errMacGrantExpired      = errors.New("this Mac must pair again after seven days without contacting the controller")
	errMacGrantRevoked      = errors.New("the controller no longer authorizes this paired Mac")
	errMacExternalSignIn    = errors.New("sign in to the controller to continue using this paired Mac")
)

var errNoHelperCredential = errors.New("workspace helper credential is missing")

type helperSession struct {
	GrantExpired        bool      `json:"grantExpired,omitempty"`
	DeviceID            string    `json:"deviceId,omitempty"`
	RefreshToken        string    `json:"refreshToken,omitempty"`
	PendingRefreshToken string    `json:"pendingRefreshToken,omitempty"`
	Credential          string    `json:"credential"`
	ExpiresAt           time.Time `json:"expiresAt"`
	AccountID           string    `json:"accountId"`
	AccountLabel        string    `json:"accountLabel,omitempty"`
}

type helperCredentialStore interface {
	Load(origin string) (helperSession, error)
	Save(origin string, session helperSession) error
	Remove(origin string) error
}

func (s helperSession) validAt(now time.Time) bool {
	return !s.GrantExpired && helperOpaque(s.Credential) && s.AccountID != "" && len(s.AccountID) <= 128 &&
		strings.IndexFunc(s.AccountID, unicode.IsControl) == -1 && now.Before(s.ExpiresAt)
}

// runHelper keeps the one locally paired account's aliases synchronized. The
// controller separately checks every attempted SSH connection.
func runHelper(
	ctx context.Context,
	client *http.Client,
	paths sshConfigPaths,
	origin string,
	store helperCredentialStore,
	now func() time.Time,
	openBrowser func(context.Context, string) error,
	stderr io.Writer,
) error {
	session, err := store.Load(origin)
	if err != nil && !errors.Is(err, errNoHelperCredential) {
		clearErr := reconcileSSHConfig(paths, origin, "", nil)
		return errors.Join(err, clearErr)
	}
	for ctx.Err() == nil {
		started := now()
		err := syncHelperAliases(ctx, client, paths, origin, session, now)
		if errors.Is(err, errSSHSignInRequired) {
			if session.Credential != "" {
				if err := store.Remove(origin); err != nil {
					return err
				}
			}
			session, err = pairWithController(ctx, client, origin, now, openBrowser)
			if err != nil {
				return err
			}
			if err := store.Save(origin, session); err != nil {
				return err
			}
			continue
		}
		if err != nil && ctx.Err() == nil {
			fmt.Fprintln(stderr, "ShiftBox workspace discovery:", err)
		}
		delay := helperPollInterval
		if remaining := session.ExpiresAt.Sub(now()); remaining > 0 {
			delay = min(delay, remaining)
		} else if session.validAt(started) {
			// A slow request can finish just as the known session expires.
			continue
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	return ctx.Err()
}

func loadProxySession(store helperCredentialStore, origin, accountID string, now time.Time) (helperSession, error) {
	session, err := store.Load(origin)
	if errors.Is(err, errNoHelperCredential) {
		return helperSession{}, errSSHSignInRequired
	}
	if err != nil {
		return helperSession{}, err
	}
	if session.AccountID != accountID || !session.validAt(now) {
		return helperSession{}, errSSHSignInRequired
	}
	return session, nil
}

func pairWithController(
	ctx context.Context,
	client *http.Client,
	origin string,
	now func() time.Time,
	openBrowser func(context.Context, string) error,
) (helperSession, error) {
	origin, err := canonicalSSHOrigin(origin)
	if err != nil {
		return helperSession{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, helperPairTimeout)
	defer cancel()
	state, err := randomHelperSecret()
	if err != nil {
		return helperSession{}, err
	}
	verifier, err := randomHelperSecret()
	if err != nil {
		return helperSession{}, err
	}
	digest := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(digest[:])
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return helperSession{}, fmt.Errorf("listen for the local ShiftBox sign-in callback: %w", err)
	}
	defer listener.Close()
	host := listener.Addr().String()
	redirectURI := "http://" + host + helperCallbackPath
	codes := make(chan string, 1)
	server := &http.Server{
		Handler:           handleHelperCallback(ctx, host, state, codes),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      5 * time.Second,
		IdleTimeout:       10 * time.Second,
		MaxHeaderBytes:    8192,
	}
	done := make(chan struct{})
	var serveErr error
	go func() {
		defer close(done)
		serveErr = server.Serve(listener)
	}()
	defer func() {
		_ = server.Close()
		<-done
	}()
	deadline, _ := ctx.Deadline() // WithTimeout also respects a shorter caller deadline.
	approval := origin + "/account/helper/?" + url.Values{
		"state": {state}, "challenge": {challenge}, "redirectUri": {redirectURI},
		"pairingVersion": {"2"}, "expiresAt": {strconv.FormatInt(deadline.Unix(), 10)},
	}.Encode()
	if err := openBrowser(ctx, approval); err != nil {
		return helperSession{}, fmt.Errorf("open ShiftBox sign-in in the browser: %w", err)
	}
	select {
	case code := <-codes:
		if code == "" { // The browser returned a state-bound cancellation.
			return helperSession{}, context.Canceled
		}
		return exchangeHelperCode(ctx, client, origin, code, state, verifier, redirectURI, now)
	case <-done:
		return helperSession{}, fmt.Errorf("serve the local ShiftBox sign-in callback: %w", serveErr)
	case <-ctx.Done():
		return helperSession{}, fmt.Errorf("reopen ShiftBox Local Helper to restart browser sign-in: %w", ctx.Err())
	}
}

func handleHelperCallback(ctx context.Context, host, state string, codes chan<- string) http.Handler {
	var consumed atomic.Bool
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		query, err := url.ParseQuery(r.URL.RawQuery)
		code := query.Get("code")
		approved := len(query["code"]) == 1 && helperOpaque(code)
		denied := len(query["error"]) == 1 && query.Get("error") == "access_denied"
		if ctx.Err() != nil || r.Method != http.MethodGet || r.Host != host || r.URL.IsAbs() || r.URL.EscapedPath() != helperCallbackPath ||
			err != nil || len(query) != 2 || len(query["state"]) != 1 || (!approved && !denied) ||
			subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(state)) != 1 ||
			!consumed.CompareAndSwap(false, true) {
			http.Error(w, "Invalid local ShiftBox sign-in callback", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if denied {
			_, _ = io.WriteString(w, "Pairing canceled. You can close this tab.\n")
		} else {
			_, _ = io.WriteString(w, "Approval received. You can close this tab and return to ShiftBox Local Helper.\n")
		}
		_ = http.NewResponseController(w).Flush()
		codes <- code
	})
}

func exchangeHelperCode(
	ctx context.Context, client *http.Client, origin, code, state, verifier, redirectURI string, now func() time.Time,
) (helperSession, error) {
	body, err := json.Marshal(struct {
		Code        string `json:"code"`
		State       string `json:"state"`
		Verifier    string `json:"verifier"`
		RedirectURI string `json:"redirectUri"`
	}{Code: code, State: state, Verifier: verifier, RedirectURI: redirectURI})
	if err != nil {
		return helperSession{}, err
	}
	defer clear(body)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+helperExchangePath, bytes.NewReader(body))
	if err != nil {
		return helperSession{}, err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := helperHTTPClient(client).Do(request)
	if err != nil {
		return helperSession{}, fmt.Errorf("exchange ShiftBox helper approval: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return helperSession{}, fmt.Errorf("ShiftBox did not accept the pairing approval (HTTP %d); open the helper to try again", response.StatusCode)
	}
	var session helperSession
	if err := readHelperResponse(response.Body, &session, 8<<10); err != nil || !session.validAt(now()) {
		return helperSession{}, errors.New("ShiftBox returned an invalid helper session")
	}
	return session, nil
}

// stageHelperCandidate prepares a fresh slot, including when re-pairing to the
// same controller. The caller owns the slot until it commits or cancels.
func stageHelperCandidate(ctx context.Context, client *http.Client, origin string, session helperSession, store helperCredentialStore, now func() time.Time) (string, []sshAliasWorkspace, error) {
	items, err := discoverHelperAliases(ctx, client, origin, session, now)
	if err != nil {
		return "", nil, err
	}
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	id, err := randomHelperSecret()
	if err != nil {
		return "", nil, err
	}
	slot := "pairing/" + id
	if err := store.Save(slot, session); err != nil {
		return "", nil, err
	}
	return slot, items, nil
}

func syncHelperAliases(ctx context.Context, client *http.Client, paths sshConfigPaths, origin string, session helperSession, now func() time.Time) error {
	items, err := discoverHelperAliases(ctx, client, origin, session, now)
	if errors.Is(err, errSSHSignInRequired) {
		if clearErr := reconcileSSHConfig(paths, origin, "", nil); clearErr != nil {
			return fmt.Errorf("clear expired ShiftBox aliases: %w", clearErr)
		}
	}
	if err != nil {
		return err
	}
	return reconcileSSHConfig(paths, origin, session.AccountID, items)
}

// Discovery can also be performed for a proposed pairing without changing the
// live SSH block. Only the committed account's refresh publishes alias changes.
func discoverHelperAliases(ctx context.Context, client *http.Client, origin string, session helperSession, now func() time.Time) ([]sshAliasWorkspace, error) {
	origin, err := canonicalSSHOrigin(origin)
	if err != nil {
		return nil, err
	}
	if !session.validAt(now()) {
		return nil, errSSHSignInRequired
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+helperDiscoveryPath, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+session.Credential)
	response, err := helperHTTPClient(client).Do(request)
	if err != nil {
		if !session.validAt(now()) {
			return nil, errSSHSignInRequired
		}
		return nil, fmt.Errorf("list eligible workspaces: %w", err)
	}
	defer response.Body.Close()
	if !session.validAt(now()) {
		return nil, errSSHSignInRequired
	}
	switch response.StatusCode {
	case http.StatusUnauthorized:
		return nil, errSSHSignInRequired
	case http.StatusForbidden:
		if session.DeviceID != "" && helperProblemCode(response.Body) == "helper.sign_in_required" {
			return nil, errMacExternalSignIn
		}
		return nil, fmt.Errorf("ShiftBox could not list eligible workspaces (HTTP %d)", response.StatusCode)
	case http.StatusOK:
	default:
		return nil, fmt.Errorf("ShiftBox could not list eligible workspaces (HTTP %d)", response.StatusCode)
	}
	var discovery struct {
		Items         *[]sshAliasWorkspace `json:"items"`
		ClaudeEnabled bool                 `json:"claudeEnabled"`
	}
	if err := readHelperResponse(response.Body, &discovery, 1<<20); err != nil || discovery.Items == nil {
		return nil, errors.New("ShiftBox returned an invalid eligible workspace list")
	}
	if !session.validAt(now()) {
		return nil, errSSHSignInRequired
	}
	for i := range *discovery.Items {
		(*discovery.Items)[i].ClaudeOnLaunch = !discovery.ClaudeEnabled
	}
	return *discovery.Items, nil
}

func helperHTTPClient(client *http.Client) *http.Client {
	if client == nil {
		client = http.DefaultClient
	}
	return &http.Client{
		Transport: client.Transport,
		Timeout:   15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func helperProblemCode(body io.Reader) string {
	var problem struct {
		Code string `json:"code"`
	}
	if readHelperResponse(body, &problem, 8192) != nil {
		return ""
	}
	return problem.Code
}

func readHelperResponse(r io.Reader, value any, maxSize int64) error {
	data, err := io.ReadAll(io.LimitReader(r, maxSize+1))
	if err != nil {
		return err
	}
	defer clear(data)
	if int64(len(data)) > maxSize {
		return errors.New("workspace helper response exceeded its size limit")
	}
	return json.Unmarshal(data, value)
}

func randomHelperSecret() (string, error) {
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(secret[:]), nil
}

func helperOpaque(value string) bool {
	if len(value) != base64.RawURLEncoding.EncodedLen(32) {
		return false
	}
	var out [32]byte
	n, err := base64.RawURLEncoding.Strict().Decode(out[:], []byte(value))
	return err == nil && n == len(out)
}
