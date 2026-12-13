# ShiftBox testing inventory

Use this check before either power operation. Work from live IDs on every run.
Run the commands separately and stop on errors. Keep the profile and region on
**every** AWS call, including retries, waiters and diagnostics.

## Verify AWS identity first

```sh
aws sts get-caller-identity --profile shiftbox-testing --region us-east-2 --query Account --output text
```

Continue to inventory only if the command succeeds and returns exactly
`888293065132`. Never fall back to another profile.

- For missing, expired or invalid credentials, pause and ask the user
  “Please authenticate locally with the `shiftbox-testing` AWS profile and
  let me know when you're signed in.” Wait for their reply, then rerun the
  same identity check before proceeding. Never ask for credentials in chat.
- For a different account or any other error, stop and report the mismatch
  or error. Retry from this step after the issue is resolved.

This checks identity only. Stop on any subsequent access denial and report
the failed operation.

## Identify the deployments and the router

```sh
aws cloudformation describe-stacks --profile shiftbox-testing --region us-east-2 \
  --query 'Stacks[].{stack:StackName,state:StackStatus,origin:Outputs[?OutputKey==`ManagementOrigin`].OutputValue|[0]}' --output json
aws ecs list-clusters --profile shiftbox-testing --region us-east-2
aws ec2 describe-instances --profile shiftbox-testing --region us-east-2 \
  --filters Name=instance-state-name,Values=pending,running,stopping,stopped \
  --query 'Reservations[].Instances[].{id:InstanceId,state:State.Name,root:RootDeviceType,volumes:BlockDeviceMappings[].Ebs.VolumeId,tags:Tags[?starts_with(Key,`aws:`) || starts_with(Key,`shiftbox-`) || Key==`Name`]}' --output json
```

- Resolve the shared router separately. Set `stack=shiftbox-testing-tailscale-router`
  and run the resource lookup below. Require a stable stack and exactly one
  `Router` of type `AWS::EC2::Instance`. Set `router` to its physical ID.
  Match the EC2 stack name and logical ID tags, EBS root and absence of Auto
  Scaling membership. Recheck this mapping before any router power change.
  Never select by project tag, name prefix, subnet or power state alone.
  If missing or ambiguous, skip router changes and report the issue.
  Never use the router as an ECS host or operate on other routers.
- Match clusters to stacks, including deployments with zero tasks. For each
  candidate set `stack` to the exact stack name and inspect its resources.

```sh
aws cloudformation list-stack-resources --profile shiftbox-testing --region us-east-2 \
  --stack-name "$stack" --query 'StackResourceSummaries[].[LogicalResourceId,ResourceType,PhysicalResourceId,ResourceStatus]' --output json
```

For ECS deployments only, require the [ShiftBox template](../../../../platform/cloudformation/aws/template.yaml)
layout and a stable stack with an HTTPS `ManagementOrigin`. Bind the following
values for **one stack at a time**.

| Logical resource | Required match |
| --- | --- |
| `Cluster` | Set `cluster` to its physical ECS cluster name, matching the stack. |
| `ControllerService`, `PostgresService` | The exact service ARNs for `controller` and `postgres` in that cluster. |
| `EcsHost` | Set `host` to this one standalone, EBS-backed EC2 instance. Check its CloudFormation stack and logical ID tags and exclude Auto Scaling members. |
| `InstallationVolume`, `RegistryCacheVolume` | Verify the installation disk and any stack-defined cache disk remain attached to this host. |

```sh
aws ecs list-services --profile shiftbox-testing --region us-east-2 --cluster "$cluster"
aws ecs describe-services --profile shiftbox-testing --region us-east-2 --cluster "$cluster" \
  --services controller postgres --query '{errors:failures,services:services[].[serviceArn,status,launchType,desiredCount,runningCount,pendingCount,deployments[].rolloutState]}' --output json
aws ecs list-tasks --profile shiftbox-testing --region us-east-2 --cluster "$cluster"
aws ecs list-container-instances --profile shiftbox-testing --region us-east-2 --cluster "$cluster"
```

Check both services are `ACTIVE` with EC2 launch type and desired counts of
zero or one. Use `ecs describe-tasks` and `ecs describe-container-instances`
on returned ARNs to confirm task groups, placement and agent connectivity.
An offline host may have a disconnected agent or no current registration.
Skip and report conflicting mappings, extra services or unrelated tasks,
in-progress deployments, maintenance and unexpected counts. Treat AWS
`failures` entries as errors even when the CLI exits successfully.

## Confirm scope before writing

List stack names, management URLs, hosts, service counts, router ID and state,
and excluded resources.
A direct `$goodnight` or `$goodmorning` command targets all verified ShiftBox
testing deployments and the shared router by default. For a narrower request,
leave the router unchanged unless explicitly included. For an ambiguous
request with multiple candidates, ask which to use and wait per
[AGENTS.md](../../../../AGENTS.md). A greeting, question or dry run authorizes
no changes. If another operator is handling a transition, observe only.

Recheck the selected stack and IDs before acting. These are temporary runtime
changes. Never deploy, delete or edit stacks, replace tasks or hosts manually,
change disks or networking, or operate on workspace EC2 instances. Stack
updates require the separate change-set workflow. For a timeout or uncertain
write, reread actual state before any retry. If still unresolved, make no more
changes to that deployment. Report the last verified step and check ECS events
and CloudWatch logs. Continue with other independently verified stacks.
