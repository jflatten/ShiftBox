package identity

import (
	"context"
	"errors"

	api "github.com/dexidp/dex/api/v2"
	"google.golang.org/grpc"
)

// ResetLocalAuthenticator clears the local enrollment and terminates this user's
// Dex sessions. A missing secret is expected when retrying a partial reset.
func (a PasswordAdmin) ResetLocalAuthenticator(ctx context.Context, userID string) error {
	const localConnector = "local"
	client, ok := a.Client.(interface {
		DeleteMFASecret(context.Context, *api.DeleteMFASecretReq, ...grpc.CallOption) (*api.DeleteMFASecretResp, error)
		TerminateSessionsByUser(context.Context, *api.TerminateSessionsByUserReq, ...grpc.CallOption) (*api.TerminateSessionsByUserResp, error)
	})
	if !ok || userID == "" {
		return errors.New("local authenticator administration is unavailable")
	}
	result, err := client.DeleteMFASecret(ctx, &api.DeleteMFASecretReq{
		UserId: userID, ConnectorId: localConnector, AuthenticatorId: localTOTPAuthenticator,
	})
	if err != nil || result == nil {
		return errors.New("could not clear the local authenticator")
	}
	terminated, err := client.TerminateSessionsByUser(ctx, &api.TerminateSessionsByUserReq{UserId: userID})
	if err != nil || terminated == nil {
		return errors.New("could not end the local identity sessions")
	}
	return nil
}
