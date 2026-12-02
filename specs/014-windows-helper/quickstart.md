# Qualification guide — Windows 11 Local Helper and shared pairing

Run this guide after implementation. Record outcomes per candidate revision and controller digest. A cross-compile can check build constraints; acceptance requires an installed helper and real connections.

## Prepare the test environment

Use the ARM64 Windows 11 UTM guest, a separate native x64 Windows 11 machine and a Mac. Use standard Windows accounts, ordinary browser download policy, and trust in the expected release publisher established before the test. Prepare an earlier signed pilot build and the newer signed candidate for each architecture. Record the same AppId and publisher across versions. For the first Windows release, retain an earlier pilot build for this purpose. Record the expected publisher, digests, Windows edition and architecture for both versions. Install VS Code Desktop with Remote–SSH and the direct-download edition of Claude Desktop on the test machines. Use an entitled developer account and an organization with the Claude integration enabled.

Use an active test controller with an eligible workspace, local and organization sign-in, and a second account lacking workspace access. Create a known personal SSH alias and record its destination, user SSH config contents and permissions. Put a uniquely recognizable uncommitted edit in the workspace's project folder. Keep a separate clean user profile for the first-install and cleanup comparison.

For live AWS verification follow the [development guide](../../platform/development/README.md) and repository deployment rules. Check `aws sts get-caller-identity --profile shiftbox-testing --region us-east-2` for account `888293065132`. Inventory running deployments before making changes; obtain the user's selection if there are multiple unnamed candidates. Record the selected stack, management URL, previous controller digest and ECS revision. Use reviewed change sets and verify the deployed digest. Remove test resources after verification.

## Final automated checks (T022, implementation team)

From the repository root on the supported controller development toolchain, run:

```sh
go test ./internal/app ./internal/web ./cmd/shiftbox
go test ./cmd/shiftbox-helper
npm --prefix ui ci
npm --prefix ui run typecheck
npm --prefix ui test -- --runTestsByPath app/account/helper/helper.test.tsx lib/helper-pairing.test.ts
npm --prefix ui run build
sh scripts/check-openapi.sh
python -m pytest platform/development/test_main_workflow.py
bash platform/release/workflows.test.sh
```

Run `go test ./cmd/shiftbox-helper` natively on x64 Windows, ARM64 Windows and macOS. On the primary macOS development host, also run `sh platform/helper/macos/package.test.sh` to mount and verify the DMG.

For the Chromium check, set `SHIFTBOX_TEST_URL` to the disposable test controller's HTTPS origin. Supply the eligible fixture account through `SHIFTBOX_HELPER_TEST_EMAIL` and `SHIFTBOX_HELPER_TEST_PASSWORD` in the test process environment. Run `npm --prefix ui run test:e2e -- helper-pairing.spec.ts --project=chromium`. Expect one executed pass covering sign-in, return to the original confirmation in the same tab, and cancellation with zero approval requests. The spec disables traces, screenshots and video.

Run the packaging and embedding checks on the candidate bundle as well. The controller build runs the Linux tagged embedded-asset tests. The handoff must reject a missing file, a digest mismatch or a different source revision.

### Feature 014 validation record

| Check | Outcome in the implementation checkout |
| --- | --- |
| Windows 11 ARM64 | All 41 native helper tests passed. The offline SSH cleanup regression also passed five repeated runs. Both Windows installer recipes compiled with pinned Inno Setup 7.1.1 during fixture validation. |
| Windows 11 x64 | Native helper suite pending on the separate x64 system. |
| macOS | Native helper suite and mounted DMG packaging check pending on the primary development Mac. |
| Controller | All affected packages passed on Linux amd64 in an emulated guest. Five initially skipped CLI tests passed on rerun with pinned Dex, including external sign-in and membership validation. Six conditional tests across `internal/app` and `cmd/shiftbox` still require macOS, PostgreSQL fixtures or the separate Claude browser journey. |
| Browser and API | Typecheck, 21 focused Jest cases, the production UI build and OpenAPI drift check passed. Chromium passed the same-tab journey against a disposable controller using real local Dex login. |
| Artifact handoff and workflows | Windows packaging and signing fixtures, private and release workflow tests, and the bundle-integrity fixture passed. Tagged Linux tests accepted the three-file fixture and rejected the missing DMG. |

### RC7 pilot handoff (T023)

On December 1, 2026, the user authorized an unsigned Windows preview on stack `rc7` in testing account `888293065132`, region `us-east-2`. Sign in with workspace access and open [Install Local Helper on RC7](https://rc7.shiftbox.dev/account/helper/). Use **Other downloads** to select a different platform.

| RC7 preview download | Version or source | SHA-256 |
| --- | --- | --- |
| `ShiftBox-Local-Helper-windows-x64.exe` | 0.0.0.5, unsigned, RC7 origin bundled | `bb1f84dadf25428483d67010f2da66771e8cf9c1cca49c1439b8706ad3a64fc3` |
| `ShiftBox-Local-Helper-windows-arm64.exe` | 0.0.0.5, unsigned, RC7 origin bundled | `210a12464e1a270cf73f14f4c3e18711e400f5a2296e68117ab89d84e8ba98e6` |
| `ShiftBox-Local-Helper.dmg` | Existing RC7 Mac helper, preserved byte for byte | `223d8e89939328998941272f121bf6471676f3c231bbeb8cbe3e0a4603b3cf94` |

For this preview, compare the downloaded file with its hash above. On Windows, use `Get-FileHash -Algorithm SHA256` and expect `Get-AuthenticodeSignature` to report `NotSigned` on the installer and helper. Record any browser or Windows policy prompt. If policy blocks launch, record that outcome and defer installation on that host until signing. On Mac, use `shasum -a 256` on the DMG. Exercise installation, pairing, and workspace connections with the walkthrough below. Testing the existing Mac helper covers compatibility with the updated controller.

The reviewed change set updated the controller task definition and service. CloudFormation reached `UPDATE_COMPLETE` and both ECS services reached their desired count. The running task is `rc7-controller:11` with digest `sha256:097bc55d0aa9723a374f8c96f372a5506744fef896342a2d002f5ec41620ed8b`. The previous revision was `rc7-controller:10` at `sha256:7316cd0fc1b33e66484d8c8326857d7c0922be112fe9fff33b894cf09cd6cc96`. All 48 PostgreSQL migrations matched. The live helper page returned HTTP 200 and served all 13 expected JavaScript bundles. Signed-out requests for each installer returned HTTP 401, and all three private static paths returned HTTP 404.

In 0.0.0.5, isolated ARM64 fresh installs and upgrades passed with standard and administrator Setup. Each upgrade stopped the old runner before replacement and started exactly one new runner without administrator rights. The elevated tests covered both an older administrator-owned runner and a regular runner. Explorer confirmed the tray icon after automatic launch and after replacement. The signed-in RC7 page displayed the ARM64 download and automatic-start instructions.

In 0.0.0.4, an isolated ARM64 install wrote the quoted per-user startup command and installed the branded icon before first launch. Three interactive ARM64 runs verified icon registration, restoration after a simulated Explorer taskbar recreation, and removal when the runner stopped. Signed-in Edge offered the ARM64 download and identified it as an uncommon download. A full sign-out and sign-in remains part of the user walkthrough.

Version 0.0.0.2 fixed the administrator installation warning in 0.0.0.1. Version 0.0.0.2 deferred the first launch when Setup ran elevated. On ARM64, the 0.0.0.2 installer reached the pre-copy check under both standard and elevated tokens and selected `HKEY_CURRENT_USER` in both runs. Isolated installations also copied the native helper successfully under both tokens.

In an eligible account, download the file for each test system from the helper page and compare its SHA-256 with the table above. Record the result alongside that system's T024 observations.

The 0.0.0.2 ARM64 install waited for an address prompt that the tester could not see. After saving the RC7 origin and reopening the helper, the signed-in Edge session displayed the pairing confirmation. One approval returned to the helper, discovery synced two workspace aliases, and Windows OpenSSH resolved both with `ssh -G`. In 0.0.0.3, both Windows packages include the RC7 address. A fresh ARM64 install fixture supplied that configuration to the first-launch check, which reached the RC7 pairing request with an empty settings directory and zero address prompts.

T023 remains open for publisher verification and signed upgrade testing. Retain an earlier signed pilot for each Windows architecture, then publish the newer signed candidates with the same AppId and publisher. Record their versions, hashes and publisher before running the signed checks below.

## Download and verify the published files (T024, user-led)

### RC7 manual test record

For the Windows tray check, leave the helper running and upgrade in place. Once Setup finishes, open the hidden icons beside the clock and hover over **ShiftBox Local Helper**. Sign out and back in. Verify that one icon returns without opening the helper manually and that SSH still connects using the paired alias. On a development desktop, run the native tray regression with `SHIFTBOX_TEST_WINDOWS_TRAY=1` to exercise Explorer recovery and icon removal.

On December 1, 2026, the tester confirmed a successful fresh install and pairing on Windows 11 ARM64 after the previous helper was removed (SC-002, SC-003, SC-005). The tester then connected to a workspace through Claude and through SSH (SC-004). VS Code Remote–SSH remains unverified on this host. These observations cover the unsigned RC7 preview. The signed upgrade and publisher checks remain pending.

Use a clean standard account on each architecture for the candidate browser-download and first-launch checks. For the separate upgrade check, install the retained earlier signed pilot installer in a clean profile, pair it to the same test controller, and record its alias and valid session. Download the newer installer from that controller and upgrade in place. Both checks can use one deployed candidate and management URL. The user performs these desktop steps with agent guidance.

1. From the signed-in personal menu, open **Install Local Helper** on each Windows machine and Mac. Inspect the suggested label and instructions. Open **Other downloads** with a keyboard, select another platform, and verify focus, instructions and that no transfer starts until an explicit download. Repeat the Windows choice with hints unavailable or withheld, and the unselected chooser with mobile, Linux and unknown browser fixtures.
2. Use the primary action to download the actual signed installer on each Windows machine. Compare the digest and publisher to the candidate record. After installation run the same signature check on the installed executable. In PowerShell:

   ```powershell
   [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture
   ssh.exe -V
   $installer = Read-Host 'Full path to the installer downloaded from ShiftBox'
   Get-FileHash -LiteralPath $installer -Algorithm SHA256
   Get-AuthenticodeSignature -LiteralPath $installer | Format-List Status,SignerCertificate,TimeStamperCertificate
   $helper = Join-Path $env:LOCALAPPDATA 'Programs\ShiftBox Local Helper\shiftbox-helper.exe'
   Get-AuthenticodeSignature -LiteralPath $helper | Format-List Status,SignerCertificate,TimeStamperCertificate
   ```

   Expect the matching architecture, exact digest, valid signatures, expected publisher and timestamps. Install and launch from that browser download under normal security settings. Record actual Windows or browser policy messages. A local build or a security-policy override cannot substitute for this check.
3. Verify denied access while signed out and under the ineligible account. Test the old macOS download link and the private static path directly. Expect the authorized DMG only at the authenticated download endpoint.

## Pair on both platforms

Open the RC7 helper and verify that the browser goes directly to RC7 pairing. For a separate portable build, enter the HTTPS origin from **Copy URL** when prompted. Exercise signed-in and signed-out pairing on Mac and Windows, including both Windows architectures. For signed-out cases exercise local and organization sign-in, including required MFA and forced password change using the applicable test account. Verify direct same-tab return to the correct controller and account. Count one explicit **Pair helper** action and automatic return. Check keyboard focus, inline failures and completion via usable workspace aliases.

Start fresh attempts to exercise **Cancel**, session loss, expiry, an invalid request and a different account. Check that no credential is issued on cancel or invalid exchange. A fresh attempt must still succeed. Use fixtures for malformed callback responses. Verify a legacy Mac request and ordinary browser sign-in still work.

## Connect, update and uninstall

| Check on both Windows architectures | Passing observation |
| --- | --- |
| SSH and editor parity | Inspect `ssh -G <alias>` in PowerShell and connect using `ssh <alias>`. Open the same alias through VS Code Remote–SSH. Use **Open in Claude Code**, confirm its native SSH target and read the same uncommitted edit in all three clients. Include a Windows profile path with a space and a Linux project folder with a space. |
| Access lifecycle | Rename an eligible workspace, revoke eligibility for another, and sign out of Windows and back in. Stable names survive; removed access is denied; the runner resumes with valid pairing. Verify stopped-workspace behavior, disabled Claude integration and rejected host-key mismatch using existing Feature 006/013 fixtures. |
| Missing or outdated dependency | In a prepared test image or isolated test fixture with no Windows OpenSSH Client, observe the named prerequisite and instruction to contact an administrator. Exercise a pre-9.4 Microsoft client for Claude and verify the required update is identified before workspace preparation. |
| Upgrade | Download and run the newer signed package as the same user. Confirm one Installed apps entry, one runner, valid saved origin and pairing, identical alias names, retained host pins, successful connection and no elevation prompt. |
| Offline uninstall | Disconnect from the controller. Uninstall in **Settings → Apps → Installed apps**. Compare the profile against the baseline, including program, state, credentials, startup, registrations, pins, and SSH block. Sign back in and confirm the runner stays absent. Verify unrelated SSH entries and files are intact and the personal alias still works on its reachable target. |
| Fresh install after removal | Reconnect and reinstall. A controller-specific build should open a fresh browser approval for its bundled controller. A portable build should ask for the address first. Uninstall the test helper when finished. |

Record per-host results, browser versions, dependency versions, artifact hashes, signer identity, deployment URL, ECS task revision, and actual prompt counts. Omit tokens, pairing URLs and credentials from evidence. Record a blocked gate with its exact failure; mark each architecture supported only after its native walkthrough passes.
