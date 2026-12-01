package guest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type claudeActivitySample struct {
	Primary   string
	Active    bool
	SampledAt time.Time
}

var errClaudeObservation = errors.New("Claude session activity is unavailable")
var claudeVersionFile = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+([-+][[:alnum:]_.-]+)?$`)

type claudeSessionState struct {
	Kind       string
	State      string
	Status     string
	WaitingFor string
	PID        int
}

func (s claudeSessionState) working() (active, known bool) {
	switch s.Kind {
	case "interactive":
		if s.State != "" || s.WaitingFor != "" && s.Status != "waiting" {
			return false, false
		}
		switch s.Status {
		case "busy":
			return true, true
		case "idle", "waiting":
			return false, true
		}
	case "background":
		switch s.Status {
		case "", "idle", "busy", "waiting":
		default:
			return false, false
		}
		switch s.State {
		case "working":
			if s.Status == "waiting" || s.WaitingFor != "" {
				return false, false
			}
			return true, true
		case "blocked", "done", "failed", "stopped":
			return false, s.Status != "busy"
		}
	}
	return false, false
}

func claudeSessionsActive(r io.Reader, live []int) (bool, error) {
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || len(data) > limit {
		return false, errClaudeObservation
	}
	var sessions []claudeSessionState
	if err := json.Unmarshal(data, &sessions); err != nil || sessions == nil {
		return false, errClaudeObservation
	}
	seen := make(map[int]bool)
	unknown := false
	for _, s := range sessions {
		active, known := s.working()
		if active {
			return true, nil
		}
		unknown = unknown || !known
		seen[s.PID] = true
	}
	for _, pid := range live {
		if !seen[pid] {
			unknown = true
		}
	}
	if unknown {
		return false, errClaudeObservation
	}
	return false, nil
}

type claudeRuntime struct {
	path   string
	config string
	pids   []int
}

// A remote home may contain several Desktop releases. The Linux process image
// identifies the executable actually in use, even when it is absent from PATH.
func findClaudeRuntime(dir, proc string) (claudeRuntime, error) {
	var runtime claudeRuntime
	entries, err := os.ReadDir(dir)
	if err != nil {
		return runtime, errClaudeObservation
	}
	installed := make(map[string]bool)
	for _, entry := range entries {
		if !claudeVersionFile.MatchString(entry.Name()) || !entry.Type().IsRegular() {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Mode().Perm()&0111 == 0 {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		installed[path] = true
	}
	if len(installed) == 0 {
		return runtime, errClaudeObservation
	}
	processes, err := os.ReadDir(proc)
	if err != nil {
		return runtime, errClaudeObservation
	}
	for _, p := range processes {
		pid, err := strconv.Atoi(p.Name())
		if err != nil {
			continue
		}
		exe, err := os.Readlink(filepath.Join(proc, p.Name(), "exe"))
		if err != nil || !installed[exe] {
			continue
		}
		config, err := claudeConfigForProcess(filepath.Join(proc, p.Name(), "environ"))
		if err != nil || runtime.path != "" && (runtime.path != exe || runtime.config != config) {
			return runtime, errClaudeObservation
		}
		runtime.path, runtime.config = exe, config
		runtime.pids = append(runtime.pids, pid)
	}
	if runtime.path == "" {
		if len(installed) != 1 {
			return runtime, errClaudeObservation
		}
		for path := range installed {
			runtime.path = path
		}
	}
	return runtime, nil
}

// Only the config directory is retained from the session environment. Model
// credentials and other environment entries never leave the container.
func claudeConfigForProcess(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", errClaudeObservation
	}
	defer f.Close()
	reader := bufio.NewReaderSize(f, 128<<10)
	for {
		field, err := reader.ReadSlice(0)
		if err == io.EOF {
			return "", nil
		}
		if err != nil {
			return "", errClaudeObservation
		}
		if value, ok := bytes.CutPrefix(field, []byte("CLAUDE_CONFIG_DIR=")); ok {
			path := string(value[:len(value)-1])
			if path != "" && !filepath.IsAbs(path) {
				return "", errClaudeObservation
			}
			return path, nil
		}
	}
}

// WriteClaudeActivity runs only in the primary container as the developer. It
// reduces the native session list there, keeping task metadata off the VM agent.
func WriteClaudeActivity(ctx context.Context, out io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return errClaudeObservation
	}
	runtime, err := findClaudeRuntime(filepath.Join(home, ".claude", "remote", "ccd-cli"), "/proc")
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, runtime.path, "agents", "--json", "--all")
	// Listing local status needs no model, provider credentials, or network
	// telemetry. The user's model sign-in remains entirely with Desktop.
	cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1"}
	if len(runtime.pids) == 0 {
		runtime.config = os.Getenv("CLAUDE_CONFIG_DIR")
	}
	if runtime.config != "" {
		cmd.Env = append(cmd.Env, "CLAUDE_CONFIG_DIR="+runtime.config)
	}
	cmd.WaitDelay = time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return errClaudeObservation
	}
	active, err := claudeSessionsActive(stdout, runtime.pids)
	_ = stdout.Close()
	if waitErr := cmd.Wait(); err != nil || waitErr != nil {
		return errClaudeObservation
	}
	return json.NewEncoder(out).Encode(active)
}

func sampleClaudeActivity(ctx context.Context, runtime devContainer) (claudeActivitySample, error) {
	var sample claudeActivitySample
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	target, err := runtime.workspaceSSHTarget(ctx)
	if err != nil {
		return sample, errClaudeObservation
	}
	cmd := target.command(ctx, "", []string{workspaceSSHBinary, "claude-activity"})
	manageWorkspaceSSHProcessGroup(cmd, false)
	cmd.WaitDelay = time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return sample, errClaudeObservation
	}
	data, err := io.ReadAll(io.LimitReader(stdout, 16))
	observed := time.Now().UTC()
	_ = stdout.Close()
	if waitErr := cmd.Wait(); err != nil || waitErr != nil {
		return sample, errClaudeObservation
	}
	value := strings.TrimSpace(string(data))
	if len(data) == 16 || (value != "true" && value != "false") {
		return sample, errClaudeObservation
	}
	current, err := runtime.workspaceSSHTarget(ctx)
	if err != nil || current.id != target.id {
		return sample, errClaudeObservation
	}
	return claudeActivitySample{Primary: target.id, Active: value == "true", SampledAt: observed}, nil
}
