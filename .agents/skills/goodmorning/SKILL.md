---
name: goodmorning
description: Start the Tailscale router and all ShiftBox ECS deployments in shiftbox-testing after an overnight shutdown. Use for an explicit testing startup or $goodmorning request. Verify PostgreSQL and each management URL.
---

# Good morning

## Verify AWS access first

Before inventory or any other AWS call, run `aws sts get-caller-identity`
using the [shared identity check](../goodnight/references/inventory.md#verify-aws-identity-first).
If credentials are missing or expired, ask the user to authenticate with
`shiftbox-testing` and wait. Resume only after the check succeeds for
account `888293065132` in `us-east-2`. Complete the remaining inventory
and scope checks before making changes.

Include stopped hosts even when no tasks are running.

## Start the shared Tailscale router once

Before starting hosts, start the verified in-scope router only if stopped.
If stopping, wait for `instance-stopped` and recheck ownership first.
For pending or running instances skip the start and check readiness.

```sh
aws ec2 start-instances --profile shiftbox-testing --region us-east-2 --instance-ids "$router"
aws ec2 wait instance-running --profile shiftbox-testing --region us-east-2 --instance-ids "$router"
aws ec2 wait instance-status-ok --profile shiftbox-testing --region us-east-2 --instance-ids "$router"
aws ec2 describe-instance-status --profile shiftbox-testing --region us-east-2 --instance-ids "$router"
```

Require both system and instance checks to be `ok` for the same ID.
If router readiness fails, report it separately and continue with verified
deployments. Verify private DNS and HTTPS from the tailnet in the access
check below before declaring private access restored.

Repeat the remaining steps for each verified deployment using its own
`cluster`, `host` and `ManagementOrigin`.

## Start the existing host

Start only a stopped `EcsHost`. If stopping, wait for `instance-stopped`
and recheck ownership first. For pending or running hosts skip the start
command. Never reboot an already running host.

```sh
aws ec2 start-instances --profile shiftbox-testing --region us-east-2 --instance-ids "$host"
aws ec2 wait instance-running --profile shiftbox-testing --region us-east-2 --instance-ids "$host"
aws ec2 wait instance-status-ok --profile shiftbox-testing --region us-east-2 --instance-ids "$host"
aws ec2 describe-instance-status --profile shiftbox-testing --region us-east-2 --instance-ids "$host"
```

Require both instance and system checks to be `ok`. Re-list ECS container
instances and set `container` to the current registration ARN for this host.
Poll for up to ten minutes for the same EC2 ID, `ACTIVE` and `agentConnected=true`.
The host mounts the installation volume before ECS starts. If registration
fails, check disk attachments and agent status. Do not initialize a disk.

```sh
aws ecs list-container-instances --profile shiftbox-testing --region us-east-2 --cluster "$cluster"
aws ecs describe-container-instances --profile shiftbox-testing --region us-east-2 --cluster "$cluster" --container-instances "$container"
```

## Restore PostgreSQL before the controller

1. Set `service=postgres`. Restore the template's single replica only when
   desired count is zero. If already one, skip the update and wait for
   readiness. After a host-only stop with both counts still at one, ECS
   can launch both services together. Check database readiness first and
   let ECS reconcile a failed controller task without forcing a redeploy.

   ```sh
   aws ecs update-service --profile shiftbox-testing --region us-east-2 --cluster "$cluster" --service "$service" --desired-count 1 --query service.desiredCount
   aws ecs wait services-stable --profile shiftbox-testing --region us-east-2 --cluster "$cluster" --services "$service"
   aws ecs list-tasks --profile shiftbox-testing --region us-east-2 --cluster "$cluster" --service-name "$service"
   ```

2. Set `task` to the current task ARN. Require one desired, one running,
   zero pending and a `RUNNING` task on the verified host. For PostgreSQL
   also wait for `HEALTHY` from the template's `pg_isready` check. Re-list
   if ECS replaces a task. Bound readiness polling to ten minutes.

   ```sh
   aws ecs describe-tasks --profile shiftbox-testing --region us-east-2 --cluster "$cluster" --tasks "$task" \
     --query '{errors:failures,tasks:tasks[].[group,containerInstanceArn,lastStatus,healthStatus,stoppedReason]}' --output json
   ```

3. Only after PostgreSQL is healthy, repeat steps 1 and 2 with
   `service=controller`. Verify the application over HTTPS below. The
   controller may report `UNKNOWN` for ECS container health.

## Verify access

Open each stack's exact `ManagementOrigin` from the allowed network with TLS
verification enabled. Allow time for DNS and service discovery to refresh.
Confirm the expected ShiftBox sign-in page or existing signed-in UI. On
unexpected first-time setup, stop and report it without activating anything.
Distinguish a DNS, VPN or certificate problem from an ECS failure.

Repeat the inventory. Report each management URL, host state, both service
counts, database health, browser result and the router ID, action, final state
and health checks. Mark incomplete checks and failed stacks explicitly.
Leave workspace instances in their existing state.
