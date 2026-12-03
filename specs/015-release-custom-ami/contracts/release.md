# Release, recovery and promotion contract

## Asset inventory and identity

| Distribution | GitHub release assets | Qualification |
| --- | --- | --- |
| Historical v1/v2 | `distribution-manifest.json`, `install.sh`, `shiftbox-aws-cloudformation.yaml`, `shiftbox-aws-support.tar.gz` | Existing v1 evidence and historical installation behavior |
| Proposed v3 | All four core assets plus `shiftbox-workspace.pkr.hcl` and `shiftbox-workspace-guest.tar.gz` | Proposed v2 evidence including the custom build exercise |

Use fixed asset names under each immutable release tag. In v3, add a required `customAmi` object with exactly `template` and `guestBundle` descriptors, each containing the fixed name and lowercase SHA-256. Use the candidate-tag GitHub download URL for the bundle inside HCL. Preserve that URL and the corresponding immutable RC release for the lifetime of the stable download. Record all six asset identities in release verification and qualification, including the independently computed hash of the distribution manifest.

For this release, the December 2, 2026 operator decision permits both desktop helpers to ship without publisher signing. The controller embeds the macOS disk image and both Windows installers from the same source revision and verifies their SHA-256 handoffs. Publisher verification in the Windows pilot remains deferred. Guest update verification still uses the release key.

## Guest bundle contents

Package these exact regular files at archive root. Materialize them with the named modes required by installation. Reject extra members, duplicate paths, directories disguised as files, links and unsafe paths before release.

| Member | Origin |
| --- | --- |
| `shiftbox-agent` | Same Linux amd64 executable supplied to the official Packer build |
| `guest-update.pub` | Same raw 32-byte Ed25519 public verification key |
| `shiftbox-agent.service`, `shiftbox-start-agent` | Reviewed files from `platform/guest/` |
| `install-toolchain.sh`, `extend-devcontainer-cli.cjs`, `code-server.env` | Existing provisioning inputs from `platform/packer/` |
| `seal-image.sh` | EC2 seal from `platform/packer/aws/` |

Copy individual inputs and normalize archive order and metadata. Compare the archive’s agent and public-key hashes against all four regional catalogs. Verify the toolchain and code-server fingerprints with the current recipe’s calculation. Derive release constants from the same verified catalogs. The archive omits credentials, build logs and publisher-only network files.

## Handoffs and existing consumers

- Extend the immutable Ohio build handoff to include the sanitized manifest and guest archive. Keep fixed inputs and same-run artifact IDs through the build, copy and share jobs. Candidate assembly restores the original build handoff and share-stage catalogs, verifies tag, source, bytes and fingerprints, and renders the HCL once. Update the staging lock and restored payload checks for both new files.
- Freeze the full public payload. On a partial draft, reconcile each existing upload by name, state and digest against the frozen payload and keep its GitHub asset ID. Upload only the missing files. Capture the complete public RC asset IDs after publication. Stable uploads receive their own GitHub IDs; compare their bytes by digest and bind the qualification record to the original RC IDs. Reject ambiguous, expired or incomplete handoffs. When a full verified payload exists, retain it across retries.
- Keep version-aware exact asset allowlists in publisher, installer and qualification. Before trusting manifest metadata, accept only a recognized candidate inventory, then enforce the inventory for the validated schema. Split full release asset verification from core install verification. Compare all published asset descriptors with GitHub metadata while allowing an ordinary installation to download only its core files. Preserve strict rejection of missing and unexpected assets.
- Audit all distribution-v2 conditionals in workflow, installer, renderer, support archive, launch-pin generation and qualification consumers. Distribution v3 retains one-pass CloudFormation behavior. OCI image schemas remain independent.
- Stable downloads and verifies all six RC assets and independently reviewed evidence, then publishes those exact bytes. Re-read published bytes and digests anonymously, including the archive at the URL in the stable HCL.

## Evidence for distribution v3

Extend the existing qualification object with a required `customAmiBuild` record for evidence v2. Keep the existing tag, source, release ID, asset IDs/digests, regional checks, fresh install, V1–V14 and cleanup checks. Require these observations and validate their associations in the promotion verifier.

| Observation | Acceptance |
| --- | --- |
| Release inputs | Identify pristine template and bundle SHA-256 values matching the immutable candidate. Record observed agent/key digests, independently compared with the verified official catalogs and the archive contents. |
| Build | Record the Ohio Region, unique custom build ID, resolved source AMI, resulting private AMI, manifest digest and release-defined guest version. Record that the customized build started with the published files in an empty directory. |
| Publication and launch | Require completed admin validation, family and profile reload, and fresh workspace enrollment. The observed workspace EC2 ImageId must equal the custom build output AMI. The marker read from that workspace must equal the custom build ID. Check those equalities in the promotion verifier, alongside candidate asset digests and the guest version. A passing flag alone cannot establish either equality. |
| Cleanup | Require independent verification that run-owned resources are gone, including builder, canary, workspace, temporary key, custom AMI and snapshot. Cover both baseline and customized builds. Record which key Packer generated and which the operator supplied. Keep the supplied pair and permanent fixtures. Require verified absence after reconciliation, including when no manifest was written. |

Keep exact receipts and sensitive deployment details in private review evidence. A failed comparison, skipped observation, unavailable candidate bundle or incomplete cleanup blocks promotion. Legacy evidence cannot authorize promotion of a v3 release. [Current promotion verifier](../../../platform/release/promote.sh) · [Qualification schema](../../../platform/manifests/qualification.schema.json)
