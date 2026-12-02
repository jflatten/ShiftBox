# Implementation plan — release-based custom workspace AMI builds

**Feature** `015-release-custom-ami` · **Git branch** `main` · **Date** 2026-12-02 · [Specification](spec.md)

## Summary

Ship one editable Packer template and one guest bundle on each supporting GitHub release. Capture the bytes used to build the official AMI, verify them against the official catalogs, and let an operator install those same bytes on a private Ubuntu builder in their AWS account. The handoff to ShiftBox is the existing Packer manifest. Stable promotion gains a staffed acceptance check on the actual downloadable files.

## Technical context

| Area | Design baseline |
| --- | --- |
| Runtime and dependencies | Packer 1.14.2 and Amazon plugin 1.8.4, already pinned by the project. Existing shell, GitHub Actions, jq and archive tooling on the publisher. The Go version from `go.mod` builds the release guest. The operator needs Packer, a POSIX shell, curl and a SHA-256 utility as specified in the operator contract. |
| Target and scale | One private EC2 workspace image per build in the controller’s account and Region, based on Canonical Ubuntu 24.04 Minimal amd64, with a 32 GiB encrypted gp3 root. Custom images are optional for installers. Every distribution v3 stable promotion requires the staffed Ohio custom-image exercise. |
| Storage and ownership | Immutable release assets, same-run Actions handoffs, local single-build manifests and customer-owned AMIs/snapshots. Reuse existing catalog and resource-profile persistence. |
| Verification | Commented tests first in existing shell, Go and workflow fixture suites. Packer syntax/plugin validation, negative build cases and a signed-in browser exercise. The success measures are correctness, one manual download, byte identity and complete teardown. |
| Operational limits | Update the qualification cost, quota and time estimates for extra build and storage usage before admitting paid tests. Schedule sequentially or use separately budgeted runs under the existing qualification controls. |

## Constitution check

| Gate | Before research | After design |
| --- | --- | --- |
| I. Simplicity | Extend the existing release, Packer recipe inputs and import flow. | Pass. Two release assets, existing Packer plugin, no new online service, API, database migration or operator workflow. |
| II. Ownership and trust | Local AWS profile owns compute, administrator owns publication, publisher owns signing. | Pass. Local verification precedes upload. Only the public update key reaches the guest. Customer builds use private SSH, no guest build role and disabled SSH agent forwarding. |
| III. Preserve work and reconcile | Build and publication have separate identities and failure handling. | Pass. Isolate outputs, preserve immutable handoffs, reconcile uncertain AWS results before retry or deletion, and leave existing workspaces pinned. |
| IV. Test first and qualify | Keep all existing regional, install, security and cleanup gates. | Pass. Run the customer recipe fixtures in PR CI and include them in the joint regression run. Add full qualification against exact candidate downloads. Stable reuses the same template, bundle, controller digest, regional AMIs and CloudFormation bytes. |
| V. Visible operator workflows | Use the existing authorized AMI family import and profile controls. | Pass. Release notes and build guide lead to those controls. Acceptance covers failure feedback, validation progress, reload persistence and a real workspace. |

The optional build adds no step to fresh CloudFormation installation or first-login setup. The design needs no constitution exception. [Constitution](../../.specify/memory/constitution.md) · [AWS architecture](../../documentation/architecture/aws-deployment-architecture.md) · [Release gates](../../documentation/architecture/validation-and-engineering-defaults.md)

## Project structure

| Area | Files and responsibility |
| --- | --- |
| Publisher build | `platform/packer/aws/{build-image,hosted-build}.sh`, existing guest sources in `platform/guest/` and `platform/packer/`, plus a customer HCL source kept outside the publisher Packer root (or with a non-discoverable template suffix). Preserve independent source-checkout builds and rehearsals. |
| Packaging and distribution | `.github/workflows/release.yml`, `platform/release/{candidate-handoffs.jq,amis.sh,build-candidate.sh,bundle.sh,manifest.sh,publish.sh,promote.sh}`, `platform/manifests/{distribution,qualification}.schema.json`. Carry both assets through prepare, resume, draft, anonymous readback and stable publication. |
| Consumers | `scripts/install-aws.sh`, `platform/development/render-aws.sh`, qualification preflight/deploy and other distribution-schema consumers. Update schema branches and exact-set checks with old/new fixtures. Preserve existing installer inputs and CloudFormation pins. |
| UI and operator guide | Existing `ui/features/admin/ami-families.tsx`, profile-selection controls and `internal/release/ec2.go` are integration boundaries. Update `docs/site/workspace-ami.md`, release notes and qualification instructions. Exercise existing UI and import/provenance behavior. |
| Qualification | `.github/workflows/qualify-aws.yml`, `platform/qualification/`, release promotion tests, and scoped qualification Terraform only where cleanup grants are required. Extend existing evidence, estimate and recovery paths. |

**Design artifacts.** [Research decisions](research.md) · [Data model](data-model.md) · [Operator build contract](contracts/operator-build.md) · [Release and promotion contract](contracts/release.md) · [Validation quickstart](quickstart.md)

## Implementation sequence

1. **Freeze the official guest inputs (FR-002).** Add failing archive membership, key length, agent hash and handoff recovery tests. From the compiled agent used by Packer and reviewed guest files, create the allowlisted archive. Export it with the sanitized Ohio build manifest, preserve existing publisher checks and verify the two fingerprints against each regional catalog. Pin the archive hash before rendering the customer template.
2. **Make the downloaded template independently runnable (FR-001, FR-003–008).** Test with an empty working directory, both source and SSH-key modes, a missing or corrupt archive, and failed provisioning. Render the single HCL file, verify locally, stage only verified files, reuse the install sequence, expose one customization point and seal last. Use existing tag and manifest contracts. Feed a representative produced manifest into the actual importer tests, including duplicate-build and provenance rejects.
3. **Publish and consume the versioned release format (FR-001, FR-009–010).** Add historical and new exact-set fixtures before updating schemas, candidate staging/restoration, publication, installer lookup, qualification preflight and stable download. Require hard failure for missing, substituted or extra assets, mixed candidate identities and incomplete handoffs. Exercise an ordinary install that reads v3 launch pins without fetching the optional guest bundle.
4. **Qualify the user journey and gate promotion (FR-008–010).** Extend the guide, evidence schema, cost model, tagged cleanup and promotion fixtures. Verify normal, declined, interrupted and failed qualification outcomes. Conduct the baseline and customized builds, then record the staffed UI and workspace observations and independent cleanup in the [quickstart](quickstart.md). Only the qualified pristine template and its original bundle are promoted.

## Complexity tracking

No unjustified gate violations. The distribution and evidence version increments are needed because current readers enforce exact object shapes and asset sets.
