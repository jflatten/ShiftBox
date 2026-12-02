//go:build !windows && (!darwin || !cgo)

package main

import (
	"context"
	"errors"
)

var errUnsupportedClaude = errors.New("Claude Desktop is unavailable on this platform")

func installedClaudeDesktop(context.Context) (string, string, error) {
	return "", "", errUnsupportedClaude
}
func openClaudeDesktop(context.Context, string, string) error { return errUnsupportedClaude }
