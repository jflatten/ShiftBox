-- +goose Up
ALTER TABLE users ADD COLUMN dotfiles_repository_url TEXT;
ALTER TABLE workspaces ADD COLUMN dotfiles_repository_url TEXT;
ALTER TABLE workspaces ADD COLUMN dotfiles_outcome TEXT CHECK (dotfiles_outcome IN (
    'installed', 'cloned', 'skipped', 'access_failed', 'clone_failed',
    'install_failed', 'timed_out', 'interrupted', 'unsupported'
));

-- A personal attempt can finish even when project hooks fail before entry.
-- Keep its primary binding separate from the ordinary service admission receipt.
ALTER TABLE guest_dispatches ADD COLUMN dotfiles_container_id TEXT;

-- +goose Down
ALTER TABLE guest_dispatches DROP COLUMN dotfiles_container_id;
ALTER TABLE workspaces DROP COLUMN dotfiles_outcome;
ALTER TABLE workspaces DROP COLUMN dotfiles_repository_url;
ALTER TABLE users DROP COLUMN dotfiles_repository_url;
