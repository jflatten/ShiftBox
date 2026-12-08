# Validate independent workspace service startup

Run this guide against the implementation candidate. Use two signed-in views of the same workspace: inventory in one tab and detail in the other. The [entry contract](contracts/service-availability.md) defines the expected wire results and the [data model](data-model.md) defines failure and expiry behavior.

## Local checks

Use the repository root, the Go toolchain in `go.mod`, Node 26.13.x and the checked-in UI lockfile. Before implementation, run the two existing regression cases and record the failing assertions. For each changed boundary add a commented test that fails for the intended reason before changing production code.

```sh
go test ./internal/web -run '^(TestPrimaryServicesDuringProvision|TestServiceWaiterJoinsFreshWorkspaceLaunch)$' -count=1
npm --prefix ui ci
```

Planning baseline on December 6, 2026, using Go 1.27.4 on `main`: both existing cases ran and failed. Inventory and detail returned empty service states during provision. The SSH start lookup returned no operation ID for the active fresh launch. These failures establish the starting behavior for T012 (join an active provision) and T015 (inventory and detail projection).

After implementation, run the package, contract, UI and race checks. Installing the UI dependencies also provides the OpenAPI generator. The check below detects drift without rewriting generated types.

```sh
go test ./internal/guest ./internal/workspace ./internal/workspacessh ./internal/proxy ./internal/web ./internal/app ./cmd/shiftbox-helper ./tests/acceptance ./tests/contract
go test -race ./internal/guest ./internal/workspace ./internal/proxy ./internal/web
sh scripts/check-openapi.sh
make ui-test build
go test -tags shiftbox_ui ./cmd/shiftbox -run '^TestEmbeddedBrowserAssets$'
```

Exercise the changed UI with Playwright against the Go-served candidate. Set `SHIFTBOX_TEST_URL` to its trusted HTTPS management URL. Include the two-view feature cases in the inventory suite in T014, T028 and T035. Run the assembled suite in T040. These browser fixtures cover UI behavior. The walkthrough below checks the actual guest and Desktop handoff.

```sh
npm --prefix ui exec -- playwright install chromium
npm --prefix ui run test:e2e -- --project=chromium workspace-inventory.spec.ts
```

On a disposable amd64 Linux Docker host with the pinned CLI and access to the fixture images, run the real hook and mount checks. Confirm the Debian and Ubuntu cases ran. Omitting the environment variable skips them.

```sh
SHIFTBOX_TEST_DEVCONTAINER_CLI=/usr/local/bin/devcontainer \
  go test ./tests/release -run '^TestDevContainerReleaseFixtures$' -count=1 -v
```

### Deterministic failure and concurrency cases

Use controllable probe completions, barriers and a fake clock in Go tests. Use actual workbench HTML/upgrade responses and a host-key-verified test SSH server for transport tests.

| Arrange | Assert |
| --- | --- |
| Two viewers, lifecycle verifier and helper readiness active together. Hold one check per service, miss twice, then release them in different orders. | Maximum concurrent checks for each workspace/service is one. Next eligible attempt starts on completion without advancing the clock. Each success wakes the matching waiter and refreshes both views. Probe traffic leaves inactivity timestamps unchanged. |
| Hold a required hook, then fail it. Separately fail browser settings/start, SSH command execution or Claude target validation. Supply a wrong host key and a workbench that serves HTML but rejects the upgrade. | A required failure blocks all three. Each service-specific failure blocks only the route whose evidence is invalid. A shared SSH transport/key failure can block both SSH-backed services. No entry on partial evidence. |
| Hold the first check until the service startup deadline. Deliver its success before the timer callback runs, then exercise a fresh click on recovered evidence and expire that evidence. | The original click ends once with a timeout. The new click succeeds after the startup deadline. Expiry shows **Status unknown** until a fresh probe. Failure and recovery within one UI refresh still retire the original click. |
| Stop, replace the primary under the same generation, replace the tunnel or revoke the caller while a check or grant is pending. Deliver the old completion. Restart the controller while a client is waiting. | Old evidence never opens the new primary. Grant and stream revocation works. A restart discards pending opens and probes again. Reconnecting SSE restores the current display without opening a client. |
| Exercise current/previous supported guests against the candidate, and updated guest against the previous controller. Include a pre-existing healthy workspace and legacy grant. | Verify early entry on the negotiated candidate pair. With a previous guest, verify entry from its later gate receipt and supported route evidence. With the previous controller, verify legacy configure/start ordering. A legacy health report cannot satisfy a new readiness proof. Repair and preview still use their own routes. |

## Joint AWS walkthrough

Use the development guide for candidate deployment and cleanup. Before making live changes, identify the account and running ShiftBox stacks. If multiple deployments are running and the target is unnamed, list their stack names and management URLs and wait for selection.

```sh
export AWS_PROFILE=shiftbox-testing AWS_REGION=us-east-2
aws sts get-caller-identity
aws cloudformation describe-stacks \
  --query 'Stacks[].{Stack:StackName,State:StackStatus,Management:Outputs[?OutputKey==`ManagementOrigin`].OutputValue|[0]}' \
  --output table
```

Verify account `888293065132`, the chosen management URL and running controller. Install the candidate helper containing the alias-discovery change and record its build. Use a digest-pinned controller with matching browser assets and the compatible guest changes for both fresh launch and retained resume. Follow the approved change-set procedure and confirm the running ECS task revision, actual image digest and guest version. A controller-only rollout cannot validate the reordered guest setup. [Development deployment guide](../../platform/development/README.md#iterate-on-one-artifact-at-a-time)

Prepare a disposable project with a known developer, a writable checkout, a retained mount and a recognizable first-terminal setting (for example `"terminal.integrated.env.linux": {"SHIFTBOX_TERMINAL_CHECK": "spec016"}` in the VS Code customizations). Enable Claude using the existing admin control, reload to confirm the saved setting, and pair the candidate helper with the test account and verify the supported Desktop installation. Prepare test fixtures that can hold and release browser startup, a required hook and optional installation independently. Use the two-tab integration harness for deterministic barriers. For the live delayed-browser run, a fixture can hold application of its Machine settings with a disposable FIFO in the test developer’s home and release it with a bounded background writer that supplies an empty JSON object and closes the pipe. Create that fixture only in a disposable empty settings directory. Set a short finite hold below the startup deadline and enable a real project setting so the settings writer replaces the FIFO. The same fixture works on resume when armed by a required `postStartCommand`.

| Scenario | Actions | Pass condition |
| --- | --- | --- |
| Fresh provision · SC-001, SC-002 | Launch through the normal project UI. While provision is active, click **Open in Claude Code** once. Keep VS Code held. Accept Desktop’s native confirmation, open the project and edit a file. | One provision, zero extra starts. The paired helper discovers the new workspace. Claude sees the correct folder before the browser is ready. Both tabs show the same independent states. No SSH dialog or IDE tab opens automatically. |
| Retained resume · SC-001, SC-002 | Leave the edit uncommitted, write a second marker to the retained mount and manually stop. Prove a saved SSH connection cannot wake it. Click Claude once in the inventory while browser preparation is delayed, then accept the native handoff. | One deliberate start. Read the edit and retained marker and edit the same file before VS Code is ready. Repeat with SSH selected, open its command dialog and run the displayed alias with `id -un` and `pwd`. Only SSH opens. |
| Required and optional setup · SC-003 | In separate runs, hold the default required hook on fresh launch and an explicit `waitFor: postStartCommand` on resume. Release the hook. Then hold a hook after an earlier gate or slow an extension install. Open IDE and inspect the first terminal with `printenv SHIFTBOX_TERMINAL_CHECK`. | No primary entry before the selected gate. Each healthy route opens independently afterward. The terminal prints the fixture value on first use. Later setup is visible, and a failed optional extension leaves functioning services usable. |
| Three independent services · SC-002, SC-004 | Delay each probe in turn. In the browser-only failure case, confirm the browser failure in both views, then use both new and already-open SSH/Claude sessions. Restore the failed service. | Both views change on the corresponding result. Browser **Ready** follows actual workbench/upgrade success. One service’s recovery enables a fresh click and never replays a failed or timed-out one. |
| Authority and local setup · SC-005 | Use an account with browse or lifecycle rights only. Give a test administrator an explicit connection grant, enter once, and revoke the grant with an established session and another open waiting. Repeat with an unpaired helper or unavailable Desktop on a second computer, and with Claude disabled by policy. | Confirm the existing audit for an administrator who actually enters using the exact workspace grant. Revocation closes that access. Passive views and probes produce no connection audit. Pairing/Desktop guidance appears only on that computer. Other authorized viewers retain the actual workspace health. Disabled Claude gains no launch link. |

Record stack name, review URL, controller digest and task revision, guest version, helper build, fresh/resume operation IDs, observed service order, first-terminal value, retained-file result and cleanup. Time normal fresh and resumed launches manually with the developer. Keep fixture-induced delays separate from those observations. Remove only the walkthrough’s disposable workspaces and test resources, confirm provider deletion, and restore changed test settings. Preserve the selected shared deployment.


## Qualification record for December 6, 2026

The candidate used the working tree based on `v1.0.0-rc.8` (`0c97717a8376e5716f4c60883cfbc4a7a5b4dde9`). Independently built rc.8 and candidate peers exercised the poll protocol over mutual TLS. The candidate pair negotiated early gate evidence. The previous guest retained its later gate with the candidate controller, and the candidate guest retained its legacy startup order with the previous controller. Host-key-verified SSH checks exercised both guests. Controller restart and pre-upgrade IDE credentials required a fresh route proof and a newly bound grant.

The real Dev Container CLI 0.90.0 ran on disposable x86-64 Linux with linux/amd64 Docker. Debian passed its default gate in 63.69 seconds. Ubuntu passed its explicit `postStartCommand` gate and retained stop/start in 82.81 seconds. Both fixtures preserved the local edit and mounted data. The VM reported zero fixture containers and volumes before shutdown. These durations measure the fixture tests.

All nine Go package groups and all four race-enabled package groups passed. The two original regression cases and the independent browser-failure handoff case passed ten consecutive runs. The OpenAPI drift check, embedded UI test and production build passed. Jest passed 307 tests in 41 suites. Chromium passed all eight inventory cases against the Go-served candidate, including both service completion orders, fresh and retained one-click handoff, required-hook failure and reconnect. The requirement and criterion mapping is in `tasks.md`. The native Desktop handoff, live first-terminal value, revocation and manual launch times require the joint walkthrough.

The named deployment is `test` in AWS account `888293065132`, Ohio, at `https://test.shiftbox.dev`. The live project catalog showed `shiftbox-rc6-bitbucket-fixture`, revision 1, branch `main`, using the Small rc.8 profile. Before rollout, the stack ran `test-controller:1` and `test-postgres:1`. The controller used `ghcr.io/jflatten/shiftbox@sha256:82aa9cb7490fbddd4c9fc9f20fa424d15bb6119109f85e634f92c394e7b8324e`. The candidate is in the testing account’s `shiftbox-development` repository at digest `sha256:82a4a03ba67094357a112fca1f4ad3d01e5f250cadb762c3aa095b0daca33fb2`. The reviewed change set included the controller task definition, its service, its execution role and its permissions boundary. The installed candidate Mac helper executable has SHA-256 `59abb1dcf0d77676d2b29d224ab1c865c09964a0c8a2f315f36cef258bab2ff9`.

The `test` update reached `UPDATE_COMPLETE`. ECS reported one desired and one running task in each service. `test-controller:2` ran the candidate digest on task `9e75c2907d694e1bb761bdf81dafe448`, and `test-postgres:1` stayed healthy. The management URL returned HTTP 200 after service discovery registered the new controller address. In **Administration → Integrations**, Bitbucket showed **Configured**. Claude persisted **Off** across a reload, then persisted its original **On** value after saving and reloading again. The local Claude Desktop version was `18.35363.2`.

The temporary `spec016-walkthrough` branch of the Bitbucket fixture was created from `main` (`9689a35`). Commit `b5f83b3` adds the bounded browser delay, a required `postStartCommand` and the `SHIFTBOX_TERMINAL_CHECK=spec016` setting. The native walkthrough uses the locally built T020 helper. The previously installed bundle and four mounted installer images pointed at `rc7.shiftbox.dev`. The previous helper state was moved aside, the old volumes were ejected, and the verified candidate was reinstalled and started from Applications. A loopback preflight for the selected origin returned HTTP 204. The former origin returned HTTP 403.

The developer reported pairing the candidate helper. Before launch, inventory showed zero workspaces. Commit `0e649c8` on the same temporary branch adds `.devcontainer/spec016-default/devcontainer.json` for a fresh default required hook, a later optional hook and an unavailable extension.

The candidate guest AMI `ami-071b1d9db0fefb908` has encrypted snapshot `snap-0553583f406691dc2` and guest-agent SHA-256 `68252bbd48cd183497bb1da3ba0679ef4b43ebe6fe9f28345cdeba8665bda85d`. The guest reports `v1.0.0-rc.8` for protocol compatibility. The UI validated family `spec016-walkthrough`, release `dev-20261207003430-0c97717a8376`. Canary `i-040d248acfaeefb5c` and Packer builder `i-05264a8fb8fb052bd` terminated. The private builder stack and temporary staging bucket were deleted. The committed resource profile used `t3.medium` and a 32 GiB disk. Project revision 2 selected the fixture branch and this candidate profile.

Fresh workspace `spec016-fresh` (`0cf24c11-da5f-4d6d-9b69-09a0c40459be`) provisioned with operation `b739024e-4429-4247-9818-58811c6597b3` on instance `i-073d866375c0d581b`, using the candidate AMI. A single **Wait for Claude Code** request in detail showed pending while inventory stayed passive. Inventory and detail both showed SSH and Claude **Available** while VS Code was **Starting**. The paired alias `shiftbox-spec016-fresh` returned `vscode` and `/workspaces/project`. A marker in the retained developer home contained `spec016-retained`. After the bounded delay, the workbench reached **Ready** and the browser verification step showed **Completed after timeout**. The first integrated bash terminal printed `spec016` for `printenv SHIFTBOX_TERMINAL_CHECK`.

The developer confirmed that the single fresh-launch click opened Claude Desktop. After the developer reported saving the requested README edit, the paired SSH alias still returned a clean checkout at commit `0e649c8`. The working-tree README and the Git object both hashed to `d52dd4969206b16a9190f49aa1b0d7b33a402b56`. The retained-home marker was present. The developer subsequently confirmed the Claude behavior and ended further live testing. The discrepancy was not investigated further, and no retained Claude resume was independently observed on this workspace.

Project revision 3 selected the default-gate fixture. Workspace `spec016-default-gate` (`e9184000-d3c9-4c2a-abb8-acc4cc85f470`) used provision operation `7617aa56-0752-4203-9363-eb4ff6971120` and instance `i-0d9b827c7d4a3a363`. All three routes showed **Starting** during the required hook. SSH returned the fixture checkout as `vscode` while the later setup hook was still running. After the optional setup failure, the three services showed **Available** with **Finish remaining setup hooks · Failed**. The detail page also displayed **Workspace launch failed**. Temporarily holding the browser socket produced **VS Code · Status unknown** in both views. An established SSH session and a new SSH connection continued to work. The socket was restored at 01:05:54 UTC and the browser service returned to **Available**.

Project revision 4 selected unmodified `main` with the candidate profile. The normal fresh launch of `spec016-normal` (`ef37a583-0d87-45ea-a620-640a4fee153e`) began at 01:04:50 UTC on December 7. At the first observation within 54 seconds, SSH and Claude were available while VS Code was starting. All three were available within 60 seconds. After manual stop completed, the saved SSH alias exited 255 and reported that the workspace had been manually stopped. One **Connect with SSH** click started the workspace. At 38 seconds the container was still starting. By the next observation at 88 seconds the SSH dialog displayed `ssh shiftbox-spec016-normal` and all services were available. The displayed command returned `vscode` and `/workspaces/project`. These are observation bounds.

The normal fresh provision operation was `7a7b5d91-9e33-466f-ab7c-615e8e1161a9` on `i-095cc634f7e031b24`. The normal SSH resume succeeded; its operation ID was not captured. The live reviewer account could browse the inventory and lifecycle actions without connection controls. The owner’s Connections panel showed zero active administrator grants. The authorized seed task could not be placed on the ECS host because its network interfaces were occupied. No grant was inserted. At the developer’s direction, testing ended before a replacement seed ran. Live grant revocation, the second-computer check and the remaining failure and retained-Claude permutations were waived. The corresponding automated results above are separate from the live observations.

The developer explicitly approved permanent deletion of all three fixture workspaces. The inventory returned to zero, and EC2 reported all three instances terminated. No volumes remained from the fixture AMI snapshot. The candidate AMI was retired in ShiftBox and deregistered in AWS. AWS confirmed zero matching AMIs and zero matching snapshots after deletion. All temporary grant and certificate-reader ECS task definitions were deregistered and submitted for deletion, with zero active revisions. The separate reviewer account was disabled. The temporary Bitbucket branch was removed, and project revision 5 restored `main`, `.devcontainer/devcontainer.json` and **Small**. The project catalog showed **Revision 5** and **Small** after reload. Historical project revisions prevented deletion of the **Spec 016 walkthrough** resource profile, so it was disabled. The shared `test` stack remained `UPDATE_COMPLETE`, with one desired and one running task each for `test-controller:2` and `test-postgres:1`.

## December 8 UI follow-up

The current UI shows the three service icons in both workspace views, including disabled icons during startup. Use **Start workspace** for retained resume, then select each service when its own probe passes. Check the tooltip for its state and reason. The original December 6 record above describes the earlier click-to-wait UI.

The test rollout reached controller revision `test-controller:6` after the probe icon and timeout changes. The lifecycle budgets tripled, and the service startup deadline moved from four to twelve minutes. The browser waits were deployed. Existing Local Helper installations need a rebuild to use the longer native waits.
