package contract_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/identity"
	"github.com/jflatten/ShiftBox/internal/operation"
	"github.com/jflatten/ShiftBox/internal/provider"
	"github.com/jflatten/ShiftBox/internal/web"
)

const bitbucketLaunchRepo = "https://bitbucket.org/team/shared.git"

// Only the remote Bitbucket read is simulated. The route's final consent
// check uses the real registration, authorization and transaction.
type bitbucketLaunchSource struct {
	*identity.Bitbucket
	read func(context.Context, string, string) (int64, error)
}

func (s *bitbucketLaunchSource) AuthorizeProjectSource(ctx context.Context, owner, repository string) (int64, error) {
	return s.read(ctx, owner, repository)
}

// TestBitbucketLaunchAdmission requires the launching member's own read access
// before allocating a VM and reuses an accepted operation during an outage.
func TestBitbucketLaunchAdmission(t *testing.T) {
	db, source, launch := newBitbucketLaunch(t)
	for _, failure := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"missing private repository read", identity.ErrBitbucketRepositoryDenied, 403, "git.repository_denied"},
		{"public repository without consent", identity.ErrBitbucketReconnect, 409, "git.reconnect_required"},
		{"disabled installation", identity.ErrBitbucketDisabled, 503, "git.unavailable"},
		{"temporary provider outage", identity.ErrBitbucketUnavailable, 502, "git.validation_unavailable"},
	} {
		t.Run(failure.name, func(t *testing.T) {
			source.read = func(_ context.Context, owner, repository string) (int64, error) {
				if owner != "member" || repository != bitbucketLaunchRepo {
					t.Errorf("Bitbucket read used owner %q and repository %q, want launching member and saved project", owner, repository)
				}
				return 0, failure.err
			}
			checkBitbucketLaunchDenial(t, db, launch(), failure.status, failure.code)
		})
	}
	source.read = func(ctx context.Context, owner, repository string) (int64, error) {
		// With one SQLite connection, this read could not finish before its
		// timeout if the management route held an open admission transaction.
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		var version int64
		err := db.QueryRowContext(ctx, "SELECT version FROM bitbucket_authorizations WHERE user_id=$1", owner).Scan(&version)
		return version, err
	}
	accepted := launch()
	var op operation.Operation
	if err := json.Unmarshal(accepted.Body.Bytes(), &op); err != nil || accepted.Code != http.StatusAccepted || op.WorkspaceID == nil || op.ID == "" {
		t.Fatalf("Bitbucket launch = %d %s, %v, want accepted workspace operation", accepted.Code, accepted.Body, err)
	}
	source.read = func(context.Context, string, string) (int64, error) {
		t.Error("replay queried offline Bitbucket for an already committed launch")
		return 0, identity.ErrBitbucketUnavailable
	}
	replayed := launch()
	if replayed.Code != http.StatusAccepted || replayed.Body.String() != accepted.Body.String() {
		t.Fatalf("Bitbucket launch replay = %d %s, want original %s", replayed.Code, replayed.Body, accepted.Body)
	}
	checkBitbucketAllocations(t, db, 1)
}

// TestBitbucketLaunchRechecksAuthority changes local authority while the
// provider check is in flight. An old read receipt must never create a VM.
func TestBitbucketLaunchRechecksAuthority(t *testing.T) {
	for _, change := range []struct {
		name, mutation string
		status         int
		code           string
	}{
		{"membership disabled", "UPDATE users SET membership_state='disabled' WHERE id='member'", 401, "auth.required"},
		{"project grant revoked", "UPDATE template_grants SET revoked_at='now' WHERE user_id='member'", 403, "auth.forbidden"},
		{"owner disconnected", "UPDATE bitbucket_authorizations SET state='revoked',version=version+1 WHERE user_id='member'", 409, "git.reconnect_required"},
		{"owner reconnected with another grant", "UPDATE bitbucket_authorizations SET version=version+1 WHERE user_id='member'", 409, "git.reconnect_required"},
		{"administrator disabled installation", "UPDATE bitbucket_registrations SET client_id=''", 503, "git.unavailable"},
	} {
		t.Run(change.name, func(t *testing.T) {
			db, source, launch := newBitbucketLaunch(t)
			read := false
			source.read = func(ctx context.Context, owner, repository string) (int64, error) {
				read = true
				ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
				defer cancel()
				if _, err := db.ExecContext(ctx, change.mutation); err != nil {
					t.Fatalf("authority change during preflight: %v", err)
				}
				return 7, nil
			}
			checkBitbucketLaunchDenial(t, db, launch(), change.status, change.code)
			if !read {
				t.Error("request was denied before the simulated in-flight authority change")
			}
		})
	}
}

func newBitbucketLaunch(t *testing.T) (*sql.DB, *bitbucketLaunchSource, func() *httptest.ResponseRecorder) {
	t.Helper()
	ctx := t.Context()
	db, err := database.Open(ctx, database.Config{Profile: "sqlite", SQLitePath: filepath.Join(t.TempDir(), "launch.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if err := database.Migrate(ctx, db, "sqlite"); err != nil {
		t.Fatal(err)
	}
	const installation = "00000000-0000-4000-8000-000000000001"
	const origin = "https://management.test"
	templateID, token := uuid.NewString(), strings.Repeat("A", 43)
	now := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	seedWorkspaceLaunch(t, db, templateID, token, now)
	exec := func(statement string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, statement, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO template_revisions(template_id,revision,repository_url,devcontainer_path,resource_profile_id,platform_artifact_id,secret_names_json,created_by,created_at)
		SELECT template_id,2,$1,devcontainer_path,resource_profile_id,platform_artifact_id,secret_names_json,created_by,created_at
		FROM template_revisions WHERE template_id=$2 AND revision=1`, bitbucketLaunchRepo, templateID)
	exec(`INSERT INTO template_grants(template_id,user_id,can_launch,project_secret_warning_ack_at,granted_by,granted_at)
		VALUES($1,'member',1,'now','owner','now')`, templateID)
	exec("INSERT INTO bitbucket_registrations(installation_id,client_id,version) VALUES($1,'fixture',1)", installation)
	exec(`INSERT INTO bitbucket_authorizations(installation_id,user_id,state,expires_at,updated_at,version)
		VALUES($1,'member','connected',$2,$2,7)`, installation, now.Add(time.Hour).Format(time.RFC3339Nano))
	clock := func() time.Time { return now }
	source := &bitbucketLaunchSource{Bitbucket: identity.NewBitbucket(db, nil, installation, origin, clock)}
	launch := web.WorkspaceLaunchHandler(db, origin, clock, operation.NewJournal(db, clock, uuid.NewString), web.WorkspaceLaunchPolicy{
		Bitbucket: source, Protocols: []string{"1"},
		Capabilities: provider.Capabilities{Create: true, Start: true, Architecture: "amd64", NetworkModes: []string{"shared"},
			Minimum: provider.Resources{CPU: 1, MemoryBytes: 512 << 20, DiskBytes: 1 << 20},
			Maximum: provider.Resources{CPU: 8, MemoryBytes: 8192 << 20, DiskBytes: 100 << 20}},
	})
	return db, source, func() *httptest.ResponseRecorder {
		body := `{"templateId":"` + templateID + `","templateRevision":2,"name":"Working copy"}`
		req := httptest.NewRequest(http.MethodPost, origin+"/api/v1/workspaces", strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
		req.Header.Set("Origin", origin)
		req.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
		req.Header.Set("Idempotency-Key", "bitbucket-launch-member")
		response := httptest.NewRecorder()
		launch.ServeHTTP(response, req)
		return response
	}
}

func checkBitbucketLaunchDenial(t *testing.T, db *sql.DB, response *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var problem web.Problem
	if err := json.Unmarshal(response.Body.Bytes(), &problem); err != nil || response.Code != status || problem.Code != code {
		t.Fatalf("launch = %d %s, %v, want %d %s", response.Code, response.Body, err, status, code)
	}
	checkBitbucketAllocations(t, db, 0)
}

func checkBitbucketAllocations(t *testing.T, db *sql.DB, want int) {
	t.Helper()
	var workspaces, reservations, operations int
	err := db.QueryRow("SELECT (SELECT count(*) FROM workspaces), (SELECT count(*) FROM reservations), (SELECT count(*) FROM operations)").Scan(&workspaces, &reservations, &operations)
	if err != nil || workspaces != want || reservations != want || operations != want {
		t.Errorf("workspaces, reservations and operations = %d, %d, %d, %v, want %d each", workspaces, reservations, operations, err, want)
	}
}
