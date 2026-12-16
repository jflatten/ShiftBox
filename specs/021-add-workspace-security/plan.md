# Implementation Plan: Workspace security monitoring and AI agent controls

**Feature branch identifier** `021-add-workspace-security` | **Date** 2026-12-14 | **Input** [Spec 021](spec.md)

## Applied Prempti rule coverage

Use the confirmed selection and the Prempti adapter version in the authenticated guest health report. Analyze the enabled conditions and their referenced macros and lists per distinct selection and adapter. Keep estimates separate from runtime health and observed matches. Show a searchable Carbon-style detail table with counts and fixed explanations. Validate a complete policy, a limited adapter, legacy rollback, mixed inputs and the retained guest with synthetic tool requests. Keep proposals inside the guest.

## Summary

Give operators a defensible answer to three questions. What did the agent request, what did the policy decide and what did the workspace actually do? Keep the answers independent. The existing controller owns policy, review, audit and export. Each compatible guest runs Falco for runtime evidence and Prempti for supported native Claude tool requests. Operators review and activate a single Git commit, with independent project overrides for mode and version. A failed rollout leaves that workspace on its previous complete policy.

**First implementation gate** — Prove neutral Monitor behavior and a live two-section policy switch in a real paired Claude Desktop session on the smallest supported AWS image. Also prove the three benign runtime detections, safe outputs, missing-hook indication and failed-switch recovery. Preserve native seat authentication, working files, agent session and ordinary workspace activity semantics. Do not ship enforcement on evidence from simulated hooks alone. See [research](research.md).

## Technical Context

| Area | Decision |
| --- | --- |
| Language and versions | Go 1.27.4, Node 26.13.x, TypeScript 5.9, Next 16.4 static export, React 19.3, Mantine 9.8 and TanStack Query 5 per repository locks |
| Dependencies | Existing Go HTTPS, database, authorization, encryption, audit and event facilities. Add Git CLI in the controller image for immutable retrieval. Pin Falco, modern eBPF and Prempti artifacts during guest qualification. Promote existing OTLP and protobuf modules to direct dependencies as needed. |
| Storage | Paired PostgreSQL and SQLite Goose migrations. Production uses the existing TLS PostgreSQL service. Installation secrets remain separate from workspace secrets. Local guest retains only validated policy snapshots, revision journal and bounded sanitized telemetry. |
| Testing | Go unit, race, contract, integration and migration tests, Jest, Playwright, native Desktop SSH and exact AWS candidate validation |
| Target | One active ECS controller, existing database service, one private Ubuntu 24.04 amd64 EC2 VM and primary Docker devcontainer per workspace. No required external collector or additional management service. |
| Project type and scope | Self-hosted web application with guest agent and static admin UI. One organization, one rules remote, one optional OTLP destination. Codex, other isolation modes, management-host monitoring and automated containment are outside the support claim. |
| Timing | Connected alerts visible within 60 seconds, interruption within two minutes, immediate rollout initiation, review under three minutes. Use a 30-second reporting interval and 90-second stale threshold. No new fleet throughput target. |
| Constraints | Entire VM untrusted. No raw prompts, commands, file contents or credentials in telemetry. Failures in optional delivery cannot block local decisions. Keep fresh activation at two operator steps. |

## Constitution Check

Checked against the [constitution](../../.specify/memory/constitution.md), [design readback](../../documentation/architecture/design-readback.md), [technology decisions](../../documentation/architecture/technology-decisions.md) and [release gates](../../documentation/architecture/validation-and-engineering-defaults.md).

| Gate | Before research | After design |
| --- | --- | --- |
| I. Simplicity | Pass. Use the existing deployment and UI. | Pass. Separate engines serve distinct required observations. One local selection avoids split activation. Existing SQL owns retries. No additional queue service. |
| II. Ownership and trust | Pass. Guests report and the controller authorizes. | Pass. Scope every message by generation. Controller owns Git, endpoint credentials, review and stop authorization. No inferred agent attribution or network enforcement. |
| III. Preservation and reconciliation | Pass. No new destructive lifecycle path. | Pass. Use existing operation journal, immutable rollback, backup fence and confirmed changes to queued data. No rebuild on policy change. |
| IV. Tests and releases | Pass. Test-first and integration evidence required. | Pass for design. Require commented failure tests before code, staffed SSH and AWS checks, same candidate bytes, restore and cleanup. Runtime evidence remains outstanding. |
| V. Visible workflows | Pass. Every administrative feature requires browser controls. | Pass. [Management contract](contracts/management.md) requires navigation, accessible states, server permissions, validation, audit and signed-in save/reload checks. |
| Deployment | Pass. Preserve CloudFormation and browser activation. | Pass. Optional standards-based outbound telemetry only. No hosted notification service, provider change, manual bootstrap or new inbound workspace port. |

## Project Structure

### Documentation (this feature)

- [Research and alternatives](research.md)
- [Data model and state transitions](data-model.md)
- [Management UI and APIs](contracts/management.md)
- [Rules and guest protocol](contracts/guest-and-rules.md)
- [OTLP contract](contracts/export.md)
- [Qualification guide](quickstart.md)

### Source Code (repository root)

| Ownership | Planned changes |
| --- | --- |
| Controller | New `internal/security/` for policy resolution, snapshots, ingestion, review, retention and export. Compose lifecycle in `internal/app/`. Reuse `internal/database/transaction.go`, `internal/cryptostore/`, `internal/audit/`, `internal/backup/` and `internal/operation/`. Keep remote calls outside transactions. |
| Interfaces | Extend `internal/auth/policy.go`, `internal/web/routes.go`, session capabilities, guest routes, notice handlers and revocable event streams. Update `specs/001-shiftbox-mvp/contracts/openapi.yaml` and regenerate `ui/lib/api-types.ts` during implementation. |
| Persistence | Add matching migrations under `migrations/postgres/` and `migrations/sqlite/`. Preserve notice receipts and application identity. |
| Guest and packaging | Extend `internal/guest/` poll negotiation, startup, SSH, devcontainer provisioning and rebuild. Package pinned dependencies with `platform/packer/`, `platform/guest/`, `platform/container/Dockerfile` and release manifests. |
| UI | Add `ui/app/security/page.tsx` and `ui/features/security/`. Extend `ui/components/app-shell.tsx`, workspace detail and notices. Reuse shared branding, theme and authenticated query conventions. |
| Evidence | Package tests, `tests/contract/`, `tests/integration/`, `ui/tests/e2e/`, operating guidance under `docs/site/` and AWS qualification records |

**Structure decision** — Keep orchestration and security data inside the existing controller, local execution inside the guest and external routing with the organization. No change to the privileged scope of the paired helper.

## Implementation sequence and exit conditions

First write a commented failing test for each behavior, including loss or revocation paths. Each slice includes its controls, authorization, validation, save/reload and evidence. The mapping below covers the full requirement set. It establishes dependencies for later task generation.

| Order | Deliverable and exit condition | Requirements |
| --- | --- | --- |
| 1 · T001–T008 | Prove the native integration gate above. Freeze the compatible artifact set and supported tool matrix. Stop on unverifiable policy handoff, credential leakage or changed permissions. | FR-004, FR-006–008, FR-014 |
| 2 · T009–T034 | Establish migrations, owner/admin separation, sanitized event intake, independent health and workspace history. Reject wrong generations and unsafe fields. Acknowledge identical retries without repeating side effects. Include the read-only dashboard, live filters and scoped notices with seeded review states. | FR-001, FR-005, FR-009–011, FR-015, FR-022–024, FR-027–029 |
| 3 · T035–T044 | Add optional OTLP settings, admission, authentication and queue transfer. Verify receiver acknowledgement and visible losses independently of internal notices. | FR-030–037 |
| 4 · T045–T051 | Integrate the native adapter and verify Monitor permission parity with the production guest and a test-issued policy. | FR-005–009 |
| 5 · T052–T067 | Ship repository review, validation, defaults and overrides with immediate durable rollout and independent per-workspace rollback. Exercise invalid sections, moved tags and stale acknowledgements. | FR-002–003, FR-016–021 |
| 6 · T068–T074 | Complete assignment, notes, resolution, recurrence and authorized stops. Recheck dashboard, filters, live updates and scoped notices with real reviews. Demonstrate revoked access and investigation continuity. | FR-012–013, FR-015, FR-022–029 |
| 7 · T075–T081 | Run all [20 outcomes](quickstart.md), upgrade, restore and signed release gates. Document compatibility and limitations. | SC-001–020 |

## Integration boundaries

T034 proves the dashboard against test-only issued policies, simulated decisions and pre-seeded review states. T044 isolates delivery against the same fixtures. Neither checkpoint grants production activation. T067 proves the actual sensors and live Git policy path. T074 repeats the investigation-dependent checks with real transitions. Fixture injection must be unavailable in release builds.

- **Intake** — Commit evidence, first-Critical notice intent and export admission together. Publish notices idempotently after commit. Replays must never create duplicate downstream work. Preserve valid first-launch runtime evidence without treating it as proof that the agent is ready.
- **Reconciliation** — Record the guest's local switch before acknowledgement. Reconcile uncertain acknowledgements without repeating a completed switch. After restore, use the existing recovery review to protect newer guest policy and prevent delivery to stale endpoints.
- **Outbound controls** — Keep Git and endpoint validation outside management transactions. Recheck current authorization and revisions on commit. Confirm destination changes against the actual pending set, including changes that preserve its count.

## Complexity Tracking

No constitutional exceptions requested. The separate Prempti process and short overlap during replacement address the plugin's source restrictions and continuous-session requirement. Treat resource measurements and protocol compatibility as release gates. If a gate fails, retain the existing deployment and bring the evidence back for review.

## Approved analyst evidence revision · 2026-12-15

Implement [FR-011 and FR-038–040](spec.md) in the sequence in the [approved design](analyst-metadata-proposal.md). The first delivery inventories the pinned Falco and Prempti releases, compiles read-only plans for validated rules and projects already collected evidence. The controller supplies trusted descriptors and per-occurrence entries on administrator detail only. Use the original deployment snapshot, mark legacy limitations and never forward an arbitrary guest map. Keep existing ingestion, retention, OTLP and owner APIs intact. Use the established Mantine theme and Carbon hierarchy. Validate the inventory, detail and rule selection through signed-in browser tests, then deploy only the controller to the test stack.

Separately qualify negotiated guest collection, identity linkage, exact target references and managed name events before claiming those observations. New evidence storage requires paired migrations, recovery tests, retention and upgrade review. No automatic rule language expansion or synthetic backfill. T081 remains deferred.

## Native rule selection

T091–T099 replace new manifest-based selections with two ordered YAML lists from one immutable Git tree. Store independent selections per commit in schema 54. Resolve repository access on the controller, authorize again after remote reads and expose only paths and indexed rules in previews. Validate the native documents in order on the guest with private alert output. Retain cached legacy rollback and mark partial hook coverage.

T111 enables Enforce on the same immutable native selection. Use the private Prempti guardrails broker with a defer default. Correlate each response with enabled rules from the same request and verify deny over ask over defer before returning a decision. Keep the hook fallback mode through restarts and rollback. Use existing typed evidence, coverage and rollout receipts without schema changes. Falco only observes. Test both scopes, guest failures, overlapping rules and Monitor parity. Verify a project override in a real Claude Desktop session on security-021-t100, restore inheritance and stop the workspace.

T112 uses the existing agentInstalled and agentReady heartbeat flags. Record the successful installation probe separately from observed interception. Expose Ready on fresh, matching revisions only and retain failure and expiry behavior.
