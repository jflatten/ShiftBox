# Validation quickstart — release-based custom AMI builds

Run the offline checks during implementation. The live section is a qualification procedure for a published candidate that includes feature 015. It requires the existing staffed testing arrangements. Record actual results when the procedure runs.

## 1. Exercise contracts locally

From the repository root, add a failing test with a comment describing each new behavior before changing its implementation. Extend the existing suites and run them with their documented prerequisites, including the repository Go toolchain, Packer 1.14.2 and Amazon plugin 1.8.4.

```sh
bash platform/packer/aws/customer-recipe.test.sh
bash platform/packer/aws/public-recipe.test.sh
bash platform/packer/aws/hosted-build.test.sh
bash platform/release/release.test.sh
bash platform/release/workflows.test.sh
bash scripts/install-aws.test.sh
bash platform/qualification/preflight.test.sh
bash platform/qualification/cleanup.test.sh
bash platform/release/promotion-live.test.sh
bash platform/qualification/deploy.test.sh
python3 platform/qualification/workflow.test.py
python3 -m pytest -q platform/qualification/test_cost.py
go test ./cmd/shiftbox ./internal/release ./internal/app ./internal/web
```

These commands target the implemented candidate, including its new customer recipe suite. Run the existing qualification Terraform role tests if the cleanup policy changed. Use synthetic release inputs to render the HCL into an empty directory. Check Packer formatting, initialization and validation against representative variables. Exercise the generated-file provisioner order on the pinned toolchain. Static validation alone does not establish that the plugin can resolve a real AMI or connect over SSH.

| Test fixture | Expected outcome |
| --- | --- |
| Good bundle, unavailable bundle, changed byte, wrong catalog key or agent, unexpected archive member | Good inputs pass. Corruption or an unavailable asset stops before any downloaded code runs. A catalog mismatch or unexpected member blocks publication. |
| Default source, exact eligible pin, foreign or missing pin, half-specified SSH key inputs | Resolve once and record that ID. Reject invalid pins and partial key settings. Verify the same settings drive lookup and build. |
| Existing output directory, failed customization, failed seal, expired or mismatched handoff | No overwrite, append, stale success output or rebuild of frozen inputs. Reconcile any AWS resource already created. |
| Historical release, new release, changed asset set, skipped marker confirmation or incomplete cleanup | Historical release and installer fixtures retain their behavior. The six-file release passes only with matching assets and complete v2 evidence. Core install avoids the optional bundle download. |

### Offline results for joint review

On December 2, 2026, all 13 commands above passed on the implementation checkout,
including 133 release assertions, 13 cost tests and all four Go packages. The five
mocked Terraform qualification-role tests also passed. Packer 1.14.2 and Amazon
plugin 1.8.4 validated both key modes. A local Packer builder exercised download,
provisioning, customization, sealing and manifest failures. The live EC2 source,
private SSH route and signed-in workspace observations are recorded during the
staffed run.

## 2. Select the qualification environment

Use the existing [qualification runbook](../../platform/qualification/README.md) for budget, roles, route, DNS, operator access and cleanup. Include the additional Packer builds, root volumes, snapshots, validation launch and workspace in the cost, elapsed-time and concurrency estimate. Verify the approved run fits remaining headroom. Use the release-matched disposable deployment and record its CloudFormation stack name and management URL. If multiple live deployments exist and the target is unnamed, stop and ask which to use before development actions.

```sh
export AWS_PROFILE=shiftbox-testing AWS_REGION=us-east-2
aws sts get-caller-identity --profile shiftbox-testing --region us-east-2
aws cloudformation list-stacks --region "$AWS_REGION" \
  --query 'StackSummaries[?StackStatus!=`DELETE_COMPLETE`].[StackName,StackStatus]' --output table
```

Check that the selected stack grants `LaunchPrivateWorkspaceImage` in both the controller task role and its permissions boundary. For an older stack, use the existing [upgrade instructions](../../docs/site/workspace-ami.md) before attempting import. Confirm account `888293065132`, the selected stack’s management URL and running controller release. Obtain the actual candidate tag, subnet and build security group from the selected scope. The Packer machine needs a private SSH route to that subnet and outbound access to the release and plugin. The temporary guest needs package and registry egress. Identify the exact AWS resources owned by this exercise for cleanup.

## 3. Build the baseline and verify the alternate inputs

Use one shell for the following blocks. Obtain `EXPECTED_TEMPLATE_SHA256` from the independently verified candidate distribution field `customAmi.template.sha256` in qualification preflight. Record it alongside the RC tag and GitHub asset ID. Set `CANDIDATE_TAG`, `STACK_NAME`, `BUILD_SUBNET` and `BUILD_SG` from the staffed qualification handoff. Use its exact stack name, `sbq-<run-id>-<attempt>`, as `RUN_LABEL` so the planned build IDs match the cleanup and promotion records. Record both planned build IDs in the private evidence for the selected run. The EC2 query below captures the eligible images and their creation dates before the baseline build. If the catalog changes during the run, reconcile the timestamped selection with EC2. Record temporary key identity as it is created so cleanup can recover an interrupted build. The script assumes the variables are exported and `jq`, `curl`, OpenSSL, the AWS CLI and Packer are available.

```sh
set -eu
: "${EXPECTED_TEMPLATE_SHA256:?}" "${CANDIDATE_TAG:?}" "${STACK_NAME:?}" "${BUILD_SUBNET:?}" "${BUILD_SG:?}"
export RUN_LABEL="$STACK_NAME"
QUAL_DIR="$(mktemp -d)"
export QUAL_DIR
unset PKR_VAR_source_ami PKR_VAR_build_key_pair PKR_VAR_build_private_key_file
mkdir "$QUAL_DIR/baseline" "$QUAL_DIR/custom"
export TEMPLATE_URL="https://github.com/jflatten/ShiftBox/releases/download/$CANDIDATE_TAG/shiftbox-workspace.pkr.hcl"
export PKR_VAR_region="$AWS_REGION" PKR_VAR_cluster_name="$STACK_NAME"
export PKR_VAR_build_subnet_id="$BUILD_SUBNET" PKR_VAR_build_security_group_id="$BUILD_SG"
aws ec2 describe-images --owners 099720109477 --region "$AWS_REGION" --filters \
  'Name=name,Values=ubuntu-minimal/images/hvm-ssd-gp3/ubuntu-noble-24.04-amd64-minimal-*' \
  'Name=state,Values=available' 'Name=architecture,Values=x86_64' \
  'Name=root-device-type,Values=ebs' 'Name=root-device-name,Values=/dev/sda1' \
  'Name=virtualization-type,Values=hvm' \
  --query 'sort_by(Images,&CreationDate)[].[CreationDate,ImageId]' --output json > "$QUAL_DIR/eligible.json"
cd "$QUAL_DIR/baseline"
curl -fLsS --proto '=https' --proto-redir '=https' -o shiftbox-workspace.pkr.hcl "$TEMPLATE_URL"
actual_hash=$(openssl dgst -sha256 -r < shiftbox-workspace.pkr.hcl)
test "${actual_hash%% *}" = "$EXPECTED_TEMPLATE_SHA256"
export PKR_VAR_release_id="baseline-$RUN_LABEL"
packer init shiftbox-workspace.pkr.hcl
packer validate shiftbox-workspace.pkr.hcl
packer build shiftbox-workspace.pkr.hcl
export BASE_MANIFEST="$PWD/build-$PKR_VAR_release_id/manifest.json"
SOURCE_AMI=$(jq -er '.builds[0].custom_data.sourceAmiId' "$BASE_MANIFEST")
export SOURCE_AMI
```

Verify the manifest source matches the latest eligible image at selection time. Inspect the manifest and EC2 image. Record the baseline AMI, root snapshot and the temporary key pair name for cleanup verification.

Start the customized build in the other empty directory. Supply `BUILD_KEY_PAIR` and `BUILD_KEY_FILE` for an existing qualification key to cover that mode. Pin the known eligible source from the baseline and use a new custom build ID.

```sh
cd "$QUAL_DIR/custom"
curl -fLsS --proto '=https' --proto-redir '=https' -o shiftbox-workspace.pkr.hcl "$TEMPLATE_URL"
cmp "$QUAL_DIR/baseline/shiftbox-workspace.pkr.hcl" shiftbox-workspace.pkr.hcl
export PKR_VAR_release_id="custom-$RUN_LABEL" PKR_VAR_source_ami="$SOURCE_AMI"
export PKR_VAR_build_key_pair="${BUILD_KEY_PAIR:?}" PKR_VAR_build_private_key_file="${BUILD_KEY_FILE:?}"
cat > customize.sh <<SCRIPT
#!/bin/sh
set -eu
test -x /usr/local/bin/shiftbox-agent
sudo install -d -m 0755 /usr/local/share/shiftbox-qualification
echo '$PKR_VAR_release_id' | sudo tee /usr/local/share/shiftbox-qualification/marker >/dev/null
SCRIPT
```

Uncomment the downloaded template’s example provisioner for `customize.sh` and retain the pristine baseline file for comparison. Then run the build.

```sh
packer init shiftbox-workspace.pkr.hcl
packer validate shiftbox-workspace.pkr.hcl
packer build shiftbox-workspace.pkr.hcl
export CUSTOM_MANIFEST="$PWD/build-$PKR_VAR_release_id/manifest.json"
jq -e --arg source "$SOURCE_AMI" --arg id "$PKR_VAR_release_id" '
  (.builds | length) == 1 and .builds[0].packer_run_uuid == .last_run_uuid and
  .builds[0].custom_data.sourceAmiId == $source and .builds[0].custom_data.releaseId == $id
' "$CUSTOM_MANIFEST"
CUSTOM_AMI=$(jq -er '.builds[0].artifact_id | split(":")[1]' "$CUSTOM_MANIFEST")
export CUSTOM_AMI
aws ec2 describe-images --owners self --image-ids "$CUSTOM_AMI" --region "$AWS_REGION" \
  --query 'Images[0].{State:State,Public:Public,Owner:OwnerId,Root:RootDeviceName,Disks:BlockDeviceMappings,Tags:Tags}'
```

Expect the selected account, available private image, single encrypted root disk and matching release/source tags. Record the custom snapshot and compare guest version, agent hash and key hash between builds and with the release catalogs. Inspect the published bundle itself when collecting the two fingerprint observations. Verify the temporary key is gone and the pre-existing key is still present.

## 4. Validate in ShiftBox and prove the host marker

1. Before launch, prepare the qualification project’s devcontainer to bind `/usr/local/share/shiftbox-qualification/marker` from the host read-only at `/tmp/shiftbox-qualification-marker`. Record the project revision used for this workspace.
2. Sign in at the selected management URL with infrastructure management permission. In **Administration → Infrastructure → Platform → AMI families**, enter a valid family name using the keyboard, then submit invalid manifest JSON once. Check that focus returns to the invalid field with readable feedback. Then choose a run-specific family, paste the entire custom manifest and select **Validate and publish**. Observe validation, enrollment, canary cleanup and **Validated** status. Reload and confirm the same family/build. Confirm a user without infrastructure permission cannot publish.
3. Save the family on a disposable resource profile, reload and reopen it. Launch a new workspace using that profile and the approved qualification project. Confirm the launched EC2 instance has the recorded custom ImageId and the workspace enrolled and became ready.
4. In that workspace’s browser IDE terminal, read it with `cat /tmp/shiftbox-qualification-marker`. Expect the exact custom build ID. Capture the actual value and workspace binding in private evidence. Successful IDE access by itself does not establish that the customization ran.

## 5. Clean up and verify promotion

End the test workspace, remove test-owned profile references as appropriate, and retire the test image in ShiftBox. Using the exact IDs, ownership and run tags recorded for both builds, deregister each disposable private AMI and remove its backing snapshot after release. Verify the builder, temporary key, canary, workspace, test volumes, AMIs and snapshots are gone. Reconcile partial failures against EC2 and the selected stack, preserve operator-owned key pairs and networks, and complete the existing stack teardown and independent cleanup readback. Apply the same checks on a failed run.

Submit reviewed evidence under the [release contract](contracts/release.md). Exercise the verifier with a missing custom observation and a changed asset digest and confirm both block promotion. For a passing candidate compare the stable downloads with the pristine candidate template and archive byte for byte, then resolve the embedded URL and check the bundle SHA-256 again. Record the result against the exact release.
