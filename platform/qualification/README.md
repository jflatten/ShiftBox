# On-demand AWS RC qualification

Use this workflow in the dedicated `shiftbox-testing` account. It validates
an already public immutable ShiftBox RC. The publisher owns the release
assets and the shared demo has its own deployment. Workflow credentials must
resolve to the independently confirmed testing account. None of these jobs
publish releases or use demo credentials.

## Budget and runtime

The phase-zero estimate runs locally with no AWS credentials or billing API.

```sh
python3 platform/qualification/cost.py
python3 platform/qualification/cost.py --mode staffed --headroom-usd 9.00
```

The second command demonstrates the admission boundary with an example
amount. A maintainer must substitute verified aggregate monthly headroom
under the **$30 AWS cap**. Deduct the month-to-date spend, expected remaining
demo and other recurring spend, the operator's permanent router and App secret,
and existing or planned publisher retention
before admitting a qualification window. Check payer coverage and delayed
charges. Actual aggregate headroom has not been verified.

| Scenario | Estimated incremental AWS cost | Planning ceiling |
| --- | ---: | ---: |
| Four isolated regional AMI boots and hosted change-set previews | $0.49 | $5.00 |
| Historical four-file release with staffed installation and recovery | $1.02 | $6.00 |
| Six-file release with staffed installation, two custom builds, canary, workspace and recovery | $2.09 | $9.00 |

Allow 45 minutes for the regional previews and probes. After removing the review
stacks, the workflow opens a four-hour operator window for distribution v3 or
one hour for a historical release. Run the two one-hour builders, canary,
workspace and recovery target sequentially alongside the Ohio controller. The
v3 allowance covers six hours including setup and independent teardown, both
32 GiB snapshots, compute, storage, egress, logging, DNS and secrets. Independent
cleanup has a 30-minute job window. The calculator uses
public list rates without relying on credits. The ceiling adds two hours of
running orphan allowance, 24 hours of retained storage and secrets, increased
traffic and logs, and hosted zone charges if teardown misses the AWS grace
period. It is an admission reserve. Billing may exceed it if a resource
cannot be deleted, data transfer exceeds the assumptions, or a run is
repeated. Reconcile the change after AWS posts the bill.

The Ohio stack uses existing outbound connectivity. The separate AMI probes
use their own disposable private VPC with no NAT and no public IP. The operator owns the
permanent router and GitHub App secret outside this estimate and workflow. The separate
publisher model estimates up to $6.57 per month per retained RC, assuming
four 32 GiB of billed standard snapshot data and four small versioned
template objects. Its estimated build and copy allowance is $3.03 before
runner, network, download, and retry costs. Stable promotion reuses the RC
assets. The cost calculator contains dated catalog links and line items.

[AWS on-demand rates](https://aws.amazon.com/ec2/pricing/on-demand/) · [NAT and IPv4](https://aws.amazon.com/vpc/pricing/) · [EBS and snapshots](https://aws.amazon.com/ebs/pricing/) · [Private DNS](https://aws.amazon.com/route53/pricing/) · [Secrets Manager](https://aws.amazon.com/secrets-manager/pricing/)

## Activate after review

1. Land the reviewed workflow on default `main` through the normal PR.
   GitHub requires the workflow on the default branch for dispatch and
   schedule. The workflow also verifies `jflatten/ShiftBox`, `main`, and
   the approved maintainer for manual operations. The scheduled sweeper
   uses the default branch.
2. In the verified testing account, review the Terraform in
   [qualification access](../terraform/qualification/main.tf) using
   `shiftbox-testing` and private inputs. It creates GitHub OIDC, when
   opted in, and two environment-bound OIDC roles. Input the four approved
   publisher bucket names and the confirmed publisher/account IDs. Supply
   a dedicated `shiftbox-qualification-cloudformation` service role with
   the least-privilege execution permissions reviewed against the exact RC
   template and AWS service actions. The module can attach a reviewed
   testing-account managed policy to that role. Review CloudFormation,
   ECS, EC2, Secrets Manager, Route 53, Cloud Map and Logs dependencies,
   named/scoped IAM and instance profiles, service-linked roles, and the
   ability to delete the stack with retained resources. The OIDC role can
   pass only this service role to CloudFormation. The cleanup OIDC role
   has neither creation permissions nor secret-value reads. Validate the
   live permission matrix and Organizations / Allowed AMIs settings before
   using either role.
3. Configure the GitHub environment `aws-qualification` for the deploy
   role and `aws-qualification-cleanup` for the cleanup role. Enforce
   `main` in both deployment branch policies. Require the approved
   maintainer's release-readiness and spend review before deployment.
   Keep unattended cleanup available without a human approval. The IAM
   audiences are `sts.amazonaws.com` and subjects are the exact repository
   and each named environment. Review who can edit workflows on `main`.
4. Set the protected account and role variables
   `SHIFTBOX_QUALIFICATION_ACCOUNT_ID`,
   `SHIFTBOX_RELEASE_PUBLISHER_ACCOUNT_ID`,
   `SHIFTBOX_QUALIFICATION_DEPLOY_ROLE_ARN`,
   `SHIFTBOX_QUALIFICATION_SERVICE_ROLE_ARN`, and
   `SHIFTBOX_QUALIFICATION_CLEANUP_ROLE_ARN`. The account values used by
   scheduled admission must be available to the applicable jobs. Use
   role variables scoped to their environments. Keep AWS access keys,
   Identity Center tokens, private CA keys, and browser state out of
   GitHub variables and artifacts.
5. Configure `SHIFTBOX_QUALIFICATION_SUBNETS` in the qualification environment
   as a JSON object keyed by the four release regions. Set each entry's
   `service` and `workspace` members to existing private subnet IDs owned
   by the testing account and in the same VPC. For example, one entry has the
   shape `"us-east-2":{"service":"subnet-0123456789abcdef0","workspace":"subnet-0123456789abcdef1"}`.
   The workflow verifies the IDs and derives the VPC and service AZ before
   creating any change sets. For the single template, set
   `SHIFTBOX_QUALIFICATION_BROWSER` in the environment to a JSON object
   with `zoneId`, `contactEmail`, and `privateCidr`. Use the approved
   testing-account Route 53 public zone, Let’s Encrypt contact, and source
   IPv4 range for the private browser route. The automated change sets
   are previews and the workflow discards them.
   For staffed runs, prepare the operator-managed private route and DNS,
   local browser/SSM client, GitHub App and permanent secret, private test
   repository, and testing-account SSO permission set. The workflow needs
   four available Standard On-Demand vCPUs in Ohio under quota `L-1216C47A`,
   after allowing for existing EC2 instances' default vCPU counts. Verify
   headroom under that quota before paying. Complete the catalog canary before
   starting the first workspace. Stop the
   workspace during the separate two-vCPU recovery target's residency and
   remove the restore target before restarting the workspace. The standalone
   regional probes are sequential and require two available vCPUs in each region.
   Keep the permanent router, secret and their dependent resources outside the
   reserved `sbq-<run-id>-<attempt>` names and ownership tags.
6. Keep `SHIFTBOX_QUALIFICATION_ENABLED` off until the exact RC, quota,
   verified budget headroom, and private fixtures are ready. Configure
   `SHIFTBOX_QUALIFICATION_SWEEP_ENABLED` independently so halting new runs
   does not halt cleanup. An occupied, stale, or unverifiable ownership
   namespace blocks a new paid run. Enable qualification only after review.

[GitHub workflow dispatch](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#workflow_dispatch) · [AWS OIDC environments](https://docs.github.com/en/actions/how-tos/secure-your-work/security-harden-deployments/oidc-in-aws) · [CloudFormation service role](https://docs.aws.amazon.com/AWSCloudFormation/latest/UserGuide/using-iam-servicerole.html)

## Operator workflow

Select **AWS RC qualification** on `main`. The default operation is
`estimate`, which has no AWS identity. For a separately approved paid run,
select `qualify`, enter the public RC tag and verified headroom, and select
whether a staffed operator is available. The workflow independently verifies
the prerelease, peeled Git tag, manifest, immutable GitHub asset digests,
versioned S3 template bytes and anonymous controller digest. The same group
serializes qualification and either cleanup path. GitHub can replace a queued
run with a newer pending run.

The workflow compares the published YAML with the file at the candidate
commit. It reviews a CREATE change set in each Region using the same YAML
and regional release inputs supplied by the Console link and installer.
It discards each preview and tests the exact AMI in a separate private
network. The probes verify instance status and encrypted root storage,
then destroy their resources. The run uses `sbq-<run-id>-<attempt>`
as its stack name. Probe names add `-p`.

After review, apply the qualification IAM change in the testing account
and confirm that the automation role can create, inspect, and discard its
named previews. Controller stack execution requires the staffed operator.

### Staffed Ohio installation

Start the staffed exercise after the job summary reports the window and the removal of the review stacks.
Open the Ohio link from the job summary. Use the reported run name as
the CloudFormation stack name. Select the preapproved private service and
workspace subnets and enter the run name plus `.internal` as the DNS
suffix. Keep **Browser access** set to **Private**. Select the same public
Route 53 zone, contact email and private source IPv4 range from the
qualification configuration. The operator reviews and accepts the
Let’s Encrypt subscriber agreement.

Before enabling the staffed lane, set
`SHIFTBOX_QUALIFICATION_STAFFED_SERVICE_ROLE_ARN` to the reviewed
`shiftbox-qualification-staffed-cloudformation` role. Verify that the role
can create and delete the exact stack, including its discovery Lambda,
managed IAM boundaries and private DNS resources. The staffed operator
passes this role to CloudFormation. The workflow uses separate review and
cleanup credentials. Set the stack tags `project=shiftbox`,
`cluster_name=<name>`, and `shiftbox_qualification_run=<name>`.

Review and execute one CREATE change set with named IAM acknowledgement.
Use the published stack policy and enable termination protection.
Verify the selected VPC and subnets, `PrivateZoneId`,
`PrivateBrowserDnsZoneId`, and the Cloud Map namespace and service IDs.
Confirm that the private DNS records resolve over the operator’s route.
Open `ManagementOrigin` and complete first login with the claim from
`SetupClaimSecretArn`. Verify PostgreSQL TLS, browser trust and an IDE
using the exact release image. Follow the full
[validation quickstart](../../specs/010-public-aws-distribution/quickstart.md#4-run-a-fresh-ohio-console-install-and-exercise-the-guided-cli).
Use the release-matched instructions for a historical staged template.

Run the reviewed recovery within the same stack's budget and window with
a separate empty scoped TLS PostgreSQL target. Tag its exact-owned private
EC2 instance, encrypted disk and attached resources with `project=shiftbox`,
`cluster_name=<name>`, and `shiftbox_qualification_component=restore`.
Use the existing private route and avoid a persistent recovery database. At the end of the window,
remove this run's external DNS forwarding and any temporary access entries
you added for it. Stop work so the workflow
can read back the exact staffed stack and check its
DNS outputs against the CloudFormation inventory. The independent cleanup
job then deletes the disposable stack. Verify teardown even if a gate remains
incomplete.

The automation artifact records the sanitized review and console handoff.
Staffed DNS readback confirms CloudFormation inventory and the candidate
template. The operator evidence covers the reviewed change set and live service
configuration, the browser, OIDC and Git checkout, operator-managed DNS and
private access, CLI resume, recovery, or completed teardown. Keep those
verified receipts in private operator evidence and combine them with the
selected candidate only after the approved review. A staffed session can
need another separately budgeted run for remaining acceptance gates, such as
an independent full CLI resume rehearsal. Do not qualify a payload from the
automation artifact alone.

### Six-file candidate evidence

Use the [joint acceptance walkthrough](../../specs/015-release-custom-ami/quickstart.md)
with the exact candidate, Ohio stack and controller selected above. Set
`RUN_LABEL` to the stack name (`sbq-<run-id>-<attempt>`). Copy both planned
build IDs and the generated key name from the job summary into the private
receipts before starting either builder. Record the identity of the existing
key supplied for the customized build separately.

1. Record the release ID, six original GitHub asset IDs and independently verified
   hashes. Compare the pristine template and archive with the manifest. Verify
   the archived agent and raw public key against every regional catalog.
2. In separate empty directories build the pristine template using the latest
   eligible source and temporary key, then the customized template using the exact
   source and supplied key. Record both single-build manifest hashes, source and output
   AMIs, snapshots, encryption, ownership, guest version and key observations.
3. Before launching, configure the test project to bind
   `/usr/local/share/shiftbox-qualification/marker` on the host read-only at
   `/tmp/shiftbox-qualification-marker` inside the devcontainer. Record the project
   revision. Import the customized manifest in **AMI families**, verify canary
   enrollment and cleanup, and reload the validated family and saved profile.
   Record the fresh workspace's actual EC2 ImageId, enrollment, and the exact
   marker value read in the browser IDE. It must equal the custom build ID.
4. Remove the test profile references, retire the test image and end the workspace.
   Collect the independent cleanup job's outcome for this attempt and verify
   disappearance of both AMIs and snapshots, builders, generated key, canary,
   workspace and volumes. Verify the supplied key and shared network still exist.

The reviewer assembles `customAmiBuild` from the private receipts using the
[qualification schema](../manifests/qualification.schema.json). Include the exact
run, both build records, fingerprint observations, UI reloads, workspace ImageId,
marker value and cleanup outcomes. Retain the raw private receipts with the run
record. Only submit passing evidence after the operator and independent cleanup
have finished successfully. A declined, skipped, interrupted or failed exercise
leaves its observations open. The automated preview and the elapsed staffed
window supply no proof of a custom workspace. Perform teardown for such runs as well.

## Workspace security qualification

Run the [security acceptance exercises](../../specs/021-add-workspace-security/quickstart.md)
against the same immutable RC throughout. The regional probes, private
staffed installation and custom image exercise remain required. Budget
the additional public installation, concurrent guests, legacy guest and
collector fixtures separately. Verify cost and vCPU headroom before each
window. Keep the staffed workflow private and respect its sequential
resource limits. Schedule a separate approved window for tests that
require more capacity or time.

### Deployment matrix

Use the `shiftbox-testing` profile and verify account `888293065132`.
Inventory deployments before live actions. Match the selected stack,
management URL and running controller to the approved run. Keep the RC
tag, peeled commit, release ID, manifest hash, controller image digest,
template version and hash, and exact regional AMI IDs together. Recheck
them when resuming. A rebuilt image or changed template requires fresh
qualification.

| Scope | Required evidence |
| --- | --- |
| Each of `us-east-1`, `us-east-2`, `us-west-1` and `us-west-2` | Record the reviewed hosted CREATE preview and its removal, catalog owner and AMI match, isolated boot, instance checks, encrypted root volume and verified cleanup for each Region. |
| Fresh private and fresh public installations in Ohio | Record two independent runs. In each, deploy one reviewed CREATE change set, then complete first login and activation at the stack's management URL. Verify database TLS, browser certificate trust, intended access boundary, DNS, IDE and private guest networking. Fail a flow that needs manual certificate setup, a second stack update or another activation task. |
| Both installations | Record ECS task revision, running digest, schema, guest release and actual workspace ImageId. Verify Off, export disabled and automatic security notices disabled on first login and reload. Confirm the signed-in administrator can configure security and that ordinary users cannot. |
| Upgrade and compatibility | Follow the [upgrade and recovery guide](../../docs/site/upgrade-recovery.md) with a verified backup. Check a retained legacy guest and a new supported Small guest. Preserve access and work, report unsupported coverage honestly and verify no automatic image replacement, guest upgrade or unpinned sensor download. |

### Staffed acceptance matrix

Use two administrators, two owners, two projects and disposable workspaces.
Prepare a private rules repository with reviewed commits A and B, a movable
tag and invalid revisions, plus two isolated HTTPS collectors. Use dummy
files and synthetic markers. Record UTC times, expected and observed
results and sanitized receipts for each [success criterion](../../specs/021-add-workspace-security/spec.md).

| Criteria | Exercise and pass condition |
| --- | --- |
| SC-001, SC-004 | Capture setup before agent verification. Exercise credential read, protected settings write and container management access without an agent. All three appear within 60 seconds. Routine work produces zero high-severity findings. Interrupt each source separately. Show the gap within two minutes and require fresh evidence after restart and rebuild. |
| SC-002, SC-003 | Pair ten native Claude Desktop SSH sessions Off and Monitor on the same eligible seat. Preserve every permission outcome without new credentials. Run ten trials per supported decision. Verify file effects, approval before execution, declined and unanswered prompts, unmatched requests, hook loss and broker interruption. Exclude simulated hooks from native counts. |
| SC-005–007 | Test owner isolation, stale guests and revoked access. Find zero marker leaks in storage, logs, history, browser, notices, audit and receiver. Time a review under three minutes and reload assignment, note and reason. Cancelled and unauthorized stops leave work running. Reconcile a lost provider reply once and verify project, home and volume markers after restart. |
| SC-008–010 | Compare both sources and project filters. Change global policy, independent overrides, inheritance and rollback in two open sessions. Move and delete tags before and after selection. Match immutable commits and unchanged history. On partial staging failure retain the previous complete pair on that guest. Check immediate rollout elsewhere, offline reconnect, stale acknowledgement, reload and uninterrupted sessions. |
| SC-011–013 | Check one block versus one prediction and a quiet unhealthy guest. Separately group 12 blocks and one prediction, resolve and repeat three blocks. Verify linked recurrence, drill-down totals and draft retention across pause and reconnect. For each source in each enabled mode, ten Critical events then recurrence yield two notices per administrator, zero for others. Verify disabled and lower-severity cases, independent dismissal and publication recovery. |
| SC-014–016 | Route one collector to two destinations. Verify three matching IDs and zero excluded events across all filters. Disable delivery and confirm local continuity. Exercise throttling, partial rejection, uncertain replies, outage, restart, manual retry and separate age and capacity overflow. Reconcile IDs, oldest pending age, loss counts and unchanged local history. |
| SC-017–018 | Exercise every authentication mode under public and private trust. Invalid certificates and hostnames must send no alerts. With ten pending IDs per trial verify transfer, discard, cancellation, credential rotation and authority loss. Check audit counts, redaction and all ten local occurrences. |
| SC-019–020 | Lose the intake reply, then replay identical and conflicting records. Retain one occurrence, eligible notice and queue entry. Lose a policy acknowledgement and reconnect without a second switch. Replace a pending ID at equal count during destination review. Reject stale confirmation without rerouting or loss. Complete the restore exercise below. |

### Small workspace measurements

Record instance type, vCPUs, memory, disk, kernel, driver, sensor and
plugin versions, checksums, licenses, protocol and catalog compatibility,
client versions and rule commit. On the same Small profile repeat the
same shell, build and test workload in Off, Monitor and Enforce. Record
sample interval, run order, repetitions, elapsed time and CPU seconds.
Measure combined resident memory across workers during steady operation
and while both pairs overlap on a switch. Record overlap duration, peak
memory, kernel drops, rejected reports, gaps and duplicate events.
Separate build costs from sensor costs. Compare each run with Off and
report sampling limits. Missing measurements or unresolved compatibility
or resource concerns block promotion pending review.

### Restore and exit

1. Queue known IDs and request a checkpoint during dispatch. Verify the
   writer drains or the checkpoint fails safely. Verify the encrypted
   backup. Let a guest advance to a newer policy and record its revision.
   Check ordinary restart resumes eligible delivery with the original IDs.
2. Use the separate empty TLS PostgreSQL target for a same-installation
   restore. Keep one active controller. Follow the staffed shutdown and
   quota rules above. Verify sealed credentials, zero outbound deliveries
   and zero policy replacements before review.
3. Reconcile identities, provider ownership and workspace generations.
   Review the destination, pending count, credential readiness and
   conflicting recorded revisions. Test stale approval and role loss.
   Save as an authorized administrator, reload and verify the audit
   decision before activation. Expired credentials must keep delivery
   on hold until replaced. On reconnect verify newer guest policy
   survives and eligible replays keep their IDs.
4. Restore the approved baseline, disable trial exports and check service
   health. Remove disposable workspaces and disks, archive trial projects,
   disable trial profiles and retire only run-owned test images. Remove
   temporary collectors, credentials and fixtures. Complete the independent
   teardown below, including the recovery target. Verify retained assets
   against the starting inventory.

Record results in the [security evidence log](../../specs/021-add-workspace-security/evidence.md).
Keep private receipts separate. Exclude credentials, raw tool input,
browser sessions and unsanitized traces. Mark failed, skipped or unverified
checks open. Block stable promotion until all rows and cleanup pass on
the exact candidate. Retain the existing deployment if a gate fails.

## Teardown and recovery

The immediate job uses independent cleanup credentials even when validation
fails. An authenticated `cleanup` dispatch and scheduled sweeper share the
same concurrency group. The scheduled sweep uses GitHub run status,
original attempt, authorized workflow and a 30-minute terminal grace. It
skips active or recently finished runs and fails closed on unfamiliar run
evidence. Schedules may be delayed or disabled by GitHub. Use the manual
cleanup dispatch and a scoped operator inspection if a sweep is missed or
fails. An operator watches teardown rather than assuming the timer is an
AWS lease.

The cleanup script starts from verified account, resource tags, run name,
stack ARN and owned nondefault VPC. It drains owned workload instances,
deletes CloudFormation stacks, inspects regular resource outcomes, checks
native NAT state, and separately removes retained installation volumes and
disposable database secrets. Regional cleanup can reconcile exact run-tagged
probe resources when Terraform state died with a runner. Unresolved regular
resources, unexpected tags/names, orphaned dependencies, or inability to
prove ownership fail the check. Resolve the reported resource on its original
stack or approved private test scope. Cleanup does not select the default
VPC, shared resources, GitHub App secret, public AMIs, or release buckets.

The staffed operator records removal of run-specific routes, DNS and client
trust, then verifies the permanent router and App secret remain available.
Record private route, split-DNS, browser trust and denied public-access evidence
for the operator-managed connection. Release qualification remains open until
the exact release's acceptance checks and teardown are complete.
