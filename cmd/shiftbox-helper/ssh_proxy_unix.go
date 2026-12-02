//go:build !windows

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

func publishSSHPin(staged, destination string) error {
	return os.Link(staged, destination)
}

func proxyInput(ctx context.Context, stdin io.Reader) (io.Reader, error) {
	input := stdin
	if file, ok := stdin.(*os.File); ok {
		raw, err := file.SyscallConn()
		if err != nil {
			return nil, fmt.Errorf("access OpenSSH input: %w", err)
		}
		pipe := sshProxyInput{ctx: ctx, file: file}
		if err := raw.Control(func(fd uintptr) { pipe.descriptor = int32(fd) }); err != nil {
			return nil, fmt.Errorf("access OpenSSH input descriptor: %w", err)
		}
		input = pipe
	}
	return input, nil
}

// sshProxyInput waits for OpenSSH's inherited pipe without changing its file
// flags. Periodic cancellation checks let the relay join an idle reader when the
// controller ends the connection.
type sshProxyInput struct {
	ctx        context.Context
	file       *os.File
	descriptor int32
}

func (p sshProxyInput) Read(b []byte) (int, error) {
	descriptors := []unix.PollFd{{Fd: p.descriptor, Events: unix.POLLIN}}
	for p.ctx.Err() == nil {
		ready, err := unix.Poll(descriptors, 100)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if ready > 0 && p.ctx.Err() == nil {
			return p.file.Read(b)
		}
	}
	return 0, p.ctx.Err()
}
