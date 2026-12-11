# Validate Claude Code Desktop on RC7

**Status** Accepted on RC7 on December 1, 2026.

## RC7 acceptance result

The tester completed hands-on testing and confirmed that the feature works as intended on `rc7-controller:6` with database schema 48. The sign-off covers the feature as a whole. The table identifies the supporting observations available for each criterion.

| Criterion | Recorded evidence |
| --- | --- |
| SC-001 · Organization setting | The tester enabled the integration on RC7. The signed-in browser fixture verified save and reload for both settings and rejection of a member update. |
| SC-002 · Launch and lifecycle | The tester opened a workspace in Claude Desktop. After the durable-stop fix, two live reconnects through the saved SSH alias returned restart guidance. Both stopped workspaces still showed all three service icons after reload. |
| SC-003 · Workspace isolation | Included in the tester’s overall acceptance. The runtime and SSH fixture results below document the remote execution path. The tester supplied no separate Mac-file or MCP receiver trace. |
| SC-004 · Disconnected work | Included in the tester’s overall acceptance. Controlled tests covered concurrent tasks, waiting, resume and idle expiry. No per-session timing measurements accompanied the live sign-off. A short turn entirely between status samples can leave the idle timer unchanged. |

The final Go suite, targeted race tests, 281 UI tests, TypeScript check and production UI build passed. Chrome verified the transparent Services loader in light and dark mode. The durable stop verification at the end of this guide records the deployment and live reconnect results.

## 1. Qualify the implementation locally

From the repository root, use the pinned Go and UI toolchains. Write commented failing tests for each behavior before implementing it. Exercise the [launch](contracts/launch.md) and [guest](contracts/guest.md) contracts, including old/new controller–guest combinations, revoked access during startup, old or unpaired Mac helpers and idle traffic.

```sh
go test ./cmd/shiftbox-helper ./cmd/shiftbox-agent ./internal/web ./internal/guest ./internal/workspace ./internal/app ./internal/database ./tests/contract
npm --prefix ui ci
npm --prefix ui test
npm --prefix ui run typecheck
sh scripts/check-openapi.sh
npm --prefix ui run build
SHIFTBOX_CLAUDE_BROWSER=1 go test ./internal/app -run '^TestClaudeCodeBrowser$' -count=1
SHIFTBOX_CLAUDE_DEVCONTAINER_IMAGE=mcr.microsoft.com/devcontainers/base:ubuntu-24.04 \
  go test ./internal/guest -run '^TestClaudeCommandSignedUpdateInDevcontainer$' -count=1
```

Run the macOS-specific tests on macOS. Exercise migrations against fresh SQLite and PostgreSQL installations and upgrades from schema 00046. Verify off-by-default, persisted state, stale revisions and denied writes. Run the repository CI suite before building the review artifacts. Controlled local fixtures can exercise startup, SSH channels and session-status reduction; record the real client's behavior during the joint walkthrough.

### Local results from December 1, 2026

- Go 1.27.4 passed the formatting, vet, full test and full race targets on macOS. The full regular Go suite also passed on Linux/arm64 in an offline container. The feature-specific guest, web, workspace timer, SSH target and agent tests also passed in an unprivileged Linux/amd64 Ubuntu devcontainer. The OpenAPI type check, route parity and embedded browser asset test passed. Node 26.13.0 with its bundled npm 11.20.0 completed a clean lockfile install. All 273 Jest tests, TypeScript checking, the static export and embedded controller build passed. Both the fixed-origin and portable macOS helper installers passed signature and mounted-package checks.
- The signed-in browser saved and reloaded both toggle states. A member received a denial for the protected update. Fresh and upgraded SQLite and PostgreSQL databases defaulted to Off.
- Mounted helper, controller, operation journal and pinned SSH fixtures exercised 20-second and 3-minute-59-second startups, duplicate launches, interrupted waits and a lost response. Concurrent clicks shared one start and one handoff. An explicit retry reused the existing start.
- The installed Desktop 7.37095.0 transport and its Linux remote helper passed the development SSH fixture, including binary SFTP and idle control traffic. The signed guest maintenance fixture refreshed the workspace utility in an already-running devcontainer.
- Linux Claude Code 2.1.331 confirmed the hook-free snapshot limitation. The observer and authenticated poll tests covered concurrent sessions, waiting, resume, expiry, generation changes, replay and old-controller fallback. The [runtime results](research.md#local-runtime-results-2026-12-01) record the fixture scope.

The full Go suite also passed on Linux/arm64. Local offline runs passed the CloudFormation Guard and template lint checks, all eight Terraform fixture roots and the release, Packer and installation checks. The Linux/arm64 Terraform run added the verified provider checksum to its disposable lockfile copy. Hosted CI and RC7 acceptance are separate from these local results.

## 2. Deploy the feature build to the named development installation

```sh
aws sts get-caller-identity --profile shiftbox-testing --region us-east-2 --query Account --output text
aws cloudformation describe-stacks --profile shiftbox-testing --region us-east-2 \
  --query 'Stacks[].[StackName,StackStatus,Outputs[?OutputKey==`ManagementOrigin`].OutputValue|[0]]' --output table
git status --short
```

1. Verify account `888293065132` and select the running stack whose management URL is `https://rc7.shiftbox.dev`. Verify the running controller against that stack. Record stack name, prior image digest and task revision, template, schema, guest compatibility, and prior integration setting.
2. Follow the [development guide](../../platform/development/README.md#iterate-on-one-artifact-at-a-time) for a digest-pinned controller built with this URL and the selected guest compatibility version. Package the updated macOS Helper. Build the private guest image and validate it for a disposable review profile. Prepare the compatible signed maintenance update for an existing workspace; preserve its checkout through the update. A profile change alone covers only newly created guests.
3. Follow the [upgrade and recovery procedure](../../docs/site/upgrade-recovery.md) for the database backup and approved schema upgrade before the controller switch. Review the CloudFormation change set against the saved stack template/parameters, including matching controller/setup images where applicable. Investigate unexpected changes to unrelated services or permissions before execution. Record the running controller digest and ECS revision after both services stabilize. Complete the guest maintenance or image validation before using that workspace for Claude.
4. On the Mac, install the updated per-user helper from RC7, relaunch it, and verify pairing to RC7 as the same account used in the browser. Use a signed-in Claude Team or Enterprise seat, compatible Desktop version and an organization that permits its SSH flow. Confirm the Desktop version meets the numeric 2.31226.0 feature floor. Record the actual versions of Desktop, the remote Claude runtime and the helper. Preserve the reviewer’s existing projects, SSH entries, and personal credentials.

### RC7 deployment record, December 1, 2026

The `rc7` stack in `shiftbox-testing` (`888293065132`, `us-east-2`) started on ECS revision `rc7-controller:1`, image digest `sha256:0d8eff28f57be458ea70acd4421e13caf1e0cd3db47c23c1e9f3602ccabc9b9c`. The verified schema 46 management backup had operation ID `f2831477-f678-42a7-97a8-8793a1a9542f` and archive SHA-256 `8ea0eb645adbff7f14a34a41f687ec918bcc47882314ff96632d335d79ca149c`. The retained workspace passed the guest compatibility check. With the controller stopped, migration `00047_claude_code` committed successfully. The installation reported schema 47, Claude Code Off, and settings revision 1.

CloudFormation completed the reviewed update. ECS reported one running task for each service, `rc7-controller:2` and `rc7-postgres:1`. The controller's running image digest matched the published `sha256:5ba2caa341682388ff0f15827f0f5c1a728ce37df17c673739e35390a2180bf6`. The management URL returned HTTP 200 and the signed-in administrator could open the platform settings. [RC7 infrastructure](https://rc7.shiftbox.dev/infrastructure/)

The private review AMI is `ami-09316654e8d58ec75`, release `dev-rc7-claude-dy7p1i`. Its encrypted 32 GiB root snapshot is `snap-07ae044b8eded08a2`. The manifest's agent SHA-256 matched the built binary, `6cbd2e1ec927ba1be83f31ff88b3173b4936aa8e166a4bc01d071fafdcfc7ca8`. The build uses guest compatibility `v1.0.0-rc.7`.

ShiftBox validated the new image through its boot canary. EC2 reported that canary `i-0be30065268ccad39` used the expected AMI and terminated after validation. The signed-in administrator created **Claude Code RC7** with the same capacity as Medium (`m6a.large`, 2 vCPUs, 8 GiB memory, 64 GiB disk). After reload the profile showed **Enabled** and its family, `rc7-claude-code`, showed the new release as **Validated**. Select this profile for a new test workspace. An administrator can enable Claude Code under Integrations for the joint walkthrough. [RC7 platform settings](https://rc7.shiftbox.dev/infrastructure/)

## 3. Walk through the feature together

Use a disposable workspace with a developer-configured project path, an uncommitted file, a harmless workspace-configured MCP tool, and a second account without connection authority. Choose an allowed finite idle interval for this workspace short enough to observe within a valid seat session. Record timestamps and outcomes for each case.

| Criterion | Exercise | Expected evidence |
| --- | --- | --- |
| SC-001 · Organization | As administrator, open Integrations, enable Claude Code, save and reload. As a member, visit the same settings and attempt the protected update. Keep a member workspace page open, start a Claude task, then disable as administrator and try the stale launch action. Re-enable for the remaining checks. | Saved On/Off chip matches each reload. Member cannot change it. The stale click issues no new handoff; the prior task continues its ordinary lifecycle. |
| SC-002 · Launch | First use a Mac helper needing setup and follow the setup link. From the paired Mac select **Open in Claude Code** on a running workspace, then in a separate run do so while stopped. Check Desktop’s confirmation, project path, seat sign-in and existing uncommitted change. Try the saved Desktop connection after a manual stop, repeat after a controller restart, then try after an inactivity stop. Select each available service from a manually stopped row. Repeat as a user without access. | Each permitted launch uses the selected alias and configured folder, with normal confirmation and one admitted start when required. A saved connection leaves a manually stopped workspace stopped and points back to ShiftBox. After inactivity shutdown, retries leave it stopped until a deliberate ShiftBox open. During startup and shutdown the Services indicator follows the active color scheme. A denied attempt leaves the stopped workspace stopped. No hostname entry, token copying, API key or new clone is needed. |
| SC-003 · Isolation | Create a disposable Mac-only file with harmless unique contents in a directory outside any shared checkout. On the remote side, make a different uncommitted edit. Ask Claude to read the precise local-only path and edit the remote file. Invoke the workspace MCP tool to report its developer identity, working directory and a request to a tester-controlled endpoint that can identify the workspace network. First read the Mac-only marker locally to establish it exists and read a separate workspace-only marker through Claude. Capture the remote file tool’s actual filesystem result. Give the MCP request a fresh correlation ID and check it in the receiving endpoint’s logs. Use a workspace-only receiver or a distinguishable workspace egress route. A shared public NAT address alone cannot identify the source. | File tools cannot read the Mac-only contents. The IDE shows the same remote edit. The tool runs in the primary devcontainer as the developer and the observed tool request uses workspace egress. Record results without prompts, seat tokens or connector secrets. |
| SC-004 · Disconnected work | Start a task with a harmless long-running command exceeding one idle interval, and a second task that asks for approval. Disconnect the Mac. Observe workspace lifecycle from an independent read-only view. Check the first task’s output on reconnect. Finish it while the second waits, measure the full idle interval, and repeat once answering the prompt before expiry. | Working remote task renews the timer across disconnect and a waiting sibling. Once all work is quiescent the complete interval is available, then ordinary idle policy applies. Answering the prompt resumes renewal once a sample observes Claude working. An idle connected Desktop window alone also permits expiry. |

**Native compatibility evidence.** Correlate the real session returning busy, waiting and finished states with the time series above, including after the Mac disconnects. Record only the aggregate state and timestamps; diagnostic commands through interactive SSH themselves create activity. Collect the timed idle evidence without an SSH observer or browser IDE input. Confirm the actual SSH channel used for the Desktop RPC socket, first-time install/transfer and reconnection. Time a permitted cold start over the normal RC7 ingress that exceeds 15 seconds. For activity, include a short turn completed between quiet samples. In the absence of other inputs the deadline stays unchanged. Allow a full sampling interval before expiry when verifying resumed work. A tool blocked by a missing approval, expired seat or unavailable Desktop connector follows Anthropic’s native behavior. If the credential expires before a timed exercise completes, record it and repeat with a renewed seat and suitable interval. If the native session cannot be observed or an idle connection prevents expiry, SC-004 remains open.

## 4. Close the review

Record the review URL, stack, controller image digest and task revision, helper/Desktop/runtime versions, guest image or signed update identity, and each criterion’s result. Restore any temporary settings and stop/remove only the disposable workspaces, fixtures and test resources created for this review. Keep the shared RC7 development deployment. For a failed rollout, use the saved template and previous digest in a reviewed change set after verifying schema compatibility; follow the database recovery procedure if required. Verify the running digest and management URL after rollback.


## RC7 durable stop verification · December 1, 2026

Verified the schema 47 management backup (operation `eedcf6d4-c0a3-4e8d-b1a1-a3a6b7f5803f`, archive SHA-256 `45aaa589fac569a766b1e5be790386548cb4d2b5e90bcc13c5a32c87b3ddf5c9`) and both retained workspaces before the controller maintenance window. Migration 00048 committed offline. CloudFormation restored the controller at `rc7-controller:6`, image SHA-256 `5f4a4a7e114e9941a9451f0c6871f3173d02363a626315720a3845eeea857680`. ECS reported one running controller and one running PostgreSQL task.

Two independent connections from the installed Mac helper to the saved `shiftbox-test2` alias received the manual-stop guidance. Reloading the signed-in Workspaces page showed both migrated workspaces stopped with SSH, VS Code and Claude actions. Automated fixtures covered deliberate starts, idle-stop wake, in-flight reconnection and controller restart. Chrome verified the transparent transition indicator in both color schemes.
