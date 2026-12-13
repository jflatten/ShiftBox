# Tasks: External sign-in through Dex

**Feature 019** · [Specification](spec.md) · [Plan](plan.md) · [Research](research.md) · [Data model](data-model.md) · [Contracts](contracts/external-sign-in.md) · [Qualification](quickstart.md)

All four stories are P1. Paths start at the repository root. Regenerate API types with `sh scripts/check-openapi.sh --write`. Write and run each group of commented failure tests before its implementation. Confirm failures reflect missing behavior, then rerun the affected suites before moving on. Each [P] item goes to a separate subagent in the indicated group, with at most five concurrent subagents. Check off each item here immediately upon completion. A browser task includes verifying its result through the signed-in UI wherever applicable.

## Phase 1 — Setup

- [X] T001 Confirm the Go and UI versions in `go.mod` and `ui/package.json`, install locked UI dependencies if needed, and run the existing local unit and pinned-broker baseline in `specs/019-external-sign-in/quickstart.md` with SHIFTBOX_TEST_DEX_BINARY set to the v2.46.1 executable pinned in `platform/container/Dockerfile`. Confirm TestDexExternalRoundTrip actually runs.
- [X] T002 Extend the disposable issuer in `cmd/shiftbox/serve_external_test.go` to vary subject, issuer, name, email and verification claims, count upstream exchanges, and simulate cancellation and outage. Exercise the packaged Dex process through the existing browser proxy and private backchannel. Preserve existing assertions and add failing round-trip cases for the T012 fixture profiles. Keep credentials out of diagnostics.

## Phase 2 — Foundational prerequisites

### Write failing tests first

- [X] T003 [P] Cover Google domain restrictions, tenant-specific Entra discovery, OIDC claim requirements, wrong audience, invalid TLS/issuer, and the exact callback and scope choices in `internal/identity/external_connector_test.go` and `internal/identity/dex_test.go`.
- [X] T004 [P] Test schema drift and require version 51 or later on both profiles. Exercise pre-feature active and absent connectors, pending requests, local and external sessions, protected values and migration constraints on both stores in `internal/database/external_identity_migration_test.go` and `tests/contract/database_migrations_test.go`.
- [X] T005 [P] Test distinct local and external sessions for one user, helper pairing, expiration, renewal and selective revocation in `internal/auth/policy_test.go`, `internal/auth/helper_device_test.go` and `internal/auth/helper_session_test.go`. Add linked-session deadline and local-only action cases in `internal/web/session_routes_test.go`, `internal/web/proxy_routes_test.go`, `internal/app/local_mfa_policy_test.go` and `internal/app/local_mfa_revocation_test.go`.
- [X] T006 [P] Test wrong actor, wrong purpose, stale versions, missing required TOTP, password-change sessions, cancellation, expiry and proof replay in `internal/app/local_action_verification_test.go`. Cover concurrent demotion, disablement and credential resets with MFA off and an external administrator present in `internal/auth/local_admin_test.go`.

### Shared implementation

- [X] T007 Implement the three profiles in `internal/identity/external_connector.go` and `internal/identity/oidc.go`. Use native Google with one hostedDomains value and signed domain enforcement, Entra tenant-GUID v2 issuer with openid/profile, and generic exact HTTPS issuer with verified email and email as the name fallback. Extend ExternalConnectorAdmin.Create over the existing private Dex API. Keep upstream code exchange and provider-token verification inside Dex. Use S256 on OIDC exchanges, preserve upstream subject and reject unsafe verification overrides.
- [X] T008 Add paired migrations in `migrations/postgres/00051_external_identity.sql` and `migrations/sqlite/00051_external_identity.sql`. Active provider constraint “Zero or one per installation.” Draft constraint “One per installation.” Include the fields in `specs/019-external-sign-in/data-model.md`, schema checks in `internal/database/migrate.go`, protected secret reference, monotonic draft revision, concrete staged ID and result metadata. “Existing records migrate in place as generic OIDC with label Organization. Preserve issuer, IDs, bindings, sessions and interval.”
- [X] T009 Add session method, binding and authority to the paired migrations from T008 and `internal/auth/model.go`, `internal/auth/store.go` and `internal/auth/session.go`. “Backfill historical sessions from existing unambiguous mode and authorization evidence before supporting links.” Persist the actual sign-in method on local and external session creation in `internal/app/controller_login.go` and `internal/app/external_session.go`.
- [X] T010 Apply session method to authorization, MFA, helper clocks and derived authority in `internal/auth/policy.go`, `internal/auth/helper_session.go`, `internal/auth/helper_device.go` and `internal/app/local_mfa_revocation.go`. “Carry the upstream authorization time on externally authenticated sessions.” Use session method in `internal/app/local_mfa_policy.go`, `internal/app/local_mfa_flow.go`, `internal/web/session_routes.go`, `internal/web/proxy_routes.go` and `internal/web/workspace_service_open.go` for local-only controls and deadlines. Prevent a linked external session from exercising local-only powers or renewing through an unrelated identity.
- [X] T011 Implement fresh local verification in `internal/app/local_action_verification.go` using `internal/app/local_mfa_policy.go` and `internal/app/controller_login.go` as integration points. “One use. Use existing local verification lifetime and browser binding.” Bind actor, session, action, target and versions to nonce, state and PKCE. Use the existing Dex local connector and native TOTP client for verification. Require the same local administrator and current MFA, and expire interrupted attempts safely. Implement the serialized last-local-admin guard in `internal/auth/local_admin.go` and apply it in `internal/web/user_routes.go`, `internal/app/controller_password_reset.go` and `internal/app/local_mfa_reset.go` before initial activation.
- [X] T012 Run the foundation tests and pinned Dex exchange in `cmd/shiftbox/serve_external_test.go` against all supported fixture profiles. Use the disposable issuer for generic email-only display, unverified email rejection and actual upstream renewal. Test Entra missing-email normalization at the verified-claims boundary. Exercise membership creation in T027–T030 and provider endpoints in T049. Run both migration variants via `tests/contract/database_migrations_test.go`.

**Checkpoint** — Provider configuration, session identity and fresh verification are independently tested. Real provider qualification remains in Phase 7.

## Phase 3 — US1 · Configure and prove a sign-in option (P1, MVP)

**Goal** — Save, prove and activate a provider while retaining local access. Covers FR-001–004 and FR-006, SC-001 and SC-003.

**Independent test** — From a local installation, save and reload a draft, test it, invalidate the result with an edit, retest and activate. Verify the original local session, unchanged membership count and exactly two visible choices in a new browser.

### Write failing tests first

- [X] T013 [P] [US1] Test public and admin projections, permission checks, CSRF, version conflicts, write-only secrets and prevention of one-step activation via legacy PUT in `tests/contract/external_identity_api_test.go`.
- [X] T014 [P] [US1] Test secret retention across issuer/client changes, concurrent tests of one revision, stale callbacks, simultaneous edits, cancellation, direct staged-connector access, preserved local session, zero enrollment side effects and failed activation in `internal/app/external_draft_test.go` and `internal/app/external_login_test.go`.
- [X] T015 [P] [US1] Test provider-specific inputs, step progression, masked reload, actionable errors, keyboard focus, hidden drafts, failed options read and helper return in `ui/features/admin/external-sign-in.test.tsx` and `ui/app/page.test.tsx`.
- [X] T016 [P] [US1] Exercise the real Dex proxy in `cmd/shiftbox/dex_browser.go` through the browser. Cover a cross-site callback without a Strict session cookie, same-origin completion, session changes and replay. Create the save/reload, provider test, local MFA confirmation and fresh-browser sign-in scenarios in `ui/tests/e2e/external-settings.spec.ts`. Assert that members cannot open or change settings.

### Implementation

- [X] T017 [US1] Define the public options read, administrator settings GET, draft PUT, test start and completion, session method, local verification and activation POSTs in `specs/001-shiftbox-mvp/contracts/openapi.yaml` and `specs/001-shiftbox-mvp/contracts/authorization-matrix.md`. Update `internal/web/routes.go` and regenerate `ui/lib/api-types.ts`. Specify a transition error for the legacy direct PUT.
- [X] T018 [US1] Implement admin read and versioned draft save in `internal/app/external_draft.go` and `internal/app/external_configuration.go`. Validate label, provider-specific fields, positive finite interval and explicit secret retention/replacement. Require a new secret when kind, issuer or client ID changes. “A saved edit advances revision and clears prior test eligibility.” Reuse protected values and require missing legacy credentials only for replacement. “Store no secret in audit, settings JSON or browser-readable records.”
- [X] T019 [US1] Use the private Dex connector API to stage a unique connector. Reuse the existing broker authorization and signed federated identity verification in `internal/identity/oidc.go`. Isolate test attempts in `internal/app/external_login.go` and `internal/app/controller_login.go`. Route the upstream return through /dex/callback and the signed Dex return through /auth/callback. Invalidate any previous pass at test start. Check purpose, concrete connector, nonce and current authorization time on callback. Hold the result until same-origin completion checks the initiating local administrator session, current permission, revision and latest attempt. Preserve Strict session cookies. Record safe account/result feedback only. “A stale or cancelled callback cannot change a newer result.”
- [X] T020 [US1] Implement first activation in `internal/app/external_configuration.go` under installation lock. Verify active generation, current local admin, recovery access, fresh action proof and passed revision before committing and auditing. “Successful result belongs to one immutable configuration revision and concrete ID. Promote that exact ID.” Reject an existing active configuration until US3 handles replacement.
- [X] T021 [US1] Wire management routes and public read in `cmd/shiftbox/serve_runtime.go` and `internal/app/controller_login.go`. Expose only the active label or absence publicly. Restrict tests to local administrators and ordinary login to the active connector. Enforce the legacy PUT transition error.
- [X] T022 [US1] Implement Settings in `ui/features/admin/settings.tsx` and `ui/features/admin/external-sign-in.tsx`. Consult Mantine MCP, use the branded Carbon-aligned Configure → Test sign-in → Activate Stepper and labeled state chips, show exact callback, saved credentials indicator and eligibility feedback, complete the pending test from the original session, restore state and focus after redirects, and require fresh verification.
- [X] T023 [US1] Render local and named active provider actions in `ui/features/session/sign-in.tsx`. Preserve local access during failed reads and helper pairing returns for both methods. Run `ui/tests/e2e/external-settings.spec.ts` and T013–T015 through activation and reload.

## Phase 4 — US2 · Request membership through the organization's provider (P1)

**Goal** — Apply the same eligibility rules to ordinary sign-in and renewal while retaining ShiftBox membership control. Covers FR-003, FR-007 and FR-009, SC-002 and SC-006.

**Independent test** — Seed an active provider. Verify each eligible new identity reaches pending review once, rejected identities create nothing, and approval admits only the bound identity. Expire its authorization and observe an upstream exchange before access resumes.

### Write failing tests first

- [X] T024 [P] [US2] Cover first sign-in, repeated pending attempts, wrong tenant/domain, missing email, profile changes, matching emails, disabled users and expired authorization in `internal/app/external_session_test.go`. Add the renewal and offboarding assertions listed in T030 to `cmd/shiftbox/serve_external_test.go`.
- [X] T025 [P] [US2] Test approval permissions and pending-user and signed-in session responses for a guest without email in `tests/contract/users_api_test.go`. Assert explicit roles and retained local email validation. Test account rendering without email and both sign-in methods in `ui/features/account/account.test.tsx`.
- [X] T026 [P] [US2] Exercise pending, rejection, approval, returning access, sign-in renewal and visible guest names in `ui/tests/e2e/external-admission.spec.ts`.

### Implementation

- [X] T027 [US2] Update pending creation and profile handling in `internal/app/external_session.go` and `internal/auth/store.go`. “Microsoft-only creation tolerates absent contact email. Keep local email validation strict.” Store an absent address as an empty string only for the verified tenant profile. Omit it from People and session responses in `internal/web/user_routes.go` and `internal/web/session_routes.go`. Preserve one pending identity per unique issuer, subject and connector under retries.
- [X] T028 [US2] Apply provider eligibility to first sign-in, returning users and renewal in `internal/app/external_login.go` and `internal/app/external_session.go`. “An ordinary callback must match the active concrete ID at commit.” Require a fresh upstream exchange for the same binding. Reject pending or disabled access, refresh-only renewal and stale callbacks.
- [X] T029 [US2] Adapt `internal/web/user_routes.go`, `ui/features/admin/people.tsx` and `ui/features/admin/audit.tsx` for provider-aware pending accounts and explicit role approval. “Show provider and name when address is absent, including in People, review and audit.” Handle missing addresses in sorting, accessible labels, account displays and review, including `ui/app/account/page.tsx` and `ui/features/recovery/review.tsx`. Keep response schema and generated types aligned in `specs/001-shiftbox-mvp/contracts/openapi.yaml` and `ui/lib/api-types.ts`.
- [X] T030 [US2] Run T024–T026 and verify the `cmd/shiftbox/serve_external_test.go` assertions for real upstream exchanges during renewal, session replacement, loss of browser/API/IDE/preview access after expiry and immediate offboarding. Confirm that local access survives external expiry.

## Phase 5 — US3 · Recover or replace a provider (P1)

**Goal** — Keep a working local recovery path through rotation, replacement and outages. Covers FR-001 and FR-004–006, SC-001 and SC-004.

**Independent test** — With a seeded active provider and open sessions, stage a failing replacement, rotate credentials successfully, then disable during an outage. Confirm local sign-in after reload, revoked external connections and preserved workspaces.

### Write failing tests first

- [X] T031 [P] [US3] Test disable and replacement permissions, stale generation, mismatched proofs, legacy write rejection and concurrent last-admin changes in `tests/contract/external_recovery_test.go`.
- [X] T032 [P] [US3] Test controller and Dex restart with an unreachable upstream in `cmd/shiftbox/serve_external_test.go`. Simulate lost commit responses, failed connector retirement, missing restored drafts, outage disablement, old callbacks and selective session/grant revocation in `internal/app/external_configuration_test.go` and `internal/app/backup_identity_test.go`.
- [X] T033 [P] [US3] Cover active versus draft status, cancellation, keyboard confirmation, outage disablement, preserved local access and reload in `ui/tests/e2e/external-recovery.spec.ts`.

### Implementation

- [X] T034 [US3] Extend the T011 guard to replacement and disablement in `internal/app/external_configuration.go`. Exercise T031 against concurrent membership changes under the same installation lock.
- [X] T035 [US3] Add disable and replacement contracts in `specs/001-shiftbox-mvp/contracts/openapi.yaml` and `specs/001-shiftbox-mvp/contracts/authorization-matrix.md`, wire `internal/web/routes.go` and `cmd/shiftbox/serve_runtime.go`, and regenerate `ui/lib/api-types.ts`.
- [X] T036 [US3] Implement the atomic switch or offline disable in `internal/app/external_configuration.go`. Check operation-specific local proof and versions, require a passed draft only for switching, revoke affected sessions, helper authority and grants in the transaction, audit the change and close live proxy connections. “A credential rotation preserves namespace. A different authority gets a distinct binding.”
- [X] T037 [US3] Reconcile staged and retired Dex IDs after partial failure, restart or restore in `internal/app/external_configuration.go`, `internal/app/backup_identity.go` and `cmd/shiftbox/serve_runtime.go`. Reread durable references before cleanup, retry orphan retirement safely and require retesting when staged state is missing. Keep local recovery independent of upstream connectivity.
- [X] T038 [US3] Complete active/draft comparison, rotation, replacement and impact confirmation in `ui/features/admin/external-sign-in.tsx`. Show usable recovery guidance and disable during outages. Run T031–T033 and verify the displaced provider loses access while memberships, files and grants survive.

## Phase 6 — US4 · Review and link an incoming identity (P1)

**Goal** — Let an administrator transfer a reviewed identity to an existing account while protecting elevated access. Covers FR-007–009 and SC-005.

**Independent test** — Seed a matching-email pending request and an existing workspace owner. Confirm member linking preserves access. Repeat for an administrator with cancelled, failed and successful local verification, then sign in through both methods.

### Write failing tests first

- [X] T039 [P] [US4] Test explicit approval versus linking, unauthorized reviewers, changed target role, inactive accounts, conflicting reviews and administrator-proof replay in `tests/contract/external_link_test.go`.
- [X] T040 [P] [US4] Test transactional binding transfer, rollback, unique ownership, retained workspace grants and local TOTP, and both methods' session policies in `internal/auth/identity_link_test.go`.
- [X] T041 [P] [US4] Test People review details, accessible confirmation, failed proof, retained pending state and successful member and administrator links in `ui/features/admin/people.test.tsx` and `ui/tests/e2e/external-link.spec.ts`.

### Implementation

- [X] T042 [US4] Specify candidate details, pending and target versions, link confirmation, conflicts and reviewer permission in `specs/001-shiftbox-mvp/contracts/openapi.yaml` and `specs/001-shiftbox-mvp/contracts/authorization-matrix.md`. Update `internal/web/routes.go` and regenerate `ui/lib/api-types.ts`.
- [X] T043 [US4] Implement transactional linking in `internal/auth/identity_link.go` and `internal/web/user_routes.go`. Recheck reviewer, pending binding, active target and both versions. Require fresh local proof for an administrator target. “A binding belongs to one user.” Move only the pending binding, retire its placeholder safely and audit reviewer and target. “Preserve target ID, grants, roles, ownership and local password/TOTP.”
- [X] T044 [US4] Wire the link action in `cmd/shiftbox/serve_runtime.go` and permit explicitly linked local users to start external sessions in `internal/app/external_session.go`. Enforce the actual session method and bound identity on reauthorization. “Email is never a lookup key for linking.”
- [X] T045 [US4] Add explicit new-account versus existing-account review in `ui/features/admin/people.tsx` and `ui/features/admin/use-people.ts`. Show incoming provider, account details and target role, with no email-based preselection. Handle proof return and conflicts, reload persisted results and run T039–T041.

## Phase 7 — Polish and cross-cutting qualification

- [X] T046 [P] Update `docs/site/configure.md` with registration steps for each provider, redirect hostname restrictions, supported claims, local recovery, rotation, safe linking and reauthorization behavior. Verify the instructions against the delivered screens.
- [X] T047 [P] Run `scripts/check-openapi.sh` and the full local validation sequence in `specs/019-external-sign-in/quickstart.md`, including pinned Dex, both databases, UI build, keyboard navigation, secret redaction and legacy upgrades. Record actual outcomes and any skips in `specs/019-external-sign-in/validation.md`.
- [X] T048 Follow `AGENTS.md` and `platform/development/README.md` to verify shiftbox-testing account 888293065132 in us-east-2, inventory running deployments and resolve the target before live work. Verify a recovery backup, complete the approved schema upgrade before switching controller images, review the change set and verify the selected stack, URL, image digest and ECS revision in `specs/019-external-sign-in/validation.md`.
- [ ] T049 Execute the browser matrix in `specs/019-external-sign-in/quickstart.md` for draft and ordinary sign-in with real Workspace, Gmail, another Workspace domain, real Entra member, invited guest and outside tenant, plus generic OIDC. Verify rejected issuers, all SC-001–006 outcomes, recovery, linking and persistence. Verify the published image uses the packaged Dex connectors through actual browser redirects and upstream authorization evidence for all three profiles. Run the AWS functional and security gates in `platform/qualification/README.md`, including fresh setup and workspace access. Record sanitized evidence in `specs/019-external-sign-in/validation.md`. Keep unverified gates open.
- [ ] T050 Restore the selected review configuration, remove temporary registrations, credentials, accounts and test resources, then verify local sign-in and record cleanup and any remaining qualification gaps in `specs/019-external-sign-in/validation.md` following `platform/qualification/README.md`.

## Dependencies and execution order

Setup T001–T002 → foundation T003–T012 → US1 → US2 and US3 → US4 → qualification. US2 and US3 can use independent seeded deployments after US1. Run T032 after T030 because T024, T030 and T032 use the same pinned broker test file. Serialize shared route, schema, generated type and session changes in task order. US4 relies on US2 pending identities and US3 recovery protections. Finish T046–T047 before live work. Run T050 even when T049 fails or remains open. Clean up after every interrupted live run.

### Parallel examples

| Start after | Independent subagent tasks | Join before |
| --- | --- | --- |
| Setup | T003 provider tests, T004 migrations, T005 sessions, T006 verification | T007 |
| US1 foundation ready | T013 contracts, T014 callbacks, T015 components, T016 browser | T017 |
| US2 prerequisites | T024 enrollment, T025 approval contract, T026 browser | T027 |
| US1 and T030 complete | T031 recovery contract, T032 failure paths, T033 browser | T034 |
| US4 prerequisites | T039 link contract, T040 transfer, T041 People | T042 |
| All four stories | T046 operator guide and T047 local checks | T048 |

## Implementation strategy

Use US1 as the first internal demonstration on a local-only fixture. Deliver ordinary admission next, then demonstrate replacement and offline recovery before enabling identity linking. All four P1 stories and the real-provider checks are required for release. The MVP checkpoint proves configuration and activation only.
