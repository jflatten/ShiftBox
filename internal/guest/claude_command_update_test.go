package guest

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jflatten/ShiftBox/internal/release"
	"github.com/jflatten/ShiftBox/internal/workspacessh"
)

// TestClaudeCommandSignedUpdateInDevcontainer signs and stages the actual Linux guest agent, then executes its new
// target utility as the developer through the original mounts of a container started before the update.
func TestClaudeCommandSignedUpdateInDevcontainer(t *testing.T) {
	image := os.Getenv("SHIFTBOX_CLAUDE_DEVCONTAINER_IMAGE")
	if image == "" {
		t.Skip("Set SHIFTBOX_CLAUDE_DEVCONTAINER_IMAGE to an already cached Linux development image")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	docker := func(args ...string) string {
		t.Helper()
		output, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("docker %s: %v: %s", args[0], err, output)
		}
		return strings.TrimSpace(string(output))
	}
	arch := docker("image", "inspect", "--format", "{{.Architecture}}", image)
	if arch != "arm64" && arch != "amd64" {
		t.Fatalf("unsupported fixture architecture %q", arch)
	}
	stateDir, credentials := t.TempDir(), t.TempDir()
	if err := os.Chmod(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(credentials, 0755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(stateDir, "previous-agent")
	if err := os.WriteFile(old, []byte("#!/bin/sh\necho previous-release\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := prepareWorkspaceCommand(old, credentials); err != nil {
		t.Fatal(err)
	}
	const project = "/workspaces/Project with spaces"
	container := "shiftbox-claude-update-" + uuid.NewString()
	docker("run", "--name", container, "--platform=linux/"+arch, "--detach", "--pull=never", "--network=none", "--read-only", "--cap-drop=ALL",
		"--security-opt=no-new-privileges", "--user=1000:1000", "--workdir="+project,
		"--mount", "type=bind,source="+credentials+",target="+credentialDirectory+",readonly",
		"--mount", "type=bind,source="+filepath.Join(credentials, "shiftbox-launcher")+",target=/usr/local/bin/shiftbox,readonly",
		"--entrypoint=/bin/sleep", image, "180")
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(cleanup, "docker", "rm", "--force", container).CombinedOutput(); err != nil {
			t.Errorf("remove fixture container: %v: %s", err, out)
		}
	})
	if got := docker("exec", container, "/usr/local/bin/shiftbox"); got != "previous-release" {
		t.Fatalf("pre-update command = %q", got)
	}
	binary := filepath.Join(stateDir, "candidate")
	build := exec.CommandContext(ctx, "go", "build", "-trimpath", "-o", binary, "../../cmd/shiftbox-agent")
	build.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build guest: %v: %s", err, out)
	}
	data, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	metadata := release.GuestUpdateMetadata{Release: "test-claude", Protocol: "1", Digest: sha256.Sum256(data), Size: int64(len(data))}
	staged := guestUpdateBinaryPath(stateDir, metadata.Digest)
	if err := stageGuestUpdate(ctx, staged, metadata.Release, metadata.Protocol, pub, metadata, ed25519.Sign(priv, metadata.SignedBytes()), bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if err := requestGuestUpdateTrial(filepath.Join(stateDir, "update-trial.json"), metadata.Digest, uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	selected, err := SelectGuestAgent(stateDir, old)
	if err != nil || selected != staged {
		t.Fatalf("select verified agent: %q, %v", selected, err)
	}
	if err := prepareWorkspaceCommand(selected, credentials); err != nil {
		t.Fatal(err)
	}
	target, err := workspacessh.ReadClaudeTarget(strings.NewReader(docker("exec", container, "/usr/local/bin/shiftbox", "ssh-claude-target")))
	if err != nil || target.ProjectFolder != project {
		t.Fatalf("published command target = %+v, %v", target, err)
	}
}
