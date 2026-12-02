---
layout: default
title: Building and publishing a private workspace AMI
permalink: /configure/workspace-ami/
---

# Building and publishing a private workspace AMI

Packer creates a private Amazon Machine Image (AMI) in your AWS account and writes a JSON manifest on the build machine. Paste that manifest into ShiftBox so the controller can verify the image and make it available to new workspaces.

## Before you build

- **Check the stack template.** The controller can launch private AMIs in its own AWS account and Region that carry the recipe’s `ShiftBoxArtifact=workspace-ami` tag. New stacks created with the updated template include this permission. If your stack uses an older template, update it once through a reviewed CloudFormation change set that includes `LaunchPrivateWorkspaceImage` in the controller task role and its permissions boundary. The same permission covers future builds. [Review a stack upgrade]({{ '/upgrade-recovery/' | relative_url }}#review-the-upgrade-change-set)
- **Select the matching release.** Find the GitHub release for your installed controller. A six-file release includes the editable `shiftbox-workspace.pkr.hcl`. For a historical four-file release, open **Source code** for that tag and follow `platform/packer/aws/README.md` in that checkout for its matching guest build and public key. [ShiftBox releases](https://github.com/jflatten/ShiftBox/releases)
- **Prepare the machine and network.** Install Packer 1.14.2, curl, OpenSSL and the AWS CLI on a POSIX build machine. Allow outbound HTTPS for plugin initialization and the release download. The machine needs a private route to the build subnet and SSH access on port 22 in the build security group. The builder needs outbound package and registry access.
- **Check permissions.** Use a local AWS profile authorized to find Canonical images and create, tag and clean up the EC2 builder, key pair, disks, private AMI and backing snapshot in your deployment’s account and Region. Sign in to ShiftBox with infrastructure-management permission to publish the finished image.

## Build from the release download

1. Start in an empty directory. Replace the release tag and profile below with your controller’s release and build profile. Verify the account returned by STS, then download the template.

   ```sh
   export AWS_PROFILE=YOUR_BUILD_PROFILE
   aws sts get-caller-identity --query Account --output text
   RELEASE_TAG=YOUR_CONTROLLER_RELEASE_TAG
   curl --fail --location --proto '=https' --proto-redir '=https' \
     -o shiftbox-workspace.pkr.hcl \
     "https://github.com/jflatten/ShiftBox/releases/download/$RELEASE_TAG/shiftbox-workspace.pkr.hcl"
   ```

2. Create `workspace.local.pkrvars.hcl` beside the template. Supply the stack name, Region, private build subnet and build security group. Choose a fresh build ID of 1–96 letters, digits, periods, underscores or hyphens. Each build keeps the release’s guest version.

   ```hcl
   region                  = "us-east-2"
   cluster_name            = "YOUR_STACK_NAME"
   release_id              = "team-noble-001"
   build_subnet_id         = "YOUR_SUBNET_ID"
   build_security_group_id = "YOUR_BUILD_SECURITY_GROUP_ID"
   ```

3. Initialize the pinned Amazon plugin, validate, then build. Packer finds the latest eligible Canonical Ubuntu 24.04 Minimal amd64 AMI and creates a temporary regional SSH key pair. It verifies the release bundle locally before transferring it to the builder. The build removes the temporary key when it finishes.

   ```sh
   packer init shiftbox-workspace.pkr.hcl
   packer validate -var-file=workspace.local.pkrvars.hcl shiftbox-workspace.pkr.hcl
   packer build -var-file=workspace.local.pkrvars.hcl shiftbox-workspace.pkr.hcl
   ```

4. Open `build-team-noble-001/manifest.json`. Its single build identifies the actual Ubuntu source in `custom_data.sourceAmiId`, the guest version in `custom_data.guestAgentRelease` and the new regional AMI in `artifact_id`. In **EC2 → AMIs → Owned by me**, verify the image is private and available with one encrypted 32 GiB gp3 root disk.

### Pin a source or customize the workspace host

To repeat the build from a known eligible Ubuntu image, add `source_ami = "ami-…"` to the variables file using the actual regional ID. Packer checks the same Canonical owner and platform filters for a pinned image. To use an existing SSH key, set both `build_key_pair` to its regional name and `build_private_key_file` to the matching local file’s absolute path. Packer preserves that pair.

To add software or a host file, place an executable `customize.sh` beside the template and uncomment the example shell provisioner. It runs after the guest agent and toolchain are installed and before image sealing. This example records the team image name on the host.

```sh
#!/bin/sh
set -eu
test -x /usr/local/bin/shiftbox-agent
echo 'team-noble-002' | sudo tee /usr/local/share/shiftbox/team-image >/dev/null
```

Set a fresh `release_id` and repeat the build command. A script or sealing failure stops capture. If the failure occurs after capture during manifest writing, look up the AMI and its root snapshot using `shiftbox-project=shiftbox`, your `shiftbox-cluster-name` and `shiftbox-build-id`. Reconcile those resources before retrying with a new ID. Preserve prior build directories.

## Publishing the manifest in ShiftBox

1. Open **Administration → Infrastructure → Platform → AMI families**. Under **Publish an AMI**, enter an **AMI family**, for example `team-noble`. Reuse the name for later versions that should reach the same profiles. Use 1–63 lowercase letters, digits or hyphens, starting with a letter or digit.
2. Paste the **entire contents** of the generated `manifest.json` into **Packer manifest**. The AMI and its backing snapshot stay in EC2.
3. Select **Validate and publish**. The controller checks the manifest against EC2, boots a temporary instance, verifies guest enrollment and cleans up the instance. After validation finishes, reload **Platform**. Find your family and release in **AMI families** with the **Validated** status.

## Using the AMI for new workspaces

1. Under **Resource profiles**, select **New resource profile** and give the profile a name developers will recognize.
2. For **AMI image**, select your family, for example **team-noble (latest)**. Choose an offered **EC2 instance type** and an **EBS disk (GiB)** size within the displayed range. The supplied image requires at least 32 GiB.
3. Select **Create resource profile**, reload **Platform**, and reopen the profile to confirm the family selection. Projects that use this profile launch new workspaces with the newest compatible, validated image in the family. Existing workspaces keep the image they launched with. [Launch a workspace]({{ '/first-workspace/' | relative_url }}#launch-a-workspace)

## If validation stops

| Symptom | What to check |
| --- | --- |
| Packer reports `No valid credential sources found` after the AWS CLI identity check succeeds | If you use AWS IAM Identity Center (SSO), sign in to the build profile. In your AWS configuration file, create a separate `[profile shiftbox-packer]` with `credential_process = aws configure export-credentials --profile YOUR_BUILD_PROFILE --format process`. Substitute your signed-in profile name. Set `AWS_PROFILE=shiftbox-packer` and `AWS_SDK_LOAD_CONFIG=1` for the build command. |
| EC2 returns `UnauthorizedOperation` during build | Check the account and assumed role with STS. Grant the denied EC2 action on the builder’s resources, including tagging and temporary-key operations, and check the role boundary. |
| Packer times out waiting for SSH | Check the route from the build machine to the builder’s private IP, the build security group’s SSH rule, and the regional key pair. |
| The controller rejects the manifest | Paste the full JSON object from this build. Check that its Region matches the controller, the deployment account owns the AMI, and the release ID is unique to this build. |
| EC2 denies the validation launch | Verify that the stack uses the updated template. In **EC2 → AMIs**, confirm that the new image is private, belongs to the deployment account and Region, and carries `ShiftBoxArtifact=workspace-ami` on the AMI itself. |
| The validation instance boots but fails to enroll | Check that the guest can reach the controller and that `guestAgentRelease` matches the controller’s current or previous supported guest release. |
