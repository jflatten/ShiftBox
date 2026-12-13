package guest

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jflatten/ShiftBox/internal/workspacelog"
)

var terminalEscapes = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)`)

// Apply the same filtering to CLI, Docker, Git and personal setup output.
// Arbitrary scripts can still print private data, so the stream stays owner-only.
var (
	logURLCredentials = regexp.MustCompile(`(?i)(https?://)[^/\s@]+@`)
	logSecret         = regexp.MustCompile(`(?i)(\b(?:[\w-]*(?:token|password|secret|api[_-]?key)|authorization)["']?\s*[:=]\s*)(?:(?:basic|bearer)\s+)?(?:"[^"]*"|'[^']*'|[^\s,]+)`)
	logGitToken       = regexp.MustCompile(`\b(?:gh[pousr]_|github_pat_)[A-Za-z0-9_]+`)
)

// devContainerLogs frames the CLI's JSON stderr events independently of its
// stdout result. Raw Docker output and textual diagnostics reach the console.
type devContainerLogs struct {
	dockerPath string
	record     func(string)
	plain      bool
	prefix     string
	line       []byte
	skip       bool
}

func (l *devContainerLogs) Write(data []byte) (int, error) {
	const maxRecord = 64 << 10
	written := len(data)
	for len(data) > 0 {
		part, rest, complete := bytes.Cut(data, []byte{'\n'})
		if l.plain {
			if i := bytes.IndexByte(part, '\r'); i >= 0 {
				part, rest, complete = data[:i], data[i+1:], true
			}
		}
		if len(part) > maxRecord-len(l.line) {
			l.skip = true
		}
		if !l.skip {
			l.line = append(l.line, part...)
		}
		if complete {
			l.flush()
		}
		data = rest
	}
	return written, nil
}

func (l *devContainerLogs) flush() {
	defer func() {
		l.line = l.line[:0]
		l.skip = false
	}()
	if l.skip {
		l.record(l.prefix + "[Oversized output omitted]\n")
		return
	}
	var event struct {
		Type   string `json:"type"`
		Name   string
		Status string
		Level  int    `json:"level"`
		Text   string `json:"text"`
	}
	text := string(l.line)
	if !l.plain && json.Unmarshal(l.line, &event) == nil {
		// Progress details contain command arguments. Report only known hook names.
		if event.Type == "progress" {
			hook := strings.TrimSuffix(strings.TrimPrefix(event.Name, "Running "), "...")
			if validWaitFor(hook) && (event.Status == "running" || event.Status == "succeeded" || event.Status == "failed") {
				l.record(hook + ": " + event.Status + "\n")
			}
			return
		}
		if event.Type == "start" && l.dockerPath != "" {
			if command, ok := strings.CutPrefix(event.Text, "Run: "+l.dockerPath+" "); ok {
				verb, rest, _ := strings.Cut(command, " ")
				switch verb {
				case "pull", "push", "build", "create", "start", "run":
					l.record("=== docker " + verb + " ===\n")
				case "buildx":
					if strings.HasPrefix(rest, "build ") {
						l.record("=== docker buildx build ===\n")
					}
				}
			}
			return
		}
		// The CLI emits trace events in JSON mode even at the default log level.
		// Trace output can include shell environment values. Start and stop
		// events can include full command arguments.
		const debugLevel = 2
		if event.Level < debugLevel || (event.Type != "text" && event.Type != "raw") {
			return
		}
		text = event.Text
	}
	text = terminalEscapes.ReplaceAllString(text, "")
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, text)
	if strings.TrimSpace(text) == "" {
		return
	}
	text = logURLCredentials.ReplaceAllString(text, "${1}[redacted]@")
	text = logSecret.ReplaceAllString(text, "${1}[redacted]")
	text = logGitToken.ReplaceAllString(text, "[redacted]")
	text = l.prefix + strings.TrimSuffix(text, "\n") + "\n"
	for len(text) > workspacelog.BatchLimit {
		end := workspacelog.BatchLimit
		for !utf8.RuneStart(text[end]) {
			end--
		}
		l.record(text[:end])
		text = text[end:]
	}
	l.record(text)
}

// Docker transfer output is progress, not a structured command response. Drain
// both streams together even for a large image and flush the final diagnostic.
func runImageTransfer(cmd *exec.Cmd, verb string, record func(string)) error {
	cmd.WaitDelay = 2 * time.Second
	if record == nil {
		return cmd.Run()
	}
	record("=== docker " + verb + " ===\n")
	logs := &devContainerLogs{plain: true, prefix: "[docker " + verb + "] ", record: record}
	cmd.Stdout, cmd.Stderr = logs, logs
	err := cmd.Run()
	logs.flush()
	if err != nil {
		record("Docker " + verb + " failed.\n")
	} else {
		record("Docker " + verb + " finished.\n")
	}
	return err
}
