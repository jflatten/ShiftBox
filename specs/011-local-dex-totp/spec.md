# Feature Specification — Authenticator apps for local sign-in

**Feature** 011-local-dex-totp · **Working branch** `codex/011-local-dex-totp` · **Created** November 29, 2026

**Status** Implemented and tested on rc6

An organization that uses ShiftBox local accounts can require a password and a six-digit code from an authenticator app. The administrator can turn this on after installation without configuring an external identity provider.

## User Scenarios & Testing

### User Story 1 — Enable protection for the organization (P1)

A local administrator opens **Local sign-in** in Settings and sees **Off**. The screen explains who will be affected, including people already signed in. The administrator scans the QR code with an authenticator app, enters a current code, and confirms activation.

**Independent test.** From a configured installation with the policy off, enable it as a local administrator and reload Settings.

**Acceptance scenarios**

1. Given a fresh installation or an upgrade introducing this feature, completing setup requires the usual two operator steps. Local sign-in works with a password until an administrator enables the policy.
2. Given activation is in progress, ordinary users continue under the saved policy. When the initiating local administrator verifies their own code and confirms, the policy reads **Required** after reload.
3. Given an administrator signed in through the external identity provider, Settings shows the policy and explains that a local administrator can change it. A member cannot change it.
4. After a confirmed change, an operator can identify the acting administrator, policy change, and outcome in the audit history. The entry omits the code and QR contents.

### User Story 2 — Enroll and return to an existing workspace (P1)

A local member who is already working when enforcement starts is asked to sign in again. Their workspace keeps running. They enter their password, scan their enrollment QR code, verify one code, and reopen their workspace. At the next sign-in, they use the same app without scanning again.

**Independent test.** With enforcement required, sign in twice as a local member who has yet to enroll.

**Acceptance scenarios**

1. Given an existing password-only local session, activation ends its management, API, IDE, and private preview access, including open connections. Reauthentication restores the user's existing permissions and access to their own workspace.
2. Given a local member or administrator who has yet to enroll, their password admits them only to required account setup and enrollment. Normal access begins after they verify their first code and complete any required temporary-password change.
3. Given a confirmed enrollment, the next local sign-in requires the password and a valid current code. A person signing in through the organization's external provider continues through that provider's sign-in policy.

### User Story 3 — Recover from a lost authenticator (P2)

An authorized administrator finds the affected local user in People, reviews the consequences, and resets their authenticator. The user can then register a replacement app and return to the same account.

**Independent test.** Reset an enrolled test member's authenticator and sign in with a replacement enrollment.

**Acceptance scenarios**

1. Given a lost device, a factor reset ends the affected user's sessions and workspace connections and invalidates the old enrollment. While enforcement is required, the user must enroll again before receiving normal access.
2. Given an ordinary password reset, the existing authenticator still works and is required at the next local sign-in while enforcement is on.
3. Given the last active local administrator has lost their device, an operator can recover that existing account through the protected recovery procedure, set a new password, and enroll a replacement app. An operator can identify the affected account and outcome of either recovery action in the audit history.

### User Story 4 — Turn protection off and enable it again (P2)

A local administrator can see exactly what switching off enforcement will do. They enter a fresh code and confirm. When the organization later re-enables the policy, enrolled users can use their original authenticator.

**Independent test.** Disable and re-enable enforcement as an enrolled local administrator. Reload Settings after each change.

**Acceptance scenarios**

1. Given enforcement is required, disabling it requires the acting local administrator's fresh code. After confirmation, **Off** restores password-only local sign-in and hides ordinary enrollment and code prompts.
2. Given the policy is off and an enrollment was retained, reactivation requires fresh verification. The next sign-in accepts a current code from the original app.

### Edge Cases

- An invalid code or canceled confirmation leaves the saved policy in effect. The screen explains how to retry.
- While enforcement is required, disabling or demoting the last active local administrator is refused, even if an external administrator remains.
- If the administrator loses their device while enforcement is off, the existing administrator-mediated reset and protected recovery options apply when reactivating.

**Joint review.** After implementation, use one local administrator, one test member, and an authenticator app on `rc6.shiftbox.dev`. Record the initial mode. In one walkthrough, enable and disable once, reloading Settings after each change. If starting Required, do the agreed downgrade first so enabling restores the original policy. While Required, enroll the member and sign in again with the same app. Use that member for the People reset if the end-to-end result is still outstanding. The stories describe required behavior. This walkthrough is the agreed minimum for the first hands-on review.

## Requirements

### Functional Requirements

- **FR-001** Local MFA defaults to **Off** and becomes available only after installation setup. Upgrades preserve a previously saved policy.
- **FR-002** Administrators can discover the current policy in Settings. Only a signed-in local administrator who verifies a fresh code for the requested change can enable or disable enforcement. Show the consequences and require confirmation before saving.
- **FR-003** While **Required**, every local member and administrator must provide a password and a six-digit authenticator-app code. First enrollment uses a QR code and is complete only after successful code entry. Existing first-login password-change requirements still apply.
- **FR-004** Activating the policy immediately ends password-only local access across management, API, IDE, and private previews. Running workspaces, ownership, and permissions survive reauthentication.
- **FR-005** External sign-in remains governed by the organization's provider. The local policy applies to local accounts regardless of role.
- **FR-006** While **Off**, users can sign in with their password and ordinary enrollment is unavailable. Retain confirmed enrollments for reactivation.
- **FR-007** Authorized administrators can reset another local user's authenticator, revoke their access, and require re-enrollment while enforcement is on. Ordinary password resets preserve enrollment.
- **FR-008** Preserve at least one active local administrator while enforcement is on. Protected operator recovery must restore access to an existing local administrator who loses their authenticator.
- **FR-009** Policy changes, factor resets, and operator recovery must record the actor, affected account or policy, and outcome. Verification codes and enrollment secrets stay private.
- **FR-010** Show the current step, validation feedback, and saved state in the browser. A user can complete the form using the keyboard and read the policy state after reloading Settings.

### Key Entities

- **Local sign-in policy** — The installation-wide choice of **Off** or **Required**.
- **Local account and authenticator enrollment** — A member or administrator and the authenticator they have confirmed for that account. An external sign-in has its own provider.
- **Access session** — The user's current access to ShiftBox and connected workspaces. Ending a session lets the workspace continue to run.
- **Audit event** — The record an operator can consult to identify who changed the policy or recovered an account.

## Success Criteria

### Measurable Outcomes

- **SC-001** One local administrator can enable enforcement after setup entirely in the browser and see **Required** after reload. Installation requires zero additional operator steps.
- **SC-002** One member can complete two consecutive local sign-ins with a single QR enrollment and return to the same workspace. Their earlier password-only session loses access when enforcement starts.
- **SC-003** Following one authenticator reset, a user can return to their existing account with a replacement enrollment. An ordinary password reset requires zero new enrollments.
- **SC-004** A local administrator can turn enforcement off and back on, verify the saved state after each change, and sign in using the original authenticator. A canceled or unverified change produces zero policy changes.

## Assumptions

- The organization uses ShiftBox's bundled Dex local identity provider. Native Dex capabilities are a product constraint. If an agreed behavior would require a Dex fork or custom identity-provider code, report the gap to the feature owner.
- Passwordless passkeys and named passkey management are deferred until Dex supports the required passwordless sign-in natively. This release covers authenticator-app TOTP.
- During implementation, write only focused, commented tests for changed behavior. Run the joint review once the feature is available. Investigate further when a concrete failure warrants it.
