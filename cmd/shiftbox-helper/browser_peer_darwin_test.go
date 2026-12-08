//go:build darwin && cgo

package main

import (
	"net"
	"os"
	"testing"
)

// Authenticate the browser's side of a live loopback TCP connection. A second
// login with the same ShiftBox account must not obtain this user's local handoff.
func TestMacBrowserSocketOwner(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	client, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if !macBrowserPeerOwnedBy(conn.RemoteAddr().String(), ln.Addr().String(), os.Getuid()) {
		t.Fatal("connected same-user browser was refused")
	}
	if macBrowserPeerOwnedBy(conn.RemoteAddr().String(), ln.Addr().String(), os.Getuid()+1) {
		t.Fatal("connection admitted as a different user")
	}
	if macBrowserPeerOwnedBy("198.51.100.1:45000", ln.Addr().String(), os.Getuid()) {
		t.Fatal("admitted a non-loopback client")
	}
}
