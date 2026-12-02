# Implementation plan — Windows 11 Local Helper and shared pairing

**Feature** 014 · **Git branch** `main` · **Spec Kit feature** `014-windows-helper` · **Date** 2026-12-01 · [Approved specification](spec.md)

## Summary

Extend the existing Go helper to native Windows 11 x64 and ARM64. Distribute two signed per-user installers alongside the Mac disk image through the controller's authenticated download operation. On both platforms a developer reviews one account-and-controller confirmation. If login is required, the browser returns directly to that request. Use the existing workspace SSH and Claude Desktop flows for access to the same checkout. Qualify installation, upgrade and offline removal under a standard account.

## Technical context

| Area | Design |
| --- | --- |
| Languages and runtime | Repository-pinned Go 1.27.4; TypeScript 5.9, Next.js 16.4, React 19.3 and Mantine 9.8 in the existing static browser application. Keep OS integration beside the Go helper. |
| Platform dependencies | Windows Credential Manager, current-user startup registration, native file locking and file replacement, Microsoft OpenSSH, supported desktop clients. Use the existing Go Windows system-call dependency where applicable. Add pinned Inno Setup as a build-only dependency for installer lifecycle and SignTool for Authenticode. |
| Storage | Existing controller sessions/credential store; temporary per-tab pairing intent; per-user workstation credential, alias history, host pins, program and startup registration. No database, guest image or stack schema change. |
| Delivery | Linux controller image embeds one DMG and two signed EXEs under the private asset namespace. Protected Windows builds supply timestamped packages and release provenance. Existing private-test and candidate pipelines retain their different artifact boundaries. |
| Testing | Commented failing unit tests first; Go integration, UI Jest, Playwright, packaging/workflow fixtures, and native standard-account tests. Use a real ARM64 Windows 11 guest, native x64 Windows 11, and Mac. |
| Scale and performance | One active controller, three fixed downloads, one per-user runner, existing bounded sync/launch timings. Download selection makes no transfer until clicked. Thread, polling and load-test changes have no feature requirement. |
| Operational constraints | Production sign-in, CSRF, session and origin policies apply. No elevation, certificate installation by the user, machine service, or follow-up operator stack action. Real publisher trust, compatible clients and access to the three qualification hosts are prerequisites for release. |

## Constitution check

| Gate | Before research | After Phase 1 design |
| --- | --- | --- |
| I. Simplicity | Existing controller, helper and UI own the feature. | **Pass.** Share discovery, alias identity, connection authorization and pairing. Add one build-only installer tool for standard-user upgrade and removal. |
| II. Ownership and trust | Controller grants each connection. Workstation and guest have distinct authority. | **Pass.** OS detection is advisory. Use browser-only downloads, explicit CSRF-protected consent, proof-bound exchange, scoped local credentials and strict SSH host pins. Keep publisher keys outside the artifact, controller and guest. |
| III. Preserve work and reconcile | Upgrades preserve valid pairing and user-owned SSH data. | **Pass.** Retain stable program and alias identities, coordinate file changes, conditionally replace the marked block, and make offline cleanup retryable. Workspace lifecycle remains controller-owned. |
| IV. Test first | Every implementation slice begins with commented tests for approved behavior and real failures. | **Pass in design.** The qualification matrix covers both architectures, both authentication states on both OSes, all three workspace clients, protected downloads, upgrade and offline removal. Stable promotion retains the tested digest. |
| V. Visible workflows | One pairing decision; OS-aware download with keyboard-accessible alternatives. | **Pass in design.** Retain the branded Mantine shell and Carbon action hierarchy, apply state chips and inline feedback, and verify focus. Consult the project-configured Mantine MCP before selecting any additional controls during UI implementation. |
| AWS installation | Exactly two operator steps for a fresh deployment. | **Pass.** Ship the assets inside the controller image. Development staging uses existing managed release infrastructure. No deployment action is needed to create this plan. |

## Project structure

### Documentation

- [Research decisions and sources](research.md)
- [Data ownership, validation and transitions](data-model.md)
- [Download, sign-in and pairing contract](contracts/browser-and-controller.md)
- [Windows runtime, packaging and lifecycle contract](contracts/windows-lifecycle.md)
- [End-to-end qualification guide](quickstart.md)

### Source code

| Repository location | Intended work |
| --- | --- |
| `cmd/shiftbox-helper/` | Factor OS-specific pieces from main, origin, SSH config, proxy and Claude launch into build-tagged files. Port affected tests with the source. Preserve the Darwin build and legacy pairing messages. |
| `internal/web/`, `cmd/shiftbox/`, `ui/export.go` | Extend the private embedded asset lookup, browser-authorized download handler, runtime wiring and embedded tests. Cover tagged and asset-free builds. |
| `internal/app/`, `ui/lib/login-navigation.ts`, `ui/features/session/` | Carry the fixed helper return intent through local and external login, session loss and required interruptions. Regression-test ordinary login and external reauthorization. |
| `ui/app/account/helper/`, `ui/features/workspaces/`, `ui/tests/e2e/` | Implement detection, manual selection, portable setup instructions, platform-neutral confirmation and client-specific recovery copy. Preserve existing workspace actions. |
| `specs/001-shiftbox-mvp/contracts/openapi.yaml`, `ui/lib/api-types.ts` | Update the canonical download operation and regenerate types with `sh scripts/check-openapi.sh --write`. Retain approve and exchange request schemas. |
| `platform/helper/windows/` (new), `platform/helper/macos/` | Author and test Windows packaging, upgrade, cleanup and signer verification. Exercise existing portable DMG packaging on a Mac. |
| `.github/workflows/{release,deploy-main-aws}.yml`, `platform/{container,development,release}/`, `platform/terraform/main-test/` | Extend each producer and consumer to use the same-revision files, checksums and signatures, including Docker build contexts, smoke checks and the existing private S3 filename allowlist. |
| `docs/site/workspaces.md` | Update the existing user guide with downloads, pairing, supported clients, missing prerequisites, upgrade and offline uninstall. |

## Implementation sequence and verification gates

The [task list](tasks.md) governs execution. Write the smallest commented failing unit case for each changed behavior first and rerun it after the change. Combined validation and user-operated desktop acceptance belong at the end.

| Tasks | Delivery and evidence |
| --- | --- |
| T001–T002 | Establish the download schema and isolate platform operations. Preserve Mac behavior. This refactor alone does not produce a usable Windows helper. |
| T003–T015 | Implement downloads, package/signing recipes, both sides of the versioned pairing contract, and the Windows runtime. The controller and UI can use fixture artifacts while the native packages are being developed. |
| T016–T021 | Integrate upgrade and offline uninstall, protected artifact producers and consumers, and user instructions. Both installer paths use the same maintenance command contract and stable app identity. |
| T022 | Run final automated checks against the integrated code, including the targeted same-tab browser regression, workflow fixtures and native helper tests on both Windows architectures and Mac. |
| T023–T024 | Prepare the signed upgrade baseline and candidate, then guide the user through the published download, pairing, three clients, upgrade and offline uninstall. Only the user signs off on acceptance. |

## Requirement coverage

| Requirement | Implementation tasks | Final evidence |
| --- | --- | --- |
| FR-001 · Authorized downloads | T001, T003, T004, T018–T020 | SC-001, SC-002 |
| FR-002 · OS and architecture choice | T003, T004, T021 | SC-001 |
| FR-003 · Trusted per-user packages | T006, T007, T012, T016–T020, T023 | SC-002 |
| FR-004 · Controller entry and persistence | T004, T005, T017 | SC-002, SC-003 |
| FR-005 · Shared consent and login return | T008–T011 | SC-003 |
| FR-006 · User credentials, startup and authorized aliases | T002, T012–T014 | SC-004 |
| FR-007 · Three workspace clients | T013–T015 | SC-004 |
| FR-008 · OpenSSH prerequisite guidance | T005, T015, T021 | SC-004 |
| FR-009 · Upgrade continuity | T006, T016, T017, T023 | SC-002, SC-004 |
| FR-010 · Offline cleanup | T013, T016, T017 | SC-005 |

T022 collects automated evidence and T024 records the user's walkthrough against all five success criteria.

The post-design review found no constitution exceptions. Runtime qualification and publisher provisioning remain implementation and release work.
