//go:build shiftbox_ui

package main

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"debug/pe"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/web"
)

// TestEmbeddedHelperInstallers checks the private assets in the actual compiled
// export. The image build checks the asset hashes and source revision before embedding them.
func TestEmbeddedHelperInstallers(t *testing.T) {
	if os.Getenv("SHIFTBOX_REQUIRE_HELPERS") != "1" {
		t.Skip("the container build supplies the private native helper assets")
	}
	files, err := helperInstallerFiles()
	if err != nil {
		t.Fatal(err)
	}
	data, err := fs.ReadFile(files, "ShiftBox-Local-Helper.dmg")
	if err != nil {
		t.Fatal(err)
	}
	checkEmbeddedMacRelease(t, files)
	const trailerSize = 512
	if len(data) <= trailerSize {
		t.Fatalf("embedded macOS helper DMG missing or truncated (%d bytes)", len(data))
	}
	trailer := data[len(data)-trailerSize:]
	if string(trailer[:4]) != "koly" || binary.BigEndian.Uint32(trailer[8:12]) != trailerSize {
		t.Fatal("embedded macOS helper has no valid UDIF disk image trailer")
	}
	for _, arch := range []string{"x64", "arm64"} {
		name := "ShiftBox-Local-Helper-windows-" + arch + ".exe"
		data, err := fs.ReadFile(files, name)
		if err != nil {
			t.Fatal(err)
		}
		exe, err := pe.NewFile(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s is not a PE installer: %v", name, err)
		}
		// Both packages use Inno's x64 setup host with different native payloads.
		header, ok := exe.OptionalHeader.(*pe.OptionalHeader64)
		if !ok || exe.Machine != pe.IMAGE_FILE_MACHINE_AMD64 {
			t.Fatalf("%s has an invalid Inno setup host", name)
		}
		signature := header.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_SECURITY]
		if (signature.Size == 0) != (signature.VirtualAddress == 0) || uint64(signature.VirtualAddress)+uint64(signature.Size) > uint64(len(data)) {
			t.Errorf("%s has an invalid optional Authenticode certificate table", name)
		}
	}
}

// TestEmbeddedBrowserAssets checks that the release build serves the actual
// generated application and a script referenced by its HTML.
func TestEmbeddedBrowserAssets(t *testing.T) {
	handler, err := browserAssets()
	if err != nil {
		t.Fatal(err)
	}
	page := httptest.NewRecorder()
	handler.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/", nil))
	if page.Code != 200 || !strings.Contains(page.Body.String(), "ShiftBox") {
		t.Fatalf("embedded home status = %d, want branded page", page.Code)
	}
	_, src, found := strings.Cut(page.Body.String(), `<script src="/_next/static/`)
	script, _, _ := strings.Cut(src, `"`)
	if !found || script == "" {
		t.Fatal("exported home did not reference a bundled script")
	}
	asset := httptest.NewRecorder()
	handler.ServeHTTP(asset, httptest.NewRequest(http.MethodGet, "/_next/static/"+script, nil))
	if asset.Code != 200 || asset.Body.Len() == 0 || !strings.Contains(asset.Header().Get("Content-Type"), "javascript") {
		t.Fatalf("embedded script status = %d (%s), want JavaScript asset", asset.Code, asset.Header().Get("Content-Type"))
	}
}

// Exercise browser installation and native update against the embedded artifacts
// with the user session and helper credential issued by this installation.
func checkEmbeddedMacRelease(t *testing.T, files fs.FS) {
	t.Helper()
	db, active, actor, now := starterProfileDatabase(t)
	store := auth.NewStore(db)
	session, cookie, err := auth.NewSession(uuid.NewString(), actor, "normal", now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var token string
	if err := database.Transaction(t.Context(), db, func(tx *sql.Tx) error {
		if err := store.SaveSession(t.Context(), tx, session); err != nil {
			return err
		}
		var err error
		token, _, err = store.IssueHelperCredential(t.Context(), tx, session.ID, now)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	origin := active.Settings.ManagementOrigin
	handler := web.NewWorkspaceSSHAPI(db, nil, nil, nil, func() time.Time { return now }, origin, files)
	// Browser installation and native update must retrieve their own embedded artifacts.
	req := httptest.NewRequest(http.MethodGet, origin+"/api/v1/ssh/helper/download", nil)
	req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: cookie})
	installer := httptest.NewRecorder()
	handler.ServeHTTP(installer, req)
	pkg, err := fs.ReadFile(files, "ShiftBox-Local-Helper.pkg")
	if err != nil || !bytes.HasPrefix(pkg, []byte("xar!")) || installer.Code != http.StatusOK || !bytes.Equal(pkg, installer.Body.Bytes()) ||
		installer.Header().Get("Content-Disposition") != `attachment; filename="ShiftBox-Local-Helper.pkg"` {
		t.Fatalf("browser installer status %d, header %q, embedded PKG error %v", installer.Code, installer.Header().Get("Content-Disposition"), err)
	}
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, origin+"/api/v1/ssh/helper/macos/"+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != 200 {
			t.Fatalf("native %s status %d", path, res.Code)
		}
		return res
	}
	var release struct {
		Package struct {
			SHA256    string
			SizeBytes int
		}
	}
	if err := json.Unmarshal(get("release").Body.Bytes(), &release); err != nil {
		t.Fatal(err)
	}
	body := get("package").Body.Bytes()
	image, err := fs.ReadFile(files, "ShiftBox-Local-Helper.dmg")
	if err != nil || !bytes.Equal(body, image) {
		t.Fatalf("native update differs from embedded DMG: %v", err)
	}
	if release.Package.SizeBytes != len(body) || len(body) == 0 || release.Package.SHA256 != fmt.Sprintf("%x", sha256.Sum256(body)) {
		t.Fatal("authorized package differs from the published size or SHA-256")
	}
}
