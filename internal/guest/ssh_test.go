package guest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/workspacessh"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// TestWorkspaceSSHCommandLifecycle verifies an authenticated tunnel stream
// runs commands, reports input without counting idle shells or keepalives,
// returns exit status, and closes on revocation.
func TestWorkspaceSSHCommandLifecycle(t *testing.T) {
	id := strings.Repeat("9", 64)
	runtime := devContainer{
		workspace: t.TempDir(),
		run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if args[1] == "ls" {
				return []byte(id), nil
			}
			return []byte("bridge"), nil
		},
		sshExec: func(ctx context.Context, args ...string) *exec.Cmd {
			if args[len(args)-1] == `exec "${SHELL:-/bin/sh}"` {
				return exec.CommandContext(ctx, "/bin/cat")
			}
			if args[len(args)-1] == "long command" {
				return exec.CommandContext(ctx, "/bin/sleep", "60")
			}
			if slices.Contains(args, "ssh-forward") {
				return exec.CommandContext(ctx, "/bin/sh", "-c", "printf '\\001'; exec /bin/cat")
			}
			return exec.CommandContext(ctx, "/bin/sh", "-c", "printf 'result'; exit 7")
		},
	}
	service, err := newWorkspaceSSH(t.TempDir(), runtime)
	if err != nil {
		t.Fatal(err)
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(service.hostKey))
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	activity := &sshActivity{}
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			service.serve(ctx, conn, activity)
		}
		done <- err
	}()
	client, err := ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{
		User: "untrusted-client-username", HostKeyCallback: ssh.FixedHostKey(key), Timeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if got := activity.latest(); !got.IsZero() {
		t.Fatalf("SSH handshake recorded activity at %v, want none", got)
	}
	idle, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	input, err := idle.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := idle.Shell(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := client.SendRequest("keepalive@openssh.com", true, nil); err != nil {
		t.Fatal(err)
	}
	if got := activity.latest(); !got.IsZero() {
		t.Fatalf("idle shell and keepalive recorded activity at %v, want none", got)
	}
	if _, err := io.WriteString(input, "workspace input\n"); err != nil {
		t.Fatal(err)
	}
	if err := input.Close(); err != nil {
		t.Fatal(err)
	}
	if err := idle.Wait(); err != nil {
		t.Fatal(err)
	}
	inputAt := activity.latest()
	if inputAt.IsZero() {
		t.Fatal("shell input did not record SSH activity")
	}
	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	output, err := session.Output("fixture command")
	var exit *ssh.ExitError
	if string(output) != "result" || !errors.As(err, &exit) || exit.ExitStatus() != 7 {
		t.Fatalf("SSH exec = %q, %v, want exact output and status 7", output, err)
	}
	if got := activity.latest(); !got.After(inputAt) {
		t.Errorf("SSH exec recorded activity at %v, want newer than shell input %v", got, inputAt)
	}
	session, err = client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	// OpenSSH can force a PTY when local stdin has no terminal dimensions.
	if err := session.RequestPty("xterm-256color", 0, 0, nil); err != nil {
		t.Fatalf("SSH forced PTY without dimensions = %v, want default size", err)
	}
	output, err = session.CombinedOutput("fixture command")
	if string(output) != "result" || !errors.As(err, &exit) || exit.ExitStatus() != 7 {
		t.Fatalf("SSH PTY exec = %q, %v, want output and status 7", output, err)
	}
	if conn, err := client.Dial("tcp", "192.0.2.12:80"); err == nil {
		conn.Close()
		t.Fatal("SSH allowed a forward outside devcontainer loopback")
	}
	beforeForward := activity.latest()
	forward, err := client.Dial("tcp", "127.0.0.1:1455")
	if err != nil {
		t.Fatal(err)
	}
	defer forward.Close()
	if got := activity.latest(); !got.Equal(beforeForward) {
		t.Errorf("idle forwarded channel changed SSH activity from %v to %v", beforeForward, got)
	}
	data := []byte("client application request")
	if _, err := forward.Write(data); err != nil {
		t.Fatal(err)
	}
	echo := make([]byte, len(data))
	if _, err := io.ReadFull(forward, echo); err != nil || !slices.Equal(echo, data) {
		t.Fatalf("SSH forward echoed %q (%v), want %q", echo, err, data)
	}
	if got := activity.latest(); !got.After(beforeForward) {
		t.Errorf("forwarded client data recorded activity at %v, want newer than %v", got, beforeForward)
	}
	_ = forward.Close()
	session, err = client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Start("long command"); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("SSH handler did not release its running command after cancellation")
	}
}

// TestWorkspaceSSHHostKeyPersists verifies ordinary agent restarts keep the
// host key and a damaged key is never silently replaced.
func TestWorkspaceSSHHostKeyPersists(t *testing.T) {
	state := t.TempDir()
	original, err := newWorkspaceSSH(state, devContainer{})
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := newWorkspaceSSH(state, devContainer{})
	if err != nil || original.hostKey != restarted.hostKey {
		t.Fatalf("newWorkspaceSSH after restart = %v, want the original key", err)
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(original.hostKey))
	if err != nil || key.Type() != ssh.KeyAlgoED25519 {
		t.Fatalf("SSH public key = %v, %v, want Ed25519", key, err)
	}
	keyPath := filepath.Join(state, "ssh-host-key")
	info, err := os.Stat(keyPath)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("SSH private key file = %v, %v, want mode 0600", info, err)
	}
	if err := os.WriteFile(keyPath, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := newWorkspaceSSH(state, devContainer{}); err == nil {
		t.Fatal("newWorkspaceSSH with a damaged key succeeded, want failure")
	}
}

// TestWorkspaceSSHUsesPrimaryExecContext verifies every channel is tied to
// the fixed developer container and keeps binary output out of a PTY.
func TestWorkspaceSSHUsesPrimaryExecContext(t *testing.T) {
	id := strings.Repeat("a", 64)
	project := t.TempDir()
	runtime := devContainer{
		workspace: project,
		config:    "config/custom.json",
		run: func(_ context.Context, program string, args ...string) ([]byte, error) {
			inventory := []string{"container", "ls", "--quiet", "--no-trunc", "--filter", "label=" + developmentLabel}
			inspect := []string{"container", "inspect", "--format", "{{.HostConfig.NetworkMode}}", "--", id}
			switch {
			case program == "/usr/bin/docker" && slices.Equal(args, inventory):
				return []byte(id + "\n"), nil
			case program == "/usr/bin/docker" && slices.Equal(args, inspect):
				return []byte("none\n"), nil
			default:
				t.Errorf("SSH target called %s %q", program, args)
				return nil, os.ErrInvalid
			}
		},
		sshExec: func(ctx context.Context, args ...string) *exec.Cmd {
			return exec.CommandContext(ctx, "fixture", args...)
		},
	}
	target, err := runtime.workspaceSSHTarget(t.Context())
	if err != nil || target.id != id || !target.forwarding {
		t.Fatalf("workspaceSSHTarget = %v, %v, want the primary container", target.id, err)
	}
	cmd := target.command(t.Context(), "", []string{workspaceSSHBinary, "ssh-sftp"})
	want := []string{
		"fixture", "exec", "--workspace-folder", project, "--docker-path", "/usr/bin/docker",
		"--docker-compose-path", "/bin/false", "--log-format", "text", "--id-label", developmentLabel,
		"--config", filepath.Join(project, "config/custom.json"), "--container-id", id, workspaceSSHBinary, "ssh-sftp",
	}
	if !slices.Equal(cmd.Args, want) {
		t.Errorf("SSH command = %q, want %q", cmd.Args, want)
	}
	runtime.run = func(context.Context, string, ...string) ([]byte, error) {
		return []byte(id + "\n" + id + "\n"), nil
	}
	if _, err := runtime.workspaceSSHTarget(t.Context()); err == nil {
		t.Error("workspaceSSHTarget with ambiguous inventory succeeded, want failure")
	}
}

// TestWorkspaceSSHForwardingIsLocal verifies editor forwarding reaches only
// container loopback and cannot run with a shared network namespace.
func TestWorkspaceSSHForwardingIsLocal(t *testing.T) {
	for _, tc := range []struct {
		host string
		port uint32
		want string
	}{
		{host: "localhost", port: 40123, want: "127.0.0.1:40123"},
		{host: "::1", port: 40123, want: "[::1]:40123"},
		{host: "172.17.0.1", port: 40123},
		{host: "loopback.example", port: 40123},
		{host: "::", port: 40123},
		{host: "localhost", port: 0},
		{host: "localhost", port: 65536},
	} {
		if got := workspaceSSHForwardAddress(tc.host, tc.port); got != tc.want {
			t.Errorf("workspaceSSHForwardAddress(%q, %d) = %q, want %q", tc.host, tc.port, got, tc.want)
		}
	}
	for _, mode := range []string{"host", "container:other", ""} {
		if workspaceSSHForwarding(mode) {
			t.Errorf("workspaceSSHForwarding(%q) = true, want false", mode)
		}
	}
}

// TestWorkspaceSSHSessionCommands verifies the standard shell, exec, and
// bootstrap subsystem select fixed container commands.
func TestWorkspaceSSHSessionCommands(t *testing.T) {
	for _, tc := range []struct {
		name    string
		payload []byte
		want    []string
	}{
		{name: "shell", want: []string{"/bin/sh", "-c", `exec "${SHELL:-/bin/sh}"`}},
		{name: "exec", payload: ssh.Marshal(struct{ Command string }{"exit 7"}), want: []string{"/bin/sh", "-c", `exec "${SHELL:-/bin/sh}" -c "$1"`, "shiftbox-ssh", "exit 7"}},
		{name: "subsystem", payload: ssh.Marshal(struct{ Name string }{"sftp"}), want: []string{workspaceSSHBinary, "ssh-sftp"}},
		{name: "subsystem", payload: ssh.Marshal(struct{ Name string }{"arbitrary"})},
		{name: "exec", payload: []byte("malformed")},
	} {
		if got := workspaceSSHSessionArgs(tc.name, tc.payload); !slices.Equal(got, tc.want) {
			t.Errorf("workspaceSSHSessionArgs(%q, %q) = %q, want %q", tc.name, tc.payload, got, tc.want)
		}
	}
}

// TestClaudeTargetCommand reads the effective working directory inside the developer
// process, preserves Unicode and spaces, and accepts no client-selected path.
func TestClaudeTargetCommand(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "München demo")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(folder)
	var response bytes.Buffer
	if err := RunWorkspaceSSHCommand(t.Context(), []string{"ssh-claude-target"}, nil, &response); err != nil {
		t.Fatal(err)
	}
	got, err := workspacessh.ReadClaudeTarget(&response)
	if err != nil || got.ProjectFolder != folder {
		t.Fatalf("target response = %q, %v, want %q", got.ProjectFolder, err, folder)
	}
	if err := RunWorkspaceSSHCommand(t.Context(), []string{"ssh-claude-target", "/elsewhere"}, nil, &response); err == nil {
		t.Fatal("accepted an argument to the project folder query")
	}
}

// TestClaudeTargetSSHSession verifies pinned SSH dispatch, requires the original
// primary even when its replacement is running, and refuses PTY or arguments.
func TestClaudeTargetSSHSession(t *testing.T) {
	id := strings.Repeat("a", 64)
	var primary atomic.Value
	var replaceDuringRead atomic.Bool
	primary.Store(id)
	root := t.TempDir()
	const want = "/work trees/Glück"
	runtime := devContainer{workspace: root, config: "custom/devcontainer.json",
		run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if args[1] == "ls" {
				return []byte(primary.Load().(string)), nil
			}
			return []byte("bridge"), nil
		},
		sshExec: func(ctx context.Context, args ...string) *exec.Cmd {
			suffix := []string{"--config", filepath.Join(root, "custom/devcontainer.json"), "--container-id", id, workspaceSSHBinary, "ssh-claude-target"}
			if !slices.Equal(args[len(args)-len(suffix):], suffix) {
				t.Errorf("unexpected container exec arguments %q", args)
			}
			if replaceDuringRead.Load() {
				primary.Store(strings.Repeat("c", 64))
			}
			return exec.CommandContext(ctx, "/usr/bin/printf", "%s", `{"projectFolder":"/work trees/Glück"}`)
		},
	}
	client, activity := claudeSSHFixture(t, runtime)
	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	response, err := session.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := session.RequestSubsystem(workspacessh.ClaudeTargetSubsystem); err != nil {
		t.Fatal(err)
	}
	got, err := workspacessh.ReadClaudeTarget(response)
	if err != nil || got.ProjectFolder != want || !activity.latest().IsZero() {
		t.Fatalf("target = %q, %v, activity %v", got.ProjectFolder, err, activity.latest())
	}
	for _, tc := range []struct {
		name, primary, subsystem string
		pty                      bool
	}{
		{"unexpected argument", id, workspacessh.ClaudeTargetSubsystem + " /other", false},
		{"older subsystem", id, "shiftbox-claude-target-v0", false},
		{"PTY", id, workspacessh.ClaudeTargetSubsystem, true},
		{"replaced primary", strings.Repeat("b", 64), workspacessh.ClaudeTargetSubsystem, false},
		{"ambiguous primary", id + "\n" + strings.Repeat("b", 64), workspacessh.ClaudeTargetSubsystem, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			primary.Store(tc.primary)
			session, err := client.NewSession()
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			if tc.pty {
				if err := session.RequestPty("xterm", 24, 80, nil); err != nil {
					t.Fatal(err)
				}
			}
			if err := session.RequestSubsystem(tc.subsystem); err == nil {
				t.Fatal("accepted invalid target request")
			}
		})
	}
	// A rebuild can replace the primary while the path subprocess is running.
	primary.Store(id)
	replaceDuringRead.Store(true)
	session, err = client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if err := session.RequestSubsystem(workspacessh.ClaudeTargetSubsystem); err == nil {
		t.Error("published a folder from a primary replaced during the query")
	}

}

func claudeSSHFixture(t *testing.T, runtime devContainer, probeUser ...string) (*ssh.Client, *sshActivity) {
	t.Helper()
	service, err := newWorkspaceSSH(t.TempDir(), runtime)
	if err != nil {
		t.Fatal(err)
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(service.hostKey))
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	activity := &sshActivity{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if conn, err := listener.Accept(); err == nil {
			service.serve(ctx, conn, activity)
		}
	}()
	t.Cleanup(func() { cancel(); listener.Close(); <-done })
	user := "developer"
	if len(probeUser) > 0 {
		user = probeUser[0]
	}
	client, err := ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{User: user, HostKeyCallback: ssh.FixedHostKey(key), Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return client, activity
}

// TestClaudeDesktopRemoteTransport exercises first-install exec, an actual helper
// binary uploaded over SFTP, and its stdio RPC bridge over a second SSH channel.
// The opt-in fixture is a fresh, network-isolated Linux container with /home/developer
// writable by uid 65534 and the built ShiftBox agent at workspaceSSHBinary.
func TestClaudeDesktopRemoteTransport(t *testing.T) {
	container, binary := os.Getenv("SHIFTBOX_TEST_CLAUDE_GUEST_CONTAINER"), os.Getenv("SHIFTBOX_TEST_CLAUDE_SSH_BINARY")
	if container == "" || binary == "" {
		t.Skip("requires a disposable Linux guest and the installed Desktop build's Linux helper")
	}
	id := strings.Repeat("d", 64)
	runtime := devContainer{
		workspace: "/home/developer", config: ".devcontainer/devcontainer.json",
		run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if args[1] == "ls" {
				return []byte(id), nil
			}
			return []byte("none"), nil
		},
		sshExec: func(ctx context.Context, args ...string) *exec.Cmd {
			i := slices.Index(args, "--container-id")
			if i < 0 || i+2 >= len(args) || args[i+1] != id {
				panic("fixture lost pinned primary")
			}
			flags := []string{"exec", "-i", "--user", "65534:65534", "--workdir", "/home/developer", "--env", "HOME=/home/developer", container}
			return exec.CommandContext(ctx, "docker", append(flags, args[i+2:]...)...)
		},
	}
	client, activity := claudeSSHFixture(t, runtime)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { client.Close() })
	defer stop()
	run := func(command string) []byte {
		t.Helper()
		session, err := client.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		defer session.Close()
		out, err := session.CombinedOutput(command)
		if err != nil {
			t.Fatalf("remote fixture command failed: %v (%q)", err, out)
		}
		return out
	}
	const srvDir = "/home/developer/.claude/remote/srv/fixture-version"
	const runDir = "/home/developer/.claude/remote/run/fixture-computer"
	const server = srvDir + "/server"
	socket := runDir + "/rpc.sock"
	run("umask 077 && mkdir -p " + srvDir + " " + runDir)
	beforeTransfer := activity.latest()
	files, err := sftp.NewClient(client)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	src, err := os.Open(binary)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := files.Create(server)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	if err := files.Chmod(server, 0700); err != nil {
		t.Fatal(err)
	}
	if !activity.latest().After(beforeTransfer) {
		t.Fatal("SFTP upload did not count as activity")
	}
	if got := string(run(server + " --version")); !strings.Contains(got, "claude-ssh ") {
		t.Fatalf("unexpected remote helper version: %q", got)
	}
	type bridgeCase struct {
		Name    string
		Command string
	}
	cases := []bridgeCase{{"direct", server + " --bridge --socket " + socket}}
	if captures := os.Getenv("SHIFTBOX_TEST_CLAUDE_PROBES"); captures != "" {
		// Install a harmless version probe so the native command can inspect its
		// candidate CLI and proceed to the real helper without a Claude account.
		run(`mkdir -p .claude/remote/ccd-cli && printf '#!/bin/sh\necho 1.0\n' > .claude/remote/ccd-cli/fixture-cli && chmod 700 .claude/remote/ccd-cli/fixture-cli`)
		raw, err := os.ReadFile(captures)
		if err != nil {
			t.Fatal(err)
		}
		var recorded []bridgeCase
		if err := json.Unmarshal(raw, &recorded); err != nil || len(recorded) != 12 {
			t.Fatalf("expected twelve Desktop probe variants: %v", err)
		}
		cases = append(cases, recorded...)
	}
	// Only the private socket peer is simulated. Upload, version probe, SSH
	// exec, helper bridge and RPC byte exchange run their normal paths.
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			peer, err := client.NewSession()
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			ready, err := peer.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := peer.Start(`perl -MIO::Socket::UNIX -e 'unlink $ARGV[0]; $s=IO::Socket::UNIX->new(Type=>SOCK_STREAM,Local=>$ARGV[0],Listen=>1) or die $!; chmod 0600,$ARGV[0]; syswrite(STDOUT,"R"); $c=$s->accept; while(sysread($c,$b,1024)){syswrite($c,$b)}' ` + socket); err != nil {
				t.Fatal(err)
			}
			var started [1]byte
			if _, err := io.ReadFull(ready, started[:]); err != nil || started[0] != 'R' {
				t.Fatalf("socket fixture readiness %q, %v", started, err)
			}
			beforeRPC := activity.latest()
			bridge, err := client.NewSession()
			if err != nil {
				t.Fatal(err)
			}
			defer bridge.Close()
			in, err := bridge.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			out, err := bridge.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := bridge.Start(tc.Command); err != nil {
				t.Fatal(err)
			}
			reader := bufio.NewReader(out)
			if tc.Name != "direct" {
				for {
					line, err := reader.ReadString('\n')
					if err != nil {
						t.Fatalf("native probe exited before its bridge marker: %v", err)
					}
					if strings.HasPrefix(line, "__PRBEND__") {
						break
					}
				}
				if isClaudeBridgeExec("true; "+tc.Command) || isClaudeBridgeExec(strings.Replace(tc.Command, "printenv HOME", "whoami", 1)) {
					t.Error("classified a modified native shell command as idle")
				}
			}
			data := []byte{0, 255, 'R', 'P', 'C', '\n'}
			if _, err := in.Write(data); err != nil {
				t.Fatal(err)
			}
			if err := in.Close(); err != nil {
				t.Fatal(err)
			}
			echo, err := io.ReadAll(reader)
			if err != nil || !bytes.Equal(data, echo) {
				t.Fatalf("native bridge returned %x, %v; want %x", echo, err, data)
			}
			if err := bridge.Wait(); err != nil {
				t.Fatal(err)
			}
			if err := peer.Wait(); err != nil {
				t.Fatal(err)
			}
			if !activity.latest().Equal(beforeRPC) {
				t.Error("native probe or idle RPC payload refreshed workspace activity")
			}
		})
	}
}

// TestClaudeBridgeActivity keeps ordinary commands, compound shell programs and
// similarly named files under the existing SSH input accounting rules.
func TestClaudeBridgeActivity(t *testing.T) {
	const binary = "/home/dev/.claude/remote/srv/v1/server"
	const socket = "/home/dev/.claude/remote/run/mac/rpc.sock"
	// Desktop pins PATH before opening its idle RPC stream on a fresh workspace.
	const pinned = `export _ccd_p="$PATH"; eval export PATH=/usr/bin:/bin:/usr/sbin:/sbin:/run/current-system/sw/bin:/run/current-system/profile/bin || unset _ccd_p; sh -c 'PATH="${_ccd_p:-$PATH}"; export PATH; unset _ccd_p; exec "$@"' sh `
	const guard = `test "$HOME" = '/home/dev' || exec sh -c 'case x$HOME in x"$1") exit 95;; x) exit 94;; x"$1"/) exit 96;; esac; case x$HOME/ in x"$1") exit 96;; esac; exit 93' sh '/home/dev' || exit 93; `
	guarded := strings.Replace(pinned, "sh -c", guard+"sh -c", 1)
	for _, tc := range []struct {
		command string
		bridge  bool
	}{
		{guarded + "'" + binary + "' '--bridge' '--socket' '" + socket + "'", true},
		{strings.Replace(guarded, "exit 95", "date", 1) + binary + " --bridge --socket " + socket, false},
		{pinned + "'" + binary + "' '--bridge' '--socket' '" + socket + "'", true},
		{pinned + binary + " --bridge --socket " + socket + "; date", false},
		{binary + " --bridge --socket " + socket, true},
		{"'" + binary + "' '--bridge' '--socket' '" + socket + "'", true},
		{"exec '" + binary + "' --bridge --socket '" + socket + "'", true},
		{"echo " + binary + " --bridge --socket " + socket, false},
		{binary + " --bridge --socket " + socket + "; date", false},
		{binary + " --bridge --socket " + socket + " &", false},
		{binary + " --bridge --socket /tmp/rpc.sock", false},
		{binary + " --bridge --socket /home/other/.claude/remote/run/mac/rpc.sock", false},
		{binary + " --bridge --socket /home/dev/.claude/remote/run/../rpc.sock", false},
		{"/tmp/server --bridge --socket " + socket, false},
		{binary + " --serve --socket " + socket, false},
	} {
		if got := isClaudeBridgeExec(tc.command); got != tc.bridge {
			t.Errorf("isClaudeBridgeExec(%q)=%t, want %t", tc.command, got, tc.bridge)
		}
	}
}

// TestClaudeReconnectProbeActivity replays a native SSH command captured on
// reconnect. The fixture stays on the qualification Mac, outside the repository.
func TestClaudeReconnectProbeActivity(t *testing.T) {
	file := os.Getenv("SHIFTBOX_CLAUDE_RECONNECT_FIXTURE")
	if file == "" {
		t.Skip("requires a captured Claude Desktop reconnect command (JSON string)")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var command string
	if err := json.Unmarshal(data, &command); err != nil {
		t.Fatal(err)
	}
	if !isClaudeBridgeExec(command) {
		t.Fatal("isClaudeBridgeExec(native reconnect) = false, want true")
	}
	for _, altered := range []string{
		strings.Replace(command, "eval ", "date; eval ", 1),
		strings.Replace(command, "echo __PRBG__", "id; echo __PRBG__", 1),
		strings.Replace(command, "--bridge --socket", "--help --socket", 1),
		command + "; date",
	} {
		if isClaudeBridgeExec(altered) {
			t.Error("isClaudeBridgeExec(modified reconnect) = true, want false")
		}
	}
}

// TestDeveloperReadinessSession proves a command can run as the configured
// developer in this primary, without counting the probe as developer activity.
func TestDeveloperReadinessSession(t *testing.T) {
	id := strings.Repeat("c", 64)
	var primary atomic.Value
	primary.Store(id)
	root := t.TempDir()
	var fails atomic.Bool
	runtime := devContainer{workspace: root, config: "custom/devcontainer.json",
		run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if args[1] == "ls" {
				return []byte(primary.Load().(string)), nil
			}
			return []byte("bridge"), nil
		},
		sshExec: func(ctx context.Context, args ...string) *exec.Cmd {
			want := []string{"--config", filepath.Join(root, "custom/devcontainer.json"), "--container-id", id, "id", "-u"}
			if len(args) < len(want) || !slices.Equal(args[len(args)-len(want):], want) {
				t.Errorf("developer readiness exec = %q, want suffix %q", args, want)
			}
			if fails.Load() {
				return exec.CommandContext(ctx, "/usr/bin/false")
			}
			return exec.CommandContext(ctx, "/usr/bin/printf", "1000\n")
		},
	}
	client, activity := claudeSSHFixture(t, runtime, "shiftbox-probe-"+id)
	for _, tc := range []struct {
		name, primary    string
		fails, available bool
	}{
		{"developer in final container", id, false, true},
		{"command failed", id, true, false},
		{"primary replaced", strings.Repeat("d", 64), false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			primary.Store(tc.primary)
			fails.Store(tc.fails)
			s, err := client.NewSession()
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			out, err := s.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			err = s.RequestSubsystem("shiftbox-readiness-v1")
			if (err == nil) != tc.available {
				t.Fatalf("developer readiness = %v, want available %t", err, tc.available)
			}
			if err == nil {
				b, err := io.ReadAll(out)
				if err != nil || string(b) != "ready\n" {
					t.Errorf("readiness reply = %q, %v, want ready", b, err)
				}
			}
			if got := activity.latest(); !got.IsZero() {
				t.Errorf("developer readiness recorded activity at %v, want none", got)
			}
		})
	}
}
