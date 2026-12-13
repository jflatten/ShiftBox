package guest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const dotfilesExecutable = credentialDirectory + "/shiftbox"

// An empty result means the exec transport lost its worker. The guest journal
// must reconcile that worker before treating the attempt as terminal.
func (d devContainer) runDotfiles(ctx context.Context, primary, repository string, deadline time.Time) string {
	home, err := d.retainedHome()
	if err != nil || home == "" || !dockerContainerID.MatchString(primary) {
		return "install_failed"
	}
	d.setupLog("Starting personal dotfiles setup.")
	// JSON mode gives exec a PTY and sends child output to the CLI logger.
	// Text mode keeps the worker's classified result on the stdout pipe.
	out, err := d.commandWithLogFormat(ctx, "exec", "text", "--container-id", primary, "--", dotfilesExecutable, "dotfiles-install", strconv.FormatInt(deadline.UnixNano(), 10), home, repository)
	code := strings.TrimSpace(string(out))
	if err != nil || !validDotfilesOutcome(code) {
		return ""
	}
	return code
}

func (d devContainer) stopDotfiles(ctx context.Context, primary string, deadline time.Time) error {
	if !dockerContainerID.MatchString(primary) {
		return errors.New("invalid dotfiles primary")
	}
	// A failed installer can break the shell startup files or a project's
	// Dev Container configuration. Cleanup needs only the saved numeric owner.
	run := d.runner()
	owner, err := os.ReadFile(filepath.Join(d.retainedHomeRoot(), "owner"))
	if err == nil {
		_, err = run(ctx, "/usr/bin/docker", "container", "exec", "--user", string(owner), "--", primary, dotfilesExecutable, "dotfiles-stop", strconv.FormatInt(deadline.UnixNano(), 10))
		if err == nil {
			return nil
		}
	}
	// A stopped or removed primary cannot still run its install process. A
	// successful Docker inventory distinguishes that case from transport loss.
	out, inspectErr := run(ctx, "/usr/bin/docker", "container", "ls", "--no-trunc", "--filter", "id="+primary, "--format", "{{.ID}}")
	if inspectErr == nil && len(strings.TrimSpace(string(out))) == 0 {
		return nil
	}
	return err
}

// RunWorkspaceDotfiles executes inside the final container as its configured
// remote user. Only the classified result goes to stdout. Progress uses stderr.
func RunWorkspaceDotfiles(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) < 2 {
		return errors.New("missing dotfiles deadline")
	}
	nanos, err := strconv.ParseInt(args[1], 10, 64)
	if err != nil || nanos <= 0 {
		return errors.New("invalid dotfiles deadline")
	}
	deadline := time.Unix(0, nanos)
	switch args[0] {
	case "dotfiles-stop":
		if len(args) == 2 {
			return reconcileDotfilesWorker(ctx, deadline)
		}
	case "dotfiles-install":
		if len(args) == 4 && validHomeTarget(args[2]) && ValidGitRepository(args[3]) && !deadline.After(time.Now().Add(5*time.Minute)) {
			outcome, err := superviseDotfiles(ctx, deadline, func(ctx context.Context) string {
				return installWorkspaceDotfiles(ctx, args[2], args[3], os.Stderr, func(ctx context.Context, repository string) error {
					token, err := ReadLocalGitToken(ctx, SecretSocketPath, repository)
					if err == nil && !ValidGitAccessToken(token) {
						return ErrGuestUnauthorized
					}
					return err
				})
			})
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(stdout, outcome)
			return err
		}
	}
	return errors.New("invalid dotfiles command")
}

func dotfilesAttemptDir(deadline time.Time) (*os.File, error) {
	// Both commands must find this lock even if the installer changes TMPDIR.
	path := filepath.Join("/tmp", fmt.Sprintf("shiftbox-dotfiles-%d-%d", os.Getuid(), deadline.UnixNano()))
	if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	stat, err := f.Stat()
	if err != nil || stat.Mode().Perm() != 0700 || int(stat.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
		f.Close()
		return nil, errors.New("invalid dotfiles control directory")
	}
	return f, nil
}

// The deadline and cancellation watch stay inside the container if the parent
// CLI or VM agent disappears. The lock is released after child cleanup.
func superviseDotfiles(parent context.Context, deadline time.Time, work func(context.Context) string) (string, error) {
	dir, err := dotfilesAttemptDir(deadline)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	if err := unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return "", err
	}
	stopped := filepath.Join(dir.Name(), "stop")
	if _, err := os.Lstat(stopped); !errors.Is(err, os.ErrNotExist) {
		return "interrupted", err
	}
	ctx, cancel := context.WithDeadline(parent, deadline)
	defer cancel()
	watchDone := make(chan struct{})
	defer close(watchDone)
	go func() {
		ticker := time.NewTicker(50 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-watchDone:
				return
			case <-ticker.C:
				if _, err := os.Lstat(stopped); !errors.Is(err, os.ErrNotExist) {
					cancel()
					return
				}
			}
		}
	}()
	if err := adoptDotfilesOrphans(); err != nil {
		return "", err
	}
	result := work(ctx)
	if ctx.Err() != nil {
		if err := stopDotfilesOrphans(); err != nil {
			return "", err
		}
	}
	return dotfilesResult(ctx, result), nil
}

func reconcileDotfilesWorker(ctx context.Context, deadline time.Time) error {
	dir, err := dotfilesAttemptDir(deadline)
	if err != nil {
		return err
	}
	defer dir.Close()
	// A delayed exec that starts after recovery observes the same stop marker.
	if err := os.Mkdir(filepath.Join(dir.Name(), "stop"), 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		err := unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func installWorkspaceDotfiles(ctx context.Context, home, repository string, output io.Writer, authorize func(context.Context, string) error) string {
	target := filepath.Join(home, "dotfiles")
	if ctx.Err() != nil {
		return dotfilesResult(ctx, "interrupted")
	}
	if _, err := os.Lstat(target); err == nil {
		return "skipped"
	} else if !errors.Is(err, os.ErrNotExist) {
		return "clone_failed"
	}
	if !ValidGitRepository(repository) || authorize(ctx, repository) != nil {
		return dotfilesResult(ctx, "access_failed")
	}
	stage, err := os.MkdirTemp(home, ".shiftbox-dotfiles-")
	if err != nil {
		return "clone_failed"
	}
	defer os.RemoveAll(stage)
	source, _ := url.Parse(repository)
	credential := "credential.https://" + source.Host + "."
	cmd := exec.CommandContext(ctx, "git", "-c", "http.followRedirects=false", "-c", "core.hooksPath=/dev/null", "clone", "--progress",
		"--no-recurse-submodules", "--config", credential+"helper=", "--config", credential+"helper=!"+dotfilesExecutable+" git credential",
		"--config", credential+"useHttpPath=true", "--", repository, stage)
	cmd.Dir = home
	cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "GIT_ALLOW_PROTOCOL=https", "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
	if err := runDotfilesProcess(cmd, output); err != nil {
		return dotfilesResult(ctx, "clone_failed")
	}
	if ctx.Err() != nil {
		return dotfilesResult(ctx, "interrupted")
	}
	if err := publishDotfiles(stage, target); err != nil {
		if errors.Is(err, os.ErrExist) || errors.Is(err, unix.ENOTEMPTY) {
			return "skipped"
		}
		return "clone_failed"
	}
	for _, name := range []string{"install.sh", "install", "bootstrap.sh", "bootstrap", "setup.sh", "setup"} {
		path := filepath.Join(target, name)
		stat, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) || err == nil && !stat.Mode().IsRegular() {
			continue
		}
		if err != nil {
			return "install_failed"
		}
		fmt.Fprintln(output, "Running ~/dotfiles/"+name)
		cmd := exec.CommandContext(ctx, path)
		cmd.Dir = target
		cmd.Env = append(cmd.Environ(), "HOME="+home, "GIT_TERMINAL_PROMPT=0")
		if err := runDotfilesProcess(cmd, output); err != nil {
			return dotfilesResult(ctx, "install_failed")
		}
		return dotfilesResult(ctx, "installed")
	}
	return dotfilesResult(ctx, "cloned")
}

func dotfilesResult(ctx context.Context, result string) string {
	switch ctx.Err() {
	case context.DeadlineExceeded:
		return "timed_out"
	case context.Canceled:
		return "interrupted"
	default:
		return result
	}
}

func runDotfilesProcess(cmd *exec.Cmd, output io.Writer) error {
	cmd.Stdout, cmd.Stderr = output, output
	cmd.WaitDelay = 2 * time.Second
	// Stdin stays disconnected. A new group lets cancellation
	// stop Git helpers and installer children before a terminal result escapes.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	return cmd.Run()
}
