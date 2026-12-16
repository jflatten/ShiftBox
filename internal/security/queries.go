package security

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

var ErrFilter = errors.New("invalid security filter")

type Filter struct {
	Workspace, Project, Finding, Health, Rollout string
	where                                        []string
	args                                         []any
	limit                                        int
	ceiling, before                              int64
}

func (f *Filter) add(column, op string, v any) {
	f.args = append(f.args, v)
	f.where = append(f.where, fmt.Sprintf("%s%s$%d", column, op, len(f.args)))
}
func cursor(top, before int64) string {
	return base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, "%d/%d", top, before))
}

// ParseFilter maps only known keys to SQL identifiers. The cursor fixes both
// the upper receipt boundary and the last group visited on a previous page.
func ParseFilter(q url.Values) (Filter, error) {
	f := Filter{limit: 50, Workspace: q.Get("workspaceId"), Project: q.Get("projectId"), Health: q.Get("coverage"), Rollout: q.Get("rollout")}
	var from, to time.Time
	for k, values := range q {
		if len(values) != 1 || values[0] == "" {
			return f, ErrFilter
		}
		v := values[0]
		switch k {
		case "workspaceId", "projectId":
			if !opaqueID(v) {
				return f, ErrFilter
			}
		case "from", "to":
			at, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				return f, ErrFilter
			}
			if k == "from" {
				from = at
				f.add("o.received_at", ">=", stamp(at))
			} else {
				to = at
				f.add("o.received_at", "<", stamp(at))
			}
		case "limit":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 100 {
				return f, ErrFilter
			}
			f.limit = n
		case "cursor":
			raw, err := base64.RawURLEncoding.DecodeString(v)
			if err != nil {
				return f, ErrFilter
			}
			if _, err = fmt.Sscanf(string(raw), "%d/%d", &f.ceiling, &f.before); err != nil || f.ceiling < 0 || f.before < 0 || f.before > f.ceiling || cursor(f.ceiling, f.before) != v {
				return f, ErrFilter
			}
		default:
			allowed := map[string]string{"source": "falco prempti", "kind": "runtime request decision outcome", "decision": "detected would_block would_ask deny ask defer approved denied unknown", "severity": "low medium high critical", "state": "open under_review resolved", "coverage": "disabled inactive unverified ready healthy degraded unavailable", "rollout": "current updating offline failed"}
			if !slices.Contains(strings.Fields(allowed[k]), v) {
				return f, ErrFilter
			}
			if k == "state" {
				f.add("f.state", "=", v)
			} else if k != "coverage" && k != "rollout" {
				f.add("o."+k, "=", v)
			}
		}
	}
	if !from.IsZero() && !to.IsZero() && !from.Before(to) {
		return f, ErrFilter
	}
	return f, nil
}

type Alert struct {
	Next           string     `json:"nextCursor,omitempty"`
	ID             string     `json:"id"`
	WorkspaceID    string     `json:"workspaceId"`
	WorkspaceName  string     `json:"workspaceName"`
	OwnerEmail     string     `json:"ownerEmail"`
	LatestObserved string     `json:"latestObservedAt"`
	ProjectName    string     `json:"projectName"`
	Source         Source     `json:"source"`
	RuleID         string     `json:"ruleId"`
	RuleName       string     `json:"ruleName"`
	Decision       Decision   `json:"decision"`
	State          string     `json:"state"`
	Severity       Severity   `json:"severity"`
	First          string     `json:"firstReceivedAt"`
	Last           string     `json:"lastReceivedAt"`
	Count          int        `json:"occurrenceCount"`
	Revision       int64      `json:"reviewRevision"`
	Predecessor    string     `json:"predecessorId,omitempty"`
	Occurrences    []Evidence `json:"occurrences,omitempty"`
}

// Evidence is shared with owners. Only administrator finding reads include
// the matched rule's configured target and tool, never raw hook arguments.
type Evidence struct {
	PlanID       string          `json:"planId,omitempty"`
	Metadata     []MetadataValue `json:"metadata,omitempty"`
	ID           string          `json:"id"`
	Received     string          `json:"receivedAt"`
	Observed     string          `json:"observedAt"`
	Source       Source          `json:"source"`
	RuleID       string          `json:"ruleId"`
	RuleName     string          `json:"ruleName"`
	Severity     Severity        `json:"severity"`
	Kind         Kind            `json:"kind"`
	Decision     Decision        `json:"decision"`
	Phase        Phase           `json:"phase"`
	Reason       string          `json:"reasonCode"`
	Resource     string          `json:"resourceClass"`
	Tool         string          `json:"tool,omitempty"`
	PolicyPath   string          `json:"policyPath,omitempty"`
	PolicyAction string          `json:"policyAction,omitempty"`
	Process      string          `json:"process,omitempty"`
	Parent       string          `json:"parent,omitempty"`
	Session      string          `json:"sessionRef,omitempty"`
	Mode         Mode            `json:"mode"`
	Revision     int64           `json:"revision"`
	Commit       string          `json:"commit"`
}

type Page struct {
	Items       []Alert           `json:"items"`
	Recent      []Alert           `json:"recent,omitempty"`
	Findings    int               `json:"findingCount"`
	Occurrences int               `json:"occurrenceCount"`
	Blocked     int               `json:"blockedCount"`
	Next        string            `json:"nextCursor,omitempty"`
	Snapshot    string            `json:"snapshot"`
	Trends      map[string]int    `json:"trends"`
	Severities  map[string]int    `json:"severities"`
	Sources     map[string]int    `json:"sources"`
	States      map[string]int    `json:"states"`
	Workspaces  []WorkspaceHealth `json:"workspaces,omitempty"`
}

func (f *Filter) bound(ctx context.Context, tx *sql.Tx) error {
	if f.ceiling == 0 {
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(cursor),0) FROM security_occurrences").Scan(&f.ceiling); err != nil {
			return err
		}
	}
	f.add("o.cursor", "<=", f.ceiling)
	if f.Workspace != "" {
		f.add("o.workspace_id", "=", f.Workspace)
	}
	if f.Project != "" {
		f.add("o.project_id", "=", f.Project)
	}
	if f.Finding != "" {
		f.add("o.finding_id", "=", f.Finding)
	}
	return nil
}

// The join selects the immutable snapshot issued for this event's generation
// and revision. A later activation can reuse a rule ID for a different target.
type ruleContext struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Tool   string `json:"tool"`
	Path   string `json:"path"`
	Action string `json:"action"`
}

func matchedRule(raw, id string) ruleContext {
	var rules []ruleContext
	if json.Unmarshal([]byte(raw), &rules) == nil {
		for _, r := range rules {
			if r.ID == id {
				return r
			}
		}
	}
	return ruleContext{Name: "Unmatched activity"}
}

const ruleJoin = ` JOIN security_deployments d ON d.workspace_id=o.workspace_id AND d.generation=o.generation AND d.revision=o.revision JOIN security_snapshots s ON s.id=d.snapshot_id `
const ruleField = `CASE WHEN o.source='falco' THEN s.runtime_json ELSE s.agent_json END`

func ReadPage(ctx context.Context, tx *sql.Tx, f Filter, overview bool, now time.Time) (Page, error) {
	p := Page{Items: []Alert{}, Trends: map[string]int{}, Severities: map[string]int{}, Sources: map[string]int{}, States: map[string]int{}}
	if err := f.bound(ctx, tx); err != nil {
		return p, err
	}
	p.Snapshot = cursor(f.ceiling, 0)
	filtered := ` WITH matches AS (SELECT o.* FROM security_occurrences o JOIN security_findings f ON f.id=o.finding_id WHERE ` + strings.Join(f.where, " AND ") + `) `
	err := tx.QueryRowContext(ctx, filtered+`SELECT COUNT(DISTINCT finding_id),COUNT(*),COUNT(CASE WHEN decision='deny' THEN 1 END) FROM matches`, f.args...).Scan(&p.Findings, &p.Occurrences, &p.Blocked)
	if err != nil {
		return p, err
	}
	if overview {
		rows, err := tx.QueryContext(ctx, filtered+`SELECT substr(m.received_at,1,10),m.severity,m.source,f.state,count(*) FROM matches m JOIN security_findings f ON f.id=m.finding_id GROUP BY 1,2,3,4`, f.args...)
		if err != nil {
			return p, err
		}
		defer rows.Close()
		for rows.Next() {
			var day, severity, source, state string
			var n int
			if err = rows.Scan(&day, &severity, &source, &state, &n); err != nil {
				return p, err
			}
			p.Trends[day] += n
			p.Severities[severity] += n
			p.Sources[source] += n
			p.States[state] += n
		}
		if err = rows.Err(); err != nil {
			return p, err
		}
		p.Workspaces, err = ReadHealth(ctx, tx, f, now)
		if err != nil {
			return p, err
		}
	}
	query := filtered + `, groupset AS (SELECT finding_id,MIN(received_at) first_at,MAX(received_at) last_at,COUNT(*) total,MAX(cursor) latest,
 MAX(CASE severity WHEN 'critical' THEN 3 WHEN 'high' THEN 2 WHEN 'medium' THEN 1 ELSE 0 END) peak FROM matches GROUP BY finding_id)
 SELECT f.id,w.id,COALESCE(NULLIF(w.name,''),t.name,'Workspace'),COALESCE(t.name,'Archived project'),owner.primary_email,o.observed_at,f.source,f.rule_id,` + ruleField + `,f.decision,f.state,g.peak,g.first_at,g.last_at,g.total,f.review_revision,COALESCE(f.predecessor_id,''),g.latest
 FROM groupset g JOIN security_findings f ON f.id=g.finding_id JOIN security_occurrences o ON o.cursor=g.latest
 JOIN workspaces w ON w.id=f.workspace_id JOIN users owner ON owner.id=o.owner_id LEFT JOIN project_templates t ON t.id=w.template_id ` + ruleJoin
	args := f.args
	if f.before > 0 && f.Finding == "" {
		args = append(args, f.before)
		query += fmt.Sprintf(" WHERE g.latest<$%d", len(args))
	}
	rows, err := tx.QueryContext(ctx, query+" ORDER BY g.latest DESC LIMIT "+strconv.Itoa(f.limit+1), args...)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	var last int64
	for rows.Next() {
		if len(p.Items) == f.limit {
			p.Next = cursor(f.ceiling, last)
			break
		}
		var a Alert
		var raw string
		var rank int
		if err = rows.Scan(&a.ID, &a.WorkspaceID, &a.WorkspaceName, &a.ProjectName, &a.OwnerEmail, &a.LatestObserved, &a.Source, &a.RuleID, &raw, &a.Decision, &a.State, &rank, &a.First, &a.Last, &a.Count, &a.Revision, &a.Predecessor, &last); err != nil {
			return p, err
		}
		a.Severity = []Severity{Low, Medium, High, Critical}[rank]
		a.RuleName = matchedRule(raw, a.RuleID).Name
		p.Items = append(p.Items, a)
	}
	if overview {
		p.Recent = p.Items
	}
	return p, rows.Err()
}

func ReadEvidence(ctx context.Context, tx *sql.Tx, f Filter) ([]Evidence, string, error) {
	// Related stages are context, never additional finding occurrences. Scope
	// by workspace, generation, policy, rule and explicit session together.
	finding := f.Finding
	f.Finding = ""
	if err := f.bound(ctx, tx); err != nil {
		return nil, "", err
	}
	if finding != "" {
		f.args = append(f.args, finding)
		f.where = append(f.where, fmt.Sprintf(`(o.finding_id=$%[1]d OR (o.source='prempti' AND o.kind IN ('request','outcome') AND o.session_ref IS NOT NULL AND EXISTS (
 SELECT 1 FROM security_occurrences match_event WHERE match_event.finding_id=$%[1]d AND match_event.workspace_id=o.workspace_id
 AND match_event.generation=o.generation AND match_event.revision=o.revision AND match_event.source=o.source
 AND match_event.rule_id=o.rule_id AND match_event.session_ref=o.session_ref)))`, len(f.args)))
	}
	if f.before > 0 {
		f.add("o.cursor", "<", f.before)
	}
	query := `SELECT o.id,o.received_at,o.observed_at,o.source,o.rule_id,` + ruleField + `,o.severity,o.kind,o.decision,o.phase,o.reason_code,o.resource_class,COALESCE(o.process_label,''),COALESCE(o.parent_label,''),COALESCE(o.session_ref,''),o.mode,o.revision,o.commit_id,o.cursor FROM security_occurrences o LEFT JOIN security_findings f ON o.finding_id=f.id ` + ruleJoin + " WHERE " + strings.Join(f.where, " AND ") + " ORDER BY o.cursor DESC LIMIT " + strconv.Itoa(f.limit+1)
	rows, err := tx.QueryContext(ctx, query, f.args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	items := []Evidence{}
	var last int64
	for rows.Next() {
		if len(items) == f.limit {
			return items, cursor(f.ceiling, last), nil
		}
		var e Evidence
		var raw string
		if err = rows.Scan(&e.ID, &e.Received, &e.Observed, &e.Source, &e.RuleID, &raw, &e.Severity, &e.Kind, &e.Decision, &e.Phase, &e.Reason, &e.Resource, &e.Process, &e.Parent, &e.Session, &e.Mode, &e.Revision, &e.Commit, &last); err != nil {
			return nil, "", err
		}
		rule := matchedRule(raw, e.RuleID)
		e.RuleName = rule.Name
		if finding != "" && e.Source == Prempti && e.Reason != "unmatched" {
			e.Tool, e.PolicyPath, e.PolicyAction = rule.Tool, rule.Path, rule.Action
		}
		items = append(items, e)
	}
	return items, "", rows.Err()
}

type Gap struct {
	Source  Source `json:"source"`
	Started string `json:"startedAt"`
	Ended   string `json:"endedAt,omitempty"`
	Reason  string `json:"reasonCode"`
}
type WorkspaceHealth struct {
	AgentRuleScope    []RuleScope       `json:"agentRuleScope,omitempty"`
	DesiredLabel      string            `json:"desiredLabel"`
	DesiredCommit     string            `json:"desiredCommit"`
	AppliedLabel      string            `json:"appliedLabel"`
	AppliedCommit     string            `json:"appliedCommit"`
	ConfirmedAt       string            `json:"confirmedAt"`
	ErrorCode         string            `json:"errorCode"`
	ErrorAt           string            `json:"errorAt"`
	ID                string            `json:"id"`
	Name              string            `json:"name"`
	ProjectID         string            `json:"projectId"`
	ProjectName       string            `json:"projectName"`
	Mode              Mode              `json:"mode"`
	Applied           Mode              `json:"appliedMode,omitempty"`
	Revision          int64             `json:"revision"`
	Rollout           string            `json:"rollout"`
	Runtime           string            `json:"runtimeStatus"`
	Agent             string            `json:"agentStatus"`
	AgentRulesPartial bool              `json:"agentRulesPartial"`
	Last              map[Source]string `json:"lastReceivedAt"`
	Dropped           int64             `json:"droppedCount"`
	Rejected          int64             `json:"rejectedCount"`
	Gaps              []Gap             `json:"gaps"`
}

// ReadHealth starts from workspaces, including those with no evidence.
func ReadHealth(ctx context.Context, tx *sql.Tx, f Filter, now time.Time) ([]WorkspaceHealth, error) {
	rows, err := tx.QueryContext(ctx, `SELECT w.id,COALESCE(NULLIF(w.name,''),t.name,'Workspace'),w.template_id,COALESCE(t.name,'Archived project'),w.generation,w.desired_state,
 COALESCE(d.mode,'off'),COALESCE(a.mode,''),COALESCE(d.revision,0),CASE WHEN w.desired_state<>'running' OR w.observed_state IN ('unreachable','stopped','failed') THEN 'offline' ELSE COALESCE(d.status,'updating') END,
 COALESCE(ds.label,''),COALESCE(ds.commit_id,''),COALESCE(cs.label,''),COALESCE(cs.commit_id,''),
 CASE WHEN a.mode IN ('monitor','enforce') AND COALESCE(cs.prempti_path,'')<>'' THEN cs.id ELSE '' END,COALESCE(c.catalog_version,''),COALESCE(d.confirmed_at,''),COALESCE(d.error_code,''),COALESCE(d.error_at,''),
 COALESCE(c.source,''),COALESCE(c.status,''),COALESCE(c.revision,0),COALESCE(c.last_received_at,''),COALESCE(c.last_probe_at,''),COALESCE(c.dropped_count,0),COALESCE(c.rejected_count,0)
 FROM workspaces w LEFT JOIN project_templates t ON t.id=w.template_id
 LEFT JOIN security_deployments d ON d.workspace_id=w.id AND d.generation=w.generation AND d.revision=(SELECT MAX(n.revision) FROM security_deployments n WHERE n.workspace_id=w.id AND n.generation=w.generation)
 LEFT JOIN security_deployments a ON a.workspace_id=w.id AND a.generation=w.generation AND a.revision=d.confirmed_revision
 LEFT JOIN security_snapshots ds ON ds.id=d.snapshot_id LEFT JOIN security_snapshots cs ON cs.id=a.snapshot_id
 LEFT JOIN security_coverage c ON c.workspace_id=w.id AND c.generation=w.generation
 WHERE ($1='' OR w.id=$1) AND ($2='' OR w.template_id=$2) AND w.desired_state<>'deleted' ORDER BY w.name,w.id`, f.Workspace, f.Project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []WorkspaceHealth{}
	type selection struct {
		snapshot string
		expanded bool
	}
	applied := map[string]selection{}
	indexes := map[string]int{}
	for rows.Next() {
		var w WorkspaceHealth
		var snapshot, catalog string
		var c Coverage
		var state, last, probe, reported string
		if err = rows.Scan(&w.ID, &w.Name, &w.ProjectID, &w.ProjectName, &c.Generation, &state, &w.Mode, &w.Applied, &w.Revision, &w.Rollout, &w.DesiredLabel, &w.DesiredCommit, &w.AppliedLabel, &w.AppliedCommit, &snapshot, &catalog, &w.ConfirmedAt, &w.ErrorCode, &w.ErrorAt, &c.Source, &reported, &c.ReportRevision, &last, &probe, &c.Dropped, &c.Rejected); err != nil {
			return nil, err
		}
		c.Mode, c.Running, c.ReportGeneration, c.Revision = w.Mode, state == "running", c.Generation, w.Revision
		i, ok := indexes[w.ID]
		if !ok {
			i = len(entries)
			indexes[w.ID] = i
			w.Agent = c.Status(now)
			w.Runtime = w.Agent
			w.Gaps = []Gap{}
			w.Last = map[Source]string{}
			entries = append(entries, w)
		}
		if snapshot != "" && c.Source == Prempti {
			applied[w.ID] = selection{snapshot, catalog == "2"}
		}
		row := &entries[i]
		if last != "" {
			row.Last[c.Source] = last
		}
		c.LastReceived, _ = time.Parse(time.RFC3339Nano, last)
		c.LastProbe, _ = time.Parse(time.RFC3339Nano, probe)
		row.Dropped += c.Dropped
		row.Rejected += c.Rejected
		if c.Source == Falco {
			row.Runtime = c.Status(now)
		} else if c.Source == Prempti {
			row.Agent = c.Status(now)
			// Only a fresh probe on this revision can establish readiness.
			// Healthy additionally requires an observed request.
			if row.Agent == "healthy" && reported == "unverified" {
				row.Agent = "ready"
			}
			if (row.Agent == "unverified" || row.Agent == "healthy") && c.Revision == c.ReportRevision && (reported == "unavailable" || reported == "degraded") {
				row.Agent = reported
			}
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	gaps, err := tx.QueryContext(ctx, `SELECT workspace_id,source,started_at,COALESCE(ended_at,''),reason_code FROM security_coverage_gaps WHERE ($1='' OR workspace_id=$1) ORDER BY started_at DESC`, f.Workspace)
	if err != nil {
		return nil, err
	}
	defer gaps.Close()
	for gaps.Next() {
		var id string
		var g Gap
		if err = gaps.Scan(&id, &g.Source, &g.Started, &g.Ended, &g.Reason); err != nil {
			return nil, err
		}
		if i, ok := indexes[id]; ok {
			entries[i].Gaps = append(entries[i].Gaps, g)
		}
	}
	entries = slices.DeleteFunc(entries, func(w WorkspaceHealth) bool {
		return f.Health != "" && f.Health != w.Agent && f.Health != w.Runtime || f.Rollout != "" && w.Rollout != f.Rollout
	})
	if err := gaps.Err(); err != nil {
		return nil, err
	}
	// Parse each distinct applied policy once per adapter. Never send
	// source YAML, condition text or raw tool data in management responses.
	scopes := map[selection][]RuleScope{}
	for i := range entries {
		row := &entries[i]
		key, ok := applied[row.ID]
		if !ok {
			continue
		}
		scope, found := scopes[key]
		if !found {
			var raw string
			if err := tx.QueryRowContext(ctx, "SELECT agent_json FROM security_snapshots WHERE id=$1", key.snapshot).Scan(&raw); err != nil {
				return nil, err
			}
			var rules []AgentRule
			if json.Unmarshal([]byte(raw), &rules) != nil {
				return nil, ErrSnapshot
			}
			scope = AnalyzePrempti(rules, key.expanded)
			scopes[key] = scope
		}
		row.AgentRuleScope = scope
		row.AgentRulesPartial = slices.ContainsFunc(scope, func(rule RuleScope) bool { return rule.Status == "partial" || rule.Status == "unsupported" })
	}
	return entries, nil
}
