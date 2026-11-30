package identity

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jflatten/ShiftBox/internal/database"
)

// BitbucketAuthorizationStart includes the browser binding for the response cookie.
type BitbucketAuthorizationStart struct {
	GitHubAuthorizationStart
	BrowserState string `json:"-"`
}

// Begin associates the state with the requesting member and the current
// consumer. Starting a second consent replaces the older browser attempt.
func (b *Bitbucket) Begin(ctx context.Context, tx *sql.Tx, owner string) (BitbucketAuthorizationStart, error) {
	reg, err := b.registration(ctx, tx)
	if err != nil {
		return BitbucketAuthorizationStart{}, err
	}
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return BitbucketAuthorizationStart{}, err
	}
	state := base64.RawURLEncoding.EncodeToString(buf[:])
	redirect := b.origin + BitbucketCallbackPath
	expires := b.now().UTC().Add(10 * time.Minute)
	r, err := tx.ExecContext(ctx, `INSERT INTO bitbucket_oauth_states(installation_id,user_id,registration_version,redirect_uri,digest,expires_at,used)
		SELECT $1,$2,$3,$4,$5,$6,0 WHERE EXISTS(SELECT 1 FROM users WHERE id=$2 AND membership_state='active')
		ON CONFLICT(installation_id,user_id) DO UPDATE SET registration_version=excluded.registration_version,redirect_uri=excluded.redirect_uri,
		digest=excluded.digest,expires_at=excluded.expires_at,used=0`, b.installation, owner, reg.Version, redirect, githubStateDigest(state), githubStateTime(expires))
	if err := githubWrite(r, err, ErrBitbucketState); err != nil {
		return BitbucketAuthorizationStart{}, err
	}
	query := url.Values{"client_id": {reg.ClientID}, "response_type": {"code"}, "state": {state}, "redirect_uri": {redirect}}
	return BitbucketAuthorizationStart{BrowserState: state, GitHubAuthorizationStart: GitHubAuthorizationStart{URL: "https://bitbucket.org/site/oauth2/authorize?" + query.Encode(), ExpiresAt: expires}}, nil
}

func (b *Bitbucket) Complete(ctx context.Context, state, code string) error {
	if b == nil || len(state) != 43 || !validGitHubToken(code) {
		return ErrBitbucketState
	}
	ctx, cancel := context.WithTimeout(ctx, 2*bitbucketTimeout)
	defer cancel()
	digest := githubStateDigest(state)
	redirect := b.origin + BitbucketCallbackPath
	var owner string
	var generation int64
	err := b.db.QueryRowContext(ctx, `UPDATE bitbucket_oauth_states SET used=1 WHERE digest=$1 AND installation_id=$2 AND redirect_uri=$3
		AND expires_at>$4 AND used=0 AND EXISTS(SELECT 1 FROM users WHERE id=bitbucket_oauth_states.user_id AND membership_state='active')
		RETURNING user_id,registration_version`, digest, b.installation, redirect, githubStateTime(b.now())).Scan(&owner, &generation)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrBitbucketState
	}
	if err != nil {
		return err
	}
	reg, err := b.registration(ctx, b.db)
	if err != nil {
		return err
	}
	if reg.Version != generation {
		return ErrBitbucketState
	}
	pair, err := b.exchange(ctx, reg, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect}})
	if err != nil {
		return err
	}
	sealed, err := b.sealPair(owner, pair)
	if err != nil {
		return err
	}
	return database.Transaction(ctx, b.db, func(tx *sql.Tx) error {
		// Serialize final consent with a registration replacement. A personal
		// disconnect also deletes state, fencing a callback already at Bitbucket.
		res, err := tx.ExecContext(ctx, `UPDATE bitbucket_registrations SET version=version WHERE installation_id=$1 AND version=$2 AND client_id<>''`, b.installation, generation)
		if err := githubWrite(res, err, ErrBitbucketState); err != nil {
			return err
		}
		res, err = tx.ExecContext(ctx, `DELETE FROM bitbucket_oauth_states WHERE installation_id=$1 AND user_id=$2 AND digest=$3 AND used=1
			AND expires_at>$4`, b.installation, owner, digest, githubStateTime(b.now()))
		if err := githubWrite(res, err, ErrBitbucketState); err != nil {
			return err
		}
		res, err = tx.ExecContext(ctx, `INSERT INTO bitbucket_authorizations(installation_id,user_id,state,nonce,ciphertext,expires_at,updated_at,version)
			SELECT $1,$2,'connected',$3,$4,$5,$6,1 WHERE EXISTS(SELECT 1 FROM users WHERE id=$2 AND membership_state='active')
			ON CONFLICT(installation_id,user_id) DO UPDATE SET state='connected',nonce=excluded.nonce,ciphertext=excluded.ciphertext,
			expires_at=excluded.expires_at,updated_at=excluded.updated_at,version=bitbucket_authorizations.version+1`, b.installation, owner, sealed.Nonce, sealed.Ciphertext, githubStateTime(pair.Expires), githubStateTime(b.now()))
		return githubWrite(res, err, ErrBitbucketState)
	})
}

func (b *Bitbucket) exchange(ctx context.Context, reg bbRegistration, form url.Values) (bbPair, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://bitbucket.org/site/oauth2/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return bbPair{}, err
	}
	req.SetBasicAuth(reg.ClientID, reg.Secret)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		return bbPair{}, ErrBitbucketUnavailable
	}
	defer resp.Body.Close()
	var token struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Type    string `json:"token_type"`
		Expiry  int64  `json:"expires_in"`
		Scope   string `json:"scope"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<10)).Decode(&token); err != nil {
		return bbPair{}, ErrBitbucketUnavailable
	}
	switch {
	case resp.StatusCode == 400 && token.Error == "invalid_grant":
		return bbPair{}, ErrBitbucketReconnect
	case token.Error == "invalid_client" || resp.StatusCode == 401:
		return bbPair{}, ErrBitbucketSettings
	case resp.StatusCode != 200:
		return bbPair{}, ErrBitbucketUnavailable
	}
	// Bitbucket fixes scopes at consumer registration. A narrower requested
	// scope cannot constrain an overprivileged consumer.
	write := false
	for _, scope := range strings.Fields(token.Scope) {
		switch scope {
		case "repository:write":
			write = true
		case "repository":
		default:
			return bbPair{}, ErrBitbucketScope
		}
	}
	if !write {
		return bbPair{}, ErrBitbucketScope
	}
	if !strings.EqualFold(token.Type, "bearer") || token.Expiry <= 0 || token.Expiry > 86400 ||
		!validGitHubToken(token.Access) || !validGitHubToken(token.Refresh) || token.Access == token.Refresh {
		return bbPair{}, ErrBitbucketUnavailable
	}
	return bbPair{Access: token.Access, Refresh: token.Refresh, Expires: b.now().Add(time.Duration(token.Expiry) * time.Second)}, nil
}
