package identity_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	api "github.com/dexidp/dex/api/v2"
	"github.com/jflatten/ShiftBox/internal/identity"
	"google.golang.org/grpc"
	"testing"
)

// TestAdminClientRejectsInsecureTransport prevents password management over public, plaintext, or unverified connections.
func TestAdminClientRejectsInsecureTransport(t *testing.T) {
	for _, tc := range []struct {
		address string
		config  *tls.Config
	}{
		{"127.0.0.1:5557", nil},
		{"192.0.2.1:5557", &tls.Config{RootCAs: x509.NewCertPool(), Certificates: []tls.Certificate{{}}, ServerName: "admin.test"}},
		{"127.0.0.1:5557", &tls.Config{RootCAs: x509.NewCertPool(), ServerName: "admin.test"}},
		{"127.0.0.1:5557", &tls.Config{Certificates: []tls.Certificate{{}}, ServerName: "admin.test"}},
		{"127.0.0.1:5557", &tls.Config{RootCAs: x509.NewCertPool(), Certificates: []tls.Certificate{{}}, ServerName: "admin.test", InsecureSkipVerify: true}},
	} {
		if _, conn, err := identity.NewDexAdminClient(tc.address, tc.config); err == nil {
			conn.Close()
			t.Errorf("NewDexAdminClient(%s) accepted unsafe transport", tc.address)
		}
	}
}

type resetAPI struct {
	passwordAPI
	target *api.DeleteMFASecretReq
	user   *api.TerminateSessionsByUserReq
	err    error
}

func (f *resetAPI) DeleteMFASecret(_ context.Context, req *api.DeleteMFASecretReq, _ ...grpc.CallOption) (*api.DeleteMFASecretResp, error) {
	f.target = req
	return &api.DeleteMFASecretResp{NotFound: true}, nil
}
func (f *resetAPI) TerminateSessionsByUser(_ context.Context, req *api.TerminateSessionsByUserReq, _ ...grpc.CallOption) (*api.TerminateSessionsByUserResp, error) {
	f.user = req
	return &api.TerminateSessionsByUserResp{}, f.err
}

// TestResetLocalAuthenticatorResumesAfterDeletion requires session termination even when the secret was cleared on a prior attempt.
func TestResetLocalAuthenticatorResumesAfterDeletion(t *testing.T) {
	f := &resetAPI{err: errors.New("private diagnostic")}
	admin := identity.PasswordAdmin{Client: f}
	if err := admin.ResetLocalAuthenticator(t.Context(), "subject"); err == nil || err.Error() == f.err.Error() {
		t.Fatalf("ResetLocalAuthenticator returned %v, want a sanitized error", err)
	}
	f.err = nil
	if err := admin.ResetLocalAuthenticator(t.Context(), "subject"); err != nil {
		t.Fatal(err)
	}
	if f.target.GetUserId() != "subject" || f.target.GetConnectorId() != "local" || f.target.GetAuthenticatorId() != "shiftbox-totp" || f.user.GetUserId() != "subject" {
		t.Fatal("reset must remove the configured local factor and end this user's Dex sessions")
	}
}
