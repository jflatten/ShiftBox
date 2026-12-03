# Data model — custom workspace AMI builds

| Entity | Identity and fields | Relationships and validation |
| --- | --- | --- |
| Release | Immutable candidate tag, peeled source commit, runtime compatibility version, regional catalog descriptors and asset names/digests | One release template and one guest bundle. The stable tag identifies the qualified candidate bytes. Distribution v3 adds the two descriptors to the existing release. |
| Guest bundle | SHA-256 of archive bytes, exact permitted members, agent digest, raw update-key digest | Agent bytes are shared with the official image. Match agent/key digests to each regional catalog. Preserve the existing toolchain and code-server recipe fingerprints. |
| Template | SHA-256 of pristine HCL bytes, embedded candidate URL, archive digest, source revision and release metadata | Operator edits are local. Release qualification records the pristine hash before adding the observable customization to a copy. |
| Custom build | Deployer-selected `releaseId`, regional resolved Ubuntu AMI, output AMI, local manifest path, unique Packer run UUID | Guest compatibility is inherited from the release. A build has a single manifest record. EC2 owns the image and root snapshot. The controller later observes account, root device and snapshot. |
| Family publication | Human-readable family, imported manifest and its hash, validation operation, observed image and verification state | The existing importer validates identity and creates a catalog entry only through its existing lifecycle. A profile can follow the latest compatible available family member. Existing workspaces retain their launched image. |
| Qualification record | Candidate release ID, source commit, six GitHub asset IDs and hashes, custom build observations and cleanup result | Distribution v3 requires evidence v2, linked to the exact candidate, assets, catalogs and tested workspace. Keep existing regional and install evidence. [Release contract](contracts/release.md) |

## State transitions

- **Publisher.** Compile guest → build official AMI → freeze verified Ohio handoff → verify catalogs and render customer template → publish immutable candidate → qualify exact downloads → promote identical assets. A retry resumes from the verified handoff. A changed byte needs a new candidate.
- **Deployer.** Resolve Ubuntu source → start private builder → verify local bundle → upload, install, customize and seal → capture AMI → write single-build manifest. Verification, provisioning or sealing failure ends this attempt without a success handoff. Reconcile any captured image if post-processing fails.
- **Administrator.** Submit manifest and family → validate observed EC2 identity and boot a canary → verify enrollment and cleanup → image becomes selectable. A validation failure leaves the candidate unavailable to new workspace launches. Family selection persists on the profile.
- **Qualification.** Record exact release → exercise operator path → observe new workspace → retire run-owned entries and clean up AWS resources → review evidence. Missing observations or unresolved resource ownership keep promotion blocked.

The feature extends artifact and evidence formats. The existing catalog schema, family semantics and controller APIs supply application persistence. [Controller parser](../../internal/release/ec2.go) · [Existing operator workflow](../../docs/site/workspace-ami.md)
