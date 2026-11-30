# Implementation plan for local Dex TOTP

**Feature** `011-local-dex-totp` · **Git branch** `main` · **Date** November 29, 2026 · [Feature specification](spec.md)

## Summary

Product decisions confirmed November 29, 2026. The first release lets a ShiftBox administrator require a local password and a six-digit authenticator-app code for every local account. It uses the bundled Dex v2.46.1. Passwordless sign-in and named passkey management are deferred until upstream Dex supports primary, discoverable passkey authentication for an existing local account. The implementation must use native Dex credential handling. Report any capability gap that would require a fork or custom IdP code. [ShiftBox Dex pin](../../platform/container/Dockerfile) · [Dex WebAuthn implementation](https://github.com/dexidp/dex/blob/v2.46.1/server/mfa/webauthn.go#L200-L217)

## Technical context

Use the existing Go 1.27.4 controller, managed Dex v2.46.1 process, and static Next.js/Mantine UI. Ship matching PostgreSQL and SQLite migrations. The Go management listener serves the browser settings, OIDC callback and Dex interactive proxy. A single organization has one local policy. A separate TOTP-required OIDC client lets users prove possession before a policy change while the normal client still serves other users. Both clients belong to the same issuer. [Research decisions](research.md) · [Data model](data-model.md)

## Constitution check

| Principle | Before design | After design |
| --- | --- | --- |
| Simplicity and ownership | Use native Dex for all factors. | Dex alone enrolls and verifies. ShiftBox owns the policy, its authorization, and workspace access. |
| Preserve work | Reauthentication must preserve running workspaces. | Commit session and grant revocation before closing affected browser connections. An interrupted factor reset is retryable. |
| Test first and verify failures | Use focused, commented tests followed by joint review. | Cover policy authorization and account recovery in the relevant suites. Verify actual QR enrollment and save/reload in the completed build. |
| Visible workflows | Make administration discoverable. | Settings and People show state, steps, validation and consequences with branded, keyboard-accessible Mantine controls. |
| Installation and deployment | Keep installation at two operator steps. | Local MFA begins after setup. Use the existing AWS review deployment procedure for the implemented build. |

## Project structure

- `internal/identity/` and `cmd/shiftbox/` configure and supervise Dex, proxy interactive requests, and wire protected recovery.
- `internal/app/`, `internal/auth/`, `internal/web/`, and `internal/proxy/` own login, policy actions, session and grant revocation, and active connections.
- `migrations/{postgres,sqlite}/` stores ShiftBox policy state. The canonical management API contract is `specs/001-shiftbox-mvp/contracts/openapi.yaml`.
- `ui/features/admin/` contains Settings and People. `ui/scripts/build-login.cjs` generates the branded Dex templates.

The [interface contract](contracts/local-mfa.md) defines the proposed browser, API, and recovery behavior. The [task list](tasks.md) orders implementation. The [quickstart](quickstart.md) describes the joint review.

## User and operator contract

| Operation | Required behavior |
| --- | --- |
| Install or upgrade | Local MFA starts **Off** on first installation and on upgrade from a release without the setting. Subsequent upgrades preserve the saved setting. CloudFormation deployment and browser setup remain the two installation steps. Activation becomes available only after setup finishes. |
| Enable | A signed-in local administrator starts activation, scans the Dex QR code or uses their previously enrolled app, proves possession with a fresh code, then confirms the change. Until confirmation, the previous policy governs ordinary users. External administrators can see the policy and the local-administrator requirement. |
| Sign in while required | All local members and administrators enter their password and a code. A user without an enrollment can reach the restricted enrollment flow and must confirm their first code before gaining normal access. A new local account must also complete its existing temporary-password change. External identities continue through their configured upstream provider. |
| Enforce on existing sessions | At activation, password-only local sessions lose management, API, IDE, and private preview access, including existing connections. Reauthentication restores access under the same identity, role, and ownership. Running workspaces keep running. |
| Turn off and reactivate | A local administrator verifies a fresh code and confirms the downgrade. **Off** restores password-only local sign-in and makes ordinary MFA enrollment and verification unavailable. Dex retains enrollments. Reactivation uses the original authenticator until an authorized reset. |
| Recover | Another authorized administrator can reset a local user's lost factor. Revoke affected access, audit the reset, and require fresh enrollment before normal access while enforcement is on. An ordinary password reset preserves the factor. For a locked-out last local administrator, use the protected operator recovery command. While enforcement is on, prevent disabling or demoting the last active local administrator. |

## Implementation sequence

Use the [feature specification](spec.md) for the product contract. Write focused, commented unit tests before changing behavior. Prioritize the policy transition (including a missing or invalid administrator code) and the last-local-administrator guard. Implement the end-to-end flow before the joint browser review. Address concrete integration failures as they arise.

### 1. Integrate native TOTP with local sign-in

Use the existing authorization-code flow, PKCE, private Dex listener, and stable local user ID. Configure a local-only OIDC client with an explicit TOTP chain alongside the existing management client. Use that client for administrator proof and for local sign-in when enforcement is required. Keep the authenticator ID stable when switching the policy. This proposed integration will be exercised through the finished flow. [ShiftBox Dex configuration](../../internal/identity/dex.go) · [Dex client configuration](https://github.com/dexidp/dex/blob/v2.46.1/examples/config-dev.yaml#L172-L224)

Bind a fresh challenge to the initiating local administrator, session, intended change, and current policy. Check OIDC state, nonce, PKCE, audience, issuer, and local subject. Recheck policy before issuing a session. Allow enrollment while **Off** only for the administrator's pending activation. Keep the proof callback scoped to that operation. Expire its server-bound attempt after five minutes or when the session ends. The verified callback redirects to `/settings/?section=local-mfa&verified=1`. The marker tells Settings which step to show. Confirmation checks and consumes the proof on the server. If activation ends the administrator’s session, the next sign-in returns to `/settings/?section=local-mfa` to show the saved policy.

Enable the required native Dex features in the supervised controller after setup. Preserve external-provider reauthorization and browser cookie boundaries. Use the private administration API to delete the target’s TOTP factor and terminate their Dex sessions. People can confirm a completed reset through the existing audit history. Report an actual native capability gap to the feature owner if encountered. [Dex supervisor](../../internal/identity/supervisor.go) · [Dex administration API](https://github.com/dexidp/dex/blob/v2.46.1/api/v2/api.proto)

### 2. Deliver policy changes through the signed-in admin UI

Persist the installation policy in the ShiftBox schema. Keep TOTP secrets and verification in the Dex schema. Add **Local sign-in** to Settings with a policy state chip, eligibility information, and an action that starts native verification and returns to a confirmation naming the policy change. Use the existing authorization and audit paths. Recheck the acting user's local identity, current role, and policy when committing. Expose confirmation only when a single transaction can commit the policy, version, audit and affected session/grant revocations together. Close the matching connections after commit. A duplicate or interrupted confirmation leads the UI to read the saved policy before it offers another change. Record the acting administrator, installation, transition direction and outcome using the existing audit action or reason code. Keep codes, QR contents, and seeds out of logs and audit records. Verify save/reload in the signed-in browser. In the focused policy test, recreate the service against the same database and check the saved mode and version. [Admin settings](../../ui/features/admin/settings.tsx) · [Identity ownership](../../documentation/architecture/identity-access-and-browser-security.md)

### 3. Enforce enrollment and reauthentication at every entry point

Replace the TOTP error-page placeholder with a branded Dex template. Preserve Dex's form fields, uncached QR response, six-digit input, keyboard focus, and retry feedback. Allow only the interactive routes needed by the flow. Bind the native request ID from Dex’s password-form redirect to the initiating browser. Authorize the same request and account Dex will process on each factor interaction, including QR display. Reject ambiguous request identifiers. Strip ShiftBox credentials before forwarding and suppress the Dex SSO cookie in both directions on this path. Preserve Dex form cookies. Use Dex's native validation and replay protection and throttle repeated attempts at the exposed challenge. Dex v2.46.1 explicitly calls out the need for external rate limiting on TOTP submissions. [Login template build](../../ui/scripts/build-login.cjs) · [Browser proxy](../../cmd/shiftbox/setup_dex.go) · [Pinned Dex TOTP handler](https://github.com/dexidp/dex/blob/v2.46.1/server/mfa/totp.go#L149-L188)

Apply the saved policy when issuing or resuming a local ShiftBox session and redeeming workspace access grants. Record verified local TOTP at session issuance. Treat legacy local sessions as password-only. At activation revoke password-only local sessions and their grants, and close open proxy connections by the revoked session IDs. Require completed authentication and any required password change before granting normal access. [Local login completion](../../internal/app/controller_login.go) · [Session and grant revocation](../../internal/app/controller_password_reset.go)

### 4. Deliver reset, last-admin protection, and operator recovery

Add **Reset authenticator** to the existing user administration screen for eligible local accounts. Explain that the user will be signed out and must register again. Expose the scoped authenticator-reset permission through the session contract and check it against the target on the server. Invalidate Dex and ShiftBox sessions and workspace grants, and close active connections. Reject native enrollment interactions and callbacks while the account reset is pending. After completion, reject attempts begun at or before the recorded cutoff, including an enrollment form left open before reset. Coordinate outstanding native factor requests with deletion so they have finished before reset reports success. If a reset fails partway, keep access restricted and allow the authorized operation to resume. Keep ordinary password reset separate. Extend the protected recovery command to clear the lost factor for the existing local administrator, require a new password and fresh enrollment while enforcement is on, and retain the audit trail. [People administration](../../ui/features/admin/people.tsx) · [Password reset](../../internal/app/controller_password_reset.go) · [Operator recovery](../../internal/app/recover_admin.go)

Extend the role and membership guard so every successful demotion or disablement during enforcement leaves at least one active local administrator. Enforce this even when another administrator signs in through an external provider. Explain any refused change in the admin UI. [Current membership guard](../../internal/web/user_routes.go)

### 5. Review the completed feature together

Use the private instance at `rc6.shiftbox.dev` for the joint walkthrough in the [specification](spec.md). After implementation, match the URL to the running stack in `shiftbox-testing` (account `888293065132`, region `us-east-2`) and follow the existing digest-pinned rollout and schema compatibility procedure. [AWS development guide](../../platform/development/README.md)

Record the initial policy and follow the matching order in the quickstart. One enable and one disable demonstrate both transitions and restore the initial policy. Reuse the same member session and workspace for the enrollment, return sign-in and People reset checks. Clean up test resources and record the deployed revision and observed results. Broader release qualification belongs to the project's release process. The first review can proceed as soon as the completed feature is available.
