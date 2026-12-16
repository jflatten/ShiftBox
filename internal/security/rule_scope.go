package security

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v2"
)

// RuleScope describes available inputs for a rule, independently of whether
// a worker is currently healthy or a condition matched a particular event.
type RuleScope struct {
	Name    string   `json:"name"`
	Status  string   `json:"status"`
	Reasons []string `json:"reasons"`
}

type scopeIndex struct {
	expanded      bool
	rules, macros map[string]string
	lists         map[string][]string
	cached        map[string]scopeResult
}

// AnalyzePrempti inspects the conditions of enabled rules only. It does not
// expand output templates, execute predicates or return condition literals.
func AnalyzePrempti(rules []AgentRule, expanded bool) []RuleScope {
	idx := scopeIndex{expanded, map[string]string{}, map[string]string{}, map[string][]string{}, map[string]scopeResult{}}
	out := []RuleScope{}
	if len(rules) == 0 || rules[0].Native == nil {
		return out
	}
	f := rules[0].Native
	for _, doc := range append([]NativeFile{*f}, f.Additional...) {
		var entries []struct {
			Rule, Macro, List, Condition string
			Items                        []string
		}
		if yaml.Unmarshal([]byte(doc.YAML), &entries) != nil {
			clear(idx.rules)
			break
		}
		for _, e := range entries {
			switch {
			case e.Rule != "":
				idx.rules[e.Rule] = e.Condition
			case e.Macro != "":
				if _, duplicate := idx.macros[e.Macro]; duplicate {
					// A helper with multiple definitions can have override semantics.
					idx.macros[e.Macro] = ""
				} else {
					idx.macros[e.Macro] = e.Condition
				}
			case e.List != "":
				idx.lists[e.List] = append(idx.lists[e.List], e.Items...)
			}
		}
	}
	for _, rule := range rules {
		if rule.Disabled {
			continue
		}
		r := idx.expression(idx.rules[rule.Name], 0)
		if r.status == "always" {
			r = scopeResult{"supported", nil}
		}
		out = append(out, RuleScope{rule.Name, r.status, append([]string{}, r.reasons...)})
	}
	return out
}

// Only guards on known agent and OS values are constants. Keep unknown
// conditions conservative rather than treating a missing helper as supported.
type scopeResult struct {
	status  string
	reasons []string
}

var (
	scopeOK      = scopeResult{"supported", nil}
	scopeUnknown = scopeResult{"partial", []string{"The inputs for this condition could not be verified."}}
	scopeOther   = scopeResult{"inapplicable", []string{"This branch targets another agent, operating system or tool interface."}}
	scopeAlways  = scopeResult{"always", nil}
	scopeTokens  = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|[(),]|!=|==|=|[^\s"'(),!=]+|.`)
)

func unavailableInput(why string) scopeResult { return scopeResult{"unsupported", []string{why}} }

func (r scopeResult) negate() scopeResult {
	switch r.status {
	case "inapplicable":
		return scopeAlways
	case "always":
		return scopeOther
	}
	return r
}

func (r scopeResult) combine(other scopeResult, or bool) scopeResult {
	if r.status == "inapplicable" || other.status == "always" {
		if or {
			return other
		}
		return r
	}
	if other.status == "inapplicable" || r.status == "always" {
		if or {
			return r
		}
		return other
	}
	if !or {
		if r.status == "unsupported" {
			return r
		}
		if other.status == "unsupported" {
			return other
		}
	}
	if r.status != other.status {
		r.status = "partial"
	}
	for _, why := range other.reasons {
		if !slices.Contains(r.reasons, why) {
			r.reasons = append(slices.Clone(r.reasons), why)
		}
	}
	return r
}

func (idx *scopeIndex) expression(condition string, depth int) scopeResult {
	if condition == "" || depth > 64 {
		return scopeUnknown
	}
	tokens := scopeTokens.FindAllString(condition, -1)
	tokens = slices.DeleteFunc(tokens, func(s string) bool { return strings.TrimSpace(s) == "" })
	return idx.analyze(tokens, depth)
}

// Split boolean expressions outside quotes, lists and function arguments.
// The native engine remains responsible for validation and matching.
func (idx *scopeIndex) analyze(t []string, depth int) scopeResult {
	if len(t) == 0 || depth > 64 {
		return scopeUnknown
	}
	for _, op := range []string{"or", "and"} {
		start, level := 0, 0
		var result scopeResult
		for i, token := range t {
			switch token {
			case "(":
				level++
			case ")":
				level--
			case op:
				if level != 0 {
					continue
				}
				next := idx.analyze(t[start:i], depth+1)
				if start == 0 {
					result = next
				} else {
					result = result.combine(next, op == "or")
				}
				start = i + 1
			}
			if level < 0 {
				return scopeUnknown
			}
		}
		if level != 0 {
			return scopeUnknown
		}
		if start > 0 {
			return result.combine(idx.analyze(t[start:], depth+1), op == "or")
		}
	}
	if t[0] == "not" {
		return idx.analyze(t[1:], depth+1).negate()
	}
	if t[0] == "(" && t[len(t)-1] == ")" {
		return idx.analyze(t[1:len(t)-1], depth+1)
	}
	if len(t) == 1 {
		name := t[0]
		if r, ok := idx.cached[name]; ok {
			return r
		}
		idx.cached[name] = scopeUnknown // break recursive macro references
		r := idx.expression(idx.macros[name], depth+1)
		idx.cached[name] = r
		return r
	}
	if len(t) >= 5 && slices.Contains([]string{"basename", "tolower", "toupper"}, t[0]) && t[1] == "(" && t[3] == ")" {
		t = append([]string{t[2]}, t[4:]...)
	}
	return idx.predicate(t)
}

func (idx *scopeIndex) predicate(t []string) scopeResult {
	field, op := t[0], t[1]
	switch field {
	case "agent.name", "agent.os", "tool.name", "agent.hook_event_name":
		if op == "exists" {
			return scopeOK
		}
		if len(t) < 3 || !slices.Contains([]string{"=", "==", "!=", "in"}, op) {
			return scopeUnknown
		}
		if op == "!=" && field == "tool.name" {
			return scopeOK
		}
		result := scopeOther
		for _, v := range idx.values(t[2:]) {
			if field == "tool.name" {
				result = result.combine(idx.tool(v), true)
			} else if field == "agent.os" && v == "linux" || field == "agent.name" && v == "claude_code" || field == "agent.hook_event_name" && v == "PreToolUse" {
				result = scopeAlways
			}
		}
		if op == "!=" {
			return result.negate()
		}
		return result
	case "tool.input_command":
		return idx.tool("Bash")
	case "tool.input_url":
		if !idx.expanded {
			return idx.tool("WebFetch")
		}
		// Host-only checks allow any optional URL path or query suffix.
		if op == "regex" && len(t) == 3 {
			pattern := strings.Trim(t[2], "\"'")
			host, optional := strings.CutSuffix(pattern, "([/?#].*)?$")
			_, host, absolute := strings.Cut(host, "://")
			host = strings.TrimPrefix(host, "([^/?#@]*@)?")
			if absolute && optional && !strings.ContainsAny(host, "/#") && !strings.Contains(host, "[?]") {
				return scopeOK
			}
		}
		return scopeResult{"partial", []string{"WebFetch provides only the scheme and hostname. Path and query details are withheld."}}
	case "tool.input":
		if !idx.expanded {
			return scopeResult{"partial", []string{"This guest supplies file paths without proposed text or tool options."}}
		}
		for _, v := range t[2:] {
			if slices.Contains([]string{"prompt", "description", "timeout", "run_in_background"}, strings.Trim(v, "\"'")) {
				return scopeResult{"partial", []string{"The hook omits some tool options and prompts."}}
			}
		}
		return scopeOK
	case "tool.patch_op":
		return scopeOther
	case "agent.cwd", "agent.real_cwd", "agent.real_cwd_prefix", "tool.file_name", "correlation.id":
		return scopeOK
	case "tool.file_path", "tool.real_file_path":
		// A working directory may be below the project root. A sibling
		// can be visible while a target outside the project never is.
		if slices.Contains(t, "agent.real_cwd_prefix") || slices.Contains(t, "agent.real_cwd") {
			return scopeResult{"partial", []string{"Working directory checks are limited to paths inside the project."}}
		}
		if len(t) == 3 && (op == "contains" || op == "endswith" || op == "icontains") {
			v := strings.Trim(t[2], "\"'")
			if strings.HasPrefix(v, "~/") {
				return unavailableInput("The hook does not inspect the developer home directory.")
			}
			// The same configuration path may exist in the project and
			// the developer's home. Only the project copy is visible.
			first, _, _ := strings.Cut(strings.TrimPrefix(v, "/"), "/")
			switch first {
			case ".claude", ".prempti", ".codex", ".gemini", ".cursor", ".config", ".ssh", ".aws", ".azure", ".gnupg", ".kube", ".docker":
				return scopeResult{"partial", []string{"The hook sees project paths but cannot inspect the developer home directory."}}
			}
		}
		if op == "startswith" || op == "pmatch" || op == "=" || op == "==" || op == "in" {
			result := scopeOther
			for _, v := range idx.values(t[2:]) {
				if strings.HasPrefix(v, "~/") || path.IsAbs(v) && !strings.HasPrefix(v, "/workspaces/") && v != "/" {
					result = result.combine(unavailableInput("The hook only accepts paths inside the project."), true)
				} else {
					result = result.combine(scopeOK, true)
				}
			}
			return result
		}
		return scopeOK
	case "agent.model":
		return unavailableInput("The hook does not supply the model name.")
	case "agent.permission_mode":
		return unavailableInput("The hook does not supply Claude's permission mode.")
	case "agent.transcript_path":
		return unavailableInput("The hook does not supply transcript paths.")
	case "agent.session_id", "agent.turn_id", "tool.use_id":
		return unavailableInput("Original session, turn and tool identifiers are withheld.")
	default:
		return unavailableInput("The hook does not supply a field required by this condition.")
	}
}

func (idx *scopeIndex) values(t []string) []string {
	var values []string
	seen := map[string]bool{}
	for _, v := range t {
		if v == "(" || v == ")" || v == "," {
			continue
		}
		if list, ok := idx.lists[v]; ok {
			if !seen[v] {
				values = append(values, list...)
				seen[v] = true
			}
		} else {
			values = append(values, strings.Trim(v, "\"'"))
		}
	}
	return values
}

func (idx *scopeIndex) tool(tool string) scopeResult {
	switch tool {
	case "Edit", "Write":
		return scopeOK
	case "Read", "Bash", "Glob", "Grep", "WebFetch":
		if idx.expanded {
			return scopeOK
		}
		return unavailableInput("This guest does not pass " + tool + " requests to Prempti.")
	case "apply_patch":
		return scopeOther
	default:
		return unavailableInput("The hook does not observe this tool.")
	}
}
