package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var peekOpenSSHPipe = windows.NewLazySystemDLL("kernel32.dll").NewProc("PeekNamedPipe")

func proxyInput(ctx context.Context, input io.Reader) (io.Reader, error) {
	file, ok := input.(*os.File)
	if !ok {
		return input, ctx.Err()
	}
	kind, err := windows.GetFileType(windows.Handle(file.Fd()))
	if err != nil {
		return nil, fmt.Errorf("identify OpenSSH input: %w", err)
	}
	switch kind {
	case windows.FILE_TYPE_PIPE:
		return windowsProxyInput{ctx, file}, nil
	case windows.FILE_TYPE_DISK:
		return file, nil
	default:
		return nil, fmt.Errorf("OpenSSH proxy input must be a pipe or a file")
	}
}

// OpenSSH passes a synchronous binary pipe as stdin. Only read available bytes
// so a controller disconnect can stop an idle reader without closing its handle.
type windowsProxyInput struct {
	ctx  context.Context
	file *os.File
}

func (p windowsProxyInput) Read(data []byte) (int, error) {
	for p.ctx.Err() == nil {
		var available uint32
		ok, _, err := peekOpenSSHPipe.Call(p.file.Fd(), 0, 0, 0, uintptr(unsafe.Pointer(&available)), 0)
		if ok == 0 {
			if errors.Is(err, windows.ERROR_BROKEN_PIPE) {
				return 0, io.EOF
			}
			return 0, fmt.Errorf("read OpenSSH pipe: %w", err)
		}
		if available > 0 {
			return p.file.Read(data[:min(len(data), int(available))])
		}
		select {
		case <-p.ctx.Done():
			return 0, p.ctx.Err()
		case <-time.After(15 * time.Millisecond):
		}
	}
	return 0, p.ctx.Err()
}

func publishSSHPin(staged, destination string) error {
	from, err := windows.UTF16PtrFromString(staged)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	// The complete temporary file is on the same volume. Omit REPLACE_EXISTING
	// so the first publisher wins even if two helpers observed a missing pin.
	return windows.MoveFileEx(from, to, 0)
}
