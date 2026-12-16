-- +goose Up
-- Replace parent tables atomically while retaining deployment, project,
-- credential and export references. Two empty paths identify a legacy pin.
PRAGMA defer_foreign_keys = ON;

CREATE TABLE security_snapshots_new (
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
 falco_path TEXT NOT NULL DEFAULT '',
 prempti_path TEXT NOT NULL DEFAULT '',
 CHECK ((falco_path = '' AND prempti_path = '') OR
        (falco_path <> '' AND prempti_path <> '' AND falco_path <> prempti_path)),
 UNIQUE (repository,commit_id,falco_path,prempti_path),
 UNIQUE (id,repository)
);

INSERT INTO security_snapshots_new
 (id,repository,commit_id,label,manifest_version,runtime_json,agent_json,digest,validator_version,validated_at)
SELECT id,repository,commit_id,label,manifest_version,runtime_json,agent_json,digest,validator_version,validated_at
FROM security_snapshots;

DROP TABLE security_snapshots;
ALTER TABLE security_snapshots_new RENAME TO security_snapshots;

-- +goose StatementBegin
CREATE TRIGGER immutable_security_snapshots BEFORE UPDATE ON security_snapshots
BEGIN
 SELECT RAISE(ABORT, 'security history is immutable');
END;
-- +goose StatementEnd

CREATE TABLE security_settings_new (
 singleton INTEGER NOT NULL PRIMARY KEY CHECK (singleton = 1),
 revision BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0),
 repository TEXT,
 repository_auth TEXT NOT NULL DEFAULT 'none' CHECK (repository_auth IN ('none','manual','github_app','bitbucket')),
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

INSERT INTO security_settings_new
SELECT singleton,revision,repository,repository_auth,credential_id,default_mode,snapshot_id,history_days,critical_notices,rollout_held
FROM security_settings;

DROP TABLE security_settings;
ALTER TABLE security_settings_new RENAME TO security_settings;

-- Verify the restored parent references before clearing temporary violations.
CREATE TEMP TABLE native_security_fk_check (violations INTEGER CHECK (violations = 0));
INSERT INTO native_security_fk_check SELECT count(*) FROM pragma_foreign_key_check;
DROP TABLE native_security_fk_check;
PRAGMA defer_foreign_keys = OFF;
