package contract_test

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/app"
	"github.com/jflatten/ShiftBox/internal/cryptostore"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/guest"
	"github.com/jflatten/ShiftBox/internal/operation"
	"github.com/jflatten/ShiftBox/internal/provider"
	"github.com/jflatten/ShiftBox/internal/security"
	"github.com/jflatten/ShiftBox/internal/testsupport"
	"github.com/jflatten/ShiftBox/internal/web"
	"github.com/jflatten/ShiftBox/internal/workspace"
)

const (
	securityStatus = `{"protocolVersion":"1","guestRelease":"current","generation":1,"revision":1,"mode":"monitor","runtimeReady":true,"agentReady":true,"droppedCount":0}`
	securityEvent  = `{"sourceEventId":"c3c78be9-9761-4e83-af2a-3a52885e9d71","observedAt":"2026-12-14T12:00:00Z","revision":1,"source":"falco","ruleId":"security-change","kind":"runtime","decision":"detected","phase":"setup","reasonCode":"security_write","resourceClass":"security_setting"}`
)

func securityReport(events ...string) string {
	return `{"protocolVersion":"1","guestRelease":"current","generation":1,"events":[` + strings.Join(events, ",") + `]}`
}

type securityGuest struct {
	db        *sql.DB
	client    *http.Client
	anonymous *http.Client
	url       string
}

func (g securityGuest) exec(t *testing.T, stmt string, args ...any) {
	t.Helper()
	if _, err := g.db.ExecContext(t.Context(), stmt, args...); err != nil {
		t.Fatal(err)
	}
}

func (g securityGuest) count(t *testing.T, from string, want int) {
	t.Helper()
	var n int
	if err := g.db.QueryRowContext(t.Context(), "SELECT count(*) FROM "+from).Scan(&n); err != nil || n != want {
		t.Errorf("count %s = %d, %v, want %d", from, n, err, want)
	}
}

// Use the actual poll listener and a certificate minted through enrollment.
// The issued revision starts before container setup and before either worker confirms.
func newSecurityGuest(t *testing.T) securityGuest {
	t.Helper()
	ctx := t.Context()
	f := testsupport.NewSecurityInputs(t)
	db, err := database.Open(ctx, database.Config{Profile: "sqlite", SQLitePath: f.SQLitePath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := database.Migrate(ctx, db, "sqlite"); err != nil {
		t.Fatal(err)
	}
	g := securityGuest{db: db}
	now := time.Now().UTC().Truncate(time.Second)
	clock := func() time.Time { return now }
	seedWorkspaceLaunch(t, db, f.Project, strings.Repeat("A", 43), now)
	ref := provider.WorkspaceRef{InstallationID: testsupport.ID(1), WorkspaceID: f.Workspace, Generation: 1, OwnershipMarker: "fixture-owner", InstanceID: "fixture-vm"}
	journal := operation.NewJournal(db, clock, uuid.NewString)
	var op operation.Operation
	if err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
		var err error
		op, err = workspace.AdmitLaunch(ctx, tx, journal, workspace.LaunchIntent{
			InstallationID: ref.InstallationID, WorkspaceID: ref.WorkspaceID, OwnerID: "owner", TemplateID: f.Project, TemplateRevision: 1, ArtifactID: "artifact",
			RequestKey: "security-guest-fixture", RepositoryURL: "https://github.com/example/repo", DevcontainerPath: ".devcontainer/devcontainer.json",
			Allocation: workspace.Allocation{CPU: 2, MemoryMiB: 1024, DiskMiB: 40}, NetworkPolicyJSON: `{"mode":"shared"}`, OwnershipMarker: ref.OwnershipMarker}, now)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := journal.Claim(ctx, op.ID, "fixture-worker", time.Minute); err != nil {
		t.Fatal(err)
	}
	g.exec(t, "UPDATE workspaces SET provider_instance_id=$1,observed_state='stopped'", ref.InstanceID)
	g.exec(t, "INSERT INTO guest_registrations(workspace_id,generation,state) VALUES($1,1,'eligible')", ref.WorkspaceID)
	store, err := cryptostore.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	ca, err := app.EnsureInstallationCA(t.TempDir(), ref.InstallationID, store, now)
	if err != nil {
		t.Fatal(err)
	}
	enrollment := guest.NewEnrollment(db, ca)
	token, err := enrollment.Mint(ctx, op.ID, provider.Inventory{Ref: ref, InstanceID: ref.InstanceID, Power: provider.Stopped, ObservedAt: now}, now)
	if err != nil {
		t.Fatal(err)
	}
	key := guestContractKey(t)
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := enrollment.Enroll(ctx, token, csr, now)
	if err != nil {
		t.Fatal(err)
	}
	g.exec(t, "UPDATE workspaces SET observed_state='running'")
	raw, err := os.ReadFile("testdata/security/manifest-fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		Snapshots map[string]json.RawMessage
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	a := data.Snapshots["A"]
	m, err := security.ParseManifest("100644", a)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := json.Marshal(m.Falco)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := json.Marshal(m.Prempti)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := security.ManifestDigest(m)
	if err != nil {
		t.Fatal(err)
	}
	g.exec(t, `INSERT INTO security_snapshots(id,repository,commit_id,label,manifest_version,runtime_json,agent_json,digest,validator_version,validated_at)
		VALUES('rules','https://example.test/rules',$1,'A',1,$2,$3,$4,'v1',$5)`, strings.Repeat("a", 40), string(runtime), string(agent), digest, now.Format(time.RFC3339Nano))
	g.exec(t, `INSERT INTO security_deployments(workspace_id,generation,revision,mode,snapshot_id,status,issued_at)
		VALUES($1,1,1,'monitor','rules','updating',$2)`, ref.WorkspaceID, now.Format(time.RFC3339Nano))
	g.exec(t, "UPDATE security_settings SET critical_notices=1,repository='https://example.test/rules',default_mode='monitor',snapshot_id='rules'")
	const bind = "127.0.0.1:0"
	cfg := app.GuestListenerConfig{EnrollmentAddress: bind, PollAddress: bind, PublicHost: "127.0.0.1"}
	listeners, err := app.ListenGuests(cfg, enrollment, ca, web.GuestCompatibility{Protocol: "1", CurrentRelease: "current"}, clock)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); listeners.Serve(ctx) }()
	t.Cleanup(func() { listeners.Close(); <-done })
	client := func(cert tls.Certificate) *http.Client {
		tr := &http.Transport{TLSClientConfig: guest.ClientTLS(cert, ca, cfg.PublicHost)}
		t.Cleanup(tr.CloseIdleConnections)
		return &http.Client{Transport: tr, Timeout: 5 * time.Second}
	}
	g.url = strings.TrimSuffix(listeners.PollURL, "/poll") + "/security/"
	g.client = client(tls.Certificate{Certificate: [][]byte{leaf}, PrivateKey: key})
	g.anonymous = client(tls.Certificate{})
	return g
}

func (g securityGuest) post(t *testing.T, route, body string, want int) []byte {
	t.Helper()
	resp, err := g.client.Post(g.url+route, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != want {
		t.Fatalf("POST security/%s = %d, %v, want %d", route, resp.StatusCode, err, want)
	}
	if bytes.Contains(raw, []byte("UNSAFE_MARKER")) {
		t.Fatal("rejected guest data echoed in response")
	}
	return raw
}

// TestSecurityGuestAuthority rejects untrusted, incompatible or revoked reporters before changing rollout or evidence.
func TestSecurityGuestAuthority(t *testing.T) {
	g := newSecurityGuest(t)
	for route, body := range map[string]string{"status": securityStatus, "events": securityReport(securityEvent)} {
		t.Run(route, func(t *testing.T) {
			if resp, err := g.anonymous.Post(g.url+route, "application/json", strings.NewReader(body)); err == nil {
				resp.Body.Close()
				t.Fatalf("unauthenticated %s reached HTTP status %d", route, resp.StatusCode)
			}
			for _, tc := range []struct {
				name, old, new string
				status         int
			}{
				{"release", "current", "obsolete", 409},
				{"protocol", `"protocolVersion":"1"`, `"protocolVersion":"0"`, 409},
				{"generation", `"generation":1`, `"generation":2`, 409},
				{"revision", `"revision":1`, `"revision":2`, 409},
				{"foreign workspace", `"generation"`, `"workspaceId":"UNSAFE_MARKER","generation"`, 400},
				{"owner", `"generation"`, `"ownerId":"member","generation"`, 400},
				{"ambiguous generation", `"generation"`, `"generation":2,"generation"`, 400},
			} {
				t.Run(tc.name, func(t *testing.T) { g.post(t, route, strings.Replace(body, tc.old, tc.new, 1), tc.status) })
			}
		})
	}
	g.exec(t, "UPDATE guest_registrations SET state='revoked'")
	for route, body := range map[string]string{"status": securityStatus, "events": securityReport(securityEvent)} {
		t.Run("revoked "+route, func(t *testing.T) { g.post(t, route, body, 403) })
	}
	g.count(t, "security_occurrences", 0)
	g.count(t, "security_deployments WHERE status='updating' AND confirmed_revision IS NULL", 1)
}

// TestSecurityGuestBounds checks both report ceilings and rejects the full batch when one record supplies unsafe metadata.
func TestSecurityGuestBounds(t *testing.T) {
	g := newSecurityGuest(t)
	batch := make([]string, 101)
	for i := range batch {
		batch[i] = strings.Replace(securityEvent, "c3c78be9-9761-4e83-af2a-3a52885e9d71", uuid.NewString(), 1)
	}
	g.post(t, "status", securityStatus, 204)
	g.post(t, "events", securityReport(batch...), 413)
	body := securityReport(batch[:100]...)
	exact := body + strings.Repeat(" ", (256<<10)-len(body))
	g.post(t, "events", exact+" ", 413)
	bad := strings.Replace(batch[1], `"source"`, `"ownerId":"UNSAFE_MARKER","source"`, 1)
	raw := g.post(t, "events", securityReport(batch[0], bad), 400)
	var problem struct {
		Index *int
		Code  string
	}
	if err := json.Unmarshal(raw, &problem); err != nil || problem.Index == nil || *problem.Index != 1 || problem.Code == "" {
		t.Errorf("invalid record must return safe code and index 1, decode: %v", err)
	}
	g.count(t, "security_occurrences", 0)
	g.post(t, "events", exact, 200)
	g.count(t, "security_occurrences", 100)
}

// TestSecurityGuestSetupAndReplay loses the first reply after commit. Retrying
// must preserve both identifiers and the first Critical transition.
func TestSecurityGuestSetupAndReplay(t *testing.T) {
	g := newSecurityGuest(t)
	partial := strings.Replace(securityStatus, `"agentReady":true`, `"agentReady":false`, 1)
	g.post(t, "status", partial, 204)
	g.count(t, "security_deployments WHERE status='updating' AND confirmed_revision IS NULL", 1)
	g.count(t, "security_coverage WHERE source='prempti' AND status='unverified'", 1)
	body := securityReport(securityEvent)
	resp, err := g.client.Post(g.url+"events", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("setup report = %d, want 200", resp.StatusCode)
	}
	lookup := func() string {
		t.Helper()
		var id string
		err := g.db.QueryRowContext(t.Context(), `SELECT id FROM security_occurrences WHERE owner_id='owner' AND phase='setup'
			AND source_event_id='c3c78be9-9761-4e83-af2a-3a52885e9d71' AND severity='critical' AND revision=1 AND observed_at LIKE '2026-12-14T12:00:00%'`).Scan(&id)
		if err != nil || id == "" {
			t.Fatalf("committed setup occurrence = %q, %v", id, err)
		}
		return id
	}
	id := lookup()
	raw := g.post(t, "events", body, 200)
	var reply struct{ Acknowledged []string }
	if err := json.Unmarshal(raw, &reply); err != nil || !slices.Equal(reply.Acknowledged, []string{"c3c78be9-9761-4e83-af2a-3a52885e9d71"}) {
		t.Fatalf("retry missing original source ID, decode: %v", err)
	}
	g.post(t, "events", strings.Replace(body, "12:00:00", "12:00:01", 1), 409)
	g.count(t, "security_occurrences", 1)
	if lookup() != id {
		t.Error("changed controller occurrence ID on replay")
	}
	g.count(t, "security_findings WHERE first_critical_at IS NOT NULL", 1)
	g.count(t, "security_notice_intents", 1)
	g.count(t, "security_deployments WHERE status='updating'", 1)
	g.post(t, "status", securityStatus, 204)
	g.count(t, "security_deployments WHERE status='current' AND confirmed_revision=1", 1)
	g.count(t, "workspaces WHERE last_activity_at IS NOT NULL", 0)
}

// TestSecurityGuestNegotiation verifies that the same certificate receives
// only its issued runtime rules, and only after advertising the capability.
func TestSecurityGuestNegotiation(t *testing.T) {
	g := newSecurityGuest(t)
	for _, capable := range []bool{false, true} {
		req, err := http.NewRequestWithContext(t.Context(), "POST", strings.TrimSuffix(g.url, "security/")+"poll", strings.NewReader(`{"protocolVersion":"1","guestRelease":"current"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if capable {
			req.Header.Set(guest.SecurityHeader, "1")
		}
		resp, err := g.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var reply struct{ Security *guest.RuntimeOffer }
		err = json.NewDecoder(resp.Body).Decode(&reply)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 || (reply.Security != nil) != capable {
			t.Fatalf("offer for capable=%v, status %d, decode %v", capable, resp.StatusCode, err)
		}
		if capable && (reply.Security.Revision != 1 || len(reply.Security.Rules) != 3) {
			t.Fatal("incorrect runtime offer")
		}
	}
}

// TestSecurityGuestRuntimeTrial checks all three dummy event shapes across
// the real authenticated listener, including setup and staggered source loss.
func TestSecurityGuestRuntimeTrial(t *testing.T) {
	g := newSecurityGuest(t)
	partial := strings.Replace(securityStatus, `"agentReady":true`, `"agentReady":false`, 1)
	g.post(t, "status", partial, 204)
	var events []string
	for _, rule := range []struct{ id, reason, resource string }{
		{"credential-read", "credential_read", "credential"}, {"security-change", "security_write", "security_setting"}, {"engine-access", "container_control", "container_manager"},
	} {
		events = append(events, strings.NewReplacer("security-change", rule.id, "security_write", rule.reason, "security_setting", rule.resource, "c3c78be9-9761-4e83-af2a-3a52885e9d71", uuid.NewString()).Replace(securityEvent))
	}
	start := time.Now()
	g.post(t, "events", securityReport(events...), 200)
	g.count(t, "security_occurrences WHERE phase='setup'", 3)
	g.count(t, "security_findings", 3)
	g.count(t, "security_coverage WHERE source='prempti' AND status='unverified'", 1)
	if time.Since(start) > time.Minute {
		t.Fatal("late setup evidence")
	}
	t.Logf("TLS report to committed setup findings %s", time.Since(start))
	g.post(t, "status", securityStatus, 204)
	g.post(t, "status", strings.Replace(securityStatus, `"runtimeReady":true`, `"runtimeReady":false`, 1), 204)
	g.count(t, "security_coverage WHERE source='prempti' AND status='healthy'", 1)
	g.count(t, "security_coverage WHERE source='falco' AND status='unverified'", 1)
	g.post(t, "status", securityStatus, 204)
	g.count(t, "security_coverage_gaps WHERE ended_at IS NOT NULL", 2)
	g.count(t, "workspaces WHERE last_activity_at IS NOT NULL", 0)
}

// TestSecurityInstalledWithoutInvocation acknowledges the two installed components
// without inventing a healthy native session before the first remote tool call.
func TestSecurityInstalledWithoutInvocation(t *testing.T) {
	g := newSecurityGuest(t)
	installed := strings.Replace(securityStatus, `"agentReady":true`, `"agentReady":false,"agentInstalled":true`, 1)
	g.post(t, "status", installed, 204)
	g.count(t, "security_deployments WHERE status='current' AND confirmed_revision=1", 1)
	g.count(t, "security_coverage WHERE source='prempti' AND status='unverified' AND last_probe_at IS NOT NULL", 1)
	g.count(t, "security_coverage_gaps WHERE source='prempti'", 0)
	g.post(t, "status", securityStatus, 204)
	g.count(t, "security_coverage WHERE source='prempti' AND status='healthy'", 1)
	g.post(t, "status", strings.Replace(installed, `"agentInstalled":true`, `"missingHook":true`, 1), 204)
	g.count(t, "security_coverage WHERE source='prempti' AND status='unavailable'", 1)
	g.count(t, "security_coverage WHERE source='falco' AND status='healthy'", 1)
}
