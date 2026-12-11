package guest

// ListenTestCredentialSocket exposes the guest side of the credential bridge
// to external integration tests that run the ordinary authenticated listener.
var ListenTestCredentialSocket = listenSecretSocket
