# Workspace lifecycle and providers

The [original decisions](shiftbox-design-decisions.md) establish data preservation and provider reconciliation. The [current deployment](aws-deployment-architecture.md) uses EC2.

## Artifacts and runtime baseline

Packer builds the release workspace AMI from Ubuntu 24.04 LTS Minimal amd64. The image contains the guest agent, Docker, Dev Container CLI, browser IDE and recovery tooling. Each launch creates one private EC2 instance with its own encrypted EBS root disk. The guest enrolls on its first boot. Project containers use glibc-based amd64 Linux, with one primary devcontainer.

The regional starter catalog seeds Small, Medium and Large resource profiles on eligible fresh installations. A profile selects the EC2 size, disk and either a pinned AMI or a family of compatible validated images. The launch records the resolved AMI. Changing a profile affects future launches. Existing workspaces retain their OS image and can receive compatible signed guest-agent updates. [Platform configuration](../../docs/site/configure.md#workspace-sizes-and-capacity) · [EC2 enrollment](certificates-and-guest-trust.md)

## Templates and admission

A launch records template revision, repository configuration, owner, exact image, resolved CPU/RAM/disk and secret references. Later template/profile edits affect future launches; authorization and secret values remain live.

Administrators define T-shirt sizes and budgets. Reserve CPU/RAM on accepted start until provider-confirmed stop/deletion; account disk until verified deletion. Retain reservations after uncertain outcomes. Over-capacity starts fail clearly—no implicit queue, eviction or resize. Scheduled maintenance obeys the same budgets.

## Desired state and observed state

![Workspace lifecycle](diagrams/workspace-lifecycle.svg)

The diagram is an engineering state model. Keep desired state separate from observed status and phase-specific failure. `Stopped` is not `Deleted`; `Unreachable` is not proof of either.

| Operation | Completion evidence |
| --- | --- |
| Provision | Correct provider VM/owned resources inventoried; unique identity; enrollment completed |
| Start | Provider running, agent authenticated, project setup progresses |
| Open IDE | Agent/container ready, Dev Container `waitFor` reached, actual proxied browser IDE functional |
| Rebuild | Replaced disposable container layers while retained mounts remain intact |
| Stop | Provider confirms stopped; CPU/RAM released, disk retained |
| Destroy | Provider confirms all inventoried workspace-owned resources removed; shared resources preserved |
| Repair | Trusted environment opens retained project without executing failed repository hooks/tasks/extensions |

Use durable operation IDs and workspace generations. Repeated requests return/reconcile the same logical operation; uncertain network outcomes do not trigger blind duplicate creation/destruction. Before committing destructive action, recheck current authorization, activity, policy and desired state.

The standard Dev Container CLI executes image/Dockerfile, Features and lifecycle hooks. Honor the repository's `waitFor` connection gate; later hooks can continue with separate visible progress. TCP reachability alone is not IDE readiness. [Dev Container lifecycle](https://github.com/devcontainers/spec/blob/main/docs/specs/devcontainerjson-reference.md#lifecycle-scripts)

## Storage and repair

One VM-owned persistent disk holds the platform OS and retained areas. Preserve:

- Repository working files.
- The actual developer user's home, including IDE settings/extensions stored there.
- Application data explicitly declared in persistent mounts.

Container writable layers and build caches are disposable. The controller can retain public registry layers and eligible finished devcontainer images on a separate cache volume. Both share a storage budget. A finished image is scoped to its project and checked against the launching user's current repository access. A cache-only failure falls back to a local build. Each launch gets its own checkout and still runs its setup. [Image caching](../../docs/site/configure.md#image-caching)

The workspace owner can inspect bounded guest build/setup output in Logs. Performance records provider, guest and controller timings for a launch or start. [Workspace progress](../../docs/site/workspaces.md#opening-services-and-checking-progress)

The retained home follows the configured devcontainer developer. [Storage validation](validation-and-engineering-defaults.md#mandatory-release-validation)

Reboot, stop/start and rebuild preserve retained data. **VM destruction loses it.** ShiftBox does not back up VM data; the developer must persist work externally, commonly Git.

Repair is opt-in for configuration/build/required-hook/IDE failures when VM and guest service are healthy. It uses a platform-supplied known-good environment, requires no prohibited download, preserves diagnostics/files and does not reset Git. VM/agent failure instead uses infrastructure or enrollment recovery.

## Network capabilities

The EC2 adapter advertises the shared network mode. Workspaces use the operator-supplied private subnet and stack workspace security group. Routing and egress determine which Git, registry and package endpoints the guest can reach. ShiftBox exposes a policy only when the selected provider can enforce it. A project setting cannot grant a new outbound path. [EC2 capabilities](../../internal/provider/ec2/provider.go) · [VPC requirements](../../docs/site/install.md#prepare-your-vpc-and-subnets)

## Inactivity and destructive retention

The controller owns the shutdown deadline. Trusted keyboard or pointer input in the browser IDE, a fresh `shiftbox watch <PID>` lease and meaningful SSH command or client input can renew it. CPU load, an open idle tab and SSH keep-alive packets do not renew the clock. With Claude Code enabled on a compatible guest, a sampled working task can renew the timer even after the Mac disconnects. Once all observed work finishes or waits for input, the full idle interval begins. A short task can fall between samples. [Activity contract](../../specs/003-workspace-keep-alive/tasks.md) · [Desktop activity](../../docs/site/workspaces.md#running-a-claude-task-while-your-computer-is-offline)

Fresh installations default to a 30-minute inactivity shutdown. Administrators set the allowed intervals, including Unlimited, and the workspace owner selects an allowed value. An authorized saved SSH connection can wake an inactivity-stopped workspace. An accepted manual stop persists a block on automatic starts across retries and controller restart. A deliberate Start or an authorized service action in the workspace row can resume it. [Stop and resume](../../docs/site/workspaces.md#keeping-files-between-sessions)

Automatic deletion is disabled until configured. Admins set limits; owners may select shorter retention. Known host/controller outage time counts, followed by reconciliation and visible recovery grace before overdue destruction.

Q151 authorizes a configured retention deletion to request graceful shutdown, then force provider stop/delete after its timeout even if work is stuck. Fresh activity can reset the deadline before destruction commits. Warn about the data-loss boundary, serialize conflicting operations, and preserve failed cleanup/reservations until removal is verified. This does not create workspace backups or a storage-pressure deletion permission.

## Guest updates and maintenance

Controller release N supports guest releases N and N−1. Every retained workspace must reach the currently deployed controller release before advancing again; stopped, unreachable and rolled-back workspaces count. New-image admission also checks compatibility.

At the next poll the guest stages an authenticated update, then activates at a safe lifecycle boundary. Independent supervision retains the previous executable and recoverable state; success requires functional authenticated operation. On failure, roll back and show the error. Do not repeat the same failed artifact every poll; an administrator retries or supplies a corrected compatible artifact.

Scheduled maintenance lets users update before a deadline, then proceeds without further acknowledgement. Boot previously stopped VMs in management-only mode, enroll if needed, update and verify, then return to stopped unless a newer authorized desired-state change applies. Preserve running workloads where possible; brief proxy reconnect is acceptable. Maintenance is not user activity and must not race retention deletion.

**Maintenance cannot force-kill unsafe work.** Hung operations and real update failures require administrator intervention and retain the controller upgrade gate. Retention-authorized deletion has separate destructive authority. An unavailable controller or provider cannot meet a guaranteed wall-clock completion deadline.

All of these guarantees need the concrete [validation scenarios](validation-and-engineering-defaults.md); the provider abstraction alone does not establish them.
