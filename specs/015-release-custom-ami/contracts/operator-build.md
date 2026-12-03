# Operator contract — downloaded Packer template

Download `shiftbox-workspace.pkr.hcl` from the GitHub release matching the installed controller. Run `packer init shiftbox-workspace.pkr.hcl` and `packer build -var-file=workspace.pkrvars.hcl shiftbox-workspace.pkr.hcl` from a writable working directory. The release supplies the guest version, source revision, bundle location, and integrity information. For staffed qualification, compare the pristine template with its digest from the independently verified candidate inventory before running Packer or editing a copy. A local variables file is optional when the required inputs are supplied through Packer’s other standard mechanisms.

## Inputs

| Input | Meaning |
| --- | --- |
| `AWS_PROFILE` | Selects the deployer’s local AWS profile and build role. Both the image lookup and builder use this identity. |
| `region`, `build_subnet_id`, `build_security_group_id` | Required. Use the controller’s Region and a private subnet reachable by SSH from the build machine. The deployer owns the route, inbound access and package egress. |
| `cluster_name`, `release_id` | Deployment name for ownership tags and unique operator build ID. Build IDs use 1–96 letters, digits, periods, underscores or hyphens. Prefix filesystem components and image names with a fixed string when incorporating the ID. |
| `source_ami` | Optional regional AMI ID. The same Canonical eligibility tests apply to latest and pinned selections. A rejected pin stops the build. |
| `build_key_pair`, `build_private_key_file` | Optional pair. Omit both for a Packer-managed temporary key pair. Supply both to use an existing pair. Validate partial inputs and retain supplied credentials. |

Use the existing Canonical publisher `099720109477`, Ubuntu Noble 24.04 Minimal amd64 name pattern, available state, x86_64 architecture, HVM virtualization, EBS root and `/dev/sda1`. Require private instance addressing, IMDSv2, an encrypted 32 GiB gp3 root and private image launch permissions. Keep required EC2 import tags `ShiftBoxArtifact=workspace-ami`, `ShiftBoxRelease`, `ShiftBoxSourceAMI` and `ShiftBoxSourceCommit`. Apply `shiftbox-project=shiftbox` and `shiftbox-cluster-name` to new customer-managed resources where supported.

## Provisioning order

1. Initialize the pinned plugin, resolve one eligible AMI and establish the private SSH connection. Reserve an exclusive local output directory for this build. Use a POSIX build host with curl and OpenSSL for HTTPS transfer and SHA-256 verification.
2. Fetch the candidate-pinned archive to temporary local storage, fail closed on download or checksum error, then upload the verified archive. Keep the local AWS profile, SSH private key and agent forwarding outside the guest.
3. Extract verified members to staging. Stage the toolchain helper and code-server inputs under the names expected by the existing installer. Install the release agent, update public key, launcher, service and host toolchain. Use the same ownership, permissions, service enablement and EC2 setup as the official recipe.
4. Show a commented Packer provisioner calling `customize.sh`. The baseline requires no script. An enabled provisioner’s nonzero exit aborts capture.
5. Remove transient archive/staging files, run the existing EC2 seal in private mode, capture the AMI, and emit one manifest. Packer cleans up resources it created and preserves an existing operator key pair.

## Successful output and failure boundary

Print the regional AMI ID and a local path of the form `build-<release_id>/manifest.json`. Reserve the directory exclusively and use a fresh path for each build. Report an existing build ID or output directory as a conflict. If capture succeeds and a post-processor fails, report the build ID, Region and available image identity for reconciliation. Check EC2 for the owned image and snapshot before retrying. Preserve any prior output. Packer appends to existing manifests. An interrupted attempt must never cause another build’s result to appear successful.

The JSON contains exactly one `amazon-ebs` build, `artifact_id = REGION:AMI_ID`, a valid `packer_run_uuid` equal to `last_run_uuid`, and string-valued `custom_data` as follows.

| Fields | Values |
| --- | --- |
| `provider`, `region`, `sourceRegion`, `architecture`, `platformVersion`, `protocolVersion`, `minimumRootDiskGiB` | `ec2`, the output Region, the resolved source Region, `amd64`, `24.04`, `1`, `32` |
| `releaseId`, `sourceAmiId`, `sourceAmiOwnerId`, `sourceRevision` | Operator build ID, actual Ubuntu source ID, Canonical owner, full release commit |
| `guestAgentRelease`, `guestAgentSHA256`, `guestUpdateKeySHA256`, `toolchainRecipeSHA256`, `codeServerRecipeSHA256` | Release-defined guest version and corresponding official catalog fingerprints |

The administrator chooses a family and submits the entire manifest through **AMI families**. The existing JSON request envelope, including the manifest and family, must fit 8192 bytes. The family must match `^[a-z0-9][a-z0-9-]{0,62}$`; family publication uses `makeDefault=false` (the existing default). EC2 observations establish ownership, availability, private launch permissions, encrypted backing and tag agreement. Successful validation and enrollment determine eligibility. The build itself does not register or select the image. [Parser](../../../internal/release/ec2.go) · [Build and publish guide](../../../docs/site/workspace-ami.md)
