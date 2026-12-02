# Feature Specification — Windows 11 Local Helper and shared pairing

**Feature** 014 · **Branch at specification** `main` · **Created** 2026-12-01 · **Status** Ready for planning

**Input** Approved Windows 11 Helper design interview, Q1–Q14. A private pilot member can install the helper directly from their controller, pair it once, and use the same workspace from PowerShell, VS Code Desktop, and Claude Desktop. Windows and macOS share one browser pairing confirmation.

## User Scenarios & Testing *(mandatory)*

### User Story 1 — Download and install the right helper (P1)

A signed-in developer opens **Install Local Helper** in the personal menu. They can identify the right download and install it under their own Windows account.

**Independent test.** Open the controller from each browser case below. On native Windows 11 x64 and ARM64, use the actual browser download and a standard account to verify publisher identity, installation, and first launch.

| Browser reports | Expected page behavior |
| --- | --- |
| Windows with known x64 or ARM64 architecture | Offer **Download for Windows 11** as the primary action for the matching installer. |
| Windows with inconclusive architecture | Offer x64 and ARM64 explicitly. Point to **Settings → System → About → System type** to distinguish them. |
| macOS | Offer **Download for macOS** with the existing disk image and Mac installation instructions. |
| Linux, mobile, or unrecognized platform | Show all available platform choices with no preselection. |

1. **Given** a detected platform, **when** the developer opens **Other downloads** by keyboard and selects another platform, **then** its download and matching instructions are available. Only an explicit download action starts a transfer.
2. **Given** a Windows pilot machine with normal security controls, **when** the developer downloads, installs, and opens the helper, **then** Windows identifies a trusted publisher for both the installer and executable. The user completes setup without elevation or a manual trust step.
3. **Given** a portable helper on first launch, **when** it asks for a controller, **then** the developer can use **Copy URL** on the download page, paste the HTTPS address, and proceed to browser pairing.

### User Story 2 — Approve pairing once on either platform (P1)

A developer can see which controller and account the local helper will use before granting access. The browser presents one decision.

**Independent test.** Start pairing from macOS and Windows, once with an active browser session and once signed out. Separately exercise cancellation and an expired or invalid request.

1. **Given** an eligible signed-in account, **when** the helper opens the browser, **then** one focused confirmation shows the controller HTTPS address, account identity, and permission to list and connect to eligible workspaces. It asks the user to approve only if they opened the helper on this computer.
2. **Given** sign-in is required, **when** the user completes local or organization sign-in, **then** the browser returns directly to the original confirmation. The user can review the account before granting access, without switching tabs or manually checking sign-in.
3. **Given** a valid request, **when** the developer chooses **Pair helper**, **then** approval returns automatically to the requesting helper. **Cancel** ends the attempt without granting access. The screen uses inline status and error feedback and has no stepper or second confirmation.

### User Story 3 — Work in the same project from Windows (P1)

A paired developer uses the same eligible workspace aliases and project files as a Mac user.

**Independent test.** Start with a paired standard account, one personal SSH alias, and an eligible workspace containing a recognizable uncommitted edit. Repeat on both Windows architectures.

1. **Given** the helper has synced, **when** the developer runs `ssh <alias>` in PowerShell and selects that alias in VS Code Desktop Remote–SSH, **then** both connections reach the intended workspace and can read the edit in its project folder.
2. **Given** the organization has enabled Claude Code, **when** the developer selects **Open in Claude Code** and confirms the SSH target in Claude Desktop, **then** Claude opens the same project in the primary devcontainer and sees the edit. Existing workspace start, access, and host-verification rules apply to each connection.
3. **Given** a valid pairing, **when** the user signs out of Windows and back in, **then** the helper starts and resumes syncing without another pairing approval. Renaming an eligible workspace preserves its alias. A workspace that becomes ineligible disappears on sync.
4. **Given** the Windows OpenSSH Client is missing, **when** the user attempts setup or connection, **then** the helper identifies the missing prerequisite and directs the user to ask a Windows administrator to install it and reopen the helper. If the installed client is too old for Claude Desktop, the message identifies the required update.

### User Story 4 — Update or fully remove a per-user installation (P1)

A developer can upgrade a working installation in place or remove it completely from their Windows account, even when disconnected.

**Independent test.** Pair and connect, record the workspace aliases, and create a working personal SSH entry. Install the newer controller download, disconnect from the controller, and uninstall through **Settings → Apps → Installed apps**.

1. **Given** a paired installation, **when** the developer runs the newer installer, **then** the saved controller, pairing, and alias names survive. A connection through the pre-upgrade alias succeeds without another approval.
2. **Given** the controller is unreachable, **when** the user uninstalls, **then** the helper stops and all installed helper-owned artifacts are removed from that account. After signing in again, the helper stays removed and the personal SSH entry still works.
3. **Given** a completed uninstall, **when** the developer reinstalls, **then** first launch asks for the controller and requires fresh browser pairing.

### Edge Cases

- An invalid or expired pairing request grants no access. The screen directs the user to reopen ShiftBox Local Helper on this computer. The same wording applies on both platforms.
- A signed-out visitor must sign in before downloading. A signed-in account lacking workspace access cannot download or approve pairing. A saved alias cannot grant access after permission is lost.
- Installing, updating, and uninstalling must preserve unrelated entries in shared SSH configuration, including entries present before the helper was installed.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001** The controller MUST offer the existing **Install Local Helper** entry to eligible signed-in users and serve each pilot download over authenticated HTTPS.
- **FR-002** The download page MUST implement the four detection outcomes in Story 1, start downloads only on request, and display instructions for the selected platform. **Other downloads** MUST be a lower-emphasis, keyboard-accessible control that expands choices in place.
- **FR-003** Both Windows architectures MUST receive a compatible installer and helper executable signed by a publisher already trusted on the pilot machine. A standard user MUST be able to install, launch, manage, update, and remove their own installation without elevation or manual certificate installation. An administrator MUST also be able to install the helper in their own profile, including when Setup runs with an elevated token.
- **FR-004** A Windows or macOS helper packaged for a specific controller MUST use its bundled HTTPS origin and proceed directly to browser pairing on first launch. The download page MUST offer the current controller HTTPS address with **Copy URL**. The portable helper MUST accept that address on first launch and remember it across restarts and updates.
- **FR-005** macOS and Windows MUST share the single confirmation in Story 2, including the direct return after required sign-in, explicit approval or cancellation, automatic return to the requesting helper, and actionable inline failure feedback.
- **FR-006** The Windows helper MUST protect pairing credentials for the current Windows user, start automatically when installation finishes and at subsequent sign-ins, and show one ShiftBox icon in the Windows notification area while running. It MUST maintain eligible SSH aliases under the existing workspace access, identity verification, and session-expiry rules and preserve personal SSH configuration.
- **FR-007** Windows MUST support PowerShell SSH, VS Code Desktop Remote–SSH, and the existing organization-enabled **Open in Claude Code** workflow. Claude Desktop MUST retain its own target confirmation and open the selected workspace's project in the primary devcontainer.
- **FR-008** If OpenSSH is missing, the helper MUST name the Windows OpenSSH Client and direct the user to a Windows administrator for installation. If Claude Desktop requires a newer client, the message MUST identify the required version.
- **FR-009** Installing a newer controller-distributed package MUST gracefully stop the existing runner, start the replacement, and preserve the saved controller, valid pairing, and existing workspace alias names.
- **FR-010** Windows Settings uninstall MUST work offline and remove the running helper, installed binaries, startup and application registrations, pairing credentials, managed aliases and SSH configuration entries, host pins, settings, and all other helper-owned local data. Reinstallation MUST require fresh pairing. Controller-side credentials follow the existing expiration rules.

### Key Entities

- **Helper download** — the signed-in user's installation package for a particular platform and, on Windows, processor architecture.
- **Pairing** — the user's approval for the helper on this computer to use an account at a particular controller.
- **Workspace alias** — a human-readable SSH name maintained for a workspace the account may access.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001** Every browser case in Story 1 produces the specified download choice. Keyboard users can reach the alternate downloads. No file downloads on page load or platform selection.
- **SC-002** On both Windows 11 architectures, a standard user completes the browser-download, install, first launch, upgrade, and offline uninstall sequence with zero elevation prompts and zero manual trust changes. Both downloaded installer and installed executable show the trusted publisher.
- **SC-003** All four combinations of operating system and initial sign-in state in Story 2 reach one explicit pairing decision. Approval completes without an extra click or tab switch. Cancellation and invalid requests grant zero pairings.
- **SC-004** All three workspace clients reach the intended project on each Windows architecture. Sign-out and sign-in resume sync, and an in-place update preserves a working alias and valid pairing. The missing-client and outdated-client checks produce the recovery guidance in Story 3.
- **SC-005** After offline uninstall on each architecture, no installed helper-owned artifacts or credentials remain, the helper stays stopped after sign-in, and a pre-existing personal SSH alias still works. Reinstall requires a new approval.

## Assumptions

- The release is a private pilot. Qualification uses the available Windows 11 ARM64 UTM instance, a separate native x64 Windows 11 test instance supplied by the user, and a Mac for shared pairing regression checks. Signing and publisher trust are release prerequisites.
- The organization supplies the Windows OpenSSH Client. VS Code Remote–SSH and Claude Desktop qualification use compatible installed clients, an eligible developer account, and the existing organization integration settings. Workspace access and Claude behavior follow the [workspace SSH specification](../006-workspace-ssh/spec.md) and the [Claude Desktop specification](../013-claude-code-desktop/spec.md).
- The download hierarchy and single pairing decision follow the project's Carbon guidance. [Button hierarchy](https://www.carbondesignsystem.com/building-blocks/core/components/button/guidelines) · [Progress indicator guidance](https://www.carbondesignsystem.com/building-blocks/core/components/progress-indicator/guidelines)
