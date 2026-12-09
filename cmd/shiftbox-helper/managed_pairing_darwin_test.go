//go:build darwin && cgo

package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

const fixtureManagedCallback = "com.shiftbox.local-helper://pairing/callback"

func managedPairingClient(t *testing.T, version int, exchange func(*http.Request) (int, string)) *http.Client {
	t.Helper()
	return &http.Client{Transport: claudeTestTransport(func(r *http.Request) (*http.Response, error) {
		status, body := 200, ""
		switch r.URL.Path {
		case "/api/v1/ssh/helper/pairing-capabilities":
			if r.Method != "GET" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
				t.Error("capability probe must be an anonymous GET")
			}
			body = fmt.Sprintf(`{"managedPairingVersion":%d}`, version)
		case helperExchangePath:
			if exchange == nil {
				t.Fatal("unexpected credential exchange")
			}
			status, body = exchange(r)
		case helperDiscoveryPath:
			body = `{"items":[]}`
		default:
			status = 404
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
}

// Exercise the native session return for first Pair, saved-origin re-pair and Change Controller.
func TestMacManagedPairActions(t *testing.T) {
	const code = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	for _, cmd := range []string{"first", "renew", "change"} {
		t.Run(cmd, func(t *testing.T) {
			var state, challenge string
			targetOrigin := "https://new.test"
			h := macHelper{dataDir: t.TempDir(), paths: sshConfigFixture(t), store: &memoryHelperStore{}, now: time.Now}
			action, value := macMenuCommand("pair"), targetOrigin
			if cmd != "first" {
				h.selected = helperSelection{Generation: 1, KeychainSlot: "previous", AccountID: "owner", Origin: "https://old.test"}
				if err := saveHelperSelection(h.dataDir, h.selected); err != nil {
					t.Fatal(err)
				}
				if cmd == "change" {
					action = "change"
				} else {
					targetOrigin = h.selected.Origin
					value = ""
				}
			}
			h.client = managedPairingClient(t, 3, func(r *http.Request) (int, string) {
				var ex struct{ Code, State, Verifier, RedirectURI string }
				if err := json.NewDecoder(r.Body).Decode(&ex); err != nil {
					t.Fatal(err)
				}
				sum := sha256.Sum256([]byte(ex.Verifier))
				if ex.Code != code || ex.State != state || ex.RedirectURI != fixtureManagedCallback || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
					t.Error("exchange must bind code to the initiating session")
				}
				buf, _ := json.Marshal(helperSession{Credential: code, AccountID: "owner", ExpiresAt: time.Now().Add(time.Hour)})
				return 200, string(buf)
			})
			h.authenticate = func(ctx context.Context, target string) (string, error) {
				u, err := url.Parse(target)
				if err != nil {
					t.Fatal(err)
				}
				q := u.Query()
				if len(q) != 5 || u.Scheme+"://"+u.Host != targetOrigin || u.Path != "/account/helper/" || q.Get("pairingVersion") != "3" || q.Get("redirectUri") != fixtureManagedCallback || q.Get("expiresAt") == "" {
					t.Fatalf("managed approval URL = %q", target)
				}
				state, challenge = q.Get("state"), q.Get("challenge")
				return fixtureManagedCallback + "?code=" + code + "&state=" + state, nil
			}
			if cmd == "first" {
				h.firstOpen(func(string) { h.action(t.Context(), action, value) })
			} else {
				h.action(t.Context(), action, value)
			}
			if h.selected.Origin != targetOrigin || h.selected.AccountID != "owner" || state == "" {
				t.Fatalf("action(%s) result = %+v, %s", cmd, h.selected, h.menu.snapshot().Detail)
			}
		})
	}
}

// A superseded, expired or malformed completion, cancellation, unsupported controller and failed
// exchange must leave the working local selection available and avoid a browser fallback.
func TestMacManagedPairFailures(t *testing.T) {
	for _, kind := range []string{"unsupported", "startup", "dismiss", "denied", "late", "scheme", "authority", "path", "fragment", "state", "replay", "malformed code", "exchange"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			version := 3
			if kind == "unsupported" {
				version = 2
			}
			exchanges, opens := 0, 0
			h := macHelper{selected: helperSelection{Generation: 1, Origin: "https://old.test", AccountID: "owner", KeychainSlot: "saved"}, dataDir: t.TempDir(), paths: sshConfigFixture(t), store: &memoryHelperStore{}, now: time.Now}
			previous := h.selected
			if err := saveHelperSelection(h.dataDir, previous); err != nil {
				t.Fatal(err)
			}
			h.client = managedPairingClient(t, version, func(*http.Request) (int, string) { exchanges++; return 401, "" })
			h.authenticate = func(_ context.Context, target string) (string, error) {
				opens++
				u, _ := url.Parse(target)
				state := u.Query().Get("state")
				dest := fixtureManagedCallback
				code := strings.Repeat("A", 43)
				switch kind {
				case "startup":
					return "", errors.New("cannot present a session")
				case "dismiss":
					return "", context.Canceled
				case "late":
					cancel()
				case "denied":
					return dest + "?error=access_denied&state=" + state, nil
				case "scheme":
					dest = "https://pairing/callback"
				case "authority":
					dest = "com.shiftbox.local-helper://elsewhere/callback"
				case "path":
					dest += "/other"
				case "fragment":
					state += "#fragment"
				case "state":
					state = strings.Repeat("X", 43)
				case "malformed code":
					code = strings.Repeat("Z", 43) // Invalid trailing bits in a 32-byte base64url code.
				case "replay":
					state += "&state=" + state
				}
				return dest + "?code=" + code + "&state=" + state, nil
			}
			h.action(ctx, "change", "https://new.test")
			expectOpens := 1
			if kind == "unsupported" {
				expectOpens = 0
			}
			expectExchanges := 0
			if kind == "exchange" {
				expectExchanges = 1
			}
			saved, err := committedMacSelection(h.dataDir)
			if err != nil || saved != previous || h.selected != previous || opens != expectOpens || exchanges != expectExchanges {
				t.Fatalf("%s: saved=%+v opens=%d exchanges=%d err=%v", kind, saved, opens, exchanges, err)
			}
			if kind == "unsupported" && !strings.Contains(strings.ToLower(h.menu.snapshot().Detail), "controller") {
				t.Error("unsupported controller must give actionable guidance")
			}
		})
	}
}

// Only the first interactive open offers setup. Later and wake do not initiate pairing.
func TestMacFirstInteractiveOpen(t *testing.T) {
	h := macHelper{selected: helperSelection{Origin: "https://bundled.test", KeychainSlot: "https://bundled.test"}, dataDir: t.TempDir(), store: &memoryHelperStore{}, now: time.Now}
	prompts := 0
	later := func(origin string) {
		prompts++
		if origin != h.selected.Origin {
			t.Errorf("Connect origin %q, want %q", origin, h.selected.Origin)
		}
	}
	h.refresh(t.Context())
	h.action(t.Context(), "wake", "")
	h.firstOpen(later)
	h.firstOpen(later)
	if prompts != 1 || h.pairing || h.selected.AccountID != "" {
		t.Errorf("Later: prompts=%d selection=%+v", prompts, h.selected)
	}
	paired := macHelper{selected: helperSelection{AccountID: "owner", Origin: "https://bundled.test", Generation: 1, KeychainSlot: "saved"}, dataDir: t.TempDir()}
	paired.firstOpen(func(string) { t.Error("a paired upgrade offered first setup") })
	denied := macHelper{selected: helperSelection{Origin: "https://bundled.test", KeychainSlot: "saved"}, dataDir: t.TempDir(), store: deniedMacCredentialStore{}}
	denied.firstOpen(func(string) { t.Error("an inaccessible existing pairing offered first setup") })
}

// An explicit Finder opener can reach an agent that only starts listening afterward.
// A stopped runner never leaves a durable request that fires on a later login.
func TestMacExplicitOpenHandoff(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	sent := make(chan error, 1)
	go func() { sent <- sendMacExplicitOpen(ctx, dir) }()
	received := make(chan struct{}, 1)
	ready := make(chan struct{})
	stop, err := listenMacExplicitOpen(dir, ready, func() { received <- struct{}{} })
	if err != nil {
		t.Fatal(err)
	}
	if err := <-sent; err != nil {
		stop()
		t.Fatal(err)
	}
	select {
	case <-received:
		t.Fatal("consumed setup before the AppKit menu was ready")
	case <-time.After(30 * time.Millisecond):
	}
	close(ready)
	select {
	case <-received:
	case <-ctx.Done():
		stop()
		t.Fatal("runner did not receive explicit open")
	}
	stop()
	gone, finish := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer finish()
	if err := sendMacExplicitOpen(gone, dir); err == nil {
		t.Error("absent runner accepted an explicit open")
	}
}

// If a completed request is delivered again during the next session, the old state
// must be rejected before contacting the code exchange endpoint.
func TestMacManagedSupersededCompletion(t *testing.T) {
	var stale string
	client := managedPairingClient(t, 3, nil)
	present := func(ctx context.Context, approval string) (string, error) {
		u, err := url.Parse(approval)
		if err != nil {
			t.Fatal(err)
		}
		if stale != "" {
			return stale, nil
		}
		stale = fixtureManagedCallback + "?state=" + u.Query().Get("state") + "&code=" + strings.Repeat("A", 43)
		return "", context.Canceled
	}
	if _, err := pairMacManaged(t.Context(), client, "https://controller.test", time.Now, present); !errors.Is(err, context.Canceled) {
		t.Fatalf("first session = %v, want canceled", err)
	}
	if _, err := pairMacManaged(t.Context(), client, "https://controller.test", time.Now, present); err == nil {
		t.Fatal("second session accepted superseded completion")
	}
}

// A callback arriving after the deadline cannot be redeemed even when the browser
// returns the correct proof-bound code and state after cancellation.
func TestMacManagedExpiredCompletion(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	client := managedPairingClient(t, 3, nil)
	_, err := pairMacManaged(ctx, client, "https://controller.test", time.Now, func(ctx context.Context, approval string) (string, error) {
		u, _ := url.Parse(approval)
		<-ctx.Done()
		return fixtureManagedCallback + "?state=" + u.Query().Get("state") + "&code=" + strings.Repeat("A", 43), nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("expired completion = %v, want deadline exceeded", err)
	}
}
