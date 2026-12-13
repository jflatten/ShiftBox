package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
)

const helperAccessLifetime = 15 * time.Minute

// A real refresh rotation issues a new secret with its own hard deadline.
const helperRefreshLifetime = 7 * 24 * time.Hour

var ErrHelperReauthorization = fmt.Errorf("sign in again to resume the paired helper: %w", ErrHelperCredential)
var ErrHelperExpired = fmt.Errorf("paired helper refresh credential expired: %w", ErrHelperCredential)
var ErrHelperReplay = errors.New("spent helper refresh credential replayed")

// HelperTokens contains the access and refresh credentials returned to the native client.
type HelperTokens struct {
	Credential   string    `json:"credential"`
	RefreshToken string    `json:"refreshToken,omitempty"`
	DeviceID     string    `json:"deviceId,omitempty"`
	ExpiresAt    time.Time `json:"expiresAt"`
	AccountID    string    `json:"accountId"`
	AccountLabel string    `json:"accountLabel"`
}

// HelperDevice is safe for the account page and contains no credential material.
type HelperDevice struct {
	ID         string    `json:"id"`
	Label      string    `json:"name"`
	CreatedAt  time.Time `json:"createdAt"`
	LastUsedAt time.Time `json:"lastUsedAt"`
}

// HelperAccountLabel identifies the paired user on the Mac. Microsoft Entra
// accounts can have a display name without a primary email.
func (u User) HelperAccountLabel() string {
	if u.PrimaryEmail != "" || u.DisplayName == nil {
		return u.PrimaryEmail
	}
	return strings.TrimSpace(*u.DisplayName)
}

// Generate a separate credential for resource endpoints. An exact refresh retry
// can reconstruct its response, while the database contains only verifiers.
func deviceTokens(p Principal, refresh string, expires time.Time) HelperTokens {
	mac := hmac.New(sha256.New, []byte(refresh))
	mac.Write([]byte("shiftbox/helper-access/v1/" + authTime(expires)))
	return HelperTokens{
		Credential: base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), RefreshToken: refresh,
		DeviceID: p.Session.ID, ExpiresAt: expires.UTC(),
		AccountID: p.User.ID, AccountLabel: p.User.HelperAccountLabel(),
	}
}

func helperTokenValid(token string) bool {
	if len(token) != base64.RawURLEncoding.EncodedLen(32) {
		return false
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(token)
	return err == nil && len(data) == 32
}

func earlierTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// IssueHelperDevice consumes a browser-approved grant. The device session's
// independently random browser cookie is discarded and never handed to a client.
func (s *Store) IssueHelperDevice(ctx context.Context, tx *sql.Tx, approvingSessionID, label string, now time.Time) (HelperTokens, error) {
	label = strings.TrimSpace(label)
	if label == "" || len(label) > 128 || strings.IndexFunc(label, unicode.IsControl) >= 0 {
		return HelperTokens{}, ErrHelperCredential
	}
	// Order issuance with installation-wide MFA/connector changes, then with
	// user-wide offboarding. Both policies must see the new session or take
	// effect before the approving session is checked.
	if _, err := tx.ExecContext(ctx, "UPDATE installations SET version=version WHERE singleton=1"); err != nil {
		return HelperTokens{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET version=version WHERE id=(SELECT user_id FROM sessions WHERE id=$1)`, approvingSessionID); err != nil {
		return HelperTokens{}, err
	}
	browser, err := s.PrincipalForSession(ctx, tx, approvingSessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return HelperTokens{}, ErrHelperCredential
	}
	if err != nil {
		return HelperTokens{}, err
	}
	if _, err = helperSessionDeadline(browser, now); err != nil {
		return HelperTokens{}, err
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return HelperTokens{}, err
	}
	device, _, err := NewSession(id.String(), browser.User.ID, "normal", now, helperRefreshLifetime)
	if err != nil {
		return HelperTokens{}, err
	}
	device.AuthMethod = browser.Session.AuthMethod
	device.BindingID = browser.Session.BindingID
	device.ExternalAuthorizedAt = browser.Session.ExternalAuthorizedAt
	if err = s.SaveSession(ctx, tx, device); err != nil {
		return HelperTokens{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE sessions SET local_totp_verified=(SELECT local_totp_verified FROM sessions WHERE id=$1) WHERE id=$2`, approvingSessionID, device.ID); err != nil {
		return HelperTokens{}, err
	}
	browser.Session = device
	deadline, err := helperSessionDeadline(browser, now)
	if err != nil {
		return HelperTokens{}, err
	}
	var secret [32]byte
	if _, err = rand.Read(secret[:]); err != nil {
		return HelperTokens{}, err
	}
	tokens := deviceTokens(browser, base64.RawURLEncoding.EncodeToString(secret[:]), earlierTime(now.Add(helperAccessLifetime), deadline))
	refreshDigest := TokenDigest(tokens.RefreshToken)
	if _, err = tx.ExecContext(ctx, `INSERT INTO helper_devices(session_id,label,refresh_digest,access_expires_at,last_used_at) VALUES($1,$2,$3,$4,$5)`, device.ID, label, refreshDigest, authTime(tokens.ExpiresAt), authTime(now)); err != nil {
		return HelperTokens{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO helper_refresh_tokens(digest,session_id) VALUES($1,$2)`, refreshDigest, device.ID)
	if err != nil {
		return HelperTokens{}, err
	}
	return tokens, storeDeviceAccess(ctx, tx, tokens)
}

func storeDeviceAccess(ctx context.Context, tx *sql.Tx, tokens HelperTokens) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO helper_access_tokens(digest,session_id,expires_at) VALUES($1,$2,$3)`, TokenDigest(tokens.Credential), tokens.DeviceID, authTime(tokens.ExpiresAt))
	return err
}

// Device authority follows current membership and actual upstream identity
// verification. Renewing a bearer never advances the user's upstream clock.
func (s *Store) helperDevicePrincipal(ctx context.Context, tx *sql.Tx, id string, now time.Time) (Principal, time.Time, error) {
	p, err := s.PrincipalForSession(ctx, tx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Principal{}, time.Time{}, ErrHelperCredential
	}
	if err != nil {
		return Principal{}, time.Time{}, err
	}
	if p.Session.RevokedAt != nil || now.Before(p.Session.AuthenticatedAt) || p.User.MembershipState != "active" {
		return Principal{}, time.Time{}, ErrHelperCredential
	}
	if !now.Before(p.Session.ExpiresAt) {
		return Principal{}, time.Time{}, ErrHelperExpired
	}
	if p.Session.AuthMethod == "external" {
		seen := p.Session.ExternalAuthorizedAt
		if seen == nil || seen.After(now) || !now.Before(seen.Add(p.ExternalAuthInterval)) {
			return Principal{}, time.Time{}, ErrHelperReauthorization
		}
	}
	deadline, err := helperSessionDeadline(p, now)
	return p, deadline, err
}

func (s *Store) helperAccessPrincipal(ctx context.Context, tx *sql.Tx, digest string, now time.Time) (Principal, time.Time, error) {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT session_id FROM helper_access_tokens WHERE digest=$1 AND expires_at>$2`, digest, authTime(now)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Principal{}, time.Time{}, ErrHelperCredential
	}
	if err != nil {
		return Principal{}, time.Time{}, err
	}
	return s.helperDevicePrincipal(ctx, tx, id, now)
}

// RefreshHelperDevice serializes mutations on the stable device session. The
// caller must commit ErrHelperReplay before reporting rejection to the client.
func (s *Store) RefreshHelperDevice(ctx context.Context, tx *sql.Tx, refresh, next string, now time.Time) (HelperTokens, error) {
	if !helperTokenValid(refresh) || !helperTokenValid(next) || next == refresh {
		return HelperTokens{}, ErrHelperCredential
	}
	digest, nextDigest := TokenDigest(refresh), TokenDigest(next)
	var id string
	err := tx.QueryRowContext(ctx, `UPDATE sessions SET expires_at=expires_at WHERE id=(SELECT session_id FROM helper_refresh_tokens WHERE digest=$1) RETURNING id`, digest).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return HelperTokens{}, ErrHelperCredential
	}
	if err != nil {
		return HelperTokens{}, err
	}
	var current, previous, expires string
	if err = tx.QueryRowContext(ctx, `SELECT refresh_digest,previous_refresh_digest,access_expires_at FROM helper_devices WHERE session_id=$1`, id).Scan(&current, &previous, &expires); err != nil {
		return HelperTokens{}, err
	}
	retry := digest == previous && nextDigest == current
	if digest != current && !retry {
		if err = s.RevokeSession(ctx, tx, id, now, "helper_refresh_replay"); err != nil {
			return HelperTokens{}, err
		}
		return HelperTokens{DeviceID: id}, ErrHelperReplay
	}
	p, deadline, err := s.helperDevicePrincipal(ctx, tx, id, now)
	if err != nil {
		return HelperTokens{}, err
	}
	accessExpiry, err := time.Parse(time.RFC3339Nano, expires)
	if err != nil {
		return HelperTokens{}, err
	}
	if retry && now.Before(accessExpiry) {
		return deviceTokens(p, next, accessExpiry), nil
	}
	if !retry {
		// A successor must be fresh across all generations and all devices.
		result, err := tx.ExecContext(ctx, `INSERT INTO helper_refresh_tokens(digest,session_id) VALUES($1,$2) ON CONFLICT(digest) DO NOTHING`, nextDigest, id)
		if err != nil {
			return HelperTokens{}, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return HelperTokens{}, err
		}
		if n != 1 {
			return HelperTokens{}, ErrHelperCredential
		}
		// Only a fresh successor advances the deadline. An exact retry
		// proves possession of the already-issued successor and keeps its
		// original expiry, including when the access response was lost.
		p.Session.ExpiresAt = now.Add(helperRefreshLifetime)
		deadline, err = helperSessionDeadline(p, now)
		if err != nil {
			return HelperTokens{}, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE sessions SET expires_at=$1 WHERE id=$2`, authTime(p.Session.ExpiresAt), id); err != nil {
			return HelperTokens{}, err
		}
	}
	// Neither an upstream deadline nor the refresh credential's own
	// deadline can be exceeded by the access token.
	expiresAt := earlierTime(now.Add(helperAccessLifetime), deadline)
	tokens := deviceTokens(p, next, expiresAt)
	if _, err = tx.ExecContext(ctx, `UPDATE helper_devices SET refresh_digest=$1,previous_refresh_digest=$2,access_expires_at=$3,last_used_at=$4 WHERE session_id=$5`, nextDigest, digest, authTime(expiresAt), authTime(now), id); err != nil {
		return HelperTokens{}, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM helper_access_tokens WHERE session_id=$1 AND expires_at<=$2`, id, authTime(now)); err != nil {
		return HelperTokens{}, err
	}
	return tokens, storeDeviceAccess(ctx, tx, tokens)
}

func (s *Store) ListHelperDevices(ctx context.Context, tx *sql.Tx, userID string, now time.Time) ([]HelperDevice, error) {
	rows, err := tx.QueryContext(ctx, `SELECT d.session_id,d.label,s.authenticated_at,d.last_used_at FROM helper_devices d JOIN sessions s ON s.id=d.session_id WHERE s.user_id=$1 AND s.revoked_at IS NULL AND s.expires_at>$2 ORDER BY d.last_used_at DESC,d.session_id`, userID, authTime(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []HelperDevice{}
	for rows.Next() {
		var item HelperDevice
		var created, used string
		if err = rows.Scan(&item.ID, &item.Label, &created, &used); err != nil {
			return nil, err
		}
		item.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return nil, err
		}
		item.LastUsedAt, err = time.Parse(time.RFC3339Nano, used)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *Store) RevokeHelperDevice(ctx context.Context, tx *sql.Tx, userID, id string, now time.Time) error {
	result, err := tx.ExecContext(ctx, `UPDATE sessions SET revoked_at=COALESCE(revoked_at,$1),revocation_reason=COALESCE(NULLIF(revocation_reason,''),'helper_disconnected') WHERE id=$2 AND user_id=$3 AND EXISTS(SELECT 1 FROM helper_devices WHERE session_id=$2)`, authTime(now), id, userID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrHelperCredential
	}
	return nil
}
