---
layout: default
title: Building and publishing a private workspace AMI
permalink: /configure/workspace-ami/
---

# Building and publishing a private workspace AMI

Packer creates a private Amazon Machine Image (AMI) in your AWS account and writes a JSON manifest on the build machine. Paste that manifest into ShiftBox so the controller can verify the image and make it available to new workspaces.

## Before you build

- **Check the stack template.** The controller can launch private AMIs in its own AWS account and Region that carry the recipe’s `ShiftBoxArtifact=workspace-ami` tag. New stacks created with the updated template include this permission. If your stack uses an older template, update it once through a reviewed CloudFormation change set that includes `LaunchPrivateWorkspaceImage` in the controller task role and its permissions boundary. The same permission covers future builds. [Review a stack upgrade]({{ '/upgrade-recovery/' | relative_url }}#review-the-upgrade-change-set)
- **Prepare a build machine.** Use a Git checkout of the ShiftBox release that matches your controller. Install Packer 1.14.2, the Go version in that checkout’s `go.mod`, the AWS CLI, Git, OpenSSH and `shasum`. Run the commands below from the repository root. [ShiftBox releases](https://github.com/jflatten/ShiftBox/releases)
- **Prepare the build network and AWS identity.** Build in the controller’s account and Region. The build machine needs SSH access to a private build subnet and a local private key matching an EC2 key pair in that Region. Allow SSH from the build machine in the **build** security group. The temporary instance needs outbound access to the recipe’s package and container image sources. Use an AWS identity that can read the Ubuntu image parameter, create and clean up the build instance and volumes, and create and tag the AMI and snapshot.
- **Get the guest-update public key and guest version.** Obtain the release publisher’s raw 32-byte Ed25519 verification key. For an official installation, the matching release’s `shiftbox-aws-support.tar.gz` contains `catalog/REGION.json`. Under `builds[0].custom_data`, record `guestAgentRelease` and compare `guestUpdateKeySHA256` with the output of `shasum -a 256 /path/to/guest-update.pub`. Keep the signing key with the publisher.
- **Check controller access.** Sign in as a ShiftBox administrator with permission to manage infrastructure. You will use **Administration → Infrastructure → Platform**.

## Building the image

1. Select the AWS profile and Region for your installation. Replace the example values, then confirm that the returned account owns your ShiftBox deployment.

   ```sh
   export AWS_PROFILE="YOUR_BUILD_PROFILE"
   export AWS_REGION="us-east-2"
   aws sts get-caller-identity --query Account --output text
   ```

2. Resolve Canonical’s Ubuntu 24.04 LTS Minimal amd64 image in that Region. Save the returned `ami-…` value as the **source** AMI for this build. [Finding Ubuntu images on AWS](https://ubuntu.com/aws/docs/aws-how-to/instances/find-ubuntu-images/)

   ```sh
   aws ssm get-parameter --region "$AWS_REGION" \
     --name /aws/service/canonical/ubuntu/server-minimal/noble/stable/current/amd64/hvm/ebs-gp3/ami-id \
     --query Parameter.Value --output text
   ```

3. Create `workspace.local.pkrvars.hcl` at the repository root. Use your Region, the source AMI ID from step 2, the build subnet and security group IDs, the deployment name, and your SSH key details.

   ```hcl
   region                  = "us-east-2"
   source_ami              = "SOURCE_AMI_ID"
   build_subnet_id         = "BUILD_SUBNET_ID"
   build_security_group_id = "BUILD_SECURITY_GROUP_ID"
   cluster_name            = "YOUR_DEPLOYMENT_NAME"
   build_key_pair          = "YOUR_EC2_KEY_PAIR_NAME"
   build_private_key_file  = "/absolute/path/to/build-ssh-key"
   ```

4. Initialize the pinned Amazon plugin and run the offline recipe checks.

   ```sh
   packer init platform/packer/aws
   platform/packer/aws/test-recipe.sh
   ```

5. Build the private AMI. Give each build a unique release ID, such as `team-noble-001`. Replace `YOUR_GUEST_RELEASE` with the compatible guest version you recorded and supply the public key file. Setting the guest version separately lets you name your own build while keeping the agent compatible with the controller.

   ```sh
   GUEST_AGENT_RELEASE="YOUR_GUEST_RELEASE" PUBLIC_AMI_BUILD=0 \
     platform/packer/aws/build-image.sh team-noble-001 \
       /path/to/guest-update.pub workspace.local.pkrvars.hcl
   ```

6. Open the file named in the final `AMI provenance manifest:` line. In `builds[0].artifact_id`, the value after the Region and colon is your **new** AMI ID. In the EC2 console, open **AMIs → Owned by me** in that Region and confirm the image is **Available** and private. The recipe creates an encrypted 32 GiB root disk.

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
| Packer times out waiting for SSH | Check the route from the build machine to the builder’s private IP, the build security group’s SSH rule, and the regional key pair. |
| The controller rejects the manifest | Paste the full JSON object from this build. Check that its Region matches the controller, the deployment account owns the AMI, and the release ID is unique to this build. |
| EC2 denies the validation launch | Verify that the stack uses the updated template. In **EC2 → AMIs**, confirm that the new image is private, belongs to the deployment account and Region, and carries `ShiftBoxArtifact=workspace-ami` on the AMI itself. |
| The validation instance boots but fails to enroll | Check that the guest can reach the controller and that `guestAgentRelease` matches the controller’s current or previous supported guest release. |
