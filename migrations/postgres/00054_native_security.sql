-- +goose Up
-- Legacy pins have two empty paths. New pins identify a distinct file pair
-- at the same commit without rewriting any historical deployments.
ALTER TABLE security_snapshots
 DROP CONSTRAINT security_snapshots_repository_commit_id_key,
 ADD COLUMN falco_path TEXT NOT NULL DEFAULT '',
 ADD COLUMN prempti_path TEXT NOT NULL DEFAULT '',
 ADD CHECK ((falco_path = '' AND prempti_path = '') OR
            (falco_path <> '' AND prempti_path <> '' AND falco_path <> prempti_path));

-- Index only compact lookup keys. Equality is always checked against the
-- full ordered paths on read. SHA-256 of the documents protects integrity.
CREATE UNIQUE INDEX security_snapshot_selection ON security_snapshots
 (repository, commit_id, md5(falco_path), md5(prempti_path));

ALTER TABLE security_settings
 DROP CONSTRAINT security_settings_repository_auth_check,
 ADD CHECK (repository_auth IN ('none','manual','github_app','bitbucket'));
