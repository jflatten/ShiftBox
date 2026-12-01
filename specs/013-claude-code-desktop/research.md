# Research — Claude Code Desktop

Research establishes the design for RC8. The native-client and lifecycle results below are qualification targets. The joint acceptance run on RC7 is pending.

## 1. Native launch and seat identity

**Decision.** Use the paired macOS Helper to open the installed Claude Desktop application with a native SSH link containing the managed alias and the configured remote folder. Let Desktop own target confirmation, Team or Enterprise seat authentication, model access, remote installation, MCP configuration, and approvals.

**Rationale.** Desktop supports aliases from OpenSSH configuration. It can install its runtime remotely or transfer it using SFTP. A local helper handoff survives the browser losing transient user activation during workspace startup. Check the installed app and its SSH-link/disconnected-task version before requesting a start. Older Desktop builds can ignore the SSH parameters. Desktop resolves model credentials through the seat and can pass connector configuration to the remote runtime. Some connector calls depend on Desktop, and seat renewal requires a connected Desktop. Workspace policy governs the network calls originating in the container. [SSH launch links](https://code.claude.com/docs/en/desktop#open-an-ssh-session-from-a-link) · [Disconnected sessions](https://code.claude.com/docs/en/desktop#keep-a-task-running-while-desktop-is-disconnected) · [MCP over SSH](https://code.claude.com/docs/en/desktop#mcp-servers-from-claude_desktop_configjson)

**Alternatives considered.** A static browser link could survive an organization disable or point at an outdated alias. A custom harness or inference proxy would introduce another sign-in and execution path. Both lose properties of the agreed flow.

## 2. Organization setting and admission

**Decision.** Reuse the installation settings pattern: an enabled flag, a revision, administrator authorization, an audited conditional write, and refetch after save. Extend the workspace Services projection and use the existing SSH admission/start logic on an explicit launch. Check the setting when authorizing a start and again when granting the handoff.

**Rationale.** A cached Services row is a discovery hint. The helper’s account, installation and active local alias tie the click to a real workspace. Existing start admission already serializes power operations, checks separate start permission and rechecks connection authority when the guest becomes ready. The controller cannot identify which app uses an ordinary saved SSH connection. Disabling the integration withdraws new ShiftBox handoffs while authorized SSH and existing work continue. [Settings precedent](../../internal/web/session_timeout_routes.go) · [Workspace projection](../../internal/web/workspace_read.go) · [SSH admission](../../internal/web/workspace_ssh.go)

**Alternatives considered.** A local preference cannot apply an organization decision. Gating generic SSH would also interrupt terminals and VS Code. A check in the React component alone cannot enforce disablement.

## 3. Discover the primary container’s project folder

**Decision.** After authorized startup, issue a fixed read-only SSH subsystem request for the Claude launch target over a host-key-verified guest connection. The guest returns the actual current directory from the same configured developer context as the browser IDE. Implementing the subsystem also identifies a guest capable of the new protocol.

**Rationale.** The browser IDE starts against its effective working directory. The guest can already enter the exact primary container with the captured devcontainer config and its developer identity. The existing SSH readiness probe checks the handshake and has no project folder. A narrowly defined subsystem avoids new persistence, path guesses, polling every workspace, or allowing a browser to compose a shell command. Existing SFTP demonstrates that the guest can read the developer’s current directory. [Browser IDE startup](../../internal/guest/browser_ide.go) · [Guest target](../../internal/guest/ssh.go) · [SFTP starting directory](../../internal/guest/ssh_workspace.go)

**Alternatives considered.** The VM checkout path and a hard-coded container path both fail for custom workspace folders. Persisting the folder on the controller would require invalidation on rebuild. SFTP alone could supply a folder but would also succeed on an older guest lacking the activity contract.

## 4. Remote helper transport

**Decision.** Exercise shell/exec, binary SFTP, multiple channels and the remote helper connection through ShiftBox’s current SSH implementation. Determine the actual channel used by the supported Desktop build. If it requests OpenSSH local Unix-socket forwarding, add only the client-to-container channel for the developer’s Claude helper RPC socket.

**Rationale.** The guest currently implements session channels and direct loopback TCP. Anthropic documents a per-computer Unix socket under the remote developer’s home, but its public contract does not specify the SSH wire request. The implementation test should establish which channel is needed. Preserve the existing workspace pin, revocation, and devcontainer identity for all channels. [Guest SSH dispatch](../../internal/guest/ssh.go) · [Remote files and processes](https://code.claude.com/docs/en/desktop#files-and-processes-on-the-remote-machine)

**Alternatives considered.** Opening EC2 ports, installing a second SSH daemon, or accepting arbitrary host socket forwarding increases the access surface. Desktop can use the existing private route. Qualify folder selection and policy for each supported Desktop version.

**Development fixture, December 1, 2026.** The installed macOS Claude Desktop 7.37095.0 POSIX client uses SSH session exec to start or reattach its helper’s stdio bridge. Its packaged deployment code invokes the versioned server with `--bridge --socket` and the remote per-computer `rpc.sock`. The bundled Linux amd64 helper reported revision `edb2ad3a106edb03d3c0ac4bde42f95ac690d975`. Through a pinned ShiftBox guest SSH server, the integration test created the installation directories, uploaded the unmodified helper over binary SFTP, ran its version probe and opened concurrent channels for the helper and a private Unix socket echo peer. The real helper exchanged binary RPC bytes over its SSH exec channel in a network-isolated container running as an unprivileged developer. The existing SSH transport carries this flow. [Reproducible opt-in fixture](../../internal/guest/ssh_test.go)

**Idle qualification.** The real helper exchanged binary control data through a direct bridge and twelve compound probe/reattach commands emitted by the installed 7.37095.0 macOS client’s POSIX builders. Each initially renewed the workspace clock. All thirteen now complete with an unchanged clock. The compound cases combine both tree-check settings, both environment probes and all three CLI checks. The guest compares the complete normalized command to the qualified build outputs. Modified shell programs and unknown build variants retain ordinary SSH accounting. Binary SFTP and ordinary shell input continue to renew the clock. A signed-in session and disconnect remain for the joint RC7 walkthrough. [Guest SSH activity](../../internal/guest/ssh_activity.go) · [Native command fixture](../../internal/guest/testdata/claude-desktop-probes.cjs) · [Native walkthrough](quickstart.md)

To repeat the compound qualification from the repository root, run `node internal/guest/testdata/claude-desktop-probes.cjs > "$TMPDIR/shiftbox-claude-probes.json"` with the qualified Desktop build and installed UI development dependencies. Set `SHIFTBOX_TEST_CLAUDE_PROBES` to that capture, `SHIFTBOX_TEST_CLAUDE_SSH_BINARY` to the installed build’s cached Linux helper, and `SHIFTBOX_TEST_CLAUDE_GUEST_CONTAINER` to a disposable local Linux container with Perl, a writable `/home/developer` for uid 65534 and the Linux ShiftBox guest binary mounted at `/run/shiftbox-credentials/shiftbox`. Run `go test ./internal/guest -run '^TestClaudeDesktopRemoteTransport$' -count=1 -v`, then remove the fixture. The test runs entirely over local SSH with private socket peers.

## 5. Running work and the idle timer

**Decision.** Use the remote Claude Code executable’s supported session-status command from inside the primary container, as the developer. Aggregate task states there. Report only a timestamp for actual activity or the transition from active work to quiescence, through the existing authenticated guest poll.

**Rationale.** Anthropic documents interactive busy/waiting/idle states and a separate state for autonomous background jobs. A busy task and an autonomous job between steps count. A human prompt, expired sign-in or completed turn can leave a process alive. Desktop installs its executable under the remote user’s home and may omit it from PATH. A successful status command alone does not prove that it enumerates Desktop-hosted sessions. Periodic snapshots also lose turns that begin and end between samples. The developer chose hook-free observation for RC8. Use the time of each positive sample or observed transition to quiescence. Verify approval, completion, concurrency and disconnection with the signed-in client on RC7. [Session-state interface](https://code.claude.com/docs/en/agent-view#read-session-state-from-a-script) · [Remote runtime layout](https://code.claude.com/docs/en/desktop#files-and-processes-on-the-remote-machine) · [Controller clock update](../../internal/workspace/input_activity.go)

**Alternatives considered.** Watching the helper PID, CPU or SSH traffic produces activity while Claude waits. Parsing transcripts or private state files couples ShiftBox to content and unstable formats. Event hooks used alone can miss interruptions and outliving background tasks. ShiftBox retains the native runtime and developer-owned configuration. The sampling limit is documented below. If the supported status interface cannot distinguish the required states on a real Desktop session, record the failing case and revisit the observer before accepting the feature. [Hook lifecycle](https://code.claude.com/docs/en/hooks#stop)

### Local runtime results, 2026-12-01

The installed macOS Desktop build is 7.37095.0. Its bundled Claude Code release is 2.1.331. In a disposable Linux ARM64 container, the matching native 2.1.331 executable ran under an unprivileged user at the documented versioned remote path. With networking disabled and no seat or provider credential, the ShiftBox workspace utility reported quiescence for an empty listing. A live SDK process using stream-JSON input appeared as an interactive idle session in `agents --json --all`. The utility matched the executable outside PATH and continued to report quiescence.

The fixture then sent a single SDK request and independently observed its terminal result (no model access in this fixture). Before and after that request the session listing had the same process, start time and idle status. Neither snapshot carried the turn time. A turn entirely between samples cannot renew the timer through this observer. The developer accepted this limitation on 2026-12-01. The status command supports a snapshot and exposes no subscription option in this version. A signed-in Desktop task running after Mac disconnect remains part of the joint RC7 walkthrough. [Documented JSON fields](https://code.claude.com/docs/en/agent-view#list-sessions-as-json)

## 6. Release compatibility

**Decision.** Ship additive schema changes, controller and UI, an updated macOS Helper, and a matching guest. Negotiate the new poll field because the old controller strictly decodes JSON. Existing workspaces receive the supported signed guest maintenance update. New test workspaces use a verified development image.

**Rationale.** Publishing a controller image does not replace the helper already running on the Mac or the agent already running in a workspace. Running external acceptance against RC7 needs all applicable components and the same guest compatibility contract. [Guest poll](../../internal/web/guest_routes.go) · [Development deployment](../../platform/development/README.md#iterate-on-one-artifact-at-a-time) · [Guest maintenance](../../docs/site/configure.md)

**Alternatives considered.** Requiring every developer to recreate a workspace would discard the existing-workspace use case. Unconditionally sending a new JSON key can break polling during a rolling upgrade.
