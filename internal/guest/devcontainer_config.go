package guest

import (
	"crypto/rand"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

const (
	nestedDevcontainerConfig = ".devcontainer/devcontainer.json"
	rootDevcontainerConfig   = ".devcontainer.json"
	legacyFallbackConfig     = "devcontainer.json"
)

//go:embed default_devcontainer.json
var defaultDevcontainer []byte

// prepareWorkspaceConfig runs after checkout and before the CLI starts. A custom
// path remains explicit. If both standard locations are absent, seed a file in
// the checkout so the developer can customize it and commit it to the project.
func (d devContainer) prepareWorkspaceConfig(config string) (bool, error) {
	var alternate string
	switch config {
	case nestedDevcontainerConfig:
		alternate = rootDevcontainerConfig
	case rootDevcontainerConfig:
		alternate = nestedDevcontainerConfig
	default:
		return false, nil
	}
	root, err := os.OpenRoot(d.workspace)
	if err != nil {
		return false, err
	}
	defer root.Close()
	for _, path := range []string{config, alternate} {
		if _, err := root.Lstat(path); err == nil {
			return false, writePrivateState(d.configSelectionPath(), []byte(path))
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("check Dev Container configuration %q: %w", path, err)
		}
	}
	injected, err := injectDefaultDevcontainer(root)
	if err != nil {
		return false, err
	}
	return injected, writePrivateState(d.configSelectionPath(), []byte(nestedDevcontainerConfig))
}

func injectDefaultDevcontainer(project *os.Root) (bool, error) {
	info, err := project.Stat(".")
	if err != nil {
		return false, err
	}
	owner := info.Sys().(*syscall.Stat_t)
	uid, gid := int(owner.Uid), int(owner.Gid)
	directory, basename := filepath.Split(nestedDevcontainerConfig)
	directory = filepath.Clean(directory)
	if err := project.Mkdir(directory, 0755); err == nil {
		if err := project.Lchown(directory, uid, gid); err != nil {
			return false, err
		}
	} else if !errors.Is(err, os.ErrExist) {
		return false, err
	}
	dir, err := project.OpenRoot(directory)
	if err != nil {
		return false, err
	}
	defer dir.Close()
	temporary := ".shiftbox-config-" + rand.Text()
	file, err := dir.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return false, err
	}
	defer dir.Remove(temporary)
	_, err = file.Write(defaultDevcontainer)
	if err == nil {
		err = file.Chown(uid, gid)
	}
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return false, err
	}
	// Publish the complete file only if the checkout still has no config there.
	if err := dir.Link(temporary, basename); err != nil {
		if errors.Is(err, os.ErrExist) {
			return false, nil
		}
		return false, err
	}
	parent, err := dir.Open(".")
	if err != nil {
		return false, err
	}
	defer parent.Close()
	return true, parent.Sync()
}

func (d devContainer) configSelectionPath() string {
	return filepath.Join(filepath.Dir(d.workspace), "devcontainer-selection")
}

// configPath keeps subsequent CLI operations, including SSH after an agent
// restart, on the config selected for the current container.
func (d devContainer) configPath() (string, error) {
	if d.repository != nil {
		selected, err := os.ReadFile(d.configSelectionPath())
		if err == nil {
			switch string(selected) {
			case nestedDevcontainerConfig, rootDevcontainerConfig:
				return filepath.Join(d.workspace, string(selected)), nil
			case legacyFallbackConfig:
				// An already running container can still use the pre-injection config.
				return filepath.Join(filepath.Dir(d.workspace), legacyFallbackConfig), nil
			default:
				return "", errors.New("invalid saved Dev Container configuration selection")
			}
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	if d.config == "" {
		return "", nil
	}
	if !validDevContainerPath(d.config) {
		return "", errors.New("invalid Dev Container configuration path")
	}
	return filepath.Join(d.workspace, d.config), nil
}
