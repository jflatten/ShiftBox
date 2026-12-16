package security

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json/v2"
	"strconv"
	"strings"
	"sync"
)

// The release inventory describes capabilities, never permission to collect.
//
//go:embed fields.json
var inventoryJSON []byte

type MetadataField struct {
	ID       string `json:"id"`
	Source   Source `json:"source"`
	Key      string `json:"key"`
	Label    string `json:"label"`
	Type     string `json:"type"`
	Group    string `json:"group"`
	Origin   string `json:"origin"`
	Status   string `json:"status"`
	List     bool   `json:"list,omitempty"`
	Argument string `json:"argument,omitempty"`
}
type MetadataPlan struct {
	ID     string   `json:"id"`
	RuleID string   `json:"ruleId"`
	Source Source   `json:"source"`
	Fields []string `json:"fields"`
}
type MetadataCatalog struct {
	Version string          `json:"version"`
	Fields  []MetadataField `json:"fields"`
	Plans   []MetadataPlan  `json:"plans"`
}
type MetadataValue struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Value  any    `json:"value,omitempty"`
}

type projection struct {
	MetadataField
	read        func(Evidence) string
	constraints map[string]any
}

const (
	observed    = "observed"
	derived     = "policy_derived"
	withheld    = "withheld"
	uncollected = "not_collected"
)

// Only these reviewed mappings can produce values. No arbitrary sensor map,
// interpolated output or raw hook arguments cross the management boundary.
func projections(source Source) []projection {
	var result []projection
	add := func(key, label, group, origin, status string, read func(Evidence) string) {
		result = append(result, projection{MetadataField: MetadataField{ID: string(source) + ":" + key, Source: source, Key: key, Label: label, Group: group, Origin: origin, Status: status, Type: "string"}, read: read})
	}
	if source == Falco {
		add("shiftbox.target", "Rule target", "Summary", "Runtime rule", derived, func(e Evidence) string { return runtimeTargets[e.Reason].target })
		add("shiftbox.location", "Location", "Summary", "Runtime rule", derived, func(e Evidence) string { return runtimeTargets[e.Reason].location })
		add("shiftbox.operation", "Operation", "Summary", "Runtime rule", derived, func(e Evidence) string { return runtimeTargets[e.Reason].operation })
		add("proc.name", "Process", "Summary", "Falco category", observed, func(e Evidence) string { return processCategory(e.Process) })
		add("proc.pname", "Parent process", "Summary", "Falco category", observed, func(e Evidence) string { return processCategory(e.Parent) })
	} else if source == Prempti {
		add("tool.file_path", "Policy target", "Summary", "Reviewed rule", derived, func(e Evidence) string { return e.PolicyPath })
		add("tool.name", "Method", "Summary", "Reviewed rule", derived, func(e Evidence) string {
			if e.Tool == "Edit" || e.Tool == "Write" {
				return e.Tool + " · PreToolUse hook"
			}
			return ""
		})
		add("shiftbox.action", "Rule action", "Summary", "Reviewed rule", derived, func(e Evidence) string { return e.PolicyAction })
		add("shiftbox.session", "Session reference", "Agent", "Hook adapter", observed, func(e Evidence) string {
			if opaqueID(e.Session) {
				return e.Session
			}
			return ""
		})
	} else {
		return nil
	}
	add("shiftbox.observed", "Observed", "Event", "Guest", observed, func(e Evidence) string { return e.Observed })
	add("shiftbox.received", "Received", "Event", "Controller", observed, func(e Evidence) string { return e.Received })
	add("shiftbox.kind", "Event kind", "Event", "Guest", observed, func(e Evidence) string { return string(e.Kind) })
	add("shiftbox.phase", "Phase", "Event", "Guest", observed, func(e Evidence) string { return string(e.Phase) })
	add("shiftbox.decision", "Decision", "Event", "Guest", observed, func(e Evidence) string { return string(e.Decision) })
	add("shiftbox.reason", "Reason", "Event", "Guest", observed, func(e Evidence) string { return e.Reason })
	add("shiftbox.resource", "Resource class", "Event", "Guest", observed, func(e Evidence) string { return e.Resource })
	add("shiftbox.rule", "Rule ID", "Policy", "Reviewed rule", derived, func(e Evidence) string { return e.RuleID })
	add("shiftbox.severity", "Severity", "Policy", "Reviewed rule", derived, func(e Evidence) string { return string(e.Severity) })
	add("shiftbox.mode", "Mode", "Policy", "Controller", derived, func(e Evidence) string { return string(e.Mode) })
	add("shiftbox.revision", "Revision", "Policy", "Controller", derived, func(e Evidence) string { return strconv.FormatInt(e.Revision, 10) })
	add("shiftbox.commit", "Commit", "Policy", "Controller", derived, func(e Evidence) string { return e.Commit })
	return result
}

func processCategory(s string) string {
	if safeProcess(s) && s != "unknown" {
		return s
	}
	return ""
}

// These are the meanings of the released detector predicates. No complete
// path, executable, or syscall result is inferred from a label.
var runtimeTargets = map[string]struct{ target, location, operation string }{
	"credential_read":   {"AWS credentials · path ending in /.aws/credentials", "Primary devcontainer", "File opened for reading. The event does not establish whether any contents were read."},
	"security_write":    {"Docker configuration · /etc/docker/daemon.json", "Guest VM", "File opened for writing. A change to its contents is unconfirmed."},
	"container_control": {"Docker Unix socket · path ending in /run/docker.sock or /var/run/docker.sock", "Primary devcontainer", "Socket connection attempted. The connection result is unknown."},
}

// Only facts required by every match of the released predicate can be
// reconstructed. In particular, connecting to a socket need not succeed.
var predicateFacts = map[string]map[string]any{
	"evt.failed":        {"credential_read": false, "security_write": false},
	"evt.is_open_read":  {"credential_read": true},
	"evt.is_open_write": {"security_write": true},
	"fd.type":           {"container_control": "unix"},
}

func (p projection) applies(match string) bool {
	// A native expression need not designate a single tool, operation or path.
	if match == "native_runtime" || match == "native_agent" {
		switch p.ID {
		case "falco:shiftbox.target", "falco:shiftbox.location", "falco:shiftbox.operation", "prempti:tool.file_path", "prempti:tool.name":
			return false
		}
	}
	_, ok := p.constraints[match]
	return p.constraints == nil || ok
}

func fieldLabel(key string) string {
	_, name, ok := strings.Cut(key, ".")
	if !ok {
		name = key
	}
	name = strings.NewReplacer("_", " ", ".", " ").Replace(name)
	switch name {
	case "uid", "pid", "ppid", "gid", "ip", "id":
		return strings.ToUpper(name)
	}
	if name == "" {
		return key
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

type registry struct {
	version  string
	fields   []MetadataField
	selected map[Source][]projection
}

var releaseRegistry = sync.OnceValue(func() registry {
	var entries []struct {
		Source     Source `json:"source"`
		Key        string `json:"key"`
		Type       string `json:"type"`
		Argument   string `json:"argument"`
		List       bool   `json:"list"`
		Hidden     bool   `json:"hidden"`
		FilterOnly bool   `json:"filterOnly"`
		Plugin     string `json:"plugin"`
	}
	if err := json.Unmarshal(inventoryJSON, &entries, json.RejectUnknownMembers(true)); err != nil {
		panic("invalid embedded sensor inventory")
	}
	r := registry{selected: map[Source][]projection{Falco: projections(Falco), Prempti: projections(Prempti)}}
	seen := map[string]bool{}
	for _, source := range []Source{Falco, Prempti} {
		for _, p := range r.selected[source] {
			seen[p.ID] = true
			r.fields = append(r.fields, p.MetadataField)
		}
	}
	for _, entry := range entries {
		id := string(entry.Source) + ":" + entry.Key
		if entry.Hidden || seen[id] {
			continue
		}
		seen[id] = true
		group, _, _ := strings.Cut(entry.Key, ".")
		f := MetadataField{ID: id, Source: entry.Source, Key: entry.Key, Label: fieldLabel(entry.Key), Type: entry.Type, Argument: entry.Argument, List: entry.List, Group: group, Origin: "Sensor inventory", Status: withheld}
		switch entry.Plugin {
		case "coding_agent":
			f.Origin = "Coding agent plugin"
		case "container":
			f.Origin = "Container plugin"
		}
		// A field can be known to the release without being collected by v1.
		// Include relevant omissions next to evidence, keep other families searchable in Rulesets.
		show := false
		switch entry.Key {
		case "user.uid", "user.loginuid", "group.gid", "proc.pid", "proc.ppid", "proc.vpid", "proc.pid.ts", "evt.type", "agent.permission_mode", "tool.use_id":
			f.Status = uncollected
			show = true
		case "user.name", "proc.env", "proc.cmdline", "proc.exepath", "fd.name", "tool.input", "agent.cwd", "agent.session_id":
			show = true
		default:
			if entry.FilterOnly {
				f.Status = "unsupported"
			}
		}
		if facts := predicateFacts[f.Key]; f.Source == Falco && facts != nil && !entry.FilterOnly {
			f.Status = derived
			f.Origin = "Runtime rule"
			r.selected[f.Source] = append(r.selected[f.Source], projection{MetadataField: f, constraints: facts})
		}
		r.fields = append(r.fields, f)
		if show {
			r.selected[f.Source] = append(r.selected[f.Source], projection{MetadataField: f})
		}
	}
	definition, err := json.Marshal([]any{r.fields, predicateFacts}, json.Deterministic(true))
	if err != nil {
		panic("invalid projection definition")
	}
	digest := sha256.Sum256(definition)
	r.version = "Falco 0.45.2 · Container 0.7.6 · Prempti 0.3.0 (cf0dbb7) · v1 · " + hex.EncodeToString(digest[:6])
	return r
})

func (r registry) plan(source Source, ruleID, commit, match string) MetadataPlan {
	p := MetadataPlan{Source: source, RuleID: ruleID}
	for _, field := range r.selected[source] {
		if !field.applies(match) {
			continue
		}
		p.Fields = append(p.Fields, field.ID)
	}
	digest := sha256.Sum256([]byte(strings.Join([]string{r.version, string(source), ruleID, commit, match, strings.Join(p.Fields, "\x00")}, "\x00")))
	p.ID = hex.EncodeToString(digest[:])
	return p
}

// RuleCatalog resolves an inventory or a dry-run preview without changing the
// workspace policy. The controller always obtains the manifest from its validated snapshot.
func RuleCatalog(manifest Manifest, commit string) MetadataCatalog {
	r := releaseRegistry()
	c := MetadataCatalog{Version: r.version, Fields: r.fields, Plans: []MetadataPlan{}}
	for _, rule := range manifest.Falco {
		c.Plans = append(c.Plans, r.plan(Falco, rule.ID, commit, rule.Match))
	}
	match := ""
	if len(manifest.Prempti) > 0 && manifest.Prempti[0].Native != nil {
		match = "native_agent"
	}
	for _, rule := range manifest.Prempti {
		c.Plans = append(c.Plans, r.plan(Prempti, rule.ID, commit, match))
	}
	return c
}

// FindingCatalog is called only after authorizing an administrator detail read.
// Send descriptors once per page and project each occurrence independently.
func FindingCatalog(items []Evidence) MetadataCatalog {
	r := releaseRegistry()
	c := MetadataCatalog{Version: r.version, Fields: []MetadataField{}, Plans: []MetadataPlan{}}
	seen := map[string]bool{}
	plans := map[string]bool{}
	for i := range items {
		e := &items[i]
		match := ""
		if e.Source == Falco || e.Reason == "native_agent" {
			match = e.Reason
		}
		p := r.plan(e.Source, e.RuleID, e.Commit, match)
		if !plans[p.ID] {
			c.Plans = append(c.Plans, p)
			plans[p.ID] = true
		}
		e.PlanID = p.ID
		e.Metadata = nil
		for _, field := range r.selected[e.Source] {
			if !field.applies(match) {
				continue
			}
			if !seen[field.ID] {
				seen[field.ID] = true
				c.Fields = append(c.Fields, field.MetadataField)
			}
			v := MetadataValue{ID: field.ID, Status: field.Status, Value: field.constraints[match]}
			if field.read != nil {
				if value := field.read(*e); value != "" {
					v.Value = value
				} else {
					v.Status = "unavailable"
				}
			}
			e.Metadata = append(e.Metadata, v)
		}

	}
	return c
}
