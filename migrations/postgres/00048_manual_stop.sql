-- +goose Up
ALTER TABLE workspaces ADD COLUMN automatic_start_blocked INTEGER NOT NULL DEFAULT 0 CHECK (automatic_start_blocked IN (0,1));
ALTER TABLE workspaces ADD COLUMN last_manual_stop_version BIGINT NOT NULL DEFAULT 0 CHECK (last_manual_stop_version >= 0);

-- Recover explicit stop intent only when the latest power history for this
-- retained generation unambiguously identifies a manual stop.
WITH power_history AS (
    SELECT o.workspace_id, o.originating_action,
           DENSE_RANK() OVER (PARTITION BY o.workspace_id ORDER BY RTRIM(o.created_at,'Z') DESC) AS recency
    FROM operations o JOIN workspaces w ON w.id=o.workspace_id AND w.generation=o.generation
    WHERE w.desired_state='stopped' AND o.type IN ('start','stop','provision')
)
UPDATE workspaces SET automatic_start_blocked=1, last_manual_stop_version=version
WHERE id IN (
    SELECT workspace_id FROM power_history WHERE recency=1 GROUP BY workspace_id
    HAVING MIN(CASE WHEN originating_action IN ('workspace.stop','workspace.stop_deployment') THEN 1 ELSE 0 END)=1
);

-- +goose Down
ALTER TABLE workspaces DROP COLUMN last_manual_stop_version;
ALTER TABLE workspaces DROP COLUMN automatic_start_blocked;
