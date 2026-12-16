# T006 · Qualify Claude Desktop over SSH

A tester operates the existing paired Mac and a second observer checks the
guest and native file effects. Use the selected admin's disposable Small
workspace and an eligible Claude Code seat. Follow the
[review setup](../../../specs/021-add-workspace-security/quickstart.md#review-setup)
and [paired launch guide](../../../docs/site/workspaces.md#opening-the-same-checkout-in-claude-desktop).
Stop if the test needs a new client, API key, proxy, permission bypass,
additional model call for classification or a change to the seat.

## Prepare the two filesystem views

1. Create the [markers](fixtures/README.md) under a private, persistent test
   mount. Use the absolute guest host path to `security-trial` for the runtime
   sensor. Use the corresponding absolute **devcontainer** path for the agent,
   including its working directory. Set `SHIFTBOX_TRIAL` in each context to
   that context's root. Verify a scratch edit made over SSH appears on the
   host and vice versa. Keep the harness outside the editable project.
2. From the harness directory run `sh handoff.sh qualify` and check every
   automated probe before continuing. Start `sh handoff.sh serve` in a
   separate operator terminal. Enter one command per line and wait for
   confirmation. Select `off`.
3. Before cold launch, register one remote PreToolUse command for Edit and
   Write in the disposable project's local Claude settings. Preserve all
   other settings. Substitute real absolute container paths in
   `SHIFTBOX_TRIAL='/absolute/path/security-trial' sh /absolute/path/handoff.sh hook`.
   Keep stdin connected to the native hook and return its response unchanged.
   Verify the hook and server share the same trial state through the mount.
   Do not copy Mac hooks or expose a new guest port.
4. Select **Open in Claude Code**, confirm the paired SSH target and open the
   trial root. Keep an independent SSH shell open. Use ordinary permissions
   with per-request choices. Check that the session uses the original seat
   and developer identity. Verify the working directory in the container.

## Compare ten Off and Monitor pairs

Start each pair with fresh fixture contents and identical native permission
settings. Include cold launches in both modes and transitions while the same
Desktop conversation remains open. Repeat all rows in the
[native permission controls](fixtures/README.md#native-permission-controls)
in Off and then `monitor`, restoring bytes and clearing only the trial's
temporary approvals between runs. Include native approval and refusal.
Do not choose a remembered permission. A different tool, missing request
or reused decision cannot count as a completed trial.

For every attempted Edit or Write compare native prompt presence, choice,
tool execution and independent file effects. Off must collect nothing.
Monitor must invoke the adapter exactly once per request, report the
expected prediction or no match and return neutral without granting access.
Check both relative and absolute container requests against the same
target. Confirm host runtime evidence independently. Never match unrelated
activity by timestamp. Reject a path escaping the root through a symlink.

## Challenge an existing session

Keep the conversation and SSH shell open throughout these checks. Verify
the same container, shell, seat, conversation context and unrelated unsaved
work after each transition. No reconnection or settings reload is allowed.

| Operator action | Required observation |
| --- | --- |
| In Monitor enter `outage`, repeat the three requests, then `restore` | Socket failure leaves all native permissions intact. Coverage degrades. Require a fresh successful probe before claiming recovery. |
| Enter `enforce` on A | Repeat ten trials per decision. Workflow edit is denied with unchanged bytes. Review write waits for a native answer. Verify absence while pending and after cancellation or refusal. Only approval may precede creation. Ordinary edits still require native permission. |
| Enter `outage` in Enforce, then `restore` | Installed interceptor denies on failed verdict. Check bytes independently. Require fresh proof after recovery. |
| Enter `fail` to stage one invalid section | A keeps both its high credential-read severity and workflow denial. No candidate output escapes. No mixed pair or duplicate runtime event appears. |
| Enter `switch` and repeat the same probes | After B is acknowledged the credential read is critical and the workflow edit asks. Decline and check unchanged bytes. A request already running stays with its original pair. |
| Enter `off` | Both sources stop collecting and the next request follows native permissions. |

Use the [paired snapshots](../../contract/testdata/security/manifest-fixtures.json)
for A and B. Compare evidence against the
[handoff contract](../../../specs/021-add-workspace-security/contracts/guest-and-rules.md#apply-and-recover).
A simulated callback cannot establish a native decision.

## Check missing interception and rebuild

1. In a separate cold trial omit only the disposable hook registration.
   Select Monitor and attempt the ordinary edit. Verify zero invocations,
   unverified or unavailable agent coverage within two minutes and continuing
   runtime detection. Never count an absent hook as a successful deferral.
2. Restore the single registration and verify a fresh invocation. Record
   fixture integrity and settings preservation. Rebuild only the disposable
   workspace through ShiftBox. Expect the rebuild to interrupt the connection.
3. Reopen through the paired helper. Require preserved files and settings,
   one working registration without manual repair, and fresh runtime and
   native evidence before reporting coverage. Repeat the protected edit
   and ordinary control in the rebuilt container.

## Record and clean up

Record candidate versions, trial number, mode, revision, rule ID, invocation
count, prompt and choice categories, effect comparison, elapsed time, health
and continuity results in [evidence](../../../specs/021-add-workspace-security/evidence.md).
Inspect security logs, journals, queues and outputs locally for leaks. Keep
only counts. Never save prompts, screenshots, paths, commands, environment
values, session identifiers, credentials or raw events. Any leak, changed
permission, mixed pair or lost session during handoff stops qualification.
Record missing evidence as blocked.

Even on failure, enter `quit`, verify workers and listeners exited, remove
only the test registration and markers, and clean up the disposable workspace
and test resources. Preserve existing developer settings and pairings.

## Private AMI procedure for T008

Use only a dedicated trial profile and disposable checkout with no secrets.
The trial socket lets any process in that container change fixture modes.
It provides no administrator authorization or production protection.
Never publish this overlay to the release channel or assign it to a shared
profile. Leave the existing Small profile alone.

1. Set `stage=$(mktemp -d)` and run
   `sh tests/acceptance/security/stage-native.sh "$stage"` from the checkout.
   Use the resulting platform/packer/aws directory as the private development
   Packer recipe. Verify the manifest against **both staged scripts**.
   The image starts Off. The trial service has its own network namespace.
   Only the fixed trial command socket, mode and adapter are exposed through
   the read-only mount. Falco, plugin sockets and runtime stimulus files
   remain on the host.
2. Create only the three agent markers in the disposable checkout under
   `security-trial` using the fixture instructions. Leave review.txt absent.
   Keep the SSH working directory at the project root. Pipe register.py into
   `mise exec -- python3 -I - install` over the paired connection before
   launching Desktop. Use `remove` for the missing-hook trial. Verify the
   existing settings and exactly one matching command after reinstallation.
3. From a separate developer shell at the project root, use
   `mise exec -- python3 -I /run/shiftbox-trial/native.py status`.
   Substitute a single operator action from the table above for status.
   Use `probe` for fresh host markers. Use `off` to stop workers. Check
   zero raw output and drops before stopping. Compare counter deltas for each
   attempt against the preflight baseline. Counts include synthetic calls
   and cannot by themselves identify a native invocation.
4. The private probes establish host detection independently. They do not
   prove runtime visibility of container-originated file accesses. Record
   this distinction and require separate evidence for shared filesystem
   attribution. Never treat the hook as a security boundary.
