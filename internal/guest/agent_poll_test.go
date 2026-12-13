package guest_test

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/guest"
	"github.com/jflatten/ShiftBox/internal/web"
	"github.com/jflatten/ShiftBox/internal/workspace"
)

// TestReleaseGuestServiceProof exercises this controller's independent SSH
// and Claude checks against a separately built supported guest, including its
// actual subsystem dispatcher, host key and developer command boundaries.
func TestReleaseGuestServiceProof(t *testing.T) {
	peer := os.Getenv("SHIFTBOX_TEST_GUEST_BINARY")
	if peer == "" {
		t.Skip("select the independently built guest test binary")
	}
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	socket, err := listener.File()
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, peer, "-test.run=^TestStartupReleaseSSHGuest$", "-test.timeout=15s")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	cmd.Env = append(os.Environ(), "SHIFTBOX_TEST_PAIR_SSH=1")
	cmd.ExtraFiles = []*os.File{socket, writer}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cancel()
			_ = cmd.Wait()
		}
	}()
	writer.Close()
	raw, err := io.ReadAll(io.LimitReader(reader, 4096))
	if err != nil {
		t.Fatal(err)
	}
	open := func(ctx context.Context, _ string, _ int64, _ string) (net.Conn, string, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", listener.Addr().String())
		return conn, string(raw), err
	}
	legacy := os.Getenv("SHIFTBOX_TEST_PAIR_RELEASE") == "previous"
	for _, id := range []string{workspace.ServiceSSH, workspace.ServiceClaude} {
		o := web.ProbeSSHRoute(ctx, open, "retained", 1, strings.Repeat("a", 64), id, legacy)
		if !o.Available || (id == workspace.ServiceClaude && o.ProjectFolder != "/work/retained project") {
			t.Fatalf("paired guest %s proof = %+v", id, o)
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}

// TestAgentPollUsesClientIdentity checks that the agent proves its identity
// to the internal listener and sends the expected protocol and release.
func TestAgentPollUsesClientIdentity(t *testing.T) {
	certPEM, keyPEM, key, cert := authorityFixture(t)
	ca, err := guest.LoadCA(certPEM, keyPEM, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A previous controller rejects every unknown JSON field. New guests
		// advertise support on the authenticated request before extending it.
		var request struct {
			ProtocolVersion string `json:"protocolVersion"`
			GuestRelease    string `json:"guestRelease"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if r.Header.Get("ShiftBox-VSCode-Settings") != "1" {
			t.Error("first authenticated poll omitted the VS Code settings capability")
		}
		if r.Header.Get("ShiftBox-Dotfiles") != "1" {
			t.Error("first authenticated poll omitted the dotfiles capability")
		}
		if r.Header.Get("ShiftBox-Service-Startup") != "1" {
			t.Error("first authenticated poll omitted the service startup capability")
		}
		if err := decoder.Decode(&request); err != nil ||
			request.ProtocolVersion != "1" || request.GuestRelease != "test" ||
			r.Method != http.MethodPost || r.URL.Path != "/internal/v1/guest/poll" || len(r.TLS.VerifiedChains) == 0 {
			t.Error("unexpected authenticated poll request")
			w.WriteHeader(400)
			return
		}
		_, _ = w.Write([]byte(`{"protocolVersion":"1","workspaceGeneration":1,"desiredState":"running","serverTime":"2026-11-14T00:00:00Z","operation":null,"certificate":{"renewAfter":"2026-11-14T04:00:00Z"},"nextPollAfterSeconds":30}`))
	}))
	server.TLS = guest.ServerTLS(leafFixture(t, key, cert, false), ca)
	server.StartTLS()
	defer server.Close()
	clientLeaf := leafFixture(t, key, cert, true)
	config := guest.ClientTLS(clientLeaf, ca, "controller.test")
	identity := guest.AgentIdentity{Certificate: clientLeaf, Roots: config.RootCAs}
	if err := identity.Poll(t.Context(), server.URL+"/internal/v1/guest/poll", "controller.test", "1", "test"); err != nil {
		t.Fatalf("authenticated poll: %v", err)
	}
}
