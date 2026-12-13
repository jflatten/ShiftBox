---
name: goodnight
description: Pause all ShiftBox ECS deployments in shiftbox-testing for the night to save EC2 costs. Use for an explicit testing shutdown or $goodnight request. Stop the shared Tailscale router last.
---

# Goodnight

## Verify AWS access first

Before inventory or any other AWS call, run `aws sts get-caller-identity`
using the [shared identity check](references/inventory.md#verify-aws-identity-first).
If credentials are missing or expired, ask the user to authenticate with
`shiftbox-testing` and wait. Resume only after the check succeeds for
account `888293065132` in `us-east-2`. Complete the remaining inventory
and scope checks before making changes.

Repeat the service and host steps for each verified
deployment, using its own `cluster` and `host`.

Stopping the controller interrupts browser and IDE access. Report running
workspaces (tag `shiftbox-workspace`) and any active work before shutdown.
If work is in progress, pause for coordination. Leave workspace power changes
to ShiftBox. A stopped controller cannot enforce idle shutdown.

## Stop the services in order

1. Set `service=controller`. Record the current task ARN(s) **before** scaling.
   If desired count is already zero, skip the update and verify shutdown.
   Otherwise change only the desired count. Never stop individual tasks
   while ECS is configured to replace them.

   ```sh
   aws ecs list-tasks --profile shiftbox-testing --region us-east-2 --cluster "$cluster" --service-name "$service"
   aws ecs update-service --profile shiftbox-testing --region us-east-2 --cluster "$cluster" --service "$service" --desired-count 0 --query service.desiredCount
   aws ecs wait services-stable --profile shiftbox-testing --region us-east-2 --cluster "$cluster" --services "$service"
   ```

2. For each recorded task set `task` to its ARN and wait for actual exit.
   Also inspect recent `ecs list-tasks --desired-status STOPPED`
   results for this service with `ecs describe-tasks` and wait for any
   whose `lastStatus` is still transitioning. The [service waiter](https://docs.aws.amazon.com/cli/latest/reference/ecs/wait/services-stable.html)
   checks counts and deployments, so it can finish before shutdown completes.

   ```sh
   aws ecs wait tasks-stopped --profile shiftbox-testing --region us-east-2 --cluster "$cluster" --tasks "$task"
   ```

3. Verify zero desired, running and pending tasks for this service, with
   no tasks still stopping. Only after the controller exits, repeat steps
   1 and 2 and the count checks with `service=postgres`. If the controller
   fails to stop, leave PostgreSQL and the host up.

## Stop the EC2 host and verify

Recheck both services, the cluster task list and the matching container
instance. Require zero desired, running and pending counts and no remaining
work on the host. If any task is still exiting or unaccounted for, **do not
stop the host**. Never force a shutdown.

For a running `EcsHost`, request a normal stop. For `stopping`, only wait.
For `stopped`, verify the final state without starting it.

```sh
aws ec2 stop-instances --profile shiftbox-testing --region us-east-2 --instance-ids "$host"
aws ec2 wait instance-stopped --profile shiftbox-testing --region us-east-2 --instance-ids "$host"
```

## Stop the shared Tailscale router once

Repeat the full inventory after the host loop. Stop the in-scope router
only after confirming every testing deployment has both services at zero,
no remaining tasks and its host stopped. Leave the router up if any
deployment was skipped, failed or remains unverified, or if active work
still needs private access. Report the reason.

For the verified running router, request a normal stop. If already stopping,
only wait. If stopped, only verify. For any other state, skip and report.

```sh
aws ec2 stop-instances --profile shiftbox-testing --region us-east-2 --instance-ids "$router"
aws ec2 wait instance-stopped --profile shiftbox-testing --region us-east-2 --instance-ids "$router"
```

Repeat the inventory. Report each stack and URL, both service counts,
host state and attached disks, plus the router ID, action and final state.
List exceptions and continuing costs such as EBS, networking and any
running instances. Use [goodmorning](../goodmorning/SKILL.md) to resume.
