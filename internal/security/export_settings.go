package security

import (
	"context"
	"crypto/rand"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/cryptostore"
)

var ErrExport = errors.New("invalid export configuration")

type Exporter struct {
	BitbucketToken       func(context.Context, string, string) (string, error)
	BitbucketConfigured  func(context.Context, *sql.Tx) (bool, error)
	GitHubToken          func(context.Context, string) (string, error)
	db                   *sql.DB
	cipher               *cryptostore.Store
	installation, origin string
	now                  func() time.Time
	key                  [32]byte
	mu                   sync.Mutex
	DialContext          func(context.Context, string, string) (net.Conn, error)
	Roots                *x509.CertPool
	Timeout              time.Duration
}

func NewExporter(db *sql.DB, cipher *cryptostore.Store, installation, origin string, now func() time.Time) *Exporter {
	e := &Exporter{db: db, cipher: cipher, installation: installation, origin: origin, now: now, Timeout: 10 * time.Second}
	rand.Read(e.key[:])
	return e
}

// Lock orders management changes with a complete claim, request and acknowledgement.
func (e *Exporter) Lock() func() { e.mu.Lock(); return e.mu.Unlock }

type ExportConfig struct {
	Revision        int64             `json:"revision"`
	Endpoint        string            `json:"endpoint"`
	Enabled         bool              `json:"enabled"`
	AuthKind        string            `json:"authKind"`
	Bearer          string            `json:"bearer,omitempty"`
	Headers         map[string]string `json:"headers,omitempty"`
	Certificate     string            `json:"certificate,omitempty"`
	PrivateKey      string            `json:"privateKey,omitempty"`
	CA              string            `json:"ca,omitempty"`
	ClearCA         bool              `json:"clearCA,omitempty"`
	MinimumSeverity string            `json:"minimumSeverity"`
	Sources         []string          `json:"sources"`
	Projects        []string          `json:"projects"`
	Decisions       []string          `json:"decisions"`
	MaxCount        int64             `json:"maxCount"`
	MaxAgeSeconds   int64             `json:"maxAgeSeconds"`
	ReviewToken     string            `json:"reviewToken,omitempty"`
	Choice          string            `json:"choice,omitempty"`
}
type ExportStatus struct {
	ExportConfig
	CredentialConfigured      bool   `json:"credentialConfigured"`
	CAConfigured              bool   `json:"caConfigured"`
	CertificateExpiresAt      string `json:"certificateExpiresAt"`
	DispatchHeld              bool   `json:"dispatchHeld"`
	OldestPendingAt           string `json:"oldestPendingAt"`
	PendingCount              int64  `json:"pendingCount"`
	LastSuccessAt             string `json:"lastSuccessAt"`
	NextRetryAt               string `json:"nextRetryAt"`
	FailureCode               string `json:"failureCode"`
	CapacityLosses            int64  `json:"capacityLosses"`
	ExpiryLosses              int64  `json:"expiryLosses"`
	RejectionLosses           int64  `json:"rejectionLosses"`
	version, membership, days int64
	credential, caID          string
}

func ReadExport(ctx context.Context, tx *sql.Tx) (ExportStatus, error) {
	var s ExportStatus
	var sources, projects, decisions string
	err := tx.QueryRowContext(ctx, `SELECT revision,coalesce(endpoint,''),enabled,auth_kind,minimum_severity,sources_json,projects_json,decisions_json,max_count,max_age_seconds,
 endpoint_version,membership_revision,history_days,dispatch_held,coalesce(credential_id,''),coalesce(ca_id,''),coalesce(certificate_expires_at,''),
 (SELECT count(*) FROM security_pending_deliveries),coalesce((SELECT min(created_at) FROM security_pending_deliveries),''),coalesce(last_success_at,''),coalesce((SELECT min(next_attempt_at) FROM security_pending_deliveries WHERE attempt_count>0),''),coalesce(failure_code,''),capacity_losses,expiry_losses,rejection_losses
 FROM security_export_settings JOIN security_delivery_health USING(singleton)`).Scan(&s.Revision, &s.Endpoint, &s.Enabled, &s.AuthKind, &s.MinimumSeverity, &sources, &projects, &decisions, &s.MaxCount, &s.MaxAgeSeconds, &s.version, &s.membership, &s.days, &s.DispatchHeld, &s.credential, &s.caID, &s.CertificateExpiresAt, &s.PendingCount, &s.OldestPendingAt, &s.LastSuccessAt, &s.NextRetryAt, &s.FailureCode, &s.CapacityLosses, &s.ExpiryLosses, &s.RejectionLosses)
	if err != nil {
		return s, err
	}
	s.CredentialConfigured = s.credential != ""
	s.CAConfigured = s.caID != ""
	return s, errors.Join(json.Unmarshal([]byte(sources), &s.Sources), json.Unmarshal([]byte(projects), &s.Projects), json.Unmarshal([]byte(decisions), &s.Decisions))
}

var levels = []string{"low", "medium", "high", "critical"}

func selected(set []string, v string) bool { return len(set) == 0 || slices.Contains(set, v) }
func (c ExportConfig) matches(level, source, project, decision string) bool {
	return slices.Index(levels, level) >= slices.Index(levels, c.MinimumSeverity) && selected(c.Sources, source) && selected(c.Projects, project) && selected(c.Decisions, decision)
}
func (c ExportConfig) validLimits(days int64) bool {
	if c.MaxCount < 1 || c.MaxAgeSeconds < 1 || c.MaxAgeSeconds > days*86400 || !slices.Contains(levels, c.MinimumSeverity) {
		return false
	}
	for _, v := range c.Sources {
		if v != "falco" && v != "prempti" {
			return false
		}
	}
	for _, v := range c.Projects {
		if uuid.Validate(v) != nil {
			return false
		}
	}
	for _, v := range c.Decisions {
		if !slices.Contains([]string{"detected", "deny", "ask", "would_block", "would_ask", "defer"}, v) {
			return false
		}
	}
	return true
}

// Each secret has its own authenticated purpose even when stored in one mTLS bundle.
func (e *Exporter) seal(ctx context.Context, tx *sql.Tx, endpoint string, values map[CredentialPurpose]string) (string, error) {
	if len(values) == 0 {
		return "", nil
	}
	if e.cipher == nil {
		return "", ErrExport
	}
	id := uuid.NewString()
	sealed := map[CredentialPurpose]cryptostore.Value{}
	for purpose, value := range values {
		binding, err := CredentialContext(e.installation, purpose, endpoint+"#"+id)
		if err != nil {
			return "", err
		}
		sealed[purpose], err = e.cipher.Seal(binding, []byte(value))
		if err != nil {
			return "", err
		}
	}
	raw, err := json.Marshal(sealed)
	if err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO protected_values(id,value_json) VALUES($1,$2)", id, string(raw))
	return id, err
}
func (e *Exporter) restore(ctx context.Context, tx *sql.Tx, c *ExportConfig, id string) error {
	if e.cipher == nil {
		return ErrExport
	}
	var raw string
	if err := tx.QueryRowContext(ctx, "SELECT value_json FROM protected_values WHERE id=$1", id).Scan(&raw); err != nil {
		return err
	}
	var values map[CredentialPurpose]cryptostore.Value
	if json.Unmarshal([]byte(raw), &values) != nil {
		return ErrExport
	}
	for purpose, v := range values {
		binding, err := CredentialContext(e.installation, purpose, c.Endpoint+"#"+id)
		if err != nil {
			return err
		}
		b, err := e.cipher.Open(binding, v)
		if err != nil {
			return ErrExport
		}
		switch purpose {
		case ExportBearer:
			c.Bearer = string(b)
		case ExportHeaders:
			if json.Unmarshal(b, &c.Headers) != nil {
				return ErrExport
			}
		case ExportPrivateKey:
			c.PrivateKey = string(b)
		case ExportCertificate:
			c.Certificate = string(b)
		case ExportCA:
			c.CA = string(b)
		default:
			return ErrExport
		}
	}
	return nil
}
func (e *Exporter) prepare(ctx context.Context, tx *sql.Tx, c *ExportConfig, s ExportStatus) error {
	if c.Revision != s.Revision {
		return ErrConflict
	}
	if !c.validLimits(s.days) || !(e.validEndpoint(c.Endpoint) || c.Endpoint == "" && !c.Enabled && c.AuthKind == "none" && c.CA == "") {
		return ErrExport
	}
	if c.Endpoint == s.Endpoint {
		if c.AuthKind == s.AuthKind && s.CredentialConfigured && c.Bearer == "" && len(c.Headers) == 0 && c.Certificate == "" && c.PrivateKey == "" {
			if err := e.restore(ctx, tx, c, s.credential); err != nil {
				return err
			}
		}
		if c.CA == "" && !c.ClearCA && s.CAConfigured {
			return e.restore(ctx, tx, c, s.caID)
		}
	}
	return nil
}
