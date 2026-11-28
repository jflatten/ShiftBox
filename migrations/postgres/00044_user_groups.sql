-- +goose Up
CREATE TABLE user_groups (
 id TEXT NOT NULL PRIMARY KEY,
 name TEXT NOT NULL CHECK (length(trim(name)) BETWEEN 1 AND 120),
 version BIGINT NOT NULL DEFAULT 1 CHECK (version > 0)
);
CREATE UNIQUE INDEX user_group_name ON user_groups(lower(name));

CREATE TABLE user_group_members (
 group_id TEXT NOT NULL REFERENCES user_groups(id) ON DELETE CASCADE,
 user_id TEXT NOT NULL REFERENCES users(id),
 PRIMARY KEY (group_id,user_id)
);
CREATE INDEX user_group_members_user ON user_group_members(user_id,group_id);

CREATE TABLE template_group_grants (
 template_id TEXT NOT NULL REFERENCES project_templates(id),
 group_id TEXT NOT NULL REFERENCES user_groups(id) ON DELETE CASCADE,
 can_launch INTEGER NOT NULL CHECK (can_launch = 1),
 project_secret_warning_ack_at TEXT NOT NULL,
 granted_by TEXT NOT NULL REFERENCES users(id),
 granted_at TEXT NOT NULL,
 revoked_at TEXT
);
CREATE UNIQUE INDEX one_active_template_group_grant
 ON template_group_grants(template_id,group_id) WHERE revoked_at IS NULL;
CREATE INDEX template_group_grants_group ON template_group_grants(group_id);

-- Resolve against current membership so changing a group also changes future
-- project launches and secret retrieval for workspaces already launched.
CREATE VIEW effective_template_launch_grants AS
 SELECT template_id,user_id FROM template_grants WHERE can_launch=1 AND revoked_at IS NULL
 UNION
 SELECT g.template_id,m.user_id FROM template_group_grants g
 JOIN user_group_members m ON m.group_id=g.group_id
 WHERE g.can_launch=1 AND g.revoked_at IS NULL;

-- +goose Down
DROP VIEW effective_template_launch_grants;
DROP TABLE template_group_grants;
DROP TABLE user_group_members;
DROP TABLE user_groups;
