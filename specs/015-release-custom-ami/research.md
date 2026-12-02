# Phase 0 research — release-based custom AMI builds

The decisions below resolve the integration questions for [feature 015](spec.md). They describe proposed implementation and qualification.

### Where do the matching guest bytes come from?

**Decision.** In the Ohio candidate build, compile the guest once. Assemble the bundle from that exact binary, the raw 32-byte public key fed to Packer, and a fixed list of provisioning files from the reviewed source commit. Freeze the bundle beside the sanitized Ohio Packer manifest in the existing immutable build handoff. In candidate assembly, verify its contents against the regional catalogs before rendering the downloadable HCL.

**Rationale.** The build script already has these exact files before the hosted runner disposes of its build state. Its scratch tree also contains private operational material, so archive individual approved paths. A later job must restore by same-run artifact ID and verify content. A missing or inconsistent frozen handoff fails a resume. **Alternatives considered.** Recompiling the binary in the packaging job would create a second build. Archiving the checkout or runner tree would ship unrelated files. [Build script](../../platform/packer/aws/build-image.sh) · [Hosted runner](../../platform/packer/aws/hosted-build.sh) · [Handoff selection](../../platform/release/candidate-handoffs.jq)

### How can one unmodified HCL file fetch inputs on the operator’s machine?

**Decision.** Render the immutable candidate-tag bundle URL and SHA-256 into the published HCL. Use an inline shell-local provisioner to download into a private temporary file on the build machine, verify it, then move it into a build-scoped location. An ordered file provisioner with `generated = true` transfers the verified archive. The guest stages the approved members, installs ShiftBox, runs any operator provisioner, removes archive/staging material and seals. Use the existing guest installation and sealing sources for both builds. Embed static catalog fingerprints at render time.

**Rationale.** A generated file source can be produced by the previous provisioner. A local provisioner runs after the builder starts, so failure can incur short-lived EC2 resources. It still prevents transfer and execution of unverified bundle bytes. **Alternatives considered.** Guest-side downloading breaks the agreed trust boundary. A wrapper script adds a second manual input. HCL functions that read generated files during template evaluation cannot provide the required ordering. [Packer 1.14.2 file provisioner](https://github.com/hashicorp/packer/blob/v1.14.2/provisioner/file/provisioner.go) · [Current recipe](../../platform/packer/aws/shiftbox.pkr.hcl)

### How are source identity, SSH and output isolation preserved?

**Decision.** Resolve one regional `amazon-ami` data source through the selected AWS profile with Canonical’s owner and existing Noble Minimal amd64 eligibility filters. Select the latest eligible result or add an exact image-ID filter. Use that resolved ID for the builder, tags and manifest. Use private IP SSH. Leave the key pair unset for Packer-managed temporary credentials, or accept the operator’s matched pair of existing-key inputs. Reserve an exclusive per-build output directory, use its fresh manifest, and report the path only after successful post-processing.

**Rationale.** Resolving the source once preserves the AMI actually used even as Canonical updates its catalog. The manifest post-processor appends to existing files, while the controller rejects multiple builds. A failed build must not expose an older manifest as its result. **Alternatives considered.** An extra manual image lookup risks a mismatched provenance record. A single shared manifest path cannot meet repeated-build import requirements. [Amazon AMI data source](https://developer.hashicorp.com/packer/integrations/hashicorp/amazon/latest/components/data-source/ami) · [Packer manifest behavior](https://developer.hashicorp.com/packer/docs/post-processors/manifest) · [Controller parser](../../internal/release/ec2.go)

### How do six assets coexist with installed releases?

**Decision.** Introduce distribution schema v3 for the two additional files and qualification schema v2 for their evidence. Key the exact asset inventory and validation rules to the distribution version. Continue to read v1/v2 four-asset releases and their original evidence. Apply one-pass installation and launch-pin behavior to v2 and v3. Use the same RC-pinned URL in the stable HCL and retain its immutable candidate asset.

**Rationale.** Several consumers explicitly require four names or test equality with schema v2. The installer needs the core install assets, while full release verification needs all six. Keeping those operations explicit preserves the two-step install and prevents an optional custom-image feature from adding a bundle download to setup. **Alternatives considered.** Optional unversioned fields leave the exact-set checks ambiguous. Rewriting the stable URL changes an already qualified template. [Manifest validation](../../platform/release/manifest.sh) · [Installer](../../scripts/install-aws.sh) · [Promotion](../../platform/release/promote.sh)

### How do we prove the customization reached a workspace?

**Decision.** Use the staffed Ohio qualification lane. Have the customization write a unique marker on the workspace host. Bind just that file read-only into the qualification project’s devcontainer and read its value in the browser IDE. Correlate EC2 ImageId, guest enrollment, family validation and profile selection with the resulting workspace. Keep cloud identifiers and raw observations in the existing private evidence process.

**Rationale.** Runtime sealing disables host SSH. The IDE shell runs inside the devcontainer, and a file created there by the project would prove nothing about the host image. Catalog retirement leaves the AWS AMI and snapshot intact. Include their ownership-verified removal in cleanup and promotion evidence. **Alternatives considered.** A publisher-side test cannot verify the external asset path. A successful catalog canary alone cannot establish what a newly launched workspace contains. [Private AMI workflow](../../docs/site/workspace-ami.md) · [Sealing](../../platform/packer/aws/seal-image.sh) · [Staffed qualification](../../platform/qualification/README.md)
