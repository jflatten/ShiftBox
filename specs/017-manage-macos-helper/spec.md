# Feature Specification: Manage the macOS Local Helper

**Feature Branch**: `codex/017-manage-macos-helper`

**Created**: 2026-12-08

**Revised**: 2026-12-09 · Per-user Installer package and macOS-managed pairing

**Status**: Draft

**Input**: Let developers manage their ShiftBox Local Helper from the Mac menu bar, change controllers or re-pair, understand version compatibility, and update in one click. Keep the helper available throughout the signed-in user’s session.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Find the helper when signing in or returning to work (Priority: P1)

A developer signs in after rebooting their Mac. The ShiftBox icon is already in the menu bar. Later, they wake the Mac away from the office network. The icon still gives them a place to check what happened and whether they need to act.

**Why this priority** — Every management action depends on being able to find the helper, including when its connection has failed.

**Independent test** — With a previously paired installation, sign in, open the menu, and exercise crash recovery, logout/login, reboot/login, sleep/wake, and network loss/restoration.

**Acceptance scenarios**

1. **Given** the user has enabled the installed helper, **when** they sign in, including after a reboot, **then** the branded icon appears automatically. Normal startup opens no window, browser tab, or Dock icon.
2. **Given** a signed-in user, **when** the helper crashes, **then** it restarts and restores its menu. **When** the user logs out, **then** their helper stops until their next login.
3. **Given** a valid pairing, **when** the Mac wakes or connectivity returns, **then** the helper reconnects without user action. While offline, the helper retries promptly and keeps the icon and menu available.
4. **Given** a missing, expired, or revoked pairing at login or wake, **when** the helper discovers that approval is needed, **then** the icon indicates that it needs attention and the menu offers **Pair Helper…** or **Re-pair Helper…**. Choosing the action starts a macOS-managed authentication session for the selected controller.
5. **Given** a fresh portable installation with no controller URL, **when** the user chooses **Pair Helper…**, **then** they can enter a valid HTTPS controller URL and review the controller and account in the managed session, sign in if needed, and approve pairing. Canceling leaves the helper unpaired and ready to retry. A controller-specific installation offers its bundled URL on first pairing.
6. **Given** a standard user downloads the macOS installer, **when** they open the signed, notarized `.pkg` and complete Apple Installer, **then** the helper is installed in their home Applications folder without dragging an app, creating a folder, or entering administrator credentials. Installation itself never signs in or pairs.
7. **Given** an approved helper is running from the user’s home Applications folder, **when** the user installs a newer PKG, **then** Installer refreshes that helper’s login registration and starts the new build before reporting success. The user can open the new menu immediately with their existing controller and pairing. A first installation waits for the user to open the app, and disabled login items respect the user’s setting.
7. **Given** a fresh, unpaired installation, **when** the user first opens the installed helper interactively, **then** it offers **Connect** or **Later**. Connect starts the same flow as **Pair Helper…**. Later leaves pairing available in the menu. On approval the session dismisses and the helper shows **Paired** after saving the pairing. No completion tab needs closing.

### User Story 2 - Change controllers or renew a pairing (Priority: P1)

A developer moves from one controller to another, or renews browser approval for the saved controller. They can check the proposed controller and account before replacing a working setup.

**Why this priority** — A typo, canceled approval, or unexpected disconnect can cost the developer access to work already in progress.

**Independent test** — Start with a working pairing to controller A. Re-pair to A, attempt a canceled switch to B, and then complete a switch to B. Check the saved URL and eligible SSH aliases again after relaunch.

**Acceptance scenarios**

1. **Given** a saved URL, **when** the user selects **Re-pair Helper…**, **then** the helper starts a managed authentication session for that controller without asking for the URL again. Successful approval dismisses the session and returns control to the helper, which applies the approved pairing and aliases subject to the disconnect choice below. No completion tab needs closing.
2. **Given** a working pairing, **when** a proposed URL is invalid or unreachable, approval expires, or the user cancels a switch or re-pair, **then** the helper explains the outcome and the original valid pairing, URL, and aliases remain usable.
3. **Given** approval for controller B, **when** switching would end a live workspace connection to A, **then** the helper explains the consequence and offers **Switch and Disconnect** and **Keep Current Controller**. Keeping A preserves the connection. Confirming ends the affected connection and switches to B.
4. **Given** approval for B with no connection at risk, **when** approval succeeds, **then** the switch completes without another confirmation. After relaunch, only B is active for that macOS user and the helper shows B’s eligible workspace aliases. Other macOS users keep their own settings.
5. **Given** a re-pair to the same URL, **when** the browser approves a different account whose selection would end a live connection, **then** the helper explains the account change and offers the same keep-or-disconnect choice. Renewing the same account preserves connections that can continue.

### User Story 3 - Tell which component needs attention (Priority: P2)

A developer opens the menu to decide whether they can keep working, update their helper, or ask the controller operator for an update.

**Why this priority** — Different release numbers alone do not tell a user whether their workspace connection will work.

**Independent test** — Open the menu with each controller condition below. Compare the reported versions and available action to the known controller and installed helper.

| Given this condition | What the user sees in **About ShiftBox Helper** and the menu actions |
| --- | --- |
| The helper protocol is supported, even if the release numbers differ | Show **Compatible** and both release versions. If a newer compatible, verifiable helper is offered, also show **Update available**. Access continues. |
| The helper protocol is below the supported range | Show **Helper update required**. Offer **Update Helper** if a compatible, verifiable newer build is available. Otherwise explain that the controller has no suitable update. |
| The helper protocol is above the supported range | Show **Controller update required**. Identify the controller as the component to update and avoid silently downgrading the helper. |
| A reachable older controller omits compatibility information | Show **Compatibility unknown** and explain why. Continue working connections. Offer an update only if the controller advertises a verifiable, applicable release. |
| The controller is unreachable | Show **Offline** and the installed helper version. Label a cached version for this controller **last seen**. If no version is known, show it as unavailable. |

A missing or expired pairing calls for **Pair Helper…** or **Re-pair Helper…**. If a reachable controller denies access or fails to serve metadata, show the reason and leave compatibility undetermined. In these cases the About dialog still shows the installed helper version and the menu withholds the update action until the helper has a valid offer.

### User Story 4 - Update from the menu without losing work (Priority: P2)

A standard Mac user chooses **Update Helper** and continues working. The helper handles the download, verification, installation, and relaunch. The user can tell when it has finished or why it is waiting.

**Why this priority** — Users can maintain a compatible helper without handling a disk image for each update or losing a live workspace session.

**Independent test** — Update a paired helper using a writable installation. Repeat with active SSH and Claude Desktop connections, an invalid package, and an installation the user cannot write to.

**Acceptance scenarios**

1. **Given** a writable installation and a suitable release on the configured controller, **when** the user clicks **Update Helper**, **then** the helper completes the update, relaunches, and displays the new installed version. The saved URL, valid pairing, and eligible SSH aliases survive.
2. **Given** active SSH or Claude Desktop connections, **when** the user starts an update, **then** it proceeds immediately if those connections can continue. If replacement would interrupt any of them, the About dialog shows **Update pending** and explains what it is waiting for. The update finishes automatically after the last affected connection closes.
3. **Given** a failed download, digest mismatch, unexpected app identity, invalid publisher signature, or failed installation or relaunch, **when** the update fails, **then** the previous helper remains usable with its settings and the About dialog explains the failure and the menu offers **Retry Update**.
4. **Given** an existing copy in `/Applications`, **when** the user updates it, **then** it updates in place if the user can replace the app in its parent folder. If administrator approval would be needed, the helper explains why and offers a one-time move to `~/Applications`. After accepting, the user can update and sign in again with the same pairing and a single running helper.

5. **Given** an update is waiting on connections, **when** the last affected connection closes, **then** the original click completes the same authorized update. If the selected controller, pairing generation, or advertised build or digest changed, discard the pending update, explain the change, and require a fresh click for the new offer. A temporary outage can resume automatically once the same offer and authorization are verified.

### Edge Cases

- On first use, the controller may never have reported a release version. Displaying **Unavailable** avoids presenting another controller’s cached version as current.
- An existing pairing can expire while the user is considering a switch. Canceling restores the saved controller selection. If that pairing now needs approval, the menu offers re-pairing.
- A compatibility warning can exist without a downloadable remedy. Keep the warning visible and identify which component needs attention even when the update action is unavailable.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001** — When background startup is enabled for this macOS user, the helper MUST start automatically on login, recover from a crash, reconnect after wake or network restoration, and stop at logout. An explicit launch MUST explain how to enable startup when macOS requires approval or the user has disabled the item.
- **FR-002** — The running helper MUST expose a branded menu bar icon when connected, offline, or unpaired. Normal startup MUST be quiet. Opening the menu MUST show the configured URL, separately labeled connection and pairing lights, and applicable actions. **About ShiftBox Helper** MUST open a native modal containing release versions, compatibility, login status and diagnostics.
- **FR-003** — The menu MUST make controller changes and pairing discoverable and keyboard-accessible. A pairing that requires attention MUST be visible at the icon. Installation, login, wake and background retries MUST never start authentication. A user can defer first pairing and initiate it later from the menu.
- **FR-004** — Each macOS user MUST have at most one active controller. **Change Controller…** MUST validate the proposed HTTPS controller URL. **Re-pair Helper…** MUST reuse the saved URL. First pairing, re-pairing and pairing during a controller change MUST use a macOS-managed web authentication session that identifies the proposed controller and account and requires deliberate approval. Approval or cancellation MUST return control to the helper without requiring the user to close a browser tab. Closing the session before approval cancels the attempt.
- **FR-004a** — With a durable-capable controller, explicit approval MUST authorize this macOS user’s helper after browser sign-out. Renew short-lived access silently, retain pairing across login, sleep and signed upgrades, and recover from lost renewal responses. Each helper token MUST expire within seven days of issuance. A Mac missing the seven-day refresh deadline MUST pair again. Present Keychain unavailability separately from revocation. External identity reauthorization MUST resume the existing device grant. The account owner can list and revoke devices. Account disablement MUST permanently revoke every device grant and deny existing access tokens. Legacy clients continue using their session-bound credentials.
- **FR-005** — Replacement MUST preserve the previous valid setup until approval and any required disconnect confirmation succeed. Success MUST persist the approved controller and pairing and refresh the helper-managed aliases for that account. Failure or cancellation MUST leave the previous valid setup usable.
- **FR-006** — A controller or approved-account change that would close a live connection MUST require an explicit choice to disconnect or keep the current controller. Browser approval MUST suffice when the replacement would leave all live connections intact.
- **FR-007** — Compatibility MUST reflect the helper protocol and the range the controller supports. The About dialog MUST distinguish compatibility, optional update, required helper update, required controller update, unknown compatibility, and an offline controller as described in Story 3.
- **FR-008** — Missing compatibility information MUST allow existing working access to continue. The About dialog MUST identify cached controller versions as last seen while offline. The helper MUST never silently downgrade.
- **FR-009** — One user click MUST authorize download, verification, installation, and relaunch for an applicable newer release advertised by the configured controller. The normal update MUST require zero manual installer steps or additional ShiftBox approvals.
- **FR-010** — Before replacement, the helper MUST obtain the package over HTTPS from the configured controller, match its SHA-256 digest to the value advertised by that controller, verify the expected app bundle identity, and verify the Developer ID Application signature for the installed helper’s publisher team across all executable slices. Distributed installers MUST be notarized, and the successor MUST pass Gatekeeper before it takes over.
- **FR-011** — Updates MUST preserve the saved URL, valid pairing, and workspace aliases, protect active workspace connections, and complete a deferred installation automatically once the last affected connection closes.
- **FR-012** — A failed update MUST leave the previous helper usable. When the same update is still available for the current pairing, the About dialog MUST explain the failure and both the dialog and menu MUST offer **Retry Update**. Both surfaces MUST offer **Update Helper** for a new eligible update. A successful update MUST show the installed version after relaunch and clear the previous failure.
- **FR-013** — The authenticated controller download for macOS MUST provide a Developer ID Installer–signed, notarized `.pkg` containing the Developer ID Application–signed helper. A standard user MUST be able to install into their own `~/Applications` folder without administrator credentials. The installed helper owns login registration and pairing in that user’s session. Existing installations in the shared Applications folder MUST support in-place updates when writable and otherwise offer the one-time move described in Story 4.

### Key Entities

- **User’s helper pairing** — Associates one macOS user with one active controller and one browser-approved ShiftBox account. It determines which workspace aliases the helper manages.
- **Compatibility status** — Describes whether the installed helper can communicate with the configured controller. Release versions identify the two components, and the supported helper protocol range determines compatibility.
- **Helper update** — A newer release offered by the configured controller, with an expected package digest. The user can see whether the update is available, waiting for connections, complete, or failed.
- **Active workspace connection** — An SSH or Claude Desktop connection that a controller switch or helper update could interrupt.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001** — With background startup enabled, across login after reboot, logout/login, crash, sleep/wake, and network restoration, the user performs zero manual relaunches. With a valid pairing and connectivity restored, the helper resumes service without sign-in prompts.
- **SC-002** — In one menu opening, the user can identify the configured controller and read each status light. Choosing **About ShiftBox Helper** shows both versions when known and explains the action needed in each of the five conditions in Story 3. Each applicable management action can be selected using the keyboard.
- **SC-003** — Across invalid URL, unreachable controller, canceled approval, expired approval, and declined disconnect, all previously valid test pairings retain their controller and usable aliases. A successful switch persists exactly one active controller after relaunch.
- **SC-004** — A standard user completes an ordinary update in one click with zero administrator prompts or manual installer steps. After relaunch, the About dialog shows the new version and the user can open a previously accessible workspace without re-pairing.
- **SC-005** — Updating drops zero active test connections across SSH and Claude Desktop. A deferred update completes with zero additional clicks after the last affected connection closes and the same authorized offer is verifiable. A superseded offer installs zero packages with the previous click.
- **SC-006** — For every failure in Story 4, scenario 3, the user can continue using the previous helper and retry from the menu. After moving an existing installation to the user’s Applications folder, the next login starts one helper and the next ordinary update satisfies SC-004.
- **SC-007** — On a fresh per-user package install and a later re-pair, approval returns control to the helper with zero completion tabs to close. Canceling first pairing leaves the helper unpaired. Canceling re-pair preserves the previous valid selection. Reopening the helper confirms the resulting state.

## Assumptions

- This feature concerns the existing macOS developer client. It uses the existing browser-approved pairing and controller authorization for workspace access. Background availability covers the signed-in session and recovery after wake. [Existing pairing workflow](../../docs/site/workspaces.md#installing-and-pairing-the-local-helper)
- One-click updating depends on the configured controller advertising a suitable macOS release and its digest. The configured HTTPS controller is the trusted source. Builds 5 and 6 only accept ad-hoc successors. Their users install the first publisher-signed build once using the `.pkg`. Subsequent menu updates use the controller’s verified DMG.
- The standard-user workflow assumes macOS policy allows the helper to run and the user can write to their own Applications folder. A move out of a protected location requires the user’s choice.
