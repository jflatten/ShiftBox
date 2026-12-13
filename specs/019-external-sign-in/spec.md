# Feature Specification: External sign-in through Dex

**Feature** `019-external-sign-in`\
**Created** 2026-12-11\
**Status** Draft\
**Input** The agreed design for one optional external identity provider per ShiftBox deployment, alongside local sign-in.

## User Scenarios & Testing

### User Story 1 - Configure and prove a sign-in option (Priority: P1)

After installation, an administrator opens Settings, chooses Google Workspace, Microsoft Entra, or generic OpenID Connect (OIDC), and tests the configuration before making it available to users.

**Why this priority** A configuration error can prevent an entire organization from signing in.

**Independent test** Start with a local-only deployment. Save and reload a provider draft, test with an eligible account, activate it, and open the sign-in page in a fresh browser session.

**Acceptance scenarios**

1. Given a saved draft, when the administrator reloads Settings, they see the provider type, its restrictions, and its current test and activation state. Saved secret values stay concealed.
2. Given a local administrator session, when the administrator tests the draft, they complete an actual sign-in with that provider and return to the same local session. Settings identifies the tested account and whether it passed. The test creates zero membership requests, identity links, or user sessions for the tested identity in ShiftBox.
3. Given a failed test or an edit to any tested setting, when the administrator attempts activation, Settings explains what must be corrected or retested. The current sign-in options continue to work.
4. Given a successful test of the exact saved settings, when a local administrator freshly verifies their local sign-in and activates the draft, users see the provider and local sign-in side by side. Both choices persist after reload.
5. Given a member session, when the member attempts to read provider configuration or change, test, or activate a draft, ShiftBox denies access.

### User Story 2 - Request membership through the organization's provider (Priority: P1)

An external user chooses the named provider on the sign-in page. An eligible new user can request access. A returning approved user reaches their existing account.

**Why this priority** Organizations must be able to distinguish a successful provider sign-in from permission to use ShiftBox.

**Independent test** Exercise each row through the ordinary sign-in page. For an eligible new user, inspect pending access, approve the request, then sign in again.

| Active option | Eligible to request membership | Rejected before membership review |
| --- | --- | --- |
| Google | Account authenticated as belonging to the configured Workspace domain | Personal Gmail account or account from another Workspace domain |
| Microsoft | Member or invited guest signing in through the configured Entra tenant, including when contact email is absent | Sign-in issued by a different tenant |
| Administrator-named OIDC provider | Identity from the configured issuer with verified email | Different issuer, missing email, or unverified email |

**Acceptance scenarios**

1. Given an eligible new identity, when it completes normal sign-in and requests access, an administrator can review it. While pending, the requester cannot open a workspace.
2. Given an approved active member, when that same bound identity returns, the user receives the account's current ShiftBox permissions.
3. Given an ineligible identity, when it attempts sign-in, it receives a rejection and creates no pending request or account link.

### User Story 3 - Recover or replace a provider (Priority: P1)

An administrator can reach Settings with a local account during an upstream outage. They can disable the provider immediately or prepare a replacement while the existing configuration serves users.

**Why this priority** Loss of provider access must leave the organization a working recovery path.

**Independent test** Start with active local and external accounts. Exercise a credential rotation, a provider replacement, and a disable operation with the provider unreachable.

**Acceptance scenarios**

1. Given an active provider, when an administrator saves new credentials or a replacement provider, the current configuration serves sign-in until the exact replacement passes its test and the administrator confirms the switch with fresh local verification.
2. Given an unavailable provider, when a freshly verified local administrator confirms the displayed impact and disables it, the operation succeeds without contacting the provider or testing a replacement. After reload, local sign-in is available and the external choice is gone.
3. Given sessions using the displaced or disabled configuration, when the change takes effect, affected external sessions and workspace connections close. Active local accounts retain sign-in, and memberships, grants, and workspaces are preserved.
4. Given the last active local administrator, when a change would disable or remove that account or its administrator role, ShiftBox rejects the change. An external administrator cannot serve as the sole recovery account.

### User Story 4 - Review and link an incoming identity (Priority: P1)

During membership review, an administrator can admit a new member with an explicit role or link the incoming identity to a selected existing account. This lets a developer keep their workspaces through an organizational provider change.

**Why this priority** Linking determines who can assume all privileges and workspace ownership of an existing account.

**Independent test** Submit an identity sharing an existing account's email. Review it once against a member account and separately against an administrator account.

**Acceptance scenarios**

1. Given matching email addresses, when the incoming identity first signs in, it remains separate and pending. The reviewer sees the incoming identity, the selected target account, and its current role before confirming a link.
2. Given an approved link to a member, when the identity signs in again, it reaches the selected account with the same role, grants, and workspaces. The administrator's current session is sufficient to approve a member link.
3. Given a proposed link to an administrator, when fresh local administrator verification fails or is cancelled, the request stays pending. Successful verification and confirmation authorize the link. A member cannot approve either kind of link.

### Edge Cases

- Cancelling a provider test leaves the administrator signed in locally. A result for an older draft cannot authorize a newer draft, including when two administrators edit the settings.
- A Google email suffix alone cannot establish Workspace domain membership. An Entra guest's home organization does not disqualify a sign-in issued by the configured tenant.
- A returning identity is recognized by its stable binding even if its profile email changes. A new provider identity with the same email still goes through review.
- Failed or cancelled local verification leaves the active provider, identity bindings, and sessions intact.

## Requirements

### Functional Requirements

- **FR-001** — After normal installation and first-login activation, administrators may optionally configure one active external provider through the deployment's Dex. All active local accounts retain their sign-in method and existing local authentication policy.
- **FR-002** — Settings must provide administrator-only controls to save, test, activate, replace, and disable a provider. Show the provider registration callback address, required credentials, applicable domain, tenant or issuer, and the display name for generic OIDC. Reject incomplete settings and show actionable errors. Display configuration state with labeled status chips and support keyboard operation.
- **FR-003** — Enforce the provider eligibility rules in Story 2 in both test and ordinary sign-in. A successful test identifies the upstream account and applies only to the exact saved draft. Every saved edit requires a new successful test. Starting a retest suspends activation until the latest attempt for the current draft succeeds.
- **FR-004** — Test sign-in must preserve the local administrator session and leave membership and account bindings untouched. Activation and replacement require a passing test and fresh local administrator verification. Start tests from a local administrator session. Fresh verification requires the same administrator to sign in locally for the specific action, including any required MFA.
- **FR-005** — Disabling requires fresh local administrator verification and confirmation of the impact on active users. It must work during a provider outage. Preserve the last active local administrator and enforce the recovery outcomes in Story 3.
- **FR-006** — The public sign-in page must offer local sign-in and exactly one named external option when enabled. Drafts are visible only to administrators. Saving, testing, or failing to activate a draft must leave the active configuration usable.
- **FR-007** — ShiftBox owns membership, roles, and workspace access. Bind external identities by stable issuer, subject, and connector identity. Every new external identity requires membership review. An email match cannot grant membership or link accounts.
- **FR-008** — Membership reviewers must see the identity, target account, and current role before approving a link. Require explicit administrator approval for every link and fresh local administrator verification for an administrator target.
- **FR-009** — Use the management session timeout for all sign-ins. At expiry, end affected access and try a fresh noninteractive authorization through embedded Dex for the same eligible external identity. Return to the combined sign-in page with an explanation when interaction is required or access is denied. Do not display a separate renewal interval, deadline or manual renewal control. Retain immediate membership revocation and independent local sessions.

### Key Entities

- **Provider configuration** — The deployment's selected provider, credentials, eligibility settings, and sign-in label. A saved draft can coexist with one active configuration.
- **Test result** — The outcome for one exact draft and the account used to test it. It authorizes consideration for activation only.
- **Membership request and identity binding** — A pending request identifies the incoming person. An approved binding associates that external identity with one ShiftBox account.
- **Local recovery administrator** — An active administrator able to verify using local credentials even when external sign-in is unavailable.

## Success Criteria

### Measurable Outcomes

- **SC-001** — Complete save, reload, test, activate, and sign-in through the browser for all three provider choices. Every edited or untested draft is blocked from activation. Failed tests leave the current configuration usable.
- **SC-002** — Release qualification records actual sign-ins with real Google Workspace and Entra tenants covering every eligible and rejected account category in Story 2. Verify the generic OIDC flow with a configured issuer, including rejection of unverified email.
- **SC-003** — Across successful, failed, and cancelled test sign-ins, create zero membership requests or links and retain the initiating local administrator session.
- **SC-004** — During a provider outage, complete local sign-in and provider disablement in the browser. After reload, all tested active local accounts can sign in, zero affected external sessions retain access, and the original workspaces and grants are present.
- **SC-005** — Demonstrate new-member approval, linking to a member, and linking to an administrator. In all three journeys, pending users gain zero workspace access before approval. Only the administrator link requires fresh local verification at review time.
- **SC-006** — For each provider option, verify that an expired external session closes affected access until actual upstream authorization succeeds. For a linked user, verify concurrent local access survives external expiry and disabling membership immediately revokes both methods.

## Assumptions

- Operators can register an application with their chosen provider and obtain its credentials. Qualification depends on access to real Workspace and Entra tenants, an invited Entra guest, outside accounts, and a generic OIDC issuer.
- The December 12 session-lifetime decision supersedes the separate Q152 interval for this feature. The installation, local MFA and membership contracts still apply. Apple sign-in and multiple simultaneously active external providers are outside this release. [ShiftBox identity and browser security](../../documentation/architecture/identity-access-and-browser-security.md)
