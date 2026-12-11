package guest

import "golang.org/x/sys/unix"

func publishDotfiles(stage, target string) error {
	return unix.RenamexNp(stage, target, unix.RENAME_EXCL)
}

// macOS exercises Git and process-group behavior in local tests. Production
// workers execute inside Linux development containers.
func adoptDotfilesOrphans() error { return nil }
func stopDotfilesOrphans() error  { return nil }
