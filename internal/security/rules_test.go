package security

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

// Equal manifests written with different whitespace have one digest. The
// digest changes if either section changes and cannot certify invalid rules.
func TestSecurityManifestDigest(t *testing.T) {
	fixtures := snapshots(t)
	s := Selection{Label: "refs/tags/reviewed", Commit: strings.Repeat("a", 40)}
	const repo = "https://example.test/rules"
	a, err := ValidateSnapshot(repo, s, fixtures["A"])
	if err != nil {
		t.Fatalf("ValidateSnapshot(A) = %v, want valid", err)
	}
	same, err := ValidateSnapshot(repo, s, append(bytes.Clone(fixtures["A"]), '\n'))
	if err != nil || len(a.Digest) != 64 || a.Digest != same.Digest {
		t.Errorf("ValidateSnapshot(reformatted A) = %s, %v, want %s", same.Digest, err, a.Digest)
	}
	a.Manifest.Prempti[0].Action = Ask
	if d, err := ManifestDigest(a.Manifest); err != nil || d == a.Digest {
		t.Errorf("ManifestDigest(changed action) = %s, %v, want new digest", d, err)
	}
	a.Manifest.Falco[1].Match = a.Manifest.Falco[0].Match
	if _, err := ManifestDigest(a.Manifest); err == nil {
		t.Error("ManifestDigest(ambiguous predicate) succeeded, want rejection")
	}
}

// Validation errors identify the failing section and safe rule ID without
// exposing free-form configuration, paths, or credential-shaped text.
func TestSecurityRuleErrors(t *testing.T) {
	a := string(snapshots(t)["A"])
	for _, tc := range []struct{ before, after, section, id string }{
		{"credential_read", "unsupported", "falco", "credential-read"},
		{"Write", "Bash", "prempti", "review-write"},
		{"review.txt", "../" + canary, "prempti", "review-write"},
		{"review-write", "unmatched", "prempti", "unmatched"},
		{"security-change", "bad id\n", "manifest", ""},
	} {
		_, err := ParseManifest("100644", []byte(strings.Replace(a, tc.before, tc.after, 1)))
		var failure *RuleError
		if !errors.As(err, &failure) || failure.Section != tc.section || failure.RuleID != tc.id || failure.Code == "" || strings.Contains(err.Error(), canary) {
			t.Errorf("ParseManifest(changed %s) = %v, want safe %s error for %q", tc.before, err, tc.section, tc.id)
		}
	}
}
