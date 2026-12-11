package guest

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func publishDotfiles(stage, target string) error {
	return unix.Renameat2(unix.AT_FDCWD, stage, unix.AT_FDCWD, target, unix.RENAME_NOREPLACE)
}

// Installers can start a new session and leave the launcher's process group.
// The dedicated command adopts those descendants when their parents exit.
func adoptDotfilesOrphans() error {
	return unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0)
}

func stopDotfilesOrphans() error {
	for {
		pid, err := unix.Wait4(-1, nil, unix.WNOHANG, nil)
		switch {
		case errors.Is(err, unix.ECHILD):
			return nil
		case errors.Is(err, unix.EINTR), pid > 0:
			continue
		case err != nil:
			return err
		}
		// Linux records children per thread. No other goroutine waits on a
		// child once the clone or installer command has returned.
		tasks, err := os.ReadDir("/proc/self/task")
		if err != nil {
			return err
		}
		for _, thread := range tasks {
			children, err := os.ReadFile(filepath.Join("/proc/self/task", thread.Name(), "children"))
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			for field := range strings.FieldsSeq(string(children)) {
				child, err := strconv.Atoi(field)
				if err != nil {
					return err
				}
				if err := unix.Kill(child, unix.SIGKILL); err != nil && !errors.Is(err, unix.ESRCH) {
					return err
				}
			}
		}
		// Wait for killed parents to release their children to this supervisor.
		time.Sleep(5 * time.Millisecond)
	}
}
