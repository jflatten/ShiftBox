# Qualification guide

Run these checks after implementation. Capture the build, schema version, pinned Dex version, scenario, expected and observed result. Keep credentials, tokens, authorization codes and personal identity details out of evidence.

## 1. Local and migration checks

Use the repository Go and Node versions and locked UI dependencies. Set SHIFTBOX_TEST_POSTGRES_URI for a disposable TLS database with an owned shiftbox_test schema. Run database packages serially when sharing that schema. Set SHIFTBOX_TEST_DEX_BINARY to the verified v2.46.1 executable before the tests. A skipped profile or broker test leaves the corresponding gate open.

```sh
go test -p 1 -count=1 -v ./internal/identity ./internal/auth ./internal/app ./internal/web ./internal/database ./tests/contract
go test ./cmd/shiftbox
(cd ui && npm run typecheck && npm test && npm run build)
```

Start a separate, disposable HTTPS controller serving the built assets and set SHIFTBOX_TEST_URL to its management origin for Playwright. Use a separate site for the test issuer. Confirm the named test runs and passes.

```sh
go test -v -count=1 ./cmd/shiftbox -run '^TestDexExternalRoundTrip$'
(cd ui && npm run test:e2e)
```

Use the disposable OIDC issuer to cover valid and missing claims, boolean false verification, incorrect issuer, changed subject, replay, stale/cancelled tests, two concurrent reviewers and recovery after a controller restart. Exercise the migration on SQLite and TLS PostgreSQL with a legacy active connector, existing memberships and sessions. Confirm previous users still sign in; editing legacy credentials can require a new secret. Test an already-linked local user via both methods and verify the distinct session deadlines.

## 2. Prepare a review deployment and clients

Identify running ShiftBox deployments in the testing account and select the stack and its actual management origin per the [development guide](../../platform/development/README.md). If multiple candidates exist and the target is unnamed, obtain the operator's selection before acting. Use profile `shiftbox-testing`, account `888293065132`, region `us-east-2`. Apply schema upgrades before switching controller images. Use reviewed change sets and verify the running digest.

Use a working local administrator, another local account, a member with an owned workspace, and disposable provider app registrations. Register the exact HTTPS URL shown by Settings ending in `/dex/callback`. Use a Google Workspace Web client, an Entra single-tenant Web registration, and a compatible confidential generic OIDC client. The browser must reach the management origin; Dex must reach discovery, signing keys and token endpoints. Follow the provider-specific registration and hostname guidance in [research](research.md).

## 3. Run the same browser journey for each option

1. Sign in locally and open Settings. Save provider settings and reload. Confirm the label, restrictions, callback, saved-secret indicator and untested state. A member cannot read settings or invoke their management actions.
2. Start a test with an eligible account. Verify the provider returns to /dex/callback and Dex returns to /auth/callback. Record only origins and paths. Verify the tested identity, unchanged local administrator session and unchanged People list. Repeat with cancellation and a rejected account. Change one setting after success and verify activation requires another test. Race a callback against an edit in a second browser and a newer test of the same revision. Confirm the latest attempt alone can pass. Check cross-site return followed by same-origin completion, replay and changed sessions. Change issuer or client ID and verify a new secret is required.
3. Test again and activate after fresh local verification (including TOTP when required). A different local account or cancelled prompt cannot authorize activation. In a fresh browser verify exactly the local and active provider choices. Repeat save/reload and primary actions using the keyboard.
4. Exercise the provider matrix below on test and ordinary sign-in. Approve an eligible request with an explicit role and sign in again. Confirm the expected account and grants. Compare membership counts before and after rejected sign-ins.
5. On a disposable instance, set a short session timeout, then sign in. Leave Workspaces visible and confirm that SSO starts at session expiry without a click. Confirm the provider can reuse its session, that interaction required and access denied each show the appropriate sign-in banner, and that the same user returns to Workspaces with an advanced deadline. Check a second hidden tab does not start a competing flow. Observe a fresh upstream authorization exchange at renewal using the fixture's counter or sanitized provider/browser observations. Test an unsuccessful renewal and confirm affected browser/API, IDE and preview access closes while computation continues. With a linked test user, keep a parallel local session open and verify that it stays usable through external expiry. Disable that membership and verify immediate revocation of both sessions.

| Provider | Accept | Reject or hold for review |
| --- | --- | --- |
| Real Google Workspace | Account in the configured hosted domain | Personal Gmail and a different Workspace domain are rejected |
| Real Microsoft Entra | Resource-tenant member and redeemed invited guest, including missing verified-email data | Outside account without guest admission is rejected; separately prove a different-tenant issuer cannot satisfy the configured verifier |
| Generic OIDC | Configured issuer and verified email, including absence of optional name | Unverified or missing email or different issuer rejected; a new subject with the same email stays pending |

## 4. Prove continuity and recovery

- Stage a replacement while the original serves ordinary sign-in. Test a credential rotation, restart and reload, then activate the tested revision. Confirm old external sessions, derived grants and open connections close. Verify local sessions, grants, workspace files and ownership survive.
- Request access through the replacement as a known user. In People link to the existing member and check the original workspace ID and grants. Repeat with an administrator target. Failed or cancelled local verification must leave the request pending. Successful verification permits the link. Confirm no automatic link on email match.
- Make the configured provider unavailable in the disposable environment. Restart the controller and packaged Dex with the outage still in effect. Sign in locally, review the impact and disable it with fresh local verification. Reload from a new browser. Confirm the local option works and the external option disappears. Attempt to disable or demote the last usable local administrator, including concurrent changes from two sessions.
- Record results for each acceptance criterion in [the specification](spec.md), including ECS task revision and management URL for the selected deployment. Revoke and remove temporary registrations, accounts, credentials and test resources, and restore the agreed configuration on a shared review deployment.
