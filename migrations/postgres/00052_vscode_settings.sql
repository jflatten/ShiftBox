-- +goose Up
ALTER TABLE users ADD COLUMN vscode_settings TEXT;
-- Preserve the owner's settings for replays of the same guest operation.
ALTER TABLE guest_dispatches ADD COLUMN vscode_settings TEXT;

-- +goose Down
ALTER TABLE guest_dispatches DROP COLUMN vscode_settings;
ALTER TABLE users DROP COLUMN vscode_settings;
