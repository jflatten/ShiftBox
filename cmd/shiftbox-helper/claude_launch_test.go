package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

const testClaudeWorkspace = "00000000-0000-4000-8000-000000000001"
const testClaudeBody = `{"workspace":"00000000-0000-4000-8000-000000000001","account":"paired-account"}`
const testClaudeFolder = "/例/my work?other=x&prompt=anything#fragment"

type claudeTestTransport func(*http.Request) (*http.Response, error)

func (f claudeTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type claudeHelperFixture struct {
	handler          helperBrowserStatus
	appPath, version string
	openError        error
	call             func(*http.Request) (*http.Response, error)
	prepared, opened atomic.Int32
}

// TestClaudePrerequisitesBeforePreparation ensures Windows recovery guidance
// reaches the member before a controller request can start a workspace.
func TestClaudePrerequisitesBeforePreparation(t *testing.T) {
	for _, tc := range []struct {
		cause   error
		message string
	}{
		{errWindowsOpenSSHMissing, "Ask a Windows administrator"},
		{errClaudeOpenSSHUpdate, "Microsoft OpenSSH 9.4"},
		{errWindowsClaudeDesktop, "direct-download"},
	} {
		f := newClaudeHelperFixture(t)
		f.handler.desktop = func(context.Context) (string, string, error) { return "", "", tc.cause }
		w := f.launch(t.Context())
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), tc.message) || f.prepared.Load() != 0 {
			t.Errorf("Claude prerequisite %q = %d %s, preparations %d; want visible guidance before preparation", tc.cause, w.Code, w.Body, f.prepared.Load())
		}
	}
}

func newClaudeHelperFixture(t *testing.T) *claudeHelperFixture {
	t.Helper()
	return claudeHelperFixtureForOrigin(t, "https://management.test")
}

func claudeHelperFixtureForOrigin(t *testing.T, origin string) *claudeHelperFixture {
	t.Helper()
	store := &memoryHelperStore{}
	if err := store.Save(origin, helperSession{AccountID: "paired-account", Credential: strings.Repeat("A", 43), ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	paths := sshConfigFixture(t)
	if err := reconcileSSHConfig(paths, origin, "paired-account", []sshAliasWorkspace{{ID: testClaudeWorkspace, Name: "Demo project"}}); err != nil {
		t.Fatal(err)
	}
	f := &claudeHelperFixture{appPath: "/Applications/Claude.app", version: "2.31226.0"}
	f.handler = helperBrowserStatus{origin: origin, paths: paths, store: store, now: time.Now, launches: &claudeLaunches{},
		desktop: func(context.Context) (string, string, error) {
			if f.appPath == "" {
				return "", "", errors.New("missing bundle")
			}
			return f.appPath, f.version, nil
		},
		openDesktop: func(ctx context.Context, app, link string) error {
			f.opened.Add(1)
			u, err := url.Parse(link)
			if err != nil || app != f.appPath || u.Scheme != "claude" || u.Host != "code" || u.Path != "/new" || len(u.Query()) != 2 || u.Query().Get("ssh_host") != "shiftbox-demo-project" || u.Query().Get("ssh_folder") != testClaudeFolder {
				t.Errorf("native arguments app=%q link=%q", app, link)
			}
			return f.openError
		},
	}
	f.handler.client = &http.Client{Transport: claudeTestTransport(func(r *http.Request) (*http.Response, error) {
		f.prepared.Add(1)
		if r.Method != "POST" || r.URL.String() != origin+"/api/v1/ssh/workspaces/"+testClaudeWorkspace+"/claude-launch" || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("A", 43) || r.Header.Get("Origin") != "" || r.Header.Get("Cookie") != "" || r.ContentLength != 0 {
			t.Errorf("unexpected controller request %s %s", r.Method, r.URL)
		}
		if f.call != nil {
			return f.call(r)
		}
		return claudeReadyResponse(), nil
	})}
	return f
}

func claudeReadyResponse() *http.Response {
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"projectFolder":"` + testClaudeFolder + `"}`))}
}

func (f *claudeHelperFixture) request(ctx context.Context, method, host, origin, body string, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(ctx, method, "http://"+host+"/v1/claude-launch", strings.NewReader(body))
	r.Header.Set("Origin", origin)
	r.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	return w
}
func (f *claudeHelperFixture) launch(ctx context.Context) *httptest.ResponseRecorder {
	return f.request(ctx, "POST", helperBrowserAddress, f.handler.origin, testClaudeBody, nil)
}

// TestClaudeHelperBrowserBoundary rejects foreign callers and extraneous browser input, and permits a side-effect-free JSON preflight.
func TestClaudeHelperBrowserBoundary(t *testing.T) {
	f := newClaudeHelperFixture(t)
	for _, tc := range []struct {
		method, host, origin, body string
		headers                    map[string]string
		want                       int
	}{
		{"POST", "evil.test:48652", f.handler.origin, testClaudeBody, nil, 403},
		{"POST", helperBrowserAddress, "https://other.test", testClaudeBody, nil, 403},
		{"GET", helperBrowserAddress, f.handler.origin, "", nil, 405},
		{"POST", helperBrowserAddress, f.handler.origin, testClaudeBody, map[string]string{"Content-Type": "text/plain"}, 415},
		{"POST", helperBrowserAddress, f.handler.origin, strings.Replace(testClaudeBody, "}", `,"url":"https://other.test"}`, 1), nil, 400},
		{"POST", helperBrowserAddress, f.handler.origin, strings.Replace(testClaudeBody, "}", `,"account":"paired-account"}`, 1), nil, 400},
		{"POST", helperBrowserAddress, f.handler.origin, strings.Replace(testClaudeBody, "workspace", "Workspace", 1), nil, 400},
		{"POST", helperBrowserAddress, f.handler.origin, strings.Replace(testClaudeBody, "paired-account", "other", 1), nil, 403},
		{"OPTIONS", helperBrowserAddress, f.handler.origin, "", map[string]string{"Access-Control-Request-Method": "POST", "Access-Control-Request-Headers": "content-type", "Access-Control-Request-Private-Network": "true"}, 204},
	} {
		w := f.request(t.Context(), tc.method, tc.host, tc.origin, tc.body, tc.headers)
		if w.Code != tc.want {
			t.Errorf("%s %s %s = %d %s, want %d", tc.method, tc.host, tc.origin, w.Code, w.Body, tc.want)
		}
		if tc.want == 204 && (w.Header().Get("Access-Control-Allow-Private-Network") != "true" || !strings.EqualFold(w.Header().Get("Access-Control-Allow-Headers"), "content-type")) {
			t.Errorf("incomplete preflight: %v", w.Header())
		}
	}
	if f.prepared.Load() != 0 || f.opened.Load() != 0 {
		t.Fatal("denial or preflight started a workspace or opened Desktop")
	}
}

// TestClaudeHelperNativeHandoff gates startup on the installed Desktop version and opens one safely encoded native link only after reauthorization.
func TestClaudeHelperNativeHandoff(t *testing.T) {
	for _, tc := range []struct {
		name, version    string
		status           int
		code             string
		prepared, opened int32
	}{
		{"missing", "", 409, "claude.desktop_update_required", 0, 0},
		{"unreadable", "x", 409, "claude.desktop_update_required", 0, 0},
		{"below", "2.31225.999", 409, "claude.desktop_update_required", 0, 0},
		{"at floor", "2.31226.0", 204, "", 1, 1},
		{"higher numeric major", "10.0.0", 204, "", 1, 1},
		{"opener failed", "2.31226.0", 502, "claude.open_failed", 1, 1},
		{"alias removed", "2.31226.0", 403, "helper.pairing_required", 1, 0},
		{"pairing replaced", "2.31226.0", 403, "helper.pairing_required", 1, 0},
		{"controller denial", "2.31226.0", 403, "claude.disabled", 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newClaudeHelperFixture(t)
			f.version = tc.version
			switch tc.name {
			case "missing":
				f.appPath = ""
			case "opener failed":
				f.openError = errors.New("native application refused")
			case "alias removed", "pairing replaced", "controller denial":
				f.call = func(*http.Request) (*http.Response, error) {
					switch tc.name {
					case "alias removed":
						if err := reconcileSSHConfig(f.handler.paths, f.handler.origin, "paired-account", nil); err != nil {
							t.Fatal(err)
						}
					case "pairing replaced":
						if err := f.handler.store.Save(f.handler.origin, helperSession{AccountID: "paired-account", Credential: strings.Repeat("B", 42) + "A", ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
							t.Fatal(err)
						}
					case "controller denial":
						return &http.Response{StatusCode: 403, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"type":"about:blank","status":403,"title":"Integration disabled","code":"claude.disabled","requestId":"fixture","retryable":false}`))}, nil
					}
					return claudeReadyResponse(), nil
				}
			}
			w := f.launch(t.Context())
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.code) || f.prepared.Load() != tc.prepared || f.opened.Load() != tc.opened {
				t.Errorf("%s = %d %s, %d preparations, %d opens", tc.name, w.Code, w.Body, f.prepared.Load(), f.opened.Load())
			}
		})
	}
}

// TestClaudeHelperSlowLaunch advances a simulated cold start past ordinary client deadlines, coalesces duplicate clicks, and suppresses abandoned handoffs.
func TestClaudeHelperSlowLaunch(t *testing.T) {
	for _, tc := range []struct {
		name   string
		delay  time.Duration
		cancel bool
	}{
		{"twenty seconds", 20 * time.Second, false},
		{"near end of startup", 12*time.Minute - time.Second, false},
		{"cancel near deadline", claudePrepareTimeout - time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newClaudeHelperFixture(t)
				f.call = func(r *http.Request) (*http.Response, error) {
					select {
					case <-r.Context().Done():
						return nil, r.Context().Err()
					case <-time.After(tc.delay):
						return claudeReadyResponse(), nil
					}
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				result := make(chan *httptest.ResponseRecorder, 2)
				go func() { result <- f.launch(ctx) }()
				synctest.Wait()
				go func() { result <- f.launch(ctx) }()
				synctest.Wait()
				if tc.cancel {
					time.Sleep(tc.delay - time.Second)
					cancel()
				}
				for range 2 {
					w := <-result
					if !tc.cancel && w.Code != 204 {
						t.Errorf("delayed preparation = %d %s", w.Code, w.Body)
					}
				}
				opens := int32(1)
				if tc.cancel {
					opens = 0
				}
				if f.prepared.Load() != 1 || f.opened.Load() != opens {
					t.Errorf("duplicate requests prepared %d times, opened %d, want one preparation and %d opens", f.prepared.Load(), f.opened.Load(), opens)
				}
				if helperHTTPClient(f.handler.client).Timeout != 15*time.Second {
					t.Error("ordinary helper request timeout changed")
				}
			})
		})
	}
}

// TestClaudeHelperExplicitRetry leaves Desktop closed on a lost controller response and prepares afresh when the user retries.
func TestClaudeHelperExplicitRetry(t *testing.T) {
	f := newClaudeHelperFixture(t)
	f.call = func(*http.Request) (*http.Response, error) { return nil, io.ErrUnexpectedEOF }
	lost := f.launch(t.Context())
	if lost.Code < 400 || f.opened.Load() != 0 {
		t.Fatalf("lost preparation = %d, opens %d, want retry without handoff", lost.Code, f.opened.Load())
	}
	f.call = nil
	retry := f.launch(t.Context())
	if retry.Code != 204 || f.prepared.Load() != 2 || f.opened.Load() != 1 {
		t.Errorf("explicit retry = %d, preparations %d, opens %d", retry.Code, f.prepared.Load(), f.opened.Load())
	}
}

// TestClaudeHelperLaunchLoopbackDeadline exercises the native HTTP server's route-specific deadline override while the controller is starting the workspace.
func TestClaudeHelperLaunchLoopbackDeadline(t *testing.T) {
	f := newClaudeHelperFixture(t)
	f.call = func(r *http.Request) (*http.Response, error) {
		select {
		case <-r.Context().Done():
			return nil, r.Context().Err()
		case <-time.After(150 * time.Millisecond):
			return claudeReadyResponse(), nil
		}
	}
	server := httptest.NewUnstartedServer(f.handler)
	server.Config.WriteTimeout = 30 * time.Millisecond
	server.Start()
	defer server.Close()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/v1/claude-launch", strings.NewReader(testClaudeBody))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = helperBrowserAddress
	req.Header.Set("Origin", f.handler.origin)
	req.Header.Set("Content-Type", "application/json")
	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 204 || f.opened.Load() != 1 {
		t.Errorf("loopback launch = %d, %d handoffs", response.StatusCode, f.opened.Load())
	}
}

// TestClaudeHelperMappingDuringDesktopCheck prevents startup when local discovery withdraws the alias during the compatibility check.
func TestClaudeHelperMappingDuringDesktopCheck(t *testing.T) {
	f := newClaudeHelperFixture(t)
	f.handler.desktop = func(context.Context) (string, string, error) {
		if err := reconcileSSHConfig(f.handler.paths, f.handler.origin, "paired-account", nil); err != nil {
			t.Fatal(err)
		}
		return f.appPath, f.version, nil
	}
	w := f.launch(t.Context())
	if w.Code != 403 || f.prepared.Load() != 0 || f.opened.Load() != 0 {
		t.Errorf("withdrawn mapping: status %d, prepared %d, opened %d", w.Code, f.prepared.Load(), f.opened.Load())
	}
}

// TestClaudeHelperDiscoversFreshWorkspace opens a newly admitted provision
// before the helper's periodic sync. Only a workspace in discovery may open.
func TestClaudeHelperDiscoversFreshWorkspace(t *testing.T) {
	for _, tc := range []struct {
		name, items string
		status      int
		opens       int32
	}{
		{"authorized", `[{"id":"` + testClaudeWorkspace + `","name":"Demo project"}]`, 204, 1},
		{"invisible", `[]`, 403, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newClaudeHelperFixture(t)
			if err := reconcileSSHConfig(f.handler.paths, f.handler.origin, "paired-account", nil); err != nil {
				t.Fatal(err)
			}
			prepare := f.handler.client.Transport
			reads := 0
			f.handler.client.Transport = claudeTestTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != helperDiscoveryPath {
					return prepare.RoundTrip(r)
				}
				reads++
				if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("A", 43) {
					t.Errorf("fresh discovery = %s %s with wrong helper scope", r.Method, r.URL)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"items":` + tc.items + `}`))}, nil
			})
			result := f.launch(t.Context())
			if result.Code != tc.status || reads != 1 || f.prepared.Load() != tc.opens || f.opened.Load() != tc.opens {
				t.Errorf("fresh %s workspace = HTTP %d, %d discoveries, %d prepares, %d handoffs; want %d, 1, %d, %d",
					tc.name, result.Code, reads, f.prepared.Load(), f.opened.Load(), tc.status, tc.opens, tc.opens)
			}
		})
	}
}

// A rotation during desktop discovery belongs to the same account and device.
// Changing grants or replacing a legacy bearer still invalidates the handoff.
func TestClaudeLaunchRotatingDevice(t *testing.T) {
	for _, tc := range []struct {
		before, after string
		status        int
	}{{"mac", "mac", 204}, {"mac", "another-mac", 403}, {"", "", 403}} {
		f := newClaudeHelperFixture(t)
		session, err := f.handler.store.Load(f.handler.origin)
		if err != nil {
			t.Fatal(err)
		}
		session.DeviceID = tc.before
		if err := f.handler.store.Save(f.handler.origin, session); err != nil {
			t.Fatal(err)
		}
		f.handler.desktop = func(context.Context) (string, string, error) {
			session.Credential = strings.Repeat("C", 42) + "A"
			session.DeviceID = tc.after
			return f.appPath, f.version, f.handler.store.Save(f.handler.origin, session)
		}
		f.handler.client = &http.Client{Transport: claudeTestTransport(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get("Authorization") != "Bearer "+session.Credential {
				t.Error("launch sent a superseded bearer")
			}
			return claudeReadyResponse(), nil
		})}
		w := f.launch(t.Context())
		if w.Code != tc.status {
			t.Errorf("launch across device rotation %q to %q = %d, want %d", tc.before, tc.after, w.Code, tc.status)
		}
	}
}
