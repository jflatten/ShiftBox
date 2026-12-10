#!/usr/bin/env bash
# Exercises local payload staging and the read/write boundaries of release workflow wiring.
set -euo pipefail

here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
root=$(cd -- "$here/../.." && pwd)
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
candidate="$here/build-candidate.sh"
stage="$scratch/stage"
second_stage="$scratch/second-stage"
pins="$scratch/pins.json"
locations="$scratch/locations.json"
catalog="$scratch/catalog"
guides="$scratch/guides"
regions=(us-east-1 us-east-2 us-west-1 us-west-2)
tag=v2.0.1-rc.2
commit=0123456789abcdef0123456789abcdef01234567
publisher=111122223333
synthetic_hash=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
mkdir -p "$catalog" "$guides" "$scratch/bin"
for tool in aws gh docker; do
  # A local packaging task must fail the fixture if it tries to reach a cloud tool.
  cat >"$scratch/bin/$tool" <<'BLOCK'
#!/usr/bin/env bash
printf 'Unexpected external command in local packaging: %s\n' "$0" >&2
exit 91
BLOCK
  chmod +x "$scratch/bin/$tool"
done
export PATH="$scratch/bin:$PATH"

# A synthetic AMI catalog still carries the exact regional artifact ID and public provenance.
for region in "${regions[@]}"; do
  jq -n --arg region "$region" --arg tag "$tag" --arg commit "$commit" --arg hash "$synthetic_hash" '
    "3e38448b-0894-477e-807c-ca5817257064" as $run |
    {last_run_uuid: $run, builds: [{
      name: "amazon-ebs.shiftbox", builder_type: "amazon-ebs",
      packer_run_uuid: $run, artifact_id:"\($region):ami-00000000000000001",
      custom_data: {
        provider:"ec2", region:$region, architecture:"amd64", releaseId:$tag, guestAgentRelease:$tag,
        sourceRevision:$commit, sourceAmiId:"ami-00000000000000002", sourceAmiOwnerId:"099720109477",
        sourceRegion:"us-east-2", minimumRootDiskGiB:"32", platformVersion:"24.04",
        protocolVersion:"1", guestAgentSHA256:$hash, guestUpdateKeySHA256:$hash,
        toolchainRecipeSHA256:$hash, codeServerRecipeSHA256:$hash
      }
    }]}
  ' >"$catalog/$region.json"
done
for guide in configure install setup-helper first-workspace private-access troubleshooting contributing upgrade-recovery; do
  printf '# Public %s fixture\n' "$guide" >"$guides/$guide.md"
done
printf 'Never include this file in release artifacts.\n' >"$guides/private-evidence.md"
printf 'Never include local state.\n' >"$catalog/test.tfstate"

catalog_hashes='{}'
for region in "${regions[@]}"; do
  catalog_hashes=$(jq -c --arg region "$region" --arg hash "$(openssl dgst -sha256 -r <"$catalog/$region.json" | awk '{print $1}')" \
    '. + {($region): $hash}' <<<"$catalog_hashes")
done
jq -n --arg tag "$tag" --arg commit "$commit" --arg publisher "$publisher" \
  --arg template "$synthetic_hash" --arg installer "$synthetic_hash" --arg support "$synthetic_hash" \
  --argjson catalog "$catalog_hashes" -f "$here/tests/distribution-fixture.jq" |
  jq '.schemaVersion = 2 | del(.template, .installer, .supportAssets) |
    .regions |= with_entries(.value |= (del(.templateLocation) |
      .workspaceImage.amiId = "ami-00000000000000001" |
      .workspaceImage.sourceAmiId = "ami-00000000000000002" |
      .workspaceImage.minimumDiskGiB = 32))' >"$pins"

# Candidate retries with the same pins produce byte-identical public artifacts.
"$candidate" prepare "$pins" "$catalog" "$guides" "$stage"
"$candidate" prepare "$pins" "$catalog" "$guides" "$stage"
"$candidate" prepare "$pins" "$catalog" "$guides" "$second_stage"
for asset in install.sh shiftbox-aws-cloudformation.yaml shiftbox-aws-support.tar.gz; do
  cmp "$stage/$asset" "$second_stage/$asset"
done
# The template published for every operator is the exact checked-in YAML.
cmp "$root/platform/cloudformation/aws/template.yaml" "$stage/shiftbox-aws-cloudformation.yaml"
# Image updates affect release inputs and leave the published template bytes untouched.
jq '.controller.digest = ("sha256:" + ("b" * 64))' "$pins" >"$scratch/new-controller-pins.json"
"$candidate" prepare "$scratch/new-controller-pins.json" "$catalog" "$guides" "$scratch/new-controller-stage"
cmp "$stage/shiftbox-aws-cloudformation.yaml" "$scratch/new-controller-stage/shiftbox-aws-cloudformation.yaml"
grep -F "shiftbox_release_publisher='$publisher'" "$stage/install.sh" >/dev/null
bash -n "$stage/install.sh"
bash "$stage/install.sh" --help | grep -F 'Usage: install.sh' >/dev/null

# Packaging uses a public allowlist and excludes extra deployment templates and unrelated source files.
tar -tzf "$stage/shiftbox-aws-support.tar.gz" | sort >"$scratch/actual-members"
cat >"$scratch/expected-members" <<'MEMBERS'
catalog/us-east-1.json
catalog/us-east-2.json
catalog/us-west-1.json
catalog/us-west-2.json
docs/configure.md
docs/contributing.md
docs/first-workspace.md
docs/install.md
docs/private-access.md
docs/setup-helper.md
docs/troubleshooting.md
docs/upgrade-recovery.md
setup.sh
stack-policy.json
MEMBERS
cmp "$scratch/expected-members" "$scratch/actual-members"
cmp "$catalog/us-east-2.json" <(tar -xOzf "$stage/shiftbox-aws-support.tar.gz" catalog/us-east-2.json)

# The one published template exposes the tested console inputs and documents every field.
python3 - "$stage/shiftbox-aws-cloudformation.yaml" "$root/docs/site/install.md" <<'PYTEST'
from pathlib import Path
import sys

import yaml


class CloudFormationLoader(yaml.SafeLoader):
    pass


def intrinsic(loader, tag, node):
    if isinstance(node, yaml.SequenceNode):
        return loader.construct_sequence(node, deep=True)
    if isinstance(node, yaml.MappingNode):
        return loader.construct_mapping(node, deep=True)
    return loader.construct_scalar(node)


CloudFormationLoader.add_multi_constructor("!", intrinsic)
template_file, guide_file = map(Path, sys.argv[1:])
template = yaml.load(template_file.read_text(), Loader=CloudFormationLoader)
parameters = template["Parameters"]
assert not set(parameters) & {"VpcId", "AvailabilityZone", "DeploymentName", "Phase", "PublicSubnet"}
assert parameters["ReleasePins"]["Type"] == "String"
assert parameters["ServiceSubnet"]["Type"] == "AWS::EC2::Subnet::Id"
assert parameters["WorkspaceSubnet"]["Type"] == "AWS::EC2::Subnet::Id"
assert parameters["PublicDnsZone"]["Type"] == "AWS::Route53::HostedZone::Id"
assert parameters["BrowserAccess"]["AllowedValues"] == ["Public", "Private"]
labels = template["Metadata"]["AWS::CloudFormation::Interface"].get("ParameterLabels", {})
guide = guide_file.read_text()
for name in parameters:
    field = labels.get(name, {}).get("default", name)
    assert field in guide, f"Installation guide is missing the {field} field"
PYTEST

# Validate the actual packaged bytes with the same static AWS tools used on release templates.
if [ "${2:-}" = --aws-tooling ]; then
  cfn-lint --regions "${regions[@]}" -- "$stage/shiftbox-aws-cloudformation.yaml"
  cfn-guard validate --rules "$root/platform/cloudformation/aws/shiftbox.guard" \
    --data "$stage/shiftbox-aws-cloudformation.yaml"
  python3 "$root/platform/qualification/policy-template.test.py" "$stage/shiftbox-aws-cloudformation.yaml"
fi

# The exact template checksum and original object versions persist through stable promotion.
template_hash=$(openssl dgst -sha256 -r <"$stage/shiftbox-aws-cloudformation.yaml" | awk '{print $1}')
jq -n --arg tag "$tag" --arg hash "$template_hash" '
  reduce ("us-east-1", "us-east-2", "us-west-1", "us-west-2") as $region ({};
    .[$region] = {
      bucket: "fixture-publisher-\($region)",
      key: "public/templates/\($tag)/\($hash)/shiftbox-aws-cloudformation.yaml",
      versionId: "pin+constructed/version="
    })
' >"$locations"
"$candidate" finalize "$pins" "$locations" "$stage"
cp "$stage/distribution-manifest.json" "$scratch/approved.json"
"$candidate" finalize "$pins" "$locations" "$stage"
cmp "$scratch/approved.json" "$stage/distribution-manifest.json"
"$here/manifest.sh" validate "$stage/distribution-manifest.json" "$tag" "$commit" "$publisher"
"$here/manifest.sh" validate "$stage/distribution-manifest.json" v2.0.1 "$commit" "$publisher"
"$here/manifest.sh" verify-assets "$stage/distribution-manifest.json" "$stage"
jq -e --slurpfile pinned "$locations" '
  .schemaVersion == 2 and all(.regions | to_entries[];
     .value.templateLocation.versionId == $pinned[0][.key].versionId and
     (.value.templateLocation.quickCreateUrl | contains("pin%252Bconstructed%252Fversion%253D")))
' "$stage/distribution-manifest.json" >/dev/null

# Decode each console link independently and compare every input with the exact regional release record.
# The command-line helper must supply the same pins to CloudFormation.
python3 - "$stage/distribution-manifest.json" "$here/manifest.sh" <<'PY'
import json
from pathlib import Path
import subprocess
import sys
from urllib.parse import parse_qs, urlsplit

manifest_file, manifest_script = sys.argv[1:]
manifest = json.loads(Path(manifest_file).read_text())
for region, regional in manifest["regions"].items():
    workspace = regional["workspaceImage"]
    location = regional["templateLocation"]
    expected = {
        "Region": region,
        "ControllerImage": manifest["controller"]["repository"] + "@" + manifest["controller"]["digest"],
        "PostgresImage": manifest["postgresImage"],
        "HostAmi": regional["hostAmiId"],
        "WorkspaceAmi": workspace["amiId"],
        "PublisherAccount": manifest["publisherAccountId"],
        "WorkspaceRootDevice": workspace["rootDeviceName"],
        "WorkspaceSnapshot": workspace["rootSnapshotId"],
        "WorkspaceSourceAmi": workspace["sourceAmiId"],
        "WorkspaceSourceRegion": workspace["sourceRegion"],
        "WorkspaceSourceRevision": workspace["sourceCommit"],
        "WorkspaceRelease": manifest["candidateTag"],
        "GuestRelease": workspace["guestRelease"],
        "WorkspaceArchitecture": workspace["architecture"],
        "WorkspaceCatalogSHA256": workspace["catalogSha256"],
        "WorkspaceMinimumDiskGiB": str(workspace["minimumDiskGiB"]),
    }
    link = urlsplit(location["quickCreateUrl"])
    parameters = parse_qs(link.fragment.split("?", 1)[1], strict_parsing=True)
    assert set(parameters) == {"templateURL", "param_ReleasePins"}
    assert parameters["templateURL"] == [location["url"]]
    assert len(parameters["param_ReleasePins"]) == 1
    assert json.loads(parameters["param_ReleasePins"][0]) == expected
    installer_pins = subprocess.check_output([manifest_script, "launch-pins", manifest_file, region], text=True)
    assert json.loads(installer_pins) == expected
PY

expect_rejected() {
  local name=$1
  shift
  if "$@" >"$scratch/rejected.log" 2>&1; then
    printf 'The rejected fixture succeeded: %s\n' "$name" >&2
    exit 1
  fi
}

# A six-file candidate restores the original Ohio binary, key and same-run regional catalogs.
build="$scratch/official-build"
v3_catalog="$scratch/v3-catalog"
v3="$scratch/v3-stage"
mkdir "$build" "$v3_catalog"
printf 'official fixture executable' >"$build/shiftbox-agent"
printf '0123456789abcdef0123456789abcdef' >"$build/guest-update.pub"
bundle=shiftbox-workspace-guest.tar.gz
fingerprints=$(python3 "$root/platform/packer/aws/guest-bundle.py" package "$build/$bundle")
jq '.schemaVersion = 3' "$pins" >"$scratch/v3-pins.json"
for region in "${regions[@]}"; do
  jq --argjson observed "$fingerprints" '.builds[0].custom_data += $observed | del(.builds[0].name)' \
    "$catalog/$region.json" >"$v3_catalog/$region.json"
  jq --arg r "$region" --arg hash "$(shasum -a 256 <"$v3_catalog/$region.json" | awk '{print $1}')" \
    '.regions[$r].workspaceImage.catalogSha256 = $hash' "$scratch/v3-pins.json" >"$scratch/pin-edit"
  mv "$scratch/pin-edit" "$scratch/v3-pins.json"
done
jq --arg account "$publisher" '.builds[0].custom_data += {publicBuild:"true",publisherAccountId:$account}' \
  "$v3_catalog/us-east-2.json" >"$build/packer.json"
prepare_v3() { "$candidate" prepare "$scratch/v3-pins.json" "$v3_catalog" "$guides" "$v3" "$build"; }
prepare_v3
"$candidate" finalize "$scratch/v3-pins.json" "$locations" "$v3"
cmp "$v3/$bundle" "$build/$bundle"
grep -F "https://github.com/jflatten/ShiftBox/releases/download/$tag/$bundle" "$v3/shiftbox-workspace.pkr.hcl" >/dev/null
jq -e '.schemaVersion == 3 and (.customAmi | length) == 2' "$v3/distribution-manifest.json" >/dev/null
# Check each mismatch against a fresh destination so stage conflicts cannot mask verification errors.
final_v3=$v3
v3="$scratch/rejected-stage"
# A retry must reject a changed fingerprint even when the catalog pin was updated to match.
cp "$v3_catalog/us-west-2.json" "$scratch/original-catalog"
cp "$scratch/v3-pins.json" "$scratch/original-pins"
for field in $(jq -r 'keys[]' <<<"$fingerprints"); do
  jq --arg field "$field" '.builds[0].custom_data[$field] = ("b"*64)' "$scratch/original-catalog" >"$v3_catalog/us-west-2.json"
  jq --arg hash "$(shasum -a 256 <"$v3_catalog/us-west-2.json" | awk '{print $1}')" \
    '.regions["us-west-2"].workspaceImage.catalogSha256 = $hash' "$scratch/original-pins" >"$scratch/v3-pins.json"
  expect_rejected "catalog mismatch for $field" prepare_v3
done
cp "$scratch/original-catalog" "$v3_catalog/us-west-2.json"
cp "$scratch/original-pins" "$scratch/v3-pins.json"
# Restore needs both original handoff files and must detect a substituted frozen HCL.
mv "$build/packer.json" "$scratch/packer-backup"
expect_rejected 'missing original Ohio handoff' prepare_v3
mv "$scratch/packer-backup" "$build/packer.json"
v3=$final_v3
prepare_v3
printf 'changed' >>"$v3/shiftbox-workspace.pkr.hcl"
expect_rejected 'modified staged public recipe' "$candidate" finalize "$scratch/v3-pins.json" "$locations" "$v3"

# Development handoff for a current release writes the Ohio parameters only.
"$root/platform/development/render-aws.sh" "$stage" "$scratch/development-inputs"
cmp "$scratch/development-inputs/release-pins.json" \
  <("$here/manifest.sh" launch-pins "$stage/distribution-manifest.json" us-east-2)
[[ $(find "$scratch/development-inputs" -type f -print | wc -l) -eq 1 ]]

# A separately valid AMI id in a console parameter must still match the manifest pin.
jq '.regions["us-east-2"].templateLocation.quickCreateUrl |= sub("ami-00000000000000001"; "ami-00000000000000002")' \
  "$stage/distribution-manifest.json" >"$scratch/mismatched-launch-pins.json"
expect_rejected 'changed regional launch pin' "$here/manifest.sh" validate \
  "$scratch/mismatched-launch-pins.json" "$tag" "$commit" "$publisher"

# Earlier release archives can be verified with their original launch variants.
# The same archive is invalid for a new release even with an updated outer checksum.
mkdir -p "$scratch/legacy-archive/launch" "$scratch/legacy-assets"
tar -xzf "$stage/shiftbox-aws-support.tar.gz" -C "$scratch/legacy-archive"
for form in private public public-placement; do
  printf '{}\n' >"$scratch/legacy-archive/launch/shiftbox-aws-$form.json"
done
legacy_archive="$scratch/legacy-assets/shiftbox-aws-support.tar.gz"
tar -C "$scratch/legacy-archive" -czf "$legacy_archive" catalog docs launch setup.sh stack-policy.json
"$here/manifest.sh" validate-support "$legacy_archive"
cp "$stage/install.sh" "$stage/shiftbox-aws-cloudformation.yaml" "$scratch/legacy-assets/"
jq --arg archive_hash "$(openssl dgst -sha256 -r <"$legacy_archive" | awk '{print $1}')" \
  '.supportAssets.sha256 = $archive_hash' "$stage/distribution-manifest.json" >"$scratch/legacy-archive-v2.json"
expect_rejected 'legacy launch variants in a new release' "$here/manifest.sh" verify-assets \
  "$scratch/legacy-archive-v2.json" "$scratch/legacy-assets"

# A digest mutation, wrong object key or replacement version must not rewrite an approved stage.
jq '.["us-east-2"].versionId = "different-original"' "$locations" >"$scratch/mismatched-version.json"
expect_rejected 'replacement hosted S3 version' "$candidate" finalize "$pins" "$scratch/mismatched-version.json" "$stage"
cmp "$scratch/approved.json" "$stage/distribution-manifest.json"
jq '.["us-west-2"].key = "public/templates/latest.yaml"' "$locations" >"$scratch/mismatched-key.json"
expect_rejected 'unverified object key' "$candidate" finalize "$pins" "$scratch/mismatched-key.json" "$second_stage"
jq '.["us-west-2"].bucket = .["us-east-2"].bucket' "$locations" >"$scratch/repeated-bucket.json"
expect_rejected 'the same bucket cannot be the release bucket in two regions' \
  "$candidate" finalize "$pins" "$scratch/repeated-bucket.json" "$second_stage"
printf '\n# edited after preparation\n' >>"$stage/shiftbox-aws-cloudformation.yaml"
expect_rejected 'changed template bytes' "$candidate" finalize "$pins" "$locations" "$stage"
cmp "$scratch/approved.json" "$stage/distribution-manifest.json"

# Malformed version strings and misbound catalog provenance never produce release assets.
for bad_tag in v02.0.1-rc.2 v2.0.1-rc.0 v2.0.1; do
  jq --arg bad "$bad_tag" '.candidateTag = $bad | .runtimeCompatibility = $bad' "$pins" >"$scratch/bad-pins.json"
  expect_rejected "invalid candidate $bad_tag" "$candidate" prepare "$scratch/bad-pins.json" "$catalog" "$guides" "$scratch/bad-stage"
done
jq '.regions["us-east-2"].workspaceImage.amiId = "ami-00000000000000009"' "$pins" >"$scratch/bad-pins.json"
expect_rejected 'misbound AMI catalog' "$candidate" prepare "$scratch/bad-pins.json" "$catalog" "$guides" "$scratch/bad-stage"

printf 'CloudFormation candidate packaging tests passed.\n'
if [ "${1:-}" = --packaging-only ]; then
  exit 0
fi

# Same-run handoffs are addressed by ID and ambiguity or missing provenance must fail closed.
handoffs="$here/candidate-handoffs.jq"
jq -n --arg tag "$tag" '[
  {artifacts:[{id:7,name:("ami-build-"+$tag),expired:false}]},
  {artifacts:[{id:8,name:("ami-copy-"+$tag),expired:false},{id:9,name:"unrelated",expired:false}]}
]' >"$scratch/handoff-pages.json"
printf 'build=7\ncopy=8\nshare=\nassets=\n' >"$scratch/expected-handoffs"
jq -er --arg tag "$tag" -f "$handoffs" "$scratch/handoff-pages.json" >"$scratch/actual-handoffs"
cmp "$scratch/expected-handoffs" "$scratch/actual-handoffs"
for bad in '.[0].artifacts = []' '.[0].artifacts += .[0].artifacts' '.[0].artifacts[0].expired = true' '.[1] = {}'; do
  jq "$bad" "$scratch/handoff-pages.json" >"$scratch/bad-handoffs"
  expect_rejected 'ambiguous or missing handoff' jq -er --arg tag "$tag" -f "$handoffs" "$scratch/bad-handoffs"
done

# A complete frozen candidate still restores after intermediate artifacts age out.
jq -n --arg tag "$tag" '[{artifacts:[{id:10,name:("release-assets-"+$tag),expired:false}]}]' |
  jq -er --arg tag "$tag" -f "$handoffs" | grep -Fx 'assets=10' >/dev/null

# Exercise the approval gate against GitHub API-shaped fixtures without authenticating.
(
  export GITHUB_REPOSITORY=jflatten/ShiftBox GITHUB_EVENT_NAME=push GITHUB_REF_TYPE=tag
  export GITHUB_REF_PROTECTED=true GITHUB_RUN_ID=100 GITHUB_ACTOR=jflatten
  export GITHUB_TRIGGERING_ACTOR=jflatten SHIFTBOX_RELEASE_MAINTAINERS=jflatten
  export GITHUB_REF="refs/tags/$tag"
  export APPROVAL_FIXTURES="$scratch/approval"
  mkdir "$APPROVAL_FIXTURES"
  cat >"$scratch/bin/gh" <<'GH'
#!/usr/bin/env bash
case "$*" in
  'api repos/jflatten/ShiftBox/actions/runs/100/approvals') name=approvals ;;
  'api repos/jflatten/ShiftBox/environments/aws-release-approval') name=gate ;;
  'api repos/jflatten/ShiftBox/environments/aws-release-'candidate|'api repos/jflatten/ShiftBox/environments/aws-release-'stable) name=runtime ;;
  'api repos/jflatten/ShiftBox/environments/aws-release-approval/deployment-branch-policies?per_page=100') name=gate-tags ;;
  'api repos/jflatten/ShiftBox/environments/aws-release-'*/'deployment-branch-policies?per_page=100') name=runtime-tags ;;
  *) printf 'Unexpected approval fixture request: %s\n' "$*" >&2; exit 91 ;;
esac
cat "$APPROVAL_FIXTURES/$name"
GH
  printf '%s\n' '{"id":50,"name":"aws-release-approval","protection_rules":[{"type":"required_reviewers","reviewers":[{"type":"User","reviewer":{"id":11561330}}]},{"type":"branch_policy"}],"deployment_branch_policy":{"protected_branches":false,"custom_branch_policies":true}}' >"$APPROVAL_FIXTURES/gate"
  printf '%s\n' '{"id":51,"name":"aws-release-candidate","protection_rules":[{"type":"branch_policy"}],"deployment_branch_policy":{"protected_branches":false,"custom_branch_policies":true}}' >"$APPROVAL_FIXTURES/runtime"
  printf '%s\n' '{"total_count":1,"branch_policies":[{"name":"v*","type":"tag"}]}' >"$APPROVAL_FIXTURES/gate-tags"
  jq -n --arg tag "$tag" '{total_count:1,branch_policies:[{name:$tag,type:"tag"}]}' >"$APPROVAL_FIXTURES/runtime-tags"
  printf '%s\n' '[{"state":"approved","user":{"id":11561330},"environments":[{"name":"aws-release-approval","id":50}]}]' >"$APPROVAL_FIXTURES/approvals"
  approve=(bash "$here/verify-approval.sh")

  # The owner's review unlocks the RC with the exact approved runtime tag.
  "${approve[@]}"
  check_rejected_approval() {
    local file=$1 change=$2
    cp "$APPROVAL_FIXTURES/$file" "$scratch/original"
    jq "$change" "$scratch/original" >"$APPROVAL_FIXTURES/$file"
    expect_rejected "$file $change" "${approve[@]}"
    mv "$scratch/original" "$APPROVAL_FIXTURES/$file"
  }

  # Fail closed after an unprotected auto-creation, a missing or invalid review,
  # a lingering phase reviewer, or a tag policy admitting legacy workflows.
  check_rejected_approval gate '.protection_rules = []'
  check_rejected_approval gate '.protection_rules[0].reviewers[0].reviewer.id = 42'
  check_rejected_approval gate-tags '.branch_policies[0].type = "branch"'
  check_rejected_approval approvals '[]'
  check_rejected_approval approvals '.[0].user.id = 42'
  check_rejected_approval approvals '.[0].environments[0].id = 49'
  check_rejected_approval approvals '.[0].state = "rejected"'
  check_rejected_approval runtime '.protection_rules += [{type:"required_reviewers"}]'
  check_rejected_approval runtime-tags '.branch_policies[0].name = "v*"'
  check_rejected_approval runtime-tags '.total_count = 2'

  # The stable release uses the same approval and checks its own execution environment.
  export GITHUB_REF=refs/tags/v2.0.1
  jq '.name = "aws-release-stable"' "$APPROVAL_FIXTURES/runtime" >"$scratch/stable-env"
  mv "$scratch/stable-env" "$APPROVAL_FIXTURES/runtime"
  jq -n '{total_count:1,branch_policies:[{name:"v2.0.1",type:"tag"}]}' >"$APPROVAL_FIXTURES/runtime-tags"
  "${approve[@]}"
)

python3 - "$root" <<'PY'
from pathlib import Path
import sys
import yaml

workflows = Path(sys.argv[1]) / ".github/workflows"


def workflow(filename):
    """Read Actions YAML without interpreting the trigger key on as a boolean."""
    return yaml.load((workflows / filename).read_text(), Loader=yaml.BaseLoader)


def writable(permissions):
    """Detect write authorization regardless of whether Actions uses map or scalar syntax."""
    return permissions == "write-all" or (
        isinstance(permissions, dict) and any(access == "write" for access in permissions.values())
    )


# Ordinary checks run automatically on PRs and can be dispatched for an exact release commit.
ci = workflow("ci.yml")
assert set(ci["on"]) == {"pull_request", "workflow_dispatch"}, "Checks must avoid duplicate push runs"

# Ordinary checks never gain publication or AWS writer authority.
assert not writable(ci["permissions"])
assert all(not writable(job.get("permissions", {})) for job in ci["jobs"].values())

# CodeQL scans PRs to main without repeating the scan on push.
codeql = workflow("codeql.yml")
assert codeql["on"] == {"pull_request": {"branches": ["main"]}}, "CodeQL must run only on PRs to main"

# Production publication is triggered by version tags only and the default token is read-only.
release = workflow("release.yml")
assert set(release["on"]) == {"push"}
assert set(release["on"]["push"]) == {"tags"}
assert release["on"]["push"]["tags"]
assert not writable(release.get("permissions", {}))

# Publisher and stable verification assume separate roles after a prerequisite gate.
aws_jobs = []
for name, job in release["jobs"].items():
    for step in job["steps"]:
        if step.get("uses", "").startswith("aws-actions/configure-aws-credentials@"):
            assert job.get("permissions", {}).get("id-token") == "write", name
            assert job.get("needs"), name
            aws_jobs.append((name, step["with"]["role-to-assume"]))
assert len({role for _, role in aws_jobs}) >= 2, aws_jobs

# One read-only gate covers all release jobs, including retry paths that can
# run when another dependency is skipped. The runtime OIDC environments stay separate.
jobs = release["jobs"]
gate = jobs["approve-release"]
assert gate["environment"] == "aws-release-approval"
assert gate["needs"] == "preflight"
assert gate["permissions"] == {"contents": "read", "actions": "read"}
assert any(step.get("run") == "bash platform/release/verify-approval.sh" for step in gate["steps"])
assert [name for name, job in jobs.items() if job.get("environment") == gate["environment"]] == ["approve-release"]
for name, job in jobs.items():
    if name not in {"preflight", "approve-release"}:
        assert "approve-release" in job["needs"], name
        assert "needs.approve-release.result == 'success'" in job["if"], name

# Each AMI phase needs a fresh role session after the shared approval.
# Retry inputs come from immutable same-run artifacts rather than re-running Packer.
phases = {"candidate-ami-build": "hosted-build.sh", "candidate-ami-copy": "amis.sh prepare",
          "candidate-ami-share": "amis.sh share"}
for name, operation in phases.items():
    job = jobs[name]
    commands = "\n".join(step.get("run", "") for step in job["steps"])
    assert job["environment"] == "aws-release-candidate"
    assert job["permissions"] == {"contents": "read", "actions": "read", "id-token": "write"}
    assert "candidate-setup" in job["needs"] and operation in commands
    assert all(other not in commands for other in phases.values() if other != operation)
    assert (name, "${{ vars.SHIFTBOX_RELEASE_NETWORK_ROLE_ARN }}") in aws_jobs
    assert (name, "${{ steps.phase.outputs.role }}") in aws_jobs
    open_index, = [index for index, step in enumerate(job["steps"]) if step.get("id") == "phase"]
    action_index, = [index for index, step in enumerate(job["steps"]) if operation in step.get("run", "")]
    close_index, = [index for index, step in enumerate(job["steps"]) if "release-phase.sh close" in step.get("run", "")]
    assert open_index < action_index < close_index
    assert "always()" in job["steps"][close_index]["if"]
    upload, = [step["with"] for step in job["steps"] if step.get("uses", "").startswith("actions/upload-artifact@")]
    assert upload.get("overwrite", "false") == "false"
    if name != "candidate-ami-build":
        assert job["runs-on"] == "ubuntu-latest"
        assert all(step["with"].get("artifact-ids") for step in job["steps"]
                   if step.get("uses", "").startswith("actions/download-artifact@"))

# Candidate assembly must restore the original Ohio archive and share catalogs by same-run IDs.
assembly = jobs["candidate"]["steps"]
for phase in ("build", "share"):
    assert any(step.get("with", {}).get("artifact-ids") == "${{ steps.restore.outputs." + phase + " }}" for step in assembly)
assert set(next(step for step in jobs["candidate-ami-build"]["steps"] if step.get("id") == "upload")["with"]["path"].splitlines()) == {
    "${{ runner.temp }}/packer.json", "${{ runner.temp }}/shiftbox-workspace-guest.tar.gz"}
# The protected build owns a disposable network and passes its runner-only key
# to Packer. Both success and failure paths attempt to retire the exact state.
assert jobs["candidate-ami-build"]["runs-on"] == "ubuntu-24.04"
build_steps = jobs["candidate-ami-build"]["steps"]
phase_check_index, = [index for index, step in enumerate(build_steps) if "release-phase.sh check" in step.get("run", "")]
provision_index, = [index for index, step in enumerate(build_steps) if "release-network.sh provision" in step.get("run", "")]
build_index, = [index for index, step in enumerate(build_steps) if "hosted-build.sh" in step.get("run", "")]
retire_index, = [index for index, step in enumerate(build_steps) if "release-network.sh retire" in step.get("run", "")]
# Check every delegated role name with the control session before creating egress.
control_index, = [index for index, step in enumerate(build_steps) if step.get("id") == "control"]
assert control_index < phase_check_index < provision_index < build_index < retire_index
assert "for phase in build copy share" in build_steps[phase_check_index]["run"]
assert "always()" in build_steps[retire_index]["if"]
assert "shiftbox-publisher-network/packer" in build_steps[build_index]["run"]
assert "secrets.SHIFTBOX_RELEASE_BUILD_SSH_KEY" not in (workflows / "release.yml").read_text()
assert "SHIFTBOX_RELEASE_CANDIDATE_RUNNER" not in (workflows / "release.yml").read_text()
assert "outputs.build == ''" in jobs["candidate-ami-build"]["if"]
assert "candidate-ami-build" in jobs["candidate-ami-copy"]["needs"]
assert "candidate-ami-copy" in jobs["candidate-ami-share"]["needs"]
assert "candidate-ami-share" in jobs["candidate"]["needs"]
assert ("candidate", "${{ vars.SHIFTBOX_RELEASE_NETWORK_ROLE_ARN }}") not in aws_jobs
assert jobs["candidate"]["runs-on"] == "ubuntu-latest"

# An independent protected main workflow can recover expired state even if
# the build runner disappeared.
cleanup = workflow("cleanup-release-network.yml")

# The live rehearsal has one protected job that shares the release Terraform
# engine, retains its always-run teardown, and has no publication permission.
rehearsal = workflow("rehearse-release-network.yml")
assert set(rehearsal["on"]) == {"workflow_dispatch"}
assert rehearsal["permissions"] == {}
assert set(rehearsal["jobs"]) == {"network"}
network = rehearsal["jobs"]["network"]
assert network["environment"] == "aws-release-network-rehearsal"
assert network["permissions"] == {"actions": "read", "contents": "read", "id-token": "write"}
assert rehearsal["concurrency"]["group"] == "shiftbox-release-network-rehearsal"
assert rehearsal["concurrency"]["cancel-in-progress"] == "false"
assert "github.ref_protected" in network["if"] and "github.run_attempt == '1'" in network["if"]
commands = "\n".join(step.get("run", "") for step in network["steps"])
assert "release-network.sh provision" in commands and "release-network.sh retire" in commands
assert not any(command in commands for command in ("publish.sh", "hosted-build.sh", "release-phase.sh", "amis.sh"))
audit, oidc, provision, retire = [next(i for i, step in enumerate(network["steps"]) if step.get("id") == id)
                                  for id in ("preflight", "aws", "provision", "retire")]
assert audit < oidc < provision < retire
assert network["steps"][retire]["if"] == "always() && steps.aws.outcome == 'success'"
assert not any("secrets." in str(step) for step in network["steps"])
assert set(cleanup["on"]) == {"schedule", "workflow_dispatch"}
assert cleanup["concurrency"]["cancel-in-progress"] == "false"
assert not writable(cleanup["permissions"])
cleanup_job = cleanup["jobs"]["cleanup"]
assert cleanup_job["environment"] == "aws-release-cleanup"
assert cleanup_job["permissions"] == {"actions": "read", "contents": "read", "id-token": "write"}
for gate in ("refs/heads/main", "SHIFTBOX_RELEASE_CLEANUP_ENABLED", "jflatten/ShiftBox", "jflatten"):
    assert gate in cleanup_job["if"]
cleanup_aws, = [step["with"] for step in cleanup_job["steps"]
                if step.get("uses", "").startswith("aws-actions/configure-aws-credentials@")]
assert cleanup_aws["role-to-assume"] == "${{ vars.SHIFTBOX_RELEASE_NETWORK_CLEANUP_ROLE_ARN }}"
assert cleanup_aws["allowed-account-ids"] == "${{ vars.SHIFTBOX_RELEASE_PUBLISHER_ACCOUNT_ID }}"
cleanup_commands = "\n".join(step.get("run", "") for step in cleanup_job["steps"])
assert "recover-release-network.sh" in cleanup_commands and "release-phase.sh sweep" in cleanup_commands
assert "hosted-build.sh" not in cleanup_commands

# A first GHCR push can require a separate visibility approval. Freeze the
# exact candidate before testing anonymous layers so its protected rerun can resume.
candidate_steps = release["jobs"]["candidate"]["steps"]
# Digest-only pushing requires an explicit container builder in the same
# temporary Docker configuration as the authenticated registry export.
controller, = [step for step in candidate_steps
               if step.get("name") == "Build the full controller and record its registry digest"]
controller_commands = controller["run"]
# The native helper is produced from the same source and tied to an immutable
# same-run artifact ID before the Linux image can be built.
helper = jobs["candidate-helper"]
assert helper["runs-on"] == "${{ vars.SHIFTBOX_MAC_SIGNING_RUNNER || 'macos-15' }}"
mac_build = next(step for step in helper["steps"] if "package.sh --portable" in step.get("run", ""))
assert mac_build["env"]["SHIFTBOX_MAC_INSTALLER_IDENTITY"] == "${{ vars.SHIFTBOX_MAC_INSTALLER_IDENTITY }}"
assert helper["permissions"] == {"contents": "read"}
# The native build uploads and checksums the same disk image the controller embeds.
assert any("shasum -a 256 ShiftBox-Local-Helper.dmg" in step.get("run", "") for step in helper["steps"])
assert any("macos-helper/ShiftBox-Local-Helper.dmg" in step.get("with", {}).get("path", "") for step in helper["steps"])
assert any("macos-helper/ShiftBox-Local-Helper.pkg" in step.get("with", {}).get("path", "") for step in helper["steps"])
assert "candidate-helper" in jobs["candidate"]["needs"]
assert "needs.candidate-helper.result == 'success'" in jobs["candidate"]["if"]
assert any(step.get("with", {}).get("artifact-ids") == "${{ needs.candidate-helper.outputs.artifact }}" for step in candidate_steps)
# Fresh candidates build both native installers without a signing service.
# Recovery still consumes the frozen controller and verified same-run artifacts.
windows = jobs["candidate-helper-windows"]
assert windows["runs-on"] == "windows-2022"
assert "SHIFTBOX_WINDOWS_SIGNING_RUNNER" not in str(jobs)
assert any("-Unsigned" in step.get("run", "") for step in windows["steps"])
assert windows["environment"] == "aws-release-candidate"
assert windows["permissions"] == {"contents": "read"}
assert "needs.candidate-setup.outputs.assets == ''" in windows["if"]
assert "candidate-helper-windows" in jobs["candidate"]["needs"]
assert "needs.candidate-helper-windows.result == 'success'" in jobs["candidate"]["if"]
for arch in ("x64", "arm64"):
    artifact = "${{ needs.candidate-helper-windows.outputs." + arch + " }}"
    download, = [step for step in candidate_steps if step.get("with", {}).get("artifact-ids") == artifact]
    assert download["if"] == "steps.restore.outputs.assets == ''"
    assert arch in download["with"]["path"]
assert '--build-context "helper-assets=$helper_assets"' in controller_commands
assert '--build-arg "HELPER_SOURCE_REVISION=$SOURCE_COMMIT"' in controller_commands
assert "SOURCE_REVISION" in controller_commands and "SHA256SUMS" in controller_commands
assert "io.shiftbox.helper." in controller_commands
# Run the controller's staging commands on three tiny files. Even a
# correctly hashed Windows installer is unusable if it came from another commit.
import hashlib
import json
import os
import subprocess
import tempfile

with tempfile.TemporaryDirectory() as temp:
    candidate_dir = Path(temp) / "candidate"
    source = "a" * 40
    for target, filename in [("macos", "ShiftBox-Local-Helper.dmg"),
                             ("windows-x64", "ShiftBox-Local-Helper-windows-x64.exe"),
                             ("windows-arm64", "ShiftBox-Local-Helper-windows-arm64.exe")]:
        handoff = candidate_dir / target
        handoff.mkdir(parents=True)
        payload = target.encode()
        (handoff / filename).write_bytes(payload)
        (handoff / "SHA256SUMS").write_bytes(f"{hashlib.sha256(payload).hexdigest()}  {filename}\n".encode())
        (handoff / "SOURCE_REVISION").write_bytes((source + "\n").encode())
    # The macOS producer binds both its descriptor and its final DMG to its source revision.
    mac = candidate_dir / "macos"
    installer = mac / "ShiftBox-Local-Helper.pkg"
    installer.write_bytes(b"xar!browser installer")
    with (mac / "SHA256SUMS").open("a") as manifest:
        manifest.write(f"{hashlib.sha256(installer.read_bytes()).hexdigest()}  {installer.name}\n")
    descriptor_name = "macos-helper-release.json"
    def describe(path, build, payload):
        path.write_text(json.dumps({"release":"v1","build":build,"protocol":1,
            "architectures":["arm64"],"minimumMacOS":"13.0","sourceRevision":source,
            "sizeBytes":len(payload),"sha256":hashlib.sha256(payload).hexdigest()}))
    descriptor = mac / descriptor_name
    describe(descriptor, 5, b"macos")
    with (mac / "SHA256SUMS").open("a") as manifest:
        manifest.write(f"{hashlib.sha256(descriptor.read_bytes()).hexdigest()}  {descriptor_name}\n")

    # New bytes must advance the published build. An exact qualified retry or stable promotion is allowed.
    gate = "platform/release/verify-helper-build.py"
    assert gate in str(jobs), "release publishing must compare against the previous published helper"
    nxt = Path(temp) / "next.json"
    for build, payload, accepted in [(5,b"macos",True), (5,b"other",False), (4,b"older",False), (6,b"next",True)]:
        describe(nxt, build, payload)
        checked = subprocess.run(["python3", gate, descriptor, nxt], capture_output=True)
        assert (checked.returncode == 0) == accepted, (build, payload, checked.stderr)
    commands = controller_commands[controller_commands.index("helper_assets="):controller_commands.index("docker buildx create")]
    env = {**os.environ, "RUNNER_TEMP": Path(temp).as_posix(), "SOURCE_COMMIT": source,
           "MACOS_ARTIFACT": "101", "X64_ARTIFACT": "102", "ARM64_ARTIFACT": "103"}
    def stage():
        return subprocess.run(["bash", "-euo", "pipefail", "-c", commands], env=env, capture_output=True)
    valid = stage()
    assert valid.returncode == 0, valid.stderr
    assert len((candidate_dir / "helper-assets" / "SHA256SUMS").read_text().splitlines()) == 5
    assert (candidate_dir / "helper-assets" / installer.name).read_bytes() == installer.read_bytes()
    assert (candidate_dir / "helper-assets" / descriptor_name).read_bytes() == descriptor.read_bytes()
    descriptor.unlink()
    assert stage().returncode != 0, "accepted missing macOS release descriptor"
    describe(descriptor, 5, b"macos")
    (handoff / "SOURCE_REVISION").write_bytes(b"b" * 40 + b"\n")
    assert stage().returncode != 0, "accepted a different Windows source revision"
    (handoff / "SOURCE_REVISION").write_bytes((source + "\n").encode())
    (handoff / filename).write_bytes(b"modified")
    assert stage().returncode != 0, "accepted tampered Windows installer bytes"
verify, = [step for step in candidate_steps if "manifest.sh verify-controller" in step.get("run", "")]
assert "if" not in verify and "io.shiftbox.helper." in verify["run"]
assert controller["if"] == "steps.restore.outputs.assets == ''"
assert 'export DOCKER_CONFIG="$registry_config" BUILDX_CONFIG="$registry_config/buildx"' in controller_commands
create_builder = 'docker buildx create --name "$builder" --driver docker-container --bootstrap'
push_digest = 'docker buildx build --builder "$builder" --platform linux/amd64'
assert controller_commands.index(create_builder) < controller_commands.index(push_digest)
assert 'docker buildx rm "$builder"' in controller_commands and 'trap cleanup EXIT' in controller_commands
assert 'push-by-digest=true,name-canonical=true,push=true' in controller_commands
stage_index, = [index for index, step in enumerate(candidate_steps)
                if step.get("uses", "").startswith("actions/upload-artifact@")]
registry_index, = [index for index, step in enumerate(candidate_steps)
                   if "manifest.sh verify-controller" in step.get("run", "")]
assert registry_index > stage_index
assert "pull --platform linux/amd64" in candidate_steps[registry_index]["run"]
assert "if" not in candidate_steps[registry_index]
assert "needs.candidate.result == 'success'" in release["jobs"]["publish"]["if"]

# Stable promotion uses its own verification path rather than following the candidate build path.
publish = [name for name, job in release["jobs"].items()
           if any(f"platform/release/publish.sh {command} " in step.get("run", "")
                  for step in job["steps"] for command in ("reserve-candidate", "prepare-draft", "finalize"))]
promote = [name for name, job in release["jobs"].items()
           if any("platform/release/promote.sh" in step.get("run", "") for step in job["steps"])]
assert publish and promote and set(publish).isdisjoint(promote)
for name in promote:
    assert all("build-candidate.sh prepare" not in step.get("run", "") and
               "templates.sh upload" not in step.get("run", "")
               for step in release["jobs"][name]["steps"]), name
# Stable downloads the schema-specific RC inventory and requires review, successful cleanup and pinned public bytes.
stable = "\n".join(step.get("run", "") for step in jobs["qualify-stable"]["steps"])
assert "promote.sh verify " in stable and "verify-staffed-run" in stable
assert "verify-pinned-bundle" in stable and "asset_names(" in stable
# Release notes link each supporting tag to its own template and omit that download for old releases.
notes = (Path(sys.argv[1]) / "platform/release/release-notes.md").read_text()
assert "download/@RELEASE_TAG@/shiftbox-workspace.pkr.hcl" in notes and "/configure/workspace-ami/" in notes
assert "@RELEASE_TAG@" in str(jobs["publish"]["steps"])
print("Release workflow authority tests passed.")
PY
