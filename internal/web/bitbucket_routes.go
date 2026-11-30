package web

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/jflatten/ShiftBox/internal/audit"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/identity"
)

// BitbucketHandlers uses the same session, CSRF, permission and transaction
// boundaries as the other management settings and personal account operations.
func BitbucketHandlers(db *sql.DB, origin string, now func() time.Time, b *identity.Bitbucket) map[string]AuthorizedHandler {
	handlers := make(map[string]AuthorizedHandler)
	for _, route := range ManagementRoutes() {
		switch route.OperationID {
		case "getBitbucketSettings", "saveBitbucketSettings", "disableBitbucketSettings", "getBitbucketAuthorization", "beginBitbucketAuthorization", "revokeBitbucketAuthorization":
		default:
			continue
		}
		h := AuthorizedHandler{DB: db, Origin: origin, Now: now, Route: route}
		h.Resolve = func(_ context.Context, _ *sql.Tx, _ *http.Request, actor auth.Principal) (AuthorizationTarget, error) {
			target := auth.Resource{Type: "user", ID: actor.User.ID}
			if route.Action == "infrastructure.manage" {
				target = auth.Resource{Type: "installation", ID: actor.InstallationID}
			}
			return AuthorizationTarget{Action: route.Action, Resource: target}, nil
		}
		h.Apply = func(ctx context.Context, tx *sql.Tx, r *http.Request, actor auth.Principal, target AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
			if b == nil {
				return nil, BitbucketProblem(identity.ErrBitbucketDisabled)
			}
			var view any
			var err error
			switch route.OperationID {
			case "getBitbucketSettings":
				view, err = b.Settings(ctx, tx)
			case "saveBitbucketSettings":
				var input struct {
					ClientID     string `json:"clientId"`
					ClientSecret string `json:"clientSecret"`
				}
				if err := DecodeJSON(nil, r, &input, 8192); err != nil {
					return nil, err
				}
				if err := b.SaveSettings(ctx, tx, input.ClientID, input.ClientSecret); err != nil {
					return nil, BitbucketProblem(err)
				}
				view, err = b.Settings(ctx, tx)
			case "disableBitbucketSettings":
				if err := b.Disable(ctx, tx); err != nil {
					return nil, BitbucketProblem(err)
				}
				view, err = b.Settings(ctx, tx)
			case "getBitbucketAuthorization":
				view, err = b.AuthorizationViewInTx(ctx, tx, actor.User.ID)
			case "beginBitbucketAuthorization":
				view, err = b.Begin(ctx, tx, actor.User.ID)
			case "revokeBitbucketAuthorization":
				err = b.Disconnect(ctx, tx, actor.User.ID)
			}
			if err != nil {
				return nil, BitbucketProblem(err)
			}
			if r.Method != http.MethodGet {
				_, err = audit.Append(ctx, tx, audit.Event{OccurredAt: now(), ActorType: "user", ActorID: actor.User.ID, Action: "bitbucket." + route.OperationID,
					ResourceType: target.Resource.Type, ResourceID: target.Resource.ID, Outcome: "allowed", ReasonCode: "authorized"})
				if err != nil {
					return nil, err
				}
			}
			if route.OperationID == "revokeBitbucketAuthorization" {
				return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }), nil
			}
			reply := noticeJSON(http.StatusOK, view, "")
			if start, ok := view.(identity.BitbucketAuthorizationStart); ok {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					bitbucketConsentCookie(w, start.BrowserState, 600)
					reply.ServeHTTP(w, r)
				}), nil
			}
			return reply, nil
		}
		handlers[route.OperationID] = h
	}
	return handlers
}

// The dedicated host-only cookie binds the cross-site return to the browser
// that initiated consent. The regular ShiftBox session remains SameSite=Strict.
const bitbucketCookieName = "__Host-shiftbox_bitbucket_consent"

func bitbucketConsentCookie(w http.ResponseWriter, state string, seconds int) {
	http.SetCookie(w, &http.Cookie{Name: bitbucketCookieName, Value: state, Secure: true, HttpOnly: true,
		Path: "/", SameSite: http.SameSiteLaxMode, MaxAge: seconds})
}

func bitbucketBrowserMatches(r *http.Request, state string) bool {
	cookies := r.CookiesNamed(bitbucketCookieName)
	return state != "" && len(cookies) == 1 && subtle.ConstantTimeCompare([]byte(cookies[0].Value), []byte(state)) == 1
}

// BitbucketCallback is served on the configured HTTPS management origin. The
// single-use state links the OAuth exchange to the requesting ShiftBox user.
func BitbucketCallback(origin string, b *identity.Bitbucket) http.Handler {
	configured, _ := url.Parse(origin)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			WriteProblem(w, RequestID(r.Context()), Problem{Status: 405, Code: "request.method_not_allowed", Title: "Method not allowed"})
			return
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		if configured == nil || configured.Scheme != "https" || r.TLS == nil || r.Host != configured.Host || err != nil ||
			len(query["state"]) != 1 || len(query["code"]) != 1 || query.Has("error") || !bitbucketBrowserMatches(r, query.Get("state")) {
			WriteProblem(w, RequestID(r.Context()), BitbucketProblem(identity.ErrBitbucketState))
			return
		}
		bitbucketConsentCookie(w, "", -1)
		if err := b.Complete(r.Context(), query.Get("state"), query.Get("code")); err != nil {
			WriteProblem(w, RequestID(r.Context()), BitbucketProblem(err))
			return
		}
		w.Header().Set("Location", "/account/")
		w.WriteHeader(http.StatusSeeOther)
	})
}

// BitbucketProblem translates provider failures into recovery actions without
// exposing upstream response bodies or private repository existence.
func BitbucketProblem(err error) error {
	switch {
	case errors.Is(err, identity.ErrBitbucketDisabled):
		return Problem{Status: 503, Code: "git.unavailable", Title: "Bitbucket integration is disabled", Detail: "Ask an administrator to configure Bitbucket Cloud in Integrations."}
	case errors.Is(err, identity.ErrBitbucketReconnect):
		return Problem{Status: 409, Code: "git.reconnect_required", Title: "Connect or reconnect your Bitbucket account", Detail: "Open Account to authorize Bitbucket Cloud, then try again."}
	case errors.Is(err, identity.ErrBitbucketRepositoryDenied):
		return Problem{Status: 403, Code: "git.repository_denied", Title: "Bitbucket repository is missing or inaccessible", Detail: "Check the project repository URL or request read access in Bitbucket."}
	case errors.Is(err, identity.ErrBitbucketState):
		return Problem{Status: 400, Code: "git.invalid_state", Title: "Bitbucket authorization did not complete", Detail: "Return to Account and start a new connection."}
	case errors.Is(err, identity.ErrBitbucketScope):
		return Problem{Status: 400, Code: "git.consumer_scope", Title: "Check Bitbucket consumer permissions", Detail: "Ask an administrator to configure only repository write access, then reconnect."}
	case errors.Is(err, identity.ErrBitbucketSettings):
		return Problem{Status: 400, Code: "git.consumer_credentials", Title: "Check the Bitbucket consumer key and secret", Detail: "An administrator can update the registration in Integrations."}
	case errors.Is(err, identity.ErrBitbucketUnavailable):
		return Problem{Status: 502, Code: "git.validation_unavailable", Title: "Could not reach or verify Bitbucket Cloud", Detail: "Retry when Bitbucket is available.", Retryable: true}
	default:
		return err
	}
}
