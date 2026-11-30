package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/jflatten/ShiftBox/internal/guest"
)

// TestSecretCommandExit checks the documented exit statuses and stdout bytes.
func TestSecretCommandExit(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		err         error
		code        int
	}{
		{"value", "exact value\n", nil, 0},
		{"empty", "", nil, 0},
		{"missing", "", sql.ErrNoRows, 3},
		{"denied", "", guest.ErrGuestUnauthorized, 4},
		{"offline", "", errors.New("fixture failure"), 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := secretCommand(t.Context(), []string{"secrets", "get-secret", "TOKEN"}, &stdout, &stderr,
				func(_ context.Context, name string) (string, error) {
					if name != "TOKEN" {
						t.Errorf("requested %q, want TOKEN", name)
					}
					return tc.value, tc.err
				})
			if code != tc.code || stdout.String() != tc.value || (stderr.Len() == 0) != (code == 0) {
				t.Fatalf("secret command = %d, stdout %q and stderr %q, want %d", code, &stdout, &stderr, tc.code)
			}
		})
	}
}

// TestGitCredentialHelper checks Git protocol output, rejects foreign hosts,
// and verifies that store and erase never read or persist a credential.
func TestGitCredentialHelper(t *testing.T) {
	const input = "protocol=https\nhost=github.com\npath=owner/project.git\n\n"
	for _, tc := range []struct {
		action, input string
		wantCall      bool
	}{
		{"get", input, true},
		{"get", "protocol=https\nhost=bitbucKet.org\npath=owner/project.git\n\n", false},
		{"get", "protocol=https\nhost=elsewhere.test\npath=owner/project.git\n\n", false},
		{"get", "protocol=https\nhost=github.com\n\n", false},
		{"store", input, false},
		{"erase", input, false},
	} {
		var out, diagnostics bytes.Buffer
		called := false
		code := gitCredentialCommand(t.Context(), []string{"git", "credential", tc.action},
			strings.NewReader(tc.input), &out, &diagnostics, func(_ context.Context, repo string) (string, error) {
				called = true
				if repo != "https://github.com/owner/project.git" {
					t.Errorf("helper requested %q, want the HTTPS repository", repo)
				}
				return "fixture-token", nil
			})
		want := ""
		if tc.wantCall {
			want = "username=x-access-token\npassword=fixture-token\n\n"
		}
		if code != 0 || called != tc.wantCall || out.String() != want || diagnostics.Len() != 0 {
			t.Errorf("helper %s: code %d, called %t, output %q, want 0, %t, %q", tc.action, code, called, out.String(), tc.wantCall, want)
		}
	}
}

// TestGitCredentialHelperStopsPrompt sends Git the helper quit response only
// for an explicit reconnect requirement and directs the owner to ShiftBox.
func TestGitCredentialHelperStopsPrompt(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := gitCredentialCommand(t.Context(), []string{"git", "credential", "get"},
		strings.NewReader("protocol=https\nhost=github.com\npath=owner/project.git\n\n"), &stdout, &stderr,
		func(context.Context, string) (string, error) { return "", guest.ErrGitReconnect })
	if code != 4 || stdout.String() != "quit=true\n\n" || !strings.Contains(stderr.String(), "Reconnect your GitHub account in ShiftBox") {
		t.Fatalf("git helper = %d, stdout %q, stderr %q, want denial, Git's quit response, and reconnect message", code, &stdout, &stderr)
	}
}

// TestBitbucketGitCredentialRecovery requests new credentials from the same Git
// checkout across personal disconnect, failed renewal, disable and reconnection.
func TestBitbucketGitCredentialRecovery(t *testing.T) {
	const input = "protocol=https\nhost=bitbucket.org\npath=team/tool.git\n\n"
	for _, tc := range []struct {
		name, token, output, message string
		err                          error
		code                         int
	}{
		{"initial", "initial", "username=x-token-auth\npassword=initial\n\n", "", nil, 0},
		{"disconnect", "", "quit=true\n\n", "Reconnect your Bitbucket account", guest.ErrGitReconnect, 4},
		{"renewal unavailable", "", "quit=true\n\n", "unavailable", errors.New("transient"), 5},
		{"installation disabled", "", "quit=true\n\n", "administrator", guest.ErrGitDisabled, 4},
		{"reconnect", "renewed", "username=x-token-auth\npassword=renewed\n\n", "", nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, stderr bytes.Buffer
			code := gitCredentialCommand(t.Context(), []string{"git", "credential", "get"}, strings.NewReader(input), &out, &stderr,
				func(_ context.Context, repository string) (string, error) {
					if repository != "https://bitbucket.org/team/tool.git" {
						t.Errorf("helper repository = %q, want original Bitbucket checkout", repository)
					}
					return tc.token, tc.err
				})
			if code != tc.code || out.String() != tc.output || !strings.Contains(stderr.String(), tc.message) {
				t.Errorf("helper(%s) = %d, %q, %q, want %d, %q, diagnostic containing %q", tc.name, code, out.String(), stderr.String(), tc.code, tc.output, tc.message)
			}
		})
	}
}
