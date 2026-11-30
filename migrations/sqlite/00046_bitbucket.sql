-- +goose Up
-- Recreate the table under its original name so the deferred current-revision
-- references on project_templates resolve again before this migration commits.
CREATE TEMP TABLE saved_template_revisions AS SELECT * FROM template_revisions;
DROP TABLE template_revisions;
CREATE TABLE template_revisions (
 template_id TEXT NOT NULL REFERENCES project_templates(id),
 revision BIGINT NOT NULL CHECK (revision > 0),
 repository_url TEXT NOT NULL CHECK (lower(substr(repository_url,1,19)) = 'https://github.com/' OR lower(substr(repository_url,1,22)) = 'https://bitbucket.org/'),
 repository_ref TEXT,
 -- Normalized repository-relative path
 devcontainer_path TEXT NOT NULL CHECK (length(devcontainer_path) > 0 AND substr(devcontainer_path,1,1) <> '/'),
 resource_profile_id TEXT NOT NULL REFERENCES resource_profiles(id),
 platform_artifact_id TEXT NOT NULL REFERENCES platform_artifacts(id),
 network_policy_id TEXT,
 -- References only; never plaintext values
 secret_names_json TEXT NOT NULL,
 created_by TEXT NOT NULL REFERENCES users(id),
 created_at TEXT NOT NULL,
 -- Composite immutable identity
 PRIMARY KEY (template_id, revision)
);

INSERT INTO template_revisions SELECT * FROM saved_template_revisions;
DROP TABLE saved_template_revisions;

-- +goose StatementBegin
CREATE TRIGGER immutable_template_revision BEFORE UPDATE ON template_revisions
BEGIN
 SELECT RAISE(ABORT, 'template revisions are immutable');
END;
-- +goose StatementEnd

CREATE TABLE bitbucket_registrations (
 installation_id TEXT PRIMARY KEY REFERENCES installations(id) ON DELETE CASCADE,
 client_id TEXT NOT NULL,
 nonce BYTEA,
 ciphertext BYTEA,
 version BIGINT NOT NULL
);
CREATE TABLE bitbucket_authorizations (
 installation_id TEXT NOT NULL REFERENCES installations(id) ON DELETE CASCADE,
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 state TEXT NOT NULL CHECK (state IN ('connected','refreshing','revoked','reconnect_required')),
 nonce BYTEA,
 ciphertext BYTEA,
 expires_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 version BIGINT NOT NULL,
 PRIMARY KEY(installation_id,user_id)
);
CREATE TABLE bitbucket_oauth_states (
 installation_id TEXT NOT NULL REFERENCES installations(id) ON DELETE CASCADE,
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 registration_version BIGINT NOT NULL,
 redirect_uri TEXT NOT NULL,
 digest TEXT NOT NULL UNIQUE,
 expires_at TEXT NOT NULL,
 used INTEGER NOT NULL CHECK (used IN (0,1)),
 PRIMARY KEY(installation_id,user_id)
);
