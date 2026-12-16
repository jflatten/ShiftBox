package security

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
)

// Guard the approved inventory against ambiguous identifiers, accidental event
// values, and loss of plugin fields when the engine or plugin is upgraded.
func TestSensorInventory(t *testing.T) {
	raw, err := os.ReadFile("fields.json")
	if err != nil {
		t.Fatal(err)
	}
	var fields []struct {
		Source, Key, Type, Argument, Plugin string
		List, Hidden, FilterOnly            bool
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&fields); err != nil {
		t.Fatal(err)
	}
	if len(fields) != 334 {
		t.Fatalf("unexpected inventory size %d, recheck pinned registration and visibility", len(fields))
	}
	plugins := map[string]int{}
	seen := make(map[string]bool)
	for _, field := range fields {
		id := field.Source + ":" + field.Key
		if seen[id] || field.Key == "" || field.Type == "" || (field.Source != "falco" && field.Source != "prempti") {
			t.Fatalf("invalid or duplicated field %q", id)
		}
		plugins[field.Plugin]++
		switch id {
		case "falco:container.mount.dest":
			if field.Plugin != "container" || field.Argument != "required" || field.Hidden {
				t.Error("mount destination lost its native argument or availability")
			}
		case "falco:k8s.rc.name":
			if !field.Hidden {
				t.Error("deprecated Kubernetes field visible")
			}
		case "prempti:agent.pid":
			if field.Plugin != "coding_agent" || field.Type != "UINT64" {
				t.Error("agent process ID has incorrect type or origin")
			}
		case "falco:fd.types":
			if !field.List || field.Argument != "optional" {
				t.Error("lost fd.types cardinality or argument")
			}
		case "falco:evt.around":
			if !field.FilterOnly || field.Argument != "required" {
				t.Error("lost evt.around argument or restriction")
			}
		case "prempti:correlation.id":
			if field.Type != "UINT64" {
				t.Error("invalid correlation identifier type")
			}
		}
		seen[id] = true
	}
	if plugins["container"] != 61 || plugins["coding_agent"] != 22 || plugins[""] != 251 {
		t.Errorf("unexpected declarations by plugin %v", plugins)
	}
	for _, id := range []string{"falco:container.mount.dest", "falco:container.id", "falco:k8s.pod.name", "falco:k8s.rc.name", "prempti:agent.pid", "prempti:tool.input_url", "prempti:tool.patch_op", "prempti:tool.file_name", "falco:fd.types", "falco:evt.around", "prempti:correlation.id", "falco:proc.pid", "falco:fd.rport", "falco:user.uid", "falco:proc.env", "falco:fs.path.target", "prempti:agent.name", "prempti:tool.file_path", "prempti:tool.use_id"} {
		if !seen[id] {
			t.Errorf("missing pinned field %s", id)
		}
	}
}

// A broader plugin inventory must never enable sensitive values by default.
func TestNativeInventoryDisclosure(t *testing.T) {
	expected := map[string]string{"falco:container.id": "Container plugin", "prempti:tool.input_url": "Coding agent plugin", "prempti:tool.patch_op": "Coding agent plugin"}
	for _, f := range RuleCatalog(Manifest{}, "").Fields {
		if origin, ok := expected[f.ID]; ok {
			if f.Origin != origin || f.Status != "withheld" {
				t.Errorf("%s = %s/%s, want %s/withheld", f.ID, f.Origin, f.Status, origin)
			}
			delete(expected, f.ID)
		}
	}
	if len(expected) > 0 {
		t.Fatalf("missing plugin fields %v", expected)
	}
}
