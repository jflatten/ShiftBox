package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Both native packages carry the same deployment-specific or portable settings.
func readBundledHelperOrigin(r io.Reader) (string, error) {
	var settings struct {
		Origin   string `json:"origin"`
		Portable bool   `json:"portable"`
	}
	if err := readHelperResponse(r, &settings, 8<<10); err != nil {
		return "", errors.New("the bundled ShiftBox controller configuration is invalid")
	}
	if settings.Portable {
		return "", nil
	}
	return canonicalSSHOrigin(settings.Origin)
}

func helperOrigin(ctx context.Context, configured, executable, dataDir string, prompt func(context.Context) (string, error)) (string, error) {
	if configured != "" {
		return canonicalSSHOrigin(configured)
	}
	bundled, err := bundledHelperOrigin(executable)
	if err != nil || bundled != "" {
		return bundled, err
	}
	file := filepath.Join(dataDir, "controller-origin")
	previous, err := os.ReadFile(file)
	if err == nil {
		return canonicalSSHOrigin(strings.TrimSpace(string(previous)))
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	value, err := prompt(ctx)
	if err != nil {
		return "", err
	}
	origin, err := canonicalSSHOrigin(strings.TrimSpace(value))
	if err != nil {
		return "", err
	}
	temp, err := os.CreateTemp(dataDir, ".controller-origin-")
	if err != nil {
		return "", err
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.WriteString(origin + "\n")
	if err := errors.Join(writeErr, temp.Close()); err != nil {
		return "", err
	}
	if err := os.Rename(temp.Name(), file); err != nil {
		return "", err
	}
	return origin, nil
}
