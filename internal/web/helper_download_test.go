package web_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jflatten/ShiftBox/internal/web"
)

// TestHelperDownload restricts fixed private installer files to eligible HTTPS
// browser sessions and serves the per-user PKG on the no-query macOS download.
func TestHelperDownload(t *testing.T) {
	db, now := readySSHWorkspace(t)
	const origin = "https://management.test"
	token := connectionGrantSession(t, db, now, "user", "helper-download")
	credential := issueWorkspaceSSHFixtureCredential(t, db, now, "user", "helper-download-proxy")
	request := func(handler http.Handler, base, query, cookie, bearer string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, base+"/api/v1/ssh/helper/download"+query, nil)
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: cookie})
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res
	}
	files := fstest.MapFS{
		"ShiftBox-Local-Helper.dmg":               {Data: []byte("native update only")},
		"ShiftBox-Local-Helper.pkg":               {Data: []byte("Mac installer")},
		"ShiftBox-Local-Helper-windows-x64.exe":   {Data: []byte("x64 fixture")},
		"ShiftBox-Local-Helper-windows-arm64.exe": {Data: []byte("ARM64 fixture")},
	}
	handler := web.NewWorkspaceSSHAPI(db, nil, nil, nil, func() time.Time { return now }, origin, files)
	for _, tc := range []struct{ query, filename, media string }{
		{"", "ShiftBox-Local-Helper.pkg", "application/octet-stream"},
		{"?target=macos", "ShiftBox-Local-Helper.pkg", "application/octet-stream"},
		{"?target=windows-x64", "ShiftBox-Local-Helper-windows-x64.exe", "application/octet-stream"},
		{"?target=windows-arm64", "ShiftBox-Local-Helper-windows-arm64.exe", "application/octet-stream"},
	} {
		res := request(handler, origin, tc.query, token, "")
		if res.Code != http.StatusOK || res.Body.String() != string(files[tc.filename].Data) ||
			res.Header().Get("Content-Type") != tc.media || res.Header().Get("Cache-Control") != "no-store" ||
			res.Header().Get("X-Content-Type-Options") != "nosniff" ||
			res.Header().Get("Content-Disposition") != `attachment; filename="`+tc.filename+`"` {
			t.Errorf("download %q = %d %v %q, want private %s attachment", tc.query, res.Code, res.Header(), res.Body.String(), tc.filename)
		}
	}
	for _, query := range []string{"?target=linux", "?target=", "?target=macos&target=macos", "?target=%zz"} {
		if res := request(handler, origin, query, token, ""); res.Code != http.StatusBadRequest {
			t.Errorf("download %q = %d, want 400", query, res.Code)
		}
	}
	// A missing installer must not expose the native updater image through the browser.
	delete(files, "ShiftBox-Local-Helper.pkg")
	if res := request(handler, origin, "?target=macos", token, ""); res.Code != http.StatusNotFound {
		t.Errorf("download with only a DMG = %d, want 404", res.Code)
	}
	delete(files, "ShiftBox-Local-Helper-windows-arm64.exe")
	if res := request(handler, origin, "?target=windows-arm64", token, ""); res.Code != http.StatusNotFound ||
		!strings.Contains(res.Body.String(), "Windows ARM64") {
		t.Errorf("missing ARM64 download = %d %q, want platform-specific 404", res.Code, res.Body.String())
	}
	restricted := connectionGrantSession(t, db, now, "user", "restricted-download")
	executeLifecycleFixture(t, db, "UPDATE sessions SET mode='password_change' WHERE id='restricted-download'")
	for _, tc := range []struct {
		name, base, cookie, bearer string
		want                       int
	}{
		{"signed out", origin, "", "", 401},
		{"helper credential", origin, "", credential, 401},
		{"password change required", origin, restricted, "", 403},
		{"plain HTTP", "http://management.test", token, "", 403},
	} {
		if res := request(handler, tc.base, "?target=windows-arm64", tc.cookie, tc.bearer); res.Code != tc.want {
			t.Errorf("download with %s = %d, want %d before asset lookup", tc.name, res.Code, tc.want)
		}
	}
}

// TestHelperDownloadsHiddenFromStatic makes the private-route check with all
// private artifacts present so a missing file cannot accidentally satisfy it.
func TestHelperDownloadsHiddenFromStatic(t *testing.T) {
	files := fstest.MapFS{"index.html": {Data: []byte("ShiftBox")}}
	for _, name := range []string{"ShiftBox-Local-Helper.dmg", "ShiftBox-Local-Helper.pkg", "ShiftBox-Local-Helper-windows-x64.exe", "ShiftBox-Local-Helper-windows-arm64.exe"} {
		files["_shiftbox/"+name] = &fstest.MapFile{Data: []byte("private")}
	}
	handler, err := web.NewStaticHandler(files)
	if err != nil {
		t.Fatal(err)
	}
	for name := range files {
		if !strings.HasPrefix(name, "_shiftbox/") {
			continue
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/"+name, nil))
		if res.Code != http.StatusNotFound {
			t.Errorf("GET /%s = %d, want 404", name, res.Code)
		}
	}
}
