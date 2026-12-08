# Implementation plan for independent workspace service startup

**Spec 016 · December 6, 2026 · Git branch `main` · Spec Kit feature `016-independent-service-startup`**
[Feature specification](spec.md) · [Existing implementation tasks](tasks.md)

## Summary

Release each primary service when its own authenticated route works. The guest first proves the final devcontainer has reached the repository’s `waitFor` gate. The controller can then verify SSH and Claude while the guest prepares VS Code. Only a verified workbench and WebSocket advance the workspace to **Ready**. One deliberate click starts or joins the workspace, and only its selected client opens.

The main implementation change crosses two existing boundaries. `devContainer.configure` currently waits for `startIDE` before returning the final container. `workspaceSSHAuthority` currently asks whether the IDE is eligible before admitting SSH or Claude. Move the guest receipt earlier and make all three entry paths consume current, service-specific controller evidence. Both workspace views consume the same results.

## Technical context

| Area | Plan |
| --- | --- |
| Runtime | Go 1.27.4 controller and Linux guest, Docker, pinned Dev Container CLI 0.90.0, bundled code-server, private EC2 workspace and encrypted EBS. Existing workstation helper handles SSH and Claude Desktop on supported builds. |
| Browser | Static Next.js 16 / React 19 / TypeScript app, Mantine 9, TanStack Query 5. Keep the existing ShiftBox branding and Carbon interaction patterns. Use labeled read-only status chips and loaders for concurrent services. |
| Transport | Existing per-workspace mTLS reverse tunnel, host-pinned SSH and management-origin sessions. Use SSE for authorized view invalidation and the original request for a selected client handoff. |
| State | Existing PostgreSQL and SQLite operation, workspace, guest-dispatch and grant records. Current probe results and waiters belong to the single controller process. After restart, rebuild probe results from authenticated evidence. A new click is required to create a waiter. |
| Responsiveness | Begin immediately on prerequisites. One in-flight check per workspace/service across all callers. Retry an expected startup miss when the check finishes. Healthy, timed-out and failed services return independently to normal monitoring. Keep clients and activity accounting out of probes. |
| Validation | Commented Go unit and race tests, API contract checks, Jest, Playwright, pinned CLI fixtures and a joint Ohio walkthrough. Acceptance measures ordering and correctness on fresh launch and retained resume. The developer times the walkthrough manually. |

## Constitution check

| Gate | Before research | After design |
| --- | --- | --- |
| I. Simplicity | Existing journal, guest receipt, tunnel, entry grants and helper own this flow. | Pass. One controller monitor coordinates evidence across all consumers. A scoped stream updates views and a request-bound waiter preserves the outcome of each click. No new service, database schema or operator setting. |
| II. Ownership and trust | Guest work, provider state and controller authority have distinct owners. | Pass. A running VM, authenticated current guest, reached gate, verified route and current user authority are required for entry. The helper alone checks the local installation. |
| III. Preserve and reconcile | Fresh launch and resume have different checkout requirements. Conflicting power actions and uncertain provider outcomes use the existing journal. | Pass. A service click joins provision/start under the existing power lock. Operation, primary, tunnel and manual-stop fences prevent late admission. Retained edits survive the resume. |
| IV. Test first | Every changed boundary has a realistic ordering, failure or revocation test. | Pass for design. Write commented failing tests first, then run deterministic two-view, real CLI and signed-in AWS scenarios. Product acceptance remains a future implementation gate. |
| V. Visible workflows | Developers need independent service states in inventory and detail. | Pass. Show labels, chips, per-service spinners, bounded errors, continuing setup and local helper guidance. Preserve keyboard activation, focus return and existing lifecycle progress. No new operator configuration is needed. |

[Project constitution](../../.specify/memory/constitution.md) · [Approved architecture](../../documentation/architecture/design-readback.md) · [Release validation gates](../../documentation/architecture/validation-and-engineering-defaults.md#mandatory-release-validation)

## Delivery sequence

| Checklist tasks | Deliverable | Acceptance evidence |
| --- | --- | --- |
| T001 | Establish the baseline and install the locked UI toolchain. | Record the outcomes of the provision projection and fresh-launch waiter regressions. |
| T002–T011 | Publish the authenticated shared gate and monitor the three routes. | A blocked hook prevents entry. Independent checks reject obsolete completions and leave inactivity accounting untouched. |
| T012–T025 · US1 | Admit or join a start, deliver caller-scoped updates and resolve the selected client handoff. | One Claude click opens the project during fresh provision or retained resume while VS Code is held. |
| T026–T033 · US2 | Apply editor settings, acknowledge verified browser entry, run optional setup and enforce grant checks. | Ready follows the workbench and WebSocket. The first terminal has the configured setting. SSH and Claude remain usable through a browser failure. |
| T034–T038 · US3 | Resolve failure, expiry, cancellation, revocation and recovery at the monitor, waiter and client. | Both views recover. A terminated request stays closed. Helper setup errors reach only the initiating computer. |
| T039–T042 | Qualify mixed versions, run the local suites and complete the joint AWS walkthrough. | Record evidence for SC-001 through SC-005 and confirm cleanup. |

Use the [interface contract](contracts/service-availability.md) for test fixtures. Run the parallel test groups within their checklist phase and join them before implementing the corresponding behavior. [Task dependencies](tasks.md#dependencies-and-parallel-execution)

## Project structure

| Location | Responsibility |
| --- | --- |
| `internal/guest/`, `internal/workspacessh/` | Devcontainer provisioning and receipts, code-server setup, fixed SSH/Claude checks, target codec and no-activity handling. |
| `internal/workspace/`, `internal/operation/`, `internal/app/workspace_runtime.go` | Shared gate, coordinated observations, lifecycle worker and power admission. |
| `internal/proxy/`, `internal/web/` | Authenticated tunnels, service entry, current projections, caller-scoped waiters and SSE. |
| `cmd/shiftbox-helper/`, `ui/features/workspaces/` | Managed aliases, native launch, client cancellation, status display and live query refresh. |
| `specs/001-shiftbox-mvp/contracts/openapi.yaml`, `ui/lib/api-types.ts` | Canonical management contract and generated browser types. |
| `tests/contract/`, `tests/acceptance/`, `tests/release/`, `ui/tests/e2e/` | Wire compatibility, startup and failure scenarios, real Dev Container fixtures and signed-in browser journeys. |

## Design artifacts

[Research and alternatives](research.md) · [Data model and state transitions](data-model.md) · [Service availability and entry contract](contracts/service-availability.md) · [Quickstart and acceptance walkthrough](quickstart.md)
