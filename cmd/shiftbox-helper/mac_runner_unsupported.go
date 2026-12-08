//go:build !darwin || !cgo

package main

import (
	"context"
	"errors"
)

func runMacHelper(context.Context, string, string, bool) error {
	return errors.New("the menu bar helper requires a native macOS build")
}

func runMacUpdateMaintenance(context.Context, string) error {
	return errors.New("updating the installed helper requires macOS")
}
