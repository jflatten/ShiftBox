# Human-led feature checkout

Target **rc6.shiftbox.dev**, profile **shiftbox-testing**, account **888293065132**, region **us-east-2**. Record the discovered stack, management origin, controller revision/digest and compatible guest image. Follow the development guide for reviewed change sets and schema upgrades. Keep unrelated deployments untouched.

Before the first workspace launch, open **Administration → Infrastructure → Platform → Publish an AMI**. Enter `bitbucket-review` for **AMI family**, paste the rc6 guest Packer manifest, and select **Validate and publish**. Once the canary succeeds, create a **Bitbucket review** resource profile using that family. Select this profile for the review project so its workspaces run the Bitbucket-capable guest.

1. After activation open Integrations. Register the displayed callback in a test Bitbucket workspace, grant repository write, save in ShiftBox and reload. Confirm the state reads **Configured** and the saved secret stays hidden. From a member session confirm the setting is protected.
2. Connect the author's and teammate's personal accounts. Read the permission disclosure before consent. Share a private project using its HTTPS URL and a known ref/config path.
3. Launch as the teammate. From the IDE terminal pull and push a disposable branch without changing Git configuration. Verify a read-only teammate can launch and pull. Try launch without read access, and try a public template without connecting; check the recovery action and absence of a new VM.
4. Make an unpushed edit, disconnect, reopen, reconnect and push that edit from the same checkout. Repeat the delivery check on installation disable and restore. A GitHub project continues to use its own connection.
5. With the existing project cache enabled, demonstrate reuse with matching source, denial on access loss and local build on cache-only failure. Use focused local fixtures for renewal and outage cases difficult to induce during human review.
6. Record pass/fail with the reviewer. Remove test workspaces and disposable branches after the reviewer finishes. Keep the shared rc6 deployment running.

[Development deployment guide](../../platform/development/README.md) · [Qualification](../../platform/qualification/README.md)

## rc6 review deployment · November 30, 2026

| Check | Observed result |
| --- | --- |
| Starting deployment | Stack `rc6` served `https://rc6.shiftbox.dev` on `rc6-controller:5` and `rc6-postgres:3`. The private controller image digest was `sha256:84b28dce3dfd5950f1fe11b29bb1e3a18e0f4928cfffe1fc44628b2284df7bec`. |
| Database preflight | A read-only transaction verified the installation, release `v1.0.0-rc.6`, schema history through 45, one compatible retained workspace and zero active or blocked maintenance campaigns. |
| Recovery checkpoint | The controller verified the encrypted schema-45 archive before shutdown. Backup operation `8233b48d-ec89-4b6b-86a6-6a00a0e3c058` recorded 384,262 bytes with SHA-256 `746f210e0fc0be40bf6da365418d6922cb584b9c8c9a3ecebf5d37410eab9162`. Recovery credentials are in separate operator custody. |
| Offline migration | Change set `rc6-bitbucket-stop-20261130` drained the controller. PostgreSQL remained available. The runner rechecked the backup and installation, committed migration 46 and its Goose record together, and exited successfully. |
| Guest image | EC2 reported `ami-06705e3fd42deeabd` available, private and owned by the testing account. Its encrypted root snapshot is `snap-0088d403314f2dd43`. The Packer manifest for publication is in the operator checkout at `.cache/reviews/rc6-bitbucket-guest/manifest.json`. |
| Rollout scope | Change set `rc6-bitbucket-deploy-20261130` replaced the controller task definition, restored its service to one, and allowed the controller role and permissions boundary to launch this exact testing-account AMI. |
| Running deployment | CloudFormation reached `UPDATE_COMPLETE`. Both ECS services were stable with one running task each. `rc6-controller:6` reported the published digest `sha256:20e5125bb8135399c88a8612788b751d9e3e8b09d2f64dbbd21da6b23a1efb2f`. PostgreSQL ran `rc6-postgres:3`. |
| HTTPS check | Integrations returned HTTP 200 over verified TLS. The Bitbucket settings API returned HTTP 401 without a session. Signed-in save/reload and private Git operations are the human review steps above. |
| Deployment cleanup | The builder terminated and its SSH keys were removed. The five temporary ECS task definitions were retired and submitted for deletion. The two S3 template versions and the duplicate backup from the first attempt were removed. The verified recovery backup and the deployed review artifacts were retained. |
| Administrator save and reload | The reviewer created an OAuth client in Bitbucket, saved its client ID and secret in ShiftBox, and confirmed **Configured** persisted after reloading Integrations. |
| Personal consent | The reviewer authorized their personal Bitbucket account for the workspace OAuth client. |
| Guest image publication | The reviewer confirmed that rc6 successfully published the review AMI family. |
| Private fixture | Created `asciionly/shiftbox-rc6-bitbucket-fixture` in the existing Bitbucket project `ai`. Verified that `main` contains `.devcontainer/devcontainer.json` and a README with disposable-branch Git checks. |
| Project creation | The form returned “Check the project settings” for the username-prefixed Bitbucket clone URL. The project validator rejects embedded user information. Retry with `https://bitbucket.org/asciionly/shiftbox-rc6-bitbucket-fixture.git` and select the review image’s resource profile for launch. |
| Workspace checkout | Revision 1 used the Small profile and the official rc6 image. Its VM enrolled, then failed at repository checkout. Created the Bitbucket review profile with the validated family, `t3.medium` and 32 GiB, verified it after reload, and saved fixture revision 2. Replacement workspace `bitbucket-rc6-review` ran the private guest `ami-06705e3fd42deeabd`. The devcontainer, browser IDE verification and setup hooks completed. The reviewer subsequently confirmed a successful launch, README edit, commit and push from the workspace. Git required the reviewer to configure a commit author name and email. |
