package app

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/identity"
	"github.com/jflatten/ShiftBox/internal/web"
	"golang.org/x/oauth2"
)

const (
	policyStatePrefix = "mfa."
	localMFASettings  = "/settings/?section=local-mfa"
	activeLoginCookie = "__Host-shiftbox_login-"
)

// Attempts remember the issuer client chosen at start. Only Dex handles the
// password, TOTP seed and verification code.
type localMFAAttempt struct {
	action                 localAction
	state, nativeID, email string
	started, expires       time.Time
	required               bool
	normalRedirect         string
	submissions            int
	// A policy change additionally binds the requested transition to one session.
	actor, session, tokenDigest, target, verifier string
	version                                       int64
	verified                                      bool
}

type localMFA struct {
	db           *sql.DB
	installation string
	login        *SetupLogin
	now          func() time.Time
	newID        func() string
	mu           sync.Mutex
	attempts     map[string]localMFAAttempt
	native       map[string]string
}

func newLocalMFA(db *sql.DB, installation string, login *SetupLogin, now func() time.Time, newID func() string) *localMFA {
	return &localMFA{db: db, installation: installation, login: login, now: now, newID: newID, attempts: make(map[string]localMFAAttempt), native: make(map[string]string)}
}

func (m *localMFA) forgetLocked(a localMFAAttempt) {
	delete(m.attempts, a.state)
	if a.nativeID != "" {
		delete(m.native, a.nativeID)
	}
}

func (m *localMFA) remember(a localMFAAttempt) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	var oldest localMFAAttempt
	for _, old := range m.attempts {
		if !old.expires.After(a.started) || (a.session != "" && old.session == a.session) {
			m.forgetLocked(old)
		} else if old.session == "" && (oldest.state == "" || old.started.Before(oldest.started)) {
			oldest = old
		}
	}
	// Unauthenticated starts cannot evict a pending administrator confirmation.
	if len(m.attempts) >= 4096 {
		if oldest.state == "" {
			return false
		}
		m.forgetLocked(oldest)
	}
	m.attempts[a.state] = a
	return true
}

func (m *localMFA) attempt(state string) (localMFAAttempt, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.attempts[state]
	return a, ok && m.now().Before(a.expires)
}

func (m *localMFA) startLogin(w http.ResponseWriter, r *http.Request, f loginFlow) {
	var mode string
	if err := m.db.QueryRowContext(r.Context(), "SELECT local_mfa_mode FROM installations WHERE id=$1", m.installation).Scan(&mode); err != nil {
		f.deny(w, r)
		return
	}
	if mode == "required" {
		if m.login.TOTP == nil {
			f.deny(w, r)
			return
		}
		f.login = m.login.TOTP
	} else if mode != "off" {
		f.deny(w, r)
		return
	}
	verifier := oauth2.GenerateVerifier()
	now := m.now()
	a := localMFAAttempt{state: loginBinding("state", verifier), started: now, expires: now.Add(f.attemptLifetime),
		required: mode == "required", normalRedirect: normalLoginDestination(r)}
	if !m.remember(a) {
		f.deny(w, r)
		return
	}
	f.startWithVerifier(w, r, verifier)
}

func (m *localMFA) finishLogin(w http.ResponseWriter, r *http.Request, f loginFlow, newID func() string) {
	_, state, valid := localCallbackParameters(r)
	if !valid {
		f.deny(w, r)
		return
	}
	a, ok := m.attempt(state)
	if !ok || a.target != "" {
		http.Redirect(w, r, f.retryURL, http.StatusSeeOther)
		return
	}
	if a.required {
		f.login = m.login.TOTP
	}
	f.normalRedirect = a.normalRedirect
	f.issue = func(ctx context.Context, user identity.VerifiedIdentity) (auth.Session, string, error) {
		session, token, err := issueControllerSession(ctx, m.db, m.installation, user.Subject, m.now(), newID, localLoginProof{totp: a.required, started: a.started})
		m.mu.Lock()
		m.forgetLocked(a)
		m.mu.Unlock()
		return session, token, err
	}
	f.finish(w, r)
}

func (a localMFAAttempt) browserMatches(r *http.Request) bool {
	if a.target != "" {
		token, err := web.SessionToken(r)
		return err == nil && auth.TokenDigest(token) == a.tokenDigest
	}
	cookies := r.CookiesNamed(activeLoginCookie + a.state)
	return len(cookies) == 1 && len(cookies[0].Value) == 43 && loginBinding("state", cookies[0].Value) == a.state
}

// bindRequest takes the native ID from Dex's trusted redirect, before the
// browser can use the password form to advance to enrollment.
func (m *localMFA) bindRequest(r *http.Request, id string) bool {
	states := r.URL.Query()["state"]
	if len(states) != 1 || id == "" || m.login.TOTP == nil || r.URL.Query().Get("client_id") != m.login.TOTP.Config.ClientID {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.attempts[states[0]]
	if !ok || !m.now().Before(a.expires) || !a.required || !a.browserMatches(r) || a.nativeID != "" || m.native[id] != "" {
		return false
	}
	a.nativeID = id
	m.native[id] = a.state
	m.attempts[a.state] = a
	return true
}

func (m *localMFA) liveAttempt(ctx context.Context, r *http.Request, a localMFAAttempt, email string) bool {
	err := database.Transaction(ctx, m.db, func(tx *sql.Tx) error {
		var policy string
		var version int64
		if err := tx.QueryRowContext(ctx, "SELECT local_mfa_mode,local_mfa_version FROM installations WHERE id=$1", m.installation).Scan(&policy, &version); err != nil {
			return err
		}
		if a.target != "" {
			token, err := web.SessionToken(r)
			if err != nil {
				return err
			}
			p, err := auth.NewStore(m.db).Principal(ctx, tx, token)
			if err != nil {
				return err
			}
			if !a.matchesPrincipal(p) || !auth.Authorize(p, "infrastructure.manage", auth.Resource{}, nil, m.now()).Allowed || version != a.version || policy == a.target {
				return sql.ErrNoRows
			}
		} else if policy != "required" {
			return sql.ErrNoRows
		}
		var pending int
		var cutoff sql.NullString
		if err := tx.QueryRowContext(ctx, "SELECT mfa_reset_pending,mfa_reset_at FROM users WHERE lower(primary_email)=lower($1) AND credential_mode='local' AND membership_state='active'", email).Scan(&pending, &cutoff); err != nil {
			return err
		}
		if pending != 0 || !localLoginAfterReset(a.started, cutoff) {
			return sql.ErrNoRows
		}
		return nil
	})
	return err == nil
}

func (a localMFAAttempt) matchesPrincipal(p auth.Principal) bool {
	return p.InstallationState == "active" && p.Session.AuthMethod == "local" && p.User.CredentialMode == "local" && p.User.Role == "administrator" && p.Session.Mode == "normal" && p.User.ID == a.actor && p.Session.ID == a.session
}

func (m *localMFA) nativeAccess(r *http.Request, id, email string) bool {
	m.mu.Lock()
	state, bound := m.native[id]
	a, ok := m.attempts[state]
	m.mu.Unlock()
	passwordForm := r.URL.Path == "/dex/auth/local/login" && r.Method == http.MethodPost
	if !bound {
		return passwordForm
	}
	if !ok || !a.browserMatches(r) || !m.now().Before(a.expires) {
		return false
	}
	if passwordForm {
		if email == "" || (a.email != "" && !strings.EqualFold(a.email, email)) {
			return false
		}
	} else {
		email = a.email
	}
	if email == "" {
		return false
	}
	if !m.liveAttempt(r.Context(), r, a, email) {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok = m.attempts[state]
	if !ok || !m.now().Before(a.expires) || (a.email != "" && !strings.EqualFold(a.email, email)) || a.verified {
		return false
	}
	if r.Method == http.MethodPost && r.URL.Path == "/dex/mfa/totp" {
		if a.submissions >= 5 {
			return false
		}
		a.submissions++
	}
	a.email = email
	m.attempts[state] = a
	return true
}

func (m *localMFA) finishChange(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	destination := localMFASettings
	defer func() { http.Redirect(w, r, destination, http.StatusSeeOther) }()
	q := r.URL.Query()
	if len(q["state"]) != 1 {
		return
	}
	a, ok := m.attempt(q.Get("state"))
	if a.action.Operation != "" {
		destination = "/settings/?section=external"
		if a.action.Operation == "link" {
			destination = "/users/?review=link"
		}
	}
	if len(q["code"]) != 1 || q.Get("code") == "" || !ok || a.target == "" || a.verified || !a.browserMatches(r) || (a.required && m.login.TOTP == nil) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if !m.liveAttempt(ctx, r, a, a.email) {
		return
	}
	client := m.login
	if a.required {
		client = m.login.TOTP
	}
	user, err := client.Provider.ExchangeLocal(ctx, client.Config, q.Get("code"), a.verifier, loginBinding("nonce", a.verifier), client.Issuer)
	if err != nil {
		return
	}
	token, err := web.SessionToken(r)
	if err == nil && m.verifyChange(a.state, user.Subject, token) {
		destination += "&verified=1"
	}
}

func (m *localMFA) verifyChange(id, subject, token string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.attempts[id]
	if !ok || a.target == "" || a.verified || a.actor != subject || auth.TokenDigest(token) != a.tokenDigest || !m.now().Before(a.expires) {
		return false
	}
	a.verified = true
	m.attempts[id] = a
	return true
}
