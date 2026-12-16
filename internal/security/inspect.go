package security

import (
	"context"
	"encoding/json/v2"
	"io"
	"regexp"
	"strings"
	"time"

	"go.yaml.in/yaml/v2"
)

// InspectedRule contains repository source only. Never use this type for guest
// reports, validation responses, audit records or the evidence catalog.
type InspectedRule struct {
	Source      Source `json:"source"`
	File        string `json:"file"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Priority    string `json:"priority"`
	Enabled     bool   `json:"enabled"`
	YAML        string `json:"yaml"`
	Formatted   bool   `json:"formatted,omitempty"`
}

var listMarker = regexp.MustCompile(`(?m)^( *)-([ \t\r]|$)`)

// Preserve the original block scalar style and comments inside a rule.
// Nested list markers are indented further than the document sequence.
func ruleBlocks(doc string) []string {
	var starts []int
	indent := -1
	for _, match := range listMarker.FindAllStringSubmatchIndex(doc, -1) {
		width := match[3] - match[2]
		if indent < 0 {
			indent = width
		}
		if width == indent {
			starts = append(starts, match[0])
		}
	}
	blocks := make([]string, len(starts))
	for i, start := range starts {
		end := len(doc)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		block := doc[start:end]
		for len(block) > 0 {
			last := strings.LastIndexByte(strings.TrimSuffix(block, "\n"), '\n') + 1
			line := strings.TrimSpace(block[last:])
			if line != "" && line != "..." && !strings.HasPrefix(block[last:], strings.Repeat(" ", indent)+"#") {
				break
			}
			block = block[:last]
		}
		blocks[i] = block
	}
	return blocks
}

// InspectFiles reads declaration metadata without requiring valid engine
// conditions or creating a snapshot. Exclude standalone lists and macros.
func InspectFiles(falco, prempti []NativeFile) ([]InspectedRule, error) {
	rows := []InspectedRule{}
	for _, group := range []struct {
		source Source
		files  []NativeFile
	}{{Falco, falco}, {Prempti, prempti}} {
		for _, file := range group.files {
			var entries []map[string]any
			decoder := yaml.NewDecoder(strings.NewReader(file.YAML))
			decoder.SetStrict(true)
			if decoder.Decode(&entries) != nil || decoder.Decode(new(any)) != io.EOF {
				return nil, invalidRule(string(group.source), "", "invalid_native")
			}
			blocks := ruleBlocks(file.YAML)
			for i, entry := range entries {
				name := nativeText(entry, "rule")
				if name == "" {
					continue
				}
				enabled := true
				if value, present := entry["enabled"]; present {
					flag, ok := value.(bool)
					if !ok {
						return nil, invalidRule(string(group.source), "", "invalid_enabled")
					}

					enabled = flag
				}
				row := InspectedRule{Source: group.source, File: file.Path, Name: name, Description: nativeText(entry, "desc"), Priority: nativeText(entry, "priority"), Enabled: enabled}
				if len(blocks) == len(entries) {
					row.YAML = blocks[i]
				} else {
					// Inline flow sequences do not have one dash per entry.
					data, err := yaml.Marshal([]map[string]any{entry})
					if err != nil {
						return nil, ErrSnapshot
					}
					row.YAML = string(data)
					row.Formatted = true
				}
				rows = append(rows, row)
			}
		}
	}
	return rows, nil
}

func InspectManifest(m Manifest) ([]InspectedRule, error) {
	if len(m.Falco) == 0 || len(m.Prempti) == 0 {
		return nil, ErrSnapshot
	}
	if m.Falco[0].Native != nil && m.Prempti[0].Native != nil {
		files := func(root *NativeFile) []NativeFile { return append([]NativeFile{*root}, root.Additional...) }
		return InspectFiles(files(m.Falco[0].Native), files(m.Prempti[0].Native))
	}
	// Older saved policies contain JSON rules rather than native YAML.
	rows := []InspectedRule{}
	add := func(source Source, r Rule, definition any, desc string) {
		data, _ := json.Marshal(definition)
		rows = append(rows, InspectedRule{Source: source, File: "shiftbox-security.json", Name: r.Name, Description: desc, Priority: string(r.Severity), Enabled: !r.Disabled, YAML: string(data), Formatted: true})
	}
	for _, r := range m.Falco {
		add(Falco, r.Rule, r, r.Match)
	}
	for _, r := range m.Prempti {
		add(Prempti, r.Rule, r, strings.Join([]string{r.Tool, r.Path, string(r.Action)}, " · "))
	}
	return rows, nil
}

func (r Repository) Inspect(ctx context.Context, s Selection) ([]InspectedRule, error) {
	if len(s.FalcoPaths) == 0 {
		data, err := r.Read(ctx, s)
		if err != nil {
			return nil, err
		}
		m, err := ParseManifest("100644", data)
		if err != nil {
			return nil, err
		}
		return InspectManifest(m)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	remote, err := r.remote(ctx)
	if err != nil {
		return nil, err
	}
	f, p, err := remote.selectedFiles(ctx, s)
	if err != nil {
		return nil, err
	}
	return InspectFiles(f, p)
}
