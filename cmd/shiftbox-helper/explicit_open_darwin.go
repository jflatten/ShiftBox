//go:build darwin && cgo

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// Finder may start a separate executable to register the supervised runner.
// A pipe inside this user's private helper directory delivers only a wakeup
// byte. No pending request survives the process, logout or a later login.
func macOpenPipe(path string, flags int) (*os.File, error) {
	pipe, err := os.OpenFile(path, flags|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := pipe.Stat()
	if err != nil || info.Mode()&(os.ModeType|0777) != os.ModeNamedPipe|0600 {
		pipe.Close()
		return nil, errors.New("invalid ShiftBox first-open notification pipe")
	}
	return pipe, nil
}

func listenMacExplicitOpen(dir string, ready <-chan struct{}, onOpen func()) (func(), error) {
	path := filepath.Join(dir, "explicit-open.pipe")
	if err := unix.Mkfifo(path, 0600); err != nil && !errors.Is(err, unix.EEXIST) {
		return nil, err
	}
	pipe, err := macOpenPipe(path, os.O_RDWR)
	if err != nil {
		return nil, err
	}
	// Go's Darwin poller does not wait on named pipes. Block in the kernel until
	// Finder writes, and wake the read on shutdown before closing the descriptor.
	if err := unix.SetNonblock(int(pipe.Fd()), false); err != nil {
		pipe.Close()
		return nil, err
	}
	stopped := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		// An explicit open can arrive before AppKit installs the status item.
		// Keep its signal in the pipe until the menu can actually show setup.
		select {
		case <-stopped:
			return
		case <-ready:
		}
		var data [1]byte
		for {
			if _, err := pipe.Read(data[:]); err != nil {
				return
			}
			select {
			case <-stopped:
				return
			default:
				onOpen()
			}
		}
	}()
	return func() {
		close(stopped)
		_, _ = pipe.Write([]byte{0})
		<-done
		pipe.Close()
	}, nil
}

func sendMacExplicitOpen(ctx context.Context, dir string) error {
	path := filepath.Join(dir, "explicit-open.pipe")
	deadline, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var err error
	waitErr := waitMacUpdate(deadline, func() bool {
		var pipe *os.File
		pipe, err = macOpenPipe(path, os.O_WRONLY)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ENXIO) {
			return false
		}
		if err == nil {
			defer pipe.Close()
			_, err = pipe.Write([]byte{1})
		}
		return true
	})
	if err != nil || waitErr != nil {
		return fmt.Errorf("contact the running ShiftBox menu for setup: %w", errors.Join(err, waitErr))
	}
	return nil
}

// Record the invitation only for a deliberate open. Menu pairing stays
// available after Later, and Keychain access errors never start another flow.
func (h *macHelper) firstOpen(offer func(string)) {
	if origin, ok := h.claimFirstInvitation(); ok {
		offer(origin)
	}
}

func (h *macHelper) claimFirstInvitation() (string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	sel := h.selected
	if h.pairing || h.updateRunning || sel.AccountID != "" || sel.Generation != 0 {
		return "", false
	}
	if sel.KeychainSlot != "" {
		if _, err := h.store.Load(sel.KeychainSlot); !errors.Is(err, errNoHelperCredential) {
			return "", false
		}
	}
	marker, err := os.OpenFile(filepath.Join(h.dataDir, "first-connect-shown"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", false
	}
	marker.Close()
	return sel.Origin, true
}
