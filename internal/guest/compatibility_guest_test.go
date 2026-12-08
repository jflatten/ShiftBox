package guest

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestStartupReleaseSSHGuest serves the fixed subsystem in the selected
// release. Local pipes stand in for the already authenticated tunnel transport.
func TestStartupReleaseSSHGuest(t *testing.T) {
	if os.Getenv("SHIFTBOX_TEST_PAIR_SSH") == "" {
		t.Skip("run through TestReleaseGuestServiceProof")
	}
	socket := os.NewFile(3, "test listener")
	listener, err := net.FileListener(socket)
	socket.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	primary := strings.Repeat("a", 64)
	runtime := devContainer{workspace: t.TempDir(), run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if slices.Contains(args, "ls") {
			return []byte(primary), nil
		}
		return []byte("bridge"), nil
	}, sshExec: func(ctx context.Context, args ...string) *exec.Cmd {
		if !slices.Contains(args, primary) {
			t.Errorf("proof command did not select the registered primary")
		}
		switch args[len(args)-1] {
		case "-u":
			return exec.CommandContext(ctx, "printf", "1000")
		case "ssh-claude-target":
			return exec.CommandContext(ctx, "printf", "%s", `{"projectFolder":"/work/retained project"}`)
		default:
			t.Errorf("unexpected proof command: %q", args)
			return exec.CommandContext(ctx, "false")
		}
	}}
	ssh, err := newWorkspaceSSH(t.TempDir(), runtime)
	if err != nil {
		t.Fatal(err)
	}
	key := os.NewFile(4, "test host key")
	_, err = key.WriteString(ssh.hostKey)
	key.Close()
	if err != nil {
		t.Fatal(err)
	}
	var activity sshActivity
	for range 2 {
		conn, err := listener.Accept()
		if err != nil {
			t.Fatal(err)
		}
		ssh.serve(t.Context(), conn, &activity)
	}
	if !activity.latest().IsZero() {
		t.Fatal("readiness renewed workspace activity")
	}
}

// TestStartupReleaseGuest runs inside the chosen product revision. The
// controller decides which startup ordering its peer uses on the wire.
func TestStartupReleaseGuest(t *testing.T) {
	dir := os.Getenv("SHIFTBOX_TEST_PAIR_DIR")
	if dir == "" {
		t.Skip("run through TestStartupReleasePair")
	}
	cert, err := tls.LoadX509KeyPair(filepath.Join(dir, "guest.pem"), filepath.Join(dir, "key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.ReadFile(filepath.Join(dir, "root.pem"))
	if err != nil {
		t.Fatal(err)
	}
	identity := AgentIdentity{Certificate: cert, Roots: x509.NewCertPool()}
	if !identity.Roots.AppendCertsFromPEM(root) {
		t.Fatal("invalid test issuer")
	}
	client := identity.pollClient("controller.test")
	defer client.CloseIdleConnections()
	journal, err := loadLocalJournal(filepath.Join(t.TempDir(), "operation.json"))
	if err != nil {
		t.Fatal(err)
	}
	started := false
	runtime := devContainer{workspace: filepath.Join(t.TempDir(), "repo"), ide: true,
		run: func(_ context.Context, program string, args ...string) ([]byte, error) {
			switch args[0] {
			case "up":
				return fmt.Appendf(nil, `{"outcome":"success","containerId":%q,"mergedConfiguration":{}}`, strings.Repeat("a", 64)), nil
			case "container":
				return []byte(`[{"Type":"bind","Source":"` + codeServerPackage + `","Destination":"` + codeServerDir + `","RW":false}]`), nil
			case "exec":
				if slices.Contains(args, startCodeServer) {
					started = true
				}
				return nil, nil
			default:
				return nil, fmt.Errorf("unexpected fixture command %s %s", program, args[0])
			}
		}}
	poll := func() {
		t.Helper()
		input := newGuestPollRequest("1", os.Getenv("SHIFTBOX_TEST_PAIR_RELEASE"), journal)
		if _, err := pollAgent(t.Context(), client, os.Getenv("SHIFTBOX_TEST_PAIR_URL")+pollPath, input, journal, runtime, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	poll()
	early := os.Getenv("SHIFTBOX_TEST_PAIR_ORDER") == "early"
	if started == early || !journal.report().Evidence.WaitForReached {
		t.Fatalf("at gate: browser started = %t, receipt = %+v, expected early = %t", started, journal.report(), early)
	}
	poll()
}
