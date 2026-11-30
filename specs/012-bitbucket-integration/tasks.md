# Tasks — Bitbucket Cloud integration

Use [contracts](contracts/bitbucket.md) and the [review script](quickstart.md). Each implementation task starts with commented unit tests for its changed behavior. Run only focused checks for the affected paths. Check off completed work immediately.

## Phase 1 — Setup

- [x] T001 Record the existing host assumptions, upstream requirements and deployment target in `specs/012-bitbucket-integration/research.md` and `quickstart.md`. FR-001–010.

## Phase 2 — Foundation

- [x] T002 [P] Write URL and checkout tests then extend `internal/template/store.go`, `internal/guest/repository.go` and repository identity comparisons for Bitbucket HTTPS with owner-qualified paths, preserving GitHub validation. FR-001, FR-004, FR-007.

## Phase 3 — US1 Connect the installation and developer

- [x] T003 [P] [US1] Test and implement encrypted installation configuration and per-owner consent storage, single-use browser state, conditional refresh rotation, revocation and disabled registration in `internal/identity/bitbucket*.go`; cover restart and stale callbacks. FR-002, FR-003, FR-007–009.
- [x] T004 [US1] Expose settings and personal consent operations from `internal/web/bitbucket*.go`, including permissions, CSRF, validation, status and a management-origin callback. FR-002, FR-003, FR-009.
- [x] T005 [P] [US1] Test and implement Integrations and Account controls in `ui/features/admin/integrations.tsx` and `ui/app/account/page.tsx`, with scope disclosure before consent, state chips, validation, save/reload, disable and disconnect. FR-001–003, FR-009.
- [x] T006 [US1] Register APIs, runtime and callback with `internal/web/routes.go`, `internal/app/management.go` and `specs/001-shiftbox-mvp/contracts/openapi.yaml`. Keep first login independent of Git provider setup. FR-001–003.

Independent check: save/reload the administrator setting, reject a member write, complete personal consent and reload Account.

## Phase 4 — US2 Launch and work

- [x] T007 [US2] Test and implement Bitbucket repository-read checks, error classification and exact provider scope handling in `internal/identity/bitbucket*.go`. FR-003, FR-005, FR-007.
- [x] T008 [US2] Test and enforce owner read access before provisioning in `internal/web/workspace_routes.go`, including public sources, direct API calls, repeated admission and transient failure. FR-005.
- [x] T009 [US2] Test and implement URL-selected account checks and provider-specific remediation in `ui/features/workspaces/launch-flow.tsx` and project source presentation in `ui/features/templates/`. FR-004, FR-005.
- [x] T010 [US2] Test and implement Bitbucket bootstrap credentials and a functioning checkout-local helper for ordinary IDE and terminal Git in `internal/guest/repository.go`, `internal/guest/credentials.go` and `cmd/shiftbox-agent/credentials.go`. FR-006, FR-007.
- [x] T011 [US2] Connect registered repository and owner to the correct provider on `internal/app/guest_server.go` and `internal/web/credential_routes.go`, including dual-provider and GitHub compatibility checks. FR-001, FR-005–007.

Independent check: private writer pulls and pushes without configuring Git, reader pulls, disconnected public and inaccessible private launches allocate zero VMs.

## Phase 5 — US3 Restore the same checkout

- [x] T012 [US3] Exercise ordinary Git after reconnect, transient renewal, personal disconnect and installation disable in focused `internal/identity/` and `cmd/shiftbox-agent/` tests. Preserve existing checkout and IDE access. FR-008, FR-009.

Independent check: retain an unpushed edit and push it after reconnect without recreating the workspace.

## Phase 6 — US4 Verify and reuse built images

- [x] T013 [US4] Test and implement Bitbucket ref, file metadata and immutable config reads in `internal/identity/bitbucket_origin.go`. FR-010.
- [x] T014 [US4] Test and enforce provider-aware verification on cache lookup/publication and current authorization rechecks in `internal/app/built_image_cache.go` and `internal/app/built_image_authority.go`. Fence active grants on disconnect, registration disable/replacement, and cross-provider project edits. Preserve local-build fallback. FR-007, FR-010.

Independent check: verify cache hit, denied reuse, and ordinary local build on a cache-only failure.

## Phase 7 — Integration and human checkout

- [x] T015 Update `docs/site/first-workspace.md` for Bitbucket OAuth setup, token reach, normal Git and reconnect. Run focused build and affected tests against the integrated changes. FR-001–010.
- [ ] T016 Prepare compatible controller and guest for rc6 using `platform/development/README.md`. Verify target, schema and reviewed change set, record runtime identifiers and coordinate human checkout using `specs/012-bitbucket-integration/quickstart.md`. Complete only after review and cleanup. SC-001–005.
- [x] T017 Verify that official RC guest builds use the exact reviewed main commit before starting Packer. Record how to qualify GitHub and Bitbucket with the standard Small, Medium and Large profiles on RC7 and retire the rc6 review profile.

## Dependencies and parallel execution

T001 precedes all code. The three [P] streams cover independent repository/guest, provider storage and browser controls. T004 and T007 depend on T003; T009 follows T005; T010 follows T002. T006, T008 and T011 integrate these contracts. T012 follows the working connection and helper. Origin verification T013 can proceed against the defined provider contract before T014 integrates it. The first usable end-to-end slice is US1 + US2. T015 precedes deployment and T016 is the human acceptance gate.
