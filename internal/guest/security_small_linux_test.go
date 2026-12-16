//go:build linux && security_trial

package guest

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/security"
)

// TestSmallRuntime runs exclusively on the disposable, isolated Linux guest.
// The VM and both test containers contain dummy data only. The host setting
// exists in a private mount namespace and the Unix listener has no Docker API.
func TestSmallRuntime(t *testing.T) {
	if os.Getenv("SHIFTBOX_SECURITY_SMALL") != "disposable" {
		t.Skip("requires disposable private trial image")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	run := func(name string, args ...string) string {
		out, err := exec.CommandContext(ctx, name, args...).Output()
		if err != nil {
			t.Fatalf("trial command %s failed: %v", name, err)
		}
		return strings.TrimSpace(string(out))
	}
	root := t.TempDir()
	for _, d := range []string{"etc", "run", ".aws"} {
		if err := os.Mkdir(filepath.Join(root, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	cred := filepath.Join(root, ".aws/credentials")
	if err := os.WriteFile(cred, []byte("dummy"), 0600); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(root, "run/docker.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	events := make(chan security.Event, 100)
	m := &runtimeMonitor{sensor: fixtureRuntimeSensor(security.Setup), emit: func(e security.Event) {
		select {
		case events <- e:
		default:
			t.Error("trial overflow")
		}
	}}
	m.sensor.ContainerID = ""
	start := time.Now()
	m.start(ctx)
	defer m.stop()
	m.mu.Lock()
	ready := !m.probe.IsZero()
	m.mu.Unlock()
	if !ready {
		t.Fatal("no initial runtime proof")
	}
	t.Logf("kernel ready in %s", time.Since(start))
	for i := range 2 {
		m.begin(i > 0)
		id := run("docker", "run", "-d", "--pull=never", "--network=none", "--mount", "type=bind,src="+root+"/run,dst=/run", "shiftbox/repair:ubuntu-24.04", "sleep", "240")
		if !dockerContainerID.MatchString(id) {
			t.Fatal("missing container identity")
		}
		func() {
			defer run("docker", "rm", "-f", id)
			run("docker", "exec", id, "sh", "-ec", `mkdir -p /root/.aws /tmp/build; echo dummy >/root/.aws/credentials; cd /tmp/build; echo 'console.log(1+1)' > test.js; /opt/shiftbox-code-server/lib/node --check test.js; test $(/opt/shiftbox-code-server/lib/node test.js) = 2`)
			run("cat", cred)
			connection, err := net.Dial("unix", sock)
			if err != nil {
				t.Fatal(err)
			}
			connection.Close()
			time.Sleep(time.Second)
			if len(events) != 0 {
				t.Fatal("unexpected host or ordinary activity")
			}
			began := time.Now()
			run("docker", "exec", id, "cat", "/root/.aws/credentials")
			m.bind(id)
			run("unshare", "--mount", "--propagation", "private", "sh", "-ec", `mount --bind "$1" /etc/docker; echo '{}' > /etc/docker/daemon.json`, "fixture", root+"/etc")
			run("docker", "exec", id, "/opt/shiftbox-code-server/lib/node", "-e", "require('net').connect('/run/docker.sock').end()")
			seen := map[string]bool{}
			deadline := time.NewTimer(time.Until(began.Add(time.Minute)))
			defer deadline.Stop()
			for len(seen) < 3 {
				select {
				case e := <-events:
					if seen[e.RuleID] || e.Phase != []security.Phase{security.Setup, security.Rebuild}[i] {
						t.Fatalf("unexpected %s %s", e.RuleID, e.Phase)
					}
					seen[e.RuleID] = true
					t.Logf("pass=%d rule=%s elapsed=%s", i, e.RuleID, time.Since(began))
				case <-deadline.C:
					m.mu.Lock()
					defer m.mu.Unlock()
					t.Fatalf("deadline, matched=%d rejected=%d drops=%d", len(seen), m.rejected, m.dropped)
				}
			}
			m.interactive(id)
			time.Sleep(time.Second)
			if len(events) > 0 {
				t.Fatal("duplicate evidence")
			}
		}()
	}
	time.Sleep(15 * time.Second)
	m.stop()
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_CHILDREN, &usage); err != nil {
		t.Fatal(err)
	}
	t.Logf("drops=%d rejected=%d peak_child_kib=%d cpu_user_us=%d cpu_system_us=%d", m.dropped, m.rejected, usage.Maxrss, usage.Utime.Nano()/1000, usage.Stime.Nano()/1000)
	if m.dropped+m.rejected > 0 {
		t.Error("unexpected loss during standalone trial")
	}
}
