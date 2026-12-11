package main

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// The label travels with the SSH block so a controller switch or rollback
// restores the same names in Claude as the targets in OpenSSH.
const claudeLabelComment = "# ShiftBox Claude workspace "

type claudeConnection struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Host string `json:"sshHost"`
}

func canonicalWorkspaceUUID(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed.String() == id
}

func claudeWorkspaces(block []byte) []sshAliasWorkspace {
	var workspaces []sshAliasWorkspace
	for line := range strings.Lines(string(block)) {
		label, ok := strings.CutPrefix(line, claudeLabelComment)
		if !ok {
			continue
		}
		var workspace sshAliasWorkspace
		if json.Unmarshal([]byte(label), &workspace) == nil && canonicalWorkspaceUUID(workspace.ID) {
			workspaces = append(workspaces, workspace)
		}
	}
	return workspaces
}

func (paths sshConfigPaths) publishWorkspaceConfig(path string, previous, managed, personal []byte, mode os.FileMode) error {
	if err := writeSSHFile(path, previous, append(bytes.Clone(managed), personal...), mode, &paths); err != nil {
		return err
	}
	// Personal Claude settings can be temporarily invalid. Keep ordinary SSH
	// available and retry on discovery. The Claude handoff checks both files.
	if err := syncClaudeConnections(paths.ClaudeSettingsFile, claudeWorkspaces(managed), ""); err != nil {
		fmt.Fprintln(os.Stderr, "ShiftBox could not update Claude SSH connections:", err)
	}
	return nil
}

// Merge our entries with the user's document. A saved ShiftBox connection is
// identified by both its namespaced ID and its UUID host. Other entries belong
// to the user, even if one of their IDs or hosts conflicts with a workspace.
func syncClaudeConnections(file string, workspaces []sshAliasWorkspace, launchID string) error {
	path, err := sshConfigTarget(file)
	if err != nil {
		return err
	}
	data, mode, err := readSSHUserConfig(path)
	if err != nil {
		return err
	}
	document := make(map[string]json.RawMessage)
	if data != nil {
		if err := jsonv2.Unmarshal(data, &document); err != nil || document == nil {
			return errors.New("Claude settings must contain a JSON object")
		}
	}
	var entries []json.RawMessage
	if raw, ok := document["sshConfigs"]; ok {
		if err := jsonv2.Unmarshal(raw, &entries); err != nil || entries == nil {
			return errors.New("Claude sshConfigs must contain an array")
		}
	}
	next, err := mergeClaudeConnections(entries, workspaces, launchID)
	if err != nil || slices.EqualFunc(next, entries, slices.Equal[json.RawMessage]) {
		return err
	}
	if len(next) == 0 {
		delete(document, "sshConfigs")
	} else {
		document["sshConfigs"], err = json.Marshal(next)
		if err != nil {
			return err
		}
	}
	result, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return err
	}
	return replaceSSHFile(path, data, append(result, '\n'), mode)
}

func mergeClaudeConnections(entries []json.RawMessage, workspaces []sshAliasWorkspace, launchID string) ([]json.RawMessage, error) {
	type savedConnection struct {
		name  string
		entry json.RawMessage
	}
	owned := make(map[string]savedConnection)
	personalIDs := make(map[string]bool)
	personalHosts := make(map[string]bool)
	var next []json.RawMessage
	for _, entry := range entries {
		var conn claudeConnection
		if err := jsonv2.Unmarshal(entry, &conn); err != nil {
			return nil, err
		}
		if canonicalWorkspaceUUID(conn.Host) && conn.ID == sshAliasPrefix+conn.Host {
			owned[conn.Host] = savedConnection{conn.Name, entry}
			continue
		}
		next = append(next, entry)
		personalIDs[conn.ID] = true
		personalHosts[strings.ToLower(conn.Host)] = true
	}
	launchReady := launchID == ""
	for _, ws := range workspaces {
		id := sshAliasPrefix + ws.ID
		if personalIDs[id] || personalHosts[ws.ID] {
			continue
		}
		saved, exists := owned[ws.ID]
		// Older controllers omit the discovery toggle. Register new targets
		// after their first authorized launch and keep existing labels current.
		if !exists && ws.ClaudeOnLaunch && ws.ID != launchID {
			continue
		}
		entry := saved.entry
		if !exists || saved.name != ws.Name {
			fields := make(map[string]json.RawMessage)
			if exists {
				if err := json.Unmarshal(entry, &fields); err != nil {
					return nil, err
				}
			}
			// IDs are canonical UUIDs. Marshal all strings, including the
			// user-supplied display name, through the JSON encoder.
			for key, value := range map[string]string{"id": id, "name": ws.Name, "sshHost": ws.ID} {
				encoded, err := json.Marshal(value)
				if err != nil {
					return nil, err
				}
				fields[key] = encoded
			}
			var err error
			entry, err = json.Marshal(fields)
			if err != nil {
				return nil, err
			}
		}
		next = append(next, entry)
		if ws.ID == launchID {
			launchReady = true
		}
	}
	if !launchReady {
		return nil, errClaudeConnection
	}
	return next, nil
}
