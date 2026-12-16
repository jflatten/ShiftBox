package security

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Repository is created only from the installation settings. The write-only
// token belongs to the controller, never to a guest or workspace checkout.
type Repository struct {
	URL   string `json:"url"`
	Token string `json:"-"`
}

type Selection struct {
	Label        string `json:"label"`
	Commit       string `json:"commit"`
	FalcoPaths   Paths  `json:"falcoPaths,omitempty"`
	PremptiPaths Paths  `json:"premptiPaths,omitempty"`
}

var (
	ErrRepository   = errors.New("security repository unavailable")
	fullCommit      = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	refLabel        = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._/@+-]{0,199}$`)
	repositoryHost  = regexp.MustCompile(`^[A-Za-z0-9.-]+$`)
	sharedAddresses = netip.MustParsePrefix("100.64.0.0/10")
)

func permittedGitAddress(addr netip.Addr) bool {
	addr = addr.Unmap()
	return addr.IsGlobalUnicast() && !addr.IsPrivate() && !sharedAddresses.Contains(addr)
}

// Reject URL features that Git and the controller can parse differently.
// Resolve only after the authorization transaction has committed.
func ValidateRepository(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || !strings.HasPrefix(raw, "https://") || u.User != nil || u.Hostname() == "" ||
		strings.ContainsAny(raw, "?#%\\ \t\n\r") || strings.HasSuffix(u.Host, ":") ||
		!fs.ValidPath(strings.TrimPrefix(u.Path, "/")) || u.Path == "/." {
		return ErrRepository
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return ErrRepository
		}
	}
	host := strings.ToLower(u.Hostname())
	if ip, err := netip.ParseAddr(host); err == nil {
		if !permittedGitAddress(ip) {
			return ErrRepository
		}
	} else if !repositoryHost.MatchString(host) || !strings.Contains(host, ".") || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".") || strings.Contains(host, "..") {
		return ErrRepository
	}
	return nil
}

type gitRemote struct {
	repository Repository
	resolve    string
	ca         string
}

func (r Repository) remote(ctx context.Context) (gitRemote, error) {
	if ValidateRepository(r.URL) != nil || strings.ContainsAny(r.Token, "\x00\r\n") || len(r.Token) > 8192 {
		return gitRemote{}, ErrRepository
	}
	u, _ := url.Parse(r.URL)
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		port = "443"
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return gitRemote{}, ErrRepository
	}
	local, err := net.InterfaceAddrs()
	if err != nil {
		return gitRemote{}, ErrRepository
	}
	pinned := ips[0].Unmap()
	for _, ip := range ips {
		if !permittedGitAddress(ip) {
			return gitRemote{}, ErrRepository
		}
		for _, a := range local {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip.AsSlice()) {
				return gitRemote{}, ErrRepository
			}
		}
		if ip.Unmap().Is4() {
			pinned = ip.Unmap()
		}
	}
	remote := gitRemote{repository: r}
	if _, err := netip.ParseAddr(host); err != nil {
		address := pinned.String()
		if pinned.Is6() {
			address = "[" + address + "]"
		}
		remote.resolve = host + ":" + port + ":" + address
	}
	return remote, nil
}

// The command boundary owns all configuration, limits and diagnostics. A
// shallow fetch keeps the pack intact so the file limit also bounds its size.
func (r gitRemote) run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	git, err := exec.LookPath("git")
	if err != nil {
		return nil, ErrRepository
	}
	config := []string{
		"-c", "http.followRedirects=false", "-c", "core.hooksPath=/dev/null", "-c", "credential.helper=",
		"-c", "fetch.unpackLimit=1", "-c", "fetch.fsckObjects=true", "-c", "gc.auto=0",
		"-c", "http.lowSpeedLimit=1", "-c", "http.lowSpeedTime=10",
	}
	if r.resolve != "" {
		config = append(config, "-c", "http.curloptResolve="+r.resolve)
	}
	env := []string{
		"PATH=/usr/bin:/bin", "HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_ALLOW_PROTOCOL=https", "GIT_TERMINAL_PROMPT=0", "GIT_CEILING_DIRECTORIES=" + filepath.Dir(dir),
	}
	if r.ca != "" {
		env = append(env, "GIT_SSL_CAINFO="+r.ca)
	}
	if r.repository.Token != "" && (args[0] == "ls-remote" || args[0] == "fetch") {
		// Passing the secret as a command argument would expose it in process listings.
		user := "x-access-token"
		if strings.HasPrefix(r.repository.URL, "https://bitbucket.org/") {
			user = "x-token-auth"
		}
		basic := base64.StdEncoding.EncodeToString([]byte(user + ":" + r.repository.Token))
		env = append(env, "SHIFTBOX_AUTH=Authorization: Basic "+basic)
		config = append(config, "--config-env=http.extraHeader=SHIFTBOX_AUTH")
	}
	argv := []string{"-ec", `ulimit -c 0; ulimit -f 32768; exec "$@"`, "git-limit", git}
	argv = append(argv, config...)
	cmd := exec.CommandContext(ctx, "/bin/sh", append(argv, args...)...)
	cmd.Dir, cmd.Env = dir, env
	cmd.WaitDelay = time.Second
	output, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil, ErrRepository
	}
	data, readErr := io.ReadAll(io.LimitReader(output, (1<<20)+1))
	output.Close()
	if cmd.Wait() != nil || readErr != nil || len(data) > 1<<20 {
		return nil, ErrRepository
	}
	return data, nil
}

func (r Repository) List(ctx context.Context) ([]Selection, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	remote, err := r.remote(ctx)
	if err != nil {
		return nil, err
	}
	return remote.list(ctx)
}

func (r gitRemote) list(ctx context.Context) ([]Selection, error) {
	dir, err := os.MkdirTemp("", "shiftbox-refs-")
	if err != nil {
		return nil, ErrRepository
	}
	defer os.RemoveAll(dir)
	refs, err := r.run(ctx, dir, "ls-remote", "--heads", "--tags", "--", r.repository.URL)
	if err != nil {
		return nil, err
	}
	// Git lists annotated tag objects followed by their peeled identities.
	byName := make(map[string]string)
	for line := range strings.SplitSeq(strings.TrimSpace(string(refs)), "\n") {
		commit, ref, ok := strings.Cut(line, "\t")
		if !ok || !fullCommit.MatchString(commit) || (!strings.HasPrefix(ref, "refs/heads/") && !strings.HasPrefix(ref, "refs/tags/")) {
			return nil, ErrRepository
		}
		name := strings.TrimSuffix(ref, "^{}")
		if !refLabel.MatchString(name) {
			continue
		}
		if _, found := byName[name]; !found || name != ref {
			byName[name] = commit
		}
	}
	list := make([]Selection, 0, len(byName))
	for name, commit := range byName {
		list = append(list, Selection{Label: name, Commit: commit})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Label < list[j].Label })
	return list, nil
}

func (r Repository) Read(ctx context.Context, s Selection) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	remote, err := r.remote(ctx)
	if err != nil {
		return nil, err
	}
	return remote.read(ctx, s)
}

// Paths preserves engine load order. Newlines are excluded by validNativePath,
// so the empty legacy key and ordered native keys are unambiguous.
type Paths []string

func (p Paths) Value() (driver.Value, error) { return strings.Join(p, "\n"), nil }

func (p *Paths) Scan(src any) error {
	text, ok := src.(string)
	if !ok {
		return ErrSnapshot
	}
	*p = nil
	if text != "" {
		*p = strings.Split(text, "\n")
	}
	return nil
}

func (s Selection) Valid() bool {
	if !fullCommit.MatchString(s.Commit) {
		return false
	}
	if s.FalcoPaths == nil && s.PremptiPaths == nil {
		return true
	}
	if len(s.FalcoPaths) == 0 || len(s.PremptiPaths) == 0 {
		return false
	}
	seen := map[string]bool{}
	for _, group := range []Paths{s.FalcoPaths, s.PremptiPaths} {
		for _, path := range group {
			if seen[path] || !validNativePath(path) {
				return false
			}
			seen[path] = true
		}
	}
	return true
}

func (r Repository) Files(ctx context.Context, commit string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	remote, err := r.remote(ctx)
	if err != nil {
		return nil, err
	}
	return remote.files(ctx, commit)
}

func (r gitRemote) files(ctx context.Context, commit string) ([]string, error) {
	files := []string{}
	err := r.withTree(ctx, commit, func(blobs map[string]string, read func(string) ([]byte, error)) error {
		for name := range blobs {
			if validNativePath(name) {
				files = append(files, name)
			}
		}
		sort.Strings(files)
		return nil
	})
	return files, err
}

func (r gitRemote) read(ctx context.Context, s Selection) ([]byte, error) {
	if !s.Valid() {
		return nil, ErrRepository
	}
	if len(s.FalcoPaths) == 0 {
		var data []byte
		err := r.withTree(ctx, s.Commit, func(_ map[string]string, read func(string) ([]byte, error)) error {
			var err error
			data, err = read("shiftbox-security.json")
			return err
		})
		return data, err
	}
	f, p, err := r.selectedFiles(ctx, s)
	if err != nil {
		return nil, err
	}
	m, err := NativeFiles(f, p)
	if err != nil {
		return nil, err
	}
	return json.Marshal(m)
}

func (r gitRemote) selectedFiles(ctx context.Context, s Selection) ([]NativeFile, []NativeFile, error) {
	if !s.Valid() {
		return nil, nil, ErrRepository
	}
	var f, p []NativeFile
	err := r.withTree(ctx, s.Commit, func(_ map[string]string, read func(string) ([]byte, error)) error {
		remaining := 1 << 20
		load := func(paths Paths) ([]NativeFile, error) {
			files := make([]NativeFile, 0, len(paths))
			for _, name := range paths {
				raw, err := read(name)
				if err != nil {
					return nil, err
				}
				remaining -= len(raw)
				if remaining < 0 {
					return nil, invalidRule("manifest", "", "invalid_entry")
				}
				files = append(files, NativeFile{Path: name, YAML: string(raw)})
			}
			return files, nil
		}
		var err error
		f, err = load(s.FalcoPaths)
		if err != nil {
			return err
		}
		p, err = load(s.PremptiPaths)
		return err
	})
	return f, p, err
}

// Fetch one immutable tree without checking out files. Resolve selected names
// by exact lookup and read objects by ID so Git never interprets a pathspec.
func (r gitRemote) withTree(ctx context.Context, commit string, visit func(map[string]string, func(string) ([]byte, error)) error) error {
	if !fullCommit.MatchString(commit) {
		return ErrRepository
	}
	dir, err := os.MkdirTemp("", "shiftbox-rules-")
	if err != nil {
		return ErrRepository
	}
	defer os.RemoveAll(dir)
	run := func(args ...string) ([]byte, error) { return r.run(ctx, dir, args...) }
	format := "sha1"
	if len(commit) == 64 {
		format = "sha256"
	}
	if _, err := run("init", "--bare", "--template=", "--object-format="+format); err != nil {
		return err
	}
	if _, err := run("fetch", "--depth=1", "--no-tags", "--no-recurse-submodules", "--no-auto-maintenance", "--", r.repository.URL, commit); err != nil {
		return err
	}
	head, err := run("rev-parse", "--verify", "FETCH_HEAD^{commit}")
	if err != nil || string(bytes.TrimSpace(head)) != commit {
		return ErrRepository
	}
	entries, err := run("ls-tree", "-rz", commit)
	if err != nil {
		return err
	}
	blobs := map[string]string{}
	for entry := range strings.SplitSeq(string(entries), "\x00") {
		info, name, ok := strings.Cut(entry, "\t")
		fields := strings.Fields(info)
		if ok && len(fields) == 3 && (fields[0] == "100644" || fields[0] == "100755") && fields[1] == "blob" && fullCommit.MatchString(fields[2]) {
			blobs[name] = fields[2]
		}
	}
	return visit(blobs, func(name string) ([]byte, error) {
		id, ok := blobs[name]
		if !ok {
			return nil, ErrRepository
		}
		return run("cat-file", "blob", id)
	})
}
