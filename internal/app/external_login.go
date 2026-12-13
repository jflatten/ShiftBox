package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/identity"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/web"
	"golang.org/x/oauth2"
)

const (
	externalResumeCookie  = "__Host-shiftbox_sso_resume"
	externalAttemptCookie = "__Host-shiftbox_external_login"
	externalStatePrefix   = "external."
	externalAttemptMaxAge = 5 * time.Minute
)

type externalLogin struct {
	db           *sql.DB
	installation string
	login        *SetupLogin
	registry     *proxy.Registry
	drafts       *externalConfiguration
	connector    func(context.Context) (identity.ConnectorIdentity, error)
	now          func() time.Time
	newID        func() string
	stateKey     [32]byte
}

type externalAttempt struct {
	verifier, connectorID, issuerBinding, sessionID, nonce string
	testID                                                 string
	startedAt                                              time.Time
	destination                                            string
}

func (f externalLogin) begin(w http.ResponseWriter, connector identity.ConnectorIdentity, sessionID, destination string) (string, time.Time) {
	verifier := oauth2.GenerateVerifier()
	now := f.now().Truncate(time.Second)
	expires := now.Add(externalAttemptMaxAge)
	value := strings.Join([]string{
		verifier, connector.BrokerID(), loginBinding("issuer", connector.Issuer), sessionID, strconv.FormatInt(now.Unix(), 10),
	}, ":")
	if destination == helperResume && sessionID == "" {
		value += ":helper"
	} else if web.ValidUUID(sessionID) && renewalPage(destination) {
		value += ":" + destination
	}
	value += ":" + f.signAttempt(value)
	http.SetCookie(w, &http.Cookie{Name: externalAttemptCookie, Value: value, Path: "/", HttpOnly: true,
		Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: int(externalAttemptMaxAge.Seconds())})
	cfg := f.login.Config
	cfg.Scopes = append(append([]string(nil), cfg.Scopes...), "email", "profile")
	location := cfg.AuthCodeURL(externalStatePrefix+loginBinding("state", value),
		oauth2.S256ChallengeOption(verifier), oauth2.SetAuthURLParam("nonce", loginBinding("nonce", value)),
		oauth2.SetAuthURLParam("connector_id", connector.BrokerID()), oauth2.SetAuthURLParam("prompt", "login"))
	return location, expires
}

// Only restore management pages. Never retain query values, action URLs or origins.
func renewalPage(path string) bool {
	switch path {
	case "/account/", "/account/helper/", "/audit/", "/groups/", "/infrastructure/",
		"/integrations/", "/notices/", "/settings/", "/users/", "/workspaces/":
		return true
	}
	return false
}

func (f externalLogin) signAttempt(value string) string {
	mac := hmac.New(sha256.New, f.stateKey[:])
	mac.Write([]byte(value))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (f externalLogin) readAttempt(r *http.Request) (externalAttempt, bool) {
	cookies := r.CookiesNamed(externalAttemptCookie)
	query := r.URL.Query()
	state := query["state"]
	if len(cookies) != 1 || len(state) != 1 {
		return externalAttempt{}, false
	}
	value := cookies[0].Value
	separator := strings.LastIndexByte(value, ':')
	if separator < 0 || !hmac.Equal([]byte(value[separator+1:]), []byte(f.signAttempt(value[:separator]))) {
		return externalAttempt{}, false
	}
	if subtle.ConstantTimeCompare([]byte(state[0]), []byte(externalStatePrefix+loginBinding("state", value))) != 1 {
		return externalAttempt{}, false
	}
	parts := strings.Split(value[:separator], ":")
	destination := projectsHome
	if len(parts) == 6 {
		switch {
		case parts[3] == "" && parts[5] == "helper":
			destination = helperResume
		case web.ValidUUID(parts[3]) && renewalPage(parts[5]):
			destination = parts[5]
		default:
			return externalAttempt{}, false
		}
	} else if len(parts) != 5 {
		return externalAttempt{}, false
	}
	if len(parts[0]) != 43 || parts[1] == "" || len(parts[2]) != 43 {
		return externalAttempt{}, false
	}
	testID := ""
	if id, test := strings.CutPrefix(parts[3], "test-"); test {
		testID = id
		if !web.ValidUUID(testID) {
			return externalAttempt{}, false
		}
	} else if parts[3] != "" && !web.ValidUUID(parts[3]) {
		return externalAttempt{}, false
	}
	hasCode := len(query["code"]) == 1 && query.Get("code") != "" && !query.Has("error")
	hasError := parts[3] != "" && len(query["error"]) == 1 && query.Get("error") != "" && !query.Has("code")
	if !hasCode && !hasError {
		return externalAttempt{}, false
	}
	seconds, err := strconv.ParseInt(parts[4], 10, 64)
	start := time.Unix(seconds, 0)
	if err != nil || seconds <= 0 || start.After(f.now()) || !f.now().Before(start.Add(externalAttemptMaxAge)) {
		return externalAttempt{}, false
	}
	return externalAttempt{verifier: parts[0], connectorID: parts[1], issuerBinding: parts[2], sessionID: parts[3],
		testID: testID, startedAt: start, nonce: loginBinding("nonce", value), destination: destination}, true
}

func (f externalLogin) start(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	connector, err := f.connector(r.Context())
	if err != nil {
		externalSignInError(w, r, err)
		return
	}
	sessionID, destination := "", normalLoginDestination(r)
	if r.URL.Query().Get("resume") == "1" {
		// A different tab may already have signed in. Never replace a current session.
		if _, err := web.SessionToken(r); err == nil {
			http.Redirect(w, r, projectsHome, http.StatusSeeOther)
			return
		}
		sessionID = f.expiredSession(r)
		if sessionID == "" {
			http.Redirect(w, r, "/auth/login#session-expired", http.StatusSeeOther)
			return
		}
		destination = r.URL.Query().Get("return")
	}
	location, _ := f.begin(w, connector, sessionID, destination)
	http.Redirect(w, r, location, http.StatusSeeOther)
}

func (f externalLogin) finish(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	attempt, ok := f.readAttempt(r)
	if !ok {
		externalSignInError(w, r, identity.ErrInvalidIdentity)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if attempt.testID != "" {
		// Server-side consumption expires the result. A late test callback must never
		// clear the cookie of a newer browser attempt in another tab.
		f.receiveDraftReturn(ctx, attempt, r.URL.Query().Get("code"))
		http.Redirect(w, r, "/settings/?section=external&test=1", http.StatusSeeOther)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: externalAttemptCookie, Path: "/", HttpOnly: true,
		Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	if reason := r.URL.Query().Get("error"); reason != "" {
		http.Redirect(w, r, ExternalLoginFallback(reason), http.StatusSeeOther)
		return
	}
	connector, err := f.connector(ctx)
	if err != nil || connector.BrokerID() != attempt.connectorID || loginBinding("issuer", connector.Issuer) != attempt.issuerBinding {
		externalSignInError(w, r, identity.ErrInvalidIdentity)
		return
	}
	verified, err := f.login.Provider.ExchangeExternal(ctx, f.login.Config, r.URL.Query().Get("code"), attempt.verifier, attempt.nonce, connector, attempt.startedAt)
	if err != nil {
		if attempt.sessionID != "" {
			http.Redirect(w, r, "/auth/login#organization-denied", http.StatusSeeOther)
			return
		}
		externalSignInError(w, r, err)
		return
	}
	var session auth.Session
	var token string
	if attempt.sessionID == "" {
		session, token, err = issueExternalSession(ctx, f.db, f.installation, verified, f.now(), f.newID)
	} else {
		session, token, err = reauthorizeExternalSession(ctx, f.db, f.registry, attempt.sessionID, verified, f.now(), f.newID)
	}
	if err != nil {
		if attempt.sessionID != "" {
			http.Redirect(w, r, "/auth/login#organization-denied", http.StatusSeeOther)
			return
		}
		externalSignInError(w, r, err)
		return
	}
	if err := web.SetSessionCookie(w, token, session.ExpiresAt); err != nil {
		web.WriteProblem(w, web.RequestID(ctx), err)
		return
	}
	// This signed hint can select a previous identity for a new login, never
	// authenticate a request. Only the session cookie grants access.
	http.SetCookie(w, f.resumeCookie(session))
	destination := projectsHome
	if session.Mode == "normal" {
		destination = attempt.destination
	}
	http.Redirect(w, r, destination, http.StatusSeeOther)
}

func (f externalLogin) reauthorizationHandler(origin string) web.AuthorizedHandler {
	return web.AuthorizedHandler{
		DB: f.db, Origin: origin, Now: f.now,
		Route: web.ManagementRoute{Method: http.MethodPost, Path: "/session/external-reauthorization", OperationID: "beginExternalReauthorization", Action: "session.external_reauthorize"},
		Resolve: func(context.Context, *sql.Tx, *http.Request, auth.Principal) (web.AuthorizationTarget, error) {
			return web.AuthorizationTarget{Action: "session.external_reauthorize"}, nil
		},
		Apply: func(_ context.Context, _ *sql.Tx, _ *http.Request, principal auth.Principal, _ web.AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				connector, err := f.connector(r.Context())
				if err != nil {
					web.WriteProblem(w, web.RequestID(r.Context()), web.Problem{Status: 503, Code: "auth.external_unavailable", Title: "Organizational sign-in is unavailable"})
					return
				}
				location, expires := f.begin(w, connector, principal.Session.ID, r.Header.Get("X-ShiftBox-Return-Path"))
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(struct {
					AuthorizationURL string    `json:"authorizationUrl"`
					ExpiresAt        time.Time `json:"expiresAt"`
				}{location, expires})
			}), nil
		},
	}
}

func externalSignInError(w http.ResponseWriter, r *http.Request, err error) {
	problem := web.Problem{Status: 401, Code: "auth.sign_in_failed", Title: "Organizational sign-in could not be completed"}
	if errors.Is(err, errMembershipPending) {
		problem = web.Problem{Status: 403, Code: "auth.membership_pending", Title: "Your membership is awaiting administrator approval"}
	}
	web.WriteProblem(w, web.RequestID(r.Context()), problem)
}

func (f externalLogin) resumeCookie(session auth.Session) *http.Cookie {
	return &http.Cookie{Name: externalResumeCookie, Value: session.ID + "." + f.signAttempt("resume:"+session.ID), Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, Expires: session.ExpiresAt.Add(24 * time.Hour)}
}

func (f externalLogin) expiredSession(r *http.Request) string {
	cookies := r.CookiesNamed(externalResumeCookie)
	if len(cookies) != 1 {
		return ""
	}
	id, signature, ok := strings.Cut(cookies[0].Value, ".")
	if !ok || !web.ValidUUID(id) || !hmac.Equal([]byte(signature), []byte(f.signAttempt("resume:"+id))) {
		return ""
	}
	ctx := r.Context()
	var p auth.Principal
	err := database.Transaction(ctx, f.db, func(tx *sql.Tx) error {
		var err error
		p, err = auth.NewStore(f.db).PrincipalForSession(ctx, tx, id)
		return err
	})
	now := f.now()
	if err != nil || now.Before(p.Session.ExpiresAt) || !now.Before(p.Session.ExpiresAt.Add(24*time.Hour)) || !canResumeSSO(p, now) {
		return ""
	}
	return id
}

// SilentConnector identifies an automatic browser handoff. It grants no access.
// Dex still validates its own state and the controller validates the signed callback.
func (login *SetupLogin) SilentConnector(r *http.Request) string {
	if login == nil || login.external == nil {
		return ""
	}
	cookies := r.CookiesNamed(externalAttemptCookie)
	if len(cookies) != 1 {
		return ""
	}
	value := cookies[0].Value
	last := strings.LastIndexByte(value, ':')
	if last < 0 || !hmac.Equal([]byte(value[last+1:]), []byte(login.external.signAttempt(value[:last]))) {
		return ""
	}
	parts := strings.Split(value[:last], ":")
	if len(parts) < 5 || !web.ValidUUID(parts[3]) {
		return ""
	}
	return parts[1]
}

// ExternalLoginFallback uses only fixed messages. Provider descriptions never enter the page.
func ExternalLoginFallback(reason string) string {
	switch reason {
	case "login_required", "interaction_required", "consent_required", "account_selection_required":
		return "/auth/login#organization-login"
	case "access_denied":
		return "/auth/login#organization-denied"
	default:
		return "/auth/login#sign-in-retry"
	}
}
