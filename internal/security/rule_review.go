package security

import "go.yaml.in/yaml/v2"

// RuleDescription is the administrator-facing subset of a native declaration.
// Keep conditions, output templates and arbitrary YAML out of the review API.
type RuleDescription struct {
	File        string   `json:"file"`
	Description string   `json:"description"`
	Priority    string   `json:"priority"`
	Tags        []string `json:"tags,omitempty"`
}

// RuleDescriptions follows the same source and file order as NativeFiles.
// Match the validated index by sensor and name, even across helper-only files.
func RuleDescriptions(m Manifest) map[string]RuleDescription {
	details := make(map[string]RuleDescription)
	if len(m.Falco) == 0 || len(m.Prempti) == 0 {
		return details
	}
	collect := func(root *NativeFile, source Source) {
		if root == nil {
			return
		}

		for _, file := range append([]NativeFile{*root}, root.Additional...) {
			var entries []map[string]any
			if err := yaml.UnmarshalStrict([]byte(file.YAML), &entries); err != nil {
				return
			}
			for _, entry := range entries {
				if _, ok := entry["rule"]; !ok {
					continue
				}
				item := RuleDescription{File: file.Path, Description: nativeText(entry, "desc"), Priority: nativeText(entry, "priority")}
				tags, _ := entry["tags"].([]any)
				for _, tag := range tags {
					if text, ok := tag.(string); ok {
						item.Tags = append(item.Tags, text)
					}
				}
				details[nativeRuleID(source, nativeText(entry, "rule"))] = item

			}
		}
	}
	collect(m.Falco[0].Native, Falco)
	collect(m.Prempti[0].Native, Prempti)
	return details
}
