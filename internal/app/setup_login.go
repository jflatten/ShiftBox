package app

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"net/http"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/identity"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/web"
	"golang.org/x/oauth2"
)

// SetupLogin carries the discovered Dex provider and its private client configuration.
type SetupLogin struct {
	external *externalLogin
	Provider *identity.OIDC
	Config   oauth2.Config
	Issuer   string
	// Active controllers supply a separate local client with a required TOTP chain.
	TOTP                 *SetupLogin
	BindMFARequest       func(*http.Request, string) bool
	MFAAccess            func(*http.Request, string, string) bool
	LockLocalCredentials func() func()
	localMFA             *localMFA
}

const setupLoginCookie = "__Secure-shiftbox-setup-login"

type loginFlow struct {
	login           *SetupLogin
	cookiePrefix    string
	cookiePath      string
	attemptLifetime time.Duration
	normalRedirect  string
	redirect        string
	retryURL        string
	deny            http.HandlerFunc
	issue           func(context.Context, identity.VerifiedIdentity) (auth.Session, string, error)
}

func loginBinding(label, verifier string) string {
	sum := sha256.Sum256([]byte(label + ":" + verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (f loginFlow) start(w http.ResponseWriter, r *http.Request) {
	f.startWithVerifier(w, r, oauth2.GenerateVerifier())
}

func (f loginFlow) startWithVerifier(w http.ResponseWriter, r *http.Request, verifier string) {
	state := loginBinding("state", verifier)
	// Each form owns its verifier, even when session expiry opens login in several tabs.
	http.SetCookie(w, &http.Cookie{Name: f.cookiePrefix + state, Value: verifier, Path: f.cookiePath,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: int(f.attemptLifetime.Seconds())})
	location := f.login.Config.AuthCodeURL(state,
		oauth2.S256ChallengeOption(verifier), oauth2.SetAuthURLParam("nonce", loginBinding("nonce", verifier)),
		oauth2.SetAuthURLParam("connector_id", "local"))
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, location, http.StatusSeeOther)
}

func localCallbackParameters(r *http.Request) (code, state string, ok bool) {
	q := r.URL.Query()
	codes, states := q["code"], q["state"]
	if len(codes) != 1 || codes[0] == "" || len(states) != 1 || len(states[0]) != base64.RawURLEncoding.EncodedLen(sha256.Size) {
		return "", "", false
	}
	_, err := base64.RawURLEncoding.Strict().DecodeString(states[0])
	return codes[0], states[0], err == nil
}

func (f loginFlow) finish(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	code, state, ok := localCallbackParameters(r)
	if !ok {
		f.deny(w, r)
		return
	}
	cookieName := f.cookiePrefix + state
	cookies := r.CookiesNamed(cookieName)
	if len(cookies) == 0 && f.retryURL != "" {
		http.Redirect(w, r, f.retryURL, http.StatusSeeOther)
		return
	}
	if len(cookies) != 1 || len(cookies[0].Value) != 43 ||
		subtle.ConstantTimeCompare([]byte(state), []byte(loginBinding("state", cookies[0].Value))) != 1 {
		f.deny(w, r)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: f.cookiePath, HttpOnly: true,
		Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	verified, err := f.login.Provider.ExchangeLocal(ctx, f.login.Config, code, cookies[0].Value,
		loginBinding("nonce", cookies[0].Value), f.login.Issuer)
	if err != nil {
		f.deny(w, r)
		return
	}
	session, token, err := f.issue(ctx, verified)
	if err != nil {
		f.deny(w, r)
		return
	}
	if err := web.SetSessionCookie(w, token, session.ExpiresAt); err != nil {
		web.WriteProblem(w, web.RequestID(r.Context()), err)
		return
	}
	http.Redirect(w, r, f.destination(session.Mode), http.StatusSeeOther)
}

func (f loginFlow) destination(mode string) string {
	switch mode {
	case "normal":
		if f.normalRedirect != "" {
			return f.normalRedirect
		}
		return projectsHome
	case "recovery_review":
		return "/recovery/"
	default:
		return f.redirect
	}
}

func (s SetupHTTP) issueBootstrapSession(ctx context.Context, verified identity.VerifiedIdentity) (auth.Session, string, error) {
	var session auth.Session
	var token string
	err := database.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		var id string
		err := tx.QueryRowContext(ctx, `SELECT u.id FROM bootstrap_administrator b
			JOIN users u ON u.id=b.user_id JOIN installations i ON i.id=b.installation_id
			WHERE b.installation_id=$1 AND b.user_id=$2 AND b.credential_ready=1
			AND i.state IN ('bootstrap','configuring') AND u.role='administrator'
			AND u.membership_state='active' AND u.credential_mode='local'`, s.InstallationID, verified.Subject).Scan(&id)
		if err != nil {
			return err
		}
		session, token, err = auth.NewSession(s.NewID(), id, "bootstrap_restricted", s.Now(), 30*time.Minute)
		if err != nil {
			return err
		}
		return auth.NewStore(s.DB).SaveSession(ctx, tx, session)
	})
	return session, token, err
}

func setupLoginDenied(w http.ResponseWriter, r *http.Request) {
	web.WriteProblem(w, web.RequestID(r.Context()), web.Problem{Status: 401, Code: "setup.sign_in_failed", Title: "Start local sign-in again"})
}

func (s SetupHTTP) sessionHandler() *web.SessionHandler {
	handler := web.NewSessionHandler(s.DB, s.Origin, &proxy.Registry{}, s.Now)
	lookup := handler.Lookup
	handler.Lookup = func(ctx context.Context, token string) (auth.Principal, error) {
		principal, err := lookup(ctx, token)
		if err != nil {
			return principal, err
		}
		if principal.Session.Mode != "bootstrap_restricted" ||
			(principal.InstallationState != "bootstrap" && principal.InstallationState != "configuring") {
			return auth.Principal{}, sql.ErrNoRows
		}
		principal.LocalBootstrap = true
		return principal, nil
	}
	return handler
}
