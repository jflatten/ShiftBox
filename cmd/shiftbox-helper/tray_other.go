//go:build !windows && (!darwin || !cgo)

package main

func startHelperTray(string) (func(), error) { return func() {}, nil }
