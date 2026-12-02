# Phase 0 research — Windows 11 Local Helper

Design decisions for [Feature 014](spec.md), 2026-12-01. The native ARM64 development VM reports Microsoft OpenSSH 9.5p2. That establishes a client prerequisite only. Product qualification is defined in [quickstart.md](quickstart.md).

## Download selection and distribution

**Decision.** Keep the existing authorized download operation and its no-query macOS behavior. Add an explicit, fixed artifact selector for Windows and macOS. Embed the three immutable artifacts in the existing private asset namespace. Use browser information only to preselect a download. On Windows, accept unambiguous architecture and bitness hints after hydration. Missing, withheld, contradictory, or 32-bit results prompt a choice. Recognize mobile before desktop, including iPad desktop mode where identifiable. Keep manual selection available and ignore late hints after the user chooses.

**Rationale.** The Go service already checks a browser session and excludes `_shiftbox` from static serving. Browser strings alone cannot establish Windows CPU architecture. Separate click-to-download links let Firefox users and people downloading for another computer choose correctly. [Current handler](../../internal/web/helper_download.go) · [Microsoft browser detection guidance](https://learn.microsoft.com/en-us/microsoft-edge/web-platform/how-to-detect-win11)

**Alternatives considered.** Server-side redirects based on User-Agent could serve the wrong binary and break saved macOS links. Public artifact URLs would bypass installation-level authorization. An artifact database adds no value for three files fixed at build time.

## Pairing and sign-in continuation

**Decision.** Reuse the existing approval and exchange. Carry a fixed helper-return intent in the existing login attempt and keep the validated request tuple in the originating browser tab. Local and organization login resume a fixed management page. Fresh authentication, local MFA, forced password change, and recovery keep their existing order. Consent remains a distinct user action. See the [browser contract](contracts/browser-and-controller.md).

**Rationale.** Local MFA already binds a return intent to a login attempt. Ordinary external login currently sends the user to the templates page. Neither flow needs a user-supplied return URL. The OAuth state, native verifier and browser session remain separate. The helper's timer starts at launch. The controller's one-use approval code has its own lifetime after consent. [Local flow](../../internal/app/local_mfa_flow.go) · [External flow](../../internal/app/external_login.go) · [Helper listener](../../cmd/shiftbox-helper/session.go) · [Controller approval](../../internal/web/helper_pairing.go)

**Alternatives considered.** Polling a second tab retains the friction the feature removes. Putting the full helper request into identity-provider redirect URLs exposes local details unnecessarily. A second approval modal repeats the same decision. [Carbon confirmation guidance](https://www.carbondesignsystem.com/building-blocks/core/components/modal/guidelines)

## Windows runtime and SSH configuration

**Decision.** Retain one Go helper with Windows and Darwin implementations at existing OS boundaries. Use Windows Credential Manager generic credentials scoped to the current user and persisted on this machine, a per-user startup registration, and native Windows file locks. Keep the runner and proxy in the same stable executable. Use a native first-run URL prompt, visible prerequisite errors, and Windows activation for browser and verified Claude Desktop launches. Reserve standard output in proxy mode for SSH data.

**Rationale.** Unix file locks, pipe polling, POSIX shell quoting, AppleScript, Keychain and login items appear across the shared entry point, SSH reconciliation, origin prompt, proxy, and Claude launch. A Windows build requires each split. The existing managed-block markers, alias history and per-workspace host pins remain the compatibility contract. Use ACL-preserving file replacement for existing personal configuration, retain unrelated bytes and detect intervening edits. [Helper source](../../cmd/shiftbox-helper/) · [Windows credentials and persistence](https://learn.microsoft.com/en-us/windows/win32/api/wincred/ns-wincred-credentialw) · [Windows file replacement](https://learn.microsoft.com/en-us/windows/win32/fileio/moving-and-replacing-files)

**Alternatives considered.** Porting to WSL changes the SSH configuration used by native editors. A machine service would add privileged installation. A second Windows implementation of discovery or pairing would duplicate the controller protocol.

## Editor compatibility

**Decision.** Qualify native Windows PowerShell SSH, VS Code Desktop Remote–SSH and direct-download Claude Desktop using the same managed alias. Preserve the existing Claude version check (2.31226.0 or later), alias and encoded Linux project-folder handoff, organization toggle, and native target confirmation. Check Windows Claude compatibility and Microsoft OpenSSH 9.4+ before requesting workspace preparation. Distinguish missing OpenSSH, an outdated client, and an incompatible Desktop edition.

**Rationale.** Claude documents a direct-download Windows edition and native Microsoft OpenSSH support for full SSH configuration. The URL for a remote SSH project is an existing product interface. A version check alone does not prove that the selected alias, proxy, host pin and folder work. The native tests must observe the same uncommitted edit in all three clients. [Existing launch](../../cmd/shiftbox-helper/claude_launch.go) · [Claude SSH configuration and prerequisites](https://code.claude.com/docs/en/desktop#use-your-ssh-configuration) · [Claude SSH link](https://code.claude.com/docs/en/desktop#open-an-ssh-session-from-a-link)

**Alternatives considered.** Claude's fallback SSH client has different ProxyCommand behavior. Bundling another SSH client would expand the agreed prerequisite. The Windows helper will direct the user to their administrator when OpenSSH is missing.

## Installer, signing and release handoff

**Decision.** Pin Inno Setup 7.1.1 as a build-only tool. Produce two portable, architecture-specific installers with a fixed per-user application identity, no privilege override, one stable program path, and a signed uninstaller. Sign the native payload first, sign the package, RFC 3161 timestamp with SHA-256, verify the expected publisher and timestamp, then hash the final bytes. Restrict signing to approved protected builds. The protected build needs the publisher's trusted signing identity and timestamp service. Their availability has not been verified in planning. T023 requires successful signing and verification on actual artifacts. Distribution is gated on trust and actual first launch on the pilot machines.

**Rationale.** Inno provides native current-user installation, upgrades, and registration in Installed apps. Runtime-owned credentials and SSH entries need explicit cleanup before the executable is removed. Preserve them on upgrade. A trusted signature identifies the publisher; Windows policy and SmartScreen reputation still require a real browser-download test. [Inno Setup](https://jrsoftware.org/inno-setup) · [Per-user installation](https://jrsoftware.org/inno-setup/documentation/topic_setup_privilegesrequired.htm) · [Signing the uninstaller](https://jrsoftware.org/inno-setup/documentation/topic_setup_signeduninstaller.htm) · [SignTool](https://learn.microsoft.com/en-us/windows/win32/seccrypto/using-signtool-to-sign-a-file) · [SmartScreen reputation](https://learn.microsoft.com/en-us/windows/apps/package-and-deploy/smartscreen-reputation)

**Alternatives considered.** A ZIP lacks the requested Windows uninstall experience. A custom installer would need its own upgrade, registration, and signed uninstall machinery. A per-user MSI could deliver the product but would also need explicit runtime cleanup and upgrade sequencing. Do not assume a particular signing vendor, purchase a certificate, or introduce account infrastructure as part of this design.

**Release consequence.** Keep official candidate artifacts bound to their immutable workflow artifact IDs, source revision and final hashes. On the private main-test path, transfer all three version-pinned objects through the existing private testing bucket. Extend the existing exact filename allowlist. The controller build and smoke tests must consume those exact bytes; stable promotion reuses the qualified image digest. [Candidate workflow](../../.github/workflows/release.yml) · [Private deployment workflow](../../.github/workflows/deploy-main-aws.yml) · [Private staging tests](../../platform/development/test_main_workflow.py)
