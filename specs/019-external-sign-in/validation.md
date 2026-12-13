# External sign-in qualification

**Review build** December 11, 2026, feature 019 working tree based on `50423720909d52df86ca7b524207a8f209113980`. The controller packages Dex v2.46.1. The required ShiftBox schema is version 51. Qualification used the repository's Go 1.27.4 and Node 26.13.0 toolchains. Real-provider qualification remains open.

## Local evidence

| Check | Observed result |
| --- | --- |
| Schema 50 → 51 | Passed with SQLite and disposable PostgreSQL 17 over TLS with server identity verification. The active and absent legacy connector cases both passed. An upgraded connector retained its identifiers, label, interval, pending binding and protected value. Confirmed preserved local and external session provenance, device renewal time, rejection of duplicate drafts and invalid references, and detection of a missing draft table. |
| Management API contract | The checked-in OpenAPI document, route catalog, permission matrix and generated browser types agree. Anonymous sign-in options expose the provider label. The draft secret is write-only. Unauthorized management reads and writes were denied, and authorized legacy direct writes returned 409. |
| Dex process and upstream exchange | The Linux tests ran against Dex v2.46.1. The real broker completed external sign-in and renewal against the disposable upstream. The outage test restarted the controller and broker and verified recovery through local sign-in. |
| Public, admin and guest browser flows | Passed in Chromium against a disposable HTTPS controller with a separate-site OIDC issuer. Settings, admission, identity linking and recovery ran in that order. The browser returned through Dex, preserved the initiating local session, and persisted settings across reload. Tests exercised keyboard actions, account review, rejected administrator-link verification, session renewal and offline disablement. Local MFA was off in this browser fixture. |
| Browser application | All 331 Jest tests across 43 suites passed. TypeScript checked successfully and the production build generated 16 static pages. |
| Account and session authority | Named Entra guests with absent email passed the claims, storage, approval, account display and session projection checks. Linked local and external sessions retained distinct permissions and deadlines. Tests covered rejected unverified generic addresses, attempts to use another provider's identity, revision conflicts and concurrent last-administrator demotions. |

### Go suite and optional fixtures

The seven quickstart packages passed with a serial, uncached run on macOS. PostgreSQL used a dedicated non-superuser role, separately owned test schemas and a TLS-verified loopback connection. The helper rotation test also ran on PostgreSQL. The disposable database container and its temporary certificate directory were removed after the run.

```sh
go test -p 1 -count=1 ./internal/identity ./internal/auth ./internal/app ./internal/web ./internal/database ./tests/contract ./cmd/shiftbox
sh scripts/check-openapi.sh
```

The host omitted tests requiring a native Dex binary. The separate pinned Linux run covered the Dex process, setup/resume, bootstrap TLS delivery, local recovery on SQLite, active sign-in, upstream round trip and outage restart. The optional scoped PostgreSQL setup-role, backup-tool, replacement-restore and administrator-recovery fixtures were unavailable. The standalone Claude Code and dotfiles browser tests also skipped. Their separate infrastructure and product flows fall outside the four external-sign-in browser journeys.

### Browser fixture

The [quickstart](quickstart.md) lists the setup and expected outcomes. The local run served the built UI with a disposable controller test overlay and a separate loopback hostname for the HTTPS issuer. The fixture supplied local administrator and member accounts through the test environment. Its issuer offered test-only `PUT /fixture/profile` and `PUT /fixture/availability` controls. Run one browser file at a time against a fresh fixture using the Chromium project, starting without an active provider:

1. `external-settings.spec.ts` configures and activates the generic provider, checks cross-site cookie behavior, rejects completion from a different session and verifies save/reload.
2. `external-admission.spec.ts` submits a new identity twice, checks a single pending request, approves it, renews against the upstream and disables the member. The administrator remains signed in.
3. `external-link.spec.ts` covers explicit member and administrator linking, failed verification and return to the original account.
4. `external-recovery.spec.ts` exercises provider replacement and disablement, followed by local sign-in.

### Broader browser regression run

The additional Chromium regression run finished with **57 passed, 22 skipped and 8 failed**. The failures concerned workspace state animation, two setup keyboard workflows, maintenance/certificate progress, session timeout settings, expired-login feedback, recovery review after reload and a maintenance rollback. The broader browser gate remains open. The four external-sign-in journeys passed separately in Chromium. Firefox and WebKit were not qualified.

Replaying the eight failing cases with the UI built from the unmodified commit on the same controller reproduced seven failures. The expired-login case passed on that comparison build and twice on the updated build in isolation. The comparison isolates UI changes only. It does not establish the cause of the seven remaining failures.

The final build passed all four feature journeys again, including returning to both choices after signing out and starting a fresh local administrator session while the upstream remained offline. The Go integration checks for management and backup secret redaction, service credential isolation and Dex process arguments passed. The proxy tests observed active IDE and preview streams close at external expiry while local access continued.

## Release criteria

| Criterion | Local coverage | Remaining release evidence |
| --- | --- | --- |
| SC-001 — Configure, test and activate | Complete browser flow for generic OIDC, including secret concealment, keyboard navigation and reloading. | Google Workspace and Entra browser flows against the deployed image. |
| SC-002 — Provider eligibility | Generic OIDC claim acceptance and rejection with a real broker. The named profiles have configuration and claim tests. | Allowed Workspace user, personal Gmail and outside Workspace domain. Entra resource-tenant member, invited guest and outside tenant. |
| SC-003 — Isolate tests from membership | Checked the administrator's session, People inventory, stale or reused callback rejection, and unchanged account bindings. | Repeat against the deployed image and named providers. |
| SC-004 — Recover locally | Exercised failed verification, an unreachable provider, local sign-in, session revocation and persisted disablement. | Confirm the selected deployment retains grants, workspaces and local access after replacement and restart. |
| SC-005 — Approve or link | Covered pending access, explicit approval, member linking and administrator-target verification. | Verify production ownership, grants and persistent account linkage on the selected deployment. |
| SC-006 — Renewal and offboarding | Exercised a new upstream exchange, expiry and revocation contracts, and continued access for independent local sessions. | Verify open IDE/preview connections and membership disablement against the deployed image and named providers. |

## AWS and provider gates

### T048 deployment

After the SSO refresh, AWS STS confirmed account `888293065132` with the `shiftbox-testing` profile in `us-east-2`. The only running ShiftBox deployment was stack and ECS cluster `test` at [test.shiftbox.dev](https://test.shiftbox.dev). The other stack was the network router. The previous controller was `test-controller:25` with digest `sha256:4f1c3d0dbcff2ef29bb762405ac8c653cde9430a13529ad6d5ba44987c05208e`. The controller build used the working tree, guest compatibility `v1.0.0-rc.8` and the existing signed installer assets. The Linux runtime smoke test passed as UID/GID 10001, including Dex v2.46.1.

The controller verified an encrypted management archive on the retained installation volume before maintenance. Its SHA-256 was `2f469f2ba807492b3320df081660e7c8916f3daa75d91bbca9a5ceaa50afaee1`. The database reported schema 50, zero retained workspaces, zero active or blocked maintenance campaigns and no active external connector. The reviewed `external019-stop-9655dccb` change set paused only the controller. PostgreSQL remained running. The migration transaction rechecked the backup record and both digests, schema history and workspace gates, applied migration 51 and confirmed version 51 after commit.

The reviewed `external019-final-9655dccb` change set restored the controller count and replaced the controller task definition. The final template differed from the original only in the pinned image. Both change sets passed CloudFormation validation.

CloudFormation reached `UPDATE_COMPLETE`. The retained volume and management origin were unchanged. ECS reported one running task and no pending tasks for each service, with `test-postgres:1` unchanged. The live `test-controller:26` image and running digest matched the private ECR publication.

```text
888293065132.dkr.ecr.us-east-2.amazonaws.com/shiftbox-development@sha256:7804009208d6a20c882080c989bf6228934c82b042c8b63555a10cc9ab2aba52
```

The home page, Settings and public sign-in options returned HTTPS 200. The anonymous management request returned 401. In a signed-in administrator session, [External sign-in](https://test.shiftbox.dev/settings/?section=external) displayed all three provider choices, local sign-in availability and the callback `https://test.shiftbox.dev/dex/callback`. No draft was saved or activated during deployment.

### Operator qualification

The operator reported a successful Google Workspace test, local administrator verification and activation on test.shiftbox.dev. Initial access was denied pending approval. After local administrator approval, the Workspace account signed in successfully. Renewal advanced the deadline by five minutes, but the renewal panel stayed visible across pages.

T049 remains open for the remaining real-provider matrix, browser and upstream checks, recovery, clean installation, workspace access and AWS functional and security gates. The operator is handling T049 and T050 on the test stack.

## Cleanup

Both ECS services reached steady state with rollout status `COMPLETED`. The temporary backup, preflight and migration task definitions were retired. The template staging stack reached `DELETE_COMPLETE` after removal of both temporary templates. The management backup remains available for recovery.

T050 local cleanup is complete. The temporary Dex and controller containers, issuer, accounts, test certificates, PostgreSQL fixture, browser artifacts, comparison build and test binaries were removed. The final local recovery check passed before teardown. No live credentials or provider settings were changed. The deployment cleanup and post-restoration local login check remain open until the operator completes live provider testing.

## T049 UI follow-up on test.shiftbox.dev

The reviewed CloudFormation update changed only the controller image on stack `test`. Controller revision `test-controller:27` ran the published digest `sha256:ff3d2724afd35907a0254ce2eb272b2b89f20a872e9c0861ccb3d08ad58a1cab`. The schema and provider configuration were unchanged. Both services stabilized at one running task each. Home, Settings and sign-in options returned 200. Anonymous access to external administration returned 401.

- All 336 UI tests, type checking and the production UI build passed. Local Chrome checks used simulated session deadlines and Dex redirects to check dismissal across reloads, expiry enforcement, renewal handoff, local verification retry, cancellation destinations and normal login options.
- In a signed-in browser, Projects showed the final-minute reminder and linked to the same deadline under Personal settings → Sign-in & security. The deployed Dex theme served the updated cancellation logic. Completing real provider renewal and local proof after this update remains part of operator qualification.

## T049 automatic reauthorization

Controller `test-controller:28` on the test stack used image digest `sha256:dc49ecd311d4f9d6a58f1ef93c003d071d3cea5915c0eac2caf8b504c2aba5c6`. The Google session deadline was 23:10:27 local time. The controller accepted the automatic renewal POST at 23:10:12. Reloading Personal settings showed a new deadline of 23:15:12 without requesting manual renewal. The review tab had displayed the old deadline and subsequent renewal requests returned 403. This prompted a cross-tab session refresh correction.

The packaged Dex v2.46.1 round trip with an isolated OIDC fixture counted a fresh upstream exchange, confirmed retirement of the old session and returned to Workspaces. The controller, app, identity, auth, web and contract test packages passed. Chrome with simulated responses verified timed navigation to Dex, duplicate suppression and refreshed deadlines and CSRF tokens in two tabs. The corrected UI passed all 338 tests, type checking, the OpenAPI generation check and the production build.

A second scheduled POST succeeded at 23:14:57. One concurrent workspace read returned 401 during session rotation, followed by two successful session reads. Watch for interrupted workspace access during the remaining live tests.

The reviewed follow-up replaced only the controller image on stack `test`. Revision `test-controller:29` ran digest `sha256:af4b71f46819ad0ad1940827d25b7f56aac363da94c551eca6da4b6e52e08769`. Home, Settings and public sign-in options returned 200. Anonymous external administration returned 401. The signed-in local administrator saw the persisted 300-second interval and no external renewal prompt. The live session had switched to local sign-in, so the two-tab Google check on revision 29 remains open with T049. The deployment did not change provider configuration or the database schema.

## T049 Carbon review, December 12

The review used IBM Carbon guidance for [progress indicators](https://carbondesignsystem.com/components/progress-indicator/usage/) and [button hierarchy](https://carbondesignsystem.com/components/button/usage/). Setup shows the three stages only when configuring a provider with permission to test it. Active settings show a summary. Short actions omit the stepper. Save and test uses the exact saved revision and stops on an intervening edit. Disabling still requires fresh local proof and an explicit impact confirmation.

The production UI build, TypeScript, all 342 unit tests and seven targeted Chrome browser tests passed. Separate desktop and 375 px Chrome checks used simulated controller and broker responses for provider setup, test, local proof, activation, reload, editing, changing provider, and confirmation and reload after disablement. These checks did not modify the live registration.

The Carbon review deployed as `test-controller:30` on stack `test`. The subsequent combined sign-in update includes those changes.

## T049 combined sign-in, December 12

The site root opens the embedded Dex password page directly for signed-out users. The active provider appears below the same form. Local administrator verification retains its dedicated instructions and cancellation link. All 344 UI tests, type checking, production build, and the Go app and identity packages passed. Local Chrome tests at 375 and 1280 px used the generated Dex template and simulated signed-out responses.

CloudFormation updated only the controller task and service. Running revision `test-controller:31` matched digest `sha256:9c0eb94888a1dc431bb90613ccbf960c8d59cefa211b860bcc51e00fa6643485`. Chrome on https://test.shiftbox.dev/ showed the ShiftBox logo, email and password fields, Sign in button, and Continue with Google link to /auth/external together without a chooser. No live credentials were submitted and no provider settings were changed. Authenticated save/reload and the real provider matrix remain open for operator testing.

## T049 session lifetime and automatic SSO, December 12

The management session expiry now governs external browser, IDE and preview access. The legacy provider interval is ignored. A new external sign-in issues a signed, host-only hint for the next automatic sign-in. It grants no access and expires 24 hours after session expiry. The hint requires the issuing controller's signing key. Restarting the controller or arriving without the hint can require ordinary sign-in. Previous sessions do not receive this hint retroactively.

The pinned Dex v2.46.1 test with a disposable OIDC provider verified a fresh exchange using `prompt=none`, restoration of the management page, interaction-required and access-denied redirects, and immediate membership revocation. Go auth, app, web and contract tests passed, including same-binding checks, revocation and closure of IDE and preview streams. UI type checking, the production build, the OpenAPI generation check and 342 UI tests passed. Four Chrome checks used simulated responses for desktop and mobile sign-in and two accelerated eight-hour sessions. Both stayed quiet past the previous five-minute deadline, then showed the appropriate sign-in banner with one automatic attempt at expiry.

On stack `test`, CloudFormation updated the controller service and task definition only. Revision `test-controller:32` ran digest `sha256:f9cb5d4b72910a4d24836f7221fd2481290b12729552fdf36ffc3704d5daa1e5`. Controller and PostgreSQL reached steady state. The anonymous provider settings API returned 401. A signed-in external member at https://test.shiftbox.dev/account/ saw the provider-managed credentials message without renewal controls before and after reload. Settings required administrator access. A direct preview of the interaction-required fragment showed the banner and Continue with Google. The live Google expiry round trip and signed-in administrator checks remain open. No live provider credentials or session settings were changed. Temporary deployment staging was removed.

## T049 operator testing and deferral, December 12

On test.shiftbox.dev, the operator confirmed Google Workspace activation and successful sign-in after a local administrator approved the initially unauthorized account. The operator also confirmed a successful Microsoft Entra tenant member sign-in.

The operator deferred further testing. T049 remains open for the remaining browser matrix, including Entra guest and outside-tenant cases, generic OIDC, live session renewal, recovery, and AWS qualification. T050 remains open for restoration and cleanup. These observations establish basic sign-in only.
