package app

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/config"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/identity"
)

type retainedConnectorFixture struct {
	ids     []string
	fail    string
	deleted []string
}

func (d *retainedConnectorFixture) Create(context.Context, string, string, identity.ExternalConnectorConfig) error {
	return errors.New("unexpected create during reconciliation")
}
func (d *retainedConnectorFixture) ListIDs(context.Context) ([]string, error) {
	return slices.Clone(d.ids), nil
}
func (d *retainedConnectorFixture) Delete(_ context.Context, id string) error {
	d.deleted = append(d.deleted, id)
	if id == d.fail {
		return errors.New("Dex retirement unavailable")
	}
	d.ids = slices.DeleteFunc(d.ids, func(item string) bool { return item == id })
	return nil
}

// TestExternalRestartReconcilesDurablePointers models a completed switch whose
// response was lost. Retry preserves active and staged connectors and retires the displaced ID.
func TestExternalRestartReconcilesDurablePointers(t *testing.T) {
	f := newExternalDraftFixture(t)
	ctx := t.Context()
	const previous = "shiftbox-external-previous"
	const active = "shiftbox-external-current"
	const staged = "shiftbox-external-staged"
	if w := f.send(t, "saveExternalDraft", 0, genericDraftJSON); w.Code != 204 {
		t.Fatalf("save draft = %d", w.Code)
	}
	if _, err := f.service.db.ExecContext(ctx, "UPDATE external_connector SET dex_id=$1", active); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.db.ExecContext(ctx, "UPDATE external_draft SET dex_id=$1,test_status='passed'", staged); err != nil {
		t.Fatal(err)
	}
	dex := &retainedConnectorFixture{ids: []string{previous, active, staged}, fail: previous}
	f.service.dex = dex
	_ = f.service.reconcile(ctx)
	if !slices.Equal(dex.deleted, []string{previous}) || !slices.Contains(dex.ids, previous) {
		t.Fatalf("failed retirement attempted %v, retained %v, want previous retryable", dex.deleted, dex.ids)
	}
	dex.fail = ""
	if err := f.service.reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(dex.ids, []string{active, staged}) {
		t.Fatalf("retained after retry = %v, want active/staged", dex.ids)
	}
	got, err := CurrentExternalConnector(ctx, f.service.db)
	if err != nil || got.DexID != active {
		t.Fatalf("active after uncertain commit = %v,%v, want %s", got, err, active)
	}
}

// TestRestoredPassedDraftRequiresItsConcreteDexConnector prevents a restored ShiftBox
// result from authorizing promotion when the corresponding Dex state was lost.
func TestRestoredPassedDraftRequiresItsConcreteDexConnector(t *testing.T) {
	f := newExternalDraftFixture(t)
	ctx := t.Context()
	if w := f.send(t, "saveExternalDraft", 0, genericDraftJSON); w.Code != 204 {
		t.Fatalf("save draft=%d", w.Code)
	}
	if _, err := f.service.db.ExecContext(ctx, "UPDATE external_draft SET dex_id='shiftbox-external-missing',test_status='passed',test_account='Restored account'"); err != nil {
		t.Fatal(err)
	}
	f.service.dex = &retainedConnectorFixture{ids: []string{"old-active"}}
	if err := f.service.reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	var status, concrete, account string
	if err := f.service.db.QueryRowContext(ctx, "SELECT test_status,dex_id,test_account FROM external_draft").Scan(&status, &concrete, &account); err != nil {
		t.Fatal(err)
	}
	if status == "passed" || concrete != "" || account != "" {
		t.Errorf("restored missing proof status/id/account = %q/%q/%q, want retest", status, concrete, account)
	}
}

// TestDisableProviderWhileUpstreamIsOffline uses local verification to revoke the linked
// administrator's external session, origin grant, and paired helper while preserving local access.
func TestDisableProviderWhileUpstreamIsOffline(t *testing.T) {
	f := newExternalDraftFixture(t)
	s := f.service
	ctx := t.Context()
	now := s.now()
	const concrete = "shiftbox-external-offline"
	s.dex = &retainedConnectorFixture{ids: []string{concrete}, fail: concrete}
	s.discover = func(context.Context, identity.ExternalConnectorConfig) error {
		t.Fatal("offline disable contacted the provider")
		return errors.New("offline")
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE external_connector SET dex_id=$1", concrete); err != nil {
		t.Fatal(err)
	}
	store := auth.NewStore(s.db)
	var local auth.Session
	err := database.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		p, err := store.Principal(ctx, tx, f.token)
		if err != nil {
			return err
		}
		local = p.Session
		if err := store.BindIdentity(ctx, tx, auth.IdentityBinding{ID: uuid.NewString(), UserID: f.admin, Issuer: "https://active.example.test", ConnectorID: "old-namespace", Subject: "external-admin", LinkedBy: f.admin, LinkedAt: now}); err != nil {
			return err
		}
		_, err = config.RecordInstallationSettings(ctx, tx, config.Activation{InstallationID: s.installation, ActorID: f.admin, ActivatedAt: now}, config.InstallationSettings{
			BrowserCertificateID: "browser", OrganizationName: "ShiftBox", DataProfile: "sqlite", ManagementOrigin: draftTestOrigin, IDEHostPattern: "{workspace}.ide.test", PreviewHostPattern: "{service}--{workspace}.preview.test", ExternalAuthIntervalSeconds: 14400,
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	v := identity.VerifiedIdentity{Kind: "oidc", Issuer: "https://active.example.test", Subject: "external-admin", ConnectorID: "old-namespace", DexConnectorID: concrete, Name: "Linked admin", Email: "admin@example.test", EmailVerified: true, AuthorizedAt: now}
	external, _, err := issueExternalSession(ctx, s.db, s.installation, v, now, uuid.NewString)
	if err != nil {
		t.Fatal(err)
	}
	var remoteHelper, localHelper auth.HelperTokens
	err = database.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		remoteHelper, err = store.IssueHelperDevice(ctx, tx, external.ID, "External Mac", now)
		if err != nil {
			return err
		}
		localHelper, err = store.IssueHelperDevice(ctx, tx, local.ID, "Local Mac", now)
		if err != nil {
			return err
		}
		for _, session := range []auth.Session{local, external} {
			if _, err := tx.ExecContext(ctx, `INSERT INTO origin_grants(id,token_digest,user_id,session_id,workspace_id,generation,service_key,origin,permission_basis,expires_at)
				VALUES($1,$2,$3,$4,'workspace',1,'ide','https://workspace.ide.test','workspace.connect_owner',$5)`, uuid.NewString(), auth.TokenDigest(session.ID), f.admin, session.ID, now.Add(time.Hour).Format(time.RFC3339Nano)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var generation, mfaVersion int64
	if err := s.db.QueryRowContext(ctx, "SELECT config_generation,local_mfa_version FROM installations").Scan(&generation, &mfaVersion); err != nil {
		t.Fatal(err)
	}
	s.login.localMFA.remember(localMFAAttempt{state: "disable-test", actor: f.admin, session: local.ID, tokenDigest: local.TokenDigest, target: "external-action", version: mfaVersion, started: now, expires: now.Add(time.Minute), verified: true, action: localAction{Operation: "disable", Generation: generation, Revision: 1}})
	w := f.send(t, "disableExternalIdentity", int(generation), `{"revision":1,"changeId":"disable-test"}`)
	if w.Code != 204 {
		t.Fatalf("offline disable=%d, want 204: %s", w.Code, w.Body)
	}
	if _, _, err := issueExternalSession(ctx, s.db, s.installation, v, now, uuid.NewString); !errors.Is(err, identity.ErrInvalidIdentity) {
		t.Errorf("old callback after disable=%v, want denial", err)
	}
	for _, tc := range []struct {
		session string
		revoked bool
	}{{local.ID, false}, {external.ID, true}} {
		var sessionRevoked, grantRevoked bool
		if err := s.db.QueryRowContext(ctx, "SELECT s.revoked_at IS NOT NULL,g.revoked_at IS NOT NULL FROM sessions s JOIN origin_grants g ON g.session_id=s.id WHERE s.id=$1", tc.session).Scan(&sessionRevoked, &grantRevoked); err != nil {
			t.Fatal(err)
		}
		if sessionRevoked != tc.revoked || grantRevoked != tc.revoked {
			t.Errorf("offline disable session/grant revoked=%t/%t, want %t", sessionRevoked, grantRevoked, tc.revoked)
		}
	}
	err = database.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if _, _, err := store.HelperPrincipal(ctx, tx, remoteHelper.Credential, now); !errors.Is(err, auth.ErrHelperCredential) {
			t.Errorf("external device after disable=%v, want revoked", err)
		}
		_, _, err := store.HelperPrincipal(ctx, tx, localHelper.Credential, now)
		return err
	})
	if err != nil {
		t.Fatalf("local device after disable: %v", err)
	}
}
