package guest_test

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/guest"
	"github.com/jflatten/ShiftBox/internal/web"
)

// TestStartupReleasePair dispatches through this build's real controller
// handler and exchanges mTLS polls with the selected release's guest binary.
// Use the same fixture sources in both tagged and candidate test binaries.
func TestStartupReleasePair(t *testing.T) {
	peer := os.Getenv("SHIFTBOX_TEST_GUEST_BINARY")
	if peer == "" {
		t.Skip("select the independently built guest test binary")
	}
	dir := t.TempDir()
	root, caKey, issuer, cert := authorityFixture(t)
	ca, err := guest.LoadCA(root, caKey, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	client := leafFixture(t, issuer, cert, true)
	key, err := x509.MarshalPKCS8PrivateKey(client.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"root.pem": root, "guest.pem": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: client.Certificate[0]}),
		"key.pem": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var op guest.PollOperation
	if err := json.Unmarshal([]byte(`{"id":"aaaaaaaa-0000-4000-8000-000000000016","version":2,"command":"ensure-development-container","type":"start","arguments":{"devcontainerPath":"devcontainer.json","retainedMounts":[]}}`), &op); err != nil {
		t.Fatal(err)
	}
	received := make(chan guest.OperationReport, 1)
	handler := web.GuestPollHandler(web.GuestCompatibility{Protocol: "1", CurrentRelease: "candidate", PreviousRelease: "previous"},
		func(_ context.Context, leaf *x509.Certificate, now time.Time, report guest.PollReport) (guest.Contact, *guest.PollOperation, error) {
			if !bytes.Equal(leaf.Raw, client.Certificate[0]) {
				return guest.Contact{}, nil, guest.ErrGuestUnauthorized
			}
			contact := guest.Contact{Generation: 1, DesiredState: "running", RenewAfter: now.Add(time.Hour)}
			if report.Operation != nil {
				received <- *report.Operation
				return contact, nil, nil
			}
			return contact, &op, nil
		}, time.Now, "")
	server := httptest.NewUnstartedServer(handler)
	server.TLS = guest.ServerTLS(leafFixture(t, issuer, cert, false), ca)
	server.StartTLS()
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, peer, "-test.run=^TestStartupReleaseGuest$", "-test.v")
	cmd.Env = append(os.Environ(), "SHIFTBOX_TEST_PAIR_DIR="+dir, "SHIFTBOX_TEST_PAIR_URL="+server.URL)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("paired guest: %v\n%s", err, output)
	}
	select {
	case r := <-received:
		if r.ID != op.ID || r.Generation != 1 || !r.Evidence.WaitForReached || r.Status != "running" || r.Evidence.ContainerID == "" {
			t.Fatalf("controller received invalid gate receipt: %+v", r)
		}
	default:
		t.Fatal("controller did not receive authenticated gate evidence")
	}
}
