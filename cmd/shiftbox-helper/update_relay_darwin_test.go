//go:build darwin && cgo

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// This subprocess runs the production SSH relay from the incumbent bundle.
// Its disposable controller certificate is trusted only by this HTTP client.
func TestMacUpdateRelayProcess(t *testing.T) {
	dir := os.Getenv("SHIFTBOX_TEST_RELAY_ROOT")
	if dir == "" {
		t.Skip("subprocess entry point")
	}
	sel, err := committedMacSelection(dir)
	if err != nil {
		t.Fatal(err)
	}
	certBytes, err := os.ReadFile(filepath.Join(dir, "controller.der"))
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(certBytes)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}
	lease, _, err := acquireMacLease(t.Context(), dir, os.Args[0], sel.Origin, sel.AccountID, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.release()
	err = runSSHProxy(lease.ctx, client, sel.Origin, "workspace-test", "local-fixture", filepath.Join(dir, "pins"), os.Stdin, os.Stdout, os.Stderr, lease.established)
	if err != nil {
		t.Fatal(err)
	}
}

// A real TLS websocket carries distinct byte streams before and after the same
// bundle exchange used by the updater. The new executable is never launched.
func TestMacSamePathUpdatePreservesEstablishedRelay(t *testing.T) {
	dir := t.TempDir()
	initial := filepath.Join(dir, "installed", macHelperAppName)
	staged := filepath.Join(dir, "staged", macHelperAppName)
	for _, app := range []string{initial, staged} {
		if err := os.MkdirAll(filepath.Dir(macUpdateExecutable(app)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	// Copy the already-running test executable with its existing code signature.
	if out, err := exec.Command("/bin/cp", os.Args[0], macUpdateExecutable(initial)).CombinedOutput(); err != nil {
		t.Fatalf("copy incumbent: %v %s", err, out)
	}
	if err := os.WriteFile(macUpdateExecutable(staged), []byte("new image, deliberately nonexecutable"), 0600); err != nil {
		t.Fatal(err)
	}
	originalID, err := macBundleIdentity(initial)
	if err != nil {
		t.Fatal(err)
	}
	stagedID, err := macBundleIdentity(staged)
	if err != nil {
		t.Fatal(err)
	}
	connected := make(chan struct{})
	allowReady := make(chan struct{})
	hostKey := testSSHHostKey(t)
	server := testSSHWebSocket(t, func(ctx context.Context, conn *websocket.Conn, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer local-fixture" {
			t.Error("missing scoped fixture bearer")
			return
		}
		close(connected)
		select {
		case <-allowReady:
		case <-ctx.Done():
			return
		}
		writeSSHControl(t, ctx, conn, map[string]string{"type": "ready", "workspaceId": "workspace-test", "hostPublicKey": hostKey})
		for range 2 {
			kind, payload, err := conn.Read(ctx)
			if err != nil || kind != websocket.MessageBinary {
				t.Errorf("read relay traffic: %v %v", kind, err)
				return
			}
			if err := conn.Write(ctx, kind, payload); err != nil {
				t.Error(err)
				return
			}
		}
	})
	sel := helperSelection{Origin: server.URL, AccountID: "fixture", KeychainSlot: "fixture", Generation: 1}
	if err := saveHelperSelection(dir, sel); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "controller.der"), server.Certificate().Raw, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, macUpdateExecutable(initial), "-test.run=^TestMacUpdateRelayProcess$")
	child.Env = append(os.Environ(), "SHIFTBOX_TEST_RELAY_ROOT="+dir)
	child.Stderr = os.Stderr
	in, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if child.ProcessState == nil {
			child.Process.Kill()
			child.Wait()
		}
	}()
	check := func(relocate, want bool) {
		t.Helper()
		gate, err := lockMacAdmission(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		defer gate.close()
		got, err := gate.affectedByUpdate(relocate)
		if err != nil || got != want {
			t.Fatalf("affected during relocation=%t: %v, %v; want %t", relocate, got, err, want)
		}
	}
	select {
	case <-connected:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	check(false, true)
	close(allowReady)
	roundtrip := func(data []byte) {
		t.Helper()
		if _, err := in.Write(data); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(data))
		if _, err := io.ReadFull(out, got); err != nil || !bytes.Equal(data, got) {
			t.Fatalf("relay received %q, %v; expected %q", got, err, data)
		}
	}
	roundtrip([]byte("before exchange\x00\xff"))
	check(false, false)
	check(true, true)
	// A browser or Claude handoff is owned by the retiring runner.
	_, _, release, err := claimMacAccess(ctx, dir, macUpdateExecutable(initial), sel.Origin, sel.AccountID, &sel.Generation)
	if err != nil {
		t.Fatal(err)
	}
	check(false, true)
	release()
	gate, err := lockMacAdmission(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.close()
	affected, err := gate.affectedByUpdate(false)
	if err != nil || affected {
		t.Fatalf("before exchange: affected %t, %v", affected, err)
	}
	tx := macUpdateTxn{r: macUpdateRecord{Original: initial, Destination: initial, Staged: staged, OldID: originalID, NewID: stagedID}}
	if err := tx.publishCandidate(); err != nil {
		t.Fatal(err)
	}
	if got, err := macBundleIdentity(initial); err != nil || got != stagedID {
		t.Fatal("new image did not occupy the installed path")
	}
	// The worker may remove the retired bundle once the successor is ready.
	if err := os.RemoveAll(staged); err != nil {
		t.Fatal(err)
	}
	roundtrip([]byte("after exchange and backup cleanup\x00\xfa"))
	_, pin, err := sshHostPin(server.URL, "workspace-test", filepath.Join(dir, "pins"))
	if err != nil {
		t.Fatal(err)
	}
	pinBytes, err := os.ReadFile(pin)
	if err != nil || !bytes.Contains(pinBytes, []byte(hostKey)) {
		t.Fatal("relay host pin changed")
	}
	in.Close()
	if err := child.Wait(); err != nil {
		t.Fatalf("original proxy PID %d failed: %v", child.Process.Pid, err)
	}
	t.Logf("incumbent relay PID %d carried binary traffic before and after same-path exchange and backup cleanup", child.Process.Pid)
}
