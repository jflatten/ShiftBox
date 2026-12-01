# Implementation plan — Claude Code Desktop

**Feature** 013 · **Date** 2026-12-01 · **Git branch** `main` · **Spec Kit feature identifier** `013-claude-code-desktop` · [Specification](spec.md)

## Summary

Offer **Open in Claude Code** in workspace Services when an administrator enables the organization integration. One click on a paired Mac prepares the workspace, starts it if authorized, and opens Claude Desktop’s native confirmation for the developer’s actual project folder. Desktop owns the Team or Enterprise seat and remote runtime. The guest reports running tasks to the existing ShiftBox idle timer, including when the Mac is offline.

## Technical Context

| Area | Choice |
| --- | --- |
| Runtime and platform | Existing Go 1.27.4 controller, macOS Helper and Linux guest. AWS EC2 hosts the primary devcontainer. Static Next.js 16 / React 19 UI with Mantine 9 and TanStack Query 5. |
| Storage | Add an off-by-default installation flag and revision in both migration trees. Reuse the workspace activity clock, operation journal and grant records. Keep individual task observations ephemeral. |
| External dependencies | Supported macOS Claude Desktop and its remote Claude Code runtime, native OpenSSH through the paired helper, and a Claude Team or Enterprise seat. No ShiftBox-managed Anthropic API credential or inference service. |
| Performance and scope | Workspace listing performs no guest probes or starts. Only the selected workspace starts on demand. Reuse the existing startup wait budget and one bounded nonoverlapping activity sample per normal poll. The feature covers one installation’s organization and both existing and newly created workspaces. |
| Tests | Commented Go unit/contract tests first, paired migration checks, Jest and Testing Library for UI, browser flow for persisted admin state, then joint native Desktop acceptance on RC7. |

## Constitution Check

| Principle | Before research | After design |
| --- | --- | --- |
| I. Simplicity | Prefer existing SSH and installation settings. | Pass. One flag/revision, one user action, one fixed target query and an optional activity timestamp. No new daemon, public port or Claude account store. |
| II. Ownership and trust | Keep access and power decisions on the controller. | Pass. Exact helper account, pinned host, exact grant and current generation are checked at admission. Tool execution occurs inside the primary container under the developer’s identity. |
| III. Preserve work and reconcile | Protect the existing checkout and honor lifecycle policy. | Pass. Reuse serialized start and reauthorize after waiting. Disconnect/disable preserves admitted work; a fresh activity sample can extend only its own workspace clock. |
| IV. Test first | Write failing tests for permissions, partial startup and waiting tasks. | Pass for design. The external SSH, activity and disconnected-task contracts require native-client evidence before declaring feature acceptance. |
| V. Visible workflows | Give administrators a saved state and developers actionable feedback. | Pass. Use the branded Integrations and Services surfaces, a labeled switch, saved-state chip and keyboard-accessible launch action. Verify save/reload and permission enforcement together. |

The deployment keeps the existing two-step installation contract. Approved architecture remains the reference. [Constitution](../../.specify/memory/constitution.md) · [Architecture](../../documentation/architecture/design-readback.md)

## Project Structure

| Location | Work during implementation |
| --- | --- |
| `migrations/{postgres,sqlite}/`, `internal/web/`, `internal/app/` | Installation settings, audited write, route registration, workspace Services projection, helper-authenticated prepare action and guest polling. |
| `cmd/shiftbox-helper/`, `internal/workspacessh/` | Browser/loopback handoff, active alias validation and native Desktop opener. Keep pairing, Keychain and existing SSH contracts intact. |
| `internal/guest/`, `cmd/shiftbox-agent/`, `internal/workspace/` | Primary-container folder subsystem, bounded task observer, optional poll field and event-time accounting. Use the existing command dispatch for in-container utilities. |
| `ui/features/admin/`, `ui/features/workspaces/`, `ui/lib/` | Integration settings, permission-aware Services action, pending/setup/error states and generated request types. |
| `specs/001-shiftbox-mvp/contracts/`, `tests/contract/` | Maintain the shared OpenAPI, guest protocol and contract tests with the implementation. |

### Phase 0 — Research decisions

[Research](research.md) records six decisions, their rationale and alternatives. Choose the documented session-state interface in the remote developer context. The two compatibility checks with the greatest effect on delivery are Desktop’s actual helper transport and whether its remote tasks appear accurately in that interface. These are engineering qualification gates with explicit outcomes in the [validation guide](quickstart.md).

### Phase 1 — Implementation sequence

1. **Ship the saved setting with its UI (FR-001–002).** Start with commented tests for default-off upgrade/fresh creation, unauthorized access, missing boolean, stale save and audit rollback. Add both migrations and the administrator card. Verify the saved On/Off chip after refresh.
2. **Wire authorized launch (FR-003–007).** Start with failing tests for a stale enabled row, denied start, missing pairing, wrong account, duplicate startup, revocation while waiting, older clients and folders containing spaces/Unicode. Add the Services projection, loopback action, controller admission/reauthorization and fixed guest target subsystem. Exercise binary SFTP, native confirmation and an ordinary saved SSH connection. Use the existing browser IDE’s primary and checkout. Gate any socket forwarding extension on what the native client actually requests. Enforce the documented Desktop feature floor before startup. Set launch-specific deadlines on each hop, including the helper’s outbound controller request.
3. **Account for real task activity (FR-008–009).** Test active/waiting/concurrent state reduction, disconnect, migration between generations, transaction races, stale/replayed and unknown observations and idle control traffic. Use the documented, hook-free status snapshots. Send each working observation and the first observed transition to quiescence promptly, retaining its observation time on retries. Record the short-turn and near-expiry sampling limits. Negotiate the timestamp and reuse the monotonic event-time update. Confirm that ordinary SSH, IDE and explicit process watches keep their current behavior.
4. **Qualify the combined build.** Verify fresh/upgrade schemas, controller/guest skew, and updated utilities in an existing devcontainer. Install the updated helper before the joint walkthrough. Record pass/fail independently for SC-001 through SC-004 on the named RC7 deployment. A native mismatch is a qualification failure; preserve the isolation and seat requirements while correcting it.

### Phase 1 outputs

[Data model](data-model.md) · [Launch and settings contracts](contracts/launch.md) · [Guest and activity contracts](contracts/guest.md) · [RC7 validation guide](quickstart.md)

**Post-design result.** The Linux runtime fixture confirmed the status snapshot interface and its short-turn limitation. RC8 uses the approved hook-free design. The joint RC7 walkthrough remains pending.
