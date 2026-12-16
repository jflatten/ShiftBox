package security

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jflatten/ShiftBox/internal/audit"
)

type ExportReview struct {
	Code             string `json:"code"`
	PreviousEndpoint string `json:"previousEndpoint"`
	ProposedEndpoint string `json:"proposedEndpoint"`
	PendingCount     int64  `json:"pendingCount"`
	ExpiringCount    int64  `json:"expiringCount"`
	ReviewToken      string `json:"reviewToken"`
}

func (r *ExportReview) Error() string { return "review export changes" }

func (e *Exporter) review(ctx context.Context, tx *sql.Tx, actor string, s ExportStatus, c ExportConfig) error {
	r := &ExportReview{Code: "review_required", PreviousEndpoint: s.Endpoint, ProposedEndpoint: c.Endpoint, PendingCount: s.PendingCount}
	if c.MaxAgeSeconds < s.MaxAgeSeconds {
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM security_pending_deliveries WHERE created_at<=$1", cutoffAge(e.now(), c.MaxAgeSeconds)).Scan(&r.ExpiringCount); err != nil {
			return err
		}
	}
	moving := s.Endpoint != c.Endpoint && s.PendingCount > 0
	if !moving && r.ExpiringCount == 0 {
		if c.Choice != "" || c.ReviewToken != "" {
			return ErrConflict
		}
		return nil
	}
	sign := func(deadline int64) string {
		mac := hmac.New(sha256.New, e.key[:])
		fmt.Fprintf(mac, "%q %q %q %d %d %d %d %d", actor, s.Endpoint, c.Endpoint, s.Revision, s.membership, c.MaxAgeSeconds, r.ExpiringCount, deadline)
		return strconv.FormatInt(deadline, 10) + "." + hex.EncodeToString(mac.Sum(nil))
	}
	first, _, _ := strings.Cut(c.ReviewToken, ".")
	until, err := strconv.ParseInt(first, 10, 64)
	if err != nil || until <= e.now().Unix() || !hmac.Equal([]byte(c.ReviewToken), []byte(sign(until))) ||
		moving && c.Choice != "discard" && c.Choice != "transfer" || !moving && c.Choice != "expire" {
		r.ReviewToken = sign(e.now().Add(5 * time.Minute).Unix())
		return r
	}
	return nil
}

func jsonList(v []string) string {
	if v == nil {
		return "[]"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// Save runs under the dispatch fence and the caller's current administrator transaction.
func (e *Exporter) Save(ctx context.Context, tx *sql.Tx, actor string, c ExportConfig) error {
	s, err := lockExport(ctx, tx)
	if err != nil {
		return err
	}
	if err = e.prepare(ctx, tx, &c, s); err != nil {
		return err
	}
	cfg, _, err := e.transport(c)
	if err != nil {
		return err
	}
	if c.MaxCount < s.PendingCount || s.PendingCount > 0 && c.Endpoint == "" {
		return ErrExport
	}
	if err = e.review(ctx, tx, actor, s, c); err != nil {
		return err
	}
	secrets := map[CredentialPurpose]string{}
	var expires string
	switch c.AuthKind {
	case "bearer":
		secrets[ExportBearer] = c.Bearer
	case "headers":
		b, _ := json.Marshal(c.Headers)
		secrets[ExportHeaders] = string(b)
	case "mtls":
		secrets[ExportPrivateKey] = c.PrivateKey
		secrets[ExportCertificate] = c.Certificate
		expires = stamp(cfg.Certificates[0].Leaf.NotAfter)
	}
	credential, err := e.seal(ctx, tx, c.Endpoint, secrets)
	if err != nil {
		return err
	}
	var ca string
	if c.CA != "" {
		ca, err = e.seal(ctx, tx, c.Endpoint, map[CredentialPurpose]string{ExportCA: c.CA})
		if err != nil {
			return err
		}
	}
	reason := "export_saved"
	if c.Endpoint != s.Endpoint {
		s.version++
		if s.PendingCount > 0 {
			if c.Choice == "discard" {
				_, err = tx.ExecContext(ctx, "DELETE FROM security_pending_deliveries")
			} else {
				_, err = tx.ExecContext(ctx, "UPDATE security_pending_deliveries SET endpoint_version=$1,next_attempt_at=$2,claim_until=NULL,retry_after=NULL,attempt_count=0", s.version, stamp(e.now()))
			}
			if err != nil {
				return err
			}
			if err = changed(ctx, tx); err != nil {
				return err
			}
			reason = fmt.Sprintf("export_%s_%d", c.Choice, s.PendingCount)
		}
		if _, err = tx.ExecContext(ctx, "UPDATE security_delivery_health SET last_success_at=NULL,failure_code=NULL,next_retry_at=NULL"); err != nil {
			return err
		}
	}
	enabled := 0
	if c.Enabled {
		enabled = 1
	}
	_, err = tx.ExecContext(ctx, `UPDATE security_export_settings SET dispatch_held=0,revision=revision+1,endpoint=NULLIF($1,''),enabled=$2,auth_kind=$3,credential_id=NULLIF($4,''),ca_id=NULLIF($5,''),certificate_expires_at=NULLIF($6,''),minimum_severity=$7,sources_json=$8,projects_json=$9,decisions_json=$10,max_count=$11,max_age_seconds=$12,endpoint_version=$13 WHERE singleton=1`, c.Endpoint, enabled, c.AuthKind, credential, ca, expires, c.MinimumSeverity, jsonList(c.Sources), jsonList(c.Projects), jsonList(c.Decisions), c.MaxCount, c.MaxAgeSeconds, s.version)
	if err != nil {
		return err
	}
	for _, id := range []string{s.credential, s.caID} {
		if id != "" {
			if _, err = tx.ExecContext(ctx, "DELETE FROM protected_values WHERE id=$1", id); err != nil {
				return err
			}
		}
	}
	s.MaxAgeSeconds = c.MaxAgeSeconds
	if err = expirePending(ctx, tx, &s, e.now()); err != nil {
		return err
	}
	kind, resource := "installation", e.installation
	if c.Endpoint != s.Endpoint && s.PendingCount > 0 {
		kind = "export_destination"
		resource = destinationLabel(s.Endpoint) + " -> " + destinationLabel(c.Endpoint)
	}
	_, err = audit.Append(ctx, tx, audit.Event{OccurredAt: e.now(), ActorType: "user", ActorID: actor, Action: "security.configure", ResourceType: kind, ResourceID: resource, Outcome: "ok", ReasonCode: reason})
	return err
}

// Distinguish paths on the same collector without retaining them in audit history.
func destinationLabel(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "unavailable"
	}
	sum := sha256.Sum256([]byte(endpoint))
	return fmt.Sprintf("%s [%x]", u.Host, sum[:6])
}
