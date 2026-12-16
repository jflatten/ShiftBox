package security

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"io/fs"
	"strings"
	"unicode"
)

// RuleError exposes stable categories, never decoder diagnostics or arbitrary
// values from an untrusted file.
type RuleError struct {
	Section string `json:"section"`
	RuleID  string `json:"ruleId,omitempty"`
	Code    string `json:"code"`
}

func (e *RuleError) Error() string { return e.Section + ": " + e.Code }

func invalidRule(section, id, code string) error {
	if !ruleID.MatchString(id) {
		id = ""
	}
	return &RuleError{Section: section, RuleID: id, Code: code}
}

// ParseManifest consumes a regular Git blob. The guest must still check symlinks
// in the live workspace before using an exact relative target.
func ParseManifest(mode string, data []byte) (Manifest, error) {
	var m Manifest
	if mode != "100644" && mode != "100755" || len(data) > 1<<20 {
		return Manifest{}, invalidRule("manifest", "", "invalid_entry")
	}
	if json.Unmarshal(data, &m, json.RejectUnknownMembers(true)) != nil || m.Version != 1 {
		return Manifest{}, invalidRule("manifest", "", "invalid_schema")
	}
	if len(m.Falco) == 0 {
		return Manifest{}, invalidRule("falco", "", "required")
	}
	if len(m.Prempti) == 0 {
		return Manifest{}, invalidRule("prempti", "", "required")
	}
	if m.Falco[0].Native != nil || m.Prempti[0].Native != nil {
		return verifyNativeManifest(m)
	}
	seen := make(map[string]bool)
	matches := make(map[string]bool)
	for _, r := range m.Falco {
		if r.Native != nil || r.Disabled || !r.valid(seen) {
			return Manifest{}, invalidRule("falco", r.ID, "invalid_rule")
		}
		if runtimeClass(r.Match) == "" || matches[r.Match] {
			return Manifest{}, invalidRule("falco", r.ID, "invalid_predicate")
		}
		matches[r.Match] = true
	}
	clear(seen)
	for _, r := range m.Prempti {
		if r.Native != nil || r.Disabled || !r.valid(seen) || r.ID == "unmatched" {
			return Manifest{}, invalidRule("prempti", r.ID, "invalid_rule")
		}
		if r.Tool != "Edit" && r.Tool != "Write" {
			return Manifest{}, invalidRule("prempti", r.ID, "unsupported_tool")
		}
		if r.Action != Deny && r.Action != Ask {
			return Manifest{}, invalidRule("prempti", r.ID, "unsupported_action")
		}
		if !fs.ValidPath(r.Path) || r.Path == "." || strings.ContainsAny(r.Path, "\\:*?[]") || strings.IndexFunc(r.Path, unicode.IsControl) >= 0 {
			return Manifest{}, invalidRule("prempti", r.ID, "invalid_path")
		}
	}
	return m, nil
}

// ManifestDigest covers the normalized ordered pair. Rechecking the release
// catalog here also guards cached pins and independently decoded guest bundles.
func ManifestDigest(m Manifest) (string, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return "", invalidRule("manifest", "", "invalid_schema")
	}
	if _, err := ParseManifest("100644", b); err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}
