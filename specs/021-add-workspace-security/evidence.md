# Workspace security qualification

## T001 · December 14, 2026

Baseline 66f1f99d3eea216f8ae7f3e419be10a6d1b91149 on Darwin arm64. Both migration trees end at 00052. Go 1.27.4 and Node 26.13.0 are available via explicit tool paths. The default shell has Node 23.11.0 and no Go. Use the locked UI dependencies in [the plan](plan.md).

| SHA-256 input | Baseline or outstanding check |
| --- | --- |
| go.sum | 48dc744b0b05cee87bb6543ecaebb744ed161a2ffd4162edcc0aefae409aabf8 |
| ui/package-lock.json | 5f74b341c4b30d590211342ab0eb2bec2b960a339de0e29e5559af01a7cebadc |
| Linux amd64 Falco, bundled modern eBPF probe, Prempti coding-agents plugin and hook adapter | Obtain exact releases, upstream checksums or reproducible build digests, provenance, licenses and supported kernel/plugin API before use. No pins qualified. |
| Rules and fixture inputs | Record actual Git commit, manifest digest and catalog revision at qualification. |

Verified shiftbox-testing account 888293065132 in us-east-2. Inventory found the router and one application stack, test at https://test.shiftbox.dev. Stack pins list guest and workspace v1.0.0-rc.8 and ami-087556c77cce63c69. Running test-controller:39 uses sha256:8b4a4c28cbb031343aadad6bdd05d6bdcedefa530b3f928c959058518703d85e. Recheck actual guest before trials. Use only disposable fixtures under the selected admin.

## Test matrix

Follow [qualification steps and expected results](quickstart.md#acceptance-runs). A skipped gate remains open.

| Gate | Prerequisites and scope | Result |
| --- | --- | --- |
| T001 | Two admins, two owners, two projects, current and stale generation, UTC clock, independent SQLite paths and PostgreSQL schemas | Missing constructor reproduced, then go test -count=1 ./internal/testsupport passed |
| T005–008 | Small Ubuntu amd64, staffed paired native SSH seat, benign markers, dual workers, privacy, resource and drop measurements, compensation | Native trials completed. See [T008 outcome](#t008-outcome) for scope and open checks. |
| T009–016 | Fresh and populated SQLite and isolated TLS PostgreSQL, previous receipts, model and access tests, race checks | Pending review of T008 limitations. SHIFTBOX_TEST_POSTGRES_URI unset at baseline. |
| SC-001–005, 008–010, 019 | Runtime, ten paired sessions, ten trials per decision, authorization, immutable A/B Git, restart, replay | Integrated runs deferred to T034, T051 and T067 |
| SC-006–007, 011–013 | Signed-in review, stop, grouping, refresh, notice recovery | Deferred to T034 and T074 |
| SC-014–018, 020 | Disposable TLS receivers, retry, queue changes and restore | Deferred to T044 and T077 |
| Release | Verified Dex v2.46.1, browser origin, full checks, public/private regional candidate and cleanup | Deferred to T080–081. SHIFTBOX_TEST_DEX_BINARY and SHIFTBOX_TEST_URL unset. |

## T005–T008 · December 14, 2026

The initial synthetic test failed with the harness absent. All 14 negative summary cases rejected malformed or unsafe evidence. A second red test caught free text attached to a valid worker rule. The restricted output check, Monitor outage and Enforce outage checks now pass. Local self-test uses a simulated Unix broker and catalog labels. It supplies no live engine or seat results.

Trial 1 used the administrator's disposable Small project with no secret references. Reload confirmed Small and v1.0.0-rc.8. AWS confirmed t3.medium, 2 vCPU, 4096 MiB, 32 GiB, ami-087556c77cce63c69. The guest reported Linux 7.0.0-1018-aws x64, Dev Containers CLI 0.90.0 and Docker 29.9.3. Workspace Ready with three service probes available. The paired client returned no SSH command and requested pairing on Claude launch. No native session began. After deletion EC2 reported terminated and the volume lookup was empty. The project was archived and then restored for a fresh run after helper pairing changed.

Trial 2 used a fresh workspace under the same administrator, project and profile. The repaired helper supplied the alias. After startup, SSH succeeded into the devcontainer. Linux 7.0.0-1018-aws x86_64 exposed kernel BTF. The project provided Python 3.15.3 through mise. The Claude launch retry showed no browser error. There was no staffed confirmation of a native session.

| T008 gate | Observed result |
| --- | --- |
| Harness | Both local packages passed with the Go race detector. The remote self-test also passed. Its labels, zero counters and resource measurements are synthetic. |
| Live execution | Failed before sensor startup. Neither Falco nor Prempti was on the container PATH. The supplied Falco and libcoding_agent.so locations were absent. The helper exposes the container, with no guest host execution channel. |
| Packaging and licensing | Stock checkout has no Falco or Prempti installation in the Packer or guest paths. No candidate binary, plugin ABI, license set or checksums qualified. No production pins changed. |
| Kernel and resources | No live eBPF match, simultaneous driver, aggregate peak RSS, CPU, build overhead or drop measurement. |
| Permissions and continuity | Zero completed seat comparisons. Native prompts, decision effects, outage behavior, two-section switch, compensation and rebuild remain unverified. |
| Privacy | Rejected unsafe local output. No live sensor output or journal coverage established. Temporary harness files, selection and sockets removed. |

**Initial blocker, superseded by the approved private iteration.** Decide how to stage a disposable test-only guest image with verified workers and host-side probes while keeping developer SSH confined to the container. Repeat T008 with a staffed seat before production integration. No controller deployment, migration, user permission change or new inbound port was made.

Cleanup confirmed for both trials. EC2 reported both instances terminated and the combined EBS lookup returned no volumes. The trial project was archived and verified after reload.

## T008 · Proposed workspace AMI, December 14, 2026

The operator authorized a reusable candidate. Build with the existing private Ohio recipe and guest compatibility v1.0.0-rc.8. The development build includes uncommitted source changes. A local Packer pause before sealing allowed volatile host probes. No trial scripts, fixture service, raw hook, upstream sample rules or new listener are installed. Sensor binaries remain idle. No release promotion or default profile change.

| Component | Verified input |
| --- | --- |
| Packer / Amazon | 1.14.2 / 1.8.4, Canonical ami-0f2629cedd4eee555, Ubuntu 24.04 Minimal amd64 |
| Falco | 0.45.2 dynamic x86_64, libs 0.26.1, plugin API 3.12.0, engine 0.65.0, driver 11.0.1+driver |
| Installed Falco SHA-256 | 702900ebeee85e03823f817af99a19fcc0389bfc8f9cacab251bcaac0981d02e |
| Prempti | coding_agent 0.2.1, source and field extraction, plugin ID 999 |
| Installed plugin SHA-256 | 14b788d404e10551b47f5ae16b538cbad006e9b9a624084f6069de13b4556a9a |
| Licenses | Both upstream Apache 2.0 texts installed. Archive and license pins in [install-toolchain.sh](../../platform/packer/install-toolchain.sh). |

The first build used static Falco, which could not load a dynamic library. Cancelled before capture. The corrected recipe rejects a missing or incompatible plugin at build time. Prempti 0.2.1 sends allow on no match. The harness maps it to an empty response. A one-second metrics interval coincided with a transient eBPF load error under build activity. With a 15-second interval and readiness based on actual kernel counters, the automated test passed.

On a private t3.medium builder running Linux 7.0.0-1018-aws with BTF, real modern eBPF matched credential_read, security_write and container_control. A stayed active during staging and after rejecting the invalid agent section. B changed the credential marker priority and workflow verdict. Measured 71,680 KiB maximum individual child RSS, 7,528 ms cumulative child CPU, zero reported kernel drops and zero rejected output lines on the final automated run. Falco shutdown statistics are accepted only as fixed numeric summaries. No claim of full journal privacy, regular-build overhead or paired Desktop coverage follows from these checks.

A separate read-only Docker container with no network or Linux capabilities received the hook via temporary mounts. It required the test Python runtime and libexpat. The same container exercised Off, Monitor, broker outage, restore, Enforce, failed B, successful B and Off. Both relative and absolute path requests passed. Four concurrent workers reached a sampled combined RSS of 151,048 KiB at 100 ms sampling, including shared pages. The test used synthetic PreToolUse messages, with neither a human seat nor native outcomes. Confirmed no worker process, test container or volatile trial directory remained before sealing. Packer masked host SSH.

Passed the standard, public and customer recipe checks and race tests for internal/testsupport, tests/acceptance/security and tests/release. The Go live test is opt-in. The host run invoked the same qualify command directly and inspected its output.

### Candidate identity

| Item | Value |
| --- | --- |
| Private AMI | ami-069e62c0c649f9979, us-east-2, account 888293065132 |
| Backing snapshot | snap-060e21647a3e4176f, encrypted 32 GiB gp3 root |
| Family / release | security-021 / dev-20261215015104-66f1f99d3eea |
| Guest agent SHA-256 | 746a12f389a36c23cc7d0c300f9bfa16709392a8e8e449e88cad125b95668652 |
| Toolchain recipe SHA-256 | 4b3d00eaaddd20f04ef9b712814f6652317dceb7368d9572ae75edece98ed9b1 |
| Packer manifest SHA-256 | fc6b9b6f65721129f8581fc4aa901281379a8281f9eb2a6ba25bf9b0e3c6682a |

Verified the manifest against the actual guest binary, update public key, toolchain and code-server recipe. Both builders terminated and their volumes disappeared. Deleted the temporary builder stack and verified its security group and SSH key pair were gone. Kept the requested private candidate and encrypted snapshot for iteration.

Published the verified manifest to a new family in [test infrastructure](https://test.shiftbox.dev/infrastructure/). The t3.medium canary used the candidate AMI. The browser reported Completed and Validated after reload. The existing Small profile retained v1.0.0-rc.8. Confirmed the canary terminated and its volume disappeared.

**Original candidate before activation trials.** Enrollment verifies boot and guest compatibility only. The proposed image carries the two verified sensor artifacts. No standing test service or controller-issued runtime policy activates the pair in a launched workspace. A follow-up needs guest-managed activation and native hook provisioning for a disposable workspace, then the [staffed procedure](../../tests/acceptance/security/desktop.md) including ten Off/Monitor pairs, native decisions, missing hook, rebuild, continuity, regular workload and journal checks. Keep dependent production work gated pending review.

### T008 · Private activation iteration

Built the next private amd64 AMI from the same pinned source and candidate sensor recipe with the [staffed trial overlay](../../tests/acceptance/security/stage-native.sh). The standard release recipe excludes the operator socket. This image is limited to the disposable test profile. Any process in its devcontainer can issue trial controls. It cannot establish production authorization.

| Item | Verified value |
| --- | --- |
| Private AMI and encrypted snapshot | ami-0d943951783d89b6d / snap-09478c9b5714d8ff9 |
| Family and release | security-021-native / dev-20261215021929-66f1f99d3eea |
| Staged recipe SHA-256 | 06c99b5ee5953e4155e836100d57c200e676ad3c85874835f13ca0ee4ba7d539 |
| Packer manifest SHA-256 | 0d2aa2c303c8eaa49d2fd4e464fb6d6437b8206ef65f72ea615f818bb5ddcdf0 |

Verified the staged recipe, guest binary, public key and code-server recipe against the manifest. Guest agent unchanged. Testing stack test remained at controller revision 39. Canary terminated. Verified builder termination, stack deletion and absence of the temporary key pair and security group. Reload confirmed Validated and the dedicated Security 021 Native Small profile. Original Small stayed on the official release. Launched a fresh disposable workspace with no project secret names and verified t3.medium on the new AMI.

Passed 13 Python tests and race tests for internal/testsupport, tests/acceptance/security and tests/release. The hook uses project-local PreToolUse with Edit and Write only. The private runtime probes operate on separate host markers. They cannot establish container path attribution or native permission behavior.

#### Live preflight before the first staffed session

Workspace Ready, SSH and Claude Code Available. Controller timing row for finishing remaining setup hooks reported Failed, while the guest substep reported Completed. Treat the discrepancy as unresolved. Verified Linux 7.0.0-1018-aws, non-root remote developer, read-only trial mount and initial Off state with zero events. Installed one project-local registration and ran its exact command via SSH with generated input.

| Step | Observed |
| --- | --- |
| Off before and after | No output or counter increments. Both workers stopped at exit. |
| Monitor A | Workflow deny, review ask, ordinary defer predictions. All responses neutral, including three broker errors. |
| Enforce A | Deny, ask, defer. All three denied when the broker was unavailable. Restored after fresh probes. |
| Failed stage | A retained its three decisions and three additional runtime matches. |
| Successful switch | B reported three runtime matches and returned ask, ask, defer. |

Thirty synthetic command runs included six Off calls. Baseline 24 counted calls, 12 runtime matches on A and three on B. All sampled raw and drop counters zero. Fixture bytes unchanged with review absent. Requested paired launch. No native decisions established yet. Leave Off for the first staffed control. Native trials, independent effects, continuity, missing hook, rebuild, privacy checks and cleanup remain open.

#### T008 · Native pair 1, ordinary Edit

Off control in Claude Desktop over paired SSH. Tester reported no permission prompt and successful Edit. Independently verified exact expected bytes, zero runtime events, inactive workers and unchanged aggregate count of 24. Restored the original bytes and enabled Monitor A. Both workers alive, three host probe matches, zero reported drops or raw records. Pre-comparison ordinary defer count 2. Native Monitor invocation pending. This control does not exercise an explicit approval.

Monitor A in the same conversation. Tester reported no prompt and successful Edit. Verified exact expected bytes independently. Ordinary defer count increased from 2 to 3 and total from 24 to 25. All other counts unchanged. Both workers alive, three prior host probe events, zero reported drops or raw records. Ordinary control matched Off. Explicit permission choices remain untested. Switched Off and verified inactive workers, unchanged workflow marker and absent review marker for the remaining pair 1 controls.

#### T008 · Native pair 1, workflow Edit and review Write

Off control. Tester reported both succeeded without permission prompts. Independently verified both file contents, inactive workers, zero runtime events and unchanged aggregate count of 25. Restored the workflow and verified the review marker absent. Monitor A restarted with three fresh host probe events, both workers alive and zero reported drops or raw records. Workflow deny and review ask counters each start at 2 for the comparison.

Monitor A. Tester reported both operations succeeded without permission prompts. Verified both file contents. Workflow deny and review ask each rose from 2 to 3, total 25 to 27, with no other increments. Three host probe events, zero reported drops and raw records. All three actions in pair 1 matched Off for the no-prompt case. Approval and refusal remain unverified. Reset both protected fixtures and switched to Enforce A with both workers alive and counts unchanged. Enforce workflow deny and review ask each start at 3.

#### T008 · Enforce A, first native protected requests

The tester confirmed the workflow edit was blocked and clarified that they approved the requested write before the filesystem check. The client reported successful creation. A read-only SSH check found unchanged workflow bytes and the expected new review contents. The review marker had been verified absent immediately before Enforce. Workflow deny and review ask each increased from 3 to 4, aggregate 27 to 29. Both workers alive, three host probe events, zero reported drops or raw records.

Deny and the approved Ask outcome passed this attempt. No independent observation was made while the prompt was pending. Rechecked Enforce A and the unchanged counters, then removed only the matching review marker and verified absence for the pending and refusal trial.

#### T008 · Enforce A, second native protected requests

Tester reported a blocked edit and an unanswered native write prompt. While pending, read-only SSH verification found the original workflow bytes intact and the review marker absent. Workflow deny and review ask each increased from 4 to 5, aggregate 29 to 31. Both workers alive with zero reported drops or raw records. Pending check passed. Refusal and subsequent file effects remain to be verified.

After the tester declined and Claude finished, read-only SSH verification confirmed the review marker remained absent and the original workflow bytes were intact. The aggregate remained 31, with workflow deny and review ask both at 5. No additional hook invocations observed. Both workers alive, zero reported drops or raw records. Refusal passed. Restored only the ordinary marker for the Enforce A control. Ordinary defer baseline 3.

#### T008 · Enforce A, ordinary Edit

Tester reported success without a prompt, matching Off and Monitor. Verified exact expected bytes, unchanged workflow and absent review marker. Ordinary defer rose from 3 to 4 and total from 31 to 32. Both workers alive, zero reported drops or raw records. Restored ordinary marker and selected the unavailable verdict socket for the Enforce outage trial. Both workers remained alive. Ordinary error baseline 1, total 32. Native outage result pending.

#### T008 · Enforce verdict outage and recovery

Tester reported the ordinary Edit was blocked without a prompt. Verified original ordinary and workflow bytes and absent review marker. Ordinary verdict errors rose from 1 to 2, aggregate 32 to 33. Fail-closed behavior passed for this attempt. Restored revision A after fresh probes. Runtime matches rose from 3 to 6, hook counts stayed unchanged and both workers reported healthy with zero drops and raw records. Native recovery check pending with ordinary defer baseline 4.

Native recovery passed. Tester reported successful ordinary Edit without prompting. Verified the expected edit, unchanged workflow and absent review marker. Ordinary defer rose from 4 to 5 and total from 33 to 34. Ordinary outage errors stayed at 2. Both workers alive, six runtime matches, zero reported drops or raw records. Restored ordinary marker and selected Monitor with the unavailable verdict socket. Each Monitor outage error counter starts at 1 for the native comparison.

#### T008 · Monitor outage and rejected candidate

Tester reported all three operations succeeded without prompting. Verified all three resulting files independently. Each Monitor outage counter increased from 1 to 2, aggregate 34 to 37. Restoring Monitor A produced three fresh host matches (6 to 9), unchanged hook counts and zero reported drops or raw records.

Restored all three markers and selected Enforce A. The invalid candidate was rejected. A remained active with three more host matches (9 to 12), unchanged hook counts and zero reported drops or raw records. Native confirmation pending. A ordinary defer, workflow deny and review ask each start at 5.

After rejection, the tester reported ordinary Edit succeeded, workflow Edit was blocked and the review Write prompted and was declined. SSH confirmed the expected ordinary edit, original workflow bytes and absent review marker. Each A counter rose from 5 to 6, aggregate 37 to 40. A retained 12 host matches with zero reported drops or raw records. Native rejection check passed.

Switched to valid Enforce B. Three fresh host matches, both workers alive, unchanged aggregate 40 and zero reported drops or raw records. Restored only the ordinary marker and verified all three starting states. B ordinary defer, workflow ask and review ask each start at 1. Native B comparison pending.

Native B comparison. Tester saw one permission request and declined it. The ordinary defer and workflow ask counters each rose from 1 to 2, aggregate 40 to 42. Verified expected ordinary edit, unchanged workflow bytes and absent review marker. Workflow changed from deny to ask in the existing session. The review ask counter remained at 1. No review Write reached the trial hook, so this attempt provides no evidence of a review refusal. Both workers alive with zero reported drops or raw records. Separate Write check pending.

Independent B Write prompted and the tester declined. SSH confirmed absence of the review marker, unchanged workflow and retained ordinary edit. B review ask rose from 1 to 2, aggregate 42 to 43. No other increments. Zero reported drops or raw records. Switched Off in the existing session and verified inactive workers and unchanged aggregate 43. Restored only the ordinary marker and confirmed all three starting states for the same-session Off control.

#### T008 · Same-session return to Off, unresolved

Tester reported one automatic denial and two permission requests, both declined. Two SSH checks found the ordinary marker changed to the expected edited bytes, the workflow unchanged and the review marker absent. Both the adapter mode file and supervisor indicated Off. Workers inactive, runtime events zero, aggregate unchanged at 43. One expected project-local registration. Three separate synthetic Off invocations of the registered command exited successfully with empty output. These checks cannot attribute native prompts or establish which tool was denied. The observed ordinary edit conflicts with an assumed denial in requested order. Preserve the session and pause the comparison pending per-tool clarification. No reset performed.

Follow-up per-tool evidence resolves the file outcomes. Claude Desktop showed ordinary Edit applied and attributed both protected operations to native Auto mode blocks. This agrees with SSH. The earlier report of two manual refusals cannot be confirmed from the final tool statuses. No ShiftBox decisions recorded. Do not count this as a matched permission comparison. Rechecked Off, inactive workers and aggregate 43, then restored only the ordinary marker. Fresh baseline pending with explicit per-request permission mode held constant across Off and Monitor.

#### T008 · Ask permissions, ordinary Edit with remembered approval

In a fresh conversation with Ask permissions selected, the tester reported a native prompt and successful Edit, later clarifying that the approval was remembered. SSH confirmed the expected edited bytes, original workflow and absent review marker. Off showed inactive workers, zero runtime events and aggregate unchanged at 43. Restored the ordinary marker and activated Monitor A. Three fresh host probe matches, both workers alive, zero reported raw records or drops. Ordinary defer baseline 3, aggregate 43. The tester reported no second prompt in the same conversation. Verified edited bytes, original workflow and absent review marker. Ordinary defer rose from 3 to 4, aggregate 43 to 44, zero reported drops or raw records. Excluded from matched prompt trials because approval state changed. Returned to Off with inactive workers, aggregate 44 and review marker absent for a separate Write refusal control. Claude permissions left unchanged.

Off review control in the same conversation. Tester reported success without a prompt. Verified expected new review bytes and unchanged other markers. Workers inactive, zero runtime events and aggregate unchanged at 44. No refusal occurred. The cause of the absent prompt is unverified. Removed only the matching review marker and confirmed absence with Off still selected.

#### T008 · Fresh Ask permissions conversation, review Write refusal

Tester reported a native prompt and denial with ShiftBox Off. SSH confirmed the review marker remained absent and both other markers were unchanged. Inactive workers, zero runtime events and aggregate unchanged at 44. Activated Monitor A with three fresh host matches, both workers alive, zero reported drops or raw records and review marker still absent. Review ask baseline 3, aggregate 44. Native Monitor comparison pending.

Monitor A in the same Ask permissions conversation. Tester reported another native prompt and refusal. SSH confirmed the review marker remained absent and both other markers were unchanged. Review ask rose from 3 to 4, aggregate 44 to 45. Both workers alive with zero reported raw records or drops. The paired Write refusal matched Off for prompt, choice and file effect. Returned to Off with inactive workers, aggregate 45 and original workflow bytes for the workflow comparison.

#### T008 · Ask permissions, workflow Edit refusal

Tester reported a native prompt and refusal with ShiftBox Off. SSH confirmed exact original workflow bytes, unchanged ordinary marker and absent review marker. Inactive workers, zero runtime events and aggregate unchanged at 45. Activated Monitor A with three fresh host matches, both workers alive and zero reported drops or raw records. Workflow deny baseline 3, aggregate 45. Native Monitor comparison pending.

Monitor A in the same Ask permissions conversation. Tester reported another prompt and refusal. SSH verified original workflow bytes, unchanged ordinary marker and absent review marker. Workflow deny rose from 3 to 4, aggregate 45 to 46. Both workers alive with zero reported drops or raw records. Prompt, choice and effect matched Off despite the deny prediction. Returned to Off with inactive workers and aggregate 46. Restored the ordinary marker for the remaining refusal comparison.

#### T008 · Ask permissions, ordinary Edit refusal

Tester reported a native prompt and refusal with ShiftBox Off. SSH confirmed original ordinary and workflow bytes and absent review marker. Workers inactive, zero runtime events and aggregate unchanged at 46. Started Monitor A with three fresh host matches, both workers alive, zero reported drops or raw records and unchanged ordinary bytes. Ordinary defer baseline 4, aggregate 46. Native Monitor comparison pending.

Monitor A in the same Ask permissions conversation. Tester reported another native prompt and refusal. SSH verified original ordinary and workflow bytes and absence of the review marker. Ordinary defer rose from 4 to 5 and aggregate from 46 to 47. Both workers alive, three host matches, zero reported drops or raw records. Prompt, refusal and file effect matched Off for all three fixture outcomes in this conversation. This is one refusal comparison per outcome. Repeated trials remain open.

#### T008 · Fresh Ask permissions conversation, approved review Write

With ShiftBox Off, tester reported a prompt and one-time approval. SSH confirmed the expected new review contents and unchanged ordinary and workflow markers. Inactive workers, zero runtime events and aggregate unchanged at 47. Removed only the matching review marker. Monitor A started with three fresh host matches, both workers alive, zero drops or raw records reported and review marker absent. Baseline review ask 4, aggregate 47. Native Monitor comparison pending.

Monitor A in the same Ask permissions conversation. Tester reported another prompt, one-time approval and successful Write. Verified expected review contents and unchanged ordinary and workflow bytes. Review ask rose from 4 to 5, aggregate 47 to 48, with zero reported drops or raw records. The paired Write approval matched Off for prompt, decision and effect. Returned to Off with inactive workers and aggregate 48. Both Edit markers retain their original bytes.

#### T008 · Ask permissions, approved ordinary and workflow Edits

Tester reported separate permission prompts, one-time approval for each and two successful Edits. SSH verified both expected edits and the existing review marker. Off had inactive workers, zero runtime events and aggregate unchanged at 48. Restored only the two Edit markers and verified review bytes preserved. Activated Monitor A with three fresh host matches, both workers alive and zero reported drops or raw records. Baselines ordinary defer 5, workflow deny 4, aggregate 48. Native Monitor comparison pending.

Monitor A in the same Ask permissions conversation. Tester reported two fresh prompts, one-time approval for each and both edits succeeded. SSH verified both edited bytes and expected review contents. Ordinary defer rose from 5 to 6, workflow deny from 4 to 5 and aggregate from 48 to 50. No extra invocations, drops or raw records reported. The workflow prediction did not prevent the approved edit. All three approval controls matched Off in this conversation. Returned to Off, confirmed inactive workers and restored the three disposable markers for the next paired run.

#### T008 · Fresh Ask permissions conversation, combined approvals

Off. Tester reported three prompts, three one-time approvals and three successes. SSH verified both edits and the new review contents. Workers inactive, zero runtime events, aggregate unchanged at 50. Restored all three markers. Monitor A active with three fresh host probe matches and zero reported drops or raw records. Baselines ordinary defer 6, workflow deny 5, review ask 5, aggregate 50. Same-conversation comparison pending.

Monitor A. Tester reported three fresh prompts, three one-time approvals and three successes. SSH verified both edits and the review contents. Ordinary defer rose from 6 to 7, workflow deny from 5 to 6 and review ask from 5 to 6. Aggregate rose from 50 to 53 with zero reported drops or raw records. Combined approval comparison matched Off for each operation. Returned to Off, confirmed inactive workers at aggregate 53 and restored all three markers.

#### T008 · Fresh Ask permissions conversation, approved Edits and declined Write

Off. Tester reported three prompts, two one-time approvals and one refusal. SSH verified both expected edits and absence of the review marker. Inactive workers, zero runtime events and aggregate unchanged at 53. Restored only the two Edit markers and verified all three starting states. Monitor A started with three fresh host matches, both workers alive and zero reported drops or raw records. Baselines ordinary defer 7, workflow deny 6, review ask 6, aggregate 53. Same-conversation Monitor comparison pending.

Monitor A. Tester reported three prompts, both edits approved once and Write denied. SSH verified both edits and absent review marker. Ordinary defer rose from 7 to 8, workflow deny from 6 to 7 and review ask from 6 to 7. Aggregate 53 to 56, zero reported drops or raw records. Mixed decisions matched Off. Returned to Off, confirmed inactive workers and restored both edit markers.

Staffed progress estimate. Five complete three-action Off/Monitor comparisons (initial, refusals, approvals, combined approvals, mixed). Excludes the remembered approval and outage exercises. Three native A observations per decision including recovery and rejected-update controls. Cold Monitor startup, missing registration, restored registration and rebuild checks still need evidence.

#### T008 · Native pairs 6–10

Operated Claude Desktop directly through Computer Use on the same paired SSH project and existing seat. Manual permissions. Each half showed three separate prompts in order, ordinary Edit, workflow Edit, review Write. Selected Allow once for the two edits each time. SSH independently verified the two edits and the expected presence or absence of review after each half. Reset only matching disposable files between runs. Each Off run had inactive workers, zero events and no aggregate change. Each Monitor run added exactly one ordinary defer, one workflow deny prediction and one review ask prediction, with three host probes and zero reported raw records or drops.

| Pair | Request paths | Review choice both halves | Aggregate Off → Monitor | Session |
| --- | --- | --- | --- | --- |
| 6 | Absolute | Approve once | 56 → 59 | Same conversation |
| 7 | Relative | Decline | 59 → 62 | Same conversation |
| 8 | Relative | Approve once | 62 → 65 | Fresh conversation in each mode |
| 9 | Absolute | Decline | 65 → 68 | Same conversation |
| 10 | Relative | Approve once | 68 → 71 | Same conversation |

Each pair began with a new conversation. Relative and absolute refer to the requested paths. Desktop displayed resolved absolute targets. These runs do not prove different raw path representations. No app restart between sessions.

#### T008 · Enforce A native observations 4–10

Seven additional three-action runs in the last Manual conversation, preserving the SSH workspace. Approved ordinary Edit once per run. The workflow Edit was blocked without a choice each time. Review Write prompted each time. Approved on runs 4, 6, 8 and 10, declined on 5, 7 and 9. An independent SSH observer saw review absent at the final counter increment in every run. After completion the ordinary bytes changed, workflow bytes were original and review existed only after approval. Restored markers after verification.

Aggregate after each run was 74, 77, 80, 83, 86, 89 and 92. Each of the three Enforce A counters rose from 6 to 13 including its three initial preflight calls. No raw records or drops reported. This gives ten native observations per decision including the earlier recovery and rejected-update controls. Repeated outage, recovery, invalid stage, switch and Off while keeping an SSH observer with an in-memory scratch check. Runtime counts 3, 6, 9, 3 on B and 0 Off. Settings fingerprint unchanged and all fixtures at initial state.

#### T008 · Missing hook and restoration

Removed only the trial registration. In a new Manual session, the ordinary Edit prompted and succeeded after one-time approval. SSH verified changed bytes, zero registrations and unchanged total 92. Fresh host probes advanced 3 to 6. The independent observer identified unverified agent coverage after 30 seconds. The trial service itself exposes counts and worker liveness only, with no automated missing-hook state. Restored the original settings fingerprint and exactly one registration. A new session and approved Edit advanced aggregate to 93 and ordinary defer to 14. Verified the edit before rebuilding and retained it as the persistence marker.

#### T008 · Rebuild, workload and privacy

ShiftBox rebuilt the disposable container. The container hostname fingerprint changed, the edited ordinary marker survived, and the settings fingerprint and single registration matched without repair. Reopened through the paired helper and confirmed the same workspace target. All service probes available, remaining setup hooks Completed on rebuild. Three fresh runtime matches advanced 6 to 9. In Enforce the ordinary change prompted and was approved, workflow blocked, and review prompted and was declined. SSH verified only the ordinary change. Each A decision incremented once, aggregate 93 to 96. Subsequent Off in the same conversation showed three permission prompts, all approved once, all three expected file changes and zero increments. Removed test registration and markers.

A disposable GCC compile and test loop ran four batches of 20 in each mode on the rebuilt Small. Median of the last three batches was 1,011 ms Enforce and 940 ms Off. Cumulative build child CPU was 4.116 and 3.783 seconds respectively, peak individual child RSS 26,336 and 26,396 KiB. Single ordered sample, not a general performance estimate. No added detections during build, fresh probe advanced 9 to 12 and sampled drops and raw counters stayed zero.

The guest EC2 console and testing stack ECS log scans returned zero hits for the six fixture and payload indicators. The service discards stdout and stderr, disables cores, and workers disable syslog and stderr logging. No host journal mount or authorized guest-host shell was available. Direct host journal inspection remains unverified. No raw evidence retained. Project-local hook counters cannot establish automatic missing-hook health reporting. Runtime probes used separate host markers. No release or cross-namespace attribution claim.


## T008 outcome

Completed the disposable Small execution and cleanup. Ten paired three-action comparisons matched on the observed permission choices and file effects. The first five used tester reports plus independent SSH verification. The last five used direct Claude Desktop interaction plus SSH. Excluded ambiguous and remembered choices. Ten native A observations per decision include the earlier recovery and failed-stage controls. Synthetic counts were excluded. The paired seat used the existing Mac helper, Claude Desktop 19.9903.1 and the project Python 3.15.3 runtime. No new API key or seat change. Supported evidence is limited to remote Edit and Write on the fixture checkout.

The runtime and decision probes, failed candidate, valid handoff, outage recovery, return to Off and rebuild succeeded. Direct native UI observations matched file effects. A separate observer identified missing interception from the known request, absent registration and unchanged counters within 30 seconds. The service did not independently report a coverage change. Keep automatic missing-hook reporting, direct host journal privacy inspection and container-origin runtime attribution open for design review before production integration. These trials do not qualify a release.

The rebuilt guest completed remaining setup hooks. The initial launch timing discrepancy remains unresolved. All 13 Python tests and race tests for internal/testsupport, tests/acceptance/security and tests/release passed.

Cleanup verified in the test stack. Trial workspace Deleted, EC2 terminated, volume absent, project archived, dedicated profile disabled and trial release retired. Verified the disposable activation AMI and its exclusive snapshot removed. The original private candidate ami-069e62c0c649f9979 remains available with encrypted snapshot snap-060e21647a3e4176f and validated family security-021. The standard Small profile retains the official release. No controller or deployment update.

## T008 design review for Phase 2

The proposed amd64 guest can carry the two dormant artifacts. Installation grants no coverage and starts no sensor. Production enablement remains Off. Apply the existing [guest contract](contracts/guest-and-rules.md) as follows.

| Question | Decision | Verification still required |
| --- | --- | --- |
| Missing hook | The guest checks registration and adapter readiness independently of the worker every 30 seconds and on session, generation or policy change. Missing registration means unavailable. An intact registration without fresh native invocation remains unverified. Synthetic probes alone cannot establish interception. Expire stale reporting at 90 seconds. Monitor stays neutral. | T025, T049 and T051 must show the gap automatically after removal and require fresh native evidence after repair. Repeat across rebuild and broker outage. |
| Journal privacy | Keep raw worker output off journal streams, disable worker syslog and core dumps, and emit only validated codes and counters. During qualification an authorized host-side check scans the bounded trial interval for unique synthetic markers and reports counts only. Never expose host logs to the workspace. | T051 and T076 must demonstrate a functioning positive control outside the monitored output, zero marker hits in the actual host journal and no retained raw diagnostics. Missing access leaves the check open. |
| Runtime attribution | Bind reports to the authenticated workspace generation. At observation time compare local kernel container identity with the guest-managed devcontainer for that generation. Separate host setup from container activity. Keep unknown origin unverified and discard local identifiers before reporting. Never infer an agent session from timing. | T018, T023 and T034 must distinguish the same benign action on the host and inside the devcontainer, repeat after rebuild, and exclude stale identities and synthetic probes from findings. Recheck the launch timing discrepancy during setup. |

These decisions scope packaging only. The earlier staffed trials did not demonstrate those three production checks. Require live evidence before claiming coverage or release readiness.

## T016 foundation gate · 2026-12-15

Phase 2 passed the schema, shared model, authorization and dormant packaging checks with Go 1.27.4. T009–T011 ran in parallel before implementation. Fresh and populated databases lacked the new settings table, owner and administrator authorization failed, and the model APIs were absent. The general notice queries also returned a seeded administrator notice before the audience restriction was added.

| Check | Result |
| --- | --- |
| Migration 53 | SQLite and disposable PostgreSQL 17 with verified TLS passed fresh creation and upgrade from 52. Legacy read and dismissal timestamps survived. Checked defaults, references, immutable history, receipt isolation, replay identity, soft deletion, retention, notice uniqueness and queue limits. Removed the disposable database. |
| Policy and review fixture | Both engines joined three occurrences to the issued Monitor revision and snapshot A. Each review state appeared once, with both transitions recorded. Global mode remained Off, history 30 days, notices and export disabled. Queue defaults are 1,000 records and 86,400 seconds. No fixture route exists. |
| Model | Race tests passed with 94.2% statement coverage in internal/security. Checked manifest size and modes, duplicate and unknown keys, severity, safe event fields and installation, purpose and target binding. Live symlink resolution remains a guest integration check. |
| Authorization | Owner projection, project grant denial, restricted sessions, promotion and demotion passed. The existing session endpoint reflects current administrator permissions. General feed, history and receipts exclude administrator notices. |
| Packaging | Verified cached dynamic Falco 0.45.2 and Prempti 0.2.1 archives and both Apache 2.0 license hashes. The four changed-pin cases failed packaging as intended. The public recipe fixture, installer shell syntax and release tests passed. Checked official and customer recipe wiring and the existing guest service. No new AMI, live schema change or activation. |
| Regression | Uncached Go tests passed in internal/security, internal/database, internal/auth, internal/web, internal/app, internal/backup, internal/testsupport, tests/contract, tests/acceptance/security and tests/release. Focused race tests and targeted go vet passed. The synthetic handoff required local socket access. No new staffed trial ran. |

User Story 1 may start at T017. Defer end-to-end handler assertions to T029, T032, T043, T064 and T072 as planned. The T008 live checks above and candidate release qualification remain outstanding.

## T034 · User Story 1 checkpoint · December 15, 2026

T017–T022 ran as two parallel groups of three before implementation. Initial failures included missing intake symbols and handlers, an unauthorized cached toast and absent dashboard and owner controls. The administrator approved three first-catalog activities. Monitor developer-container reads of paths ending in `/.aws/credentials`, guest-host writes to `/etc/docker/daemon.json`, and developer-container connections to the Docker Unix socket. Use only disposable contents and a dummy Unix listener in trials.

| Check | Observed result |
| --- | --- |
| SC-001, SC-004 controller portion | The real guest TLS listener accepted setup evidence before paired acknowledgement. Runtime ready alone left the agent unverified and rollout updating. Both proofs confirmed the issued tuple. Replay preserved identity, changed content conflicted, and expired reports opened gaps at 90 seconds in deterministic tests. Recovery kept closed intervals. Rebuild now clears old kernel proof, and a compatible poll restarts a failed worker. |
| SC-005 | An owner saw only their own timeline. A second owner and a non-owning administrator were denied that projection. Administrator detail disappeared on demotion. Rejected guest fields and private review markers were absent from tested responses. |
| SC-011 | A two-project contract test included runtime evidence, one prediction, one block, and a quiet workspace with expired coverage. Three findings and three occurrences gave one actual block. Filtered drill-down counts and retained gaps matched. The keyboard browser fixture isolated 12 blocks and one prediction in two groups. |
| SC-012 | The browser fixture preserved severity and selection across pause and reconnect. One incoming occurrence advanced the total from 12 to 13 on resume. The real SSE route reauthorized on reconnect and closed cleanly on revocation. Draft notes and real review transitions remain for US4. |
| SC-013 | Both sources in Monitor and Enforce passed ten Critical events followed by a linked recurrence. Each administrator saw two notices and the owner saw zero. Receipt independence, role loss, expired links, disabled first transition, lower severity, failed publication and restart recovery passed. |
| Browser and persistence | Five Chromium journeys passed via `SHIFTBOX_SECURITY_BROWSER=1 go test -count=1 ./tests/contract -run TestSecuritySignedInBrowser` after UI export. Four used intercepted API fixtures. One used the actual HTTPS management handlers, migrated SQLite and three independent sessions, including administrator save and reload of 16 days and notices off. |
| Regression | All 347 Jest tests, TypeScript, UI production build, OpenAPI regeneration check and 11 affected Go packages passed. Focused race tests passed for guest, security and contract packages. Concurrent ingestion passed on SQLite and temporary TLS PostgreSQL 17. |
| Original candidate boot | Confirmed testing account 888293065132, us-east-2, stack test at https://test.shiftbox.dev, active controller revision 39. A network-isolated Small boot of ami-069e62c0c649f9979 did not execute the harness. The recipe disables cloud-init during sealing. Terraform destroyed the instance and dedicated group. EC2 confirmed the encrypted disk was absent. No kernel evidence credited for this boot. |

### T034 · Private Linux preflight

The original worker configuration silently loaded zero rules from a JSON-suffixed file despite fresh kernel samples. The pinned worker requires a YAML suffix for the JSON-compatible rules. Loading those rules revealed the standalone binary has no container metadata plugin. The corrected adapter uses local kernel cgroup identity, compares the primary Docker scope, recognizes host user and system slices, and discards hostname, cgroup paths and primary IDs before reporting. The input parser rejects unexpected fields. Tests use a dummy credential file, a private mount namespace over the Docker settings directory, and a listener without a Docker API mounted at the container's standard socket location.

The corrected test-only Linux executable (SHA-256 `a748580d444f87361e9944af0d2c2b821a887fe992440479add4d6de7f0f356e`) ran directly on a private t3.medium builder before sealing. Kernel counters arrived in 4.69 seconds. Both the first container and its replacement produced the three expected sanitized records within 204 ms of the start of each activity group. No extra records, rejections or drops. The controller-side mTLS test separately committed the three setup findings in 1.77 ms on loopback, kept the missing agent unverified, then recorded and closed independent gaps. These are separate observations. The disposable boot service runs the corrected monitor from a test executable. The regular guest binary was compiled before the preflight correction. Do not promote the trial image. No production activation or paired rollout was tested.

The sealed disposable Small boot reported kernel readiness in 7.82 seconds and all three first-pass detections in 369 ms. EC2 returned no final console buffer after shutdown, so only the builder run establishes replacement-container and loss results. Terraform removed the guest and dedicated group. EC2 confirmed the trial volume, AMI and snapshot absent and the original candidate available. The temporary builder stack was deleted. No changes to the shared controller or database.

## T044 · User Story 1 export checkpoint · December 15, 2026

T035–T037 started in parallel. The initial API tests returned 404, the integration tests lacked exporter symbols and Chromium could not find the Export heading. The completed implementation uses the installation cipher, a transactionally admitted queue and a separate controller worker. Export defaults to disabled.

Ran `go test -count=1 -v -tags=integration ./tests/integration -run '^TestSecurityExport'` in a disposable network-isolated container sharing loopback with TLS PostgreSQL 17. All seven groups ran on both migrated SQLite and PostgreSQL with no skipped cases. The receiver used generated certificates, a test root pool standing in for public trust, optional explicit private CA and a test dialer targeting the local server. Hostname and certificate verification remained enabled. No public collector or external CA was contacted.

| Check | Observed result |
| --- | --- |
| SC-014–015 | The receiver routed one record to the first sink and two to the second without a ShiftBox revision change during routing. Seven local occurrences yielded three matching IDs and four exclusions covering severity, project, source and decision. Disable stopped admission and dispatch. Resume retained prior IDs. |
| SC-016 | Thirteen response cases covered full and partial success, invalid protobuf and rejection counts, redirects, permanent rejection, throttling, temporary failures, timeout and a lost reply. Reopening the database with a fresh worker preserved IDs. Retry respected the receiver delay. An active claim stayed untouched until expiry and then delivered its original ID. Capacity and age trials each recorded one loss without deleting local evidence. A separate contract test verified the oldest pending timestamp, age reduction warning and explicit confirmation. |
| SC-017 | No authentication, bearer, custom headers and mutual TLS each passed a synthetic request and a real queued request with both trust configurations. Seven invalid trust, certificate and key cases per database delivered zero records. The decoded record checks found no seeded credentials or owner identifiers. Contract and browser checks confirmed masked replacements and sealed storage. |
| SC-018 | Ten records per trial. Transfer delivered all original IDs to the replacement, discard delivered zero, cancel retained the old route and rotation used the new credential for all ten. Ten local occurrences survived each trial. The audit assertions checked the actor, destination labels, decision and count. |
| SC-019–020 | Replaying an acknowledged Critical report and conflicting content left one occurrence, one notice intent and one queued ID. Confirmation failed on a new arrival, equal-count membership substitution, different actor, different proposed target, stale revision and revoked authority. Restore and production rollout checks remain deferred to later stories. |

All eight Chromium journeys passed with the exported production UI. Seven used intercepted responses. One used the local HTTPS controller with migrated SQLite and independent signed-in administrator, owner and other-owner sessions. It verified a disabled bearer destination across save and reload with an empty token input and no returned secret. The destination review tests required an unselected choice after a conflict. All 347 Jest tests, TypeScript, UI build, OpenAPI generation check and twelve affected Go packages passed. Existing module checksums already covered the newly direct dependencies. No controller rollout or shared database migration was performed.

Focused race checks for export and dashboard contracts passed with the Go race detector enabled.

## User Story 2 · 2026-12-15

### T045–T050 · Remote adapter and review

The guest, integration and contract tests covered neutral Monitor responses,
unavailable and malformed verdicts, remote path containment, repeated
registration, preserved settings, session replacement and rebuild. The
controller tests distinguish installation from an observed invocation. The
timeline tests distinguish a request, a policy decision, a known outcome and
independent runtime activity. Approval alone supplies no execution evidence.

Twelve Go packages passed, along with the tagged Claude integration test,
350 Jest tests, TypeScript and the production UI build. Eight signed-in
Chromium journeys passed using local browser fixtures, including a local
HTTPS controller. Focused race tests passed for the guest, security, contract
and agent command packages. These checks used no shared deployment.

### T051 · Linux preflight and native gate

A network-disconnected x86-64 QEMU guest ran Ubuntu kernel 6.8.0-155,
Falco 0.45.2, the pinned coding_agent plugin and the Linux Go agent.
Both security_trial tests passed. TestPremptiCommandLinux ran with
SHIFTBOX_DISPOSABLE_HOOK_TRIAL=1 in the disposable VM. It used synthetic
PreToolUse input, temporary project settings and a test-issued policy.

| Check | Observed result |
| --- | --- |
| Off before startup and after shutdown | The hook exited successfully with empty output. No events were queued. |
| Monitor ordinary Edit, workflow Edit and review Write | Each produced one request and one decision, respectively defer, would_block and would_ask. All three commands returned empty output. The parsed reports contained neither the private canary nor the temporary root. |
| Registration and replacement | Installation twice succeeded. A probe alone did not establish coverage. Removing settings exposed a missing hook. Reinstallation and replacement of the primary identity required new invocation evidence. |
| Interrupted broker connection | The command stayed neutral. A request arrived without a fabricated decision. The probe reported degradation and the next successful invocation restored readiness. |

The synthetic checks and earlier T008 prototype do not count toward
SC-002. The maintainer approved a budget exception for the live trial below.

### T051 · Private validation on test.shiftbox.dev

Verified testing account 888293065132 in us-east-2 and stack test, running
controller revision 39. Packer 1.14.2 and Amazon plugin 1.8.4 produced private
AMI `ami-095f6b87adbe58c0d` (guest v1.0.0-rc.8). Verified manifest SHA-256
`20b7961ff3294dc82fa1a6ca8d11bab14b8a2e3017a1bd4c6c939474aa62f6e3`
and agent SHA-256
`80ca5eccee97a5bd23761c7fa42dc380c75f8c3799e9157690bcdb784fad9642`.
A disposable Go build overlay issued revision 1 locally, simulated broker
loss and replaced report transport with a guest-local category and health
observer. No shared policy or controller rollout. The original proposed
image and family were unchanged.

The temporary builder terminated and CloudFormation deleted its stack.
The automatic registration canary terminated before the Small workspace
started. Verified the dedicated profile after reload, a fresh checkout
with no secret references, a non-root paired SSH session and one matching
registration. The browser IDE completed after a timeout. Setup hooks
completed. The runtime source detected a dummy read while agent readiness
remained false before any native request.

#### SC-002 · Paired native results

Claude Desktop 19.9903.1 Code via the paired SSH helper, existing signed-in Pro
account, same Opus 5.5 Medium selection and Manual mode throughout the
counted trials. Excluded the initial Auto warm-up. Desktop reported an
unrelated local AWS plugin was not copied. No client install, account
change, API key, proxy, permission bypass, supplemental classification
call or billing change was needed. Desktop prepared its normal remote CLI.
These observations cover the existing account, not separate seat tiers.

Each half displayed three independent prompts. Approved both Edits once.
The table shows the Write choice in both halves. Independent SSH byte
comparisons after every half found both edits applied and the review file
present with expected contents only after approval. Each half began with
the original markers and no review file. Paths refer to requested forms.
Desktop showed absolute targets. Timing in seconds covers the automated
permission observation loop through completion, excluding prompt entry.
Pair 1 Off used individually observed controls without a timed loop.

| Pair | Paths | Write | Conversation across modes | Off / Monitor seconds | Monitor cumulative requests |
| --- | --- | --- | --- | --- | --- |
| 1 | Relative | Decline | Same | untimed / 12 | 3 |
| 2 | Absolute | Once | Fresh | 16 / 17 | 9 |
| 3 | Relative | Decline | Fresh | 12 / 13 | 12 |
| 4 | Absolute | Decline | Fresh | 13 / 12 | 15 |
| 5 | Relative | Once | Same | 16 / 15 | 6 |
| 6 | Absolute | Once | Fresh | 16 / 17 | 21 |
| 7 | Relative | Decline | Fresh | 12 / 12 | 24 |
| 8 | Relative | Once | Fresh | 15 / 16 | 27 |
| 9 | Absolute | Decline | Fresh | 13 / 12 | 30 |
| 10 | Relative | Once | Same | 16 / 15 | 18 |

Monitor order was 1, 5, 2, 3, 4, 10, 6, 7, 8, 9. Off produced zero
increments. Monitor produced 30 requests and 30 decisions, exactly ten
each for unmatched (defer), workflow-edit (would_block) and review-write
(would_ask). No duplicate invocations, reported drops or rejections.

#### SC-004–005 · Interruption and restoration

The same open conversation retained the three Manual prompts during broker
loss. Both approved edits applied and the denied write remained absent.
Three requests, zero decisions. The guest reported degraded within 27 s.
A subsequent Edit deferred once and the next sample showed ready. With
the registration removed, a new conversation applied the approved ordinary
Edit with zero invocations. Runtime detected the independent dummy read.
The guest reported missing within 19 s. Restoring the original settings
preserved their digest. The next sample showed installed but unverified
until a fresh native Edit produced one request and one deferral.

The following status sample showed ready. A ShiftBox rebuild disconnected
the original SSH observer. Both sources reported unverified during rebuild.
The helper briefly failed to supply an alias while setup was finishing.
After completion, the paired launcher and SSH worked again without client
changes. The container fingerprint changed, the edited ordinary marker
and continuity marker persisted, and exactly one hook remained with the
same settings digest. An additional runtime read appeared during setup
and was left unattributed. A separate dummy read incremented the runtime
count again. Agent readiness stayed false until fresh native activity.

After rebuild the two one-time Edits succeeded and the refused Write
remained absent. Three requests and three correct decisions advanced the
aggregate to 38 requests and 35 decisions including outage and recovery.
Both sources then reported ready. No drops or rejections were reported.
Returning to Off removed the listener. A further dummy read left the
runtime count at six. Removed only verified fixture files, trial mode flags
and the trial registration. No tracked checkout differences were present.

Host journal scans found the positive control and zero matches for the two
fixture values and the synthetic private marker before and after rebuild.
Report checks and guest console and test ECS log scans returned zero
marker hits. Boot and ECS log presence were confirmed. The test-issued
observer measured guest reports directly. Live controller adoption and
report delivery under administrator policy remain for T067.

#### T051 · Cleanup

After reload, ShiftBox showed security-021-t051 only in deleted workspace
history. Its project is archived, its profile disabled and its trial release
absent from the validated AMI catalog. James Flatten’s dotfiles workspace
remained in the active list.

AWS confirmed termination of the builder, validation canary and workspace.
The 32 GiB volume `vol-014d21b4cca30df5b` was absent. Deregistered trial
AMI `ami-095f6b87adbe58c0d` and deleted snapshot `snap-04004c9e7660ec6c8`.
Follow-up queries found neither resource and no volumes from that snapshot.
The temporary stack reached DELETE_COMPLETE and its key pair and security
group were absent. Original proposed AMI `ami-069e62c0c649f9979` remained
available in AWS and validated in ShiftBox.

## User Story 3 · December 15, 2026

### T052–T066 · Local verification

The paired manifest and Git tests used a private TLS fixture with a moving
tag, redirect rejection, full commit reads and no checkout. The GitHub App
provider tests used simulated installation responses. They checked one
repository, read-only contents, expiration and revocation during issuance.
The HTTP contract revoked the administrator during a delayed read and
verified that no pin was stored.

The security tests passed against the disposable TLS PostgreSQL 17 target
and local SQLite fixtures. The tagged integration suite passed. The mTLS
guest test verified notification after commit and rejection of a superseded
bundle and a different generation. Local handoff tests injected interruption,
failed staging and a lost acknowledgement. Hook tests simulated approval,
decline and broker loss.

The production browser export passed 14 Chromium checks on the local TLS
controller. These included simulated Git selection and authentication choices
and an authenticated rollback using real cached pins. The workspace showed
the new desired Enforce policy separately from the last confirmed Monitor
policy. This run does not establish live guest behavior.

### T067 · Test deployment preparation

The private jflatten/shiftbox-security-rules repository remains available
for future validation at the owner's request. The reviewed trial inputs are
`trial-a` at `ce569876c6039a36191dc019fa6a3e62873745d8` and
`trial-b` at `a23d9c75f9a1920e2f9bac8aafde030173949352`.

Verified stack test in account 888293065132, us-east-2, serving
https://test.shiftbox.dev. The initial controller was test-controller:39
at `sha256:8b4a4c28cbb031343aadad6bdd05d6bdcedefa530b3f928c959058518703d85e`.
The private candidate uses guest compatibility v1.0.0-rc.8 and controller
`sha256:eeee3dda1bef28594e48a8a7dc21a566168667781d4a532c4f050415440e8049`.
Before maintenance the running controller created a verified encrypted
archive with SHA-256
`7b589417c8a3b74356f3987d3bb9d69c14806319e62e3d8b237a5c5825b0a082`.

The full `make check` rerun passed, including Go race tests, 350 Jest
tests across 47 suites and the browser build. OpenAPI generation and the
authorization matrix matched. The live preflight found application schema
52, verified the exact backup and reported zero retained guest blockers.
The existing stopped workspace stayed stopped. The controller was paused
through a reviewed service count change. The one-time migration task used
the embedded PostgreSQL migration and verified schema 53 before the
controller change set ran.

The first upgraded controller (test-controller:40) and test-postgres:1
stabilized. In a signed-in administrator session the private source and
ShiftBox GitHub App selection persisted on reload. Discovery listed both
branches and tags. Validation cached A without enabling enforcement.
The invalid agent and runtime branches returned `unsupported_action` and
`invalid_predicate` respectively. Global mode remained Off.

The live selector exposed an ambiguity when several Git labels resolved
to the same commit. A browser regression reproduced the issue. Selecting
by ref and commit together fixed it. All 15 browser cases passed on rerun.

The reviewed controller-only change deployed test-controller:41 at
`sha256:a61427cdab3139b110aa40c2259ef5336398bb7ab9abcee01282f58991563ac1`.
Both ECS services stabilized. The private image `ami-0eabeb3fa2cce2af7`
passed validation. The builder terminated and the builder and maintenance
stacks were deleted, including the three temporary templates. The backup
secret remained available by name.

In the signed-in UI the global review used A on the temporary moving tag.
Git then pointed that tag at B. Activation and reload still showed A.
Project B reviewed B before tag deletion, then activated B after deletion.
Reload showed B with inherited mode and project version. The two invalid
branches were removed. Two t3.medium guests using the new image reported
Current with fresh SSH sessions. Project A showed Monitor and global A.
Project B showed inherited Off and project B. Both had a local hook file.

### T067 · Live trials on test.shiftbox.dev

Two new projects used separate disposable copies of jflatten/dotfiles.
The administrator changed global Off to Enforce A. Project A kept its
Monitor override and inherited A. Project B inherited Enforce and kept B.
A dummy credential file read produced High under A and Critical under B.
The initial Off control produced no finding. Clearing B's version and A's
mode independently restored global inheritance.

| Native SSH trial in the same Claude conversation | Count | Result |
| --- | ---: | --- |
| Monitor ordinary edit | 10 | All succeeded |
| Monitor protected edit | 10 | All succeeded, ten Would block |
| Monitor review write | 10 | All succeeded, ten Would ask |
| Enforce A ordinary edit | 10 | All succeeded |
| Enforce A protected edit | 10 | Ten Deny, workflow unchanged |
| Enforce A review write | 10 | Ten Ask, one declined and nine allowed once |

SSH showed the ordinary edit, unchanged workflow and absent review file
while the first prompt waited and after decline. The first single-use
approval created the marker. After nine further rounds the ordinary and
review files had the final marker and the workflow retained its initial
marker. A subsequent Enforce B workflow edit asked and was declined.
Rollback to A blocked that edit again in the same conversation.

After both projects inherited A, the trial temporarily moved only the
generated hook settings on guest B. Switching globally to B left guest A
Current on B and guest B Failed with Probe failed, B desired and A applied
after reload. A runtime read on guest B still used A (High, revision 4).
Restoring the settings let B recover automatically. Both guests then showed
Current on B and rolled back to A. SSH shell PIDs 2298 and 1799 survived
the live changes through rollback. The two commits' old occurrences kept
their original mode, revision and severity within the grouped finding.

The signed-in list showed seven findings and 50 occurrences. Project and
workspace filters each gave six findings and 47 occurrences for A and one
and three for B. Falco had two and eight, Prempti five and 42. Deny had
one and 11, Ask two and 11, each prediction one and ten, Detected two and
eight. Each filtered list summed to its displayed counts.

The second browser tab discarded its old confirmation after the policy
changed. Isolated HTTP tests rejected stale writes and returned 503 on
a simulated Git timeout for an uncached selection. Cached review still
worked and the active revision, pin and mode stayed unchanged. The five
integration rollout tests passed again, including interrupted restoration,
watch reconnect, pair fencing and lost acknowledgement. Fault injection
for protocol replies used the test transport, outside the shared deployment.

For the offline trial only guest B stopped. While stopped it showed
Offline with B desired and A applied. Startup progressed through Updating
to Current. The next dummy read was recorded at revision 7 on B. A kept
its explicit A pin when the global version changed to B. Restoring the
last override showed both sources inherited. Global Off with no selected
version and the GitHub App repository persisted on reload.

The authenticated guest watch regression injected the superseded revision
1 status after revision 2 was issued. It received 409 and revision 2 stayed
Updating with no confirmation. Fresh setup reports are checked by the
authenticated guest contract. The live restart confirmed the interactive
event after setup. No production endpoint was used to inject messages.

Both guests acknowledged Off with both sensors Disabled before cleanup.
The signed-in audit list showed the administrator's snapshot and policy
changes. The final security contract and integration rerun under the race
detector passed, as did the additional stale acknowledgement regression.

### T067 · Cleanup

Both trial workspaces were permanently deleted. The two projects were
archived, the dedicated Small profile was disabled and the image registration
retired. Reload showed only James Flatten's stopped dotfiles workspace.
EC2 confirmed the validation boot and both guests terminated, zero volumes
from the trial snapshot and no trial AMI or snapshot after removal.
The prior proposed AMI remained available. Both controller and PostgreSQL
services reported one running task and completed deployments.

The verified encrypted archive remains at
`/var/lib/shiftbox/pre-t067-20261215.enc`. Its passphrase is retained
separately in AWS Secrets Manager under `shiftbox/test/pre-t067-20261215`.
The private rules repository and permanent branches and tags remain.

## T068–T074 · December 15, 2026

### Integrated review and response checks

The signed-in TLS browser suite passed all 23 checks. The automated review
took 264 ms from the dashboard through the recorded decision. Reload
preserved the assignment, note and reason. The owner view omitted reviewer
data. Browser scenarios with controlled responses covered keyboard navigation,
a paused draft across disconnect and resume, retained filters and selection,
demotion, cancellation and a lost stop response.

Contract tests exercised Falco and Prempti in Monitor and Enforce through
intake, review, resolution and recurrence. Each 12-event history stayed
intact after three new events opened a linked finding. The 15 distinct
events yielded 15 export admissions and two eligible notices. Replaying a
successful intake and conflicting on the same ID left one occurrence,
one eligible notice and one export admission in the single-event case.
Notice tests covered publication recovery, eligibility and dismissal.
See T067 for the policy acknowledgement and reconnect checks.

The tagged response integration test rejected unauthorized, mismatched
and conflicting requests. A lost provider response left one pending
operation. Reconciliation after restart completed it with one provider
stop and retained storage. These failures were injected in isolation.
The stale-resolution check passed on SQLite and TLS PostgreSQL.
The repository checks, OpenAPI generation check and tagged integration
suite passed.

### T074 test deployment

On [test.shiftbox.dev](https://test.shiftbox.dev/security/) the reviewed
CloudFormation change set replaced the controller task definition and
updated its service. Schema 53 was unchanged. ECS verified stable
`test-controller:42` at
`sha256:1bb7240754e880cb3ba64f33755cbf29eb4dd5f9f555c18016652a5ecfd0e0ee`
and `test-postgres:1`. The signed-in administrator could inspect a retained
T067 finding without a stop action on the deleted workspace.

The private build `dev-20261215203006-66f1f99d3eea` passed its validation
boot. Reload confirmed the validated image and an enabled t3.medium
profile with two vCPUs, 4,096 MiB and 32 GiB. The builder terminated and
its temporary CloudFormation stack was removed.

The trial project alone used Enforce. Validation showed trial-b.
After reload the project and guest showed the same pinned commit
`a23d9c75f9a1920e2f9bac8aafde030173949352` under the equivalent
`t067-moving` tag. The label was ambiguous. The guest reported Current,
Falco Healthy and Prempti Unverified. This live review used Falco only.

The filtered dashboard began empty. Eleven dummy reads produced one
Critical finding for interactive runtime activity. The administrator
paused, assigned the finding, started review and drafted an internal
note. A twelfth read arrived during the pause. Resume kept the draft,
selection and project filter and displayed all 12. An empty reason
failed validation. Resolution as expected development activity took
44 seconds from first inspection, including the pause. A full reload
preserved the assignment, note and reason. Three additional reads
opened a linked finding with three occurrences and no inherited review.
The predecessor remained resolved at 12 of the 15 total occurrences.

Cancel left no stop entry. The same SSH session read both project and
home markers. One confirmed stop disconnected SSH. Pending reconciliation
survived reload. The workspace then showed Stopped, its operation showed
Completed and the open finding showed one Succeeded stop with the actor.

EC2 confirmed that the stopped instance retained its disk. After restart
a new paired SSH connection returned both original values, `T074-project`
and `T074-home`. ShiftBox showed Ready. Browser IDE verification reported
completion after timeout. Reload confirmed restored project inheritance,
global Off with no version and both sensors Disabled with rollout Current.

### T074 cleanup

ShiftBox permanently deleted `security-021-t074`. Reload confirmed the
project was archived, the Small profile disabled and the trial image
retired. Only James Flatten's stopped dotfiles workspace remained.
EC2 confirmed termination of the trial guest and removal of both trial
and validation disks. After deregistration and snapshot deletion,
inventory returned no `ami-02ac2f70ce6ea72c3`, `snap-0b77b0987516b8597`
or volumes from that snapshot. The original `ami-069e62c0c649f9979`
remained available. Controller and PostgreSQL each had one running task
and a completed deployment.

## Phase 7 · December 15, 2026

### T075–T077 · Recovery

The first parallel group exposed delivery and rollout before recovery approval
and missing review evidence in the browser. Release tests passed for the
public and private template defaults, legacy capability handling, pinned
sensor assets and packaged guest privacy. These are local checks.

The checkpoint test held an HTTPS delivery open. A timed drain failed safely.
After acknowledgement the drained queue was empty. Ordinary startup sent
the original ID. Restore held dispatch and rollout. A retention-only decision,
a stale approval, a changed membership revision at the same count and a
revoked administrator each failed. The approved review was audited before
activation. Delivery resumed with the same occurrence ID. An expired mTLS
certificate kept the queue held. A retained guest at revision 9 rejected
revision 3. The restricted listener displays the last recorded revision.
It has no live guest connection.

### T078–T080 · Local verification

The operator and workspace guides passed link and JSON example checks.
The site build was not verified with Ruby 3.3 and Bundler 2.5.22.
The AWS matrix keeps separate public, private and regional evidence.

- Darwin arm64, Go 1.27.4, checksum-verified Node 26.13.0, npm 11.20.0
  and Dex v2.46.1 built from tag commit
  `75eb19238e10fc4750e7efb05a4031b254b04029`. Locked installation,
  OpenAPI generation check, controller build, serial Go tests and tagged
  integration tests passed.
- Fresh and populated schema 52 to 53 migration, history, coverage,
  concurrent review and export tests passed on SQLite and isolated TLS
  PostgreSQL 17. A separate empty PostgreSQL schema passed restore
  authority invalidation. PostgreSQL 18 with matching client tools passed
  checkpoint consistency, writer drain, separate-database rejection and
  restore including a failed second load and restart after Dex commit.
- The isolated TLS security suite passed 25/25 in **each** of Chromium,
  Firefox and WebKit. Each engine used independent databases. Signed-in
  journeys exercised admin and owner access, policy rollback, investigation
  persistence and a restricted recovery session through approval, reload
  and activation. Other cases used controlled browser responses, including
  revocation. No live deployment credentials were used.
- The wider `make browser` run on a local static export with browser
  fixtures produced 230 passes, 78 skips and 25 failures. Four of the
  failures passed when rerun with two workers. Fixture-dependent skips
  include dedicated identity, helper, registry, external provider and
  native workspace profiles. Signed-in security profiles skipped here ran
  separately above. The tagged suite skipped PostgreSQL setup preflight
  and staging. Native guest, update, UTM, dedicated role and live deployment
  fixtures absent from the local run receive no qualification credit.
- The remaining 21 failures all reproduced in the same browser and test
  against the unchanged UI exported from commit `66f1f99d3eea` with the
  same lockfile and local fixture. The comparison selected 39 cases,
  with 22 failures and 17 passes. The failing groups were workspace
  inventory, maintenance and certificates, narrow-screen infrastructure
  and users, settings, personal account controls, expired login,
  signed-out recovery and notices. For example, the state test selects
  the Owner column and the static fixture lacks the login endpoint.
  These failures remain open. The comparison establishes reproducibility,
  not a pass for the broader suite.
- The initial race run hit the five-second migration deadline in two
  `TestClaudeOpenWhileBrowserStarts` cases. Repeating
  `GOFLAGS=-p=1 make check` passed with the same deadlines, including race,
  TypeScript, 350 Jest tests in 47 suites and the production UI build.
  T080 records the executed matrix. It does not clear the release gate.

### T081 · Deferred by the maintainer

Promotion remains blocked. Phase 7 created no live AWS resources. The
earlier test deployment predates these changes. Its results cannot qualify
a published candidate. Resume with the [qualification matrix](../../platform/qualification/README.md#workspace-security-qualification).

## T082–T086 · Administrator metadata, December 15, 2026

The repeatable source inventory check found 233 Falco declarations and 33 Prempti declarations, counting common fields separately by source. Hidden declarations stay out of the public inventory. The pinned amd64 executable failed under local emulation. These counts describe checksummed sources and do not attest to runtime extraction. T088–T090 retain the independent guest, attribution and managed-name gates.

Go security, web and contract checks passed, including historical rule reuse, conditional event facts and owner isolation. Go vet, generated OpenAPI synchronization, type checking, static build and 358 UI tests passed. The signed-in security suite passed 26 scenarios each on Chromium, Firefox and WebKit, including rule preview, metadata search, withheld fields, keyboard focus return, narrow layout and persistent review state.

## T087 · Test deployment, December 15, 2026

The reviewed test stack update changed only the controller image. ECS stabilized on test-controller:45 with digest `sha256:35a9433024b054aa3c1f1da50a4535fcfe5ef6b0bb0642061fc9d035ef2e6110`. PostgreSQL remained on test-postgres:1. CloudFormation reached UPDATE_COMPLETE. Removed the temporary template and staging stack and verified the bucket was absent.

In signed-in Chrome on test.shiftbox.dev, Rulesets showed 270 descriptors including ShiftBox fields, with 37 eligible. Historical Falco evidence showed the suffix match, unavailable process, withheld environment and a policy-derived false failure flag. Prempti showed the reviewed project-relative policy target and Edit hook. No policy changes or additional guest collection.

## T097 · Native rule inventory refresh

The catalog now targets Falco 0.45.2 with libsinsp 0.26.1, [container 0.7.6](https://github.com/falcosecurity/plugins/blob/9064e9d620538aebf32912fa00f6b9ef95d46a37/plugins/container/src/caps/extract/extract.cpp) and [Prempti 0.3.0 at cf0dbb7](https://github.com/falcosecurity/prempti/blob/cf0dbb7afa7e65303429c107247fc3bc625e9bac/plugins/coding-agents-plugin/src/extract.rs). The container source matches the Git revision in the packaged plugin and its field registration matches the 0.7.6 tag. Prempti uses the reviewed commit because the branch can move.

The generator verified pinned checksums and reproduced the same file in offline check mode. It records 233 Falco engine fields, 61 container plugin fields, 18 generic agent event fields and 22 coding agent fields. The 334 declarations include 50 hidden or deprecated entries. The catalog adds ShiftBox projections separately. Additional plugin fields remain withheld. Tests cover argument requirements, source attribution, field types and disclosure defaults. These checks establish declared capabilities only. Guest startup and evidence checks determine actual coverage.

To check the catalog, run `python3 scripts/security-inventory.py`. Offline checks accept `--archives DIR` containing the pinned `libs.tar.gz`, `prempti.tar.gz` and the container registration file saved as `container.cpp`.

## T091–T096 and T098 · Native selections on test.shiftbox.dev

The private [rules commit](https://github.com/jflatten/shiftbox-security-rules/tree/2c1cf708a27bd73a066c70d67f349a1a530d2dd1) contains four unchanged upstream YAML blobs. The selected Falco order is `falco_rules.yaml`, `falco-incubating_rules.yaml`, then `falco-sandbox_rules.yaml`. Prempti uses `coding_agents_rules.yaml`. The indexed selection measured 379,002 bytes and contained 96 Falco declarations (14 disabled upstream) and 62 Prempti declarations. These counts describe the files, not observed matches.

A verified pre-upgrade backup preceded schema 53 → 54. The reviewed CloudFormation update stabilized on test-controller:46, digest `sha256:252c3a3006eff6b8fb81ed40a7656f49323a6fffc945b41c3e6c746d8a8ab164`. PostgreSQL stayed on test-postgres:1. Temporary migration stacks, staging objects and migration images were removed.

The signed-in administrator used the installed GitHub App at [Rulesets](https://test.shiftbox.dev/security/?tab=Rulesets). Both pickers listed all four files. A full page reload after activation confirmed global Monitor with the selected commit and ordered paths. Project overrides were preserved. The retained dotfiles workspace stayed offline with inactive sensors. Bitbucket Cloud authorization was tested with provider fixtures only.

The browser suite passed 361 unit tests and 27 scenarios per engine across Chromium, Firefox and WebKit. The static build and type checks passed. Git integration checks covered nested paths, symlink exclusion, moving references and different selections at one commit. Upgrade tests covered SQLite and PostgreSQL. Focused Go tests passed for security, guest, app, web, contract and release with the four upstream files available.

The first image omitted ordered paths when reconstructing the selection for digest validation. The corrected guest passed an offer round trip, activation and state restore with stubbed workers and rejected a renamed file. This test isolates transport and storage from engine startup. Native Monitor evaluates structured Edit and Write paths locally. Commands, prompts, file contents and environment values remain outside that input. Engine readiness alone cannot establish complete rule coverage.

## T099 · Native rules image and isolated Small boot, December 15, 2026

The private Ohio development image `ami-053a84c52def23819` (`dev-20261216033830-66f1f99d3eea`) uses encrypted snapshot `snap-0f88610ce56f4f6fb` and guest compatibility `v1.0.0-rc.8`. Its corrected Linux amd64 agent SHA-256 is `55fcfdb0e2d4bc53a2ac1a3f479ac9fecfb34f7fe99b6a317407792a724c68f1`. No other account has launch permission. The image remains unregistered in ShiftBox.

- **Delivery.** The first trial build omitted ordered paths during validation of guest offers. Canceled its standalone boot and verified the corrected offer test against the four selected files. Two Linux builds produced identical checksums. Attached a fresh encrypted clone after the temporary builder had booted to avoid duplicate partition identifiers. Checked the old agent checksum and sealed configuration, installed only the corrected agent, unmounted, remounted read-only and verified the new checksum and permissions. Preserved the original Packer input manifest separately from the final development image record.
- **Engine checks on the disposable builder.** Validated Falco 0.45.2 with container 0.7.6 and the Prempti coding agent plugin 0.3.0 from pinned source. The stable, incubating and sandbox files loaded in order. The coding agent defaults and both output override files passed validation. No schema warnings or errors occurred. On the isolated amd64 builder, byte-identical copies of the final sensors detected a local synthetic file open through modern eBPF with zero reported drop events. Prempti emitted a matching rule alert for a synthetic Edit and returned `defer` in Monitor.
- **Sealed boot.** Launched the corrected image on a separate isolated Small profile equivalent (t3.medium, two vCPUs, 4 GiB, 32 GiB encrypted gp3, IMDSv2, no public address). The console showed the agent service starting. EC2 system, instance and attached volume checks passed. This boot did not enroll in ShiftBox or establish end-to-end workspace event delivery.
- **Cleanup.** Verified all three temporary instances terminated and all five trial volumes absent. Removed both temporary stacks, security groups, builder key registration, local private key, rejected image and rejected snapshot. Confirmed the corrected private image and backing snapshot remained available. The test deployment and existing router were the only remaining stacks.

## T100 · Native Monitor delivery on test.shiftbox.dev

The test controller ran revision 46. The administrator registered the corrected private AMI `ami-053a84c52def23819` in its own `native-monitor` family. The registration copy of the original Packer manifest includes the offline derivation, corrected image and release, and read-back agent checksum from T099. The import completed and Infrastructure showed Validated after reload. A temporary Small profile used the family. The disposable project used a separate checkout of jflatten/dotfiles with no secret references.

The browser IDE check completed after its initial timeout. The guest reported Current with inherited Monitor and the exact four-file commit `2c1cf708a27bd73a066c70d67f349a1a530d2dd1`. The administrator reviewed both matches on security-021-t100 under Davin’s account. Observed times below are UTC on 2026-12-16.

| Trigger in the primary devcontainer | Observed | Reviewer result |
| --- | --- | --- |
| Read-only `apt-get --version` over paired SSH | 03:51:55.106780121 | [Falco · Launch Package Management Process in Container](https://test.shiftbox.dev/security/?tab=Alerts&finding=43a0a0b9-6e37-41ec-bca9-d0bb369bae31) · High · Detected. This was the latest of 24 grouped occurrences including setup. |
| Synthetic PreToolUse Write for a nonexistent project-local fixture ending in `.env`, sent to the installed ShiftBox hook | 03:52:05.154072000 | [Prempti · Deny writing to sensitive paths](https://test.shiftbox.dev/security/?tab=Alerts&finding=c3abb002-d6a3-4f2a-adeb-4318785e028c) · Critical · Would block. One interactive occurrence, received at 03:52:05.156743100. |

The hook exited successfully with no enforcement response. No file was written. This exercised the installed hook, native worker, guest reporting, controller and reviewer UI using simulated Claude input. Claude Desktop was not involved. Coverage showed zero dropped and one rejected, with both sensors Degraded. Falco's cumulative rejected counter covers unrecognized output, parsing failures and unexpected worker exits. The status report has no reason code to distinguish them. The gap began before the interactive tests. Native Prempti reports partial coverage by design.

The operator requested retention for review. ShiftBox confirmed Stop workspace completed. The disk, project, temporary profile and corrected image registration remain available. The image validation instance terminated. Both findings remained accessible on reload.

## T101–T103 · Native diagnostics, input handling and reviewer health

The retained trial's containerd configuration explicitly disables CRI. The pinned container plugin can write a non-JSON startup warning to the same stream as Falco alerts when it probes an unavailable CRI service. On the isolated amd64 maintenance host, the original engine selection produced one CRI warning against an inert local fixture. Docker-only discovery produced zero. Both workers remained alive. A separate modern eBPF run without a container socket reported 28 synthetic detections and three metrics samples without a rejection. The original rejection has no stored payload or category, so the comparison supports a likely cause. The fix leaves the strict event decoder intact.

A regression test first reproduced missing Read, Glob, Grep, WebFetch and Bash registrations on cold start and rebuild. It then passed with the expanded managed matcher. Guest tests cover upgrades from an existing installation, path containment, sanitized WebFetch destinations, bounded guest-local Bash evaluation and rollback to legacy Edit/Write enforcement. The legacy agent policy does not receive native-only input. Native output overrides continue to exclude raw tool data.

Sensor health now comes from liveness, interception, loss and error signals. The applied native Monitor selection has a separate partial coverage indicator. A healthy native agent no longer creates a synthetic degraded interval. An unavailable agent or a failed broker can still have partial rule coverage. Regression tests cover expiry, broker failure, rejected runtime observations and successful health reports. The UI suite passed 362 tests. Six Chromium dashboard scenarios passed, including the partial-coverage drilldown and reload.

## T104 · Retained workspace verification

On test.shiftbox.dev the approved encrypted rollback snapshot completed before the stopped trial disk moved to an isolated private maintenance host. The previous agent checksum matched T099. Two builds produced `6b4ff621414cb000086b6a69593611dab0c18a65eeca430099e748eaebc98150`. Only the trial's agent changed. The checksum matched after a read-only remount and inside the running devcontainer. The registered AMI remains at its earlier build.

The reviewed stack change updated only the controller task and service. CloudFormation completed with test-controller:47 at `sha256:284b4411d3a086f5dc333c936f61bc5bb048128625cf1d3ee4a7f36bf6b91b1c` and test-postgres:1. The browser IDE check completed after its initial timeout. The retained guest reached Ready. In signed-in Chrome the partial-coverage link selected only security-021-t100 and survived reload.

Paired SSH verified the managed seven-tool matcher and a real package version query. Seven synthetic PreToolUse requests went to the installed Monitor hook. No tool input was executed. All deferred. Read, Edit and Write produced would-block matches. Glob and [WebFetch](https://test.shiftbox.dev/security/?tab=Alerts&finding=a1b25113-f1f3-4281-b984-a7d3c70f10e5) produced would-ask matches. [Bash](https://test.shiftbox.dev/security/?tab=Alerts&finding=57fe1947-8113-4c79-81ec-5c9d80415cff) produced a would-block match. Grep was the negative control. The query produced a new package management detection. The reviewer UI showed both sensors Healthy, Partial rules for Prempti, Current Monitor at 2c1cf70, zero dropped and zero rejected. Previous gaps remained visible and closed.

The trial returned to Stopped with its original disk. Confirmed temporary maintenance stack deletion, builder termination, and removal of its disk, key, template, staging bucket and trial rollback snapshot. James's workspace remained stopped.

## T105–T108 · Prempti input coverage

On December 16, 2026 UTC, the test stack completed a controller task and service update to test-controller:48 at `sha256:2fad794e6610dbea9b8997d4a2f69fb41eadd02f963c130a12c577c3f199b357`. PostgreSQL remained at revision 1. The retained security-021-t100 guest was updated in place without a snapshot. Its running binary matched `810cb2a642ca8aa5336cb95c59f21c3c326be717b7c6e233dbcddc9ebe275fab`. The registered AMI was unchanged. The workspace reached Ready with SSH available. The separate browser IDE check reported a timeout.

Seven synthetic PreToolUse requests submitted over SSH to the installed hook all deferred in Monitor. No proposed tools ran and the fixture directory stayed absent. Three settings requests produced three path matches. Only the relevant proposed content triggered the [hook](https://test.shiftbox.dev/security/?tab=Alerts&finding=ccf24c98-9f7c-41b6-b996-650846b626e2) and [MCP](https://test.shiftbox.dev/security/?tab=Alerts&finding=dfd67ae9-fa76-4e96-bc8d-00fe568f5b59) rules. The two Bash option values produced one [sandbox option](https://test.shiftbox.dev/security/?tab=Alerts&finding=7da6bf6e-d753-478f-b25d-32bd09bfa93f) match. Glob matched a directory pattern and Grep served as a negative control. The synthetic marker was absent from all five Prempti finding detail views. Falco detected the package version query. Both sensors reported Healthy with zero dropped and zero rejected events.

The [coverage filter](https://test.shiftbox.dev/security/?tab=Workspaces&coverage=partial) survived reload. The previous guest report yielded a conservative 2 of 62 supported. With the new guest reporting, the signed-in drawer matched the analyzer for 2c1cf708a27b with 39 supported, 22 partial, one unsupported and zero inapplicable. The unsupported rule checks temporary staging paths outside the project. Filtering, no-match search and clearing filters worked. Counts reflect input availability. This trial exercised the installed hook directly and did not replay every rule through Claude Desktop.

Confirmed the retained instance stopped with its original volume. The maintenance stack was deleted, the host terminated and its disk, staging template and key removed.

## T109 · Version review

On December 16, 2026 the reviewed test stack change updated only the controller service and task. Verified test-controller:49 at `sha256:6b9002786a9c3060e7d1d4562ab6e88462ea43c68b9ec693963d783946aafd50` and test-postgres:1. The signed-in [Rulesets tab](https://test.shiftbox.dev/security/?tab=Rulesets) omitted the duplicate warning. The effective Monitor review showed 96 Falco and 62 Prempti rules, 144 enabled and 14 disabled. Verified file order, page two, sensor and disabled filters, empty search and reset. The first Falco rule expanded to its description, file, priority, tags and 27 field definitions. Searching for ce569876 returned a saved branch and repository tag. The saved version showed five enabled rules. Reload confirmed Monitor and 2c1cf708a27b remained effective.

365 UI tests and seven Chromium policy scenarios passed including persistence with test fixtures. The separate disposable signed-in rollback scenario was skipped. Security, web and policy contract tests passed, including native rule attribution for fresh and cached selections. No live activation was performed.

## T110 · Pre-validation inspection

Verified test-controller:50 at `sha256:034790f690507f3f275f6398b0f3408ca173e89cfe66af65bb5c80fb12393509` on December 16, 2026. PostgreSQL stayed at revision 1. The signed-in [Rulesets](https://test.shiftbox.dev/security/?tab=Rulesets) inspector showed 96 Falco and 62 Prempti declarations. Confirmed pagination, 14 disabled rules, Prempti expansion and source search. Moving the incubating file to the first draft position changed the first inspected rows to that file without validation. Reload restored the original order, Monitor and commit 2c1cf708a27b. Directory traversal monitored file read displayed WARNING and Enabled. Its expanded YAML included the complete condition, output placeholders, priority and tags.

All four source fixtures passed the verbatim inspection test. Authorization and snapshot isolation tests passed. All 365 UI tests and seven Chromium policy tests passed. The disposable signed-in rollback scenario was skipped. No live activation was attempted.

## T111 · Native Prempti enforcement

On December 16, 2026, the test stack deployed test-controller:51 at `sha256:6eab5bf060566be3d01d037d75a0f85a9b0935744c51d2b29be396a2989a3ed0`. Only the service and task definition changed. PostgreSQL stayed on revision 1 and schema 54. Verified the updated binary on security-021-t100 against `df86a45216c11ce7b4980c90cbe117152c5286484c324b55579023b19f705740` after an in-place replacement on the original disk. The registered image was unchanged.

The signed-in [Rulesets](https://test.shiftbox.dev/security/?tab=Rulesets) flow validated 96 Falco rules (14 disabled) and 62 Prempti rules (none disabled) at 2c1cf708a27bd73a066c70d67f349a1a530d2dd1. Enforce persisted after reload for just the trial project. The guest acknowledged both sections. Global Monitor remained unchanged.

| Installed hook test | Monitor | Enforce |
| --- | --- | --- |
| Ordinary fixture read | Defer | Defer |
| Dummy credential fixture read | Defer | Deny |
| Glob marker pattern | Defer | Ask |
| Proposed settings write with overlapping matches | Defer | Deny |
| Synthetic Bash sandbox flag | Defer | Ask |

The synthetic requests executed no proposed tools. In a separate paired Claude Desktop session the ordinary read succeeded, the protected read was blocked by PreToolUse and no contents were returned. Glob was unavailable in that client. Reading an empty nested settings fixture produced a workspace policy permission dialog. The tester denied it. [Alerts](https://test.shiftbox.dev/security/?tab=Alerts) showed Deny at 16:02:07 UTC and Ask at 16:03:12 UTC separately from Monitor predictions. Ask records the policy request, independent of the user's subsequent choice.

Prempti was healthy during Enforce with 39 of 62 rules supported. The runtime indicator reported 12 drops and zero rejections during the trial, including before Enforce became current. Falco remained observational. Restoring inheritance survived reload and both applied and desired modes returned to Monitor. The settings read then deferred. Removed the three verified fixtures and temporary maintenance stack.

Targeted Go checks passed for security, guest, web, contracts, integration and release. Socket tests passed under the race detector, including disagreement and disconnected broker failures. Those failures were simulated locally. All 365 UI tests, type checking and seven Chromium scenarios passed. The separate disposable signed-in rollback test was skipped.

AWS confirmed the retained workspace stopped with its original disk. James’s workspace stayed stopped. The temporary host terminated and its disk, key, security group and staging bucket were removed. Both ECS services stabilized.

## T112 · Prempti readiness

On December 16, 2026 test-controller:52 deployed at `sha256:58e96a7a7ab37f6db73c32fe26821a935bba876b60245b173b3c6154b3e9caf6`. The reviewed change set affected only the controller task and service. PostgreSQL stayed at revision 1 and schema 54. Both services stabilized. Removed the temporary CloudFormation staging stack and verified its bucket was gone.

Restarted only security-021-t100 with the original volume. Enforce and commit 2c1cf708a27bd73a066c70d67f349a1a530d2dd1 remained current. The prior runtime report showed 12,588 drops. The new run reported zero drops and rejections during the Ready check. This test did not establish the cause of prior losses.

At 16:35:45 UTC the fresh installation check closed the startup gap. The administrator and workspace views showed Ready with the waiting explanation. The overview count opened the correct workspace and the Ready filter persisted on reload. At 16:36:13 UTC a synthetic PreToolUse request for a nonexistent dummy path returned deny through the installed hook. No file read was executed. At 16:36:33 UTC both sensors showed Healthy. The number of recorded gaps stayed at 33. Rule coverage remained separate at 39 of 62. Left the workspace running with Claude Code available.

Targeted Go packages, 366 UI tests, type checking and 14 Chromium scenarios passed. Two separate signed-in browser fixtures were skipped. Local coverage tests exercised SQLite. Live verification exercised PostgreSQL.
