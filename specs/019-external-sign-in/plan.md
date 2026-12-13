# Implementation plan: External sign-in through Dex

**Feature** `019-external-sign-in` · **Checkout** `main` · **Date** 2026-12-11 · [Specification](spec.md)

## Summary

Deliver one optional Google Workspace, Microsoft Entra, or generic OIDC provider alongside local sign-in. Extend the existing broker and membership paths. The administrator saves a draft, proves it with a real sign-in, then authorizes activation with a fresh local credential check. Replacement preserves the existing configuration until the tested revision commits. The last usable local administrator remains protected.

## Embedded Dex responsibilities

Reuse the Dex v2.46.1 executable packaged beside the controller, its existing process lifecycle, private mutual-TLS management channel and identity store. Keep ShiftBox as a client of that single broker. [Packaging](../../platform/container/Dockerfile) · [Startup](../../cmd/shiftbox/setup_dex.go) · [Connector administration](../../internal/identity/external_connector.go)

| Flow | Dex owns | ShiftBox owns |
| --- | --- | --- |
| Draft and activation | Store a staged connector under a unique ID through the existing connector API. | Keep the protected draft and test revision, select the exact staged ID for testing, then promote that same ID by committing the active pointer. Retire displaced IDs after reconciliation. |
| External test, login and renewal | Run the upstream redirect, code exchange and provider token validation. Use the native Google connector for hosted domains and the OIDC connector for both tenant-specific Entra and generic OIDC. Return signed federated identity and authentication time. | Start each purpose through the broker with a server-selected connector. Verify the Dex-issued token, nonce, signed connector and upstream subject, enforce the profile's admission rules and decide whether to record a test, create a pending request or issue a session. |
| Recovery and privileged actions | Verify local credentials through the existing local connector and native TOTP client when required. | Bind fresh proof to the current administrator and operation. Enforce the last-administrator guard and control membership, links, permissions and revocation. |

Keep the interactive proxy and private backchannel in [the existing Dex browser handler](../../cmd/shiftbox/dex_browser.go) and startup code. The only upstream callback is `/dex/callback`. The controller receives the broker response at `/auth/callback`. Controller discovery preflight checks configuration only. Keep upstream token handling inside Dex. Test actual broker exchanges, including restart with the upstream unavailable.

## Technical context

| Area | Decision |
| --- | --- |
| Runtime and scope | One Go 1.27.4 controller with packaged Dex v2.46.1 and its private management API. One deployment, one active upstream and at most one editable draft. |
| Provider integration | Native Dex Google connector enforces the signed Workspace domain. Tenant-specific OIDC accepts Entra members and invited guests. Generic OIDC requires verified email from the configured issuer. [Provider research](research.md) |
| Persistence | Paired PostgreSQL and SQLite migrations. Keep the tested connector, version and identity binding consistent across restart. Protect stored client secrets with existing facilities. [Data model](data-model.md) |
| Web experience | Existing static Next.js/React/TypeScript management UI, Mantine, Carbon design guidance and ShiftBox branding. Extend Settings, sign-in choices and People. |
| Platform and performance | Existing AWS deployment, static assets served by controller, existing setup and recovery procedures. Local sign-in and disabling a provider must complete without a request to the upstream. Time-bound external calls using existing timeouts. |
| Validation | Commented test-first Go cases, both database backends, Jest, Playwright, pinned-Dex round trips and real Workspace/Entra tenants. Scope and acceptance outcomes follow SC-001 through SC-006. |

## Constitution check

| Gate | Before research | After design |
| --- | --- | --- |
| Simplest approved architecture | Reuse Dex and the controller's existing external flow. | Pass. Two Dex connector types cover three presets. No new IdP service, directory sync, or infrastructure prerequisite. |
| Explicit ownership and trust | Dex authenticates; ShiftBox owns admission, linking and authorization. | Pass. Same provider rules across tests and live sessions; explicit action-bound local verification and atomic link approval. |
| Preserve work and reconcile | Protect the active configuration and account IDs. | Pass. Version checks, session provenance and reconciliation cover partial commits, rotation, restart and recovery. |
| Test first | Cover real failure paths and deploy through approved gates. | Pass at design review. Live tenant, migration and outage evidence is required for release. |
| Visible operator workflows | Deliver Settings and People with backend changes. | Pass at design review. Signed-in save/reload, validation, permissions, chips, keyboard operation and recovery have acceptance checks. |

## Project structure

| Location | Planned changes |
| --- | --- |
| `internal/identity`, `cmd/shiftbox` | Typed connector profiles, normalized verified identity, private Dex administration, callback wiring and pinned-broker fixture coverage. |
| `internal/app`, `internal/auth`, `internal/web`, `internal/proxy` | Draft lifecycle, scoped local verification, purpose-specific test callback, active-session checks, review transaction, recovery guard and connection revocation. |
| `migrations/{postgres,sqlite}`, `internal/database` | Versioned configuration and session changes, existing data migration and compatibility tests. |
| `ui/features/admin`, `ui/features/session`, `ui/lib` | Settings workflow, People review, public sign-in choices and typed contracts. Cover normal sign-in and helper pairing. |
| `specs/001-shiftbox-mvp/contracts`, `tests/contract`, `docs/site` | Maintain the existing interface and permission inventory, update generated types and operator registration/recovery instructions. |

## Implementation sequence

1. **Establish provider behavior first (FR-003, FR-009).** Write claim/connector tests and extend the pinned-broker fixture before modifying configuration builders. Verify stable subjects, Google signed domain, Entra tenant/guest and optional contact email, generic verified email with no name, and actual reauthorization exchanges. Prove compatibility of the packaged connector settings. Use the management session lifetime and test automatic SSO at expiry, including interaction-required and access-denied responses.
2. **Separate account capability from session provenance (FR-001, FR-005, FR-007–009).** Migrate existing records compatibly and test local versus external sign-in to the same account. Apply provenance to authorization, helper expiry, local MFA operations, revocation and proxy closure. Check session and proxy deadlines, service grants and local MFA controls for dual sign-in. Protect the last local administrator before first activation, including concurrent account changes.
3. **Deliver configuration as a browser workflow (FR-002–006).** Implement the [management and callback contracts](contracts/external-sign-in.md) alongside the Settings Stepper, chips, keyboard focus, actionable errors and sign-in choices. Reuse existing origin/CSRF/version checks and the local MFA verification pattern. Require a new secret for a changed provider registration. Finalize the latest test attempt from Settings under the initiating local session. Make edits invalidate test evidence. Cover unchanged active service during drafting, callback isolation, fresh local proof and outage disablement.
4. **Deliver admission and linking through People (FR-007–008).** Support absent Entra contact email in People and session responses in US2. Extend current pending-user approval in US4. Display the incoming identity and selected account with its current role. Transfer the pending binding only after explicit review, with one-use local verification for administrator targets. Confirm existing local credentials, workspace ownership, grants and administrator role survive.
5. **Qualify the whole feature.** Run the [quickstart](quickstart.md), including migration from an existing generic connector, browser save/reload, dead upstream, two simultaneous reviewers and real tenants. Record per-provider outcomes before claiming support. Clean up temporary resources.

## Delivery order

Follow the [task dependencies](tasks.md). US1 demonstrates initial activation on a local-only fixture. US2 adds admission and US3 adds replacement and disablement. Complete both before US4. Release requires all stories and the [AWS functional and security gates](../../platform/qualification/README.md).

## Design artifacts

[Provider research](research.md) · [Data model and transitions](data-model.md) · [Browser and management contracts](contracts/external-sign-in.md) · [Qualification guide](quickstart.md)
