# Implementation Plan: Manage the macOS Local Helper

**Feature 017** · December 8, 2026 · Git branch `main` · Spec Kit feature `017-manage-macos-helper`

**Input** — [Confirmed feature specification](spec.md)

## Summary

Make the existing helper a quiet menu bar app for the signed-in Mac user. The menu shows connection, pairing, both release versions and the action the user can take. Keep connection and account approval in the existing ShiftBox controller. Add a per-user launch agent for crash recovery, a recoverable change of controller, and one-click installation of a verified package served by the configured controller.

Apple’s guidance informs three visible choices. Put status and commands in one shallow native menu, preserve keyboard and assistive access, and keep background recovery from taking focus. A user enters a URL only when changing controllers and confirms disconnection only when a switch would interrupt work. [Designing for macOS](https://developer.apple.com/design/human-interface-guidelines/designing-for-macos.md) · [Native interaction contract](contracts/macos-menu-and-lifecycle.md)

## Technical Context

| Area | Planned approach |
| --- | --- |
| Platform and language | Existing Go 1.27.4 helper with Darwin cgo/Objective-C and macOS 13+ deployment target. AppKit owns the main GUI thread. Go owns coordination and network I/O. OpenSSH proxy invocations remain headless. |
| Dependencies | Reuse AppKit, ServiceManagement, Security, launchd, the current Go HTTP client, SSH proxy, Keychain store, disk-image tools and existing native packaging. A transient update-worker mode of the existing executable can restore a failed replacement. |
| Local state | One active origin/account per macOS user. Keep secrets in login Keychain, nonsecret selection and recovery records in the existing private helper data directory, and SSH aliases/pins in the current managed scope. |
| Controller integration | Two read-only helper-authenticated endpoints deliver build/compatibility information and a fixed DMG. Reuse the existing authorization and private asset boundary. Extend the packaging handoff to carry verified metadata. Existing PostgreSQL and SQLite schemas suffice. |
| Interaction and responsiveness | Read status from a local immutable snapshot when the menu opens. Bounded refresh and retry on login, wake and connectivity recovery. No network wait on the UI thread. An ordinary update needs one initiating click. |
| Supported scope | One active controller per signed-in Mac user. Qualify only the OS and architecture combinations declared by the package. Browser approval, Windows installers, guest protocol and AWS topology retain their existing contracts. |
| Tests and evidence | Commented Go tests first, race and fault-injection tests, real package and embedded asset checks, existing browser/Windows regression checks, and signed-in Mac acceptance with distinct notarized Developer ID builds. [Validation guide](quickstart.md) |

## Constitution Check

| Gate | Before research | After design |
| --- | --- | --- |
| I · Simplicity | Extend the native helper and controller. | Pass. One OS launch agent and existing binary modes cover UI, proxy and recovery. Each new persistent record serves either atomic selection or rollback. |
| II · Ownership and trust | Keep authorization on the controller and credentials on the Mac. | Pass. Existing browser approval and per-workspace checks apply. Both native update reads revalidate the scoped credential. The configured HTTPS controller supplies the digest. The installed helper independently pins the Developer ID publisher team and checks the successor with Gatekeeper. |
| III · Preserve work | A switch needs consent to drop connections. An update needs a working rollback copy. | Pass. Generation checks, process-lifetime leases, staged Keychain items, an atomic cutover and a readiness check address live sessions, stale work and partial failure. |
| IV · Test first | Require tests for both supported behavior and realistic failures before production changes. | Pass for planning. Each delivery slice below starts with a failing, commented test. Real Mac and qualified AWS evidence remain implementation release gates. |
| V · Visible workflows | Use the approved branded menu, focused confirmations and existing browser pairing. | Pass. AppKit supplies system menu controls. The browser retains Mantine, Carbon action hierarchy and existing status components. No new operator setting or three-step user wizard is introduced. Verify keyboard focus, VoiceOver and selection persistence. |
| Architecture and releases | Preserve the AWS product boundary and release qualification rules. | Pass. The Mac remains a client. No new stack, database migration, guest release, admin workflow or deployment step. The verified DMG and its descriptor travel with the qualified controller image. |

The project’s technology register scopes its React/Mantine components to the browser. The native status item is a macOS system integration. The existing download page needs updated Mac copy, and the browser’s **Pair helper** and **Cancel** controls retain their existing Mantine behavior. [Technology decisions](../../documentation/architecture/technology-decisions.md) · [Architecture and communication](../../documentation/architecture/architecture-and-communication.md) · [Mantine Button](https://mantine.dev/core/button/)

## Project Structure

### Documentation for this feature

| Artifact | Use |
| --- | --- |
| [Research](research.md) | Decisions, evidence and alternatives covering the HIG, lifecycle, session ownership, release identity and Keychain continuity. |
| [Data model](data-model.md) | Credential and selection ownership, state transitions, concurrency and restart recovery. |
| [Menu and lifecycle contract](contracts/macos-menu-and-lifecycle.md) | User-visible states, keyboard behavior, launch, relocation, verification and rollback. |
| [Controller update contract](contracts/controller-update.md) | Requests, authorization, response example, compatibility rules, producer handoff and failure semantics. |
| [Quickstart](quickstart.md) | Commands, test fixtures and end-to-end acceptance for FR-001 through FR-013. |

### Source changes by delivery slice

Implement in this order after the specification workflow is complete. The [task checklist](tasks.md) assigns the implementation and acceptance work for each slice.

| Slice | Test first | Implementation entry points and exit condition |
| --- | --- | --- |
| 1. Quiet per-user lifecycle and menu (FR-001–003) | Test unconfigured, expired, offline, login, wake, and duplicate-run states. Test both DMGs for Finder installation guidance, their agent plist, and normal exit. Exercise first open from the image, a duplicate installation, and a Finder-installed copy after ejecting the image. Exercise first pairing from a portable DMG with no saved URL and a controller-specific DMG with a bundled URL. | Extend `cmd/shiftbox-helper/main.go`, the Darwin native bridge and Darwin-specific tray/startup code. Split the current generic non-Windows tray hook. Update `platform/helper/macos/`, the Mac download instructions in `ui/app/account/helper/helper-download.tsx`, and `docs/site/workspaces.md`. Deliver URL entry for first pairing in this slice. Expose approval-required or disabled startup on explicit launch. Qualify startup from the installed copy, keyboard operation and crash recovery. |
| 2. Recoverable pairing and session ownership (FR-003–006) | Exercise same-origin re-pair, stale browser/discovery results, failures before and after commit, existing portable and bundled origins, and two independent proxy processes racing a switch. | Split candidate discovery from alias publication in `session.go`. Integrate `origin.go`, `browser_status.go`, `claude_launch.go`, Darwin Keychain storage and proxy admission. Preserve authorization, user SSH entries, pin scope and other-platform behavior. Demonstrate cancellation and persistence across relaunch. Apply disconnect consent to any replacement that would end an active connection, including a new account at the same origin. Renewing an unchanged account leaves its valid live connections running. |
| 3. Version and package contract (FR-007–010) | Table-test compatibility and offers, both authentication paths, package/descriptor mismatches, older controllers, malformed data and blocked or revoked access. | Extend `internal/web/routes.go`, `workspace_ssh.go`, `helper_download.go` and controller runtime wiring. Update the canonical OpenAPI and generated UI types. Stamp the controller build separately from guest compatibility. Wire `platform/helper/macos/`, `platform/container/`, the development builders and release workflows end to end. Exercise the registered metadata and payload reads against the compiled controller’s embedded assets and compare the actual response bytes with the advertised digest and size. Distinguish an unavailable legacy route from an expired pairing, denied access, service failure and unreachable origin. At the US3 checkpoint verify offer eligibility. Activating the update command is a US4 acceptance check. |
| 4. One-click replacement and relocation (FR-009–013) | Inject faults at each fetch, verify, stage, replace and readiness boundary. Test real separate proxy lifetimes, protected parent directory, late connection admission, Keychain access denial and restart after interruption. | Add Darwin-specific staging, handoff and recovery beside the existing helper. Reuse alias reconciliation after a move. Bind update consent to the selected origin, pairing generation, target build and digest. When a deferred installation resumes, a temporary outage waits for revalidation, a superseded offer requires a new click, and lost authorization returns the appropriate pairing or access guidance. Keep the incumbent available until successful health acknowledgement. Demonstrate both a nondisruptive update and a deferred relocation on the Mac. |
| 5. Qualification (SC-001–006) | Execute each automated and signed-in acceptance case against identifiable builds. Include the macOS 13 minimum and the current supported macOS for each advertised architecture. Record a result or qualify only the configurations actually exercised. | Extend `.github/workflows/ci.yml`, `release.yml`, `deploy-main-aws.yml` and associated handoff tests as needed. Capture release and controller digests, real-Mac observations, Windows/legacy compatibility and cleanup in the later qualification record. |

## Release gates requiring native evidence

- Two independently built and notarized packages signed by the same Developer ID team must complete a one-click update on a standard account while preserving a valid Keychain pairing and login registration. For protected-folder relocation, use three ordered builds so the same user can update once during the move and again after the next login. A successful signature check alone cannot establish either property.
- Demonstrate zero dropped connections on a same-path update before classifying it as nondisruptive. If a replacement may interrupt a session, the required behavior is to wait, show why, and finish automatically after the last affected session closes.
- Qualify fresh Finder installation separately from pre-menu migration and subsequent one-click upgrades. For an existing verified pre-menu helper, open the new controller DMG’s app and explicitly approve migration. Legacy releases lack both the updater and the new proxy lease. Test an already-open legacy connection and let the user retain it when its ownership cannot be established.
- If macOS rejects the successor, retain the old installation and report the cause. Do not claim compatibility for an unqualified configuration. [Architecture validation gates](../../documentation/architecture/validation-and-engineering-defaults.md)
