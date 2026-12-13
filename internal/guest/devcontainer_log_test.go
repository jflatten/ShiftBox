package guest

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jflatten/ShiftBox/internal/workspacelog"
)

// CLI output can be split across writes and can include build lines with ANSI,
// structured command arguments, trace-level environment values, and a final plain error without a newline.
func TestDevContainerLogsCaptureBuildOutput(t *testing.T) {
	var output []string
	logs := devContainerLogs{record: func(text string) { output = append(output, text) }}
	for _, chunk := range []string{
		`{"type":"start","text":"Run: docker --env TOKEN=private"}` + "\n",
		`{"type":"text","level":1,"text":"userEnvProbe parsed: {\"ACCESS_TOKEN\":\"private\"}"}` + "\n",
		`{"type":"raw","level":1,"text":"ACCESS_TOKEN=private"}` + "\n",
		`{"type":"raw","level":3,"text":"#3 BU`,
		`ILD\u001b[32m complete\u001b[0m\r\n"}` + "\n",
		`{"type":"progress","name":"internal"}` + "\n",
		"failed to communicate with Docker",
	} {
		if _, err := io.WriteString(&logs, chunk); err != nil {
			t.Fatal(err)
		}
	}
	logs.flush()
	want := []string{"#3 BUILD complete\n", "failed to communicate with Docker\n"}
	if !reflect.DeepEqual(output, want) {
		t.Fatalf("output = %q, want %q", output, want)
	}
}

// A slow or unreachable collector must not prevent a command from writing,
// and an older queued batch must still be sent on the normal flush interval.
func TestWorkspaceLogQueueUploadsBatches(t *testing.T) {
	reports := make(chan workspaceLogReport, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var report workspaceLogReport
		if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
			t.Error(err)
		}
		select {
		case reports <- report:
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	defer func() { cancel(); <-done }()
	queue := make(chan workspaceLogOutput, 2)
	for range 5 {
		queueWorkspaceLog(queue, ensureDispatch(), "Build step\n")
	}
	go func() {
		defer close(done)
		runWorkspaceLogUploads(ctx, server.Client(), server.URL, queue)
	}()
	select {
	case report := <-reports:
		if report.OperationID != ensureDispatch().ID || report.DispatchVersion != ensureDispatch().Version ||
			report.Text != strings.Repeat("Build step\n", 2) || report.BatchID == "" || report.Format != workspacelog.Format || len(report.Text) > workspacelog.BatchLimit {
			t.Fatalf("unexpected report: %+v", report)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("workspace output was not uploaded")
	}
}

// A live transfer writes carriage-return progress, interleaved diagnostics and
// a final unterminated failure. Preserve the nonzero exit status.
func TestImageTransferOutput(t *testing.T) {
	var output strings.Builder
	record := func(text string) { output.WriteString(text) }
	for _, verb := range []string{"pull", "push"} {
		cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", "printf 'layer 1\\r'; printf 'denied' >&2; exit 1")
		if err := runImageTransfer(cmd, verb, record); err == nil {
			t.Fatalf("runImageTransfer(%s) = nil, want nonzero exit", verb)
		}
		for _, want := range []string{verb, "layer 1\n", "denied", "failed"} {
			if !strings.Contains(output.String(), want) {
				t.Errorf("runImageTransfer(%s) = %q, want %q", verb, output.String(), want)
			}
		}
		output.Reset()
	}
}

// A build can deliver many layers in one CLI event. Preserve the full output
// across upload boundaries, without leaking credentials or splitting UTF-8.
func TestLaunchLogBatches(t *testing.T) {
	var output strings.Builder
	logs := devContainerLogs{record: func(text string) {
		if len(text) > workspacelog.BatchLimit || !utf8.ValidString(text) {
			t.Errorf("Write(feature) produced invalid batch of %d bytes", len(text))
		}
		output.WriteString(text)
	}}
	build := "Installing Feature: Go\n" + strings.Repeat("語", 6000) + "done\n"
	data, _ := json.Marshal(map[string]any{"type": "raw", "level": 3, "text": build})
	logs.Write(append(data, '\n'))
	io.WriteString(&logs, "Authorization: Bearer secret-value\nhttps://owner:secret-value@example.org/image\nTOKEN=secret-value\n")
	if !strings.HasPrefix(output.String(), build) || strings.Contains(output.String(), "secret-value") {
		t.Errorf("Write(feature) produced %d bytes, want intact build of %d bytes followed by sanitized lines", output.Len(), len(build))
	}
}

// Git progress is not newline terminated. It must arrive before the clone
// finishes, and raw installer JSON must not be mistaken for CLI control events.
func TestPlainLaunchOutput(t *testing.T) {
	var output strings.Builder
	logs := devContainerLogs{plain: true, prefix: "[dotfiles] ", record: func(text string) { output.WriteString(text) }}
	io.WriteString(&logs, "receiving 30%\r")
	if got := output.String(); got != "[dotfiles] receiving 30%\n" {
		t.Errorf("Write(progress) = %q, want immediate progress", got)
	}
	io.WriteString(&logs, "{\"installed\":true}\r\n")
	if !strings.Contains(output.String(), "[dotfiles] {\"installed\":true}\n") {
		t.Errorf("Write(installer) = %q, want JSON output", output.String())
	}
}

// The pinned CLI embeds commands and environment overrides in progress
// details. Only show the lifecycle name and Docker verb, never the arguments.
func TestLaunchLogStages(t *testing.T) {
	var output strings.Builder
	logs := devContainerLogs{dockerPath: "/tmp/docker", record: func(text string) { output.WriteString(text) }}
	io.WriteString(&logs, `{"type":"start","text":"Run: /tmp/docker buildx build --build-arg private"}`+"\n")
	io.WriteString(&logs, `{"type":"progress","name":"Running postCreateCommand...","status":"running","stepDetail":"echo private"}`+"\n")
	if got := output.String(); !strings.Contains(got, "docker buildx build") || !strings.Contains(got, "postCreateCommand: running") || strings.Contains(got, "private") {
		t.Errorf("Write(CLI stages) = %q, want safe stage names", got)
	}
}

// A slow push must reach the authenticated upload path before Docker exits.
// Hold the process at a pipe read until the collector sees its first layer.
func TestImageProgressBeforeExit(t *testing.T) {
	progress := make(chan workspaceLogReport, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var report workspaceLogReport
		if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
			t.Errorf("Decode(push progress) = %v, want valid report", err)
		}
		progress <- report
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	queue := make(chan workspaceLogOutput, 8)
	go runWorkspaceLogUploads(ctx, server.Client(), server.URL, queue)
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "echo 'layer 1 uploading'; read release && echo 'push complete' >&2")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	dispatch := ensureDispatch()
	done := make(chan error, 1)
	go func() {
		done <- runImageTransfer(cmd, "push", func(line string) { queueWorkspaceLog(queue, dispatch, line) })
	}()
	var output strings.Builder
	for !strings.Contains(output.String(), "layer 1 uploading") {
		select {
		case report := <-progress:
			if report.OperationID != dispatch.ID || report.DispatchVersion != dispatch.Version {
				t.Fatalf("runWorkspaceLogUploads(push) = %s/%d, want original dispatch", report.OperationID, report.DispatchVersion)
			}
			output.WriteString(report.Text)
		case err := <-done:
			t.Fatalf("runImageTransfer(push) exited early with %v, want active transfer", err)
		case <-ctx.Done():
			t.Fatalf("runWorkspaceLogUploads(push) = %q, want progress while running", output.String())
		}
	}
	if _, err := io.WriteString(stdin, "continue\n"); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("runImageTransfer(push) = %v, want success", err)
	}
}
