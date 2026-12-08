# Research for independent workspace service startup

## 1. Where can a developer first enter the final container?

**Decision.** Keep the reference CLI responsible for merged configuration, Features and hook ordering. Publish the existing authenticated `devcontainer.wait_for` running receipt as soon as checkout verification, final container selection, retained home and mounts, project ownership and required hooks succeed. Default to `updateContentCommand` and honor an explicit later gate such as `postStartCommand`. Send the changed receipt immediately using the guest poll loop’s existing immediate-return path.

**Rationale.** Today `configure` already resolves the final ID after retained-home preparation but calls `startIDE` before returning it. A browser error then discards the connection and looks like shared setup failure. Reuse the journaled connection across subsequent steps. Keep required-hook interruption conservative because replay could skip a partially executed hook. Resume through the captured repository receipt to preserve dirty files. [Guest configuration](../../internal/guest/devcontainer.go) · [Journal transitions](../../internal/guest/executor.go) · [Poll acceptance](../../internal/guest/controller_poll.go) · [Dev Container lifecycle reference](https://github.com/devcontainers/spec/blob/main/docs/specs/devcontainerjson-reference.md#lifecycle-scripts)

**Alternatives considered.** Starting probes on tunnel registration could admit a user to a temporary container or bypass a hook. Duplicating hook parsing would diverge from the pinned CLI.

## 2. Which browser work belongs on the entry path?

**Decision.** Run browser preparation against the receipt’s container after the shared gate. Preserve the read-only bundle mount and legacy copy path. A browser-only bundle or settings failure must leave a usable primary container. Apply merged Machine settings in the configured developer’s retained home, start the workbench, then allow the IDE tunnel route for this container. Install requested extensions in the background after browser readiness. Preserve extension versions and exclusions and surface continuing setup or failure in workspace progress/logs.

**Rationale.** Settings, extension installation and process startup currently run in sequence, and settings errors are logged and ignored. A retained socket can already be listening on resume. Gate guest forwarding for this startup on settings and the correct backend so even that socket cannot yield premature success. After the controller verifies the browser, acknowledge that startup/container on the negotiated guest poll response so the guest can schedule extensions. This acknowledgement is downstream of entry. Drive background work once per current container/operation, cancel it on replacement and avoid rerunning required hooks. Keep the control poll responsive during later hooks and installation. Diagnostic uploads and cache publication stay off the entry path. [Browser startup](../../internal/guest/browser_ide.go) · [Customizations](../../internal/guest/browser_ide_customizations.go)

**Alternatives considered.** Backgrounding all customizations races the first terminal’s settings. Blocking shared configure on an extension registry makes every client depend on it.

## 3. What proves each route, and who schedules the checks?

**Decision.** The single active controller owns one monitor for the three service IDs. Reuse the actual workbench HTML and WebSocket probe, host-pinned SSH transport, and bounded Claude target reader. For SSH use a fixed no-input readiness subsystem that executes a lightweight command as the configured developer in the identified primary. Ordinary user exec records activity. Keep the probe path separate from that accounting. Claude executes its own existing target subsystem from the intended project folder.

**Rationale.** Current guest probe storage contains a single local code-server health value with one timestamp. The helper readiness route only completes an SSH handshake. Neither proves that the selected client can use the project. Have the lifecycle worker and helper readiness endpoint consume the same controller result as the views. At the guest, bind the target check and accepted service stream to the final primary ID. At the controller, fence completions on the authenticated tunnel registration as well as the startup and container. [IDE probe](../../internal/proxy/ide_probe.go) · [SSH readiness](../../internal/web/workspace_ssh_readiness.go) · [Guest SSH session](../../internal/guest/ssh_session.go) · [Claude target reader](../../internal/web/claude_launch.go)

**Alternatives considered.** Per-view probes multiply work and race across tabs. Using an ordinary shell exec for monitoring can keep a workspace running indefinitely. An SSH success alone cannot establish Claude’s target folder.

## 4. What survives delay, replacement and restart?

**Decision.** Keep intent, operation identity, manual-stop fence and configure evidence in their existing stores. Keep live tunnel observations and request waiters in the controller process. Rebuild observations after restart from the current guest and new tunnel. Reuse the 90-second result freshness window, ordinary checks around the normal 30-second guest cadence, and the controller’s four-minute start wait as an absolute service-start deadline from operation admission. Use cancellable per-check I/O bounds. The service deadline applies through shared setup as well as service probing.

**Rationale.** These are distinct clocks. An ordinary missed attempt during startup repeats immediately upon completion when the prerequisites exist. An absent prerequisite waits for an event or deadline. The absolute startup deadline governs services awaiting their first success. It cannot bar a new authorized click on freshly recovered evidence. A typed, confirmed failure or deadline retires all affected waiters immediately, even if service recovery follows in the same UI refresh. A healthy result expires independently of other services. Stale data and lost tunnel registrations cannot authorize a handoff. The historical `verify_ide` transition warning is about milestone progress and has a much shorter budget. [Probe freshness](../../internal/workspace/probes.go) · [Lifecycle limits](../../internal/workspace/lifecycle_status.go) · [Existing start wait](../../internal/web/workspace_ssh.go)

**Alternatives considered.** Persisting every fast probe and browser click would add writes and replay risks without improving authority. Reusing the IDE warning as the user’s deadline can end a valid cold start within seconds.

## 5. How do views, pending clicks and clients follow progress?

**Decision.** Give list and detail one caller-filtered projection and publish changes using management-origin server-sent events (SSE). Use an immediate snapshot refresh on connect/reconnect. Keep a bounded server-side wait for the explicit browser or helper request. A view subscription only updates the display. Wake the original request directly when the selected result changes. A terminal request stays terminal through recovery, event coalescing and reconnection.

**Rationale.** Inventory currently suppresses all service controls during transitions. The browser start action polls the whole operation, SSH authority asks for IDE readiness, and helper alias discovery may lag a fresh launch. Reuse the existing power lock, session registry, entry grant, paired helper and native handoff. Refresh an absent local alias on an explicit click after checking the account binding. Preserve the browser’s click-time popup reservation and SSH’s existing command dialog. [Browser commands](../../ui/features/workspaces/workspace-commands.ts) · [Power admission](../../internal/web/workspace_power.go) · [Helper launch](../../cmd/shiftbox-helper/claude_launch.go) · [Authenticated streaming](../../internal/web/events.go)

**Alternatives considered.** Operation events alone finish before steady-state recovery. A browser effect that opens a client whenever it sees healthy can open the wrong tab’s application or revive a failed request.

## 6. How do mixed controller and guest versions behave?

**Decision.** Negotiate new guest capabilities on the existing authenticated path before using new wire fields or subsystem semantics. A previous guest can supply its existing, later waitFor receipt, the tunnel workbench proof, and, on the compatible baseline, the host-pinned Claude target subsystem. That subsystem also proves developer-context command execution for SSH without recording activity. Keep SSH independent of the Claude launch policy. Qualify that fallback using the actual previous release. An absent or incompatible proof must produce an actionable guest-update outcome for the affected service. A handshake cannot substitute for developer-context execution.

**Rationale.** The supported N/N−1 window includes retained workspaces. Old strict decoders must still accept the base poll. An updated guest talking to an older controller must keep the old configure/start ordering until the new behavior is negotiated. Existing healthy workspaces at upgrade need fresh evidence from their current primary. Test both directions and preserve repair and preview behavior. [Guest protocol](../../internal/guest/agent_poll.go) · [Guest trust and update policy](../../documentation/architecture/workspace-lifecycle-and-providers.md)

**Alternatives considered.** Requiring fleet replacement would break retained workspaces. Inferring proof from a guest release number or local health report would weaken the entry contract.
