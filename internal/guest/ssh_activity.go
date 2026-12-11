package guest

import (
	"crypto/sha256"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
)

// sshActivity holds only the latest application event from the SSH server.
type sshActivity struct {
	mu sync.Mutex
	at time.Time
}

func (a *sshActivity) record() {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.at = time.Now().UTC()
}

func (a *sshActivity) latest() time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.at
}

// sshActivityWriter observes data accepted by the application without retaining
// any of the contents or counting SSH protocol messages and server output.
type sshActivityWriter struct {
	dst      io.Writer
	activity *sshActivity
}

func (w sshActivityWriter) Write(data []byte) (int, error) {
	n, err := w.dst.Write(data)
	if n > 0 {
		w.activity.record()
	}
	return n, err
}

// Desktop's POSIX bridge runs as one SSH exec with its socket in the same
// developer home as the versioned helper. Only a literal argv gets this exemption.
const claudePathArgument = `('[^'\x00-\x1f]+'|/[a-zA-Z0-9._/@%+~-]+)`

var claudeBridgeExec = regexp.MustCompile(`^(?:exec )?` + claudePathArgument +
	` (?:--bridge|'--bridge') (?:--socket|'--socket') ` + claudePathArgument + `$`)

// Desktop restores the login PATH when it starts the persistent RPC bridge.
const claudeBridgePinPath = `export _ccd_p="$PATH"; eval export PATH=/usr/bin:/bin:/usr/sbin:/sbin:/run/current-system/sw/bin:/run/current-system/profile/bin || unset _ccd_p; `
const claudeBridgeRestorePath = `sh -c 'PATH="${_ccd_p:-$PATH}"; export PATH; unset _ccd_p; exec "$@"' sh `
const claudeHomeGuard = `test "$HOME" = '%[1]s' || exec sh -c 'case x$HOME in x"$1") exit 95;; x) exit 94;; x"$1"/) exit 96;; esac; case x$HOME/ in x"$1") exit 96;; esac; exit 93' sh '%[1]s' || exit 93; `

func isClaudeBridgeExec(command string) bool {
	if !strings.Contains(command, "--bridge") {
		return false
	}
	if strings.HasPrefix(command, "echo __PRBP") {
		return qualifiedClaudeReconnect(command)
	}
	if strings.HasPrefix(command, "echo __PRBG__; ") {
		return qualifiedClaudeProbe(command)
	}
	var guard string
	if rest, pinned := strings.CutPrefix(command, claudeBridgePinPath); pinned {
		var found bool
		guard, command, found = strings.Cut(rest, claudeBridgeRestorePath)
		if !found {
			return false
		}
	}
	args := claudeBridgeExec.FindStringSubmatch(command)
	if args == nil {
		return false
	}
	binary, socket := strings.Trim(args[1], "'"), strings.Trim(args[2], "'")
	if !path.IsAbs(binary) || path.Clean(binary) != binary || path.Clean(socket) != socket {
		return false
	}
	home, installed, ok := strings.Cut(binary, "/.claude/remote/srv/")
	if !ok || home == "" || path.Base(installed) != "server" || strings.Count(installed, "/") != 1 {
		return false
	}
	if guard != "" && guard != fmt.Sprintf(claudeHomeGuard, home) {
		return false
	}
	perComputer, ok := strings.CutPrefix(socket, home+"/.claude/remote/run/")
	return ok && strings.Count(perComputer, "/") == 1 && path.Base(perComputer) == "rpc.sock"
}

// Desktop 7.37095.0 can combine a probe and the foreground RPC bridge in a
// single shell program. A substring match would also exempt ordinary commands.
// Qualify the complete program; normalize only literal native path components,
// comparison operands and the nonces generated afresh on each connection.
var (
	claudeProbeHome  = regexp.MustCompile(`^echo __PRBG__; test "\$HOME" = '(/[a-zA-Z0-9_.,:=@+/-]{1,255})' `)
	claudeProbeTail  = regexp.MustCompile(`exec "\$HOME/\.claude/remote/srv/([a-zA-Z0-9][a-zA-Z0-9._-]{0,127})/server" --bridge --socket "\$HOME/\.claude/remote/run/([a-zA-Z0-9][a-zA-Z0-9._-]{0,127})/rpc\.sock"; echo __NOEXEC__$`)
	claudeProbeCLI   = regexp.MustCompile(`/remote/ccd-cli/[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}"`)
	claudeProbeNonce = regexp.MustCompile(`__PRBEND__[0-9a-f]{16}`)
	claudeTreeNonce  = regexp.MustCompile(`tree\.own\.[0-9a-f]{16}`)
)

// Desktop 19.9903.1 can prepend a PATH compatibility probe when reconnecting.
// Its random markers change per connection. Verify the entire preamble before
// passing the remaining shell program to the existing probe qualification.
var claudeReconnectMarker = regexp.MustCompile(`^echo __PRBP([0-9a-f]{32})__; `)

func qualifiedClaudeReconnect(command string) bool {
	if len(command) > 16384 {
		return false
	}
	const probe = "echo __PRBG__; "
	preamble, body, found := strings.Cut(command, probe)
	marker := claudeReconnectMarker.FindStringSubmatch(preamble)
	if !found || marker == nil {
		return false
	}
	nonce := marker[1]
	normalized := strings.ReplaceAll(preamble, nonce, "NONCE")
	normalized = strings.ReplaceAll(normalized, nonce[:8], "SHORT")
	const fingerprint = "7d8e9f6f5a282e5064da7b51cf8ca63decb9d234804f011880c6d621955391ec"
	if fmt.Sprintf("%x", sha256.Sum256([]byte(normalized))) != fingerprint {
		return false
	}
	// This version restores PATH immediately before exec of the bridge.
	const server = `"$HOME/.claude/remote/srv/`
	body = strings.Replace(body, "exec "+claudeBridgeRestorePath+server, "exec "+server, 1)
	return qualifiedClaudeProbe(probe + body)
}

func qualifiedClaudeProbe(command string) bool {
	if len(command) > 8192 {
		return false
	}
	home, tail := claudeProbeHome.FindStringSubmatch(command), claudeProbeTail.FindStringSubmatch(command)
	if home == nil || tail == nil || path.Clean(home[1]) != home[1] {
		return false
	}
	normalized := strings.Replace(command, "'"+home[1]+"'", "'HOME'", 1)
	normalized = strings.ReplaceAll(normalized, "/remote/srv/"+tail[1]+"/", "/remote/srv/V/")
	normalized = strings.ReplaceAll(normalized, "/remote/run/"+tail[2], "/remote/run/C")
	normalized = claudeProbeCLI.ReplaceAllString(normalized, `/remote/ccd-cli/B"`)
	normalized = claudeProbeNonce.ReplaceAllString(normalized, "__PRBEND__N")
	normalized = claudeTreeNonce.ReplaceAllString(normalized, "tree.own.N")
	fingerprint := fmt.Sprintf("%x", sha256.Sum256([]byte(normalized)))
	_, qualified := claudeProbeDigests[fingerprint]
	return qualified
}

// Each row covers one unmodified command emitted by the installed Desktop
// build. The fixture regenerates and exercises them without shipping its shell
// source. The combinations cover tree checks, full/minimal environment probes,
// and absent/existence/version checks for the enrolled remote CLI.
var claudeProbeDigests = map[string]struct{}{
	// Desktop 19.9903.1 reconnect with the installed remote CLI and tree check.
	"a1a3060d15550ad16b91151a79daa5a8830b51954da33b56ce48ed44eb4ae180": {},
	"f5978c745ca0191b1df50daddcf19b7c0c35008cd133c3b0286ed658e7a8d0b7": {},
	"614caa2ac41a07fd3b498882e63a1def9b91c1f193ff90411dec73699ba4fa4f": {},
	"4657fc96dbda5e4b6fdd3e8158ed5659f692992fe563f9014fa012a93f8de62d": {},
	"de318e5f1de65347c64ff08bb074eda1f6c5e7667509e362d5d9c57d81212b6e": {},
	"ec14966e0a2cb263fb9920008ff361909680a09baebd491449bbdb586b286d99": {},
	"591a629c0737a0ae0fc2f5ce7fcd2d0cc022f28794a16e342261c652254ff8c0": {},
	"b7d6f5cddbc79583d8538542aa631d5fa3b64cef4945e1b17c2e043dd8203a60": {},
	"cac0306d05559930dd3ada2e0b0499931e2aed56c0a54b1d9322fd8f93a6910e": {},
	"2d367d9c1bdb91231b4acc9ae5cb087ff36b8d2f7fe58781ecdbf6bc190efe3e": {},
	"74ed6322de247b2ed0a2a5937eec40b8583a0b29bd6b76ccedc1831dd2d1e939": {},
	"e1ed00f86cd5e107104fe399f1030a691bf9a27fffc883cf2b12671acdbbdaeb": {},
	"d0cc73a50e346667b7207ce4c2bedefd0f571f3ed34345523b9637fec05b00c9": {},
}
