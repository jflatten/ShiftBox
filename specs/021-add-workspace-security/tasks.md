# Tasks: Workspace security monitoring and AI agent controls

**Feature** 021 · [Spec](spec.md) · [Plan](plan.md) · [Research](research.md) · [Data model](data-model.md) · [Qualification](quickstart.md)

## Format and path conventions

Paths start at the repository root. New filenames are proposed destinations. Reserve the next free paired Goose migration number if 00053 is taken before implementation. Follow the [constitution](../../.specify/memory/constitution.md) and [approved design](../../documentation/architecture/design-readback.md). Keep architecture references unchanged.

Write commented tests first, observe each intended failure before implementing and rerun after each change. For every route include negative authorization, validation and stale state cases. For every administrative control require discoverability, keyboard access, signed-in save and reload, and a rejected unauthorized request. Check each task here immediately after completion. Run each marked parallel task in its own subagent in the groups below, up to three concurrently. Finish each group before continuing.

## Phase 1: Setup

- [X] T001 Record baseline toolchain, guest compatibility, dependency checksums to obtain, test prerequisites and test matrix in specs/021-add-workspace-security/evidence.md using specs/021-add-workspace-security/quickstart.md. Record blocked or skipped gates explicitly. Prepare the test-only identity, generation, clock and isolated database fixture inputs in internal/testsupport/security.go before the foundation tests. Never expose a production fixture route.
- [X] T002 [P] Prepare benign runtime markers, protected test files and native permission baselines in tests/acceptance/security/fixtures/README.md for all three runtime matches and deny, ask and neutral decisions.
- [X] T003 [P] Prepare valid A/B snapshots, invalid individual sections, tag movement and symlink fixtures in tests/contract/testdata/security/manifest-fixtures.json following specs/021-add-workspace-security/contracts/guest-and-rules.md.
- [X] T004 [P] Define synthetic receiver responses, private trust, invalid certificates and credential leak canaries in tests/integration/testdata/security/export.json per specs/021-add-workspace-security/contracts/export.md. Use ephemeral test keys.

## Phase 2: Foundational prerequisites

**Blocker** Prove the paired guest integration before committing to the production integration. The qualification harness uses disposable fixtures and no production permissions.

- [X] T005 [P] Write failing qualification cases in tests/acceptance/security/sensors_test.go for kernel coverage, neutral Monitor on broker failure, staged dual activation, compensation, resource use, event drops and zero raw output.
- [X] T006 [P] Write the staffed native SSH test procedure in tests/acceptance/security/desktop.md for cold launch, existing session, native prompts, hook absence, socket failure, session preservation, rebuild and both path namespaces.
- [X] T007 Build the disposable two-worker qualification harness in tests/acceptance/security/handoff.sh with isolated feedback ports, stable hook dispatch, paired probes and forced single-section failure. Retain sanitized evidence only.
- [X] T008 Execute T005–T007 on a disposable Small AWS workspace following specs/021-add-workspace-security/quickstart.md and record actual engine, kernel, packaging, license, resource, paired seat and privacy evidence in specs/021-add-workspace-security/evidence.md. Clean up. Stop for design review if the gate fails.
- [X] T009 [P] Test fresh and populated upgrades on both databases in internal/database/security_migration_test.go including old notice receipts, defaults, uniqueness, foreign keys and retention isolation.
- [X] T010 [P] Test owner-only projection, administrator role loss, project grant denial and permission changes in internal/auth/security_policy_test.go and tests/contract/security_authorization_test.go.
- [X] T011 [P] Test strict manifest validation, safe summaries, unknown fields, credential canaries and sealed settings isolation in internal/security/model_test.go. Enforce “Reject files over 1 MiB or non-regular Git entries.”
- [X] T012 Create matching migrations/postgres/00053_security.sql and migrations/sqlite/00053_security.sql for all records, indexes and constraints in specs/021-add-workspace-security/data-model.md. Preserve “Existing installations start Off with no overrides, notices or exports enabled.” Enforce “System security notices require admin audience and permit a null creator only for system origin.” Preserve legacy receipts and keep security notices disabled until T032. Include a unique notice intent per finding, safe occurrence digest and queue membership revision. Keep receipt and audience constraints intact across SQLite table replacement.
- [X] T013 Define shared enums, strict manifest and safe event types, validation and installation-bound secret purposes in internal/security/model.go and internal/security/credentials.go. Require unique IDs per source, “severity low/medium/high/critical” and “Default history 30 days.” Use “Singleton revision, repository identity, sealed credential reference, default mode, selected ruleset, history days, Critical notices switch” in internal/security/model.go. Keep repository and export keys outside application secret lookup.
- [X] T014 Add owner, administrative read, review and configuration permissions in internal/auth/policy.go and internal/web/session_routes.go. Register only implemented routes in internal/web/routes.go, bind protected handlers in internal/app/browser_server.go and keep inactive features unavailable.
- [X] T015 Pin the qualified guest artifacts, checksums and licenses in platform/packer/install-toolchain.sh and platform/packer/aws/guest-bundle.py. Verify inclusion through platform/packer/aws/shiftbox.pkr.hcl and platform/guest/shiftbox-agent.service without new installation steps or inbound ports.
- [X] T016 Complete issued-policy and seeded review-state fixtures in internal/testsupport/security.go. Verify T009–T011 at the schema, model and authorization layers. Run end-to-end route assertions only after their handlers land in T029, T032, T043, T064 and T072. Record the foundation gate in specs/021-add-workspace-security/evidence.md.

## Phase 3: User Story 1 - Investigate activity inside a workspace (P1, MVP)

**Goal** Deliver owner visibility and administrator investigation across workspaces. Include optional notices and OTLP because the specification assigns them to US1.

**Independent test** Run a normal build and a benign credential read without Claude. Compare administrator, owner and unrelated user views. Exercise the separate synthetic alert, notification and export fixtures without other stories.

### Tests first

- [X] T017 [P] [US1] Test authenticated status/events, stale releases, wrong generations, duplicate IDs, forged ownership, bounded input and lost replies in tests/contract/security_guest_test.go against specs/021-add-workspace-security/contracts/guest-and-rules.md. Cover setup before paired readiness, changed-content conflicts and SC-019 replay with stable identifiers.
- [X] T018 [P] [US1] Test normal shells, three protected activities, safe sensor output, drops, inactive and stale coverage in internal/guest/security_runtime_test.go and internal/security/coverage_test.go.
- [X] T019 [P] [US1] Test concurrent grouping, retained predecessor, delayed events, history cleanup and single first-Critical transition in internal/security/findings_test.go. Check severity changes under the same stable rule ID and ensure a notification publication failure cannot roll back evidence.
- [X] T020 [P] [US1] Test owner and admin read contracts, settings, filters, matching counts, cursor boundaries and reconnect in tests/contract/security_dashboard_test.go against specs/021-add-workspace-security/contracts/management.md. Exercise real management route authorization, CSRF and stream revocation once handlers are registered.
- [X] T021 [P] [US1] Test notice eligibility, read/dismiss, role loss, recurrence and independent history in tests/contract/security_notices_test.go and ui/features/notices/security-notices.test.tsx. Inject failed publication and retry after restart, including a disabled first transition with no later backfill.
- [X] T022 [P] [US1] Write signed-in browser scenarios for overview, workspace detail, filtering, settings, live/pause, gaps and revocation in ui/tests/e2e/security-dashboard.spec.ts. Include quiet unhealthy workspaces and keyboard paths.

### Runtime evidence and dashboard

- [X] T023 [US1] Implement monitoring lifecycle, setup/rebuild/interactive context, approved event fields and kernel drop accounting in internal/guest/security_runtime.go and internal/guest/devcontainer.go. Start before monitored setup and keep synthetic probes out of findings.
- [X] T024 [US1] Implement bounded authenticated reporting and capability negotiation in internal/guest/security_report.go and internal/guest/agent_poll.go. Limit reports to “100 records or 256 KiB per report.” Preserve IDs across uncertain delivery and separate security traffic from developer activity.
- [X] T025 [US1] Implement source health, gap history and expiry in internal/security/coverage.go. Track “Disabled, inactive, unverified, healthy, degraded or unavailable.” Report every 30 seconds, stale at 90 seconds, reverify after generation changes. Allow setup evidence for a current issued revision without marking either a missing agent healthy or an incomplete rollout Current.
- [X] T026 [US1] Implement transactional acceptance in internal/security/ingest.go and internal/security/findings.go. “Deduplicate on workspace, generation, source and stable source event ID before side effects.” Enforce “one unresolved finding per (workspace, source, stable rule, decision) with a partial unique index and conflict retry.” Store “optional opaque session reference, reason/resource codes, finding ID where applicable” and preserve applied policy, peak severity and previous resolved link. Exclude context-only records. Compare canonical sanitized digests on replay. Persist a single eligible notice intent with the first Critical transition, independent of delivery success.
- [X] T027 [US1] Bind /status and /events to current mTLS generation and recognized issued revisions in internal/web/guest_routes.go and internal/app/guest_server.go. Reject foreign identity, oversized input and unknown fields before mutation. Acknowledge only committed data.
- [X] T028 [US1] Implement filter-before-group queries, separate owner projections, time bounds, occurrence cursors, drill-down counts and retention cleanup in internal/security/queries.go and internal/security/retention.go. Preserve first-Critical claims, audit, active policy and workspace files.
- [X] T029 [US1] Define US1 read and settings routes in specs/001-shiftbox-mvp/contracts/openapi.yaml, regenerate ui/lib/api-types.ts with scripts/check-openapi.sh --write and wire authorized handlers and revocable invalidations in internal/web/security_routes.go and internal/web/security_events.go.
- [X] T030 [US1] Add branded Administration → Security navigation, five tabs, filters, trends, current health, drill-down counts and labeled state chips in ui/components/app-shell.tsx, ui/app/security/page.tsx and ui/features/security/overview.tsx. Distinguish no matches, failures, loading and missing coverage.
- [X] T031 [US1] Add grouped Alerts, occurrence detail, safe owner timeline and live query refresh in ui/features/security/alerts.tsx, ui/features/security/queries.ts and ui/features/workspaces/workspace-detail.tsx. Preserve cursor, selection, filters and drafts during pause/reconnect, show incoming counts and clear data on revocation.
- [X] T032 [US1] Extend internal/web/notice_routes.go and internal/security/ingest.go for one safe administrator notice on first Critical while enabled, including linked recurrences. Recheck eligibility on list, history, receipt and link. Preserve general announcements and local findings on delivery failure. Publish pending intents idempotently from internal/app/security.go after commit. Recover failed attempts on restart without duplicating notices.
- [X] T033 [US1] Wire retention and Critical settings, save/reload and audit in ui/features/security/settings.tsx and internal/app/security.go. Update ui/features/notices/use-notices.ts and ui/features/notices/notice-toast.tsx for scoped links, role changes and per-reader state.
- [X] T034 [US1] Run the standalone runtime trials of SC-001 and SC-004 and fixture-backed owner, filter, live and notice portions of SC-005 and SC-011–013 using a test-issued policy and seeded review states in ui/tests/e2e/security-dashboard.spec.ts. Record actual results in specs/021-add-workspace-security/evidence.md. Production enablement depends on US3. Defer real Monitor/Enforce and resolution trials to T067 and T074.

### Export tests first

- [X] T035 [P] [US1] Test filters, synthetic test isolation, secret masking, revision conflicts, destination transfer and authorization in tests/contract/security_export_test.go against specs/021-add-workspace-security/contracts/export.md. Test stale confirmation with the same count but different IDs, no credential reuse on destination replacement and retention changes that invalidate queue age.
- [X] T036 [P] [US1] Test protobuf decoding, all auth methods, trust failures, partial rejection, timeout, retry, restart, expiry and count limits in tests/integration/security_export_test.go. Test disable/resume, no new admissions while disabled and duplicate source reports before queue admission.
- [X] T037 [P] [US1] Test setting persistence, credential replacement, delivery health, manual retry, cancel, transfer, discard and concurrent arrivals in ui/tests/e2e/security-export.spec.ts.

### Export implementation

- [X] T038 [US1] Implement one sealed target and admission rules in internal/security/export_settings.go. Enforce “positive age/count limits”, “Empty filter sets are unrestricted.” and “Enforce maximum age within history retention.” Match any selection within a category and every restricted category. Validate both retention and maximum age on changes from either settings screen.
- [X] T039 [US1] Add durable admission to internal/security/ingest.go and claims to internal/security/outbox.go. Store “Unique occurrence ID, sanitized immutable export fields, endpoint version, creation and next-attempt times, attempt count and bounded claim deadline.” Expire before admission, count overflow, preserve local history and recover abandoned claims. Advance the membership revision for admissions, removals and retargeting in the same transaction as the queue change.
- [X] T040 [US1] Implement OTLP Logs protobuf and bounded HTTPS transport in internal/security/otlp.go and promote direct dependencies in go.mod and go.sum. Map severity, omit sensitive fields, verify hostname and trust, enforce destination restrictions and test bearer, custom headers and mutual TLS without redirects.
- [X] T041 [US1] Implement a single post-commit dispatcher in internal/security/export_worker.go and internal/app/security.go. Handle full and partial success, permanent loss, Retry-After, backoff, pause on disable, stable identifiers, explicit retry and persistent loss metrics per contract.
- [X] T042 [US1] Implement validated test/save/retry/status and fenced destination change in internal/web/security_export.go and internal/security/export_change.go. Recheck authority, revision and backlog after draining outstanding requests. Require unselected Transfer/Discard confirmation, fresh destination credentials and audit. “Preserve original age and ID on transfer.” Retain queue on rotation. Bind confirmation to principal, both destinations and exact membership revision. Reject stale reviews including equal counts. Perform network checks outside transactions and reauthorize before saving.
- [X] T043 [US1] Register export routes in internal/web/routes.go and specs/001-shiftbox-mvp/contracts/openapi.yaml, regenerate ui/lib/api-types.ts and deliver secure settings, masked replacements, certificate expiry, test results, delivery health and confirmation dialogs in ui/features/security/export.tsx. Include paused delivery state, queue expiry warnings and explicit reconfirmation on conflict.
- [X] T044 [US1] Run SC-014–018 from specs/021-add-workspace-security/quickstart.md with both databases and disposable receivers. Verify zero sensitive fields, original IDs after restart and no changes to local findings. Record results in specs/021-add-workspace-security/evidence.md. Include the SC-020 equal-count race and SC-019 replay using local fixtures. Defer restored delivery to T077.

## Phase 4: User Story 2 - Monitor native Claude sessions (P1)

**Goal** Keep the paired Desktop SSH experience, seat authentication and native decisions intact while explaining requested actions.

**Independent test** Compare ten paired Off and Monitor sessions using an issued test policy. Exercise a normal edit, declined prompt, protected edit, broker loss and missing hook without API credentials.

### Tests first

- [X] T045 [P] [US2] Write decision table tests for defer, would-block, would-ask, invalid response, timeout and missing invocation in internal/guest/security_hook_test.go using specs/021-add-workspace-security/contracts/guest-and-rules.md.
- [X] T046 [P] [US2] Test remote path resolution, single registration, existing settings preservation, cold start and rebuild in tests/integration/security_claude_test.go.
- [X] T047 [P] [US2] Test distinct request, decision, known outcome and runtime evidence, receipt of unrelated activity and missing agent coverage in ui/features/security/agent-timeline.test.tsx and tests/contract/security_agent_test.go.

### Implementation

- [X] T048 [US2] Install the qualified Prempti source-only worker with isolated feedback and stable remote command adapter in internal/guest/security_prempti.go and internal/guest/security_hook.go. Enforce neutral Monitor on all errors, no affirmative override, no collection in Off and no raw local diagnostics.
- [X] T049 [US2] Prepare the adapter before SSH readiness and restore it on rebuild in internal/guest/ssh_workspace.go and internal/guest/rebuild.go. Preserve developer settings and session credentials, probe actual invocation and report unavailable or unverified coverage independently.
- [X] T050 [US2] Validate explicit opaque correlations and supported event kinds in internal/security/ingest.go. Render native requests, predictions, decisions, known outcomes and uncertainty in ui/features/security/agent-timeline.tsx and ui/features/security/alerts.tsx. Never infer execution from approval or attribute by timing.
- [X] T051 [US2] Execute SC-002 and relevant SC-004–005 trials from tests/acceptance/security/desktop.md. Verify no inference changes, no duplicate invocation, no new client setup and identical baseline permissions. Record paired results in specs/021-add-workspace-security/evidence.md.

## Phase 5: User Story 3 - Activate ruleset versions and manage enforcement (P2)

**Goal** Let administrators review an exact Git version, select each scope independently and update running workspaces without losing protection or sessions.

**Independent test** Use two projects, a moved tag and two running guests. Change only one inherited field, reject an invalid section and change the other field. Verify one failed guest keeps both old sections while a live native session on the other applies the new decisions.

### Tests first

- [X] T052 [P] [US3] Test repository binding, moved tags, wrong digests, schema rejection, unsupported tools, safe errors and rollback in tests/contract/security_rules_test.go against specs/021-add-workspace-security/contracts/guest-and-rules.md. Reject rebinding a reviewed pin to a different repository, unsafe redirects and loss of authority during network validation.
- [X] T053 [P] [US3] Test independent inheritance, mode-only revision, conflicting edits, explicit Off, retained pins and stale acknowledgements in internal/security/policy_test.go and tests/contract/security_policy_test.go.
- [X] T054 [P] [US3] Test live watch wakeup, legacy guests, reconnect, partial staging failure, interruption recovery, failed restore, no duplicate sensor events and pre/post-switch decisions in tests/integration/security_rollout_test.go. Drop the post-switch acknowledgement and verify exactly one local switch after recovery.
- [X] T055 [P] [US3] Test deny precedence, supported ask, missing verdict, native decline, unanswered approvals and unchanged files in internal/guest/security_enforce_test.go.
- [X] T056 [P] [US3] Write administrator and member browser trials for inspect, validate, activate, rollback, inheritance reset, incompatible profiles and persistent rollout status in ui/tests/e2e/security-policy.spec.ts.

### Implementation

- [X] T057 [US3] Add bounded HTTPS Git discovery and bare object reads in internal/security/repository.go and package Git in platform/container/Dockerfile. Use controller-only read credentials, no checkout, no redirects, no inherited configuration or hooks, restricted destinations and disposable storage.
- [X] T058 [US3] Implement strict shiftbox-security.json validation in internal/security/rules.go and immutable caching in internal/security/snapshots.go. Require “Immutable repository identity + full commit, safe display label, manifest version, normalized sections, digest, validator version and validation time” and “Both sections valid together.” Revalidate capabilities and preserve referenced pins.
- [X] T059 [US3] Implement global and project selection in internal/security/policy.go. Enforce “One repository.” and “Require validated selection to enable.” Store “Stable project template ID, optional mode, optional snapshot, edit revision” and “Inherit independently. Explicit Off differs from null. Clear both to remove override.” Reject stale edits, unauthorized overrides and silent repository rebinding.
- [X] T060 [US3] Commit audited desired deployments in internal/security/rollout.go, including earlier template revisions and stopped workspaces. “Increment on any effective change including rollback to an old commit. Only matching acknowledgements advance Current.” Preserve issued versions for delayed evidence and signal after commit.
- [X] T061 [US3] Implement /watch and /bundle/{revision} in internal/web/guest_routes.go and internal/guest/security_watch.go with immediate durable recheck, 20-second renewals, bounded generation-authorized fetches, reconnect and release negotiation. Keep lifecycle polling independent.
- [X] T062 [US3] Implement staged handoff in internal/guest/security_apply.go. Validate both digests and probes, isolate candidate outputs, persist one active tuple, fence in-flight work, confirm Off and restore previous complete pair on failure. Recover interrupted transitions without restarting the workspace. Persist committed revision and digest before reporting. Re-probe and reacknowledge on ambiguous receipt without a second handoff.
- [X] T063 [US3] Implement local Enforce decisions in internal/guest/security_hook.go. Deny precedes ask, unanswered approval cannot run, unmatched defers, installed interceptor failure denies, missing interception shows a gap. Continue confirmed policy while offline.
- [X] T064 [US3] Wire repository, ruleset, policy and rollout routes in internal/web/security_policy.go, internal/web/routes.go and internal/app/security.go. Extend specs/001-shiftbox-mvp/contracts/openapi.yaml and regenerate ui/lib/api-types.ts. Include audit, safe failures and actual versus desired fields. Use post-commit I/O and fresh authorization for delayed Git results. Register every management handler and expose permission flags in internal/web/session_routes.go.
- [X] T065 [US3] Implement repository setup and select → validate → confirm Stepper in ui/features/security/rulesets.tsx. Show both sections, label plus full commit, supported actions, scope, impact, independent overrides, Off semantics and explicit rollback.
- [X] T066 [US3] Implement Current, Updating, Failed and Offline chips, desired and applied mode and version, last success, failures and source health in ui/features/security/workspaces.tsx. Connect ruleset and workspace views to ui/app/security/page.tsx and preserve filters across reload.
- [X] T067 [US3] Execute SC-003 and SC-008–010 in specs/021-add-workspace-security/quickstart.md. Recheck the US1 and US2 native paths with saved Git policies and signed-in changes instead of fixtures. Record ten trials per decision and paired rollback evidence in specs/021-add-workspace-security/evidence.md. Include SC-019 lost policy acknowledgement and fresh setup reports.

## Phase 6: User Story 4 - Review and respond to a finding (P3)

**Goal** Support accountable human review and authorized stops while preserving developer work.

**Independent test** Seed an open finding, assign it, add a note, resolve and trigger recurrence. Verify administrator-only history and cancel, deny, uncertain and successful stop outcomes without policy changes.

### Tests first

- [X] T068 [P] [US4] Test concurrent assignment, invalid reason, reviewer demotion, confidential notes and recurrence boundaries in tests/contract/security_review_test.go per specs/021-add-workspace-security/contracts/management.md.
- [X] T069 [P] [US4] Test stop cancellation, permission loss, foreign finding linkage, ambiguous provider result and idempotent reconciliation in tests/integration/security_response_test.go.
- [X] T070 [P] [US4] Test keyboard-accessible review, unsaved draft during refresh, reason validation, safe history and owner isolation in ui/tests/e2e/security-review.spec.ts. Repeat the full SC-011–013 matrix including actual review transitions, lost delivery and both source/mode combinations.

### Implementation

- [X] T071 [US4] Implement revision-checked assignment, internal notes, actor history and transitions in internal/security/review.go. “Open → Under review → Resolved or Open → Resolved.” “Assignment conveys no access.” Require Confirmed security incident, False positive, Expected development activity, Accepted risk or Remediated on resolution.
- [X] T072 [US4] Bind administrator review routes and audit in internal/web/security_review.go and internal/web/routes.go. Link only the matching workspace’s existing stop action and durable operation result, reauthorize before action, preserve pending uncertainty and exclude note text from summaries. Wire the authorized handler in internal/app/browser_server.go and register the route in internal/web/routes.go. Test rejected direct writes after role loss.
- [X] T073 [US4] Publish review contracts in specs/001-shiftbox-mvp/contracts/openapi.yaml and regenerate ui/lib/api-types.ts. Implement assignment, notes, reason, retained predecessor, history, disruption confirmation and pending stop state in ui/features/security/investigation.tsx and ui/features/security/alerts.tsx.
- [X] T074 [US4] Run SC-006–007 and recurrence, paused drafts and demotion scenarios in specs/021-add-workspace-security/quickstart.md. Record review under three minutes, unchanged historical counts, stop evidence and preserved files in specs/021-add-workspace-security/evidence.md. Complete SC-005, SC-011–013 and SC-019 with integrated source, review, notification and export flows.

## Phase 7: Polish and cross-cutting concerns

- [X] T075 [P] Write recovery tests in internal/app/security_recovery_test.go for backup during dispatch, restored stale credentials, gated replay, retained IDs and newer guest policies. Include an administrator save/reload and revocation journey in ui/tests/e2e/security-recovery.spec.ts for the SC-020 recovery fence.
- [X] T076 [P] Add release and privacy checks for public/private two-step installation, legacy images, artifact pinning, no secret leakage and no uncontrolled upgrades in tests/release/security_test.go.
- [X] T077 Fence mutable workers in internal/app/backup_checkpoint.go and gate restored queue and policy reconciliation in internal/app/security.go. Verify operator review before resuming delivery in ui/features/recovery/review.tsx and internal/backup/recovery_review.go. Show destination, pending count, credential readiness and conflicting revisions. Require current authority and audit before release. Verify ordinary restarts still deliver automatically.
- [X] T078 [P] Document coverage limitations, approved rules grammar, live rollback, review permissions, notices, OTLP handoff and troubleshooting in docs/site/configure.md and docs/site/workspaces.md.
- [X] T079 [P] Add the full deployment, resource measurement, recovery and cleanup matrix to platform/qualification/README.md, retaining the exact candidate and regional gates.
- [X] T080 Run scripts/check-openapi.sh, make check, isolated migration and integration tests and the complete signed-in browser matrix per specs/021-add-workspace-security/quickstart.md. Record actual outcomes, skipped profiles and unresolved risks in specs/021-add-workspace-security/evidence.md.
- [ ] T081 Verify the same candidate through public and private AWS activation, regional qualification, native SSH, restore and cleanup per platform/qualification/README.md. Record SC-001–020 results, build and image identities, management URL, ECS revision and cleanup in specs/021-add-workspace-security/evidence.md. Block promotion on missing evidence.

## Phase 8: Analyst metadata catalog and reviewer UI

- [X] T082 Record the approved revision, FR-011, FR-038–040, SC-021, delivery sequence and independent collection gates.
- [X] T083 [P] Test and generate the versioned field inventory from pinned Falco and Prempti sources with repeatable validation.
- [X] T084 [P] Test and implement generic Carbon evidence summary, searchable metadata and Rulesets inventory and validation views using Mantine.
- [X] T085 Test and implement trusted catalog descriptors, rule plans, historical event projection and administrator-only API contracts.
- [X] T086 Verify integration, disclosure boundaries, signed-in browser workflows, responsive layout and generated contracts.
- [X] T087 Deploy the catalog and reviewer UI to test.shiftbox.dev, verify live evidence and inventory, and clean up staging.

### Subsequent collection qualification

- [ ] T088 Negotiate typed guest capture plans and qualify constrained sensor output, storage, retry, retention, recovery and resource limits on Small.
- [ ] T089 Qualify process and OS identity, authenticated connection linkage and exact reviewed path references before enabling attribution.
- [ ] T090 Qualify managed name events independently for resolution, injection and lookup with canaries across all disclosure surfaces.

## Dependencies & Execution Order

### Phase dependencies

```text
Setup → Foundation (native gate) → US1 core T017–T034
                                      ├── US1 export T035–T044 ───┐
                                      ├── US2 → US3 ──────────────┼→ T074
                                      └── US4 T068–T073 ──────────┘
All four stories including export → Recovery, release and qualification
```

### User story dependencies

US1 owns the read model, shared UI, notices and export. T034 is a fixture-backed demonstration. T051 uses test-issued policy until T067. T067 requires T051. US2 uses the same intake. US3 consumes both adapters and supplies the real enablement workflow. US4 can be exercised with seeded US1 findings and existing stop authorization. Build export after T034 as in the [plan](plan.md). US4 may start its isolated tests from seeded findings but T074 requires T044 and T067. Finish T044 before closing US1. No production enablement using test pins.

### Within each user story

Run tasks in listed order except the independent groups below and optional export scheduling. Each group starts after preceding prerequisites. Require the intended failing assertions before implementation. No concurrent edits to shared migration numbers, app wiring, OpenAPI, generated types or evidence files. During implementation regenerate types with `sh scripts/check-openapi.sh --write` and verify with `sh scripts/check-openapi.sh`. Apply the branded Mantine and Carbon conventions in [management](contracts/management.md) and consult Mantine MCP before component selection.

### Parallel opportunities

Use separate subagents for T002–T004, T005–T006, T009–T011, T075–T076 and T078–T079. Each range is a distinct group. Wait for all members before dependent work.

## Parallel examples by story

| Story | Independent tasks ready together | Join before |
| --- | --- | --- |
| US1 | T017–T019 guest, sensor and finding tests, then T020–T022 browser and notice contracts | T023 |
| US1 export | T035–T037 API, receiver and browser failures | T038 |
| US2 | T045–T047 hook semantics, SSH and timeline tests | T048 |
| US3 | T052–T054 Git, inheritance and rollout, then T055–T056 decisions and UI | T057 |
| US4 | T068–T070 review, stop reconciliation and browser failures | T071 |

## Implementation strategy

### MVP first

Complete setup, foundation and US1 through T034. Demonstrate non-agent runtime detection, authorization, live drill-down and monitoring gaps on a disposable fixture. Keep security Off in production until real activation and qualification pass.

### Incremental delivery

Use T044 for optional delivery, T051 for seat parity, T067 for live policy adoption and T074 for review. Recheck all increments together in T080–T081. Each phase that introduces handlers must wire them in internal/app/browser_server.go or internal/app/guest_server.go with matching registration and authority checks in the same change. A failed live gate requires evidence and review before continuing dependent work.

### Parallel team strategy

Keep each numbered parallel group within the available slots. Assign one file owner per task. Review integration and record evidence serially. Never run multiple deployments against an unnamed target.

## Coverage and notes

| Requirement group | Tasks | Qualification |
| --- | --- | --- |
| Shared setup, qualification and recovery | T001–T008, T075–T081 | SC-001–020 |
| FR-001, FR-004–005, FR-009–011, FR-015, FR-022–024, FR-027–029 | T009–T034, T050, T074, T112 | SC-001, SC-004–005, SC-008, SC-011–013 |
| FR-006–008, FR-014 | T005–T008, T015, T045–T051, T063, T076, T081 | SC-002–004 and two-step installation |
| FR-002–003, FR-016–021 | T052–T067 | SC-003, SC-008–010 |
| FR-012–013, FR-025–026 | T060, T068–T074 | SC-006–007 |
| FR-030–037 | T035–T044, T075–T077 | SC-014–018 |
| FR-009–010, FR-020–021, FR-028, FR-032, FR-036 | T017, T026, T032, T035–T044, T054, T062, T067, T074–T077 | SC-019–020 |
| FR-011, FR-038–040 | T082–T090 | SC-021 and independent collection gates |

For every live action follow [qualification setup](quickstart.md#review-setup) and the [development guide](../../platform/development/README.md). Verify shiftbox-testing, account 888293065132 and us-east-2, inventory deployments first and obtain a selection if multiple are running and the target is unnamed. Use the chosen stack and management URL, reviewed change sets and isolated resources. Clean up after each run, including failed attempts. No unredacted evidence in the repository.

## Native rules · selected repository commit

- [X] T091 Import the four requested upstream YAML files unchanged into the private rules repository and verify their Git blobs.
- [X] T092 [P] Implement and test ordered native file sets per source, structural validation, immutable delivery and safe event normalization.
- [X] T093 [P] Implement and test native monitor processing in guest engines with private output and compatibility checks.
- [X] T094 [P] Implement and test the ordered multi-select pickers for recursive YAML discovery and provider choices in Security.
- [X] T095 Connect repository integrations, commit tree, validation and activation. Verify signed-in selection, authorization and persistence.
- [X] T096 Deploy and verify the ordered selections in Monitor on test.shiftbox.dev. Record actual coverage separately.
- [X] T097 [P] Refresh the review catalog for the pinned native plugin inventory and verify the new declarations.
- [X] T098 [P] Test and migrate independent file selections per commit, preserving earlier validated snapshots and credentials.
- [X] T099 [P] Build the approved private native image, verify sensor compatibility with a disposable Small and clean temporary resources.

- [X] T100 Register the corrected native AMI on test.shiftbox.dev, verify Falco and Prempti Monitor delivery from a disposable Small workspace and retain the stopped trial for review at the operator’s request.

- [X] T101 [P] Investigate the native Falco rejection and test any confirmed fix without recording raw sensor output.
- [X] T102 [P] Expand local Prempti Monitor inputs with tests and preserve legacy enforcement and the FR-011 disclosure boundary.
- [X] T103 [P] Distinguish partial native rule coverage from sensor health in the Security UI and controller with tests.
- [X] T104 Verify the changes on the retained security-021-t100 workspace on test.shiftbox.dev and return it to stopped.

- [X] T105 [P] Analyze enabled native Prempti conditions per applied policy and Claude adapter, with rule-level explanations and counts.
- [X] T106 [P] Extend the native guest hook with bounded in-memory tool options, search patterns and proposed file changes. Test privacy and legacy isolation.
- [X] T107 [P] Build and test Carbon-based Mantine coverage summary and accessible per-rule details independent of health.
- [X] T108 Wire authenticated guest capabilities into rule analysis, deploy and verify on the retained trial, then return it to stopped and remove temporary resources.
- [X] T109 Remove the duplicate Rulesets profile warning and provide searchable repository versions and paginated rule inspection before activation. Verify on test.shiftbox.dev.
- [X] T110 Add Inspect beside Version for administrator-only pre-validation browsing of the selected rule files with paginated descriptions, native priority, status and expandable rule YAML. Verify on test.shiftbox.dev.

- [X] T111 Enable native Prempti Enforce in Rulesets, policy validation and guest hooks under FR-017. Test broker failure handling and verify deny, ask, defer, partial coverage and Monitor restoration on test.shiftbox.dev using the retained workspace.

- [X] T112 Distinguish Ready from Unverified and Healthy for Prempti, including filters, workspace details and coverage gaps. Verify startup and first use on security-021-t100.
