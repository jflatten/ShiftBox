# Feature Specification: Independent workspace service startup

**Feature** 016 · **Branch at specification** `main` · **Created** 2026-12-06 · **Status** Draft

A developer who starts a workspace for Claude Code should be able to work in the project as soon as Claude can connect. SSH and browser VS Code should likewise open when their own connections work. Project setup that the repository requires before entry still takes precedence for all three services.

## UI decisions from the December 8 review

Both the workspace inventory and detail always show all three service icons. A successful probe enables the standard icon for an authorized user. A failed probe shows a red X. Starting, timed-out, unknown and unavailable services use muted icons with a minus. Hover text shows the probe state and any reason. The detail page retains the **Probes** panel below the lifecycle controls. The [approved icon preview](artifacts/failed-service-icons.html) and the [earlier comparison](artifacts/disabled-service-icons.html) are included for review.

For the workspace UI, these decisions supersede the spinner and click-to-wait scenarios below. Start a stopped workspace through **Start workspace**, then select a service once its own probe succeeds. Service authorization and the existing helper admission paths continue to apply.

New workspace transitions use three times their previous timeout budgets. The service startup deadline is 12 minutes from operation admission.

## User Scenarios & Testing

### User Story 1 — Open Claude while VS Code is starting (P1)

A developer clicks **Open in Claude Code** on a stopped workspace. ShiftBox starts it once, and each enabled service shows its own spinner. The developer can continue into Claude Desktop as soon as its connection to the project works. They do not have to watch the workspace page or click a second time.

**Independent test.** Delay VS Code startup on a retained workspace with an uncommitted edit. Request Claude, confirm the native Desktop handoff, and read the edit while VS Code still shows its spinner.

1. **Given** a stopped workspace and permission to start and enter it, **when** the developer requests any enabled primary service, **then** all enabled services show independent startup indicators and only the requested service opens automatically.
2. **Given** a fresh launch or resume already in progress, **when** a developer requests a service, **then** the request follows the existing operation. Other authorized views observe the same workspace health for services visible to both callers. No additional workspace start is issued.
3. **Given** the repository requires a setup hook before entry, **when** that hook is still running, **then** none of the three services admits the developer. After the hook succeeds, SSH and Claude may open while VS Code starts. If the hook fails, all three show the shared cause.

### User Story 2 — Use each service when its own check succeeds (P1)

A developer looking at either the inventory or the workspace detail page can see which services they can open. They can use the first healthy service while the others continue starting. Service filters and sorting use the same caller-visible workspace evidence as the service controls. The overall workspace **Ready** milestone continues to mean that ShiftBox verified the browser IDE.

**Independent test.** Open inventory and detail in separate tabs during startup. Delay one service at a time and compare the links, status chips and spinners. For VS Code, use a project with a custom terminal setting and a slow extension installation.

1. **Given** SSH is healthy while Claude and VS Code are still starting, **when** the developer opens SSH, **then** a command runs as the configured developer in the final primary container. The other two checks continue.
2. **Given** the browser workbench and its WebSocket work through the workspace tunnel, **when** the VS Code check succeeds, **then** both views enable Open IDE immediately. The first terminal uses the project's configured settings, even while extensions install or later hooks run.
3. **Given** the shared environment is ready and code-server fails, **when** Claude and SSH pass their checks, **then** both accept new authorized connections and existing sessions can continue. The browser failure remains visible independently.

### User Story 3 — Understand a failed launch and recover (P2)

A developer who requests a service can distinguish normal startup, a known failure, an expired result, and a timeout. They can see when a recovered service becomes available again.

**Independent test.** Allow an expected startup miss, then exercise a confirmed failure and a deadline expiry separately. Restore the service and observe the original pending request and both workspace views.

1. **Given** a service has not finished starting, **when** an expected check misses, **then** its spinner and the pending open request continue. A confirmed failure or deadline expiry ends both and displays the reason or timed-out state. Cancelling a click ends its handoff while an admitted workspace operation continues.
2. **Given** a failed or timed-out service later passes its check, **when** both views receive the result, **then** the link becomes available for a new click, even after the original startup deadline. The ended request never opens an application unexpectedly.
3. **Given** a previously healthy result has expired, **when** the developer views the service, **then** ShiftBox shows **Status unknown**, keeps launch unavailable and seeks a fresh result.
4. **Given** Claude is healthy in the workspace but the requesting computer lacks a paired helper or compatible Desktop installation, **when** the developer requests Claude, **then** that developer receives local setup guidance. Other users' workspace health is unaffected.

### Edge Cases

- A manual stop, replacement container, or loss of authorization while an open request waits invalidates the old request. A previously healthy result cannot grant entry to the replacement.
- A deliberate click on a stopped workspace requires both start and connection permission. A caller with connection permission may join an already authorized start without issuing a power action. Saved connections continue to respect manual-stop and inactivity-resume rules.
- A failed optional extension installation is visible as a setup issue. A working browser and other healthy services remain usable.
- Services disabled by organization policy or unavailable to the caller must not acquire launch links through a healthy probe.

## Requirements

### Functional Requirements

| ID | Requirement |
| --- | --- |
| FR-001 | Before any primary service admits a user, ShiftBox must confirm the correct running workspace and authenticated guest, prepare or verify the intended checkout, obtain the required image and Features, and start the final primary devcontainer. The configured developer must have the retained home, required mounts and project permissions. Resume must preserve local edits. |
| FR-002 | All three services must honor the repository's Dev Container `waitFor` setting, including an explicitly selected later hook. Its default is `updateContentCommand`. Hooks after the gate, cache publication, and diagnostic uploads may continue independently of entry. |
| FR-003 | After shared setup, ShiftBox must check each enabled service independently over the authenticated workspace route using the evidence below. VS Code preparation must allow SSH and Claude to proceed concurrently. Background probes must neither launch clients nor count as developer activity. |
| FR-004 | VS Code must apply project editor settings before starting the workbench. Requested extensions must install in the background and must not delay entry. Continuing setup and recoverable failures must be visible. |
| FR-005 | During startup, begin each check as soon as its prerequisites are present. After an expected miss, retry as soon as the preceding check finishes, with no fixed polling delay. At most one check per workspace and service may be in flight across all viewers. A healthy, failed or timed-out service returns to ordinary monitoring while other starting services continue rapid checks. |
| FR-006 | Publish each result to active inventory and detail views and release the corresponding pending open immediately upon success, without waiting for another service, routine guest poll, or scheduled page refresh. Both views must use the same fresh evidence and show independent spinners and status. |
| FR-007 | A single click must start a stopped workspace or follow its active fresh launch or resume, opening only the requested service once healthy and authorized. Starting is a request to wait. Entry itself requires a fresh successful probe and current authorization. |
| FR-008 | Expected misses keep a request pending. Confirmed service failures and startup deadline expiry must end the request, disable launch and show the outcome. A stale result must show unknown and prompt a fresh check. Recovery must re-enable manual launch without replaying an ended request. Shared prerequisite failures affect all three services. |
| FR-009 | Preserve service-specific eligibility, host verification, current authorization, revocation and generation boundaries. A failure confined to one service must leave the other healthy services available to new and existing authorized users. |
| FR-010 | The workspace lifecycle milestone **Ready** must continue to mean verified browser IDE access. Primary service availability must be visible before that milestone when appropriate. Preview ports and the repair IDE retain their separate workflows. |

**Required evidence for entry**

| Service | What the workspace must demonstrate |
| --- | --- |
| Claude Code | The authenticated SSH route works with the verified host key, and the Claude target check returns the configured project folder from the final primary container as the developer. The helper checks pairing and Desktop compatibility on the requesting computer. Desktop retains its native confirmation. |
| SSH | The authenticated, host-verified SSH route reaches the final primary container and can execute a lightweight command as the configured developer. |
| VS Code | The controller receives the actual browser workbench HTML and a successful WebSocket upgrade through the authenticated workspace tunnel. That success enables entry without a second wait for a guest health report. |

### Key Entities

- **Shared workspace prerequisites** — the checkout, retained data, developer identity, final container and required lifecycle commands common to every service.
- **Service availability** — the current result for one enabled service in the current workspace startup. It distinguishes starting, available, failed, timed out and unknown.
- **Pending open request** — one developer's selection of a service. It ends on authorized handoff, cancellation, failure or timeout.

## Success Criteria

### Measurable Outcomes

- **SC-001** — In both a fresh launch and a stopped-workspace resume, one Claude request opens the correct project with one workspace start and no second click. Claude can read and edit a shared file while browser startup is deliberately delayed.
- **SC-002** — Across the three primary services and both workspace views, each link becomes usable on its own successful check. Two simultaneous viewers observe the same transitions without a manual refresh or duplicate checks. Only the selected client opens.
- **SC-003** — With a required hook held open, no primary service admits a developer. With only a later hook or extension installation held open, each healthy service can be used. The configured browser terminal setting applies on first use.
- **SC-004** — A service failure, deadline expiry, stale result and subsequent recovery each produce the specified state and link behavior. No ended request opens a client after recovery. In the browser-only failure case, both SSH and Claude still accept authorized connections.
- **SC-005** — A revoked caller, a stale request from an earlier start, and an unavailable local helper each fail at their respective boundary. None opens an unauthorized session or changes another developer's workspace availability.

## Assumptions

- This feature covers fresh workspace launches and retained-workspace resumes for Claude Code, SSH and browser VS Code. It uses the existing lifecycle and service access contracts. See [Workspace lifecycle](../../documentation/architecture/workspace-lifecycle-and-providers.md) and [Claude Desktop integration](../013-claude-code-desktop/spec.md).
- Early entry is qualified with the updated controller and guest. During a rolling upgrade, a supported previous guest can publish its gate later. Entry still requires current authority and valid service evidence. The existing controller/guest compatibility window applies.
- The developer will time launches and resumes manually during a joint walkthrough in the `shiftbox-testing` account in `us-east-2`. New timing instrumentation, recorded improvement metrics, and numerical speed targets are outside this feature. Acceptance depends on observable readiness and ordering.
