// Package security defines the controller and guest vocabulary for workspace monitoring.
package security

import (
	"encoding/json/v2"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
)

type Mode string
type Severity string
type Source string
type Decision string
type Kind string
type Phase string

const (
	Off            Mode     = "off"
	Monitor        Mode     = "monitor"
	Enforce        Mode     = "enforce"
	Low            Severity = "low"
	Medium         Severity = "medium"
	High           Severity = "high"
	Critical       Severity = "critical"
	Falco          Source   = "falco"
	Prempti        Source   = "prempti"
	Detected       Decision = "detected"
	WouldBlock     Decision = "would_block"
	WouldAsk       Decision = "would_ask"
	Deny           Decision = "deny"
	Ask            Decision = "ask"
	Defer          Decision = "defer"
	Approved       Decision = "approved"
	Denied         Decision = "denied"
	Unknown        Decision = "unknown"
	Runtime        Kind     = "runtime"
	Request        Kind     = "request"
	PolicyDecision Kind     = "decision"
	Outcome        Kind     = "outcome"
	Setup          Phase    = "setup"
	Rebuild        Phase    = "rebuild"
	Interactive    Phase    = "interactive"
	Running        Phase    = "running"
)

type Settings struct {
	Revision        int64
	Repository      string
	CredentialRef   string `json:"-"`
	DefaultMode     Mode
	SelectedRuleset string
	HistoryDays     int
	CriticalNotices bool
}

func DefaultSettings() Settings {
	return Settings{Revision: 1, DefaultMode: Off, HistoryDays: 30}
}

// Validate checks local invariants. The settings transaction must also verify snapshot ownership.
func (s Settings) Validate() error {
	if s.Revision < 1 || s.HistoryDays < 1 || (s.DefaultMode != Off && s.DefaultMode != Monitor && s.DefaultMode != Enforce) {
		return errors.New("invalid security settings")
	}
	if s.DefaultMode != Off && strings.TrimSpace(s.SelectedRuleset) == "" {
		return errors.New("missing ruleset")
	}
	if s.Repository == "" && s.SelectedRuleset == "" && s.CredentialRef == "" {
		return nil
	}
	u, err := url.Parse(s.Repository)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("invalid security repository")
	}
	return nil
}

type Manifest struct {
	Version int           `json:"version"`
	Falco   []RuntimeRule `json:"falco"`
	Prempti []AgentRule   `json:"prempti"`
}
type Rule struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Severity Severity `json:"severity"`
	Disabled bool     `json:"disabled,omitzero"`
}
type RuntimeRule struct {
	Rule
	Match  string      `json:"match"`
	Native *NativeFile `json:"native,omitempty"`
}
type AgentRule struct {
	Rule
	Tool   string      `json:"tool"`
	Path   string      `json:"path"`
	Action Decision    `json:"action"`
	Native *NativeFile `json:"native,omitempty"`
}

var ruleID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

func (r Rule) valid(seen map[string]bool) bool {
	if seen[r.ID] || !ruleID.MatchString(r.ID) || len(r.Name) > 120 || strings.TrimSpace(r.Name) == "" || strings.IndexFunc(r.Name, func(c rune) bool { return !unicode.IsPrint(c) }) >= 0 {
		return false
	}
	seen[r.ID] = true
	return r.Severity == Low || r.Severity == Medium || r.Severity == High || r.Severity == Critical
}

func runtimeClass(match string) string {
	switch match {
	case "credential_read":
		return "credential"
	case "security_write":
		return "security_setting"
	case "container_control":
		return "container_manager"
	}
	return ""
}

// Event excludes owner, severity and policy identity. Intake derives those
// from the authenticated workspace and its issued rules.
type Event struct {
	SourceEventID string    `json:"sourceEventId"`
	ObservedAt    time.Time `json:"observedAt"`
	Revision      int64     `json:"revision"`
	Source        Source    `json:"source"`
	RuleID        string    `json:"ruleId"`
	Kind          Kind      `json:"kind"`
	Decision      Decision  `json:"decision"`
	Phase         Phase     `json:"phase"`
	ReasonCode    string    `json:"reasonCode"`
	ResourceClass string    `json:"resourceClass"`
	Process       string    `json:"process,omitempty"`
	Parent        string    `json:"parent,omitempty"`
	SessionRef    string    `json:"sessionRef,omitempty"`
}

func safeProcess(label string) bool {
	switch label {
	case "", "unknown", "git", "shell", "compiler", "docker", "node", "python", "claude":
		return true
	}
	return false
}

func opaqueID(s string) bool {
	id, err := uuid.Parse(s)
	return err == nil && id != uuid.Nil && id.String() == s
}

func (e Event) validEvidence() bool {
	switch e.Source {
	case Falco:
		class := runtimeClass(e.ReasonCode)
		if e.ReasonCode == "native_runtime" {
			class = "runtime"
		}
		return e.Kind == Runtime && e.Decision == Detected && class != "" && e.ResourceClass == class
	case Prempti:
		switch e.ReasonCode {
		case "native_agent":
			return e.ResourceClass == "tool" && e.Kind == PolicyDecision && (e.Decision == WouldBlock || e.Decision == WouldAsk || e.Decision == Deny || e.Decision == Ask || e.Decision == Defer)
		case "protected_edit":
			if e.ResourceClass != "workflow" && e.ResourceClass != "file" {
				return false
			}
		case "review_write", "unmatched":
			if e.ResourceClass != "file" {
				return false
			}
		default:
			return false
		}
		switch e.Kind {
		case Request:
			return e.Decision == Unknown
		case PolicyDecision:
			return e.Decision == WouldBlock || e.Decision == WouldAsk || e.Decision == Deny || e.Decision == Ask || e.Decision == Defer
		case Outcome:
			return e.Decision == Approved || e.Decision == Denied || e.Decision == Unknown
		}
	}
	return false
}

// ParseEvent rejects the whole envelope on error. Never return decoder
// diagnostics containing untrusted field names or values.
func ParseEvent(data []byte) (Event, error) {
	var e Event
	if len(data) > 256<<10 || json.Unmarshal(data, &e, json.RejectUnknownMembers(true)) != nil ||
		!opaqueID(e.SourceEventID) || e.ObservedAt.IsZero() || e.Revision < 1 || !ruleID.MatchString(e.RuleID) ||
		(e.Phase != Setup && e.Phase != Rebuild && e.Phase != Interactive && e.Phase != Running) ||
		!safeProcess(e.Process) || !safeProcess(e.Parent) || e.SessionRef != "" && !opaqueID(e.SessionRef) || !e.validEvidence() {
		return Event{}, errors.New("invalid security event")
	}
	return e, nil
}

// Summary never interpolates process, path or rule data supplied by a guest.
func (e Event) Summary() string {
	switch e.Kind {
	case Runtime:
		return "Runtime activity detected"
	case Request:
		return "Agent tool requested"
	case PolicyDecision:
		return "Agent policy decision"
	case Outcome:
		return "Native permission outcome"
	}
	return "Unknown security event"
}
