package web

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/release"
)

// TestSelectEC2FamilyImage picks the newest compatible, validated family member
// and ignores patches that cannot safely launch on the requested profile.
func TestSelectEC2FamilyImage(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	_, err = tx.Exec(`CREATE TABLE platform_artifacts (
		id TEXT, architecture TEXT, provider_kind TEXT, state TEXT, protocol_version TEXT,
		guest_release TEXT, ec2_image_json TEXT, ec2_family TEXT, ec2_created_at BIGINT, ec2_retired INTEGER DEFAULT 0
	);
	INSERT INTO platform_artifacts(id,architecture,provider_kind,state,protocol_version,guest_release,ec2_image_json,ec2_family,ec2_created_at) VALUES
		('current','amd64','ec2','available','1','current','{"amiId":"ami-current","minimumRootDiskGiB":32}','ubuntu',100),
		('incompatible','amd64','ec2','available','1','unsupported','{"amiId":"ami-incompatible","minimumRootDiskGiB":32}','ubuntu',400),
		('oversized','amd64','ec2','available','1','current','{"amiId":"ami-oversized","minimumRootDiskGiB":64}','ubuntu',400),
		('arm','arm64','ec2','available','1','current','{"amiId":"ami-arm","minimumRootDiskGiB":32}','ubuntu',400),
		('other','amd64','ec2','available','1','current','{"amiId":"ami-other","minimumRootDiskGiB":32}','other',400),
		('patch','amd64','ec2','validating','1','current','{"amiId":"ami-patch","minimumRootDiskGiB":32}','ubuntu',200);`)
	if err != nil {
		t.Fatal(err)
	}
	policy := WorkspaceLaunchPolicy{Protocols: []string{"1"}}
	check := func(family, want string) {
		t.Helper()
		got, err := selectEC2FamilyImage(t.Context(), tx, policy, family, "amd64", 32*1024, "current", "previous")
		if got != want || (want == "" && !errors.Is(err, sql.ErrNoRows)) || (want != "" && err != nil) {
			t.Errorf("selectEC2FamilyImage(%q) = %q, %v; want %q", family, got, err, want)
		}
	}
	check("ubuntu", "current")
	check("unknown", "")
	if _, err := tx.Exec(`UPDATE platform_artifacts SET state='available' WHERE id='patch'`); err != nil {
		t.Fatal(err)
	}
	check("ubuntu", "patch")
	if _, err := tx.Exec(`UPDATE platform_artifacts SET ec2_retired=1 WHERE id='patch'`); err != nil {
		t.Fatal(err)
	}
	check("ubuntu", "current")
}

// TestCustomerFamilyCanaryEnrollment proves that an import with a failed canary cannot
// satisfy a profile's family selection until the same image passes validation on retry.
func TestCustomerFamilyCanaryEnrollment(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, database.Config{Profile: "sqlite", SQLitePath: filepath.Join(t.TempDir(), "catalog.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := database.Migrate(ctx, db, "sqlite"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO users(id,primary_email,role,membership_state,credential_mode,created_by,created_at,updated_at,version)
		VALUES('operator','operator@example.test','administrator','active','local','setup','now','now',1)`); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open("../../platform/packer/aws/testdata/customer-manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	artifact, err := release.ReadEC2Manifest(file)
	if err != nil {
		t.Fatal(err)
	}
	image := artifact.EC2
	image.AccountID = "111122223333"
	image.RootDeviceName = "/dev/sda1"
	image.RootSnapshotID = "snap-0123456789abcdef0"
	image.Family = "build-team"
	image.CreatedAtUnixMillis = 100
	store := release.NewStore(db)
	entry, err := store.ImportEC2(ctx, artifact, "operator", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	catalog := release.NewCatalog(store, "")
	denied := errors.New("canary failed to enroll")
	if err := catalog.ValidateImport(ctx, entry.ID, func(context.Context, release.Artifact) error { return denied }); !errors.Is(err, denied) {
		t.Fatalf("ValidateImport(failed canary) = %v, want enrollment failure", err)
	}
	selectFamily := func() (string, error) {
		t.Helper()
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		return selectEC2FamilyImage(ctx, tx, WorkspaceLaunchPolicy{Protocols: []string{"1"}}, image.Family, "amd64", 32*1024, artifact.Manifest.Guest.Version, "")
	}
	if id, err := selectFamily(); !errors.Is(err, sql.ErrNoRows) || id != "" {
		t.Errorf("selectEC2FamilyImage(failed enrollment) = %q, %v; want no eligible image", id, err)
	}
	if err := catalog.ValidateImport(ctx, entry.ID, func(context.Context, release.Artifact) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if id, err := selectFamily(); err != nil || id != entry.ID {
		t.Errorf("selectEC2FamilyImage(confirmed enrollment) = %q, %v; want %q", id, err, entry.ID)
	}
}
