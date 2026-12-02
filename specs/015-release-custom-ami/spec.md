# Feature Specification: Release-based custom workspace AMI builds

**Feature** `015-release-custom-ami` · **Feature Branch** `main` at specification time  
**Created** 2026-12-02 · **Status** Reviewed for implementation

**Input** An operator wants to download one editable Packer template from the GitHub release matching their ShiftBox controller and use it to build a private Amazon Machine Image (AMI) in their own AWS account. Today the operator needs a matching source checkout, a Go toolchain, and a separately obtained guest-update verification key. The release should supply everything specific to ShiftBox.

## User Scenarios & Testing

### User Story 1 - Build a private image from a release (Priority: P1)

A deployer wants to establish a working baseline before adding team software. They download the template, supply their AWS settings and a build ID, and run it as published.

**Why this priority** A successful baseline gives the deployer a known starting point and demonstrates that the release contains every required ShiftBox input.

**Independent test** Start in an empty directory on a machine with Packer, an authorized local AWS profile and network access to the build subnet. Follow the release instructions with the template as downloaded and inspect the resulting image and manifest.

**Acceptance scenarios**

1. **Given** the deployer selected the release matching their controller, **when** they download `shiftbox-workspace.pkr.hcl`, supply their settings, and run `packer init` and `packer build`, **then** the build machine retrieves and verifies the matching bundle and Packer reports the new private AMI ID and local manifest path. EC2 shows that the deployment account owns the image in the chosen Region and that its backing storage is encrypted.
2. **Given** the deployer accepts the defaults, **when** they build, **then** Packer uses the latest eligible Canonical Ubuntu 24.04 Minimal amd64 image in that Region, uses a temporary SSH key pair, and removes that pair after the build. The manifest identifies the actual source AMI.
3. **Given** the deployer supplies an eligible regional AMI ID and an existing regional SSH key pair with its local private key, **when** they build, **then** the manifest identifies that exact source AMI and the supplied key pair remains available to the deployer.
4. **Given** two builds from the same release have different operator-supplied IDs, **when** the deployer compares the manifests, **then** each identifies its own custom build and both report the release-supplied guest compatibility version.

### User Story 2 - Customize an image and make it available to a team (Priority: P1)

A platform administrator wants a team-specific file or package on the workspace host. They add one provisioning step, build the image, then decide when to make it available for new workspaces.

**Why this priority** Extending the workspace host is the reason to build a custom AMI. The existing publication workflow gives the administrator control over adoption.

**Independent test** Use the template’s commented example to call a local script that places a recognizable file on the host. Import the resulting manifest, select the validated AMI family in a resource profile and launch a workspace.

**Acceptance scenarios**

1. **Given** a team provisioning step in the marked location, **when** it runs, **then** the release guest components are already installed, and final ShiftBox image sealing runs after the team step succeeds.
2. **Given** a completed build, **when** an authorized administrator imports its manifest through **Administration → Infrastructure → Platform → AMI families**, **then** the existing validation checks the image and guest enrollment. After validation the family and build appear as validated after a reload.
3. **Given** the administrator saves that family on a resource profile, **when** they reload the profile and launch a new workspace with it, **then** the selected family persists, the workspace uses the validated image, the guest enrolls, and the team file is present on the host. Building the image alone makes no rollout decision.

### User Story 3 - Qualify the files operators will download (Priority: P1)

A release maintainer needs evidence that a customer can extend the candidate using only its published assets before promoting it to stable.

**Why this priority** A build from the source tree could succeed even when the downloadable recipe is missing a file or contains a reference to the maintainer’s checkout.

**Independent test** Exercise the operator journey from published candidate assets in the testing account, then compare the stable downloads with the qualified candidate bytes.

**Acceptance scenarios**

1. **Given** a published candidate, **when** the maintainer compares the bundle with the official release catalog, **then** the fingerprints of the bundled agent and guest-update public key both match. A mismatch blocks promotion.
2. **Given** matching inputs, **when** qualification starts in an empty directory and adds one observable customization to the downloaded template, **then** it builds the private AMI, validates and publishes its manifest through the admin UI, saves and reloads the profile selection, launches a workspace, verifies enrollment and the customization, and cleans up the test resources.
3. **Given** a failed or incomplete qualification, **when** stable promotion is considered, **then** promotion is blocked. After a passing qualification, the stable release serves the exact qualified template and bundle bytes, and its template still resolves the verified bundle.

### Edge Cases

- A missing bundle or SHA-256 mismatch between the archive and its release-pinned digest stops the build before any downloaded script runs. The failure identifies the unavailable asset or failed verification.
- An explicit base image that is unavailable in the Region or fails the Canonical owner or platform checks fails the build. Substituting the latest image would defeat the operator’s pin.
- An unauthorized local AWS profile or an unreachable private builder produces an actionable build failure identifying the AWS operation or SSH connection that failed. Neither case yields a successful manifest.
- If a build ID already has local output, the build reports a conflict and preserves the prior manifest. If EC2 captures the image but manifest creation fails, the operator gets a failure and can identify the image for reconciliation before retrying.
- If team provisioning or sealing fails, the build cannot report a finished AMI and importable manifest. If the guest fails enrollment during admin validation, the image cannot become a validated release for new workspaces.

## Requirements

### Functional Requirements

- **FR-001** Each candidate and stable GitHub release supporting this feature MUST offer an editable native Packer HCL2 template named `shiftbox-workspace.pkr.hcl` and one versioned guest bundle. Downloading the template MUST be the only manual ShiftBox artifact retrieval needed for a baseline build.
- **FR-002** The bundle MUST supply the exact Linux amd64 guest agent binary installed in the official AMI, its service and launcher, the guest-update public verification key, and all ShiftBox-supplied toolchain installation and image-sealing inputs. The publisher MUST build the agent once for use in both artifacts and retain custody of the signing key.
- **FR-003** The template MUST pin the release bundle URL and expected SHA-256 checksum. The machine running Packer MUST retrieve and verify the bundle locally before transferring verified inputs to the temporary EC2 builder. The deployer MUST be able to build without a ShiftBox source checkout, Go compiler, or separate key download.
- **FR-004** The build MUST use the role provided by the selected local AWS configuration profile. It MUST accept the deployer’s Region, private build subnet, build security group, and unique custom build ID. AWS credentials and the local SSH private key MUST stay outside the workspace image.
- **FR-005** Packer MUST connect to the builder over private SSH, use a temporary key pair by default and clean it up. Deployers MUST also be able to specify an existing regional key pair and corresponding local private key. The deployer owns network reachability and SSH access to the builder.
- **FR-006** By default, the template MUST select the latest available Canonical Ubuntu 24.04 Minimal amd64 image in the chosen Region. It MUST accept an exact source AMI ID, enforce the same owner and platform eligibility for either selection, and record the resolved ID.
- **FR-007** The baseline template MUST build successfully with only the required settings supplied. It MUST include a commented example showing where to add a Packer provisioner or call a local `customize.sh` after ShiftBox setup and before final image sealing.
- **FR-008** A successful build MUST produce an encrypted private AMI in the controller’s account and Region, report its AMI ID and local manifest path, and supply all metadata required by the current AMI family import. The manifest MUST distinguish the custom build ID from the release-defined guest compatibility version and identify the output image and its Ubuntu source.
- **FR-009** The release instructions MUST explain how to choose the matching release, configure the local role and network, run the baseline and customized builds, and import the manifest. Publication MUST remain an explicit operation through the existing permission-controlled **AMI families** workflow. Only validated, compatible images may be used through a family on a resource profile.
- **FR-010** Stable promotion MUST verify that the bundled agent and public key match the official regional catalog fingerprints. It MUST also require a successful end-to-end candidate exercise as described in User Story 3, including cleanup. It MUST distribute the same template and bundle bytes that passed qualification.

### Key Entities

- **Release template and guest bundle** form a matched pair. The template identifies the bundle and its expected checksum. The bundle carries the release’s guest software and public verification material.
- **Custom build** belongs to the deployer and has its own ID, source AMI, output AMI, Region and inherited guest compatibility version. Its manifest is the handoff from Packer to the administrator.
- **AMI family and resource profile** determine which validated custom build new workspaces can use. The administrator manages these through existing ShiftBox controls.

## Success Criteria

### Measurable Outcomes

- **SC-001** Starting in an empty directory, an operator completes the baseline build with one manual release-file download, zero source checkouts, zero local compilations and zero separately sourced verification keys.
- **SC-002** For both default and pinned base selection, the operator can identify the actual source image, resulting private image and custom build ID from the build output and manifest. Two custom builds from the same release report the same guest version.
- **SC-003** One administrator can apply a team customization, publish the image, reload the saved profile, and demonstrate both successful enrollment and the customization in a newly launched workspace.
- **SC-004** Every stable release carrying this feature has a passing customer-path qualification for its exact downloads, matches both catalog fingerprints, and accounts for cleanup of all resources created by that exercise.

## Assumptions

- The operator has Packer, an appropriately authorized local AWS profile, and SSH reachability to the private builder. The build machine can obtain the required plugin and release assets. The builder can reach the package and container sources used during installation.
- The deployment already supports private workspace AMIs and their existing admin validation and profile-selection workflow. This build is optional for a deployment. Fresh installations continue to use the standard release image.
- The feature covers the AWS Ubuntu 24.04 Minimal amd64 workspace host. Existing devcontainer configuration continues to govern project-specific development environments. [Current private AMI guide](../../docs/site/workspace-ami.md) · [AWS release architecture](../../documentation/architecture/aws-deployment-architecture.md)
