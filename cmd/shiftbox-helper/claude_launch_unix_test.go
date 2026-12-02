//go:build !windows

package main

import (
	"context"
	"errors"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// TestClaudeHelperMappingAtHandoff prevents a managed SSH configuration replacement while the native opener accepts the checked alias.
func TestClaudeHelperMappingAtHandoff(t *testing.T) {
	f := newClaudeHelperFixture(t)
	f.handler.openDesktop = func(context.Context, string, string) error {
		lock, err := os.OpenFile(f.handler.paths.AliasStateFile+".lock", os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
		if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); !errors.Is(err, unix.EWOULDBLOCK) {
			t.Errorf("config reconcile could replace the current stanza during native handoff: %v", err)
		}
		return nil
	}
	if w := f.launch(t.Context()); w.Code != 204 {
		t.Errorf("handoff = %d %s", w.Code, w.Body)
	}
}
