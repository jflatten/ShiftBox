//go:build !darwin || !cgo

package main

import "context"

func installedClaudeDesktop() (string, string, error)         { return "", "", errNativeHelper }
func openClaudeDesktop(context.Context, string, string) error { return errNativeHelper }
