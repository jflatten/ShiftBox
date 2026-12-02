//go:build !windows

package main

func startHelperTray(string) (func(), error) { return func() {}, nil }
