package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Each row describes a controller the same installed helper can encounter before and after controller upgrades.
func TestHelperReleaseCompatibility(t *testing.T) {
	const validPackage = `{"release":"A2","build":2,"protocol":1,"architectures":["arm64"],"minimumMacOS":"13.0","sizeBytes":512,"sha256":"` + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" + `"}`
	const supported = `"helperProtocols":{"min":1,"max":2},`
	const unknown = "Compatibility unknown"
	for _, tc := range []struct {
		name, protocolRange, pkg, want string
		status                         int
		offline, offer                 bool
	}{
		{"newer compatible helper", supported, validPackage, "Compatible", 200, false, true},
		{"compatible different versions", supported, "null", "Compatible", 200, false, false},
		{"helper too old", `"helperProtocols":{"min":2,"max":2},`, strings.Replace(validPackage, `"protocol":1`, `"protocol":2`, 1), "Helper update required", 200, false, true},
		{"controller too old", `"helperProtocols":{"min":1,"max":1},`, validPackage, "Controller update required", 200, false, false},
		{"older controller", "", "null", unknown, 404, false, false},
		{"omitted range matching protocol", "", validPackage, unknown, 200, false, true},
		{"omitted range different protocol", "", strings.Replace(validPackage, `"protocol":1`, `"protocol":2`, 1), unknown, 200, false, false},
		{"different architecture", supported, strings.Replace(validPackage, "arm64", "amd64", 1), "Compatible", 200, false, false},
		{"OS too old", supported, strings.Replace(validPackage, "13.0", "14.0", 1), "Compatible", 200, false, false},
		{"equal build", supported, strings.Replace(validPackage, `"build":2`, `"build":1`, 1), "Compatible", 200, false, false},
		{"invalid reversed range", `"helperProtocols":{"min":2,"max":1},`, validPackage, unknown, 200, false, false},
		{"revoked pairing", "", "", unknown, 401, false, false},
		{"policy denied", "", "", unknown, 403, false, false},
		{"service failure", "", "", unknown, 503, false, false},
		{"offline", "", "", unknown, 0, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now
			session := helperSession{AccountID: "owner", Credential: strings.Repeat("A", 43), ExpiresAt: now().Add(time.Hour)}
			client := &http.Client{Transport: claudeTestTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method != "GET" || r.URL.String() != "https://controller.example/api/v1/ssh/helper/macos/release" || r.Header.Get("Authorization") != "Bearer "+session.Credential || r.Header.Get("Cookie") != "" || r.Header.Get("Origin") != "" {
					t.Error("metadata request used the wrong helper authority or origin")
				}
				if tc.offline {
					return nil, &net.DNSError{Err: "unavailable", Name: "controller.example"}
				}
				body := fmt.Sprintf(`{"controllerVersion":"server-A9",%s"package":%s}`, tc.protocolRange, tc.pkg)
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			installed := helperInstallInfo{Build: 1, Protocol: 1, Architecture: "arm64", OSVersion: "13.6.4"}
			if tc.name == "controller too old" {
				installed.Protocol = 2
			}
			got := checkHelperRelease(context.Background(), client, "https://controller.example", session, now, installed)
			if tc.name == "equal build" && got.Detail != "Helper is up to date" {
				t.Errorf("checkHelperRelease(equal build).Detail = %q, want Helper is up to date", got.Detail)
			}
			if !tc.offer && got.Detail == "" {
				t.Errorf("disabled update at %q is missing its reason", tc.name)
			}
			if got.Compatibility != tc.want || got.Status != tc.status || got.Offline != tc.offline || (got.Offer != nil) != tc.offer {
				t.Errorf("checkHelperRelease(%q) = compatibility %q, HTTP %d, offline %t, offer %t; want %q, %d, %t, %t", tc.name, got.Compatibility, got.Status, got.Offline, got.Offer != nil, tc.want, tc.status, tc.offline, tc.offer)
			}
		})
	}
}
