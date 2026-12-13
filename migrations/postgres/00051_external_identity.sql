-- +goose Up
-- A previously configured upstream retains its issuer, public namespace and Dex ID.
ALTER TABLE external_connector ADD COLUMN kind TEXT NOT NULL DEFAULT 'oidc' CHECK (kind IN ('oidc','google','microsoft'));
ALTER TABLE external_connector ADD COLUMN label TEXT NOT NULL DEFAULT 'Organization' CHECK (length(trim(label)) > 0);
ALTER TABLE external_connector ADD COLUMN domain TEXT NOT NULL DEFAULT '';
ALTER TABLE external_connector ADD COLUMN tenant_id TEXT NOT NULL DEFAULT '';
ALTER TABLE external_connector ADD COLUMN client_id TEXT NOT NULL DEFAULT '';
ALTER TABLE external_connector ADD COLUMN revision BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0);

CREATE TABLE external_draft (
    installation_id TEXT PRIMARY KEY NOT NULL REFERENCES installations(id),
    revision BIGINT NOT NULL CHECK (revision > 0),
    kind TEXT NOT NULL CHECK (kind IN ('oidc','google','microsoft')),
    label TEXT NOT NULL CHECK (length(trim(label)) > 0),
    issuer TEXT NOT NULL CHECK (length(trim(issuer)) > 0),
    domain TEXT NOT NULL DEFAULT '',
    tenant_id TEXT NOT NULL DEFAULT '',
    client_id TEXT NOT NULL CHECK (length(trim(client_id)) > 0),
    secret_id TEXT NOT NULL REFERENCES protected_values(id),
    interval_seconds BIGINT NOT NULL CHECK (interval_seconds > 0),
    dex_id TEXT NOT NULL DEFAULT '',
    test_id TEXT NOT NULL DEFAULT '',
    test_status TEXT NOT NULL DEFAULT 'untested' CHECK (test_status IN ('untested','testing','passed','failed')),
    test_account TEXT NOT NULL DEFAULT '',
    tested_at TEXT NOT NULL DEFAULT ''
);

ALTER TABLE users ADD COLUMN identity_provider TEXT NOT NULL DEFAULT '';
UPDATE users SET identity_provider='oidc' WHERE credential_mode='external';

ALTER TABLE sessions ADD COLUMN auth_method TEXT NOT NULL DEFAULT 'local' CHECK (auth_method IN ('local','external'));
ALTER TABLE sessions ADD COLUMN binding_id TEXT NOT NULL DEFAULT '';
-- Prefer explicit upstream evidence, including an old helper session, over account capability.
UPDATE sessions SET auth_method='external'
WHERE external_authorized_at IS NOT NULL OR EXISTS (
    SELECT 1 FROM users WHERE users.id=sessions.user_id AND users.credential_mode='external'
);
-- Only an unambiguous binding on the active authority may renew an old external session.
UPDATE sessions SET binding_id=COALESCE((
    SELECT min(b.id) FROM identity_bindings b
    JOIN external_connector c ON b.connector_id=c.connector_id AND b.issuer=c.issuer
    WHERE b.user_id=sessions.user_id HAVING count(*)=1
),'') WHERE auth_method='external';
-- Old device sessions renewed against the user's last upstream acceptance.
-- Preserve that clock only for devices whose original authority can be recovered.
UPDATE sessions SET external_authorized_at=(
    SELECT u.external_authorized_at FROM users u WHERE u.id=sessions.user_id
)
WHERE auth_method='external' AND binding_id<>'' AND revoked_at IS NULL
    AND EXISTS (SELECT 1 FROM helper_devices d WHERE d.session_id=sessions.id)
    AND EXISTS (SELECT 1 FROM users u WHERE u.id=sessions.user_id
        AND u.external_authorized_at IS NOT NULL
        AND (sessions.external_authorized_at IS NULL OR u.external_authorized_at>sessions.external_authorized_at));
UPDATE sessions SET revoked_at=to_char(CURRENT_TIMESTAMP AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),revocation_reason='external_identity_unconfirmed'
WHERE auth_method='external' AND binding_id='' AND revoked_at IS NULL;

-- +goose Down
ALTER TABLE sessions DROP COLUMN binding_id;
ALTER TABLE sessions DROP COLUMN auth_method;
ALTER TABLE users DROP COLUMN identity_provider;
DROP TABLE external_draft;
ALTER TABLE external_connector DROP COLUMN revision;
ALTER TABLE external_connector DROP COLUMN client_id;
ALTER TABLE external_connector DROP COLUMN tenant_id;
ALTER TABLE external_connector DROP COLUMN domain;
ALTER TABLE external_connector DROP COLUMN label;
ALTER TABLE external_connector DROP COLUMN kind;
