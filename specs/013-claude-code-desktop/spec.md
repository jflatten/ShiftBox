# Feature Specification — Claude Code Desktop for ShiftBox workspaces

**Feature** 013 · **Branch at specification** `main` · **Created** 2026-12-01 · **Status** Accepted on RC7, 2026-12-01

**Input** Decisions Q1–Q11 from the Claude Code Desktop design interview for RC8.

## User Scenarios & Testing *(mandatory)*

### User Story 1 — Enable Claude Code for the organization (P1)

An administrator decides whether developers can open a workspace in Claude Desktop from ShiftBox. The organization can roll this out to existing workspaces and later withdraw the entry point without interrupting a developer’s work.

**Independent test.** Use the **Claude Code** control in **Administration → Integrations**, reload the page after each change, and check the Services column as an authorized developer.

1. **Given** a fresh installation or an upgrade from a release without the integration, **when** an administrator opens Integrations, **then** Claude Code shows **Off** and developers have no Claude launch action.
2. **Given** an administrator enables and saves the setting, **when** the administrator reloads and a developer opens their workspace list, **then** the administrator sees **On** and the developer sees **Open in Claude Code** for eligible workspaces. A member without integration-management authority cannot change the setting.
3. **Given** a Claude task is running, **when** the administrator switches the integration off, **then** new launches through ShiftBox are disabled, including from an already-open ShiftBox page. The existing task can finish. Saved SSH connections remain subject to ordinary ShiftBox authorization.

### User Story 2 — Open the shared project in Claude Desktop (P1)

A developer selects a workspace in ShiftBox and uses Claude Desktop on their Mac to work on the same files they see in the browser IDE. Their existing Claude Team or Enterprise seat supplies model access and billing.

**Independent test.** Use a paired Mac and an authorized workspace with an uncommitted edit and a developer-selected project folder. Launch from Services, confirm the target in Desktop, and ask Claude to read and edit the file.

1. **Given** a running workspace, **when** the developer selects **Open in Claude Code**, **then** Desktop offers its native SSH confirmation for the selected workspace and project folder. Claude sees the uncommitted edit, and its own edit appears in the browser IDE.
2. **Given** a stopped workspace and permission to start and enter it, **when** the developer uses the same action, **then** ShiftBox starts it and the launch continues once ready. A saved Desktop connection can wake an eligible workspace stopped by inactivity. After a manual stop, the connection directs the developer to the ShiftBox workspace page.
3. **Given** the Mac still needs helper setup, **when** the developer tries to launch, **then** ShiftBox directs them to install or pair the macOS Helper. After setup, launch requires no manual hostname, token copying, local clone, or template change.
4. **Given** a file available only on the Mac and a workspace-configured Model Context Protocol (MCP) tool, **when** Claude uses its ordinary file tools and calls that MCP tool, **then** its file access is confined to the developer’s workspace environment, the MCP process runs there, and its outbound requests use the workspace network. Desktop presents the results and approvals on the Mac.

### User Story 3 — Let Claude finish work while the Mac is disconnected (P2)

A developer can close the laptop during a long task. While Claude is doing work in the workspace, ShiftBox recognizes it automatically. Once Claude needs the developer, the ordinary idle policy can reclaim the workspace.

**Independent test.** Choose a finite workspace idle interval and a task that runs longer than that interval. Disconnect the Mac while the seat credential is valid. Reconnect to observe the result, then exercise a task that pauses for approval.

1. **Given** a task is making progress or running a long command, **when** the Mac disconnects, **then** the task can continue within Anthropic’s SSH limits and its activity extends the workspace timer without a manual keep-alive.
2. **Given** two Claude tasks, **when** one finishes or asks for input, **then** the other running task keeps the workspace active. When the guest observes the last task finishing or waiting for the developer, the full configured idle interval begins unless another recognized activity extends it.
3. **Given** Claude is waiting for approval, **when** the developer responds and Claude resumes work, **then** its activity again renews the timer. An open Desktop window or idle background helper alone does not renew it.

### Edge Cases

- A stale launch action or saved alias confers no workspace permissions. A user lacking connection or start authority cannot use Claude to start a stopped workspace. Loss of authority during startup is handled by the existing workspace access rules.
- An incompatible developer container or failed startup leaves the launch unsuccessful. The developer can identify the failed prerequisite and retry after correcting it. A failed remote launch must never silently run the task on the Mac.
- A disconnected task can stop when its Claude seat credential expires, wait for an approval, or lose access to tools that depend on Desktop. Work already written to persistent workspace files remains available on return. A stopped or failed task ceases to count as running activity.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001** ShiftBox MUST provide a persistent, organization-wide Claude Code toggle in Administration → Integrations, display its saved state as a chip, and restrict changes to authorized administrators. Both fresh and upgraded installations MUST default to off.
- **FR-002** The toggle MUST govern new ShiftBox-provided Claude launches. Disabling it MUST preserve existing tasks, their normal activity treatment, and independently authorized SSH access.
- **FR-003** When enabled, eligible existing and new workspaces MUST offer **Open in Claude Code** in Services. The action MUST use the paired macOS Helper’s workspace alias, support first-use pairing guidance, and preserve Desktop’s native confirmation.
- **FR-004** The launch MUST enter the primary devcontainer under its configured developer identity and open the configured project folder in the browser IDE’s checkout. The developer retains control of the container, dependencies, and any explicit choice to use a separate worktree.
- **FR-005** Running and stopped workspaces MUST use the same launch label. A deliberate ShiftBox service click on a stopped workspace MUST start it under both start and connection permissions. Manually stopping a workspace MUST block automatic starts from acceptance onward, including in-flight retries and after controller restarts. Start workspace or a deliberate ShiftBox service click may resume it. Idle shutdown retains ordinary start-on-connect behavior. These rules apply to SSH, VS Code and Claude. Every connection MUST use existing workspace authorization, host verification, and revocation rules.
- **FR-006** The Claude Code harness, shell, file operations, and workspace-configured MCP processes MUST run inside that devcontainer with the developer’s permissions. Their outbound traffic MUST follow workspace network policy. The integration MUST preserve Anthropic’s native SSH behavior for Desktop-supplied connectors, MCP configuration, and user approvals.
- **FR-007** Model access and usage billing MUST use the developer’s signed-in Claude Team or Enterprise seat and its organization’s usage terms. ShiftBox MUST support this entire flow without requesting, storing, or supplying an Anthropic API key.
- **FR-008** A Claude task observed working during a guest status sample MUST automatically renew the workspace idle timer, including after Desktop disconnects. The developer MUST be able to use this behavior without registering a process or adjusting the idle interval.
- **FR-009** When the guest observes that the last active task has finished, stopped, or is waiting for developer input, the workspace MUST receive its full configured idle interval, subject to other recognized activity. A task observed working again MUST renew activity. The guest samples every 30 seconds. A turn that begins and ends between observations can be missed, and work beginning just before expiry may reach the next sample too late. An idle session or helper process alone MUST contribute no activity.

### Key Entities

- **Organization integration setting** — the administrator’s saved choice to offer the Claude launch action across the installation.
- **Workspace connection** — a developer’s authorized route from their paired Mac to a particular workspace, developer identity, and project folder.
- **Claude task** — work in that workspace under the developer’s Claude seat. Several tasks may share a workspace and independently be running, waiting for input, or finished.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001** Both installation cases show Off initially. An administrator can save and reload each setting, and an ordinary member cannot change it. Disabling the setting during one active task blocks a second ShiftBox launch while the first task finishes.
- **SC-002** On a paired Mac, one ShiftBox launch action works from each of the two workspace states, running and stopped, followed by Desktop’s native confirmation. A developer can complete both launches with their seat, zero manual connection-field entries, and zero API keys. An unauthorized attempt leaves a stopped workspace stopped.
- **SC-003** In the joint walkthrough, the developer can identify the target workspace and verify a shared uncommitted edit in both interfaces. A Mac-only test file is inaccessible to the remote file tools. A harmless workspace MCP action identifies its execution environment and demonstrates that its outbound request originates from the workspace.
- **SC-004** With a valid seat credential, a disconnected task can run beyond one configured idle interval. In a two-task exercise, the workspace stays active while either task runs. Once both finish or wait, the full interval elapses under the normal idle policy. A sample observing resumed work renews activity. Two idle snapshots around a short turn leave the deadline unchanged when there is no other recognized activity.

## Assumptions

- RC8 targets macOS Claude Desktop with native SSH support, the ShiftBox Local Helper, and a developer entitled to use Claude Code through a Team or Enterprise seat. Model usage follows the organization’s per-seat billing arrangement. The developer supplies a devcontainer compatible with Anthropic’s documented remote requirements. [Desktop SSH requirements](https://code.claude.com/docs/en/desktop#remote-machine-requirements-for-ssh-sessions)
- Workspace isolation covers remote execution and workspace-originated tool traffic. Anthropic governs which Desktop-configured MCP settings reach the remote runtime and how account connectors perform their actions. The model provider receives the context needed for inference. [MCP over SSH](https://code.claude.com/docs/en/desktop#mcp-servers-from-claude_desktop_configjson)
- Disconnected execution means the Mac can be offline while the workspace still has network access. A seat credential may expire during that time, and Desktop-mediated approvals or tools may require reconnection. Unattended duration depends on these native limits. [Disconnected SSH sessions](https://code.claude.com/docs/en/desktop#keep-a-task-running-while-desktop-is-disconnected)
- The tester completed RC7 acceptance on December 1, 2026. The validation guide records the sign-off, supporting checks and known sampling limitation. [RC7 acceptance result](quickstart.md#rc7-acceptance-result)
