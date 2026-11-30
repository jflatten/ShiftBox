# Joint review on rc6.shiftbox.dev

Run this walkthrough together once implementation and the review rollout are complete. Use one local administrator, one test member in a separate browser profile, and an authenticator app. Keep codes and QR images out of review evidence.

## Prepare the review build

1. Verify the testing account with `aws sts get-caller-identity --profile shiftbox-testing --region us-east-2`. Expect account `888293065132`. Match the running stack and controller to `https://rc6.shiftbox.dev`.
2. Use the existing AWS development deployment procedure to publish the controller, apply the approved schema upgrade before switching the image, review the change set, and verify the running digest and ECS task revision. Record the current policy and use test accounts for enrollment. Identify the approved command that applies the local MFA migration to the installed PostgreSQL schema before stopping the controller. If the procedure is missing, report the rollout blocker and leave the running build in service. [AWS development guide](../../platform/development/README.md) · [Upgrade procedure](../../docs/site/upgrade-recovery.md#review-the-upgrade-change-set)
3. During implementation, run the focused Go and UI tests for the changed paths. Validate generated API types with `sh scripts/check-openapi.sh` after regeneration. The joint review starts with the deployed build.

## Walk through one policy cycle

Read **Settings → Local sign-in** and record the starting mode. Use each transition once.

- **Starting Off** — Follow the rows in order. Finish by turning enforcement off.
- **Starting Required** — Agree the temporary downgrade with the operator. Do the **Turn off** row first, then follow **Prepare the member** through **Reset the test member**. Enabling restores the starting policy. The administrator uses their original authenticator for both transitions.

| Action | What to observe |
| --- | --- |
| **Prepare the member.** While Off, sign a test member who has yet to enroll into the separate browser profile. Open their workspace and leave the connection open. | Password-only sign-in opens the member’s existing workspace. |
| **Enable.** As the local administrator, select Required. Scan the QR if prompted, enter a current code from the app, and confirm. Sign in again if prompted and reload Settings. | Settings shows **Required**. The member’s open connection ends. |
| **Enroll and return.** In the member profile, sign in with the password, scan the QR and enter the first code. Complete any required temporary-password change. Reopen the workspace. Sign out and back in once using the same app. | Both sign-ins return the member to the same workspace. The second asks for a code without showing another QR. |
| **Reset the test member.** If the People action still needs its end-to-end check, reset this member’s authenticator. Reload and check the reset outcome in the audit history. Use the signed-out member profile to enroll the replacement. | The old session ends. The audit identifies the administrator, member and outcome. The replacement enrollment opens the same account. |
| **Turn off.** As the administrator, select Off, enter a fresh code, confirm and reload Settings. | Settings shows **Off**. |

Check that Settings shows the recorded starting mode. If the review ends early, restore that mode with the operator. Remove temporary review resources. Record the management URL, image digest, ECS task revision and observed results. T018 covers persistence across service recreation and retained enrollment on reactivation. The protected last-administrator recovery and membership guard use focused implementation checks.

## Initial T020 preflight · November 29, 2026

| Item | Observed result |
| --- | --- |
| Review image | Published `888293065132.dkr.ecr.us-east-2.amazonaws.com/shiftbox-development@sha256:29bb71d8e5f9dc7b7f0608057823853e5413c4c6ac9b3a35ca5a189f2791d536` with guest compatibility `v1.0.0-rc.6` and management origin `https://rc6.shiftbox.dev`. |
| Local checks | Focused Go checks, 21 UI tests, generated OpenAPI types and the production build passed. |
| Running deployment | Stack `rc6` in account `888293065132`, region `us-east-2`. Controller `rc6-controller:3` runs `ghcr.io/jflatten/shiftbox@sha256:1169fc4f7db39a17a4681bb28deb55c365b2436608bf4af93cc944c80a44a9fb`. Controller and `rc6-postgres:3` each reported one desired and one running task. The management Settings URL returned HTTP 200. |
| Starting schema | The deployed release ships through migration 44. ECS reported `RESOURCE:ENI` when asked to place a separate read-only database check alongside the two services. The query never ran. The temporary task definition was deregistered and submitted for deletion. |
| Migration review | The previous offline ECS procedure targets `sbtest-main` at schema 43 and applies migration 44. The checkout and testing-account inventory yielded no approved rc6 migration-45 command. T020 remains open at the pre-shutdown check. |
| Image pull | The installed controller execution role and its permissions boundary grant secret and log access. Pulling the candidate from private ECR also needs registry authentication and pull access scoped to `shiftbox-development`, reviewed in the CloudFormation change set. |

The feature owner approved adapting the previous offline ECS procedure for rc6.

## Verified rc6 maintenance window · November 29, 2026

| Check | Result |
| --- | --- |
| Online preflight | A temporary Fargate task connected with the existing controller security group, the application database role and verified TLS. A read-only transaction matched the live installation to `https://rc6.shiftbox.dev`, release `v1.0.0-rc.6` and the complete migration history through 44. One retained workspace passed the guest compatibility check. There were zero active or blocked maintenance campaigns. |
| Recovery checkpoint | Before shutdown the running controller verified its encrypted backup. The preflight matched operation `9c38ec8c-4e4b-47fe-85fc-dd58ecdac57f` to its completed schema-44 database record and manifest digest. The recorded archive was 378,118 bytes with SHA-256 `f4b113d02d108d2ca42c23d7d03bbdcac52b92927b3746004b632a4153285ae4`. The archive stays on the retained volume and the passphrase is in separate private operator storage. |
| Pull authorization | Change set `rc6-otp-20261129-pull` granted the controller execution role and its boundary Ohio ECR token access and the three read-only image pull actions on `shiftbox-development` in the testing account. The other entries were dynamic task and service references to the execution role. |
| Offline migration | Change set `rc6-otp-20261129-stop` set the controller desired count to zero. The runner confirmed shutdown and a running PostgreSQL service, rechecked the installation, schema, backup and retained-workspace guards, then applied `00045_local_mfa.sql` and recorded Goose version 45 in the same transaction. It reported policy `off`, version 1, and exited successfully. |
| Controller update | Change set `rc6-otp-20261129-deploy` replaced the controller task definition with the published digest and set the service desired count back to one. |
| Running build | CloudFormation reached `UPDATE_COMPLETE`. ECS reported both services stable with one running task each. `rc6-controller:4` is running the published image, digest `sha256:29bb71d8e5f9dc7b7f0608057823853e5413c4c6ac9b3a35ca5a189f2791d536`. PostgreSQL is still on `rc6-postgres:3`. |
| Browser readiness | Verified TLS, HTTP 200 for Settings, the Local sign-in panel in the served assets, and HTTP 401 from the policy API without a management session. The signed-in policy change and member enrollment are the joint T021 walkthrough. |
| Cleanup | The three one-off tasks exited successfully. Their task definitions were deregistered and submitted for deletion. The three versioned S3 staging objects were removed. The encrypted pre-migration backup and private recovery material were retained. |

## T021 joint walkthrough observations

The operator confirmed that rc6 started with MFA **Off**. After activation, reloading Settings showed **Required** and the test member’s open workspace prompted for sign-in. The member enrolled an authenticator and reopened the same workspace. On the second sign-in, the member entered their password and a code from the same authenticator entry without scanning another QR. The member remained signed in for the People reset check.

The operator confirmed that the People reset ended the member’s existing session. The member scanned a replacement QR code and reopened the same workspace. The audit event identified the acting administrator and the affected test member.

The administrator restored the local MFA policy to **Off** and confirmed that Settings still showed **Off** after reload. This returned rc6 to its starting policy and completed the joint walkthrough.

## T022 rc6 UI deployment

The read-only preflight confirmed the installation at `https://rc6.shiftbox.dev` was active on `v1.0.0-rc.6`, with migrations through 45 and local MFA **Off**. Change set `rc6-t022-hpvchm` updated the controller image and its service. CloudFormation reached `UPDATE_COMPLETE`. ECS reported stable services on `rc6-controller:5` and `rc6-postgres:3`. The running controller digest matched the published image, `sha256:84b28dce3dfd5950f1fe11b29bb1e3a18e0f4928cfffe1fc44628b2284df7bec`.

The live HTTPS smoke check found the revised policy confirmation in the Settings bundle and the reset feedback in the People bundle. Both pages returned HTTP 200. The policy API returned HTTP 401 without a session.

During the signed-in walkthrough, the administrator confirmed that Local sign-in showed **Off** and a **Require MFA** button without a progress bar. They enabled MFA, tested sign-in with the member account, and turned MFA off again as administrator. The operator confirmed testing was complete. The final rc6 policy was **Off**, matching its starting setting.
