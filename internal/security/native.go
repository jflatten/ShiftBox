package security

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"reflect"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v2"
)

// NativeFile keeps the exact reviewed blob on the first rule of each source.
// The remaining entries index rule names for event attribution. Native output
// strings and condition values never become occurrence fields.
type NativeFile struct {
	Path       string       `json:"path"`
	YAML       string       `json:"yaml,omitempty"`
	Additional []NativeFile `json:"additional,omitempty"`
}

// NativeManifest checks the two source documents before creating the internal
// delivery envelope. Engine validation still takes place on the guest.
func NativeManifest(falcoPath, premptiPath string, falco, prempti []byte) (Manifest, error) {
	return NativeFiles([]NativeFile{{Path: falcoPath, YAML: string(falco)}}, []NativeFile{{Path: premptiPath, YAML: string(prempti)}})
}

// NativeFiles preserves the load order for each engine. Helper-only files
// are valid when the complete source contains at least one named rule.
func NativeFiles(falco, prempti []NativeFile) (Manifest, error) {
	m := Manifest{Version: 1}
	paths := map[string]bool{}
	for _, group := range []struct {
		source Source
		files  []NativeFile
	}{{Falco, falco}, {Prempti, prempti}} {
		seen := map[string]bool{}
		for _, file := range group.files {
			if paths[file.Path] || !validNativePath(file.Path) || len(file.Additional) > 0 {
				return Manifest{}, invalidRule(string(group.source), "", "invalid_path")
			}
			paths[file.Path] = true
			if err := m.indexNative(group.source, []byte(file.YAML), seen); err != nil {
				return Manifest{}, err
			}
		}
		if len(seen) == 0 {
			return Manifest{}, invalidRule(string(group.source), "", "required")
		}
	}
	root := func(files []NativeFile) *NativeFile {
		f := files[0]
		f.Additional = append([]NativeFile(nil), files[1:]...)
		return &f
	}
	m.Falco[0].Native = root(falco)
	m.Prempti[0].Native = root(prempti)
	return m, nil
}

func validNativePath(path string) bool {
	lower := strings.ToLower(path)
	return len(path) <= 1024 && fs.ValidPath(path) && !strings.ContainsAny(path, "\\:*?[]") && strings.IndexFunc(path, unicode.IsControl) < 0 && (strings.HasSuffix(lower, ".yaml") || strings.HasSuffix(lower, ".yml"))
}

func verifyNativeManifest(m Manifest) (Manifest, error) {
	f, p := m.Falco[0].Native, m.Prempti[0].Native
	if f == nil || p == nil {
		return Manifest{}, invalidRule("manifest", "", "invalid_pair")
	}
	files := func(root *NativeFile) []NativeFile {
		return append([]NativeFile{{Path: root.Path, YAML: root.YAML}}, root.Additional...)
	}
	rebuilt, err := NativeFiles(files(f), files(p))
	if err != nil {
		return Manifest{}, err
	}
	if !reflect.DeepEqual(m, rebuilt) {
		return Manifest{}, invalidRule("manifest", "", "invalid_index")
	}
	return rebuilt, nil
}

func (m *Manifest) indexNative(source Source, raw []byte, seen map[string]bool) error {
	invalid := invalidRule(string(source), "", "invalid_native")
	if len(raw) > 1<<20 || !utf8.Valid(raw) {
		return invalid
	}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.SetStrict(true)
	var entries []map[string]any
	if decoder.Decode(&entries) != nil || decoder.Decode(new(any)) != io.EOF {
		return invalid
	}

	for _, entry := range entries {
		// Require a single native declaration per entry, independent of YAML key order.
		declaration := ""
		for _, key := range []string{"rule", "list", "macro", "required_engine_version", "required_plugin_versions"} {
			if _, ok := entry[key]; ok {
				if declaration != "" {
					return invalid
				}
				declaration = key
			}
		}
		switch declaration {
		case "required_engine_version", "required_plugin_versions":
			continue
		case "macro", "list":
			if nativeText(entry, declaration) == "" {
				return invalid
			}
			if declaration == "macro" && nativeText(entry, "condition") == "" {
				return invalid
			}
			if declaration == "list" {
				if _, ok := entry["items"].([]any); !ok {
					return invalid
				}
			}
			continue
		case "rule":
		default:
			return invalid
		}
		// Sensor probes have privileged health meaning. A repository cannot
		// impersonate them, and the name must match engine output byte for byte.
		name, _ := entry["rule"].(string)
		if name != strings.TrimSpace(name) || name == "shiftbox-seen" || name == "shiftbox_detection_probe" {
			return invalid
		}
		if name == "" || nativeText(entry, "desc") == "" || nativeText(entry, "condition") == "" || nativeText(entry, "output") == "" {
			return invalid
		}
		rule := Rule{ID: nativeRuleID(source, name), Name: name, Severity: nativeSeverity(nativeText(entry, "priority"))}
		if !rule.valid(seen) {
			return invalid
		}
		if value, present := entry["enabled"]; present {
			enabled, ok := value.(bool)
			if !ok {
				return invalid
			}
			rule.Disabled = !enabled
		}
		origin, _ := entry["source"].(string)
		if source == Falco {
			if _, present := entry["source"]; present && origin != "syscall" {
				return invalid
			}
			m.Falco = append(m.Falco, RuntimeRule{Rule: rule, Match: "native_runtime"})
			continue
		}
		if origin != "coding_agent" {
			return invalid
		}
		action := Defer
		if value, present := entry["tags"]; present {
			tags, ok := value.([]any)
			if !ok {
				return invalid
			}
			for _, tag := range tags {
				text, ok := tag.(string)
				if !ok {
					return invalid
				}
				if text == "coding_agent_ask" || text == "coding_agent_deny" {
					if action != Defer {
						return invalid
					}
					action = Decision(strings.TrimPrefix(text, "coding_agent_"))
				}
			}
		}
		m.Prempti = append(m.Prempti, AgentRule{Rule: rule, Action: action})
	}

	return nil
}

func nativeText(entry map[string]any, key string) string {
	s, _ := entry[key].(string)
	return strings.TrimSpace(s)
}

func nativeSeverity(priority string) Severity {
	switch strings.ToUpper(priority) {
	case "EMERGENCY", "ALERT", "CRITICAL":
		return Critical
	case "ERROR":
		return High
	case "WARNING":
		return Medium
	case "NOTICE", "INFORMATIONAL", "INFO", "DEBUG":
		return Low
	}
	return ""
}

func nativeRuleID(source Source, name string) string {
	digest := sha256.Sum256([]byte(string(source) + "\x00" + name))
	return string(source) + "-" + hex.EncodeToString(digest[:16])
}
