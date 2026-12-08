# Validation guide · Manage the macOS Local Helper

Run this guide **after implementation**. Automated checks establish behavior under controlled failures. Signed-in Mac sessions establish actual menu accessibility, launchd recovery, Keychain continuity, and whether updates preserve live SSH and Claude Desktop sessions.

## Prepare

Use a disposable standard macOS user with login Keychain unlocked and normal macOS security policy. Cover the minimum supported macOS 13 and the current supported macOS on the architectures actually advertised. Prepare a separate user for isolation and protected-install tests. Have an approved Claude Desktop build and compatible workspace, an eligible user, and an unrelated personal SSH entry. Record its effective configuration with `ssh -G <personal-alias>`. Use test accounts only.

Prepare three updater-capable packages (A1, A2, A3) with distinct code hashes and strictly increasing build numbers, a retained pre-menu DMG, two HTTPS test controller origins A/B, and a reachable legacy controller or representative legacy fixture. Stage offers with the package toolchain and verify their digests. The newer controller must be able to serve the newer package while the older helper is installed. Use existing session and workspace fixture setup from the [browser qualification guide](../014-windows-helper/quickstart.md). Record build labels, ordered build numbers, architecture, protocol range, and package SHA-256. Keep credentials and approval callbacks out of evidence.

## Automated checks

From the repository root, using the toolchain pinned by `go.mod`, run:

```sh
go test -race ./cmd/shiftbox-helper ./internal/web ./internal/auth
go test ./cmd/shiftbox-helper -run '^TestClaudeHelperControllerTLS$' -count=1
sh platform/container/helper-assets.test.sh
npm --prefix ui ci
go test -tags openapi ./tests/contract -run '^TestOpenAPITypesMatchContract$' -count=1
make ui-test
```

On a Mac with the Go toolchain, Command Line Tools and disk image utilities, run:

```sh
sh platform/helper/macos/package.test.sh
```

Run `npm --prefix ui run test:e2e -- helper-pairing.spec.ts --project=chromium` with the deployed fixture’s `SHIFTBOX_TEST_URL`, `SHIFTBOX_HELPER_TEST_EMAIL` and `SHIFTBOX_HELPER_TEST_PASSWORD` set through the test environment. Expect an executed browser approval/cancellation check. Run the existing Windows packaging job for both architectures. Run the controller’s tagged embedded-asset assertion inside the candidate build with required assets enabled. Compare the authorized payload response bytes and size to the metadata returned from the same compiled controller. Run `go test ./tests/contract -run TestManagementRouteContract` to verify operation registration alongside the type drift check. Include the new native tests in the existing macOS CI job. Split new tests by failure scenario and give each a comment before writing its implementation.

| Automated boundary | Cases that must pass |
| --- | --- |
| Release and authorization | Eligible native bearer on both reads, expiry/revocation between reads, anonymous or cookie-only request, insecure request, request with browser Origin, cross-origin redirect, missing/invalid descriptor, wrong OS/architecture, older/equal build, bad digest/length, bytes changed since offer. Original browser download authorization, Windows targets and direct private-asset denial still pass. |
| Recovery and races | Stale discovery after a switch, same-origin credential replacement, cancellation after approval, crash at each selection or update checkpoint, proxy arriving during admission, last affected proxy exiting, concurrent update clicks, controller switch while a download is pending. Restore a usable committed state after each interruption. |
| Bundle and release handoff | Package tests cover per-user first install, origin-specific and portable images, actual plist identity/protocol/build, native architecture, ad-hoc signature, rejected wrong identity, corrupt signature, missing/wrong producer revision and descriptor mismatch. A disabled or failed registration, failed new launch or readiness timeout preserves the previous copy. |

## Signed-in Mac walkthrough

1. **Install and inspect the menu (FR-001–003, FR-013).** On a fresh standard account, download through the browser and open the DMG in Finder. Drag the app into the Applications folder in the user’s home folder (create the folder if needed), eject the DMG and open the installed copy. Record the Gatekeeper decision. Verify that the service’s program path is in the installed app. Separately exercise opening directly from the DMG on a clean account and with a copy already installed. Record the guidance, that the incumbent is preserved, and that the mounted or translocated copy does not register a service. On a portable build select Pair, cancel URL entry, then repeat with a valid HTTPS URL. Repeat first pairing with a controller-specific DMG and confirm it offers its bundled origin. Confirm the installed path under `~/Applications`, a single branded icon, one supervised runner, and the absence of a Dock icon or a normal-startup window. Open the menu with the pointer, then using macOS’s keyboard focus command for status menus. Use arrows, Return and Escape. With VoiceOver, read the URL, pairing and version status, and operate the available commands. Check light and dark appearances, including the shape change when approval is needed.
2. **Recover quietly (FR-001–003).** Exercise logout/login, reboot/login, sleep/wake, network loss/restoration, and an abnormal exit of only the identified test runner. Use Activity Monitor to Force Quit the runner and record the supervised replacement’s PID. Startup requires zero manual relaunches. A valid pairing reconnects. Expire the approval and repeat login/wake. Expect a visible action and zero browser tabs until the user chooses Pair. Disable and re-enable the login item in System Settings and confirm the helper respects the setting.
3. **Replace a pairing (FR-004–006).** Pair with A and connect to a workspace. Re-pair to the same account on A with an active SSH connection and verify continuity. Repeat with a different approved account on A, exercise both disconnect choices and restore the fixture’s initial account. Try an invalid URL, unreachable B, canceled approval and expired approval. After each, re-open the menu and reconnect through the original alias. Start a valid switch with an active connection, choose **Keep Current Controller** and send input on the same SSH session. Repeat and choose **Switch and Disconnect**. Verify that the old connection closes, B’s aliases work, A’s stale proxy command is rejected and the old browser origin cannot perform a Claude handoff. Relaunch and check the saved URL, alias names, personal SSH entry, pins and second user’s selection. A switch with no connection at risk requires only browser approval.
4. **Distinguish the five compatibility cases (FR-007–008).** Use release fixtures for supported-but-different versions, older helper protocol, older controller protocol, reachable legacy controller and unreachable controller. Compare the observed action to Story 3 of the [spec](spec.md). Check **last seen** after a prior successful fetch and **Unavailable** on a never-seen origin. Legacy authorization and functioning SSH continue. No downgrade is offered.
5. **Update across distinct builds (FR-009–012).** Open an SSH session and a Claude Desktop workspace that is actively using its SSH connection. Keep an interactive command running with recognizable output. Select **Update Helper** once. For qualified same-path replacement, verify continued output and the original live sessions. For a disruptive relocation exercise **Update pending**, close one affected session and then the last. While an update is pending, repeat with a fixture that changes its advertised digest under the same origin and build. Confirm the pending update is discarded and a fresh click is required. With the original offer unchanged, interrupt connectivity and restore it, then verify automatic completion, the displayed new version and a fresh SSH connection with the original alias. Verify no second ShiftBox confirmation, Keychain prompt, administrator prompt, new pairing or manual disk-image step in the ordinary writable-install path.
6. **Fail and recover (FR-010–012).** Use controlled test builds/fixtures to interrupt transfer, substitute digest or identity, corrupt a resource before verification, deny replacement, reject candidate Keychain read, and withhold candidate readiness. Expect a usable old runner, current aliases and **Retry** in each case. Relaunch mid-handoff and repeat the checks. Restore a valid offer and use **Retry**. With a Mac policy that rejects the ad-hoc candidate, verify rollback without changing the policy.
7. **Qualify installation paths (FR-013).** Repeat for writable shared Applications, a protected shared installation and a clean per-user installation. Decline then accept the one-time relocation. After accepting, check the active executable in the managed SSH config with `ssh -G <workspace-alias>`. Log out and in, confirm one runner at the new path, then complete a second ordinary update. Use A1 → A2 for the relocation and A2 → A3 after login. Record both transitions from the same user profile. For pre-menu adoption use the controller DMG, verify existing valid pairing or any macOS access decision, and check a pre-existing relay stays alive. Record this separately from updater-capable → updater-capable qualification.
8. **Record and clean up.** Record the review URL, actual versions, menu outcomes and connectivity before/after each disruptive case. Remove only test installations, agents, credentials, staged bundles and workspaces created for qualification. Restore the disposable user’s SSH configuration or discard the test profile.

For live AWS validation, use `aws sts get-caller-identity --profile shiftbox-testing --region us-east-2` and verify account `888293065132`. Inventory deployments and select the stack and management URL per repository instructions before changing live state. Use reviewed CloudFormation change sets, verify the running controller digest and ECS revision, and retain the previous image for rollback. Test the exact packaged helper and promoted controller bytes. [AWS development guide](../../platform/development/README.md) · [Release qualification](../../platform/qualification/README.md)

## Implementation baseline · T001

Baseline revision `3401fca3d8a7f2ad5c86adb925a584bba74684da` on macOS 27.2.1 arm64 with Go 1.27.4. The original helper/controller/auth race tests, private asset verifier, OpenAPI drift check, both macOS package variants and 12 helper-page tests passed. The Go network fixtures and native DMG checks used a clean snapshot of that revision with loopback and disk-image access. A pre-menu DMG is available from the prior candidate. A separate disposable standard user and a second live controller have not been established. Local HTTPS fixtures cover two origins until the collaborative acceptance run. Build A1/A2/A3 are later qualification inputs. The selected test deployment is stack `test` in the ShiftBox testing account, with management URL [test.shiftbox.dev](https://test.shiftbox.dev).

## Local qualification fixtures · T032, T041 and T048

On December 8, 2026 the packaging test built three portable ARM64 helpers from the integrated updater sources on macOS 27.2.1. Each fixture uses protocol 1 and declares a minimum macOS version of 13.0. The source build allocation changed only in the disposable checkout. Keep the fixture descriptors with their respective images. On the test Mac the directory for each image is `/private/tmp/shiftbox017-qualification/<release>/`.

| Release | Build | Final DMG SHA-256 | Signed code directory hash |
| --- | ---: | --- | --- |
| A1 | 1 | `41cd005da9f160ce053d127dc0dbf8c2264e57ed17a4a656c1a13f19420c9fd8` | `83837515b96ce400c2df845de0256d1eff33b1fc` |
| A2 | 2 | `1b61ae662b0e2f5b9820d78373ce2a8900bf7188ad82825277af3f01a9c083ac` | `06432c023fd1d912b0060f8b46e88b18265969e0` |
| A3 | 3 | `cbc34e1e50b1e48d15d781b643de1fbe465261c9f8deb51f26e73e78065c7ba7` | `e8d0746ce0c322c65c9dd495b2503b7755cd475d` |

For each fixture, `SHIFTBOX_TEST_MAC_UPDATE_IMAGE=/path/to/ShiftBox-Local-Helper.dmg go test ./cmd/shiftbox-helper -run '^TestStagePackagedMacUpdate$' -count=1` passed. The helper attached each image read-only, validated its signature and signed identity, copied it to private staging, verified that copy and detached the image. The retained pre-menu app passed `TestAdoptPackagedLegacyMac` against a disposable installation. That check substituted a signature check for launching the installed app.

The compiled controller test passed using `SHIFTBOX_REQUIRE_HELPERS=1 go test -tags shiftbox_ui ./cmd/shiftbox -run '^TestEmbeddedHelperInstallers$' -count=1`. A credential issued by its test installation authorized the metadata read and the separate download. The complete response matched the `local-fixture-2` descriptor at 6,979,073 bytes and SHA-256 `ab354f95461697252348c9b0fea8e0ebf09b00d947670b43a643ff47366d3c8d`. This isolated export used the retained Windows executables from revision `0c97717a8376e5716f4c60883cfbc4a7a5b4dde9`. For this test rollout the user approved retaining those Windows bytes. The public release workflow still requires a common producer revision for all native assets.

The host's execution assessment `spctl --assess --type execute -vv` rejected the strictly sealed, ad-hoc `local-fixture-2` app. The update worker applies this assessment at the installation path. Record the actual decision there during the signed-in test, along with rollback and **Retry** if macOS declines to run the update. Keyboard activation, live connections, login registration and Keychain handoff still require the signed-in walkthrough.

## Test-cluster candidate · December 8, 2026

The macOS helper for `https://test.shiftbox.dev` is `development-91a6a200eacf`, build 2, protocol 1, arm64, with a declared minimum of macOS 13.0. The 7,244,551-byte DMG has SHA-256 `6ca871f123e995f8036362bbf4861fa9d30aabfa8129a6ae92806eaf9e25dccd`. The development checkout is `91a6a200eacf5647b85fe2b8d2d64dba66b9a05e`. The candidate controller image passed the required compiled-asset gate using the same four files it embeds.

Both original Windows installer files matched the bytes found in the previously running private controller image. Their producer revision is `0c97717a8376e5716f4c60883cfbc4a7a5b4dde9`.

| Retained installer | SHA-256 |
| --- | --- |
| Windows x64 | `acf8ba75989e18f49118f35b9fb4808b14f0c0abb5ae4142d3f867265574726a` |
| Windows ARM64 | `918eafceac5b41dedcdc46e860a8cefe111a018e49cd59a4d241642ab92e6170` |

The final native helper, release metadata, controller web and auth race suites passed on arm64 macOS 27.2.1. Both native package variants, the controller TLS integration, Go vet for the affected packages, management route catalog, generated OpenAPI types, and all 308 UI tests passed. The existing Chromium pairing test passed against a disposable TLS controller and real Dex. Signing in returned to the same tab, cancellation issued zero approvals, and reloading discarded the attempt. The release workflow fixtures and 12 private development workflow tests also passed. Three separate-process tests sustained bidirectional traffic and the host pin across same-path bundle exchange. The signed-in walkthrough still needs a real SSH and Claude Desktop session, VoiceOver, logout/login, and the user's observed install or rollback outcome.

CloudFormation stack `test` in account `888293065132`, region `us-east-2`, reached `UPDATE_COMPLETE`. The reviewed change set updated the controller task definition and its ECS service. ECS reported both services stable with one running task each. The running `test-controller:7` reported digest `sha256:b5aa996099512192a3e3b522e596abed7214eddbce89ce143724e969bf5d3cf6`. PostgreSQL remained on `test-postgres:1`. All 96 SQL migrations matched the previous controller. The previous `test-controller:6` image digest is `sha256:985bbce5ad34fe6cf84c4fa5e16e1906827413520a1767d6726cae57596902bd`. The temporary private S3 template version and its staging bucket were removed after the rollout.

The live helper page returned HTTP 200. The native release and package routes each returned 401 for an anonymous HTTPS request, and direct static access to the descriptor returned 404. The exact deployed DMG passed strict signature verification on a read-only mount. This Mac's execution assessment of its contained ad-hoc app returned exit 3 (rejected). The signed-in installation and successful one-click update remain open observations.

For the build 2 walkthrough the tester signed in at [Install Local Helper on test](https://test.shiftbox.dev/account/helper/) and downloaded the macOS DMG. The build 2 first-launch result is recorded below. For the corrected candidate, verify the running controller and exact DMG digest and repeat step 1 from a fresh profile. Before pairing, open the ShiftBox menu and record the controller origin and helper release. Build 2 was the controller’s current offer in this walkthrough. Use the older A1 fixture in a disposable profile when exercising the update action.

**T013 · First launch on the tester’s Mac.** The tester reported that macOS could not verify ShiftBox Local Helper and stopped it before the Install prompt. The newest downloaded DMG matched the deployed build 2 SHA-256 above. Installation, menu visibility and pairing remain unverified. A tester who chooses Apple’s per-app approval can continue the functional walkthrough and record that approval separately from the default first-launch result.

On a subsequent attempt, the installer reported that a helper already existed in the tester’s per-user Applications folder. The installed app passed strict code signature verification and its bundle contents matched the mounted build 2 app. At that point, launchd had no helper service registered in the tester’s GUI session. This confirms the installed files. A fresh installation and startup from the installed copy still require separate observations.

**T013 · Build 2 installed launch failed.** Opening the matching app from `~/Applications` displayed the Install prompt again. The running executable was under `AppTranslocation`. The kernel mount record showed a read-only `nullfs` whose source was the installed app in the tester’s home Applications folder. The helper had treated its read-only runtime location as an installer image. The fresh Finder installation, successful registration, visible menu and pairing on the corrected candidate still need signed-in verification.
