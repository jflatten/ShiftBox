# ShiftBox design readback

ShiftBox runs in one organization's AWS account and existing VPC. One active Go controller serves the browser application, manages workspace intent and brokers access. PostgreSQL runs as a separate ECS service on the same EC2 host. Each workspace has its own private EC2 instance, encrypted EBS disk and primary devcontainer. The guest initiates authenticated connections back to the controller.

![AWS control plane, developer clients and private workspace](diagrams/system-architecture.svg)

## Read the design

| Question | Reference |
| --- | --- |
| What does the operator deploy, and which artifacts are qualified? | [AWS deployment architecture](aws-deployment-architecture.md) · [Installation guide](../../docs/site/install.md) |
| Which components own state, credentials and connections? | [Architecture and communication](architecture-and-communication.md) · [Technology decisions](technology-decisions.md) |
| What happens on launch, stop, rebuild and deletion? | [Workspace lifecycle and providers](workspace-lifecycle-and-providers.md) |
| Who may sign in, launch a project or open a workspace? | [Identity, access and browser security](identity-access-and-browser-security.md) |
| Which Git credentials and secrets reach the guest? | [Templates, secrets and Git](templates-secrets-and-git.md) |
| How does an instance enroll or return after its certificate expires? | [Certificates and guest trust](certificates-and-guest-trust.md) |
| Which state survives a failure, and how is it recovered? | [Operations, state and recovery](operations-state-and-recovery.md) · [Database diagrams](shiftbox-database-erd.md) |
| What evidence is required for a release? | [Validation and engineering defaults](validation-and-engineering-defaults.md) · [AWS qualification](../../platform/qualification/README.md) |

## Operating contracts

- **Install and activate.** Deploy one reviewed CloudFormation stack, then complete first-login setup at its management URL. The initial deployment prepares database TLS and the managed browser certificate for private or public HTTPS. Terraform owns the separately managed publisher, qualification infrastructure and shared development registry.
- **Authorize at the controller.** Dex authenticates people. ShiftBox controls membership, project launch and workspace access. An individual or group project grant lets a developer launch their own workspace. Each connection to an IDE, preview or helper service requires current authorization.
- **Treat the whole guest as untrusted.** Its identity scopes polling, secret retrieval and reverse tunnels to the workspace. Effective secret lookup uses User → Project → Organization. Repository access uses the workspace owner's personal GitHub or Bitbucket Cloud authorization.
- **Preserve work and reconcile infrastructure.** Project files, the developer's home and designated mounts survive stop/start and container rebuild. Workspace deletion removes the disk. A management backup covers installation and identity state. An uncertain provider result keeps the operation and its reservations pending until reconciliation.
- **Keep clients and execution distinct.** VS Code runs in the browser. A paired macOS helper provides SSH access to the same devcontainer and supports Claude Desktop on builds with the integration enabled and a compatible guest. The Mac is a developer client in this topology. [Workspace services](../../docs/site/workspaces.md)

## Decision history and release scope

The [original interview record](shiftbox-design-decisions.md) preserves Q1–Q155 and the November 13, 2026 confirmation. The [confirmed November readback](https://github.com/jflatten/ShiftBox/blob/32376bdc781991e85cb4e18c07673727d0609496/documentation/architecture/design-readback.md) is available at its historical revision. The [constitution](../../.specify/memory/constitution.md#architecture-constraints) supersedes the original UTM-first deployment order. Native Mac/UTM installation and its provider-specific research are legacy references. Later feature contracts cover local MFA, group sharing, Bitbucket, SSH and Claude Desktop. An installed release's manifest, compatible guest and qualification evidence determine which features operators can use. [Release guidance](../../docs/site/index.md)

The topology and lifecycle diagrams have editable Mermaid companions in [diagrams](diagrams/). The AWS and database pages include editable source beside each SVG.
