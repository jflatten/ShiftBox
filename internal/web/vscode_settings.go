package web

import (
	"context"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/http"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/guest"
)

// VSCodeSettingsHandlers scopes the settings.json object to the active session.
func VSCodeSettingsHandlers(db *sql.DB, origin string, now func() time.Time) (AuthorizedHandler, AuthorizedHandler) {
	read := AuthorizedHandler{
		DB: db, Origin: origin, Now: now,
		Route: ManagementRoute{Method: http.MethodGet, Path: "/account/vscode-settings", OperationID: "getVSCodeSettings", Action: "vscode.manage"},
		Resolve: func(_ context.Context, _ *sql.Tx, _ *http.Request, actor auth.Principal) (AuthorizationTarget, error) {
			return AuthorizationTarget{Action: "vscode.manage", Resource: auth.Resource{Type: "user", ID: actor.User.ID}}, nil
		},
		Apply: func(ctx context.Context, tx *sql.Tx, _ *http.Request, actor auth.Principal, _ AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
			var settings string
			if err := tx.QueryRowContext(ctx, "SELECT COALESCE(vscode_settings,'{}') FROM users WHERE id=$1", actor.User.ID).Scan(&settings); err != nil {
				return nil, err
			}
			return vscodeResponse(settings), nil
		},
	}
	update := read
	update.Route.Method, update.Route.OperationID = http.MethodPut, "updateVSCodeSettings"
	update.Apply = func(ctx context.Context, tx *sql.Tx, r *http.Request, actor auth.Principal, _ AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
		var object map[string]json.RawMessage
		err := jsonv2.UnmarshalRead(http.MaxBytesReader(nil, r.Body, guest.MaxVSCodeSettings), &object)
		var oversized *http.MaxBytesError
		tooLarge := Problem{Status: 413, Code: "request.too_large", Title: "VS Code settings must fit in 32 KiB"}
		if errors.As(err, &oversized) {
			return nil, tooLarge
		}
		if err != nil || object == nil {
			return nil, Problem{Status: 400, Code: "request.invalid_body", Title: "Enter a JSON object with unique setting names"}
		}
		data, err := json.Marshal(object)
		if err != nil {
			return nil, err
		}
		if len(data) > guest.MaxVSCodeSettings {
			return nil, tooLarge
		}
		if _, err := tx.ExecContext(ctx, "UPDATE users SET vscode_settings=$1 WHERE id=$2", string(data), actor.User.ID); err != nil {
			return nil, err
		}
		return vscodeResponse(string(data)), nil
	}
	return read, update
}

func vscodeResponse(settings string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(settings))
	})
}
