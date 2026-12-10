# Tasks: Manage the macOS Local Helper

**Feature 017** · [Specification](spec.md) · [Implementation plan](plan.md) · [Research](research.md)

Use the [data model](data-model.md), [macOS interaction contract](contracts/macos-menu-and-lifecycle.md), [controller update contract](contracts/controller-update.md), and [validation guide](quickstart.md) as acceptance references. Paths below are relative to the repository root. Named new files belong beside the existing code they extend.

**Execution rules.** Write commented tests first and observe the expected failure before changing production behavior. Run the relevant tests again after each change. Mark a task complete immediately when its outcome is verified. A `[P]` task belongs to the parallel group identified at the end of this file. Dispatch each such task to a separate subagent during implementation, subject to available slots and the project limit of five. Story acceptance requires its independent test to pass.

Checked tasks record work on the earlier DMG installer and browser-tab flow. The December 9 revision below tracks the remaining PKG and managed-session work.

## Phase 1 · Setup

- [X] T001 Establish the pre-change baseline using the applicable automated commands in `specs/017-manage-macos-helper/quickstart.md`. Record the revision, macOS/architecture, toolchain from `go.mod`, and availability of a legacy DMG, disposable standard user and two HTTPS controller fixtures. List three distinct ordered updater builds as fixtures for T048. Produce them after the packaging slice. Use local/disposable fixtures for early checkpoints. If any checkpoint uses a live AWS deployment, apply the account, inventory and target-selection rules in T051 before its first live action. Keep fixture credentials out of the record.

## Phase 2 · Foundation for the four stories

- [X] T002 [P] Add failing tests for Darwin’s active selection in `cmd/shiftbox-helper/selection_darwin_test.go`: one committed selection per user, explicit CLI override, legacy portable and bundled imports, persisted selection ahead of bundled defaults, and an unset URL that can be read without prompting.
- [X] T003 [P] Add failing snapshot tests in `cmd/shiftbox-helper/menu_state_test.go` for offline, unconfigured, unpaired and expired states. Require coherent reads during refresh, no network access when opening the menu, and no controller version leaking from another origin.
- [X] T004 Implement the per-user selection in `cmd/shiftbox-helper/origin.go` and `cmd/shiftbox-helper/selection_darwin.go` and the menu snapshot in `cmd/shiftbox-helper/menu_state.go`. Store generation, canonical HTTPS origin, account and Keychain reference. “Persist by atomic replacement.” Apply “Scope observations to the canonical origin. Retain last-seen display data only.” Keep the current Windows origin behavior. Pass T002–T003 before wiring the UI.

## Phase 3 · US1 — Find the helper at login and on return (P1, MVP)

**Goal.** A standard user can install the helper, find it in the menu bar, and return to work after an interruption. **Independent test.** Use a paired installation and an expired pairing in turn. Exercise login, reboot, crash, sleep and network recovery. Check the menu by keyboard and confirm background recovery opens zero browser tabs.

### Tests first

- [X] T005 [P] [US1] Test quiet startup, duplicate launch, explicit Pair, revoked/expired credentials, wake and connectivity recovery in `cmd/shiftbox-helper/lifecycle_darwin_test.go`. Cover a busy browser-status port and explicit launch with a disabled or approval-required login item. Test portable first pairing from an empty selection, canceled URL entry, and first pairing with a bundled origin.
- [X] T006 [P] [US1] Extend `platform/helper/macos/package.test.sh` to require the graphical per-user agent, distinct supervised argument, branded template mark, ad-hoc seal, and Finder installation instructions on both portable and controller-specific DMGs directing the user to their home Applications folder.
- [X] T007 [P] [US1] Add macOS first-install instruction tests in `ui/app/account/helper/helper.test.tsx`. Expect Finder drag from the image, first launch from the user’s Applications folder, and explicit menu pairing. Exercise the existing Windows instructions as a regression.

### Implementation and acceptance

- [X] T008 [US1] Implement the AppKit status item, native menu and focus behavior in `cmd/shiftbox-helper/tray_darwin.go`, `cmd/shiftbox-helper/native_darwin.m` and `cmd/shiftbox-helper/tray_other.go`. Use `branding/svg/shiftbox-mark-black.svg` for a template mark, a distinct attention shape and VoiceOver label, stable command positions, unavailable-state reasons and keyboard access. Publish snapshots on the main thread and keep proxy mode headless.
- [X] T009 [US1] Implement the macOS runner lifecycle in `cmd/shiftbox-helper/main.go`, `cmd/shiftbox-helper/native_darwin.go` and `cmd/shiftbox-helper/session.go`. Separate user commands from background refresh, retain the runner lock, reconnect on wake/network restoration with bounded retry, and keep the menu usable when offline, unconfigured or unable to bind the browser port. Wire **Pair Helper…** to the existing browser approval. When no URL is saved or bundled, collect and validate the HTTPS origin on that click and retain the unpaired state if canceled. Reuse this entry form in T022. Silent login/wake must never open it.
- [X] T010 [US1] Package the graphical-session LaunchAgent in `platform/helper/macos/com.shiftbox.local-helper.plist` and `platform/helper/macos/package.sh`. Register the installed copy via SMAppService in `cmd/shiftbox-helper/native_darwin.m`. Reconcile the former main-app login item, honor disabled/approval-required status with System Settings guidance, and restart after abnormal exit while allowing logout and intentional handoff.
- [X] T011 [US1] Support Finder drag installation to the home Applications folder in `cmd/shiftbox-helper/install_darwin.go` and `platform/helper/macos/package.sh`. Direct a clean DMG launch to Finder installation and keep service registration in the installed copy. Cover duplicate and translocated launches. Preserve quarantine and offer migration only for an explicitly approved, verified pre-menu installation.
- [X] T012 [US1] Update the Mac download instructions in `ui/app/account/helper/helper-download.tsx` and `docs/site/workspaces.md` to match Finder drag installation, launch from the home Applications folder, menu pairing and login-item approval. Pass the browser regression from T007.
- [ ] T013 [US1] Execute the signed-in install, accessibility and lifecycle walkthrough in `specs/017-manage-macos-helper/quickstart.md`, steps 1–2. Use the revised PKG walkthrough from T061. Exercise fresh portable and controller-specific first pairing, Connect/Later, automatic session dismissal, and disabled/approval-required startup states. Record one runner/icon, keyboard and VoiceOver access, light/dark attention states, stop at logout, zero manual restarts, and explicit pairing after expiry. This is the MVP checkpoint for FR-001–003 and first installation under FR-013.

## Phase 4 · US2 — Change controllers or renew a pairing (P1)

**Goal.** A developer can replace a pairing while keeping a working connection until they approve the switch. **Independent test.** Pair to A, cancel a switch to B during an active session, then approve a switch and relaunch. Verify the committed URL, account and aliases on each path.

### Tests first

- [X] T014 [P] [US2] Add candidate-pairing tests in `cmd/shiftbox-helper/session_test.go` for same-origin re-pair, invalid/unreachable URL, canceled and expired approval, invalid discovery, and expiry of the original pairing while a candidate is pending. Check that candidate failures leave the previous valid slot and aliases usable.
- [X] T015 [P] [US2] Add separate-process tests in `cmd/shiftbox-helper/access_darwin_test.go` for admission racing a transition, connecting and live proxies, kernel release on exit, and cancellation scoped to the confirmed generation. Include an in-flight Claude handoff.
- [X] T016 [P] [US2] Add switch recovery tests in `cmd/shiftbox-helper/switch_darwin_test.go` for each interrupted commit phase, same-origin account changes with and without a live session, both disconnect decisions, durable selection after relaunch, and preservation of personal SSH bytes, modes, symlinks and scoped pins.
- [X] T017 [P] [US2] Extend `cmd/shiftbox-helper/browser_status_test.go` to reject old-origin and late-generation browser/Claude requests after selection changes. Check exact Host/Origin handling and isolation from another user or conflicting local listener.

### Implementation and acceptance

- [X] T018 [US2] Separate candidate discovery from live alias writes in `cmd/shiftbox-helper/session.go`. Stage each approved candidate in a separate slot through `cmd/shiftbox-helper/native_darwin.go` and `cmd/shiftbox-helper/native_darwin.m`. “Preserve the old item when staging a switch, same-origin re-pair or update.” Keep the bearer only in Keychain and retain browser proof, expiry and controller authorization checks.
- [X] T019 [US2] Implement per-user admission and lifetime leases in `cmd/shiftbox-helper/access_darwin.go`, split the existing Unix hooks in `cmd/shiftbox-helper/locks_unix.go`, and integrate with proxy dispatch in `cmd/shiftbox-helper/main.go`. “Acquire before reading a credential. Hold through connection close or handoff completion.” Reject stale origin/account arguments, track connecting proxies, and release leases on process exit.
- [X] T020 [US2] Make the loopback handler and Claude preparation in `cmd/shiftbox-helper/browser_status.go` and `cmd/shiftbox-helper/claude_launch.go` use the committed selection and generation. Hold the short handoff lease through completion, retain the existing callback checks and ignore stale completions. Keep the fixed port conflict visible to the affected user.
- [X] T021 [US2] Implement durable switch/re-pair commit and startup recovery in `cmd/shiftbox-helper/switch_darwin.go` and `cmd/shiftbox-helper/ssh_config.go`. “One serialized transition per user.” “Enforce browser approval deadline and recheck credential validity at commit.” Under admission control, stage fallible changes, commit the selection, reconcile the managed block, and recover or restore before reopening access. “Preserve user-managed SSH content, symlinks and modes.” Retire only unreferenced slots.
- [X] T022 [US2] Wire **Change Controller…** and **Re-pair Helper…** in `cmd/shiftbox-helper/tray_darwin.go` and `cmd/shiftbox-helper/native_darwin.m`. Validate HTTPS entry with inline feedback and standard paste/Return/Escape. Show the browser-approved account/controller. Apply the same check when re-pairing to a different account at the same URL. Preserve an uninterrupted same-account renewal. If a live connection would close, default to **Keep Current Controller** and disconnect only affected proxies after **Switch and Disconnect**. Otherwise browser approval completes the switch.
- [ ] T023 [US2] Execute step 3 in `specs/017-manage-macos-helper/quickstart.md`, using the managed authentication session, including automatic dismissal on approval, cancellation in the session, same-account renewal, a different-account re-pair with each disconnect decision, cancellation while sending input through SSH, consent to disconnect, a switch without active connections, expired approval, old browser denial, second-user isolation and persisted aliases after relaunch (FR-004–006, SC-003).

## Phase 5 · US3 — Identify compatibility and the component to update (P2)

**Goal.** One menu opening tells the developer whether the setup is compatible, offline, unknown, or requires a helper or controller update. **Independent test.** Compare the menu against all five controller conditions in the specification using signed-in fixtures. This checkpoint needs metadata and offer evaluation only.

### Tests first

- [X] T024 [P] [US3] Add native release and package route tests in `internal/web/helper_release_test.go`. Cover eligible bearer reads, revocation between reads, TLS, browser Origin, cookie-only/anonymous requests, missing package, malformed descriptor, fixed filename, no-store/nosniff and private static-file denial. Retain the browser download tests in `internal/web/helper_download_test.go`. Add a failing release-build assertion in `cmd/shiftbox/ui_test.go` that uses the compiled private assets through the authorized routes and checks the advertised size and SHA-256 against the full response body.
- [X] T025 [P] [US3] Test the full compatibility matrix in `cmd/shiftbox-helper/compatibility_test.go`, including distinct release labels with matching protocols, legacy 404, omitted range with same working protocol, no applicable newer build, wrong OS/architecture, 401/403, 5xx, offline cached/unknown versions and cross-origin cache isolation.
- [X] T026 [P] [US3] Extend `platform/helper/macos/package.test.sh` to check actual release/build/protocol, minimum OS, executable slices, source revision, and the emitted descriptor’s size and digest against the final DMG.
- [X] T027 [P] [US3] Add failing producer/consumer handoff cases in `platform/container/helper-assets.test.sh` and `platform/release/workflows.test.sh`. Cover descriptor/bytes/revision disagreement, missing required release assets, reused build number for a new update, and promotion of identical qualified bytes.

### Implementation and acceptance

- [X] T028 [US3] Define both fixed native GET operations from the controller contract in `specs/001-shiftbox-mvp/contracts/openapi.yaml` and regenerate `ui/lib/api-types.ts` with `sh scripts/check-openapi.sh --write`. Specify the optional package, metadata fields, binary response, scoped bearer, and failure statuses while preserving browser download and workspace discovery contracts.
- [X] T029 [US3] Stamp the bundle before signing and emit the descriptor in `platform/helper/macos/Info.plist` and `platform/helper/macos/package.sh`. Use the source-allocated monotonic build, release label, protocol, actual slices and minimum OS. “Bind build and revision to the actual packaged bytes.” Compute final DMG size/digest after packaging. Emit the allocated build for T031 to check against published release history.
- [X] T030 [US3] Extend `platform/container/verify-helper-assets.sh` and `platform/container/Dockerfile` to verify and privately embed the descriptor alongside the fixed DMG. Stamp the actual controller build identity separately from the guest compatibility version in `cmd/shiftbox/setup.go` and `cmd/shiftbox/serve_runtime.go`. Permit a development controller with no update offer.
- [X] T031 [US3] Carry the verified metadata and unchanged qualified bytes through `.github/workflows/release.yml`, `.github/workflows/deploy-main-aws.yml`, `platform/development/main-test.sh` and `platform/development/build-controller.sh`. Preserve source revision and checksum handoffs for all existing targets. Have release CI reject a newly published helper update unless its build exceeds the previously published update build. Allow retries and stable promotion of the same qualified artifact. Verify producer handoffs here. Run the end-to-end embedded-route assertion after T032 wires the handlers.
- [X] T032 [US3] Register and implement the native release and package reads in `internal/web/routes.go`, `internal/web/workspace_ssh.go`, `internal/web/helper_download.go` and `cmd/shiftbox/serve_runtime.go`. Revalidate the scoped principal and approving session on each request, finish the authorization transaction before streaming, and serve only the fixed embedded file. Keep the browser route cookie-only. Pass T024’s tagged compiled-controller test with the required packaged assets, and verify the route catalog against the OpenAPI declarations.
- [X] T033 [US3] Implement bounded metadata parsing and offer evaluation in `cmd/shiftbox-helper/compatibility.go`. Use “nonempty display labels and positive bounded integers” and an ordered inclusive range. Require a supported OS/architecture, positive bounded size and “exactly 64 hexadecimal digest characters”. Compare protocol ranges and strictly newer build numbers. Support an omitted range only under the legacy rule in the contract. Suppress malformed, mismatched and downgrade offers.
- [X] T034 [US3] Wire metadata refresh and versions into `cmd/shiftbox-helper/tray_darwin.go` and `cmd/shiftbox-helper/menu_state.go`. Show optional vs required update, controller too old, service failure, authorization restriction, legacy unknown, offline last seen and never-seen unavailable. Keep current access usable when compatibility information is missing. “Fresh authorized metadata is required to start an update.”
- [ ] T035 [US3] Execute step 4 of `specs/017-manage-macos-helper/quickstart.md` against new and legacy fixtures. Confirm the installed release, status text and update eligibility in one menu opening for every condition. Record the status portion of SC-002 here (FR-007–008). T048 completes SC-002 by exercising the keyboard update action.

## Phase 6 · US4 — Update in one click without losing work (P2)

**Goal.** A standard user can upgrade from their controller, retain pairing and connections, and recover from a failed update. **Independent test.** Use two distinct notarized builds from the same publisher, an active SSH relay and a Claude Desktop connection. Verify one-click completion, safe deferral, rollback, Retry and the next login after relocation.

### Tests first

- [X] T036 [P] [US4] Test update transfer in `cmd/shiftbox-helper/update_download_test.go` for TLS/redirect refusal, truncated or excessive payload, invalid digest, authorization lost between reads, and a controller rollout between discovery and download. Require Retry to fetch a fresh offer.
- [X] T037 [P] [US4] Test package staging in `cmd/shiftbox-helper/update_bundle_darwin_test.go` with a wrong ID, tampered signature, unexpected path or executable, mismatched build/platform, bad staged copy and mount failure. Check private staging and detach/cleanup paths.
- [X] T038 [P] [US4] Test transaction recovery in `cmd/shiftbox-helper/update_recovery_darwin_test.go` for interruption at each recorded phase, noninteractive Keychain read denial, candidate startup failure, readiness timeout and rejected macOS launch. Assert old bundle, slot, registration, aliases and Retry remain usable.
- [X] T039 [P] [US4] Test session and location decisions in `cmd/shiftbox-helper/update_sessions_darwin_test.go` for live SSH/Claude, a new proxy during admission, duplicate clicks, last lease release, same-origin build or digest replacement while leases are active, temporary outage followed by the identical offer, lost authority, changed pairing generation, writable shared install, and accepted/declined protected-path relocation.

### Implementation and acceptance

- [X] T040 [US4] Implement fixed-origin download in `cmd/shiftbox-helper/update_download.go`. Fetch current authorized metadata, validate TLS and refuse redirects, enforce time and byte bounds, and compare SHA-256 and length before mounting. Keep downloads private and distinguish recoverable transfer, policy and authorization failures.
- [X] T041 [US4] Verify the DMG and staged app in `cmd/shiftbox-helper/update_bundle_darwin.go` and `cmd/shiftbox-helper/native_darwin.m`. Mount read-only without Finder, require `com.shiftbox.local-helper` and the expected executable, verify the strict ad-hoc signature/sealed contents, metadata, actual slices and OS, then verify again at destination. Preserve quarantine and detach on all exits.
- [X] T042 [US4] Implement the incumbent’s transient update worker and secret-free journal in `cmd/shiftbox-helper/main.go` and `cmd/shiftbox-helper/update_recovery_darwin.go`. “Owner-only records and private staging.” “Constrain paths to the intended installed app and transaction directory.” Stage on the destination volume, persist intent before atomic exchange, retain the incumbent/backup, and coordinate intentional exit with launchd.
- [X] T043 [US4] Implement credential handoff in `cmd/shiftbox-helper/native_darwin.go`, `cmd/shiftbox-helper/native_darwin.m` and `cmd/shiftbox-helper/update_recovery_darwin.go`. Transfer a valid pairing only to the verified successor over a private inherited channel. Require a separate candidate Keychain slot and readback without interaction. Keep the old item through rollback and exclude credentials from argv, files and logs.
- [X] T044 [US4] Implement bounded, challenge-bound readiness and rollback in `cmd/shiftbox-helper/update_recovery_darwin.go`. Verify the new build/path, one runner, usable menu, registration, local pairing and alias paths. “Recover by comparing recorded phase with actual bundles, registration and readiness.” On failure restore the working bundle, selection, managed paths and startup, then expose Retry. A controller outage alone leaves a healthy local helper usable offline.
- [X] T045 [US4] Integrate active-session decisions in `cmd/shiftbox-helper/update_sessions_darwin.go` with `cmd/shiftbox-helper/access_darwin.go`. Allow qualified nondisruptive same-path replacement. Otherwise show pending, serialize final admission, and finish automatically after the last affected lease closes. Before replacement, revalidate the authorized origin, generation, build and digest. Wait through a temporary outage. Discard superseded work and show the new offer for a fresh click. Return pairing guidance on expiry or an access explanation on denial. An ordinary update never cancels a proxy.
- [X] T046 [US4] Implement the standard-user destination decision in `cmd/shiftbox-helper/install_darwin.go` and `cmd/shiftbox-helper/ssh_config.go`. Check whether the current user can replace the app in its parent. On a protected shared location offer a one-time move, preserve the working copy on decline/failure, and on success rewrite this user’s login registration and managed ProxyCommand paths. Preserve shared copies needed by other users.
- [X] T047 [US4] Wire **Update Helper**, pending reason, failure and **Retry** in `cmd/shiftbox-helper/tray_darwin.go`. One click authorizes all ordinary steps. Suppress duplicate starts, show progress without stealing focus, and report the installed version after relaunch.
- [ ] T048 [US4] Execute steps 5–7 of `specs/017-manage-macos-helper/quickstart.md` on a signed-in standard Mac user with distinct notarized builds from the same publisher. For protected-folder relocation use A1 → A2, log in again, then update A2 → A3 in the same profile. Activate Update Helper using the keyboard. Verify that a superseded offer installs nothing and that the identical reauthorized offer resumes after an outage. Record actual live SSH/Claude continuity, noninteractive Keychain reuse, fault rollback/Retry, a deferred move, one runner at next login and a second one-click update. Qualify migration of an existing pre-menu install via the PKG separately, preserving any existing untracked relay (FR-009–013, SC-004–006).

## Phase 7 · Cross-platform and release qualification

- [ ] T049 Add the Darwin native test commands to the existing Mac job in `.github/workflows/ci.yml`. Run the race suite, controller TLS integration, native packaging, the tagged `cmd/shiftbox/ui_test.go` gate with required embedded assets, `go test ./tests/contract -run TestManagementRouteContract` and OpenAPI type drift, browser approval E2E and both Windows packaging architectures from `specs/017-manage-macos-helper/quickstart.md`. Record executed results and resolve regressions before candidate qualification.
- [ ] T050 Complete the developer guide in `docs/site/workspaces.md` for switching controllers, keeping or disconnecting a session, compatibility messages, one-click updates, protected-folder relocation and Retry. Match labels and behavior observed in the signed-in walkthroughs.
- [ ] T051 Qualify the finished candidate using `platform/qualification/README.md` and `specs/017-manage-macos-helper/quickstart.md`. Before live AWS work verify account 888293065132, profile shiftbox-testing and region us-east-2, inventory deployments and obtain the target if ambiguous. Follow the approved change-set procedure, record stack/URL, controller digest, ECS revision and the distinct installer PKG and update DMG digests. Record exercised macOS versions and architectures, including macOS 13 and the current supported version for each advertised architecture. Verify the signed-in journeys and persistence against those bytes, complete the release gates and clean up test resources.

## Test rollout status · December 8, 2026

The [validation record](quickstart.md#test-cluster-candidate--december-8-2026) identifies the controller used for that rollout and exact macOS and Windows artifacts. T013, T023, T035 and T048 await collaborative signed-in observations. T050's user guide is written and awaits confirmation against those observations. T049's Mac, browser, API, packaging and compiled-controller checks passed. The user deferred fresh Windows packaging and release-candidate qualification and approved carrying forward the deployed Windows installers. T051's development rollout and staging cleanup are complete. Its remaining checks cover signed-in journeys, supported Mac versions and release qualification.

## Dependencies and parallel execution

**Delivery order:** Setup (T001) → foundation (T002–T004) → US1 → US2 → US3 → US4 → qualification. US2 uses US1’s native commands. US3’s controller and package tests can use fixtures independently of account switching. T028–T031 prepare the contract and producer assets. T032 brings the embedded route check to green. T035 checks menu status and offer eligibility, and T048 exercises the resulting action. US4 consumes US2’s leases and credential slots and US3’s authenticated package contract. Follow the stated prerequisites for the December 9 revision, including T054’s dependency on T058–T061. Elsewhere use the numeric order outside the parallel groups below. Each story checkpoint is independently repeatable with the fixtures in the quickstart.

| Group | Parallel example after the preceding checkpoint | Join before |
| --- | --- | --- |
| Foundation | T002 origin tests and T003 snapshot tests | T004 |
| US1 | T005 lifecycle, T006 DMG, T007 browser copy | T008 |
| US2 | T014 candidate approval, T015 process leases, T016 commit recovery, T017 browser isolation | T018 |
| US3 | T024 route authority, T025 compatibility, T026 package stamping, T027 artifact handoff | T028 |
| US4 | T036 transfer, T037 bundle verification, T038 crash recovery, T039 live sessions and relocation | T040 |

## Implementation strategy and coverage

Deliver **US1 first** as the smallest usable increment: an installed, discoverable helper that returns quietly after login or interruption. Validate US2 with two controllers before adding the release offer. Validate US3 against a legacy controller before enabling one-click updates. US4 requires native evidence before declaring a same-path update nondisruptive. Completed development slices still need the final qualification phase.

| Requirement or criterion | Delivery tasks | Verification tasks |
| --- | --- | --- |
| FR-001 · Signed-in lifecycle | T009–T011 | T005, T006, T013 |
| FR-002 · Menu presence and status | T004, T008, T034, T047 | T003, T013, T035, T048 |
| FR-003 · Discoverable, deliberate pairing | T008, T009, T022, T060 | T005, T013, T023, T056, T057, T062 |
| FR-004 · One controller and browser approval | T004, T018, T021, T022, T059, T060 | T002, T014, T023, T056, T057, T062 |
| FR-005 · Durable switch or retention of prior setup | T018–T021 | T014–T017, T023 |
| FR-006 · Consent for live disconnection | T019–T022 | T015, T016, T023 |
| FR-007 · Protocol compatibility and actions | T028–T034 | T024–T027, T035 |
| FR-008 · Legacy, offline and downgrade behavior | T033, T034 | T003, T025, T035 |
| FR-009 · One-click update | T032, T040–T047 | T036, T039, T048 |
| FR-010 · Package origin, identity and integrity | T029–T033, T040, T041 | T024, T026, T027, T036, T037, T048 |
| FR-011 · Session continuity and deferred completion | T019, T020, T043–T046 | T015, T038, T039, T048 |
| FR-012 · Failure recovery, Retry and installed version | T040–T044, T047 | T036–T038, T048 |
| FR-013 · Standard-user install and relocation | T010–T012, T046, T058, T061 | T006, T007, T013, T039, T048, T054, T055 |
| SC-001 · Zero manual relaunches | T009, T010 | T013 |
| SC-002 · Single menu opening and keyboard access | T008, T022, T033, T034, T047 | T013, T023, T035, T048 |
| SC-003 · Canceled or successful controller change | T018–T022 | T014–T017, T023 |
| SC-004 · One click and fresh workspace access | T040–T047 | T048 |
| SC-005 · Zero dropped test connections | T019, T020, T045 | T015, T039, T048 |
| SC-006 · Usable rollback and next post-move update | T042–T047 | T038, T039, T048 |
| SC-007 · Per-user install and automatic return after pairing | T058–T061 | T054–T057, T062 |

T001 establishes the baseline. T049–T051 apply across all stories and cover CI regression, user guidance and qualification of the exact candidate.

## Developer ID signing follow-up

- [X] T052 [P] Test Developer ID packaging prerequisites and notarization failure handling, then implement signing and notarization of the app and DMG. Keep ad-hoc fixtures explicitly selectable for local tests.
- [X] T053 [P] Test and implement signed updates restricted to the current publisher’s Developer ID Application team. Preserve the installed helper and existing Gatekeeper checks when verification fails.
- [ ] T054 After T058–T061 and Apple credential provisioning, qualify and deploy the signed PKG and update DMG from the same build to the test controller under T051. Verify both Developer ID identities, stapled tickets, Gatekeeper and both download digests. Walk through one-time PKG migration from build 5 or 6 and verify the next signed-to-signed DMG update on the tester’s Mac.

## Per-user PKG and managed authentication session · December 9 revision

Write the commented tests T055–T057 first. These three tasks can run in parallel. Join them before changing the corresponding production paths.

- [X] T055 [P] [US1] Add packaging, handoff and download regressions in `platform/helper/macos/package.test.sh`, `platform/container/` and `internal/web/helper_download_test.go`. Cover the current-user domain, both origin variants, installer and app signer types, rejected notarization, and the authenticated browser PKG versus native DMG. Fail on a missing or swapped artifact or a descriptor whose size or digest describes the PKG.
- [X] T056 [P] [US2] Test the versioned managed callback in `internal/web/helper_pairing_test.go`, `ui/lib/helper-pairing.test.ts` and the helper approval page tests. Cover Dex sign-in/resume, explicit approval, cancellation, wrong redirect or state, replay, expiry and verifier mismatch. Exercise existing Windows and legacy loopback requests.
- [X] T057 [P] [US1/US2] Add Darwin pairing and lifecycle tests in `cmd/shiftbox-helper/` for first Connect/Later, first Pair, re-pair and controller change. Cover one live session, session startup failure, user dismissal, expired and late callbacks, superseded requests, exchange failure and unsupported controllers. Assert quiet unattended launches, no ordinary completion tab and preservation of a valid prior pairing on failure.
- [X] T058 [US1] Extend `platform/helper/macos/package.sh` to produce a current-user-only Installer package for `~/Applications/ShiftBox Local Helper.app` and the existing DMG from the same signed app. Sign, notarize and staple the PKG. Extend the private artifact verifier, Docker build, development and release packaging workflows to carry and check both outputs. Verify repeat installation with one runner and preservation of user-owned state.
- [X] T059 [US2] Extend `internal/web/helper_pairing.go`, `ui/lib/helper-pairing.ts`, login resume and the approval page to implement the managed callback in plan.md. Validate and bind the exact return URI at approval and exchange. Return the approved code or cancellation directly to the session. Keep controller-side authorization, expiry and one-time exchange, and regression-test older clients.
- [X] T060 [US1/US2] Add the AuthenticationServices bridge and presentation anchor in `cmd/shiftbox-helper/native_darwin.{go,m}`. Wire explicit first-open and menu actions through the managed session in the Darwin lifecycle and pairing code, including handoff to an already-running agent. Validate the completion, exchange the code and commit using existing Keychain and disconnect-consent logic. Present the resulting paired, canceled or retryable state in the helper.
- [X] T061 [US1] Serve the signed PKG from the authenticated Mac browser download, with the correct filename and content type. Verify the compiled controller’s embedded artifacts through both download paths. Update the download page, developer guide, native lifecycle and controller contracts, and quickstart with the PKG install, first Connect/Later, re-pair, and DMG update walkthroughs. Exercise the Windows download as a regression.
- [ ] T062 [US1/US2] After T054, run T013 and T023 on a standard account on macOS 13 and the current supported macOS. Observe installation without admin credentials, explicit first open, sign-in if required, first approval and re-pair returning automatically with zero completion tabs to close. Check the state after relaunch, cancel an unpaired attempt and a working re-pair, and verify login/wake opens no authentication UI. Record results in the quickstart against the actual build and controller.

## Follow-up from the build 7 login walkthrough

- [X] T063 [P] Test and shorten the macOS helper's offline retry interval so it promptly detects restoration of a private controller route after login. Keep healthy polling and unattended login behavior intact.
- [X] T064 [P] Test and implement the compact native menu with the controller origin and independently labeled connection and pairing stoplights. Move version, compatibility, startup and diagnostic text into an accessible About ShiftBox Helper modal and preserve the existing management actions.

## Repeat PKG installation over a running login helper

- [X] T065 [P] Test and package an installer hook that hands a repeat installation to the newly installed helper in the installing user's GUI session. Preserve quiet first installation and disabled login items.
- [X] T066 [P] Test and implement a native package-upgrade command that refreshes the running helper's registration and verifies that the new version starts. Keep pairing and independent workspace sessions intact.
- [X] T067 Build the next test PKG and deploy it to the test controller. Verify the exact package and record the build 8 upgrade walkthrough.
- [X] T068 [P] Exercise the upgrade with an isolated Mac login service and Apple Installer where possible. Verify the old process is replaced and the new process starts before Installer reports success. Preserve the tester’s build 8 installation for the live walkthrough.

## Durable helper authorization

- [X] T069 [P] Test and implement durable per-account device grants, bounded access tokens, rotating refresh tokens, replay protection, current policy enforcement, and transactional offboarding in both database profiles.
- [X] T070 [P] Test and implement macOS durable pairing, serialized and retryable Keychain renewal, explicit reauthentication, and distinct offline, seven-day expiry, revocation and locked Keychain states across helper entry points.
- [X] T071 [P] Test and implement account controls to list and revoke a paired helper and explicitly approve durable access or renew identity authorization.
- [X] T072 Integrate the versioned controller endpoints with the helper and management UI, verify revocation, reconnect and legacy compatibility, and document the resulting contract.

## In-app update walkthrough

- [X] T073 [P] Test and fix obsolete update failures after native or package upgrades. Preserve actionable failures and retry when a newer eligible build is available.
- [X] T074 [P] Test and expose the same one-click update and retry actions in About ShiftBox Helper, using current availability and preserving dismissal.
- [X] T075 Verify the signed in-app update candidate, publish it to the test controller, and leave the installed Mac helper to the tester for the build 11 walkthrough.
- [X] T076 Reproduce and fix the tray update hanging after verification, and verify the retiring helper exits so the update worker can proceed.
- [X] T077 Notarize the build 14 app, PKG and DMG, deploy them to the test controller, and verify the offered build. The paired Mac contacted `test-controller:19` at `https://test.shiftbox.dev`.
