package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// A replacement can share both its predecessor's label and its project folder.
// Exercise discovery and the browser handoff, including a rename and removal.
func TestClaudeRecreatedWorkspaceGetsNewTarget(t *testing.T) {
	f := newClaudeHelperFixture(t)
	paths := f.handler.paths
	settings := paths.ClaudeSettingsFile
	const personal = `{"theme":"dark","sshConfigs":[{"id":"personal","sshHost":"mine","sshPort":2200}]}`
	if err := os.WriteFile(settings, []byte(personal), 0600); err != nil {
		t.Fatal(err)
	}
	f.handler.client.Transport = claudeTestTransport(func(*http.Request) (*http.Response, error) {
		return claudeReadyResponse(), nil
	})
	for _, step := range []struct{ id, name string }{
		{testClaudeWorkspace, "Payments"},
		{testClaudeWorkspace, "Billing"},
		{"", ""},
		{"00000000-0000-4000-8000-000000000002", "Payments"},
	} {
		var rows []sshAliasWorkspace
		if step.id != "" {
			rows = append(rows, sshAliasWorkspace{ID: step.id, Name: step.name})
		}
		if err := reconcileSSHConfig(paths, f.handler.origin, "paired-account", rows); err != nil {
			t.Fatal(err)
		}
		var saved struct {
			Theme      string
			SSHConfigs []struct {
				ID, Name, SSHHost string
				SSHPort           int
			}
		}
		if err := json.Unmarshal([]byte(readSSHConfigFixture(t, settings)), &saved); err != nil {
			t.Fatal(err)
		}
		if saved.Theme != "dark" || len(saved.SSHConfigs) != len(rows)+1 || saved.SSHConfigs[0].ID != "personal" || saved.SSHConfigs[0].SSHPort != 2200 {
			t.Fatalf("settings after discovery of %v = %+v, want personal settings and one connection per workspace", rows, saved)
		}
		config := readSSHConfigFixture(t, paths.ConfigFile)
		if step.id != testClaudeWorkspace && strings.Contains(config, "Host "+testClaudeWorkspace+"\n") {
			t.Fatal("deleted UUID still has an active SSH target")
		}
		if step.id == "" {
			continue
		}
		conn := saved.SSHConfigs[1]
		if conn.Name != step.name || conn.SSHHost != step.id || conn.ID != "shiftbox-"+step.id {
			t.Fatalf("Claude connection for %v = %+v, want friendly label and UUID identity", step, conn)
		}
		if !strings.Contains(config, "Host "+step.id+"\n") || !strings.Contains(config, paths.sshProxyDirective(f.handler.origin, "paired-account", step.id)) {
			t.Fatalf("SSH config for %s lacks its UUID host or workspace proxy", step.id)
		}
		var host string
		f.handler.openDesktop = func(_ context.Context, _, link string) error {
			u, err := url.Parse(link)
			if err == nil {
				host = u.Query().Get("ssh_host")
			}
			return err
		}
		w := f.request(t.Context(), "POST", helperBrowserAddress, f.handler.origin, strings.Replace(testClaudeBody, testClaudeWorkspace, step.id, 1), nil)
		if w.Code != 204 || host != step.id {
			t.Fatalf("Claude launch for %s = %d %s, host %q, want 204 and host %q", step.id, w.Code, w.Body, host, step.id)
		}
	}
}

// A personal UUID host takes precedence. Discovery can still publish the
// ordinary SSH shortcut, but Claude must never launch through the personal host.
func TestClaudeUUIDHostCollision(t *testing.T) {
	f := newClaudeHelperFixture(t)
	paths := f.handler.paths
	personal := "Host " + testClaudeWorkspace + "\n    HostName personal.example\n"
	if err := os.WriteFile(paths.ConfigFile, []byte(personal), 0600); err != nil {
		t.Fatal(err)
	}
	rows := []sshAliasWorkspace{{ID: testClaudeWorkspace, Name: "Demo project"}}
	if err := reconcileSSHConfig(paths, f.handler.origin, "paired-account", rows); err != nil {
		t.Fatal(err)
	}
	if got := readSSHConfigFixture(t, paths.ConfigFile); strings.Count(got, "Host "+testClaudeWorkspace+"\n") != 1 || !strings.HasSuffix(got, personal) {
		t.Errorf("reconcileSSHConfig(personal UUID host) = %q, want original host preserved exactly once", got)
	}
	f.handler.client.Transport = claudeTestTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != helperDiscoveryPath {
			t.Errorf("request for conflicting host = %s, want discovery only", r.URL.Path)
		}
		body := `{"items":[{"id":"` + testClaudeWorkspace + `","name":"Demo project"}],"claudeEnabled":true}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	if w := f.launch(t.Context()); w.Code < 400 || f.opened.Load() != 0 {
		t.Fatalf("launch(personal UUID host) = %d, opens %d, want rejection", w.Code, f.opened.Load())
	}
}

// An unreadable settings document must survive refresh and prevent a handoff
// that would otherwise show the raw UUID or select the wrong saved connection.
func TestClaudeMalformedSettingsPreserved(t *testing.T) {
	f := newClaudeHelperFixture(t)
	settings := f.handler.paths.ClaudeSettingsFile
	const broken = `{"theme":`
	if err := os.WriteFile(settings, []byte(broken), 0600); err != nil {
		t.Fatal(err)
	}
	if err := reconcileSSHConfig(f.handler.paths, f.handler.origin, "paired-account", []sshAliasWorkspace{{ID: testClaudeWorkspace, Name: "Payments"}}); err != nil {
		t.Fatal(err)
	}
	if w := f.launch(t.Context()); w.Code < 400 || f.opened.Load() != 0 {
		t.Fatalf("launch(malformed settings) = %d, opens %d, want rejection", w.Code, f.opened.Load())
	}
	if got := readSSHConfigFixture(t, settings); got != broken {
		t.Errorf("settings after refresh = %q, want %q", got, broken)
	}
}

// SSH discovery remains useful with the organization integration disabled.
// An old controller has no toggle in discovery, so its first registration
// must wait until the existing Claude launch endpoint grants access.
func TestClaudeDiscoveryHonorsIntegration(t *testing.T) {
	for _, state := range []string{"false", "unknown"} {
		t.Run(state, func(t *testing.T) {
			f := newClaudeHelperFixture(t)
			paths := f.handler.paths
			if err := reconcileSSHConfig(paths, f.handler.origin, "paired-account", nil); err != nil {
				t.Fatal(err)
			}
			f.handler.client.Transport = claudeTestTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == helperDiscoveryPath {
					body := `{"items":[{"id":"` + testClaudeWorkspace + `","name":"Demo project"}]`
					if state != "unknown" {
						body += `,"claudeEnabled":` + state
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body + "}"))}, nil
				}
				return claudeReadyResponse(), nil
			})
			session, err := f.handler.store.Load(f.handler.origin)
			if err != nil {
				t.Fatal(err)
			}
			if err := syncHelperAliases(t.Context(), f.handler.client, paths, f.handler.origin, session, time.Now); err != nil {
				t.Fatal(err)
			}
			if got := readSSHConfigFixture(t, paths.ClaudeSettingsFile); strings.Contains(got, testClaudeWorkspace) {
				t.Fatalf("discovery(%s) added a Claude connection before authorization: %s", state, got)
			}
			if state == "unknown" {
				if w := f.launch(t.Context()); w.Code != 204 || f.opened.Load() != 1 {
					t.Fatalf("launch on legacy controller = %d %s, opens %d, want one authorized handoff", w.Code, w.Body, f.opened.Load())
				}
			}
		})
	}
}

// A second user-supplied connection for an existing UUID makes the native
// link ambiguous. Preserve the personal entry and keep other targets usable.
func TestClaudeDuplicatePersonalConnection(t *testing.T) {
	f := newClaudeHelperFixture(t)
	paths := f.handler.paths
	settings := readSSHConfigFixture(t, paths.ClaudeSettingsFile)
	var doc map[string][]map[string]string
	if err := json.Unmarshal([]byte(settings), &doc); err != nil {
		t.Fatal(err)
	}
	doc["sshConfigs"] = append(doc["sshConfigs"], map[string]string{"id": "mine", "name": "Personal", "sshHost": testClaudeWorkspace})
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.ClaudeSettingsFile, data, 0600); err != nil {
		t.Fatal(err)
	}
	if w := f.launch(t.Context()); w.Code != 409 || f.opened.Load() != 0 {
		t.Fatalf("launch(duplicate personal connection) = %d %s, opens %d, want visible conflict", w.Code, w.Body, f.opened.Load())
	}
	if got := readSSHConfigFixture(t, paths.ClaudeSettingsFile); !strings.Contains(got, "Personal") {
		t.Errorf("settings after conflict = %q, want personal connection retained", got)
	}
}
