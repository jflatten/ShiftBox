package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const (
	sshConfigStart = "# BEGIN SHIFTBOX WORKSPACE SSH"
	sshConfigEnd   = "# END SHIFTBOX WORKSPACE SSH"
	sshAliasPrefix = "shiftbox-"
)

type sshConfigPaths struct {
	ConfigFile         string
	AliasStateFile     string
	ClaudeSettingsFile string
	HelperExecutable   string
	PinDir             string
}

type sshAliasWorkspace struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	ClaudeOnLaunch bool   `json:"claudeOnLaunch,omitempty"`
}

// reconcileSSHConfig writes the current authoritative discovery snapshot. The
// private alias history is retained separately, including ineligible workspaces.
func reconcileSSHConfig(paths sshConfigPaths, origin, accountID string, eligible []sshAliasWorkspace) error {
	origin, err := canonicalSSHOrigin(origin)
	if err != nil {
		return err
	}
	if (accountID == "" && len(eligible) > 0) || strings.IndexFunc(accountID, unicode.IsControl) >= 0 {
		return errors.New("invalid workspace SSH account")
	}
	for _, path := range []string{paths.ConfigFile, paths.AliasStateFile, paths.HelperExecutable, paths.PinDir} {
		if !filepath.IsAbs(path) || strings.IndexFunc(path, unicode.IsControl) >= 0 {
			return errors.New("workspace SSH paths must be absolute and contain no control characters")
		}
	}
	if err := os.MkdirAll(filepath.Dir(paths.AliasStateFile), 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(paths.AliasStateFile+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := lockAliases(lock); err != nil {
		return err
	}

	configPath, err := sshConfigTarget(paths.ConfigFile)
	if err != nil {
		return err
	}
	config, mode, err := readSSHUserConfig(configPath)
	if err != nil {
		return err
	}
	userConfig, err := withoutSSHManagedBlock(config)
	if err != nil {
		return err
	}
	if accountID == "" {
		// An unpaired helper still owns its previous block. Clear that block
		// without depending on which account installed it or rewriting history.
		return paths.publishWorkspaceConfig(configPath, config, nil, userConfig, mode)
	}
	previous, err := os.ReadFile(paths.AliasStateFile)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	histories := make(map[string]map[string]string)
	if len(previous) > 0 {
		if err := json.Unmarshal(previous, &histories); err != nil || histories == nil {
			return errors.New("invalid workspace SSH alias history")
		}
	}
	scope := origin + "\x00" + accountID
	names := histories[scope]
	if names == nil {
		names = make(map[string]string)
		histories[scope] = names
	}
	used, err := sshUserAliases(userConfig, filepath.Dir(paths.ConfigFile))
	if err != nil {
		return err
	}
	// A command using a saved alias from a different account must never resolve
	// to the current account's similarly named workspace.
	for olderScope, olderNames := range histories {
		if olderScope == scope {
			continue
		}
		for _, alias := range olderNames {
			used[alias] = true
		}
	}
	managed, err := renderSSHManagedBlock(paths, origin, accountID, eligible, names, used)
	if err != nil {
		return err
	}
	state, err := json.MarshalIndent(histories, "", "  ")
	if err != nil {
		return err
	}
	// Reserving new names before the SSH config replacement keeps the same
	// aliases on retry, even if updating the config fails.
	if err := replaceSSHFile(paths.AliasStateFile, previous, append(state, '\n'), 0600); err != nil {
		return err
	}
	if bytes.Contains(config, []byte("\r\n")) {
		managed = bytes.ReplaceAll(managed, []byte("\n"), []byte("\r\n"))
	}
	return paths.publishWorkspaceConfig(configPath, config, managed, userConfig, mode)
}

func renderSSHManagedBlock(paths sshConfigPaths, origin, accountID string, eligible []sshAliasWorkspace,
	history map[string]string, used map[string]bool,
) ([]byte, error) {
	for id, alias := range history {
		if !validManagedAlias(alias) || used[alias] {
			delete(history, id)
			continue
		}
		used[alias] = true
	}
	if len(eligible) == 0 {
		return nil, nil
	}
	workspaces := slices.Clone(eligible)
	slices.SortFunc(workspaces, func(a, b sshAliasWorkspace) int { return strings.Compare(a.ID, b.ID) })
	var labels, block bytes.Buffer
	fmt.Fprintln(&labels, sshConfigStart)
	lastID := ""
	for _, workspace := range workspaces {
		hostKeyAlias, knownHosts, err := sshHostPin(origin, workspace.ID, paths.PinDir)
		if err != nil {
			return nil, err
		}
		if workspace.ID == lastID {
			return nil, errors.New("duplicate workspace SSH identity")
		}
		lastID = workspace.ID
		host := history[workspace.ID]
		if host == "" {
			stem := sshAliasStem(workspace.Name)
			host = stem
			for suffix := 2; used[host]; suffix++ {
				host = stem + "-" + strconv.Itoa(suffix)
			}
			history[workspace.ID] = host
			used[host] = true
		}
		// Keep the terminal shortcut and give Claude a host that survives a
		// rename and can never be inherited by a same-name replacement.
		if canonicalWorkspaceUUID(workspace.ID) && !used[workspace.ID] {
			label, err := json.Marshal(workspace)
			if err != nil {
				return nil, err
			}
			fmt.Fprintf(&labels, "%s%s\n", claudeLabelComment, label)
			block.WriteString(paths.sshStanza(workspace.ID, origin, accountID, workspace.ID, hostKeyAlias, knownHosts))
		}
		block.WriteString(paths.sshStanza(host, origin, accountID, workspace.ID, hostKeyAlias, knownHosts))
	}
	// Reopen the top-level user scope after our literal Host stanzas.
	fmt.Fprintf(&block, "\nHost *\n%s\n", sshConfigEnd)
	return append(labels.Bytes(), block.Bytes()...), nil
}

// Browser handoff verifies the same complete stanza that discovery publishes.
func (paths sshConfigPaths) sshStanza(alias, origin, account, workspace, hostKeyAlias, knownHosts string) string {
	pin := strconv.Quote(strings.ReplaceAll(filepath.ToSlash(knownHosts), "%", "%%"))
	return fmt.Sprintf("\nHost %s\n    HostName %s\n    %s\n    HostKeyAlias %s\n    UserKnownHostsFile %s\n",
		alias, alias, paths.sshProxyDirective(origin, account, workspace), hostKeyAlias, pin) +
		"    GlobalKnownHostsFile none\n    KnownHostsCommand none\n    StrictHostKeyChecking yes\n" +
		"    UpdateHostKeys no\n    VerifyHostKeyDNS no\n    CheckHostIP no\n    HostKeyAlgorithms ssh-ed25519\n" +
		"    ProxyUseFdpass no\n    ControlMaster no\n    ControlPath none\n" +
		fmt.Sprintf("    CanonicalizeHostname no\n    ConnectTimeout %d\n", int((sshDialTimeout+sshWaitTimeout).Seconds()))
}

func withoutSSHManagedBlock(config []byte) ([]byte, error) {
	user, _, err := splitSSHManagedBlock(config)
	return user, err
}

// Resolve the target of a dotfiles symlink, retaining the user's symlink.
func sshConfigTarget(path string) (string, error) {
	target, err := filepath.EvalSymlinks(path)
	if errors.Is(err, os.ErrNotExist) {
		if info, statErr := os.Lstat(path); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("SSH config symlink has no readable target")
		}
		return path, nil
	}
	return target, err
}

func splitSSHManagedBlock(config []byte) ([]byte, []byte, error) {
	var user, managed bytes.Buffer
	inside, seen := false, false
	for _, line := range bytes.SplitAfter(config, []byte{'\n'}) {
		switch string(bytes.TrimRight(line, "\r\n")) {
		case sshConfigStart:
			if seen {
				return nil, nil, errors.New("duplicate ShiftBox workspace SSH config block")
			}
			inside, seen = true, true
			managed.Write(line)
		case sshConfigEnd:
			if !inside {
				return nil, nil, errors.New("unmatched ShiftBox workspace SSH config block end")
			}
			inside = false
			managed.Write(line)
		default:
			if inside {
				managed.Write(line)
			} else {
				user.Write(line)
			}
		}
	}
	if inside {
		return nil, nil, errors.New("incomplete ShiftBox workspace SSH config block")
	}
	return user.Bytes(), managed.Bytes(), nil
}

var sshConfigWord = regexp.MustCompile(`"[^"]*"|'[^']*'|[^[:space:]=]+`)

func sshUserAliases(config []byte, dir string) (map[string]bool, error) {
	aliases := make(map[string]bool)
	seen := make(map[string]bool)
	var collect func([]byte, int) error
	collect = func(config []byte, depth int) error {
		if depth > 16 {
			return errors.New("SSH config includes are nested too deeply")
		}
		for _, line := range strings.Split(string(config), "\n") {
			line, _, _ = strings.Cut(line, "#")
			fields := sshConfigWord.FindAllString(line, -1)
			if len(fields) == 0 {
				continue
			}
			switch strings.ToLower(fields[0]) {
			case "host":
				for _, field := range fields[1:] {
					host := strings.Trim(field, "\"'")
					if !strings.ContainsAny(host, "*?!") {
						aliases[strings.ToLower(host)] = true
					}
				}
			case "include":
				for _, field := range fields[1:] {
					pattern := os.ExpandEnv(strings.Trim(field, "\"'"))
					if tail, ok := strings.CutPrefix(pattern, "~/"); ok {
						pattern = filepath.Join(filepath.Dir(dir), tail)
					}
					if !filepath.IsAbs(pattern) {
						pattern = filepath.Join(dir, pattern)
					}
					matches, err := filepath.Glob(pattern)
					if err != nil {
						return err
					}
					for _, match := range matches {
						if seen[match] {
							continue
						}
						seen[match] = true
						included, _, err := readSSHUserConfig(match)
						if err != nil {
							return err
						}
						if err := collect(included, depth+1); err != nil {
							return err
						}
					}
				}
			}
		}
		return nil
	}
	return aliases, collect(config, 0)
}

func sshAliasStem(name string) string {
	stem := strings.Join(strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	}), "-")
	if len(stem) > 40 {
		stem = strings.TrimRight(stem[:40], "-")
	}
	if stem == "" {
		stem = "workspace"
	}
	return sshAliasPrefix + stem
}

func validManagedAlias(alias string) bool {
	return strings.HasPrefix(alias, sshAliasPrefix) && len(alias) <= 63 && len(alias) > len(sshAliasPrefix) &&
		strings.IndexFunc(alias, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-')
		}) < 0
}

func readSSHUserConfig(path string) ([]byte, os.FileMode, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0600, nil
	}
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, 0, errors.New("SSH config is not a regular file")
	}
	data, err := os.ReadFile(path)
	return data, info.Mode().Perm(), err
}

func replaceSSHFile(path string, previous, next []byte, mode os.FileMode) error {
	return writeSSHFile(path, previous, next, mode, nil)
}

func writeSSHFile(path string, previous, next []byte, mode os.FileMode, config *sshConfigPaths) error {
	if bytes.Equal(previous, next) {
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".shiftbox-ssh-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(next)
	modeErr := file.Chmod(mode)
	if err := errors.Join(writeErr, modeErr, file.Close()); err != nil {
		return err
	}
	return publishSSHFile(path, file.Name(), previous, config)
}
