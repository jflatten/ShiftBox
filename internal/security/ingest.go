package security

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

type issuedPolicy struct {
	Mode          Mode
	Commit, State string
	Confirmed     sql.NullInt64
	Runtime       []RuntimeRule
	Agent         []AgentRule
}

func readPolicy(ctx context.Context, tx *sql.Tx, id string, gen, rev int64) (issuedPolicy, error) {
	var p issuedPolicy
	var runtime, agent string
	err := tx.QueryRowContext(ctx, `SELECT d.mode,s.commit_id,d.status,d.confirmed_revision,s.runtime_json,s.agent_json
 FROM security_deployments d JOIN security_snapshots s ON d.snapshot_id=s.id
 WHERE d.workspace_id=$1 AND d.generation=$2 AND d.revision=$3 AND d.mode<>'off'
 AND (d.confirmed_revision=d.revision OR (d.status='updating' AND d.confirmed_revision IS NULL AND NOT EXISTS
 (SELECT 1 FROM security_deployments n WHERE n.workspace_id=d.workspace_id AND n.generation=d.generation AND (n.revision>d.revision OR n.confirmed_revision IS NOT NULL))))`, id, gen, rev).Scan(&p.Mode, &p.Commit, &p.State, &p.Confirmed, &runtime, &agent)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrConflict
	}
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal([]byte(runtime), &p.Runtime); err != nil {
		return p, err
	}
	return p, json.Unmarshal([]byte(agent), &p.Agent)
}

// Only matched decisions and runtime evidence create alerts. Requests and
// native outcomes stay separate even if their session reference is identical.
func (p issuedPolicy) match(e Event) (Severity, bool, error) {
	if !p.Confirmed.Valid && (e.Source != Falco || e.Phase != Setup && e.Phase != Rebuild) {
		return "", false, ErrConflict
	}
	// A kernel observation cannot identify an agent session. Agent stages
	// are admitted independently and never linked by their receipt order.
	if e.Source == Falco && e.SessionRef != "" || e.Source == Prempti && e.Phase != Interactive {
		return "", false, ErrConflict
	}
	if e.Source == Falco {
		for _, r := range p.Runtime {
			if !r.Disabled && r.ID == e.RuleID && r.Match == e.ReasonCode {
				return r.Severity, true, nil
			}
		}
		return "", false, ErrConflict
	}
	if e.ReasonCode == "unmatched" && e.RuleID == "unmatched" && (e.Kind != PolicyDecision || e.Decision == Defer) {
		return Low, false, nil
	}
	for _, r := range p.Agent {
		if r.Disabled || r.ID != e.RuleID {
			continue
		}
		reason, resource := "review_write", "file"
		if r.Tool == "" {
			reason, resource = "native_agent", "tool"
		} else if r.Tool == "Edit" {
			reason = "protected_edit"
			if strings.HasPrefix(r.Path, ".github/workflows/") {
				resource = "workflow"
			}
		}
		if e.ReasonCode != reason || e.ResourceClass != resource {
			return "", false, ErrConflict
		}
		want := r.Action
		if p.Mode == Monitor {
			if r.Action == Deny {
				want = WouldBlock
			} else if r.Action == Ask {
				want = WouldAsk
			}
		}
		if e.Kind == PolicyDecision && e.Decision != want {
			return "", false, ErrConflict
		}
		return r.Severity, e.Kind == PolicyDecision, nil
	}
	return "", false, ErrConflict
}

func Ingest(ctx context.Context, db *sql.DB, id string, gen int64, events []Event, now time.Time) ([]string, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	ids, err := IngestTx(ctx, tx, id, gen, events, now)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err

	}
	return ids, nil
}

// IngestTx shares the guest authentication transaction. Callers must discard
// all acknowledgements if commit fails.
func IngestTx(ctx context.Context, tx *sql.Tx, id string, gen int64, events []Event, now time.Time) ([]string, error) {
	if len(events) == 0 || len(events) > 100 {
		return nil, ErrConflict
	}
	owner, project, err := lockWorkspace(ctx, tx, id, gen)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(events))
	policies := map[int64]issuedPolicy{}
	for i, e := range events {
		e.ObservedAt = e.ObservedAt.UTC()
		raw, err := json.Marshal(e)
		if err != nil {
			return nil, ErrConflict
		}
		if _, err = ParseEvent(raw); err != nil {
			return nil, ErrConflict
		}
		hash := sha256.Sum256(raw)
		digest := hex.EncodeToString(hash[:])
		ids[i] = e.SourceEventID
		var prior string
		err = tx.QueryRowContext(ctx, `SELECT safe_digest FROM security_occurrences WHERE workspace_id=$1 AND generation=$2 AND source=$3 AND source_event_id=$4`, id, gen, e.Source, e.SourceEventID).Scan(&prior)
		if err == nil {
			if prior != digest {
				return nil, ErrConflict
			}
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		p, ok := policies[e.Revision]
		if !ok {
			p, err = readPolicy(ctx, tx, id, gen, e.Revision)
			if err != nil {
				return nil, err
			}
			policies[e.Revision] = p
		}
		severity, alert, err := p.match(e)
		if err != nil {
			return nil, err
		}
		var finding any
		if alert {
			finding, err = groupFinding(ctx, tx, id, e, severity, stamp(now))
			if err != nil {
				return nil, err
			}
		}
		occurrence := uuid.NewString()
		_, err = tx.ExecContext(ctx, `INSERT INTO security_occurrences(id,received_at,observed_at,workspace_id,owner_id,project_id,generation,source,source_event_id,rule_id,severity,decision,kind,revision,mode,commit_id,phase,process_label,parent_label,session_ref,reason_code,resource_class,finding_id,safe_digest)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,NULLIF($18,''),NULLIF($19,''),NULLIF($20,''),$21,$22,$23,$24)`, occurrence, stamp(now), stamp(e.ObservedAt), id, owner, project, gen, e.Source, e.SourceEventID, e.RuleID, severity, e.Decision, e.Kind, e.Revision, p.Mode, p.Commit, e.Phase, e.Process, e.Parent, e.SessionRef, e.ReasonCode, e.ResourceClass, finding, digest)
		if err != nil {
			return nil, err
		}
		if alert {
			record := exportRecord{Occurrence: occurrence, Finding: finding.(string), Workspace: id, Project: project, Source: string(e.Source), Rule: e.RuleID, Decision: string(e.Decision), Mode: string(p.Mode), Commit: p.Commit, Phase: string(e.Phase), Reason: e.ReasonCode, Resource: e.ResourceClass, Severity: string(severity), Observed: e.ObservedAt, Received: now}
			if err = admit(ctx, tx, record); err != nil {
				return nil, err
			}
		}
	}
	return ids, nil
}
