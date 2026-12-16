-- +goose Up
-- One control plane per database. A pin remains meaningful after a Git ref moves.
CREATE TABLE security_snapshots (
 id TEXT NOT NULL PRIMARY KEY,
 repository TEXT NOT NULL CHECK (length(trim(repository)) > 0),
 commit_id TEXT NOT NULL CHECK (length(commit_id) IN (40,64) AND commit_id NOT GLOB '*[^0-9a-f]*'),
 label TEXT NOT NULL,
 manifest_version BIGINT NOT NULL CHECK (manifest_version = 1),
 runtime_json TEXT NOT NULL CHECK (json_type(runtime_json) = 'array'),
 agent_json TEXT NOT NULL CHECK (json_type(agent_json) = 'array'),
 digest TEXT NOT NULL CHECK (length(digest) = 64 AND digest NOT GLOB '*[^0-9a-f]*'),
 validator_version TEXT NOT NULL,
 validated_at TEXT NOT NULL,
 UNIQUE (repository,commit_id),
 UNIQUE (id,repository)
);

CREATE TABLE security_settings (
 singleton INTEGER NOT NULL PRIMARY KEY CHECK (singleton = 1),
 revision BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0),
 repository TEXT,
 repository_auth TEXT NOT NULL DEFAULT 'none' CHECK (repository_auth IN ('none','manual','github_app')),
 credential_id TEXT REFERENCES protected_values(id),
 default_mode TEXT NOT NULL DEFAULT 'off' CHECK (default_mode IN ('off','monitor','enforce')),
 snapshot_id TEXT,
 history_days BIGINT NOT NULL DEFAULT 30 CHECK (history_days > 0),
 critical_notices INTEGER NOT NULL DEFAULT 0 CHECK (critical_notices IN (0,1)),
 rollout_held INTEGER NOT NULL DEFAULT 0 CHECK (rollout_held IN (0,1)),
 CHECK (repository IS NOT NULL OR (snapshot_id IS NULL AND credential_id IS NULL)),
 CHECK (default_mode = 'off' OR snapshot_id IS NOT NULL),
 FOREIGN KEY (snapshot_id,repository) REFERENCES security_snapshots(id,repository),
 UNIQUE (singleton,history_days)
);
INSERT INTO security_settings(singleton) VALUES(1);

CREATE TABLE security_project_policies (
 project_id TEXT NOT NULL PRIMARY KEY REFERENCES project_templates(id),
 mode TEXT CHECK (mode IN ('off','monitor','enforce')),
 snapshot_id TEXT REFERENCES security_snapshots(id),
 revision BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0),
 CHECK (mode IS NOT NULL OR snapshot_id IS NOT NULL)
);

-- Retain each issued tuple. Last confirmation references the exact historical
-- revision so the previous mode and snapshot survive a failed replacement.
CREATE TABLE security_deployments (
 workspace_id TEXT NOT NULL REFERENCES workspaces(id),
 generation BIGINT NOT NULL CHECK (generation > 0),
 revision BIGINT NOT NULL CHECK (revision > 0),
 mode TEXT NOT NULL CHECK (mode IN ('off','monitor','enforce')),
 snapshot_id TEXT REFERENCES security_snapshots(id),
 status TEXT NOT NULL CHECK (status IN ('current','updating','failed','offline')),
 issued_at TEXT NOT NULL,
 confirmed_revision BIGINT CHECK (confirmed_revision <= revision),
 confirmed_at TEXT,
 error_code TEXT,
 error_at TEXT,
 PRIMARY KEY (workspace_id,generation,revision),
 FOREIGN KEY (workspace_id,generation,confirmed_revision) REFERENCES security_deployments(workspace_id,generation,revision),
 CHECK (mode = 'off' OR snapshot_id IS NOT NULL),
 CHECK ((confirmed_revision IS NULL) = (confirmed_at IS NULL)),
 CHECK (status <> 'current' OR (confirmed_revision IS NOT NULL AND confirmed_revision = revision))
);

CREATE TABLE security_coverage (
 revision BIGINT CHECK (revision > 0),
 workspace_id TEXT NOT NULL REFERENCES workspaces(id),
 generation BIGINT NOT NULL CHECK (generation > 0),
 source TEXT NOT NULL CHECK (source IN ('falco','prempti')),
 status TEXT NOT NULL CHECK (status IN ('disabled','inactive','unverified','healthy','degraded','unavailable')),
 engine_version TEXT,
 catalog_version TEXT,
 tools_json TEXT NOT NULL DEFAULT '[]' CHECK (json_type(tools_json) = 'array'),
 actions_json TEXT NOT NULL DEFAULT '[]' CHECK (json_type(actions_json) = 'array'),
 last_probe_at TEXT,
 last_received_at TEXT,
 dropped_count BIGINT NOT NULL DEFAULT 0 CHECK (dropped_count >= 0),
 rejected_count BIGINT NOT NULL DEFAULT 0 CHECK (rejected_count >= 0),
 PRIMARY KEY (workspace_id,generation,source)
);
CREATE TABLE security_coverage_gaps (
 id TEXT NOT NULL PRIMARY KEY,
 workspace_id TEXT NOT NULL,
 generation BIGINT NOT NULL,
 source TEXT NOT NULL,
 started_at TEXT NOT NULL,
 ended_at TEXT CHECK (ended_at IS NULL OR ended_at >= started_at),
 reason_code TEXT NOT NULL,
 FOREIGN KEY (workspace_id,generation,source) REFERENCES security_coverage(workspace_id,generation,source)
);
CREATE INDEX security_gap_history ON security_coverage_gaps(workspace_id,generation,source,started_at);

CREATE TABLE security_findings (
 id TEXT NOT NULL PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspaces(id),
 source TEXT NOT NULL CHECK (source IN ('falco','prempti')),
 rule_id TEXT NOT NULL CHECK (length(rule_id) > 0),
 decision TEXT NOT NULL CHECK (decision IN ('detected','would_block','would_ask','deny','ask','defer','approved','denied','unknown')),
 first_received_at TEXT NOT NULL,
 last_received_at TEXT NOT NULL CHECK (last_received_at >= first_received_at),
 peak_severity TEXT NOT NULL CHECK (peak_severity IN ('low','medium','high','critical')),
 state TEXT NOT NULL DEFAULT 'open' CHECK (state IN ('open','under_review','resolved')),
 assignee_id TEXT REFERENCES users(id),
 predecessor_id TEXT REFERENCES security_findings(id) ON DELETE SET NULL,
 first_critical_at TEXT,
 review_revision BIGINT NOT NULL DEFAULT 1 CHECK (review_revision > 0),
 UNIQUE (id,workspace_id,source,rule_id,decision)
);
CREATE UNIQUE INDEX security_unresolved ON security_findings(workspace_id,source,rule_id,decision) WHERE state <> 'resolved';
CREATE INDEX security_predecessor ON security_findings(workspace_id,source,rule_id,decision,last_received_at) WHERE state = 'resolved';

-- Owner and template are immutable workspace identity, never report input.
CREATE UNIQUE INDEX security_workspace_identity ON workspaces(id,owner_user_id,template_id);
CREATE TABLE security_occurrences (
 cursor INTEGER PRIMARY KEY AUTOINCREMENT,
 id TEXT NOT NULL UNIQUE,
 received_at TEXT NOT NULL,
 observed_at TEXT NOT NULL,
 workspace_id TEXT NOT NULL,
 owner_id TEXT NOT NULL,
 project_id TEXT NOT NULL,
 generation BIGINT NOT NULL,
 source TEXT NOT NULL CHECK (source IN ('falco','prempti')),
 source_event_id TEXT NOT NULL CHECK (length(source_event_id) > 0),
 rule_id TEXT NOT NULL,
 severity TEXT NOT NULL CHECK (severity IN ('low','medium','high','critical')),
 decision TEXT NOT NULL CHECK (decision IN ('detected','would_block','would_ask','deny','ask','defer','approved','denied','unknown')),
 kind TEXT NOT NULL CHECK (kind IN ('runtime','request','decision','outcome')),
 revision BIGINT NOT NULL,
 mode TEXT NOT NULL CHECK (mode IN ('monitor','enforce')),
 commit_id TEXT NOT NULL CHECK (length(commit_id) IN (40,64) AND commit_id NOT GLOB '*[^0-9a-f]*'),
 phase TEXT NOT NULL CHECK (phase IN ('setup','rebuild','interactive','running')),
 process_label TEXT,
 parent_label TEXT,
 session_ref TEXT,
 reason_code TEXT NOT NULL,
 resource_class TEXT NOT NULL,
 finding_id TEXT,
 safe_digest TEXT NOT NULL CHECK (length(safe_digest) = 64 AND safe_digest NOT GLOB '*[^0-9a-f]*'),
 UNIQUE (workspace_id,generation,source,source_event_id),
 FOREIGN KEY (workspace_id,owner_id,project_id) REFERENCES workspaces(id,owner_user_id,template_id),
 FOREIGN KEY (workspace_id,generation,revision) REFERENCES security_deployments(workspace_id,generation,revision),
 FOREIGN KEY (finding_id,workspace_id,source,rule_id,decision) REFERENCES security_findings(id,workspace_id,source,rule_id,decision)
);
CREATE INDEX security_by_receipt ON security_occurrences(received_at,cursor);
CREATE INDEX security_by_workspace ON security_occurrences(workspace_id,received_at,cursor);
CREATE INDEX security_by_project ON security_occurrences(project_id,received_at,cursor);
CREATE INDEX security_by_source ON security_occurrences(source,received_at,cursor);
CREATE INDEX security_by_finding ON security_occurrences(finding_id,received_at,cursor);

CREATE TABLE security_reviews (
 id TEXT NOT NULL PRIMARY KEY,
 finding_id TEXT NOT NULL REFERENCES security_findings(id) ON DELETE CASCADE,
 actor_id TEXT NOT NULL REFERENCES users(id),
 created_at TEXT NOT NULL,
 change_type TEXT NOT NULL CHECK (change_type IN ('assignment','state','note','response')),
 old_state TEXT CHECK (old_state IN ('open','under_review')),
 new_state TEXT CHECK (new_state IN ('under_review','resolved')),
 old_assignee_id TEXT REFERENCES users(id),
 new_assignee_id TEXT REFERENCES users(id),
 note TEXT,
 resolution_code TEXT CHECK (resolution_code IN ('confirmed_security_incident','false_positive','expected_development_activity','accepted_risk','remediated')),
 operation_id TEXT REFERENCES operations(id),
 CHECK ((change_type = 'state') = (old_state IS NOT NULL AND new_state IS NOT NULL)),
 CHECK (old_state <> new_state),
 CHECK ((resolution_code IS NOT NULL) = (new_state IS NOT NULL AND new_state = 'resolved')),
 CHECK ((change_type = 'note') = (note IS NOT NULL)),
 CHECK ((change_type = 'response') = (operation_id IS NOT NULL))
);
CREATE INDEX security_review_history ON security_reviews(finding_id,created_at,id);
CREATE TABLE security_notice_intents (
 finding_id TEXT NOT NULL PRIMARY KEY REFERENCES security_findings(id) ON DELETE CASCADE,
 created_at TEXT NOT NULL,
 published_at TEXT
);

-- Rebuild child and parent together without disabling foreign keys.
ALTER TABLE notices RENAME TO notices_legacy;
ALTER TABLE notice_receipts RENAME TO notice_receipts_legacy;
CREATE TABLE notices (
 id TEXT NOT NULL PRIMARY KEY,
 severity TEXT NOT NULL CHECK (severity IN ('info','warning','critical')),
 title TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 120),
 body TEXT NOT NULL CHECK (length(body) BETWEEN 1 AND 4000),
 effective_at TEXT NOT NULL,
 expires_at TEXT CHECK (expires_at IS NULL OR expires_at > effective_at),
 created_by TEXT REFERENCES users(id),
 created_at TEXT NOT NULL,
 audience TEXT NOT NULL DEFAULT 'general',
 origin TEXT NOT NULL DEFAULT 'manual',
 finding_id TEXT UNIQUE REFERENCES security_findings(id) ON DELETE SET NULL,
 CHECK ((origin = 'manual' AND audience = 'general' AND created_by IS NOT NULL AND finding_id IS NULL)
     OR (origin = 'system' AND audience = 'admin' AND severity = 'critical'))
);
CREATE TABLE notice_receipts (
 notice_id TEXT NOT NULL REFERENCES notices(id),
 user_id TEXT NOT NULL REFERENCES users(id),
 read_at TEXT NOT NULL,
 dismissed_at TEXT,
 PRIMARY KEY (notice_id,user_id)
);
INSERT INTO notices(id,severity,title,body,effective_at,expires_at,created_by,created_at)
 SELECT id,severity,title,body,effective_at,expires_at,created_by,created_at FROM notices_legacy;
INSERT INTO notice_receipts SELECT notice_id,user_id,read_at,dismissed_at FROM notice_receipts_legacy;
DROP TABLE notice_receipts_legacy;
DROP TABLE notices_legacy;

-- Cascading the retention limit makes both settings writes enforce the same bound.
CREATE TABLE security_export_settings (
 singleton INTEGER NOT NULL PRIMARY KEY CHECK (singleton = 1),
 revision BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0),
 endpoint TEXT,
 endpoint_version BIGINT NOT NULL DEFAULT 1 CHECK (endpoint_version > 0),
 membership_revision BIGINT NOT NULL DEFAULT 1 CHECK (membership_revision > 0),
 enabled INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0,1)),
 dispatch_held INTEGER NOT NULL DEFAULT 0 CHECK (dispatch_held IN (0,1)),
 auth_kind TEXT NOT NULL DEFAULT 'none' CHECK (auth_kind IN ('none','bearer','headers','mtls')),
 credential_id TEXT REFERENCES protected_values(id),
 ca_id TEXT REFERENCES protected_values(id),
 certificate_expires_at TEXT,
 minimum_severity TEXT NOT NULL DEFAULT 'low' CHECK (minimum_severity IN ('low','medium','high','critical')),
 sources_json TEXT NOT NULL DEFAULT '[]' CHECK (json_type(sources_json) = 'array'),
 projects_json TEXT NOT NULL DEFAULT '[]' CHECK (json_type(projects_json) = 'array'),
 decisions_json TEXT NOT NULL DEFAULT '[]' CHECK (json_type(decisions_json) = 'array'),
 max_count BIGINT NOT NULL DEFAULT 1000 CHECK (max_count > 0),
 history_days BIGINT NOT NULL,
 max_age_seconds BIGINT NOT NULL DEFAULT 86400 CHECK (max_age_seconds BETWEEN 1 AND history_days * 86400),
 FOREIGN KEY (singleton,history_days) REFERENCES security_settings(singleton,history_days) ON UPDATE CASCADE,
 CHECK (enabled = 0 OR (endpoint IS NOT NULL AND substr(endpoint,1,8) = 'https://')),
 CHECK ((auth_kind = 'none') = (credential_id IS NULL))
);
INSERT INTO security_export_settings(singleton,history_days) SELECT singleton,history_days FROM security_settings;
CREATE TABLE security_pending_deliveries (
 occurrence_id TEXT NOT NULL PRIMARY KEY REFERENCES security_occurrences(id),
 payload_json TEXT NOT NULL CHECK (json_type(payload_json) = 'object'),
 endpoint_version BIGINT NOT NULL CHECK (endpoint_version > 0),
 created_at TEXT NOT NULL,
 next_attempt_at TEXT NOT NULL,
 attempt_count BIGINT NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
 claim_until TEXT,
 retry_after TEXT
);
CREATE INDEX security_delivery_due ON security_pending_deliveries(next_attempt_at,occurrence_id);
CREATE INDEX security_delivery_age ON security_pending_deliveries(created_at,occurrence_id);
CREATE TABLE security_delivery_health (
 singleton INTEGER NOT NULL PRIMARY KEY REFERENCES security_export_settings(singleton),
 last_success_at TEXT,
 next_retry_at TEXT,
 failure_code TEXT,
 capacity_losses BIGINT NOT NULL DEFAULT 0 CHECK (capacity_losses >= 0),
 expiry_losses BIGINT NOT NULL DEFAULT 0 CHECK (expiry_losses >= 0),
 rejection_losses BIGINT NOT NULL DEFAULT 0 CHECK (rejection_losses >= 0)
);
INSERT INTO security_delivery_health(singleton) VALUES(1);

-- A retry, review or rollout may add records but must never rewrite issued history.
-- +goose StatementBegin
CREATE TRIGGER immutable_security_snapshots BEFORE UPDATE ON security_snapshots
BEGIN
 SELECT RAISE(ABORT, 'security history is immutable');
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER immutable_security_deployments BEFORE UPDATE OF workspace_id,generation,revision,mode,snapshot_id,issued_at ON security_deployments
BEGIN
 SELECT RAISE(ABORT, 'security history is immutable');
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER immutable_security_reviews BEFORE UPDATE ON security_reviews
BEGIN
 SELECT RAISE(ABORT, 'security history is immutable');
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER immutable_security_pending_deliveries BEFORE UPDATE OF occurrence_id,payload_json,created_at ON security_pending_deliveries
BEGIN
 SELECT RAISE(ABORT, 'security history is immutable');
END;
-- +goose StatementEnd

-- +goose Down
-- Never convert administrator-only security notices to general announcements.
ALTER TABLE notices RENAME TO notices_security;
ALTER TABLE notice_receipts RENAME TO notice_receipts_security;
CREATE TABLE notices (
 id TEXT PRIMARY KEY,
 severity TEXT NOT NULL CHECK (severity IN ('info','warning','critical')),
 title TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 120),
 body TEXT NOT NULL CHECK (length(body) BETWEEN 1 AND 4000),
 effective_at TEXT NOT NULL,
 expires_at TEXT CHECK (expires_at IS NULL OR expires_at > effective_at),
 created_by TEXT NOT NULL REFERENCES users(id),
 created_at TEXT NOT NULL
);

CREATE TABLE notice_receipts (
 notice_id TEXT NOT NULL REFERENCES notices(id),
 user_id TEXT NOT NULL REFERENCES users(id),
 read_at TEXT NOT NULL,
 dismissed_at TEXT,
 PRIMARY KEY (notice_id,user_id)
);

INSERT INTO notices SELECT id,severity,title,body,effective_at,expires_at,created_by,created_at FROM notices_security WHERE origin='manual';
INSERT INTO notice_receipts SELECT r.notice_id,r.user_id,r.read_at,r.dismissed_at
 FROM notice_receipts_security r JOIN notices n ON n.id=r.notice_id;
DROP TABLE notice_receipts_security;
DROP TABLE notices_security;
DROP TABLE security_delivery_health;
DROP TABLE security_pending_deliveries;
DROP TABLE security_export_settings;
DROP TABLE security_notice_intents;
DROP TABLE security_reviews;
DROP TABLE security_occurrences;
DROP INDEX security_workspace_identity;
DROP TABLE security_findings;
DROP TABLE security_coverage_gaps;
DROP TABLE security_coverage;
DROP TABLE security_deployments;
DROP TABLE security_project_policies;
DROP TABLE security_settings;
DROP TABLE security_snapshots;
