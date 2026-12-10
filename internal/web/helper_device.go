package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/proxy"
)

var helperSignInRequired = Problem{Status: 403, Code: "helper.sign_in_required", Title: "Sign in with your organization to continue using this paired helper"}

func (s workspaceSSH) refreshDevice(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.TLS == nil || len(r.Header.Values("Origin")) != 0 {
		WriteProblem(w, RequestID(r.Context()), sshDenied)
		return
	}
	var input struct {
		RefreshToken     string `json:"refreshToken"`
		NextRefreshToken string `json:"nextRefreshToken"`
	}
	if err := DecodeJSON(w, r, &input, 4096); err != nil {
		WriteProblem(w, RequestID(r.Context()), err)
		return
	}
	var result auth.HelperTokens
	var replay bool
	err := database.Transaction(r.Context(), s.db, func(tx *sql.Tx) error {
		var err error
		result, err = auth.NewStore(s.db).RefreshHelperDevice(r.Context(), tx, input.RefreshToken, input.NextRefreshToken, s.now())
		replay = errors.Is(err, auth.ErrHelperReplay)
		// Commit replay revocation before denying the request.
		if replay {
			return nil
		}
		return err
	})
	if err == nil && replay {
		err = s.closeHelperConnections(result.DeviceID)
		if err == nil {
			err = sshSignIn
		}
	}
	if err != nil {
		if errors.Is(err, auth.ErrHelperPolicy) {
			err = sshDenied
		}
		writeSSHProblem(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func (s workspaceSSH) closeHelperConnections(id string) error {
	if id == "" || s.registry == nil {
		return errors.New("helper connection registry unavailable")
	}
	if err := s.registry.CloseMatching(func(scope proxy.Scope) bool { return scope.SessionID == id }); err != nil {
		return Problem{Status: 503, Code: "helper.closure_pending", Title: "Helper access revoked. Some connections are still closing."}
	}
	return nil
}

func (s workspaceSSH) pairedHelpers(origin string, route ManagementRoute) http.Handler {
	handler := AuthorizedHandler{
		DB: s.db, Origin: origin, Now: s.now, Route: route,
		Resolve: func(_ context.Context, _ *sql.Tx, _ *http.Request, p auth.Principal) (AuthorizationTarget, error) {
			return AuthorizationTarget{Action: route.Action, Resource: auth.Resource{Type: "workspace", OwnerID: p.User.ID}}, nil
		},
		Apply: s.listPairedHelpers,
	}
	if route.Method == http.MethodDelete {
		handler.Apply = s.revokePairedHelper
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil {
			WriteProblem(w, RequestID(r.Context()), sshDenied)
			return
		}
		handler.ServeHTTP(w, r)
	})
}

func (s workspaceSSH) listPairedHelpers(ctx context.Context, tx *sql.Tx, _ *http.Request, p auth.Principal, _ AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
	devices, err := auth.NewStore(s.db).ListHelperDevices(ctx, tx, p.User.ID, s.now())
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(struct {
			Helpers []auth.HelperDevice `json:"helpers"`
		}{devices})
	}), nil
}

func (s workspaceSSH) revokePairedHelper(ctx context.Context, tx *sql.Tx, r *http.Request, p auth.Principal, _ AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
	id := r.PathValue("deviceId")
	err := auth.NewStore(s.db).RevokeHelperDevice(ctx, tx, p.User.ID, id, s.now())
	if errors.Is(err, auth.ErrHelperCredential) {
		return nil, Problem{Status: 404, Code: "helper.not_found", Title: "Paired helper not found"}
	}
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := s.closeHelperConnections(id); err != nil {
			WriteProblem(w, RequestID(r.Context()), err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}), nil
}
