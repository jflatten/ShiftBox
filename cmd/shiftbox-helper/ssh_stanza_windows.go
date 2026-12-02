package main

import (
	"path/filepath"
	"strings"
	"syscall"
)

func (paths sshConfigPaths) sshProxyDirective(origin, account, workspace string) string {
	args := []string{filepath.ToSlash(paths.HelperExecutable), "proxy", "--origin", origin, "--account", account,
		"--workspace", workspace, "--pin-dir", filepath.ToSlash(paths.PinDir)}
	for i, arg := range args {
		args[i] = syscall.EscapeArg(strings.ReplaceAll(arg, "%", "%%"))
	}
	return "ProxyCommand " + strings.Join(args, " ")
}
