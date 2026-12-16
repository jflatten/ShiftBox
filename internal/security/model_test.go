package security

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/jflatten/ShiftBox/internal/cryptostore"
)

const canary = "TEST_ONLY_CREDENTIAL_73"

func snapshots(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile("../../tests/contract/testdata/security/manifest-fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures struct{ Snapshots map[string]json.RawMessage }
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	return fixtures.Snapshots
}

// TestManifestPair validates both sections as one artifact and scopes rule IDs to their source.
func TestManifestPair(t *testing.T) {
	fixtures := snapshots(t)
	for _, key := range []string{"A", "B"} {
		m, err := ParseManifest("100644", fixtures[key])
		if err != nil || len(m.Falco) != 3 || len(m.Prempti) != 2 {
			t.Fatalf("ParseManifest(%s) = %+v, %v, want three runtime and two agent rules", key, m, err)
		}
	}
	for _, key := range []string{"invalidFalco", "invalidPrempti"} {
		m, err := ParseManifest("100644", fixtures[key])
		if err == nil || len(m.Falco)+len(m.Prempti) != 0 {
			t.Errorf("ParseManifest(%s) = %+v, %v, want rejection without partial rules", key, m, err)
		}
	}
	shared := strings.NewReplacer("workflow-edit", "credential-read", "medium", "low").Replace(string(fixtures["A"]))
	if _, err := ParseManifest("100644", []byte(shared)); err != nil {
		t.Errorf("ParseManifest(shared ID across sources) = %v, want success", err)
	}
}

// TestManifestEntry enforces the limit on raw bytes, including ignored whitespace and Git links.
func TestManifestEntry(t *testing.T) {
	raw := snapshots(t)["A"]
	limit := append(raw, bytes.Repeat([]byte(" "), (1<<20)-len(raw))...)
	if _, err := ParseManifest("100644", limit); err != nil {
		t.Errorf("ParseManifest(1 MiB) = %v, want success", err)
	}
	if _, err := ParseManifest("100644", append(limit, ' ')); err == nil {
		t.Error("ParseManifest(1 MiB + 1) succeeded, want rejection")
	}
	for _, mode := range []string{"120000", "160000", "040000", ""} {
		if _, err := ParseManifest(mode, raw); err == nil {
			t.Errorf("ParseManifest(mode %q) succeeded, want rejection", mode)
		}
	}
}

// TestManifestGrammar rejects ambiguous JSON, unsafe rule metadata and unsupported engine choices.
func TestManifestGrammar(t *testing.T) {
	original := string(snapshots(t)["A"])
	for _, tc := range []struct{ name, old, replacement string }{
		{"version", `"version": 1`, `"version": 2`},
		{"missing section", `"prempti"`, `"other"`},
		{"duplicate key", `"version"`, `"version": 1, "version"`},
		{"nested duplicate", `"id"`, `"\u0069d":"other","id"`},
		{"case alias", `"name"`, `"Name"`},
		{"unknown key", `"id"`, `"` + canary + `":1,"id"`},
		{"output", `"match"`, `"output":"` + canary + `","match"`},
		{"runtime collision", "security-change", "credential-read"},
		{"agent collision", "review-write", "workflow-edit"},
		{"invalid severity", "high", "urgent"},
		{"invalid id", "review-write", "review write"},
		{"invalid UTF-8", "Credential read", "\xff"},
		{"unsafe label", "Credential read", `Credential\nread`},
		{"oversize label", "Credential read", strings.Repeat("x", 1024)},
		{"unsupported tool", "Edit", "Bash"},
		{"absolute", "review.txt", "/tmp/review.txt"},
		{"traversal", "review.txt", "a/../review.txt"},
		{"glob", "review.txt", "*.txt"},
		{"trailing document", "\n    }", "\n    } {}"},
	} {
		raw := strings.Replace(original, tc.old, tc.replacement, 1)
		if raw == original {
			t.Fatalf("%s fixture mutation did not match", tc.name)
		}
		_, err := ParseManifest("100644", []byte(raw))
		if err == nil || strings.Contains(err.Error(), canary) {
			t.Errorf("ParseManifest(%s) = %v, want safe rejection", tc.name, err)
		}
	}
}

const runtimeEvent = `{"sourceEventId":"b80951ca-46a8-42d9-9cef-e0123214807e","observedAt":"2026-12-14T12:00:00Z","revision":2,"source":"falco","ruleId":"credential-read","kind":"runtime","decision":"detected","phase":"setup","reasonCode":"credential_read","resourceClass":"credential","process":"git","parent":"unknown"}`

// TestSafeEvent keeps arbitrary guest data out of validation errors, summaries and event fields.
func TestSafeEvent(t *testing.T) {
	event, err := ParseEvent([]byte(runtimeEvent))
	if err != nil {
		t.Fatal(err)
	}
	summary := event.Summary()
	event.Process, event.RuleID, event.ReasonCode = canary, canary, canary
	if summary == "" || strings.Contains(event.Summary(), canary) {
		t.Error("Summary(runtime) must use fixed labels without guest-supplied text")
	}
	for _, tc := range []struct{ old, replacement string }{
		{`"source"`, `"source":"prempti","source"`},
		{`"source"`, `"` + canary + `":true,"source"`},
		{`"source"`, `"command":"` + canary + `","source"`},
		{`"source"`, `"session":"` + canary + `","source"`},
		{"credential_read", canary},
		{`"credential"`, `"/private/` + canary + `"`},
		{"git", "git -c " + canary},
		{"unknown", "/tmp/" + canary},
		{"2026-12-14T12:00:00Z", canary},
		{"detected", "approved"},
		{`"revision":2`, `"revision":0`},
	} {
		raw := strings.Replace(runtimeEvent, tc.old, tc.replacement, 1)
		got, err := ParseEvent([]byte(raw))
		if err == nil || strings.Contains(err.Error(), canary) || got.SourceEventID != "" {
			t.Errorf("ParseEvent(mutated %s) = %v, want safe rejection and zero event", tc.old, err)
		}
	}
}

// TestSettingsDefaults prevents fresh installations enabling collection or exposing sealed references.
func TestSettingsDefaults(t *testing.T) {
	s := DefaultSettings()
	if s.DefaultMode != "off" || s.HistoryDays != 30 || s.CriticalNotices || s.SelectedRuleset != "" || s.Validate() != nil {
		t.Fatalf("DefaultSettings() = %+v, want valid Off and 30 days", s)
	}
	s.CredentialRef = canary
	raw, err := json.Marshal(s)
	if err != nil || bytes.Contains(raw, []byte(canary)) {
		t.Errorf("Marshal(settings) = %v, want redacted settings", err)
	}
	s.DefaultMode = "monitor"
	if s.Validate() == nil {
		t.Error("Validate(unpinned Monitor) succeeded, want rejection")
	}
	s.DefaultMode, s.HistoryDays = "off", 0
	if s.Validate() == nil {
		t.Error("Validate(zero history) succeeded, want rejection")
	}
}

// TestCredentialBinding prevents ciphertext replay across installations, targets, purposes and developer scopes.
func TestCredentialBinding(t *testing.T) {
	store, err := cryptostore.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	ctx, err := CredentialContext("one", ExportBearer, "target")
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := store.Seal(ctx, []byte(canary))
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := store.Open(ctx, sealed); err != nil || string(raw) != canary {
		t.Fatalf("Open(original context) = %v, want successful round trip", err)
	}
	for _, tc := range []struct {
		installation string
		purpose      CredentialPurpose
		target       string
	}{
		{"two", ExportBearer, "target"},
		{"one", ExportBearer, "other"},
		{"one", RepositoryCredential, "target"},
		{"one", ExportPrivateKey, "target"},
		{"one", ExportHeaders, "target"},
	} {
		other, err := CredentialContext(tc.installation, tc.purpose, tc.target)
		if err != nil {
			t.Fatal(err)
		}
		if other.Scope != "installation" || other.RecordType == "application_secret" {
			t.Fatalf("CredentialContext(%+v) = %+v, want isolated installation context", tc, other)
		}
		if got, err := store.Open(other, sealed); err == nil || len(got) != 0 {
			t.Errorf("Open(%+v) = %v, want rejection without plaintext", tc, err)
		}
	}
	for _, part := range [][3]string{{"", string(ExportBearer), "target"}, {"one", "unknown", "target"}, {"one", string(RepositoryCredential), ""}} {
		if _, err := CredentialContext(part[0], CredentialPurpose(part[1]), part[2]); err == nil {
			t.Errorf("CredentialContext(%v) succeeded, want rejection", part)
		}
	}
}

// TestAgentEvent separates predictions from native outcomes and accepts only opaque session IDs.
func TestAgentEvent(t *testing.T) {
	const input = `{"sourceEventId":"b80951ca-46a8-42d9-9cef-e0123214807e","observedAt":"2026-12-14T12:00:00Z","revision":2,"source":"prempti","ruleId":"workflow-edit","kind":"decision","decision":"would_block","phase":"interactive","reasonCode":"protected_edit","resourceClass":"workflow","sessionRef":"ade83228-d816-43ca-a067-2ff381032cd0"}`
	if _, err := ParseEvent([]byte(input)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range [][2]string{{"would_block", "approved"}, {"workflow-edit", "secret/unsafe"}, {"ade83228-d816-43ca-a067-2ff381032cd0", canary}, {"workflow\"", "credential\""}, {"interactive", "other"}} {
		if _, err := ParseEvent([]byte(strings.Replace(input, tc[0], tc[1], 1))); err == nil {
			t.Errorf("ParseEvent(%s changed) succeeded, want rejection", tc[0])
		}
	}
}

// TestSecurityRepository requires HTTPS and keeps authorization out of the repository identity.
func TestSecurityRepository(t *testing.T) {
	s := DefaultSettings()
	s.DefaultMode, s.SelectedRuleset = Monitor, "snapshot"
	for _, repo := range []string{"", "http://example.test/rules", "https://user:" + canary + "@example.test/rules", "https://example.test/rules?token=" + canary} {
		s.Repository = repo
		if err := s.Validate(); err == nil || strings.Contains(err.Error(), canary) {
			t.Error("invalid repository must fail without echoing the credential")
		}
	}
	s.Repository = "https://example.test/rules"
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
}

// TestEvidencePhases keeps native requests, decisions and outcomes distinct from observations.
func TestEvidencePhases(t *testing.T) {
	for _, tc := range []struct {
		kind             Kind
		decision         Decision
		reason, resource string
	}{
		{Request, Unknown, "unmatched", "file"}, {PolicyDecision, WouldAsk, "review_write", "file"}, {Outcome, Denied, "review_write", "file"},
		{Runtime, Detected, "security_write", "security_setting"}, {Runtime, Detected, "container_control", "container_manager"},
	} {
		var e Event
		if err := json.Unmarshal([]byte(runtimeEvent), &e); err != nil {
			t.Fatal(err)
		}
		if tc.kind != Runtime {
			e.Source = Prempti
		}
		e.Kind, e.Decision, e.ReasonCode, e.ResourceClass = tc.kind, tc.decision, tc.reason, tc.resource
		raw, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		event, err := ParseEvent(raw)
		if err != nil || event.Summary() == "" {
			t.Errorf("ParseEvent(%s, %s) = %v, want safe summary", tc.kind, tc.decision, err)
		}
	}
}
