//go:build !darwin

package main

import "context"

// Other platforms retain their existing installer/proxy lock and credential
// lookup keyed by controller origin.
func claimProxyAccess(ctx context.Context, origin, _ string) (sshProxyAccess, error) {
	release, err := claimHelperProxy()
	return sshProxyAccess{ctx: ctx, slot: origin, release: release}, err
}
