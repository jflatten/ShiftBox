//go:build darwin && cgo

package main

/*
#include <stdint.h>
int shiftbox_browser_socket_owned(uint16_t client, uint16_t server, uint32_t uid);
*/
import "C"
import "net/netip"

// TCP loopback ports span macOS login sessions. Match both ends and use the
// kernel's client socket owner so two logins paired to the same account stay isolated.
func macBrowserPeerOwnedBy(remote, local string, uid int) bool {
	client, err := netip.ParseAddrPort(remote)
	if err != nil {
		return false
	}
	server, err := netip.ParseAddrPort(local)
	loopback := netip.AddrFrom4([4]byte{127, 0, 0, 1})
	if err != nil || uid < 0 || client.Addr() != loopback || server.Addr() != loopback {
		return false
	}
	return C.shiftbox_browser_socket_owned(C.uint16_t(client.Port()), C.uint16_t(server.Port()), C.uint32_t(uid)) != 0
}
