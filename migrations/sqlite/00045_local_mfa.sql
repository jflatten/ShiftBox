-- +goose Up
ALTER TABLE installations ADD COLUMN local_mfa_mode TEXT NOT NULL DEFAULT 'off' CHECK (local_mfa_mode IN ('off','required'));
ALTER TABLE installations ADD COLUMN local_mfa_version BIGINT NOT NULL DEFAULT 1 CHECK (local_mfa_version > 0);
ALTER TABLE users ADD COLUMN mfa_reset_pending INTEGER NOT NULL DEFAULT 0 CHECK (mfa_reset_pending IN (0,1));
ALTER TABLE users ADD COLUMN mfa_reset_at TEXT;
ALTER TABLE sessions ADD COLUMN local_totp_verified INTEGER NOT NULL DEFAULT 0 CHECK (local_totp_verified IN (0,1));

-- +goose Down
ALTER TABLE sessions DROP COLUMN local_totp_verified;
ALTER TABLE users DROP COLUMN mfa_reset_at;
ALTER TABLE users DROP COLUMN mfa_reset_pending;
ALTER TABLE installations DROP COLUMN local_mfa_version;
ALTER TABLE installations DROP COLUMN local_mfa_mode;
