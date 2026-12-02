//go:build darwin && cgo

package main

/*
#cgo LDFLAGS: -framework AppKit
#include <stdlib.h>
int shiftbox_claude_desktop(char **path, char **version);
*/
import "C"

import (
	"context"
	"errors"
	"os/exec"
	"unsafe"
)

func installedClaudeDesktop(context.Context) (string, string, error) {
	var path, version *C.char
	ok := C.shiftbox_claude_desktop(&path, &version)
	defer C.free(unsafe.Pointer(path))
	defer C.free(unsafe.Pointer(version))
	if ok == 0 {
		return "", "", errors.New("Claude Desktop bundle or version is unavailable")
	}
	return C.GoString(path), C.GoString(version), nil
}

func openClaudeDesktop(ctx context.Context, app, link string) error {
	return exec.CommandContext(ctx, "/usr/bin/open", "-a", app, link).Run()
}
