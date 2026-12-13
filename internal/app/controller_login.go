package app

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/identity"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/web"
)

const (
	projectsHome = "/templates/"
	helperResume = "/account/helper/?resume=1"
)

// These entry points accept only one named destination. Each login attempt
// records its choice before leaving ShiftBox for the identity provider.
func normalLoginDestination(r *http.Request) string {
	values := r.URL.Query()["return"]
	if len(values) == 1 {
		switch values[0] {
		case "helper":
			return helperResume
		case "local-mfa":
			return localMFASettings
		}
	}
	return projectsHome
}

// NewActiveLoginHandler serves local Dex sign-in for the active installation.
// It requires direct HTTPS on the configured management callback host.
func NewActiveLoginHandler(db *sql.DB, installation string, login *SetupLogin, now func() time.Time, newID func() string) (http.Handler, error) {
	return activeLoginHandler(db, installation, login, nil, now, newID)
}

// NewActiveIdentityHandlers supplies the external browser endpoints and the
// guarded reauthorization entry point alongside the local Dex sign-in.
func NewActiveIdentityHandlers(db *sql.DB, installation string, login *SetupLogin, registry *proxy.Registry,
	connector func(context.Context) (identity.ConnectorIdentity, error), now func() time.Time, newID func() string,
) (http.Handler, web.AuthorizedHandler, error) {
	if registry == nil || connector == nil {
		return nil, web.AuthorizedHandler{}, errors.New("external sign-in is incompletely wired")
	}
	f := externalLogin{db: db, installation: installation, login: login, registry: registry, connector: connector, now: now, newID: newID}
	rand.Read(f.stateKey[:])
	handler, err := activeLoginHandler(db, installation, login, &f, now, newID)
	if err != nil {
		return nil, web.AuthorizedHandler{}, err
	}
	origin := strings.TrimSuffix(login.Config.RedirectURL, "/auth/callback")
	return handler, f.reauthorizationHandler(origin), nil
}

func activeLoginHandler(db *sql.DB, installation string, login *SetupLogin, external *externalLogin, now func() time.Time, newID func() string) (http.Handler, error) {
	if db == nil || installation == "" || login == nil || login.Provider == nil || now == nil || newID == nil {
		return nil, errors.New("active sign-in is incompletely wired")
	}
	callback, err := url.Parse(login.Config.RedirectURL)
	if err != nil || callback.Scheme != "https" || callback.Hostname() == "" || callback.User != nil ||
		callback.Path != "/auth/callback" || callback.RawPath != "" || callback.RawQuery != "" ||
		callback.ForceQuery || callback.Fragment != "" {
		return nil, errors.New("active sign-in requires a management HTTPS callback")
	}
	flow := loginFlow{
		login: login, cookiePrefix: "__Host-shiftbox_login-", cookiePath: "/", redirect: "/",
		// Keep the browser binding for the managed Dex authorization request's default lifetime.
		attemptLifetime: 24 * time.Hour,
		retryURL:        "/auth/login#sign-in-retry",
		deny: func(w http.ResponseWriter, r *http.Request) {
			web.WriteProblem(w, web.RequestID(r.Context()), web.Problem{
				Status: http.StatusUnauthorized, Code: "auth.sign_in_failed", Title: "Sign-in could not be completed",
			})
		},
	}
	mfa := newLocalMFA(db, installation, login, now, newID)
	login.localMFA = mfa
	login.external = external
	login.BindMFARequest, login.MFAAccess = mfa.bindRequest, mfa.nativeAccess
	mux := http.NewServeMux()
	mux.HandleFunc("GET /auth/login", func(w http.ResponseWriter, r *http.Request) {
		// Dex shows the optional external action alongside the local form.
		mfa.startLogin(w, r, flow)
	})
	mux.HandleFunc("GET /auth/callback", func(w http.ResponseWriter, r *http.Request) {
		if external != nil && strings.HasPrefix(r.URL.Query().Get("state"), externalStatePrefix) {
			external.finish(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Query().Get("state"), policyStatePrefix) {
			mfa.finishChange(w, r)
			return
		}
		mfa.finishLogin(w, r, flow, newID)
	})
	if external != nil {
		mux.HandleFunc("GET /auth/external", external.start)
		mux.HandleFunc("GET /auth/options", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			var label string
			err := db.QueryRowContext(r.Context(), "SELECT label FROM external_connector WHERE installation_id=$1", installation).Scan(&label)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				web.WriteProblem(w, web.RequestID(r.Context()), externalConfigUnavailable())
				return
			}
			localMFAResponse(map[string]string{"label": label}).ServeHTTP(w, r)
		})
	}
	return web.WithRequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || r.Host != callback.Host {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusMisdirectedRequest)
			return
		}
		mux.ServeHTTP(w, r)
	})), nil
}

type localLoginProof struct {
	totp    bool
	started time.Time
}

// Compare parsed instants because RFC3339Nano omits trailing fractional zeros.
func localLoginAfterReset(started time.Time, cutoff sql.NullString) bool {
	if started.IsZero() {
		return false
	}
	if !cutoff.Valid {
		return true
	}
	completed, err := time.Parse(time.RFC3339Nano, cutoff.String)
	return err == nil && started.After(completed)
}

func issueControllerSession(ctx context.Context, db *sql.DB, installation, subject string, now time.Time, newID func() string, proof localLoginProof) (auth.Session, string, error) {
	var session auth.Session
	var token string
	err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
		// Serialize session admission with both policy activation and reset intent.
		if _, err := tx.ExecContext(ctx, "UPDATE installations SET version=version WHERE id=$1", installation); err != nil {
			return err
		}
		var state, policy string
		var cutoff sql.NullString
		var passwordChange bool
		err := tx.QueryRowContext(ctx, `SELECT i.state,u.must_change_password,i.local_mfa_mode,u.mfa_reset_at
			FROM users u CROSS JOIN installations i
			WHERE i.id=$1 AND u.id=$2 AND u.credential_mode='local' AND u.membership_state='active' AND u.mfa_reset_pending=0
			AND ((i.state='active' AND u.role IN ('administrator','member'))
				OR (i.state='recovery' AND u.role='administrator' AND u.must_change_password=0))`,
			installation, subject).Scan(&state, &passwordChange, &policy, &cutoff)
		if err != nil {
			return err
		}
		if proof.totp != (policy == "required") || proof.started.After(now) || !localLoginAfterReset(proof.started, cutoff) {
			return errors.New("local sign-in attempt is no longer valid")
		}
		mode := "normal"
		switch {
		case state == "recovery":
			mode = "recovery_review"
		case passwordChange:
			mode = "password_change"
		}
		lifetime := 30 * time.Minute
		if state == "active" {
			lifetime, err = managementSessionLifetime(ctx, tx, installation)
			if err != nil {
				return err
			}
		}
		session, token, err = auth.NewSession(newID(), subject, mode, now, lifetime)
		if err != nil {
			return err
		}
		if err := auth.NewStore(db).SaveSession(ctx, tx, session); err != nil {
			return err
		}
		if proof.totp {
			_, err = tx.ExecContext(ctx, "UPDATE sessions SET local_totp_verified=1 WHERE id=$1", session.ID)
		}
		return err
	})
	return session, token, err
}

func managementSessionLifetime(ctx context.Context, tx *sql.Tx, installation string) (time.Duration, error) {
	timeout, err := auth.ReadSessionTimeout(ctx, tx, installation)
	if err != nil {
		return 0, err
	}
	lifetime, valid := timeout.Duration()
	if !valid {
		return 0, errors.New("invalid management session timeout")
	}
	return lifetime, nil
}
