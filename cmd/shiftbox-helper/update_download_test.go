package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/helperrelease"
)

func downloadTestOffer(payload string) helperrelease.Package {
	return helperrelease.Package{Release: "2", Build: 2, Protocol: 1, Architectures: []string{"arm64"}, MinimumMacOS: "13", SizeBytes: int64(len(payload)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(payload)))}
}

func downloadTestMetadata(p helperrelease.Package) io.ReadCloser {
	data, _ := json.Marshal(helperrelease.Metadata{ControllerVersion: "controller-A", HelperProtocols: &helperrelease.ProtocolRange{Min: 1, Max: 1}, Package: &p})
	return io.NopCloser(strings.NewReader(string(data)))
}

// A click authorizes one verified image from the selected controller. Rollouts,
// revocations and failed transfers leave no partial image for an installer.
func TestMacHelperUpdateTransfer(t *testing.T) {
	const origin, payload = "https://controller.example", "signed disk image"
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"valid image", 200, payload, nil},
		{"truncated", 200, payload[:4], errMacUpdateTransfer},
		{"chunked excess", 200, payload + "extra", errMacUpdateTransfer},
		{"rollout changed response bytes", 200, strings.ToUpper(payload), errMacUpdateTransfer},
		{"rollout changed metadata", 200, payload, errMacUpdateSuperseded},
		{"revoked after discovery", 401, "", errSSHSignInRequired},
		{"restricted after discovery", 403, "", errMacUpdateDenied},
		{"package removed", 404, "", errMacUpdateTransfer},
		{"untrusted TLS", 0, "", errMacUpdateTransfer},
		{"cross origin redirect", 302, "", errMacUpdateTransfer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			expected := downloadTestOffer(payload)
			session := helperSession{AccountID: "owner", Credential: strings.Repeat("A", 43), ExpiresAt: time.Now().Add(time.Hour)}
			var requests []string
			client := &http.Client{Transport: claudeTestTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Scheme != "https" || r.URL.Host != "controller.example" || r.Method != "GET" || r.Header.Get("Authorization") != "Bearer "+session.Credential || r.URL.RawQuery != "" {
					t.Fatal("update used an unexpected authority or origin")
				}
				requests = append(requests, r.URL.Path)
				switch r.URL.Path {
				case helperReleasePath:
					current := expected
					if tc.name == "rollout changed metadata" {
						current.Build++
					}
					return &http.Response{StatusCode: 200, Body: downloadTestMetadata(current)}, nil
				case helperPackagePath:
					if tc.name == "untrusted TLS" {
						return nil, &tls.CertificateVerificationError{Err: errors.New("unknown certificate authority")}
					}
					return &http.Response{StatusCode: tc.status, ContentLength: -1, Header: http.Header{"Location": []string{"https://elsewhere.example/helper.dmg"}}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
				default:
					t.Fatal("unexpected helper update route")
					return nil, nil
				}
			})}
			path, err := fetchMacHelperUpdate(context.Background(), client, origin, session, time.Now, helperInstallInfo{Build: 1, Protocol: 1, Architecture: "arm64", OSVersion: "13.4"}, expected, dir)
			if !errors.Is(err, tc.want) {
				t.Fatalf("download error %v, want %v", err, tc.want)
			}
			paths := strings.Join(requests, " ")
			wantPaths := helperReleasePath + " " + helperPackagePath
			if errors.Is(tc.want, errMacUpdateSuperseded) {
				wantPaths = helperReleasePath
			}
			if paths != wantPaths {
				t.Fatalf("requested %q, want %q", paths, wantPaths)
			}
			if tc.want == nil {
				data, err := os.ReadFile(path)
				if err != nil || string(data) != payload || filepath.Dir(path) != dir {
					t.Fatalf("verified image = %q, error %v", data, err)
				}
				info, err := os.Stat(path)
				if err != nil || info.Mode().Perm() != 0600 {
					t.Fatal("staged image must be private")
				}
			} else {
				entries, err := os.ReadDir(dir)
				if err != nil || path != "" || len(entries) != 0 {
					t.Fatal("failed update exposed a partial download")
				}
			}
		})
	}
}

// Retry must repeat both authenticated reads, even if a previous transfer's
// metadata is still cached and the same package is eventually served.
func TestMacHelperUpdateRetryReadsFreshMetadata(t *testing.T) {
	const payload = "helper disk image"
	p := downloadTestOffer(payload)
	var metadataReads, packageReads int
	client := &http.Client{Transport: claudeTestTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == helperReleasePath {
			metadataReads++
			return &http.Response{StatusCode: 200, Body: downloadTestMetadata(p)}, nil
		}
		packageReads++
		if packageReads == 1 {
			return nil, io.ErrUnexpectedEOF
		}
		return &http.Response{StatusCode: 200, ContentLength: int64(len(payload)), Body: io.NopCloser(strings.NewReader(payload))}, nil
	})}
	session := helperSession{AccountID: "owner", Credential: strings.Repeat("A", 43), ExpiresAt: time.Now().Add(time.Hour)}
	for attempt := 1; attempt <= 2; attempt++ {
		_, err := fetchMacHelperUpdate(context.Background(), client, "https://controller.example", session, time.Now, helperInstallInfo{Build: 1, Protocol: 1, Architecture: "arm64", OSVersion: "13"}, p, t.TempDir())
		if (attempt == 1) != errors.Is(err, errMacUpdateTransfer) || (attempt == 2 && err != nil) {
			t.Fatalf("attempt %d: %v", attempt, err)
		}
	}
	if metadataReads != 2 || packageReads != 2 {
		t.Fatalf("got %d metadata and %d package reads", metadataReads, packageReads)
	}
}
