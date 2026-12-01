-- +goose Up
ALTER TABLE installations ADD COLUMN claude_code_enabled INTEGER NOT NULL DEFAULT 0 CHECK (claude_code_enabled IN (0,1));
ALTER TABLE installations ADD COLUMN claude_code_version BIGINT NOT NULL DEFAULT 1 CHECK (typeof(claude_code_version) = 'integer' AND claude_code_version > 0);

-- +goose Down
ALTER TABLE installations DROP COLUMN claude_code_version;
ALTER TABLE installations DROP COLUMN claude_code_enabled;
