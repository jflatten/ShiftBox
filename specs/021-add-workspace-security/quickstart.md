# Security qualification guide

Run after implementation. Use disposable projects, empty credential fixtures, synthetic secrets and an isolated collector. Record candidate, schema, controller digest, guest version, AMI, kernel, sensor and plugin versions, browser, rule commit, time and expected versus actual results. Never archive raw agent payloads, credentials or unsanitized traces.

## Local gates

From repository root use the toolchains in [the plan](plan.md), locked dependencies, a disposable TLS PostgreSQL target with an owned shiftbox_test schema and SQLite. Set SHIFTBOX_TEST_POSTGRES_URI in the test environment. Use an isolated database per parallel runner or run serially. Set SHIFTBOX_TEST_DEX_BINARY to the verified Dex v2.46.1 executable for identity integration tests.

```sh
npm --prefix ui ci
sh scripts/check-openapi.sh
go test -p 1 -count=1 -v ./internal/security/... ./internal/guest ./internal/auth ./internal/web ./internal/app ./internal/database ./internal/backup ./tests/contract
go test -p 1 -count=1 -tags=integration ./tests/integration/...
make check
```

The security package and journeys are planned additions. Verify named tests ran, including migrations from populated previous schemas, empty installs, old notice receipts and rollback-safe defaults. Use deterministic clocks, fake authenticated guests, a disposable HTTPS Git fixture and OTLP receiver with controllable replies. Run Go race checks with independent fixtures. A skipped integration is not evidence.

Run `make build` and start the built controller separately with disposable test identities and a trusted management origin as described in the [development guide](../../platform/development/README.md). Set SHIFTBOX_TEST_URL to that origin in an isolated test environment. Review browser fixture scope before targeting a live stack.

```sh
test -n "$SHIFTBOX_TEST_URL" && npm --prefix ui run test:e2e -- security
```

Run the full browser suite against its dedicated disposable environment with `make browser`. Confirm keyboard navigation, focus, state labels, accessibility, authorization, invalid submissions, native refresh and persistence after sign-out and return.

## Review setup

1. Follow [AWS qualification](../../platform/qualification/README.md). Before live actions run the identity and inventory checks below. Require account 888293065132. If multiple deployments exist and no target was named, list candidates and wait for the selected stack. Verify its management origin and controller. Use reviewed CloudFormation changes, the approved schema path and the selected stack only.
2. Verify fresh public and private flows still require one stack then browser activation. Prepare two administrators, two owners with shared project launch permission, two projects and supported Small instances plus a legacy guest. Verify security starts Off, no export, no automatic notices. No new developer setup.
3. Use a private disposable rules repository with the [example manifest](contracts/guest-and-rules.md), two distinct valid revisions, a moved tag and a revision invalid in each section. Configure through Administration → Security. Prepare two test collectors with secured test certificates and controllable failures. Follow [management](contracts/management.md) and [export](contracts/export.md).

```sh
aws sts get-caller-identity --profile shiftbox-testing --region us-east-2
aws cloudformation describe-stacks --profile shiftbox-testing --region us-east-2 --query 'Stacks[].{Name:StackName,Status:StackStatus}'
```

## Acceptance runs

Run the full matrix on the integrated candidate. At T034 use only the runtime, access, grouping and read-only refresh checks, with pre-seeded test decisions and review states. At T044 exercise delivery with fixtures. At T067 verify the live policy changes and at T074 rerun the dashboard checks with real assignments, approvals, resolutions and recurrence. Fixture runs never qualify a release.

| Criteria | Exercise and expected evidence |
| --- | --- |
| SC-001, SC-004 | During first launch, verify the setup observation appears while agent coverage is unverified. After the hook and broker pass their checks, verify Ready and no open Prempti gap. Confirm Healthy after the first tool request. With no AI agent run a normal shell, build and tests, then benign fixtures for credential read, protected configuration change and container manager access. See all three within 60 seconds and zero high findings from routine work. Interrupt each source separately. Show gap within two minutes, preserve after recovery, require fresh proof after restart or rebuild. Record Small resource usage, drops and switch overlap. |
| SC-002, SC-003 | Compare ten paired native Claude Desktop SSH sessions Off and Monitor on an eligible seat. All original prompts remain. Run ten trials per supported decision with dummy files. Verify denies, unmatched native checks, unanswered and declined asks and approval before execution. Interrupt the broker in both modes, disable the hook and verify advertised coverage. No API key or new client installation. |
| SC-005, SC-006 | Try direct links and mutations as the other owner, stale guest and demoted reviewer. Expect zero cross-owner data. Seed unique synthetic markers in input, paths and errors. Check local journals, stored records, UI, notices, audit and receiver for zero leaks. Time an administrator identifying the action and recording a review in under three minutes. Reload assignment, notes and reason. |
| SC-007 | Cancel a stop, remove authority before confirmation, then simulate an uncertain provider reply. Check pending reconciliation, one authorized operation and preserved files across stop/start. |
| SC-008, SC-009 | Set global Enforce A, override one project to Monitor only and pin another to B only. Change global version, clear each override separately and reload. Move then delete the reviewed tag. Only the reviewed commit may activate or roll back. Reject stale writes, unsupported decisions, invalid sections and Git outages without changing active selections. |
| SC-010 | In two live sessions trigger version, mode, inheritance and rollback changes. Fail staging one section on one guest. Verify old complete pair there, new pair elsewhere, no restarts or lost sessions. Verify existing-session edit decision after acknowledgement. Reconnect an offline workspace and inject stale acknowledgement. |
| SC-011, SC-012 | Create 12 blocks and one prediction for the same rule. Expect two findings and 13 occurrences. Verify all drill-down counts including an unhealthy quiet workspace. Resolve then repeat three blocks, verify new linked finding. Pause during a draft, disconnect, reconnect and resume. Preserve filters, selection and draft with no duplicate rows. |
| SC-013 | For each source and enabled mode send ten Critical matches then resolve and recur. Two notices per administrator, none for other users. Test paused and closed dashboards, disabled notices, lower severity, direct receipt access, role loss and dismissal independence. Inject a publication failure and restart. Expect retained evidence and exactly one eventual notice. Verify enabling later never backfills a disabled transition. |
| SC-014, SC-015 | Change routing behind one receiver without editing ShiftBox. Three matching occurrences plus one exclusion per filter category yield exactly three exported records. Verify synthetic test isolation, disabled export and local continuity. |
| SC-016 | Exercise throttle, partial acceptance, permanent rejection, uncertain response and a controller restart. Within limits recover all IDs. Force count and age overflow separately. Reconcile loss counters, pending age, manual retry and local history. |
| SC-017, SC-018 | Run each auth mode with public and private trust, invalid names, untrusted issuers and bad keys. Check redaction. Queue ten per trial. Transfer sends ten unchanged IDs, discard sends zero, cancel leaves original routing, rotation retains all ten. Race new arrivals and permission loss against confirmation. Verify audit and unchanged local findings. |
| SC-019 | Drop the successful intake reply, replay the identical record and then change its contents under the same ID. Verify one occurrence, one eligible notice and one queue admission. Interrupt acknowledgement after a successful policy switch. Reconnect and verify Current with no repeated switch. |
| SC-020 | Replace one pending ID with another while confirmation is open. Expect conflict and unchanged routing. Restore an earlier checkpoint with pending exports and newer running policy. Verify no dispatch or rollout before authorized review, then reconcile and verify recorded approval. |

## Recovery and exit

Rehearse checkpoint and same-installation restore with queued deliveries. Verify restored secrets remain sealed, dispatch is gated and replay IDs stable. Revert policy to the last confirmed snapshot, disable test exports, inspect service health and remove all test resources under the selected deployment's cleanup procedure. Follow the release runbook for regional and staffed checks. Record any skipped, failed or unverified integration as an open release gate.
