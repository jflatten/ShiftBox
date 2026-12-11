# Tasks — Claude Code Desktop for ShiftBox workspaces

**Feature 013 · RC8 development · RC7 acceptance**

Read the [specification](spec.md), [implementation plan](plan.md), [data model](data-model.md), [research](research.md), [launch contract](contracts/launch.md), [guest contract](contracts/guest.md), and [validation guide](quickstart.md). Paths below are repository-relative. New files are named where needed.

Write a descriptive comment on every new test. Run each new test and observe the intended failure before implementing its behavior. Dispatch each ready `[P]` task to a separate subagent within available capacity, up to five at once. Check off a task here immediately after verifying its outcome. Use fixtures during implementation. Run hands-on acceptance with the user after deploying the combined feature to RC7.

## Phase 1 — Setup

- [X] T001 Establish the local baseline using the pinned toolchains and test commands in `specs/013-claude-code-desktop/quickstart.md`. Check the current migration head against 00046, identify the next free paired migration number, and record any pre-existing test failures separately from feature failures.

## Phase 2 — Shared contracts

- [X] T002 Write failing contract tests in `tests/contract/claude_code_api_test.go` for the administrator GET/PUT setting, helper-authenticated POST preparation, their distinct credential rules, and the Claude service identifier in workspace inventory. Use the shapes in `specs/013-claude-code-desktop/contracts/launch.md`.
- [X] T003 Update `specs/001-shiftbox-mvp/contracts/openapi.yaml` and regenerate `ui/lib/api-types.ts` with `sh scripts/check-openapi.sh --write`. Verify schema and type assertions from T002. Route parity is verified as each handler is mounted and again on the combined build.

## Phase 3 — US1 · Enable Claude Code for the organization (P1)

**Goal.** An authorized administrator can enable or withdraw the integration for the installation. Both fresh and upgraded installations start with it off.

**Independent check.** Save On, reload Integrations, save Off and reload again. Check the member’s eligible Services data in both states and verify a member cannot change the setting. The stale-click check involving a live task runs once the launch and activity stories are integrated.

- [X] T004 [P] [US1] Write migration tests in `internal/database/claude_code_migration_test.go` for fresh and populated databases upgrading from 00046. Cover both dialects, existing installation data, defaults, and invalid flag/revision constraints.
- [X] T005 [P] [US1] Write failing setting and discovery tests in `internal/web/claude_code_settings_test.go`. Cover administrator and member permissions, installation scope, CSRF, required boolean, stale revision, audit rollback, and eligible running/stopped rows with owner or exact administrator grant. Assert that listing never probes or starts a workspace.
- [X] T006 [P] [US1] Write UI tests in `ui/features/admin/integrations.test.tsx` for keyboard operation, persisted On/Off chip after refetch, failed or stale save, and member denial. Add a browser save/reload case in `ui/tests/e2e/claude-code-settings.spec.ts` backed by persisted settings.
- [X] T007 [US1] Add `migrations/postgres/00047_claude_code.sql` and `migrations/sqlite/00047_claude_code.sql` (use the next free number from T001 if needed). On `installations`, default `claude_code_enabled` to 0: “Accept 0 or 1. Existing and fresh rows start with support off.” Default `claude_code_version` to 1: “Positive revision. A successful conditional update advances it. A conflicting save returns the current-setting refresh path.”
- [X] T008 [US1] Implement and mount GET/PUT in `internal/web/claude_code_settings.go`, `internal/web/routes.go`, and `internal/app/management.go`. Follow the session settings pattern for active administrator authority, strict input, origin/CSRF, If-Match and 412. Commit setting and audit together. Return the saved flag/version on GET and 204 on successful PUT.
- [X] T009 [US1] Add `claude-code` to the eligible member’s Services projection in `internal/web/workspace_read.go`. Reuse current workspace SSH authority for each row, including start permission for stopped workspaces. Keep the generic SSH grant and service independent of this setting.
- [X] T010 [US1] Add the branded **Claude Code** card in `ui/features/admin/claude-code-settings.tsx` and mount it in `ui/features/admin/integrations.tsx`. Use the Mantine controls selected in the plan, confirm them through the Mantine MCP, and render the chip from the committed state. Run T004–T006, including the signed-in browser save/reload on a local test installation.

## Phase 4 — US2 · Open the shared project in Claude Desktop (P1)

**Goal.** One action from a paired Mac opens the selected devcontainer checkout using the developer’s Claude Team or Enterprise seat. An authorized stopped workspace starts automatically using the same action.

**Independent check.** Exercise running and stopped targets, a custom workspace folder and an uncommitted edit. Verify the developer identity, helper setup path, native confirmation and denial without startup. The real Mac-only file and workspace MCP/network checks are reserved for RC7.

- [X] T011 [P] [US2] Write failing guest tests in `internal/guest/ssh_test.go` for the fixed target subsystem, exact primary/configured developer directory, Unicode and spaces, no arguments or PTY, ambiguous/replaced primary, missing subsystem and bounded output. Preserve existing shell, exec, SFTP and loopback forwarding cases.
- [X] T012 [P] [US2] Write failing admission tests in `internal/web/claude_launch_test.go` for stale disabled pages, denied starts, grant/session revocation or disable during startup, duplicate launches sharing one start, host-key/generation mismatch, older guests, timeout and cancellation. Verify administrator audit and that existing SSH connections survive integration disable.
- [X] T013 [P] [US2] Write failing helper tests in `cmd/shiftbox-helper/claude_launch_test.go` for loopback Host/Origin, side-effect-free preflight, account/alias and pairing changes, Desktop missing, unreadable, immediately below or exactly at the numeric 2.31226.0 feature floor before start, safe link encoding, app opener failure, duplicate clicks and cancellation before handoff. Exercise a simulated outbound controller response after the ordinary 15-second helper timeout, as well as cancellation near the launch deadline.
- [X] T014 [P] [US2] Write failing UI tests in `ui/features/workspaces/workspaces.test.tsx` for the same accessible launch label on running/stopped rows, hidden action when ineligible, install/pair/update guidance, pending/cancel state, and a stale page receiving controller denial.
- [X] T015 [US2] Implement `shiftbox-claude-target-v1` in `internal/guest/ssh_session.go`, `internal/guest/ssh_workspace.go`, and `cmd/shiftbox-agent/command.go`. Read the effective working directory in the exact developer/primary-container context. Return only one JSON object followed by EOF. Enforce valid UTF-8, a nonempty absolute path, no control characters and an 8 KiB response limit at the receiving boundary.
- [X] T016 [US2] Implement helper-bearer preparation in `internal/web/claude_launch.go` and wire it through `internal/web/workspace_ssh.go` and `internal/web/routes.go`. Use the installation setting and existing serialized power admission, journal, grant registry and bounded readiness wait. Query T015 over pinned SSH. Recheck the setting, principal, grant and generation before returning the folder. Reject stale or unauthenticated requests without exposing target details.
- [X] T017 [US2] Implement the version-aware native handoff in `cmd/shiftbox-helper/claude_launch_darwin.go` with its build-compatible counterpart for unsupported systems. Resolve the installed Claude Desktop application, enforce the numeric 2.31226.0 feature floor for SSH links and disconnected tasks before any start, and open it explicitly using separate arguments and only the encoded `ssh_host` and `ssh_folder`. Preserve native seat sign-in and confirmation. Remote launch failure must leave the task unlaunched.
- [X] T018 [US2] Mount the loopback POST in `cmd/shiftbox-helper/browser_status.go` and `cmd/shiftbox-helper/main.go`. Accept only workspace/account JSON from the exact management origin, enforce pairing and active stanza, call T016, and recheck the mapping before T017. Coalesce duplicate clicks and cancel abandoned waits. Give only this action coordinated browser, loopback and outbound HTTP deadlines, including a launch-specific replacement for the helper client’s 15-second total timeout. Leave the current alias readiness probe intact.
- [X] T019 [US2] Add the **Open in Claude Code** Services action in `ui/features/workspaces/workspace-inventory-row.tsx` and `ui/features/workspaces/workspace-claude-service.tsx`. Use the helper POST on explicit click, omit browser credentials, show readable progress/cancellation, and distinguish helper setup, Desktop update, access loss, startup and compatibility failures. Keep workspace listing side-effect free.
- [X] T020 [US2] Exercise first-install SSH commands, binary SFTP, multiple channels and remote helper connectivity against a controlled development fixture using `internal/guest/ssh_test.go`; record the supported Desktop build’s observed channel in `specs/013-claude-code-desktop/research.md`. If it requires direct Unix-socket forwarding, first add failing confinement/revocation tests, then implement only the documented developer-home RPC socket path in `internal/guest/ssh_workspace.go` and dispatch it in `internal/guest/ssh.go`. Include idle RPC traffic, traversal, symlink escapes, arbitrary host sockets and reverse-forward denial in those cases. If existing transport suffices, record that result and retain it.
- [X] T021 [US2] Run the launch-contract cases from T011–T014 through the registered endpoints and helper on macOS using `cmd/shiftbox-helper/claude_launch_test.go` and `internal/web/claude_launch_test.go`. Simulate readiness after 20 seconds and at the end of the four-minute startup budget. Assert one start and one handoff, cancellation on each hop, retained short deadlines for ordinary helper requests, and safe reconciliation on explicit retry after a lost response. Check the same bounded request over RC7 ingress in T034.

## Phase 5 — US3 · Keep a working task active while the Mac is disconnected (P2)

**Goal.** Real task activity renews the workspace timer automatically. After the last task finishes or needs the developer, the full idle interval becomes available.

**Independent check.** With a controlled clock and two tasks, keep one working past an idle interval while its sibling waits. Observe one transition to quiescence, resume one task, and verify that replayed observations and an idle connection cannot move the clock. Repeat with a real disconnected Mac on RC7.

- [X] T022 [P] [US3] Write failing task-state tests in `internal/guest/claude_activity_test.go` for interactive busy/waiting/idle, background working/blocked/done/failed/stopped, concurrent sessions, autonomous waits, approval, expired sign-in, resumed work and an idle helper. Include contradictory, truncated, missing and unknown observations. With a controlled clock, verify that two idle observations around a short turn leave the deadline unchanged and that replay of an observed transition retains its sample time.
- [X] T023 [P] [US3] Write failing observer and skew tests in `internal/guest/agent_poll_test.go`. Cover matching the developer’s Desktop runtime outside PATH, ambiguous/missing versions, nonoverlap, timeout, startup-poll acceleration, old/new controller negotiation, downgrade retry and old-primary observations arriving late.
- [X] T024 [P] [US3] Write failing controller and timer tests in `internal/workspace/input_activity_test.go` and `tests/contract/guest_protocol_test.go`. Cover authenticated generation binding, future/stale/duplicate timestamps, concurrent later IDE/SSH/watch activity, last task quiescing once, full idle interval, resumed work and integration disable during a task.
- [X] T025 [US3] Qualify the native status command in a development fixture matching the Desktop runtime version. Record the observed limitation for turns entirely between samples in `specs/013-claude-code-desktop/research.md`. Keep lifecycle accounting hook-free. Implement the session-state reader in `internal/guest/claude_activity.go` and its workspace-side dispatch in `cmd/shiftbox-agent/command.go`. Resolve the matching Desktop-installed runtime and config inside the current primary as the developer. Parse bounded `agents --json` output there, including explicit worktrees. Export only aggregate status and sample time. Keep raw status, prompts, paths from individual sessions, and credentials out of telemetry.
- [X] T026 [US3] Integrate sampling in `internal/guest/agent_poll.go` and `internal/guest/agent_tunnel.go`. Use a cheap presence check, one bounded nonblocking sample per normal 30-second cadence, and fence results to the current primary/generation. Dispatch positive samples and the first observed transition from working to waiting/completed promptly with their observation time. A complete turn between quiet samples leaves the deadline unchanged. Continue renewal while any task works and record the final transition only once. Unknown or repeated quiescent samples create no new time. Keep accounting active across Mac disconnect and integration disable.
- [X] T027 [US3] Extend capability negotiation and the authenticated poll exchange in `internal/web/guest_routes.go`, `internal/guest/controller_poll.go`, and `internal/guest/agent_poll.go`. Send optional UTC `claudeActivityAt` only after the current controller advertises `ShiftBox-Claude-Activity: 1`. Clear negotiation on controller/generation change; on rejection by an old strict decoder retry the base poll. Update `specs/001-shiftbox-mvp/contracts/guest-protocol.md`.
- [X] T028 [US3] Apply the original event time through `internal/workspace/input_activity.go` with the current workspace/generation, deletion and running-state guards. Ignore future and older-than-90-second observations, preserve the later recognized event under concurrent updates, and prevent replay from moving the deadline. Exercise T024 for existing SSH, IDE and explicit watches.
- [X] T029 [US3] Verify observation itself and Desktop background control traffic cannot renew the clock using `internal/guest/ssh_test.go` and `internal/guest/claude_activity_test.go`. Preserve ordinary input/transfer activity. Run T022–T024 with a controlled clock through disconnect, waiting, completion and resume; record discrepancies for correction before the RC7 run.

## Phase 6 — Combined validation and RC7 delivery

- [X] T030 Run the combined checks in `specs/013-claude-code-desktop/quickstart.md` and the repository targets in `.github/workflows/ci.yml`. Include route/OpenAPI parity, generated types, macOS helper tests, browser build, save/reload, both database dialects, both guest/controller skew directions and updated utilities inside an existing devcontainer. Fix regressions test-first.
- [ ] T031 Identify the running RC7 stack and management URL in account `888293065132`, profile `shiftbox-testing`, region `us-east-2`. Follow `platform/development/README.md` and `specs/013-claude-code-desktop/quickstart.md` to record the baseline and build the digest-pinned controller/UI/helper, signed guest update and private review image against its guest compatibility version.
  - [X] RC7 baseline, controller/UI/helper image, and private workspace AMI built and recorded. The signed guest maintenance bundle is tracked separately for existing workspaces.
- [ ] T032 Deploy the combined build to the verified RC7 stack using `docs/site/upgrade-recovery.md` and `specs/013-claude-code-desktop/quickstart.md`. Save rollback inputs, back up and complete the approved schema upgrade, review and execute the change set, and verify controller/PostgreSQL stabilization and the running controller digest. Validate the new guest image and signed maintenance path for an existing workspace. Install and pair the updated per-user helper. Record review URL, ECS revision and artifact identities.
  - [X] RC7 backup, schema 47, controller rollout, digest verification, AMI boot canary, and new **Claude Code RC7** resource profile completed. The enabled profile persisted after reload. See the [deployment record](quickstart.md#rc7-deployment-record-december-1-2026). The installed, paired Mac helper was verified on RC7. A signed maintenance rollout to a pre-existing RC7 guest remains unverified.
- [X] T033 Verify SC-001 on RC7 in `specs/013-claude-code-desktop/quickstart.md`: save and reload both settings as administrator, check member denial, disable during a running task, and try a new launch from a stale page. Confirm existing SSH and the running task retain their normal behavior.
- [X] T034 Walk through SC-002 and SC-003 **with the user** on RC7 using `specs/013-claude-code-desktop/quickstart.md`. Exercise running/stopped and unauthorized targets, native seat confirmation, actual developer identity, shared uncommitted checkout, Mac-only file controls, an independently attributed workspace MCP request, and a cold start lasting beyond the old helper deadline. Record sanitized outcomes.
- [X] T035 Walk through SC-004 **with the user** on RC7 using `specs/013-claude-code-desktop/quickstart.md`. Correlate real remote task states with a disconnected run beyond one idle interval, two concurrent tasks, approval wait, resume, the documented short-turn sampling limit and an idle connected window. Observe from an independent read-only view. Record credential expiry separately and leave the criterion open until the supported session demonstrates the required behavior.
- [X] T036 Record outcomes for all four criteria and any corrective retests in `specs/013-claude-code-desktop/quickstart.md`. For a failed rollout use the documented reviewed rollback and verify its digest/URL. Restore temporary settings, remove only review-created resources and fixtures, and retain the shared RC7 development deployment.

The tester signed off on the combined RC7 feature on December 1, 2026. T033–T035 record that acceptance. The validation guide identifies which checks have individual observations. The existing-workspace maintenance delivery in T031–T032 is tracked separately. [RC7 acceptance result](quickstart.md#rc7-acceptance-result)

## Dependencies and parallel execution

| Work | Prerequisite | Parallel example |
| --- | --- | --- |
| Setup and shared contracts | T001 → T002 → T003 | One owner for the shared OpenAPI and generated types. |
| US1 | Shared contracts | T004, T005 and T006 can run together in separate subagents. Complete the failing tests before T007–T010. |
| US2 | Shared contracts; admission and discovery use the US1 setting | T011, T012, T013 and T014 use separate test files. Run in capacity-limited batches. Integrate T015–T020 before T021. |
| US3 | Shared contracts; T020 determines the SSH traffic case for T029 | T022, T023 and T024 can run together, including while US2 implementation proceeds. Serialize edits to the shared agent command dispatcher and SSH tests. |
| Deployment and acceptance | US1 + US2 + US3 → T030 → T031 → T032 | Verify SC-001 through SC-004 after rollout. Complete T036 after the walkthrough and any retests. |

## Implementation strategy

Deliver US1 first as the administrator settings increment. **US1 + US2 is the smallest usable developer MVP**: a developer can open an authorized workspace from Desktop and an administrator controls availability. Add US3 before the RC7 review so disconnected work and billing-sensitive idle behavior are part of the same demonstration. A fixture passing establishes local behavior; the real Desktop transport and session-state checks determine native compatibility.

## RC7 review follow-up — durable stop and service launches

- [X] T037 [P] Fence automatic starts at manual stop admission and preserve deliberate start and idle-stop behavior across controller restarts. Cover in-flight connections, retries and helper error guidance.
- [X] T038 [P] Project authorized stopped-workspace services and implement versioned, deliberate browser start admission for SSH and VS Code. Preserve service authorization and ready-only entry grants.
- [X] T039 [P] Keep eligible service icons on stopped workspaces, continue the selected action after start, and show a theme-aware transparent Mantine Loader during unavailable transitions. Verify UI behavior test-first.
- [X] T040 Reconcile contracts and user guidance and verify the combined durable stop and service changes.

## Workspace identity in Claude Desktop

- [X] T041 Display the workspace name in Claude Desktop and launch through its full workspace UUID. Verify that deletion and recreation under the same name produce distinct targets.
- [X] T042 Deploy the controller and signed Mac helper build 13 to the test stack and verify its update offer.
- [ ] T043 Verify the friendly workspace name and UUID target in Claude Desktop after the local helper upgrade.

## Idle Desktop SSH bridge on the test deployment

- [X] T044 Recognize the system-PATH wrapper and optional home-directory check on Claude Desktop’s direct bridge. Cover the captured command shape and verify modified shell commands still count as SSH activity.
- [X] T045 Publish the corrected guest to the dotfiles AMI family on the test deployment and verify the validated release after reload. The validated release is `dev-20261211201141-989356193923` (Ohio AMI `ami-02ddbd7a93016ca5b`).

- [X] T046 Block background reconnects after an inactivity stop and allow a deliberate ShiftBox open. Cover controller restart and previously recorded idle stops.
- [X] T047 Deploy the updated controller to test, verify the running image digest and check signed-in workspace access. ECS revision `test-controller:24` serves `sha256:a2a9f96a66416d1c46d9ed3ec91bcc03c89bdae90663769649d7390aef5a3e2e`.
- [X] T048 Verify a full idle interval with Claude Desktop open and a deliberate ShiftBox reopen. On December 11, 2026, CloudTrail recorded the idle stop at 22:19:49 UTC and a single start at 22:24:28 UTC. Desktop reconnect attempts were refused, the user confirmed the deliberate start, and ShiftBox returned to Ready.

- [X] T049 Recognize the observed Desktop 19.9903.1 combined reconnect probe and bridge. Replay the captured command and verify modified shell programs still count as activity.
- [X] T050 Publish the corrected guest image to the dotfiles family on test and verify the five-minute idle window. On `ami-010fe329f24afa578`, last activity was 22:14:40 UTC and EC2 accepted the idle stop at 22:19:49 UTC. Claude Desktop background retries were refused while stopped.
