-- +goose Up
ALTER TABLE template_revisions DROP CONSTRAINT template_revisions_repository_url_check;
ALTER TABLE template_revisions ADD CONSTRAINT template_revisions_repository_url_check CHECK (lower(substr(repository_url,1,19)) = 'https://github.com/' OR lower(substr(repository_url,1,22)) = 'https://bitbucket.org/');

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
