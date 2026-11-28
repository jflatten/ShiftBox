package template

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/database"
)

// TestReplaceLaunchRecipients exercises legacy grants, an overlapping group,
// stale edits and revocation using the same persisted data as project launches.
func TestReplaceLaunchRecipients(t *testing.T) {
	for _, profile := range []string{"sqlite", "postgres"} {
		t.Run(profile, func(t *testing.T) {
			cfg := database.Config{Profile: profile, SQLitePath: filepath.Join(t.TempDir(), "sharing.db")}
			if profile == "postgres" {
				cfg.PostgresURI = os.Getenv("SHIFTBOX_TEST_POSTGRES_URI")
				if cfg.PostgresURI == "" {
					t.Skip("requires a disposable PostgreSQL database")
				}
				cfg.Schema = "shiftbox_test"
			}
			checkLaunchRecipients(t, cfg)
		})
	}
}

func checkLaunchRecipients(t *testing.T, cfg database.Config) {
	t.Helper()
	ctx := t.Context()
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := database.Migrate(ctx, db, cfg.Profile); err != nil {
		t.Fatal(err)
	}
	suffix := uuid.NewString()
	project, owner, member, _, _ := seedTemplate(t, db, suffix)
	group := "engineering-" + suffix
	if _, err := db.Exec("INSERT INTO user_groups(id,name,version) VALUES($1,$2,1)", group, "Engineering "+suffix); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO user_group_members(group_id,user_id) VALUES($1,$2)", group, member); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := db.Exec("DELETE FROM user_groups WHERE id=$1", group); err != nil {
			t.Error(err)
		}
	})
	read := func() SharingView {
		t.Helper()
		var view SharingView
		if err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
			var err error
			view, err = Sharing(ctx, tx, project)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return view
	}
	checkAccess := func(want bool) {
		t.Helper()
		if err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
			revision, err := ResolveLaunchRevision(ctx, tx, project, 1, member)
			if err != nil {
				return err
			}
			list, _, err := List(ctx, tx, member, false, "active", "", "")
			if err == nil && (revision.Resource.LaunchGranted != want || (len(list) == 1) != want) {
				t.Errorf("project access(%s) = grant %t, catalog length %d, want access %t", member, revision.Resource.LaunchGranted, len(list), want)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	update := func(change SharingChange, want error) {
		t.Helper()
		err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
			return ReplaceLaunchRecipients(ctx, tx, project, owner, change, time.Now())
		})
		if !errors.Is(err, want) {
			t.Fatalf("ReplaceLaunchRecipients(%+v) = %v, want %v", change, err, want)
		}
	}
	first := read()
	if !slices.Equal(first.UserIDs, []string{member}) || len(first.GroupIDs) != 0 || !slices.Contains(first.Users, RecipientOption{member, member + "@example.test"}) || !slices.Contains(first.Groups, RecipientOption{group, "Engineering " + suffix}) || slices.ContainsFunc(first.Users, func(option RecipientOption) bool { return option.Value == owner }) {
		t.Fatalf("Sharing(%s) = %+v, want legacy direct grant, eligible member and Engineering group", project, first)
	}
	selection := SharingChange{Version: first.Version, UserIDs: []string{member}, GroupIDs: []string{group}}
	update(selection, ErrAcknowledgmentRequired)
	selection.Acknowledge = true
	update(selection, nil)
	update(SharingChange{Version: first.Version, UserIDs: []string{}, GroupIDs: []string{}}, ErrVersionMismatch)
	if err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
		return RevokeLaunch(ctx, tx, project, member, owner, time.Now())
	}); err != nil {
		t.Fatal(err)
	}
	checkAccess(true)
	if _, err := db.Exec("DELETE FROM user_group_members WHERE group_id=$1", group); err != nil {
		t.Fatal(err)
	}
	checkAccess(false)
	if _, err := db.Exec("INSERT INTO user_group_members(group_id,user_id) VALUES($1,$2)", group, member); err != nil {
		t.Fatal(err)
	}
	checkAccess(true)
	reloaded := read()
	if len(reloaded.UserIDs) != 0 || !slices.Equal(reloaded.GroupIDs, []string{group}) {
		t.Fatalf("Sharing(%s) = %+v after legacy revoke, want only the group", project, reloaded)
	}
	update(SharingChange{Version: reloaded.Version, Acknowledge: true, UserIDs: []string{member}, GroupIDs: []string{"missing"}}, ErrUnavailable)
	if read().Version != reloaded.Version {
		t.Fatal("Sharing() changed after unavailable recipient, want original selection")
	}
	if _, err := db.Exec("UPDATE project_templates SET state='archived',archived_at='now' WHERE id=$1", project); err != nil {
		t.Fatal(err)
	}
	archived := read()
	update(SharingChange{Version: archived.Version, Acknowledge: true, UserIDs: []string{member}, GroupIDs: []string{group}}, ErrUnavailable)
	update(SharingChange{Version: archived.Version, UserIDs: []string{}, GroupIDs: []string{}}, nil)
	if got := read(); len(got.GroupIDs) != 0 || len(got.UserIDs) != 0 {
		t.Fatalf("Sharing(%s) = %+v after archived revocation, want no recipients", project, got)
	}
}
