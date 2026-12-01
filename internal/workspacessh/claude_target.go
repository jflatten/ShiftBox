package workspacessh

import (
	"encoding/json/v2"
	"errors"
	"io"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ClaudeTargetSubsystem reports the primary container's actual working directory.
const ClaudeTargetSubsystem = "shiftbox-claude-target-v1"

const maxClaudeTargetBytes = 8 << 10

var errClaudeTarget = errors.New("invalid Claude workspace folder")

// ClaudeTarget is the only guest-provided input to the native launch link.
type ClaudeTarget struct {
	ProjectFolder string `json:"projectFolder"`
}

func validClaudeFolder(folder string) bool {
	return path.IsAbs(folder) && utf8.ValidString(folder) && strings.IndexFunc(folder, unicode.IsControl) < 0
}

// WriteClaudeTarget emits exactly one bounded object on the SSH subsystem.
func WriteClaudeTarget(w io.Writer, folder string) error {
	if !validClaudeFolder(folder) || len(folder) > maxClaudeTargetBytes {
		return errClaudeTarget
	}
	data, err := json.Marshal(ClaudeTarget{ProjectFolder: folder})
	if err != nil || len(data) > maxClaudeTargetBytes {
		return errClaudeTarget
	}
	_, err = w.Write(data)
	return err
}

// ReadClaudeTarget validates the entire reply before passing a path to Desktop.
func ReadClaudeTarget(r io.Reader) (ClaudeTarget, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxClaudeTargetBytes+1))
	if err != nil || len(data) > maxClaudeTargetBytes || !utf8.Valid(data) {
		return ClaudeTarget{}, errClaudeTarget
	}
	var target ClaudeTarget
	if err := json.Unmarshal(data, &target, json.RejectUnknownMembers(true)); err != nil || !validClaudeFolder(target.ProjectFolder) {
		return ClaudeTarget{}, errClaudeTarget
	}
	return target, nil
}
