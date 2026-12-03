//go:build shiftbox_ui

package main

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// TestEmbeddedHelperInstallers checks the private assets in the actual compiled
// export. The image build checks the asset hashes and source revision before embedding them.
func TestEmbeddedHelperInstallers(t *testing.T) {
	if os.Getenv("SHIFTBOX_REQUIRE_HELPERS") != "1" {
		t.Skip("the container build supplies the three native helper installers")
	}
	files, err := helperInstallerFiles()
	if err != nil {
		t.Fatal(err)
	}
	data, err := fs.ReadFile(files, "ShiftBox-Local-Helper.dmg")
	if err != nil {
		t.Fatal(err)
	}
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
