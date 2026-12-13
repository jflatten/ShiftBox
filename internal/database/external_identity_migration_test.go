package database

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// TestExternalIdentityMigration upgrades real version-50 records on both stores.
// An installed connector must keep its identity namespace and sessions across upgrade.
func TestExternalIdentityMigration(t *testing.T) {
	for _, profile := range []string{"sqlite", "postgres"} {
		for _, state := range []string{"active", "absent"} {
			t.Run(profile+"/"+state, func(t *testing.T) {
				ctx := t.Context()
				db := claudeMigrationDB(t, profile)
				migrator, err := migrationProvider(db, profile)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := migrator.UpTo(ctx, 50); err != nil {
					t.Fatal(err)
				}
				exec := func(query string, args ...any) {
					t.Helper()
					if _, err := db.ExecContext(ctx, query, args...); err != nil {
						t.Fatalf("migration fixture %s: %v", query, err)
					}
				}
				const installation = "00000000-0000-4000-8000-000000000051"
				exec(`INSERT INTO installations(id,state,organization_name,data_profile,management_origin,ide_host_pattern,
					preview_host_pattern,active_release,min_guest_release,created_at,updated_at,version,external_auth_interval_seconds)
					VALUES($1,'active','Example',$2,'https://example.test','ide.test','preview.test','r','r','now','now',1,3600)`, installation, profile)
				exec("INSERT INTO protected_values(id,value_json) VALUES('secret','encrypted-value')")
				exec(`INSERT INTO users(id,primary_email,role,membership_state,credential_mode,created_by,created_at,updated_at,version)
					VALUES('admin','admin@example.test','administrator','active','local','setup','now','now',1)`)
				const session = `INSERT INTO sessions(id,token_digest,user_id,mode,csrf_digest,authenticated_at,external_authorized_at,expires_at)
					VALUES($1,$2,$3,'normal',$2,'now',$4,'later')`
				exec(session, "local-session", strings.Repeat("a", 64), "admin", nil)
				if state == "active" {
					exec(`INSERT INTO external_connector VALUES($1,'https://issuer.test','legacy','legacy-dex')`, installation)
					for _, member := range []string{"active", "pending"} {
						exec(`INSERT INTO users(id,primary_email,role,membership_state,credential_mode,created_by,created_at,updated_at,version)
							VALUES($1,'person@example.test','member',$1,'external','setup','now','now',1)`, member)
						exec(`INSERT INTO identity_bindings(id,user_id,issuer,subject,connector_id,linked_by,linked_at)
							VALUES($1,$2,'https://issuer.test',$2,'legacy','admin','now')`, "binding-"+member, member)
					}
					exec(session, "external-session", strings.Repeat("b", 64), "active", "2026-12-01T10:00:00Z")
					exec(session, "helper-session", strings.Repeat("d", 64), "active", "2026-12-01T10:00:00Z")
					exec("UPDATE users SET external_authorized_at='2026-12-01T11:00:00Z' WHERE id='active'")
					exec(`INSERT INTO helper_devices(session_id,label,refresh_digest,access_expires_at,last_used_at)
						VALUES('helper-session','Laptop','refresh','later','now')`)
					// An upstream session without a matching binding needs a fresh sign-in.
					exec(session, "unbound-session", strings.Repeat("c", 64), "admin", "authorized")
				}
				if err := Migrate(ctx, db, profile); err != nil {
					t.Fatal(err)
				}
				value := func(query string, want string) {
					t.Helper()
					var got string
					if err := db.QueryRowContext(ctx, query).Scan(&got); err != nil || got != want {
						t.Fatalf("%s = %q, %v; want %q", query, got, err, want)
					}
				}
				value("SELECT auth_method FROM sessions WHERE id='local-session' AND revoked_at IS NULL", "local")
				value("SELECT value_json FROM protected_values WHERE id='secret'", "encrypted-value")
				value("SELECT external_auth_interval_seconds FROM installations", "3600")
				value("SELECT COUNT(*) FROM external_draft", "0")
				if state == "active" {
					value(`SELECT label FROM external_connector WHERE kind='oidc' AND issuer='https://issuer.test' AND connector_id='legacy'
						AND dex_id='legacy-dex' AND revision=1`, "Organization")
					value(`SELECT binding_id FROM sessions WHERE id='external-session' AND auth_method='external'
						AND external_authorized_at='2026-12-01T10:00:00Z' AND revoked_at IS NULL`, "binding-active")
					value("SELECT external_authorized_at FROM sessions WHERE id='helper-session' AND binding_id='binding-active'", "2026-12-01T11:00:00Z")
					var revokedAt string
					err := db.QueryRowContext(ctx, "SELECT revoked_at FROM sessions WHERE id='unbound-session' AND auth_method='external'").Scan(&revokedAt)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := time.Parse(time.RFC3339Nano, revokedAt); err != nil {
						t.Fatalf("unbound session revocation = %q, want timestamp readable by session lookup: %v", revokedAt, err)
					}
					value("SELECT membership_state FROM users WHERE id='pending'", "pending")
					value("SELECT subject FROM identity_bindings WHERE id='binding-pending' AND user_id='pending'", "pending")
				} else {
					value("SELECT COUNT(*) FROM external_connector", "0")
				}

				const draft = `INSERT INTO external_draft(installation_id,revision,kind,label,issuer,domain,tenant_id,client_id,secret_id,interval_seconds)
					VALUES($1,1,'oidc','Example','https://issuer.test','','','client',$2,14400)`
				exec(draft, installation, "secret")
				for _, bad := range []string{
					"UPDATE external_draft SET secret_id='missing'",
					"UPDATE external_draft SET revision=0",
					"UPDATE external_draft SET interval_seconds=0",
					"UPDATE external_draft SET kind='unknown'",
					"INSERT INTO external_draft SELECT * FROM external_draft",
				} {
					if _, err := db.ExecContext(ctx, bad); err == nil {
						t.Errorf("%s succeeded; want constraint failure", bad)
					}
				}
				exec("DROP TABLE external_draft")
				if err := CheckSchema(ctx, db, profile); !errors.Is(err, ErrSchemaDrift) {
					t.Errorf("CheckSchema after loss of draft table = %v, want ErrSchemaDrift", err)
				}
			})
		}
	}
}
