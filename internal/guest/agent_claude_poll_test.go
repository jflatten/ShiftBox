package guest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// TestClaudePollRuntimeSelection checks a live desktop runtime outside PATH, including version and configuration ambiguity.
func TestClaudePollRuntimeSelection(t *testing.T) {
	dir, proc := t.TempDir(), t.TempDir()
	if _, err := findClaudeRuntime(dir, proc); err == nil {
		t.Fatal("missing installation was accepted")
	}
	first, second := filepath.Join(dir, "2.1.9"), filepath.Join(dir, "2.1.10")
	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, nil, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := findClaudeRuntime(dir, proc); err == nil {
		t.Fatal("ambiguous installed versions were accepted")
	}
	process := func(pid, executable, config string) {
		t.Helper()
		root := filepath.Join(proc, pid)
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(executable, filepath.Join(root, "exe")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "environ"), []byte("CLAUDE_CONFIG_DIR="+config+"\x00"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	process("37", first, "/developer/team")
	got, err := findClaudeRuntime(dir, proc)
	if err != nil || got.path != first || got.config != "/developer/team" || len(got.pids) != 1 || got.pids[0] != 37 {
		t.Fatalf("wrong active runtime or configuration: %v", err)
	}
	process("52", second, "/developer/team")
	if _, err := findClaudeRuntime(dir, proc); err == nil {
		t.Fatal("conflicting active versions were accepted")
	}
}

// TestClaudePollObserver checks cadence through fast startup polls, unknown samples, waiting, resume and primary replacement.
func TestClaudePollObserver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		observer := newClaudePollObserver()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var calls atomic.Int32
		go observer.run(ctx, func(ctx context.Context) (claudeActivitySample, error) {
			state := claudeActivitySample{Primary: "first", SampledAt: time.Now()}
			if _, ok := ctx.Deadline(); !ok {
				t.Error("sample needs a deadline")
			}
			switch calls.Add(1) {
			case 1, 5:
				state.Active = true
			case 2:
				return state, errors.New("unavailable")
			case 6:
				state.Primary = "replacement"
			}
			return state, nil
		})
		const endpoint = "controller"
		observer.configure(endpoint, 1)
		synctest.Wait()
		started := time.Now()
		check := func(want time.Time) {
			t.Helper()
			got := observer.activityAt(endpoint, 1, time.Now())
			if (got == nil) != want.IsZero() || (got != nil && !got.Equal(want)) {
				t.Fatalf("activity = %v, want %v", got, want)
			}
		}
		check(started)
		for range 29 {
			time.Sleep(time.Second)
			observer.configure(endpoint, 1)
		}
		if calls.Load() != 1 {
			t.Fatalf("fast polls sampled %d times", calls.Load())
		}
		time.Sleep(time.Second)
		synctest.Wait()
		check(started)
		time.Sleep(30 * time.Second)
		synctest.Wait()
		stopped := time.Now()
		check(stopped)
		time.Sleep(30 * time.Second)
		synctest.Wait()
		check(stopped)
		time.Sleep(30 * time.Second)
		synctest.Wait()
		check(time.Now())
		time.Sleep(30 * time.Second)
		synctest.Wait()
		check(time.Time{})
	})
}

// TestClaudePollSampleFence holds an old sample past a generation change and verifies cancellation and nonoverlap.
func TestClaudePollSampleFence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		observer := newClaudePollObserver()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var calls atomic.Int32
		go observer.run(ctx, func(ctx context.Context) (claudeActivitySample, error) {
			if calls.Add(1) == 1 {
				<-ctx.Done()
				return claudeActivitySample{Primary: "superseded", Active: true, SampledAt: time.Now()}, nil
			}
			return claudeActivitySample{Primary: "new", Active: false, SampledAt: time.Now()}, nil
		})
		observer.configure("controller", 1)
		synctest.Wait()
		observer.configure("controller", 2)
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if got := observer.activityAt("controller", 2, time.Now()); got != nil || calls.Load() != 1 {
			t.Fatalf("late result = %v, calls = %d", got, calls.Load())
		}
		time.Sleep(20 * time.Second)
		synctest.Wait()
		if got := observer.activityAt("controller", 2, time.Now()); got != nil || calls.Load() != 2 {
			t.Fatalf("replacement = %v, calls = %d", got, calls.Load())
		}
	})
}

// TestClaudePollDowngrade sends a base request to an unknown controller, then verifies that an older strict decoder
// replacing it can reject the timestamp and still receive exactly one base poll on the same connection credentials.
func TestClaudePollDowngrade(t *testing.T) {
	observer := newClaudePollObserver()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go observer.run(ctx, func(context.Context) (claudeActivitySample, error) {
		return claudeActivitySample{Primary: "primary", Active: true, SampledAt: time.Now()}, nil
	})
	journal, err := loadLocalJournal(filepath.Join(t.TempDir(), "journal.json"))
	if err != nil {
		t.Fatal(err)
	}
	tunnel := &agentTunnel{claude: observer}
	requests := 0
	client := &http.Client{Transport: guestUpdateTransport(func(r *http.Request) (*http.Response, error) {
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		_, observed := body["claudeActivityAt"]
		requests++
		if observed != (requests == 2) {
			t.Fatalf("poll %d activity present = %v", requests, observed)
		}
		header := make(http.Header)
		if requests == 1 {
			header.Set(ClaudeActivityHeader, "1")
		}
		if requests == 2 {
			return &http.Response{StatusCode: 400, Header: header, Body: http.NoBody}, nil
		}
		return &http.Response{StatusCode: 200, Header: header, Body: io.NopCloser(strings.NewReader(
			`{"protocolVersion":"1","workspaceGeneration":1,"desiredState":"running","serverTime":"2026-11-14T00:00:00Z","operation":null,"certificate":{"renewAfter":"2026-11-14T04:00:00Z"},"nextPollAfterSeconds":30}`))}, nil
	})}
	const endpoint = "https://controller.test/internal/v1/guest/poll"
	poll := func() {
		t.Helper()
		if _, err := pollAgent(ctx, client, endpoint, newGuestPollRequest("1", "test", nil), journal, devContainer{}, tunnel, nil); err != nil {
			t.Fatal(err)
		}
	}
	poll()
	select {
	case <-observer.wake:
	case <-time.After(2 * time.Second):
		t.Fatal("negotiated report never arrived")
	}
	if got := observer.activityAt("different controller", 1, time.Now()); got != nil {
		t.Fatal("observation crossed controllers")
	}
	poll()
	poll()
	if requests != 4 {
		t.Fatalf("received %d polls, want 4", requests)
	}
}
