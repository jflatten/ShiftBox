# ShiftBox Constitution

## Core Principles

### I. KEEP IT SIMPLE STUPID (KISS)

KISS governs every design and implementation choice. Teams MUST choose the smallest
solution that meets the approved requirements and preserves the security, data,
and operational contracts. Use existing code, standards, and dependencies where
they fit. Keep code readable and use comments to explain intent that the code
cannot convey. A proposal that adds a dependency, service, or abstraction MUST name
the current requirement it serves and explain why a simpler approach falls short.

### II. Keep Ownership and Trust Explicit

ShiftBox MUST own workspace intent, authorization, and reconciliation. VM providers
MUST own machine infrastructure, and guest services MUST handle work inside their
own VMs. Treat the entire guest as untrusted. Keep provider credentials, signing
keys, and controller authority outside guests. Authorize each workspace access
and secret retrieval at the controller. Keep browser management credentials out
of IDE and preview traffic. Advertise only network controls the provider can enforce.

### III. Preserve Work and Reconcile Before Acting

Designated workspace files MUST survive reboot, stop/start, and container rebuild.
The UI MUST communicate that VM destruction loses those files and that management
backups cover controller and identity state. Destructive actions MUST follow current
authorization or explicitly configured retention policy. After a crash, timeout,
or uncertain response, reconcile actual provider state before retrying side effects.
Release reservations only after the provider confirms the relevant stop or removal.
Maintenance MUST preserve the agreed safe upgrade boundary.

### IV. Test First and Verify Real Failure Paths

Write unit tests before implementing code. Every test MUST include a comment that
explains the behavior under test. Tests MUST cover realistic failures relevant to
the change, including authorization errors, retries, or partial failure where they
apply. Verify changed integration contracts against their supported configuration
before claiming support. Apply the functional and security release gates to the AWS
deployment. Stable promotion MUST use the same controller image digest, regional workspace
AMI IDs, and CloudFormation template bytes that passed qualification. Defer scaling and
load tests until the product is fully implemented.

### V. Make Workflows Visible

Use Mantine Stepper for a fixed sequence of at least three distinct user-facing steps when
seeing progress helps users know what comes next. The indicator MUST update as users advance.
Short tasks, such as entering a one-time code or confirming an authenticator reset, MUST use
a focused form or confirmation dialog with inline feedback.
[IBM Carbon progress indicator guidance](https://carbondesignsystem.com/components/progress-indicator/usage/)

Use Mantine controls, consult the Mantine MCP server when selecting components, and apply the
project's branding assets from `branding/`. Show actionable failures and make
destructive consequences clear before users commit. Verify keyboard access and
focus behavior for affected workflows. Operator-facing changes MUST ship with discoverable
admin controls that show current state and enforce permissions and validation. Verify
persistent settings end to end by saving them and reloading the signed-in browser UI.

## Architecture Constraints

AWS is the primary self-hosted deployment for one organization in its own VPC.
The native macOS installation using UTM is deprecated. New installation guidance and
release qualification MUST target AWS. UTM-specific provisioning and recovery checks
apply only to work on the legacy installation.

Run one active Go controller and PostgreSQL as separate ECS services on a shared EC2
host. Each workspace MUST run in its own private EC2 instance with a dedicated EBS disk,
a Packer-built Ubuntu 24.04 LTS Minimal amd64 AMI, and one primary devcontainer.
VS Code Browser is the initial IDE.

Fresh installations MUST take exactly two operator steps for both private and public
browser access. First, deploy one stack from the canonical CloudFormation template.
Then complete first-login setup and activation in the browser at the stack's management
URL. The initial stack MUST bootstrap all stack-owned prerequisites, including database
TLS and any managed browser certificate, so activation succeeds on the first deployment.
Use reviewed CloudFormation change sets for installation and updates. Use Terraform for
separately managed infrastructure such as the release publisher, qualification
infrastructure, and shared development registry.

The Go controller serves the static React, Next.js, TypeScript, and Mantine UI
over HTTPS. Dex owns authentication through OIDC. ShiftBox owns application
permissions. The AWS installation MUST use the stack's TLS-verified PostgreSQL service
with separate roles and schemas for ShiftBox and Dex. SQLite remains available for
bootstrap and local demo use.

Use the [design readback](../../documentation/architecture/design-readback.md) and
[decision record](../../documentation/architecture/shiftbox-design-decisions.md)
for detailed contracts. Where those records describe UTM as the first deployment or
defer EC2 to phase II, this amendment supersedes that sequence. Use the
[AWS installation guide](../../docs/site/install.md) for the current deployment contract. The
[technology register](../../documentation/architecture/technology-decisions.md)
records dependency choices and their status. Keep engineering proposals and
unvalidated integrations identified as such.

## Development Workflow

1. Read the architecture and applicable project guidance before writing a spec or
   changing code. Map the work to approved requirements and implement only the
   requested tasks.
2. During planning and review, check the change against KISS, ownership, failure
   handling, and user-visible behavior. Record the justification for any added
   complexity with the plan or change.
3. Write the relevant tests first, implement the simplest conforming solution, and
   run the checks that establish the requested behavior. Use the
   [architecture validation gates](../../documentation/architecture/validation-and-engineering-defaults.md#mandatory-release-validation)
   for shared behavior. For AWS releases, follow the
   [qualification procedure](../../platform/qualification/README.md) to verify the regional
   workspace AMIs and exercise a fresh installation through browser activation, workspace
   launch, IDE access, and cleanup.

## Governance

This constitution governs specifications, plans, implementation, and review.
Reviewers MUST verify compliance before accepting a change. Changes to approved
scope or architecture require human approval. Propose amendments with the affected
principle, rationale, and consequences for existing specs and operations. Record
approval, the amendment date, and the version in this file.

Use semantic versioning. Increment the major version for incompatible changes to
governance or principles, the minor version for new or materially expanded guidance,
and the patch version for clarifications that preserve existing obligations.

**Version**: 3.0.0 | **Ratified**: 2026-11-13 | **Last Amended**: 2026-11-29
