package app

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/auth"
	"github.com/jflatten/ShiftBox/internal/database"
	"github.com/jflatten/ShiftBox/internal/identity"
	"github.com/jflatten/ShiftBox/internal/proxy"
	"github.com/jflatten/ShiftBox/internal/testutil/linkedsession"
	"golang.org/x/oauth2"
)

// TestExternalMembershipAdmission verifies first sign-in requests approval,
// equal emails never merge accounts, and a disabled binding stays denied.
func TestExternalMembershipAdmission(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	db, installation, err := database.OpenBootstrap(ctx, filepath.Join(t.TempDir(), "external.db"), database.BootstrapSeed{
		ID: uuid.NewString(), Organization: "ShiftBox", Origin: "https://management.test", IDEPattern: "{workspace}.ide.test",
		PreviewPattern: "{service}--{workspace}.preview.test", Release: "test", MinGuestRelease: "test", Now: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store := auth.NewStore(db)
	localID := uuid.NewString()
	if err := database.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := store.CreateUser(ctx, tx, auth.User{ID: localID, PrimaryEmail: "same@example.test",
			Role: "administrator", MembershipState: "active", CredentialMode: "local"}, "fixture", now); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE installations SET state='active' WHERE id=$1", installation)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	subject := identity.VerifiedIdentity{Issuer: "https://upstream.test", Subject: "stable",
		ConnectorID: "company", Email: "same@example.test", EmailVerified: true, AuthorizedAt: now, DexConnectorID: "broker"}
	if _, err := db.ExecContext(ctx, "INSERT INTO external_connector(installation_id,issuer,connector_id,dex_id) VALUES($1,$2,$3,$4)",
		installation, subject.Issuer, subject.ConnectorID, subject.DexConnectorID); err != nil {
		t.Fatal(err)
	}
	issue := func() (auth.Session, string, error) {
		t.Helper()
		return issueExternalSession(ctx, db, installation, subject, now, uuid.NewString)
	}
	if _, token, err := issue(); !errors.Is(err, errMembershipPending) || token != "" {
		t.Fatalf("first login yielded a token or %v, want pending approval", err)
	}
	var userID string
	var role, state string
	if err := db.QueryRowContext(ctx, `SELECT u.id,u.role,u.membership_state FROM users u
		JOIN identity_bindings b ON u.id=b.user_id WHERE b.issuer=$1 AND b.subject=$2 AND b.connector_id=$3`,
		subject.Issuer, subject.Subject, subject.ConnectorID).Scan(&userID, &role, &state); err != nil ||
		userID == localID || role != "member" || state != "pending" {
		t.Fatalf("first external login resolved role=%q state=%q and error=%v, want a separate pending member", role, state, err)
	}
	if _, token, err := issue(); !errors.Is(err, errMembershipPending) || token != "" {
		t.Fatalf("pending re-login yielded a token or %v, want pending approval", err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE users SET membership_state='active' WHERE id=$1", userID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE installations SET session_timeout_value=2, session_timeout_unit='hours' WHERE id=$1", installation); err != nil {
		t.Fatal(err)
	}
	subject.Email = "changed@example.test"
	session, token, err := issue()
	if err != nil || token == "" || session.UserID != userID || session.ExternalAuthorizedAt == nil || !session.ExternalAuthorizedAt.Equal(now) {
		t.Fatalf("active external session did not preserve the bound user and fresh authorization: %v", err)
	}
	if !session.ExpiresAt.Equal(now.Add(2 * time.Hour)) {
		t.Errorf("organization session expires %v, want %v", session.ExpiresAt, now.Add(2*time.Hour))
	}
	f := externalLogin{db: db, login: &SetupLogin{Config: oauth2.Config{ClientID: "fixture", Endpoint: oauth2.Endpoint{AuthURL: "https://management.test/dex/auth"}}},
		now: func() time.Time { return now }, connector: func(context.Context) (identity.ConnectorIdentity, error) {
			return identity.ConnectorIdentity{ID: subject.ConnectorID, Issuer: subject.Issuer}, nil
		}, stateKey: [32]byte{1}}
	handler := f.reauthorizationHandler("https://management.test")
	req := httptest.NewRequest(http.MethodPost, "https://management.test/api/v1/session/external-reauthorization", nil)
	req.Header.Set("Origin", "https://management.test")
	req.AddCookie(&http.Cookie{Name: "__Host-shiftbox_session", Value: token})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != 403 || len(response.Result().Cookies()) != 0 {
		t.Fatalf("external reauthorization without CSRF = %d, want 403 and no attempt", response.Code)
	}
	req.Header.Set("X-CSRF-Token", auth.CSRFToken(token))
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != 200 || len(response.Result().Cookies()) != 1 {
		t.Fatalf("external reauthorization with CSRF = %d, want 200 and one attempt", response.Code)
	}
	if _, err := db.ExecContext(ctx, "UPDATE external_connector SET dex_id='replacement' WHERE installation_id=$1", installation); err != nil {
		t.Fatal(err)
	}
	if _, token, err := issue(); !errors.Is(err, identity.ErrInvalidIdentity) || token != "" {
		t.Fatal("a callback for the retired Dex connector issued a session")
	}
	if _, err := db.ExecContext(ctx, "UPDATE external_connector SET dex_id=$1 WHERE installation_id=$2", subject.DexConnectorID, installation); err != nil {
		t.Fatal(err)
	}
	// Renewal of a session must use the same upstream binding and
	// replace the session before its open connections can be retired.
	registry := &proxy.Registry{}
	closed := false
	if _, err := registry.Register(proxy.Scope{SessionID: session.ID}, func() error { return nil }, func() error {
		closed = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	next := now.Add(time.Second)
	subject.AuthorizedAt = next
	grantID := uuid.NewString()
	if _, err := db.ExecContext(ctx, `INSERT INTO origin_grants(id,token_digest,user_id,session_id,workspace_id,generation,service_key,origin,permission_basis,expires_at)
		VALUES($1,'fixture',$2,$3,$4,1,'ide','https://workspace.ide.test','workspace.connect_owner',$5)`,
		grantID, userID, session.ID, uuid.NewString(), now.Add(time.Hour).Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	wrong := subject
	wrong.Subject = "wrong"
	if _, token, err := reauthorizeExternalSession(ctx, db, registry, session.ID, wrong, next, uuid.NewString); !errors.Is(err, identity.ErrInvalidIdentity) || token != "" || closed {
		t.Fatal("a different upstream identity affected the existing session")
	}
	renewed, newToken, err := reauthorizeExternalSession(ctx, db, registry, session.ID, subject, next, uuid.NewString)
	if err != nil || newToken == "" || newToken == token || renewed.UserID != userID || !closed ||
		renewed.ExternalAuthorizedAt == nil || !renewed.ExternalAuthorizedAt.Equal(next) {
		t.Fatalf("reauthorizeExternalSession did not replace the existing session and close access: %v", err)
	}
	if _, token, err := reauthorizeExternalSession(ctx, db, registry, session.ID, subject, next, uuid.NewString); !errors.Is(err, identity.ErrInvalidIdentity) || token != "" {
		t.Fatal("a replay issued another session")
	}
	var grantRevoked bool
	if err := db.QueryRowContext(ctx, "SELECT revoked_at IS NOT NULL FROM origin_grants WHERE id=$1", grantID).Scan(&grantRevoked); err != nil || !grantRevoked {
		t.Fatalf("browser grant revoked = %t (%v), want true", grantRevoked, err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE users SET membership_state='disabled' WHERE id=$1", userID); err != nil {
		t.Fatal(err)
	}
	if _, token, err := issue(); !errors.Is(err, identity.ErrInvalidIdentity) || token != "" {
		t.Fatalf("disabled external login yielded a token or %v, want denial", err)
	}
}

// TestLinkedRenewalRequiresOriginalBinding ensures a second subject belonging to the same user cannot renew the first session or its paired Mac.
func TestLinkedRenewalRequiresOriginalBinding(t *testing.T) {
	f := linkedsession.New(t)
	ctx := t.Context()
	store := auth.NewStore(f.DB)
	var device auth.HelperTokens
	err := database.Transaction(ctx, f.DB, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO external_connector(installation_id,issuer,connector_id,dex_id) VALUES($1,'https://issuer.test','company','broker')", f.Installation); err != nil {
			return err
		}
		if err := store.BindIdentity(ctx, tx, auth.IdentityBinding{ID: uuid.NewString(), UserID: f.User, Issuer: "https://issuer.test", Subject: "second", ConnectorID: "company", LinkedBy: f.User, LinkedAt: f.Now}); err != nil {
			return err
		}
		var err error
		device, err = store.IssueHelperDevice(ctx, tx, f.External.ID, "Test Mac", f.Now)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	at := f.Now.Add(6 * time.Minute)
	v := identity.VerifiedIdentity{Issuer: "https://issuer.test", ConnectorID: "company", DexConnectorID: "broker", Subject: "second", Name: "Linked User", Email: "linked@example.test", EmailVerified: true, AuthorizedAt: at}
	if _, _, err := reauthorizeExternalSession(ctx, f.DB, &proxy.Registry{}, f.External.ID, v, at, uuid.NewString); !errors.Is(err, identity.ErrInvalidIdentity) {
		t.Errorf("reauthorizeExternalSession(second subject) = %v, want invalid identity", err)
	}
	v.Subject = "subject"
	if _, _, err := reauthorizeExternalSession(ctx, f.DB, &proxy.Registry{}, f.External.ID, v, at, uuid.NewString); err != nil {
		t.Fatalf("reauthorizeExternalSession(original subject) = %v, want success", err)
	}
	err = database.Transaction(ctx, f.DB, func(tx *sql.Tx) error {
		p, err := store.PrincipalForSession(ctx, tx, device.DeviceID)
		if err != nil {
			return err
		}
		if p.Session.ExternalAuthorizedAt == nil || !p.Session.ExternalAuthorizedAt.Equal(at) {
			t.Errorf("paired session after binding renewal clock = %v, want %v", p.Session.ExternalAuthorizedAt, at)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestAdmissionChecksUpstreamBeforeMembership prevents old or ineligible upstream proofs
// creating membership requests, opening returning sessions, or replacing a current session.
func TestAdmissionChecksUpstreamBeforeMembership(t *testing.T) {
	f := linkedsession.New(t)
	ctx := t.Context()
	const issuer = "https://issuer.test"
	if _, err := f.DB.ExecContext(ctx, "INSERT INTO external_connector(installation_id,issuer,connector_id,dex_id) VALUES($1,$2,'company','broker')", f.Installation, issuer); err != nil {
		t.Fatal(err)
	}
	base := identity.VerifiedIdentity{Kind: "oidc", Issuer: issuer, Subject: "first", ConnectorID: "company", DexConnectorID: "broker", Email: "person@example.test", EmailVerified: true, AuthorizedAt: f.Now}
	check := func(label string, v identity.VerifiedIdentity, want error) {
		t.Helper()
		_, token, err := issueExternalSession(ctx, f.DB, f.Installation, v, f.Now, uuid.NewString)
		if !errors.Is(err, want) || token != "" {
			t.Errorf("%s error=%v issued=%t, want %v and no session", label, err, token != "", want)
		}
	}
	for _, tc := range []struct {
		name  string
		alter func(*identity.VerifiedIdentity)
	}{
		{"expired first authorization", func(v *identity.VerifiedIdentity) { v.AuthorizedAt = f.Now.Add(-4 * time.Hour) }},
		{"unverified email", func(v *identity.VerifiedIdentity) { v.EmailVerified = false }},
		{"empty required email", func(v *identity.VerifiedIdentity) { v.Email = "" }},
		{"wrong tenant issuer", func(v *identity.VerifiedIdentity) { v.Issuer = "https://issuer.test/other-tenant/v2.0" }},
		{"wrong Google connector", func(v *identity.VerifiedIdentity) { v.Kind = "google"; v.DexConnectorID = "different-domain" }},
		{"wrong provider kind", func(v *identity.VerifiedIdentity) { v.Kind = "microsoft" }},
	} {
		v := base
		tc.alter(&v)
		check(tc.name, v, identity.ErrInvalidIdentity)
	}
	var requests int
	query := "SELECT count(*) FROM users WHERE membership_state='pending'"
	if err := f.DB.QueryRowContext(ctx, query).Scan(&requests); err != nil || requests != 0 {
		t.Fatalf("pending users after rejected upstream proofs=%d, %v, want zero", requests, err)
	}
	check("valid new user", base, errMembershipPending)
	old := base
	old.AuthorizedAt = f.Now.Add(-4 * time.Hour)
	check("expired pending", old, identity.ErrInvalidIdentity)
	check("repeat pending", base, errMembershipPending)
	if err := f.DB.QueryRowContext(ctx, query).Scan(&requests); err != nil || requests != 1 {
		t.Fatalf("pending users after retries=%d, %v, want one", requests, err)
	}
	if _, err := f.DB.ExecContext(ctx, "UPDATE users SET membership_state='active' WHERE membership_state='pending'"); err != nil {
		t.Fatal(err)
	}
	unverified := base
	unverified.EmailVerified = false
	check("returning user without verified email", unverified, identity.ErrInvalidIdentity)
	s, _, err := issueExternalSession(ctx, f.DB, f.Installation, base, f.Now, uuid.NewString)
	if err != nil {
		t.Fatal(err)
	}
	unverified.AuthorizedAt = f.Now.Add(time.Second)
	if _, token, err := reauthorizeExternalSession(ctx, f.DB, &proxy.Registry{}, s.ID, unverified, unverified.AuthorizedAt, uuid.NewString); !errors.Is(err, identity.ErrInvalidIdentity) || token != "" {
		t.Errorf("unverified renewal error=%v issued=%t, want denial", err, token != "")
	}
}

// TestEntraGuestMembershipWithoutEmail admits a tenant-verified guest for review once,
// retains the signed-in identity on address changes, and denies disabled membership.
func TestEntraGuestMembershipWithoutEmail(t *testing.T) {
	f := linkedsession.New(t)
	ctx := t.Context()
	issuer := "https://login.microsoftonline.com/" + uuid.NewString() + "/v2.0"
	if _, err := f.DB.ExecContext(ctx, "INSERT INTO external_connector(installation_id,kind,issuer,connector_id,dex_id) VALUES($1,'microsoft',$2,'tenant','broker')", f.Installation, issuer); err != nil {
		t.Fatal(err)
	}
	v := identity.VerifiedIdentity{Kind: "microsoft", Issuer: issuer, Subject: "tenant-guest", ConnectorID: "tenant", DexConnectorID: "broker", Name: "Guest Account", AuthorizedAt: f.Now}
	for range 2 {
		if _, token, err := issueExternalSession(ctx, f.DB, f.Installation, v, f.Now, uuid.NewString); !errors.Is(err, errMembershipPending) || token != "" {
			t.Fatalf("tenant guest first/second sign-in error=%v issued=%t, want pending", err, token != "")
		}
	}
	var user, email, name, kind string
	if err := f.DB.QueryRowContext(ctx, "SELECT id,primary_email,display_name,identity_provider FROM users WHERE membership_state='pending'").Scan(&user, &email, &name, &kind); err != nil || email != "" || name != v.Name || kind != "microsoft" {
		t.Fatalf("pending guest contact/name/provider=%q/%q/%q, %v", email, name, kind, err)
	}
	if _, err := f.DB.ExecContext(ctx, "UPDATE users SET membership_state='active' WHERE id=$1", user); err != nil {
		t.Fatal(err)
	}
	v.Email = "linked@example.test"
	s, _, err := issueExternalSession(ctx, f.DB, f.Installation, v, f.Now, uuid.NewString)
	if err != nil || s.UserID != user {
		t.Fatalf("approved guest with changed email returned user=%q err=%v, want %q", s.UserID, err, user)
	}
	if _, err := f.DB.ExecContext(ctx, "UPDATE users SET membership_state='disabled' WHERE id=$1", user); err != nil {
		t.Fatal(err)
	}
	if _, token, err := issueExternalSession(ctx, f.DB, f.Installation, v, f.Now, uuid.NewString); !errors.Is(err, identity.ErrInvalidIdentity) || token != "" {
		t.Fatalf("disabled guest error=%v issued=%t, want denial", err, token != "")
	}
}

// TestLinkedLocalSignIn uses the approved subject even after a contact email change.
func TestLinkedLocalSignIn(t *testing.T) {
	f := linkedsession.New(t)
	if _, err := f.DB.Exec("INSERT INTO external_connector(installation_id,issuer,connector_id,dex_id) VALUES($1,'https://issuer.test','company','broker')", f.Installation); err != nil {
		t.Fatal(err)
	}
	v := identity.VerifiedIdentity{Kind: "oidc", Issuer: "https://issuer.test", Subject: "subject", ConnectorID: "company", DexConnectorID: "broker", Email: "changed@example.test", EmailVerified: true, AuthorizedAt: f.Now}
	session, token, err := issueExternalSession(t.Context(), f.DB, f.Installation, v, f.Now, uuid.NewString)
	if err != nil || token == "" || session.UserID != f.User || session.BindingID != f.Binding || session.AuthMethod != "external" {
		t.Fatalf("linked external sign-in failed: %v", err)
	}
}

// Session expiry ends all existing access. Only a new verified sign-in on the same binding can resume it.
func TestExpiredSSOSession(t *testing.T) {
	f := linkedsession.New(t)
	ctx := t.Context()
	if _, err := f.DB.Exec("INSERT INTO external_connector(installation_id,issuer,connector_id,dex_id) VALUES($1,'https://issuer.test','company','broker')", f.Installation); err != nil {
		t.Fatal(err)
	}
	at := f.External.ExpiresAt.Add(time.Second)
	v := identity.VerifiedIdentity{Kind: "oidc", Issuer: "https://issuer.test", Subject: "other", ConnectorID: "company", DexConnectorID: "broker", Email: "member@example.test", EmailVerified: true, AuthorizedAt: at}
	renew := func() error {
		_, _, err := reauthorizeExternalSession(ctx, f.DB, &proxy.Registry{}, f.External.ID, v, at, uuid.NewString)
		return err
	}
	if !errors.Is(renew(), identity.ErrInvalidIdentity) {
		t.Fatal("silent session switched identity")
	}
	v.Subject = "subject"
	if err := renew(); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(renew(), identity.ErrInvalidIdentity) {
		t.Fatal("revoked session reused")
	}
}

// The return hint cannot start SSO before expiry, after revocation, or after tampering.
func TestResumeHintRequiresExpiredExternalSession(t *testing.T) {
	fixture := linkedsession.New(t)
	now := fixture.Now
	f := externalLogin{db: fixture.DB, now: func() time.Time { return now }}
	hint := f.resumeCookie(fixture.External)
	check := func(cookie *http.Cookie, want string) {
		t.Helper()
		r := httptest.NewRequest("GET", "https://management.test/auth/external?resume=1", nil)
		r.AddCookie(cookie)
		if f.expiredSession(r) != want {
			t.Fatal("unexpected resume eligibility")
		}
	}
	check(hint, "")
	now = fixture.External.ExpiresAt
	check(hint, fixture.External.ID)
	forged := *hint
	forged.Value += "x"
	check(&forged, "")
	check(f.resumeCookie(fixture.Local), "")
	if _, err := fixture.DB.Exec("UPDATE sessions SET revoked_at=$1 WHERE id=$2", now.UTC().Format(time.RFC3339Nano), fixture.External.ID); err != nil {
		t.Fatal(err)
	}
	check(hint, "")
}
