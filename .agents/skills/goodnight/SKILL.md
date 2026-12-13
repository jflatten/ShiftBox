---
name: goodnight
description: Pause all ShiftBox ECS deployments in shiftbox-testing for the night to save EC2 costs. Use for an explicit testing shutdown or $goodnight request. Keep the Tailscale router running.
---

# Goodnight

Run the [testing inventory and scope checks](references/inventory.md) first.
Use only `shiftbox-testing`, account `888293065132`, region `us-east-2`.
Never stop the Tailscale router. Repeat the steps below for each verified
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

Repeat the inventory. Report each stack and URL, both services at zero,
whether the same host stopped with disks attached, and whether the same
Tailscale router is still running. List exceptions and continuing costs such as
EBS, networking, the router and any running workspaces. Use
[goodmorning](../goodmorning/SKILL.md) to resume.
