package guest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/security"
)

const hookCommand = "/usr/local/bin/shiftbox-security-hook"
const hookSocket = credentialDirectory + "/security.sock"
const hookLauncher = "#!/bin/sh\nexec /run/shiftbox-credentials/shiftbox security-hook\n"

var errHook = errors.New("security hook unavailable")

// SecurityTarget runs in the remote developer's filesystem. A Write may name
// a new file, but existing components must not redirect the lookup.
func SecurityTarget(root, cwd, path string) (string, error) {
	return workspacePath(root, cwd, path, false)
}

func workspacePath(root, cwd, path string, allowRoot bool) (string, error) {
	if !filepath.IsAbs(root) || !filepath.IsAbs(cwd) || path == "" || strings.ContainsRune(path, 0) {
		return "", errHook
	}
	for _, v := range []string{cwd, path} {
		if slices.Contains(strings.Split(v, "/"), "..") {
			return "", errHook
		}
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	var rel string
	for _, v := range []string{cwd, path} {
		r, err := filepath.Rel(root, v)
		if err != nil || !filepath.IsLocal(r) {
			return "", errHook
		}
		current := root
		for _, part := range strings.Split(r, "/") {
			current = filepath.Join(current, part)
			info, err := os.Lstat(current)
			if errors.Is(err, os.ErrNotExist) {
				break
			}
			if err != nil || info.Mode()&os.ModeSymlink != 0 {
				return "", errHook
			}
		}
		rel = r
	}
	if !allowRoot && rel == "." {
		return "", errHook
	}
	return filepath.ToSlash(rel), nil
}

func InstallSecurityHook(root string) error { return registration(root, true) }

// Only replace our own entry. Keep unknown settings, including exact numbers,
// and refuse malformed or redirected settings instead of resetting them.
func registration(root string, install bool) error {
	dir := filepath.Join(root, ".claude")
	if install {
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return errHook
		}
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return errHook
	}
	d, err := os.OpenRoot(dir)
	if err != nil {
		return errHook
	}
	defer d.Close()
	const file = "settings.local.json"
	data := map[string]any{}
	info, err = d.Lstat(file)
	if err == nil {
		if !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return errHook
		}
		b, err := d.ReadFile(file)
		if err != nil || !jsontext.Value(b).IsValid() {
			return errHook
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber()
		if dec.Decode(&data) != nil || data == nil {
			return errHook
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return errHook
	}
	if _, ok := data["hooks"]; !ok {
		data["hooks"] = map[string]any{}
	}
	hooks, ok := data["hooks"].(map[string]any)
	if !ok {
		return errHook
	}
	if _, ok := hooks["PreToolUse"]; !ok {
		hooks["PreToolUse"] = []any{}
	}
	entries, ok := hooks["PreToolUse"].([]any)
	if !ok {
		return errHook
	}
	const matcher = "^(Edit|Write|Read|Glob|Grep|WebFetch|Bash)$"
	upgrade := false
	count := 0
	for _, entry := range entries {
		group, ok := entry.(map[string]any)
		if !ok {
			return errHook
		}
		list, ok := group["hooks"].([]any)
		if !ok {
			return errHook
		}
		for _, item := range list {
			h, ok := item.(map[string]any)
			if !ok {
				return errHook
			}
			if h["command"] == hookCommand {
				// Only widen an isolated, managed entry. Never add tool events
				// to someone else's hook in a shared matcher group.
				if install && group["matcher"] == "^(Edit|Write)$" && len(list) == 1 {
					group["matcher"] = matcher
					upgrade = true
				}
				if group["matcher"] != matcher || h["type"] != "command" || h["async"] == true {
					return errHook
				}
				count++
			}
		}
	}
	if count > 1 || data["disableAllHooks"] == true {
		return errHook
	}
	if count == 1 && !upgrade {
		return nil
	}
	if !install {
		return errHook
	}
	if count == 0 {
		hooks["PreToolUse"] = append(entries, map[string]any{"matcher": matcher, "hooks": []any{map[string]any{"type": "command", "command": hookCommand, "timeout": 10}}})
	}
	tmp := ".shiftbox-" + uuid.NewString()
	f, err := d.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errHook
	}
	defer d.Remove(tmp)
	err = json.NewEncoder(f).Encode(data)
	if f.Close() != nil || err != nil {
		return errHook
	}
	return d.Rename(tmp, file)
}

func hookVerdict(mode security.Mode, d security.Decision, err error) ([]byte, security.Decision, bool) {
	if mode == security.Off {
		return nil, "", false
	}
	degraded := err != nil || d != security.Deny && d != security.Ask && d != security.Defer
	if mode == security.Monitor {
		if degraded {
			return nil, security.Defer, true
		}
		switch d {
		case security.Deny:
			d = security.WouldBlock
		case security.Ask:
			d = security.WouldAsk
		}
		return nil, d, false
	}
	reason := "Workspace security policy"
	if degraded {
		d = security.Deny
		reason = "Workspace policy decision unavailable"
	}
	if d == security.Defer {
		return nil, d, false
	}
	b, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PreToolUse", "permissionDecision": d, "permissionDecisionReason": reason}})
	return b, d, degraded
}

// These optional values cross only the two guest Unix sockets in native
// Monitor and Enforce modes. Preserve explicit false and empty replacement text. Never
// include them in a security event, persisted policy or diagnostic.
type privateToolOptions struct {
	Content        *string `json:"content,omitempty"`
	OldString      *string `json:"old_string,omitempty"`
	NewString      *string `json:"new_string,omitempty"`
	ReplaceAll     *bool   `json:"replace_all,omitempty"`
	Pattern        *string `json:"pattern,omitempty"`
	DisableSandbox *bool   `json:"dangerouslyDisableSandbox,omitempty"`
}

func (o privateToolOptions) forTool(tool string) privateToolOptions {
	switch tool {
	case "Edit":
		return privateToolOptions{OldString: o.OldString, NewString: o.NewString, ReplaceAll: o.ReplaceAll}
	case "Write":
		return privateToolOptions{Content: o.Content}
	case "Glob", "Grep":
		return privateToolOptions{Pattern: o.Pattern}
	case "Bash":
		return privateToolOptions{DisableSandbox: o.DisableSandbox}
	}
	return privateToolOptions{}
}

func (o privateToolOptions) valid(tool string) bool {
	if o != o.forTool(tool) || (o.Pattern != nil && len(*o.Pattern) > 4096) {
		return false
	}
	size := 0
	for _, v := range []*string{o.Content, o.OldString, o.NewString} {
		if v != nil {
			size += len(*v)
		}
	}
	return size <= 256<<10
}

type privateToolInput struct {
	FilePath string `json:"file_path,omitempty"`
	Path     string `json:"path,omitempty"`
	URL      string `json:"url,omitempty"`
	Command  string `json:"command,omitempty"`
	privateToolOptions
}

type hookRequest struct {
	privateToolOptions
	Tool, Target, Session string
	Cwd                   string `json:",omitempty"`
}

const nativeEnforce security.Mode = "native-enforce"
const nativeMonitor security.Mode = "native-monitor"

func targetKey(path string) string {
	sum := sha256.Sum256([]byte(path))
	return hex.EncodeToString(sum[:])
}
func cleanHook(root string, raw []byte) (hookRequest, error)  { return hookFields(root, raw, false) }
func nativeHook(root string, raw []byte) (hookRequest, error) { return hookFields(root, raw, true) }

// Only these added tools bypass legacy policies, which never covered them.
func nativeOnly(tool string) bool {
	switch tool {
	case "Read", "Glob", "Grep", "WebFetch", "Bash":
		return true
	}
	return false
}

// The WebFetch rules evaluate destinations. Do not expose paths, queries,
// fragments, userinfo or prompts even to the private worker.
func fetchDestination(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || strings.Contains(u.Hostname(), "%") {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return u.Scheme + "://" + host
}

func hookFields(root string, raw []byte, native bool) (hookRequest, error) {
	var in struct {
		Event   string           `json:"hook_event_name"`
		Tool    string           `json:"tool_name"`
		Cwd     string           `json:"cwd"`
		Session string           `json:"session_id"`
		Input   privateToolInput `json:"tool_input"`
	}
	if json.Unmarshal(raw, &in) != nil || in.Event != "PreToolUse" || (in.Tool != "Edit" && in.Tool != "Write" && !(native && nativeOnly(in.Tool))) {
		return hookRequest{}, errHook
	}
	r := hookRequest{Tool: in.Tool}
	if native {
		r.Cwd = filepath.Clean(in.Cwd)
		r.privateToolOptions = in.Input.forTool(in.Tool)
	}
	switch in.Tool {
	case "WebFetch", "Bash":
		if _, err := workspacePath(root, in.Cwd, ".", true); err != nil {
			return hookRequest{}, err
		}
		if in.Tool == "WebFetch" {
			r.Target = fetchDestination(in.Input.URL)
		} else {
			r.Target = in.Input.Command
		}
	default:
		target := in.Input.FilePath
		search := in.Tool == "Glob" || in.Tool == "Grep"
		if search {
			target = in.Input.Path
			if target == "" {
				target = "."
			}
		}
		path, err := workspacePath(root, in.Cwd, target, search)
		if err != nil {
			return hookRequest{}, err
		}
		if native {
			r.Target = filepath.Join(root, path)
		} else {
			r.Target = targetKey(path)
		}
	}
	if in.Session != "" {
		r.Session = uuid.NewSHA1(uuid.NameSpaceURL, []byte("shiftbox-session/"+in.Session)).String()
	}
	if !r.validFor(native) {
		return hookRequest{}, errHook
	}
	return r, nil
}

func legacySkip(raw []byte) bool {
	var h struct {
		Event string `json:"hook_event_name"`
		Tool  string `json:"tool_name"`
	}
	return json.Unmarshal(raw, &h) == nil && h.Event == "PreToolUse" && nativeOnly(h.Tool)
}

// Off has no listener, so no hook input is read. The remote adapter only
// accepts a mode from the local broker, never from Claude's input.
func runSecurityHook(in io.Reader, out io.Writer) {
	runSecurityHookAt(in, out, credentialDirectory)
}

func runSecurityHookAt(in io.Reader, out io.Writer, dir string) {
	// The guest publishes only its mode in this directory. During broker
	// recovery an installed Enforce adapter still owes Claude a decision.
	unavailable := func() {
		marker, err := os.ReadFile(filepath.Join(dir, "security.mode"))
		if err == nil && (security.Mode(marker) == security.Enforce || security.Mode(marker) == nativeEnforce) {
			if raw, err := io.ReadAll(io.LimitReader(in, (1<<20)+1)); err == nil && security.Mode(marker) == security.Enforce && legacySkip(raw) {
				return
			}
			b, _, _ := hookVerdict(security.Enforce, "", errHook)
			_, _ = out.Write(b)
		}
	}
	conn, err := net.DialTimeout("unix", filepath.Join(dir, "security.sock"), time.Second)
	if err != nil {
		unavailable()
		return
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	dec := json.NewDecoder(io.LimitReader(conn, 1024))
	var mode security.Mode
	if dec.Decode(&mode) != nil || mode != security.Monitor && mode != security.Enforce && mode != nativeMonitor && mode != nativeEnforce {
		unavailable()
		return
	}
	root := os.Getenv("CLAUDE_PROJECT_DIR")
	if root == "" {
		root, _ = os.Getwd()
	}
	parse := cleanHook
	native := mode == nativeMonitor || mode == nativeEnforce
	if native {
		if mode == nativeEnforce {
			mode = security.Enforce
		} else {
			mode = security.Monitor
		}
		parse = nativeHook
	}
	raw, err := io.ReadAll(io.LimitReader(in, (1<<20)+1))
	var d security.Decision
	if err == nil {
		r, parseErr := parse(root, raw)
		if parseErr != nil && !native && legacySkip(raw) {
			// Tell the broker this is an intentional no-op, not a failed
			// Edit or Write interception. No tool input crosses the socket.
			_ = json.NewEncoder(conn).Encode(hookRequest{Tool: "skip"})
			return
		}
		if parseErr == nil && len(raw) <= 1<<20 && json.NewEncoder(conn).Encode(r) == nil {
			err = dec.Decode(&d)
		} else {
			err = errHook
		}
	}
	b, _, _ := hookVerdict(mode, d, err)
	if len(b) > 0 {
		_, _ = out.Write(b)
	}
}
