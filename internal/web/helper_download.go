package web

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"time"

	"github.com/jflatten/ShiftBox/internal/auth"
)

// Installer paths never come from the request. The browser can only select one
// of the attachments built into this controller.
type helperInstaller struct{ filename, mediaType, platform string }

var helperInstallers = map[string]helperInstaller{
	"macos":         {"ShiftBox-Local-Helper.dmg", "application/x-apple-diskimage", "macOS"},
	"windows-x64":   {"ShiftBox-Local-Helper-windows-x64.exe", "application/octet-stream", "Windows x64"},
	"windows-arm64": {"ShiftBox-Local-Helper-windows-arm64.exe", "application/octet-stream", "Windows ARM64"},
}

func helperDownloadHandler(db *sql.DB, origin string, now func() time.Time, route ManagementRoute, files fs.FS) http.Handler {
	download := AuthorizedHandler{
		DB: db, Origin: origin, Now: now, Route: route,
		Resolve: func(_ context.Context, _ *sql.Tx, _ *http.Request, principal auth.Principal) (AuthorizationTarget, error) {
			resource := auth.Resource{Type: "workspace", OwnerID: principal.User.ID}
			return AuthorizationTarget{Action: route.Action, Resource: resource}, nil
		},
		Apply: func(_ context.Context, _ *sql.Tx, _ *http.Request, _ auth.Principal, _ AuthorizationTarget, _ auth.Decision) (http.Handler, error) {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				serveHelperInstaller(w, r, files)
			}), nil
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil {
			WriteProblem(w, RequestID(r.Context()), sshDenied)
			return
		}
		download.ServeHTTP(w, r)
	})
}

func serveHelperInstaller(w http.ResponseWriter, r *http.Request, files fs.FS) {
	// ParseQuery reports invalid escapes. URL.Query would silently drop the
	// malformed parameter and accidentally select the legacy Mac download.
	query, err := url.ParseQuery(r.URL.RawQuery)
	target := "macos"
	if values, supplied := query["target"]; supplied {
		target = ""
		if len(values) == 1 {
			target = values[0]
		}
	}
	installer, ok := helperInstallers[target]
	if err != nil || !ok {
		WriteProblem(w, RequestID(r.Context()), Problem{Status: http.StatusBadRequest, Code: "ssh.invalid_helper_target", Title: "Choose one supported helper platform"})
		return
	}
	serveFixedInstaller(w, r, files, installer)
}

func serveFixedInstaller(w http.ResponseWriter, r *http.Request, files fs.FS, installer helperInstaller) {
	missing := Problem{Status: http.StatusNotFound, Code: "ssh.helper_unavailable", Title: "The " + installer.platform + " helper is unavailable on this installation"}
	if files == nil {
		WriteProblem(w, RequestID(r.Context()), missing)
		return
	}
	file, err := http.FS(files).Open("/" + installer.filename)
	if errors.Is(err, fs.ErrNotExist) {
		WriteProblem(w, RequestID(r.Context()), missing)
		return
	}
	if err != nil {
		WriteProblem(w, RequestID(r.Context()), err)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		WriteProblem(w, RequestID(r.Context()), err)
		return
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		WriteProblem(w, RequestID(r.Context()), missing)
		return
	}
	w.Header().Set("Content-Type", installer.mediaType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+installer.filename+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, installer.filename, time.Time{}, file)
}
