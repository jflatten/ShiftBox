package identity

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jflatten/ShiftBox/internal/cryptostore"
	"golang.org/x/sync/singleflight"
)

const BitbucketCallbackPath = "/api/v1/git/bitbucket/authorization/callback"
const bitbucketTimeout = 15 * time.Second

var (
	ErrBitbucketDisabled         = errors.New("bitbucket integration disabled")
	ErrBitbucketReconnect        = errors.New("bitbucket connection requires authorization")
	ErrBitbucketRepositoryDenied = errors.New("bitbucket repository missing or inaccessible")
	ErrBitbucketUnavailable      = errors.New("bitbucket provider unavailable")
	ErrBitbucketState            = errors.New("invalid or expired Bitbucket consent")
	ErrBitbucketScope            = errors.New("Bitbucket consumer requires only repository write access")
	ErrBitbucketSettings         = errors.New("invalid Bitbucket consumer credentials")
)

// Bitbucket holds controller-side dependencies. Durable registration and grant
// state is consulted at use time, including after an administrator disables it.
type Bitbucket struct {
	db                   *sql.DB
	key                  *cryptostore.Store
	installation, origin string
	now                  func() time.Time
	client               *http.Client
	refresh              singleflight.Group
}

func NewBitbucket(db *sql.DB, key *cryptostore.Store, installation, origin string, now func() time.Time) *Bitbucket {
	return &Bitbucket{db: db, key: key, installation: installation, origin: origin, now: now, client: &http.Client{Timeout: bitbucketTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

type bbReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type bbRegistration struct {
	ClientID, Secret string
	Version          int64
}

type BitbucketSettings struct {
	State       string `json:"state"`
	CallbackURL string `json:"callbackUrl"`
}

func (b *Bitbucket) Settings(ctx context.Context, tx *sql.Tx) (BitbucketSettings, error) {
	var configured bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bitbucket_registrations WHERE installation_id=$1 AND client_id<>'')`, b.installation).Scan(&configured)
	s := BitbucketSettings{State: "disabled", CallbackURL: b.origin + BitbucketCallbackPath}
	if configured {
		s.State = "configured"
	}
	return s, err
}

func (b *Bitbucket) binding(owner, kind string) cryptostore.Context {
	scope := "user"
	if kind == "consumer" {
		scope = "installation"
	}
	return cryptostore.Context{KeyVersion: 1, RecordType: "bitbucket_" + kind, Scope: scope, OwnerID: owner, RecordID: b.installation, Name: "bitbucket.org"}
}

func (b *Bitbucket) SaveSettings(ctx context.Context, tx *sql.Tx, id, secret string) error {
	if !validGitHubToken(id) || !validGitHubToken(secret) || len(id) > 256 || len(secret) > 512 {
		return ErrBitbucketSettings
	}
	// Lock the registration before comparing it. A retried settings save with
	// the same credentials must leave existing user authorizations intact.
	if _, err := tx.ExecContext(ctx, `INSERT INTO bitbucket_registrations(installation_id,client_id,version) VALUES($1,'',0)
		ON CONFLICT(installation_id) DO UPDATE SET version=bitbucket_registrations.version`, b.installation); err != nil {
		return err
	}
	reg, err := b.registration(ctx, tx)
	if err != nil && !errors.Is(err, ErrBitbucketDisabled) {
		return err
	}
	if err == nil && reg.ClientID == id && reg.Secret == secret {
		return nil
	}
	sealed, err := b.key.Seal(b.binding(b.installation, "consumer"), []byte(secret))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE bitbucket_registrations SET client_id=$2,nonce=$3,ciphertext=$4,version=version+1 WHERE installation_id=$1`, b.installation, id, sealed.Nonce, sealed.Ciphertext)
	if err != nil {
		return err
	}
	return b.invalidate(ctx, tx)
}

func (b *Bitbucket) Disable(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `UPDATE bitbucket_registrations SET client_id='',nonce=NULL,ciphertext=NULL,version=version+1
		WHERE installation_id=$1 AND client_id<>''`, b.installation); err != nil {
		return err
	}
	return b.invalidate(ctx, tx)
}

func (b *Bitbucket) invalidate(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM bitbucket_oauth_states WHERE installation_id=$1", b.installation); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE bitbucket_authorizations SET state='reconnect_required',nonce=NULL,ciphertext=NULL,
		expires_at='',version=version+1 WHERE installation_id=$1 AND state IN ('connected','refreshing')`, b.installation)
	return err
}

func (b *Bitbucket) registration(ctx context.Context, db bbReader) (bbRegistration, error) {
	var r bbRegistration
	var value cryptostore.Value
	err := db.QueryRowContext(ctx, `SELECT client_id,nonce,ciphertext,version FROM bitbucket_registrations WHERE installation_id=$1 AND client_id<>''`, b.installation).Scan(&r.ClientID, &value.Nonce, &value.Ciphertext, &r.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrBitbucketDisabled
	}
	if err != nil {
		return r, err
	}
	raw, err := b.key.Open(b.binding(b.installation, "consumer"), value)
	defer clear(raw)
	r.Secret = string(raw)
	return r, err
}

func (b *Bitbucket) AuthorizationViewInTx(ctx context.Context, tx *sql.Tx, owner string) (GitHubAuthorizationView, error) {
	var state, expiry sql.NullString
	var version sql.NullInt64
	var enabled bool
	err := tx.QueryRowContext(ctx, `SELECT r.client_id<>'',a.state,a.expires_at,a.version FROM bitbucket_registrations r
		LEFT JOIN bitbucket_authorizations a ON a.installation_id=r.installation_id AND a.user_id=$2
		WHERE r.installation_id=$1`, b.installation, owner).Scan(&enabled, &state, &expiry, &version)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !enabled {
		return GitHubAuthorizationView{}, ErrBitbucketDisabled
	}
	if err != nil {
		return GitHubAuthorizationView{}, err
	}
	view := GitHubAuthorizationView{Provider: "bitbucket.org", State: "revoked", Version: 1}
	if state.Valid {
		view.State = state.String
		view.Version = version.Int64
	}
	if expiry.String != "" {
		stamp, err := time.Parse(time.RFC3339Nano, expiry.String)
		if err != nil {
			return view, err
		}
		view.AccessExpiry = &stamp
	}
	return view, nil
}

func (b *Bitbucket) Disconnect(ctx context.Context, tx *sql.Tx, owner string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM bitbucket_oauth_states WHERE installation_id=$1 AND user_id=$2", b.installation, owner); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE bitbucket_authorizations SET state='revoked',nonce=NULL,ciphertext=NULL,
		expires_at='',version=version+1 WHERE installation_id=$1 AND user_id=$2`, b.installation, owner)
	return err
}

type bbPair struct {
	Access, Refresh string
	Expires         time.Time
}

func (b *Bitbucket) sealPair(owner string, pair bbPair) (cryptostore.Value, error) {
	raw, err := json.Marshal(pair)
	defer clear(raw)
	if err != nil {
		return cryptostore.Value{}, err
	}
	return b.key.Seal(b.binding(owner, "grant"), raw)
}
