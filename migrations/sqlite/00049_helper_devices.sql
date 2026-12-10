-- +goose Up
-- Each device owns one revocable session, without a usable management cookie.
CREATE TABLE helper_devices (
 session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
 label TEXT NOT NULL,
 refresh_digest TEXT NOT NULL UNIQUE,
 previous_refresh_digest TEXT NOT NULL DEFAULT '',
 access_expires_at TEXT NOT NULL,
 last_used_at TEXT NOT NULL
);
-- An access token stays valid until its original deadline across normal rotations.
CREATE TABLE helper_access_tokens (
 digest TEXT PRIMARY KEY,
 session_id TEXT NOT NULL REFERENCES helper_devices(session_id) ON DELETE CASCADE,
 expires_at TEXT NOT NULL
);
CREATE INDEX helper_access_tokens_by_device ON helper_access_tokens(session_id, expires_at);
-- Keep spent verifiers as replay evidence for the lifetime of the grant.
CREATE TABLE helper_refresh_tokens (
 digest TEXT PRIMARY KEY,
 session_id TEXT NOT NULL REFERENCES helper_devices(session_id) ON DELETE CASCADE
);
CREATE INDEX helper_refresh_tokens_by_device ON helper_refresh_tokens(session_id);

-- +goose Down
DELETE FROM sessions WHERE id IN (SELECT session_id FROM helper_devices);
DROP TABLE helper_access_tokens;
DROP TABLE helper_refresh_tokens;
DROP TABLE helper_devices;
