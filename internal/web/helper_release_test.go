package web_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jflatten/ShiftBox/internal/web"
)

// A paired native client can read the fixed private image, but each read must
// independently authorize the approving browser session before opening the file.
func TestNativeMacReleaseReads(t *testing.T) {
	db, now := readySSHWorkspace(t)
	const origin = "https://management.test"
	const prefix = "/api/v1/ssh/helper/macos/"
	const image = "ShiftBox-Local-Helper.dmg"
	const descriptor = "macos-helper-release.json"
	data := []byte("private package fixture")
	metadata := fmt.Sprintf(`{"release":"v1.4.0-rc.2","build":42,"protocol":1,"architectures":["arm64"],"minimumMacOS":"13.0","sizeBytes":%d,"sha256":"%x","sourceRevision":"%s"}`, len(data), sha256.Sum256(data), strings.Repeat("a", 40))
	files := fstest.MapFS{image: {Data: data}, descriptor: {Data: []byte(metadata)}}
	bearer := issueWorkspaceSSHFixtureCredential(t, db, now, "user", "mac-native-session")
	cookie := connectionGrantSession(t, db, now, "user", "mac-browser-session")
	request := func(base, path, token, browserCookie, browserOrigin string) *httptest.ResponseRecorder {
		// Each handler gets the current immutable asset fixture, as after a rollout.
		handler := web.NewWorkspaceSSHAPI(db, nil, nil, nil, func() time.Time { return now }, origin, files)
		req := httptest.NewRequest(http.MethodGet, base+prefix+path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if browserCookie != "" {
			req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: browserCookie})
		}
		if browserOrigin != "" {
			req.Header.Set("Origin", browserOrigin)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res
	}
	for _, path := range []string{"release", "package"} {
		res := request(origin, path, bearer, "", "")
		if res.Code != 200 || res.Header().Get("Cache-Control") != "no-store" || res.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s = %d %v", path, res.Code, res.Header())
		}
		if path == "package" {
			if res.Body.String() != string(data) || res.Header().Get("Content-Type") != "application/x-apple-diskimage" || res.Header().Get("Content-Disposition") != `attachment; filename="ShiftBox-Local-Helper.dmg"` {
				t.Errorf("package = %v %q", res.Header(), res.Body.String())
			}
		} else {
			var release struct {
				ControllerVersion string
				HelperProtocols   struct{ Min, Max int }
				Package           struct {
					Release, SHA256 string
					Build, Protocol int
					SizeBytes       int64
				}
			}
			if err := json.Unmarshal(res.Body.Bytes(), &release); err != nil || release.ControllerVersion == "" || release.HelperProtocols.Min != 1 || release.HelperProtocols.Max != 1 || release.Package.Release != "v1.4.0-rc.2" || release.Package.Build != 42 || release.Package.Protocol != 1 || release.Package.SizeBytes != int64(len(data)) || release.Package.SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) {
				t.Errorf("release = %q", res.Body.String())
			}
		}
		for _, tc := range []struct {
			name, base, token, cookie, origin string
			status                            int
		}{
			{"anonymous", origin, "", "", "", 401}, {"browser cookie", origin, "", cookie, "", 401}, {"browser Origin", origin, bearer, "", origin, 403}, {"plaintext", "http://management.test", bearer, "", "", 403},
		} {
			if res := request(tc.base, path, tc.token, tc.cookie, tc.origin); res.Code != tc.status {
				t.Errorf("%s/%s = %d, want %d", path, tc.name, res.Code, tc.status)
			}
		}
	}
	if res := request(origin, "ShiftBox-Local-Helper.dmg", bearer, "", ""); res.Code != 404 {
		t.Errorf("filename route = %d", res.Code)
	}
	for _, invalid := range []string{"missing image", "missing descriptor", "malformed descriptor"} {
		files[image] = &fstest.MapFile{Data: data}
		files[descriptor] = &fstest.MapFile{Data: []byte(metadata)}
		switch invalid {
		case "missing image":
			delete(files, image)
		case "missing descriptor":
			delete(files, descriptor)
		default:
			files[descriptor].Data = []byte(`{"build":0,"url":"https://other.test/file"}`)
		}
		res := request(origin, "release", bearer, "", "")
		var release struct{ Package json.RawMessage }
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &release) != nil || string(release.Package) != "null" {
			t.Errorf("%s release = %d %q", invalid, res.Code, res.Body.String())
		}
		if res := request(origin, "package", bearer, "", ""); res.Code != 404 {
			t.Errorf("%s package = %d", invalid, res.Code)
		}
	}
	files[image] = &fstest.MapFile{Data: data}
	files[descriptor] = &fstest.MapFile{Data: []byte(metadata)}
	if res := request(origin, "release", bearer, "", ""); res.Code != 200 {
		t.Fatalf("pre-revocation release = %d", res.Code)
	}
	// The approving session is still valid while installation policy blocks access.
	executeLifecycleFixture(t, db, "UPDATE installations SET state='blocked'")
	if res := request(origin, "package", bearer, "", ""); res.Code != 403 {
		t.Errorf("policy-denied package = %d, want 403", res.Code)
	}
	executeLifecycleFixture(t, db, "UPDATE installations SET state='active'")
	executeLifecycleFixture(t, db, "UPDATE sessions SET revoked_at='2026-11-14T00:00:00Z' WHERE id='mac-native-session'")
	if res := request(origin, "package", bearer, "", ""); res.Code != 401 {
		t.Errorf("package after logout = %d", res.Code)
	}
}

// A known descriptor path cannot expose release metadata through static assets.
func TestNativeMacDescriptorPrivate(t *testing.T) {
	const path = "_shiftbox/macos-helper-release.json"
	files := fstest.MapFS{"index.html": {Data: []byte("ShiftBox")}, path: {Data: []byte("private")}}
	handler, err := web.NewStaticHandler(files)
	if err != nil {
		t.Fatal(err)
	}
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/"+path, nil))
	if res.Code != 404 {
		t.Errorf("static descriptor status = %d", res.Code)
	}
}
