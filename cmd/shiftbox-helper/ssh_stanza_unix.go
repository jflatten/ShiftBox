//go:build !windows

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
)

func publishSSHFile(path, temp string, previous []byte, _ *sshConfigPaths) error {
	current, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !bytes.Equal(current, previous) || (previous == nil) != errors.Is(err, os.ErrNotExist) {
		return errors.New("workspace SSH config changed during reconciliation; retry")
	}
	return os.Rename(temp, path)
}

func sshShellArgument(value string) string {
	value = strings.ReplaceAll(value, "%", "%%")
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func (paths sshConfigPaths) sshProxyDirective(origin, account, workspace string) string {
	return fmt.Sprintf("ProxyCommand exec %s proxy --origin %s --account %s --workspace %s --pin-dir %s",
		sshShellArgument(paths.HelperExecutable), sshShellArgument(origin), sshShellArgument(account),
		sshShellArgument(workspace), sshShellArgument(paths.PinDir))
}
