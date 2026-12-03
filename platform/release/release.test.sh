#!/usr/bin/env bash
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
manifest_tool="$here/manifest.sh"
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
export COPYFILE_DISABLE=1

tag=v1.4.2-rc.1
source_commit=0123456789abcdef0123456789abcdef01234567
publisher=111122223333
manifest="$scratch/distribution.json"
mutated="$scratch/mutated.json"
assets="$scratch/assets"
support="$scratch/support"
regions=(us-east-1 us-east-2 us-west-1 us-west-2)
passed=0
failed=0

expect_ok() {
  local description=$1
  shift
  if "$@" >"$scratch/stdout" 2>"$scratch/stderr"; then
    passed=$((passed + 1))
    printf 'ok - %s\n' "$description"
  else
    failed=$((failed + 1))
    printf 'not ok - %s\n' "$description" >&2
    cat "$scratch/stderr" >&2
  fi
}

expect_rejected() {
  local description=$1 status=0
  shift
  "$@" >"$scratch/stdout" 2>"$scratch/stderr" || status=$?
  if [ "$status" -eq 0 ] || [ "$status" -ge 126 ]; then
    failed=$((failed + 1))
    printf 'not ok - %s (status %s)\n' "$description" "$status" >&2
    cat "$scratch/stderr" >&2
  else
    passed=$((passed + 1))
    printf 'ok - %s\n' "$description"
  fi
}

reject_manifest_edit() {
  local description=$1 filter=$2
  jq "$filter" "$manifest" >"$mutated"
  expect_rejected "$description" "$manifest_tool" validate "$mutated" "$tag" "$source_commit" "$publisher"
}

sha256() {
  shasum -a 256 "$1" | awk '{print $1}'
}

mkdir -p "$assets" "$support/catalog" "$support/docs"
printf 'Resources: {}\n' >"$assets/shiftbox-aws-cloudformation.yaml"
printf '#!/bin/sh\n' >"$assets/install.sh"
printf '{"Statement":[]}\n' >"$support/stack-policy.json"
printf '#!/bin/sh\n' >"$support/setup.sh"
printf '# Fixture operator guide\n' >"$support/docs/install.md"
guest="$scratch/guest"
mkdir "$guest"
printf 'fixture guest executable' >"$guest/shiftbox-agent"
printf '0123456789abcdef0123456789abcdef' >"$guest/guest-update.pub"
for member in shiftbox-agent.service shiftbox-start-agent install-toolchain.sh extend-devcontainer-cli.cjs code-server.env seal-image.sh; do
  printf 'fixture %s\n' "$member" >"$guest/$member"
done
chmod 0755 "$guest"/{shiftbox-agent,shiftbox-start-agent,install-toolchain.sh,seal-image.sh}
catalog_hashes='{}'
for region in "${regions[@]}"; do
  jq -n --arg region "$region" --arg tag "$tag" --arg commit "$source_commit" \
    --arg agent "$(sha256 "$guest/shiftbox-agent")" --arg key "$(sha256 "$guest/guest-update.pub")" \
    '{builds: [{custom_data: {region: $region, guestAgentRelease: $tag, sourceRevision: $commit,
      guestAgentSHA256: $agent, guestUpdateKeySHA256: $key}}]}'  >"$support/catalog/$region.json"
  catalog_hashes=$(jq -c --arg region "$region" --arg hash "$(sha256 "$support/catalog/$region.json")" \
    '. + {($region): $hash}' <<<"$catalog_hashes")
done
tar -C "$support" -czf "$assets/shiftbox-aws-support.tar.gz" catalog docs stack-policy.json setup.sh
jq -n --arg tag "$tag" --arg commit "$source_commit" --arg publisher "$publisher" \
  --arg template "$(sha256 "$assets/shiftbox-aws-cloudformation.yaml")" \
  --arg installer "$(sha256 "$assets/install.sh")" \
  --arg support "$(sha256 "$assets/shiftbox-aws-support.tar.gz")" \
  --argjson catalog "$catalog_hashes" -f "$here/tests/distribution-fixture.jq" >"$manifest"
release_assets="$scratch/release-assets"
mkdir "$release_assets"
cp "$assets/"* "$release_assets/"
cp "$manifest" "$release_assets/distribution-manifest.json"

source "$manifest_tool"
for version in 1 2 3; do
  fixture="$scratch/v$version"
  cp -R "$release_assets" "$fixture"
  custom='null'
  if [ "$version" = 3 ]; then
    printf 'fixture template for %s\n' "$tag" >"$fixture/shiftbox-workspace.pkr.hcl"
    tar -C "$guest" -czf "$fixture/shiftbox-workspace-guest.tar.gz" \
      shiftbox-agent guest-update.pub shiftbox-agent.service shiftbox-start-agent \
      install-toolchain.sh extend-devcontainer-cli.cjs code-server.env seal-image.sh
    custom=$(jq -n --arg template "$(sha256 "$fixture/shiftbox-workspace.pkr.hcl")" \
      --arg bundle "$(sha256 "$fixture/shiftbox-workspace-guest.tar.gz")" \
      '{template:{name:"shiftbox-workspace.pkr.hcl",sha256:$template},
        guestBundle:{name:"shiftbox-workspace-guest.tar.gz",sha256:$bundle}}')
  fi
  jq -n --arg tag "$tag" --arg commit "$source_commit" --arg publisher "$publisher" \
    --arg template "$(sha256 "$assets/shiftbox-aws-cloudformation.yaml")" --arg installer "$(sha256 "$assets/install.sh")" \
    --arg support "$(sha256 "$assets/shiftbox-aws-support.tar.gz")" --argjson catalog "$catalog_hashes" \
    --argjson version "$version" --argjson custom "$custom" -f "$here/tests/distribution-fixture.jq" |
    jq "$manifest_filter"' . as $release | if .schemaVersion >= 2 then
      .regions |= with_entries(.key as $r | .value.templateLocation.quickCreateUrl +=
        ("&param_ReleasePins=" + (launch_pins($release; $r) | tojson | @uri))) else . end' \
      >"$fixture/distribution-manifest.json"
done

# Each historical fixture has four assets. Only v3 binds both public build downloads.
for version in 1 2 3; do
  fixture="$scratch/v$version"
  jq -e --argjson v "$version" '.schemaVersion == $v and (has("customAmi") == ($v == 3))' \
    "$fixture/distribution-manifest.json" >/dev/null
  count=$(find "$fixture" -type f | wc -l)
  if [ "$version" = 3 ]; then test "$count" -eq 6; else test "$count" -eq 4; fi
done

if [ ! -x "$manifest_tool" ]; then
  printf 'Release manifest helper is missing or not executable: %s\n' "$manifest_tool" >&2
  exit 1
fi

# An RC and its same-core stable promotion consume the identical manifest bytes.
expect_ok 'validate a complete RC with four regional bindings' \
  "$manifest_tool" validate "$manifest" "$tag" "$source_commit" "$publisher"
expect_ok 'validate the same payload for the matching stable tag' \
  "$manifest_tool" validate "$manifest" v1.4.2 "$source_commit" "$publisher"
expect_ok 'verify byte checksums and all required catalog members' \
  "$manifest_tool" verify-assets "$manifest" "$assets"
expect_ok 'accept the fixed support layout with directory records' \
  "$manifest_tool" validate-support "$assets/shiftbox-aws-support.tar.gz"

# Every supported distribution binds the exact filenames and bytes expected by its release.
for version in 1 2 3; do
  fixture="$scratch/v$version"
  fixture_manifest="$fixture/distribution-manifest.json"
  expect_ok "validate the exact v$version shape" "$manifest_tool" validate "$fixture_manifest" "$tag" "$source_commit" "$publisher"
  expect_ok "verify the full v$version payload" "$manifest_tool" verify-assets "$fixture_manifest" "$fixture"
done
# v3 inherits the one-pass launch pins byte for byte from v2.
expect_ok 'emit launch pins for v3' "$manifest_tool" launch-pins "$fixture_manifest" us-east-2
cp "$scratch/stdout" "$scratch/v3-pins"
"$manifest_tool" launch-pins "$scratch/v2/distribution-manifest.json" us-east-2 >"$scratch/v2-pins"
expect_ok 'match the v2 launch pins' cmp "$scratch/v3-pins" "$scratch/v2-pins"

# A normal v3 installation needs only its three checksummed core downloads.
expect_ok 'verify v3 core downloads without fetching the custom build files' \
  "$manifest_tool" verify-core-assets "$fixture_manifest" "$assets"
expect_rejected 'full verification catches missing v3 build downloads' \
  "$manifest_tool" verify-assets "$fixture_manifest" "$assets"
# Each new download is verified independently, even when the other five files match.
for file in shiftbox-workspace.pkr.hcl shiftbox-workspace-guest.tar.gz; do
  cp "$fixture/$file" "$scratch/original"
  printf 'substituted' >>"$fixture/$file"
  expect_rejected "full verification catches substituted $file" "$manifest_tool" verify-assets "$fixture_manifest" "$fixture"
  mv "$scratch/original" "$fixture/$file"
done
# Older schemas reject new fields and v3 refuses missing, extra, renamed or malformed descriptors.
for version in 1 2; do
  jq --slurpfile new "$fixture_manifest" '.customAmi = $new[0].customAmi' "$scratch/v$version/distribution-manifest.json" >"$mutated"
  expect_rejected "reject v3 fields in v$version" "$manifest_tool" validate "$mutated" "$tag" "$source_commit" "$publisher"
done
for edit in 'del(.customAmi)' 'del(.customAmi.guestBundle)' '.customAmi.extra = {}' \
    '.customAmi.template.name = "custom.pkr.hcl"' '.customAmi.guestBundle.sha256 |= ascii_upcase'; do
  jq "$edit" "$fixture_manifest" >"$mutated"
  expect_rejected "reject invalid v3 descriptor ($edit)" "$manifest_tool" validate "$mutated" "$tag" "$source_commit" "$publisher"
done

# Requested source identity and strict Git tags govern whether a candidate is eligible.
expect_rejected 'reject another RC with the same core' \
  "$manifest_tool" validate "$manifest" v1.4.2-rc.2 "$source_commit" "$publisher"
expect_rejected 'reject stable with a different core' \
  "$manifest_tool" validate "$manifest" v1.4.3 "$source_commit" "$publisher"
expect_rejected 'reject a release tag containing a leading zero' \
  "$manifest_tool" validate "$manifest" v01.4.2 "$source_commit" "$publisher"
expect_rejected 'reject RC number zero' \
  "$manifest_tool" validate "$manifest" v1.4.2-rc.0 "$source_commit" "$publisher"
expect_rejected 'reject an unrelated independently observed source commit' \
  "$manifest_tool" validate "$manifest" "$tag" 1111111111111111111111111111111111111111 "$publisher"
expect_rejected 'reject a different independently approved publisher' \
  "$manifest_tool" validate "$manifest" "$tag" "$source_commit" 999988887777
reject_manifest_edit 'reject an unknown distribution schema version' '.schemaVersion = 4'
reject_manifest_edit 'reject missing release inputs from a version 2 console link' '.schemaVersion = 2'
reject_manifest_edit 'reject a stable label in the embedded candidate field' '.candidateTag = "v1.4.2"'
reject_manifest_edit 'reject stable as a substitute runtime compatibility identity' '.runtimeCompatibility = "v1.4.2"'

# Customers consume only the approved digest, publisher metadata and exact regional descriptors.
reject_manifest_edit 'reject an unrelated controller repository' '.controller.repository = "ghcr.io/other/shiftbox"'
reject_manifest_edit 'reject a tagged controller instead of a digest' '.controller.digest = "latest"'
reject_manifest_edit 'reject an unexpected controller platform' '.controller.platform = "linux/arm64"'
reject_manifest_edit 'reject a floating PostgreSQL image' '.postgresImage = "docker.io/library/postgres:17"'
reject_manifest_edit 'reject a foreign PostgreSQL image even when its digest is pinned' '.postgresImage |= sub("library/postgres"; "other/postgres")'
reject_manifest_edit 'reject changing the template asset filename' '.template.name = "other-template.yaml"'
reject_manifest_edit 'reject a malformed template SHA-256' '.template.sha256 = "checksum"'
reject_manifest_edit 'reject an absent supported region' 'del(.regions["us-west-1"])'
reject_manifest_edit 'reject an extra region' '.regions["eu-west-1"] = .regions["us-west-1"]'
reject_manifest_edit 'reject a malformed ECS host AMI ID' '.regions["us-east-2"].hostAmiId = "ami-invalid"'
reject_manifest_edit 'reject an incompatible workspace disk minimum' '.regions["us-east-2"].workspaceImage.minimumDiskGiB = 8'
reject_manifest_edit 'reject a guest release mismatch' '.regions["us-east-2"].workspaceImage.guestRelease = "development"'
reject_manifest_edit 'reject a catalog member outside the fixed layout' '.regions["us-east-2"].workspaceImage.catalogPath = "../us-east-2.json"'

# The region, exact bucket/key/version and console URL must bind to one verified template.
reject_manifest_edit 'reject a mismatched regional checksum' '.regions["us-east-2"].templateLocation.sha256 = ("0" * 64)'
reject_manifest_edit 'reject a key without the template hash' '.regions["us-east-2"].templateLocation.key = "public/templates/latest.yaml"'
reject_manifest_edit 'reject an empty object version' '.regions["us-east-2"].templateLocation.versionId = ""'
reject_manifest_edit 'reject a different object version in the S3 URL' '.regions["us-east-2"].templateLocation.url |= sub("versionId=.*"; "versionId=other")'
reject_manifest_edit 'reject a copied quick-create link from another region' '.regions["us-east-2"].templateLocation.quickCreateUrl = .regions["us-west-1"].templateLocation.quickCreateUrl'
reject_manifest_edit 'reject a quick-create link with broken percent encoding' '.regions["us-east-2"].templateLocation.quickCreateUrl |= sub("%25"; "%")'
location=$(jq -r '.regions["us-east-2"].templateLocation.url' "$manifest")
expect_ok 'generate a canonical quick-create link for an encoded S3 object version' \
  "$manifest_tool" quick-create us-east-2 "$location"
expected=$(jq -r '.regions["us-east-2"].templateLocation.quickCreateUrl' "$manifest")
if [ "$(cat "$scratch/stdout")" != "$expected" ]; then
  failed=$((failed + 1))
  printf 'not ok - quick-create URL encodes the full versioned S3 URL exactly once\n' >&2
fi
expect_rejected 'reject a regional S3 endpoint mismatch in a generated console link' \
  "$manifest_tool" quick-create us-west-1 "$location"
expect_rejected 'reject constructing a quick-create link for an unversioned S3 URL' \
  "$manifest_tool" quick-create us-east-2 "${location%%\?*}"

# Downloads must match the manifest, including the regional catalog inside a rehashed archive.
printf '\n# changed after approval\n' >>"$assets/shiftbox-aws-cloudformation.yaml"
expect_rejected 'reject altered downloaded template bytes' \
  "$manifest_tool" verify-assets "$manifest" "$assets"
printf 'Resources: {}\n' >"$assets/shiftbox-aws-cloudformation.yaml"
printf '{"region":"changed"}\n' >"$support/catalog/us-east-2.json"
tar -C "$support" -czf "$assets/shiftbox-aws-support.tar.gz" catalog docs stack-policy.json setup.sh
jq --arg hash "$(sha256 "$assets/shiftbox-aws-support.tar.gz")" '.supportAssets.sha256 = $hash' \
  "$manifest" >"$mutated"
expect_rejected 'reject changed regional catalog even when the outer archive hash matches' \
  "$manifest_tool" verify-assets "$mutated" "$assets"

# Invalid archives model accidental packaging, duplicate names, traversal and unsafe file types.
python3 - "$support" "$scratch" <<'PY'
import io
from pathlib import Path
import sys
import tarfile

support, scratch = map(Path, sys.argv[1:])
for name, addition in (
    ("private", "private/example.log"),
    ("traversal", "../outside"),
    ("absolute", "/tmp/outside"),
    ("duplicate", "catalog/us-east-2.json"),
    ("symlink", "docs/outside.md"),
    ("hardlink", "docs/alias.md"),
    ("missing-catalog", None),
):
    with tarfile.open(scratch / f"{name}.tar.gz", "w:gz") as archive:
        for member in sorted(path for path in support.rglob("*") if path.is_file()):
            path = member.relative_to(support).as_posix()
            if name != "missing-catalog" or path != "catalog/us-east-2.json":
                archive.add(member, arcname=path)
        if addition is None:
            continue
        entry = tarfile.TarInfo(addition)
        if name in {"symlink", "hardlink"}:
            entry.type = tarfile.SYMTYPE if name == "symlink" else tarfile.LNKTYPE
            entry.linkname = "docs/install.md"
            archive.addfile(entry)
        else:
            entry.size = 1
            archive.addfile(entry, io.BytesIO(b"x"))
PY
for invalid in private traversal absolute duplicate symlink hardlink missing-catalog; do
  expect_rejected "reject an unsafe support archive ($invalid)" \
    "$manifest_tool" validate-support "$scratch/$invalid.tar.gz"
done

# Only an explicitly approved maintainer's protected tag push can enter publication.
publisher_tool="$here/publish.sh"
promote_tool="$here/promote.sh"
release_event() {
  env GITHUB_REPOSITORY=jflatten/ShiftBox GITHUB_EVENT_NAME=push GITHUB_REF_TYPE=tag \
    GITHUB_REF="refs/tags/$tag" GITHUB_REF_PROTECTED=true GITHUB_ACTOR=maintainer \
    GITHUB_TRIGGERING_ACTOR=maintainer SHIFTBOX_RELEASE_MAINTAINERS=maintainer,other \
    "$@" "$publisher_tool" check-event
}
expect_ok 'accept an approved protected RC tag push' release_event
expect_rejected 'reject an unprotected version tag' release_event GITHUB_REF_PROTECTED=false
expect_rejected 'reject a release run initiated by a pull request' release_event GITHUB_EVENT_NAME=pull_request
expect_rejected 'reject a branch ref impersonating a tag' release_event GITHUB_REF=refs/heads/main
expect_rejected 'reject a workflow from an unexpected repository' release_event GITHUB_REPOSITORY=example/ShiftBox
expect_rejected 'reject an unapproved tag actor' release_event GITHUB_ACTOR=guest
expect_rejected 'reject an unapproved workflow rerun actor' release_event GITHUB_TRIGGERING_ACTOR=guest
expect_rejected 'reject a tag outside the official version syntax' release_event GITHUB_REF=refs/tags/v1.4.2-rc.01

# A tag's peeled commit must match both the push and the reviewed main lineage.
source_repo="$scratch/source"
git init -q "$source_repo"
git -C "$source_repo" config commit.gpgSign false
git -C "$source_repo" config tag.gpgSign false
git -C "$source_repo" -c user.name='Release fixture' -c user.email='fixture@example.test' commit -qm reviewed --allow-empty
reviewed=$(git -C "$source_repo" rev-parse HEAD)
git -C "$source_repo" update-ref refs/remotes/origin/main "$reviewed"
git -C "$source_repo" tag "$tag" "$reviewed"
git -C "$source_repo" -c user.name='Release fixture' -c user.email='fixture@example.test' commit -qm pending --allow-empty
unreviewed=$(git -C "$source_repo" rev-parse HEAD)
git -C "$source_repo" tag v1.4.2-rc.2 "$unreviewed"
check_source() { (cd "$source_repo" && "$publisher_tool" check-source "$@"); }
expect_ok 'accept the exact tag commit reachable from reviewed main' check_source "$tag" "$reviewed"
expect_rejected 'reject a tag that moved since the protected push' check_source "$tag" "$unreviewed"
expect_rejected 'reject a candidate not reachable from reviewed main' check_source v1.4.2-rc.2 "$unreviewed"

# An interrupted draft may reuse only bytes bound to the original manifest.
release_json="$scratch/rc-release.json"
partial_json="$scratch/partial-release.json"
draft_marker="<!-- shiftbox-release manifest-sha256=$(sha256 "$manifest") source=$source_commit -->"
jq -n --arg tag "$tag" --arg commit "$source_commit" --arg marker "$draft_marker" --arg manifest "$(sha256 "$manifest")" \
  --slurpfile payload "$manifest" '
  {id:9001,tag_name:$tag,target_commitish:$commit,body:$marker,prerelease:true,draft:false,immutable:true,
   assets: ([$payload[0].installer, $payload[0].template, $payload[0].supportAssets,
       {name:"distribution-manifest.json",sha256:$manifest}] | to_entries |
     map({id:(1000+.key),name:.value.name,digest:("sha256:"+.value.sha256),state:"uploaded"}))}' >"$release_json"
jq '.draft = true | .immutable = false | .assets |= .[:2]' "$release_json" >"$partial_json"
check_draft() {
  SHIFTBOX_RELEASE_PUBLISHER_ACCOUNT_ID="$publisher" "$publisher_tool" verify-draft "$tag" "$source_commit" "$release_assets" "$1"
}
expect_ok 'resume a partial draft with the authorized manifest marker' check_draft "$partial_json"
expect_ok 'recognize a completed immutable release with the same assets' check_draft "$release_json"
for edit in '.body = "wrong marker"' '.assets[0].digest = "sha256:bad"' \
  '.assets[0].name = "unplanned-asset.bin"' '.tag_name = "v1.4.2-rc.2"'; do
  jq "$edit" "$partial_json" >"$mutated"
  expect_rejected "reject partial draft identity drift ($edit)" check_draft "$mutated"
done
jq '.immutable = false' "$release_json" >"$mutated"
expect_rejected 'reject a mutable release as completed evidence' check_draft "$mutated"
jq '.assets |= .[:3]' "$release_json" >"$mutated"
expect_rejected 'reject a published release with a missing asset' check_draft "$mutated"
expect_ok 'allow a stable update above the current default' "$publisher_tool" check-stable-latest v1.10.0 v1.9.9
expect_rejected 'reject an older stable rerun that would move the default backward' \
  "$publisher_tool" check-stable-latest v1.9.9 v1.10.0

# Stable promotion requires one exact immutable RC and every independently recorded gate.
qualification="$scratch/qualification.json"
jq -n --slurpfile rc "$release_json" --slurpfile payload "$manifest" '
  $rc[0] as $rc | $payload[0] as $payload |
  {schemaVersion: 1,
   candidate: {tag:$rc.tag_name,sourceCommit:$payload.sourceCommit,releaseId:$rc.id,
     assets:($rc.assets | map({key:.name,value:{id,sha256:(.digest | ltrimstr("sha256:"))}}) | from_entries),
     controllerDigest:$payload.controller.digest,templateSha256:$payload.template.sha256},
   regionalLaunches:($payload.regions | map_values({amiId:.workspaceImage.amiId,
     publisherAccountId:$payload.publisherAccountId,versionId:.templateLocation.versionId,
     templateSha256:.templateLocation.sha256,publicBoot:true,encryptedRoot:true,
     hostedTemplateValidated:true,cleanupVerified:true})),
   freshInstall:{region:"us-east-2",consoleIde:true,privateHttps:true,protectedSetup:true,anonymousPull:true,cliResume:true},
   gateResults:([range(1;15) | {key:("V"+tostring),value:"pass"}] | from_entries),cleanupVerified:true}' >"$qualification"
check_promotion() {
  "$promote_tool" verify "$manifest" "$1" "$release_assets" "$2" v1.4.2 "$source_commit" "$publisher"
}
expect_ok 'accept qualification of the exact RC payload for stable' check_promotion "$qualification" "$release_json"
for edit in '.candidate.sourceCommit = ("0" * 40)' '.candidate.releaseId = 2222' \
  '.candidate.assets["install.sh"].id = 2222' '.candidate.templateSha256 = ("0" * 64)' \
  'del(.regionalLaunches["us-west-2"])' '.regionalLaunches["us-east-2"].versionId = "different"' \
  '.regionalLaunches["us-east-2"].publisherAccountId = "222233334444"' \
  '.freshInstall.anonymousPull = false' '.freshInstall.consoleIde = false' \
  '.gateResults.V10 = "fail"' '.cleanupVerified = false'; do
  jq "$edit" "$qualification" >"$mutated"
  expect_rejected "reject incompatible qualification ($edit)" check_promotion "$mutated" "$release_json"
done
jq '.prerelease = false' "$release_json" >"$mutated"
expect_rejected 'reject a non-prerelease as RC evidence' check_promotion "$qualification" "$mutated"

# Stable promotion accepts the exact new console links without rebuilding or changing candidate assets.
# shellcheck source=platform/release/manifest.sh
source "$manifest_tool"
v2_assets="$scratch/v2-assets"
mkdir "$v2_assets"
cp "$release_assets/install.sh" "$release_assets/shiftbox-aws-cloudformation.yaml" \
  "$release_assets/shiftbox-aws-support.tar.gz" "$v2_assets/"
v2_manifest="$v2_assets/distribution-manifest.json"
jq "$manifest_filter"'
  .schemaVersion = 2 | . as $release |
  .regions |= with_entries(.key as $region | .value.templateLocation |=
    (.quickCreateUrl = release_console_url($release; $region; .url)))
' "$manifest" >"$v2_manifest"
v2_manifest_hash=$(sha256 "$v2_manifest")
jq --arg hash "$v2_manifest_hash" --arg source "$source_commit" '
  .body = "<!-- shiftbox-release manifest-sha256=\($hash) source=\($source) -->" |
  (.assets[] | select(.name == "distribution-manifest.json").digest) = "sha256:\($hash)"
' "$release_json" >"$scratch/v2-release.json"
jq --arg hash "$v2_manifest_hash" '.candidate.assets["distribution-manifest.json"].sha256 = $hash' \
  "$qualification" >"$scratch/v2-qualification.json"
expect_ok 'accept verified schema version 2 candidate assets for stable promotion' \
  "$promote_tool" verify "$v2_manifest" "$scratch/v2-qualification.json" "$v2_assets" \
  "$scratch/v2-release.json" v1.4.2 "$source_commit" "$publisher"

# Reconcile a partial publication against a fixture REST API, then rerun it without another mutation.
fake_bin="$scratch/publication-bin"
mkdir "$fake_bin"
cat >"$fake_bin/git" <<'GIT'
#!/usr/bin/env bash
case "$1" in
  rev-parse) printf '%s\n' "$RELEASE_FIXTURE_SOURCE" ;;
  merge-base) exit 0 ;;
  *) exit 91 ;;
esac
GIT
cat >"$fake_bin/gh" <<'GH'
#!/usr/bin/env bash
set -euo pipefail
case "$1:$2" in
  api:--paginate) jq '[ [.] ]' "$RELEASE_FIXTURE_STATE" ;;
  release:upload)
    name=${4##*/}
    digest="sha256:$(shasum -a 256 "$4" | awk '{print $1}')"
    jq -e --arg name "$name" 'all(.assets[]; .name != $name)' "$RELEASE_FIXTURE_STATE" >/dev/null
    jq --arg name "$name" --arg digest "$digest" \
      '.assets += [{id:(1000 + (.assets|length)),name:$name,digest:$digest,state:"uploaded"}]' \
      "$RELEASE_FIXTURE_STATE" >"$RELEASE_FIXTURE_STATE.next"
    mv "$RELEASE_FIXTURE_STATE.next" "$RELEASE_FIXTURE_STATE"
    printf 'upload %s\n' "$name" >>"$RELEASE_FIXTURE_WRITES"
    ;;
  api:--method)
    if [ "$3" = PATCH ] && [ "$5" = --input ] && [ "$6" = - ]; then
      # GitHub can assign a placeholder tag when a draft notes update omits tag_name.
      edit=$(cat)
      jq --argjson edit "$edit" '
        . + $edit | .tag_name = ($edit.tag_name // "untagged-eaa976852465dbef6735")
      ' "$RELEASE_FIXTURE_STATE" >"$RELEASE_FIXTURE_STATE.next"
      mv "$RELEASE_FIXTURE_STATE.next" "$RELEASE_FIXTURE_STATE"
      printf 'update draft\n' >>"$RELEASE_FIXTURE_WRITES"
      cat "$RELEASE_FIXTURE_STATE"
      exit 0
    fi
    if [ "$3" != PATCH ] || [ "$5" != -F ] || [ "$6" != draft=false ] || [ "$8" != make_latest=false ]; then exit 91; fi
    jq '.draft = false | .immutable = true' "$RELEASE_FIXTURE_STATE" >"$RELEASE_FIXTURE_STATE.next"
    mv "$RELEASE_FIXTURE_STATE.next" "$RELEASE_FIXTURE_STATE"
    printf 'publish\n' >>"$RELEASE_FIXTURE_WRITES"
    cat "$RELEASE_FIXTURE_STATE"
    ;;
  *) exit 91 ;;
esac
GH
chmod +x "$fake_bin/git" "$fake_bin/gh"
fixture_state="$scratch/draft-state.json"
fixture_writes="$scratch/draft-writes.log"
cp "$partial_json" "$fixture_state"
: >"$fixture_writes"
printf 'Fixture release notes\n' >"$scratch/notes.md"
publication_fixture() {
  env PATH="$fake_bin:$PATH" GITHUB_REPOSITORY=jflatten/ShiftBox GITHUB_EVENT_NAME=push GITHUB_REF_TYPE=tag \
    GITHUB_REF="refs/tags/$tag" GITHUB_REF_PROTECTED=true GITHUB_ACTOR=maintainer GITHUB_TRIGGERING_ACTOR=maintainer \
    GITHUB_SHA="$source_commit" GITHUB_RUN_ID=12345 SHIFTBOX_RELEASE_MAINTAINERS=maintainer SHIFTBOX_RELEASE_PUBLISHER_ACCOUNT_ID="$publisher" \
    RELEASE_FIXTURE_SOURCE="$source_commit" RELEASE_FIXTURE_STATE="$fixture_state" RELEASE_FIXTURE_WRITES="$fixture_writes" \
    "$publisher_tool" "$@"
}
# A frozen AMI handoff may resume only its own untouched build reservation.
body="<!-- shiftbox-candidate source=$source_commit run=12345 -->"
jq --arg body "$body" '.body=$body | .assets=[]' "$partial_json" >"$scratch/reservation.json"
cp "$scratch/reservation.json" "$fixture_state"
expect_ok 'resume the exact same-run draft reservation without writes' \
  publication_fixture resume-candidate "$tag" "$source_commit"
expect_rejected 'never restart a build against an existing reservation' \
  publication_fixture reserve-candidate "$tag" "$source_commit"
jq '.body |= sub("12345"; "45678")' "$scratch/reservation.json" >"$fixture_state"
expect_rejected 'reject a draft reservation from another run' \
  publication_fixture resume-candidate "$tag" "$source_commit"
cp "$partial_json" "$fixture_state"
expect_rejected 'reject a reservation with modified draft assets' \
  publication_fixture resume-candidate "$tag" "$source_commit"
expect_ok 'reservation validation leaves the draft unchanged' test ! -s "$fixture_writes"

expect_rejected 'refuse to expose the draft before missing assets are uploaded' \
  publication_fixture finalize "$tag" "$source_commit" "$release_assets"
expect_ok 'upload only the missing assets to the preserved draft' \
  publication_fixture prepare-draft "$tag" "$source_commit" "$release_assets" "$scratch/notes.md"
expect_ok 'publish the completed immutable candidate' \
  publication_fixture finalize "$tag" "$source_commit" "$release_assets"
expect_ok 'reuse the same published candidate on a retry' \
  publication_fixture prepare-draft "$tag" "$source_commit" "$release_assets" "$scratch/notes.md"
expect_ok 'make finalization of the published candidate a no-op' \
  publication_fixture finalize "$tag" "$source_commit" "$release_assets"
printf 'upload distribution-manifest.json\nupload shiftbox-aws-support.tar.gz\npublish\n' >"$scratch/expected-writes"
expect_ok 'preserve existing assets and publish exactly once' cmp "$scratch/expected-writes" "$fixture_writes"

# Replacing a same-run reservation with final notes must keep the existing Git tag attached.
cp "$scratch/reservation.json" "$fixture_state"
: >"$fixture_writes"
expect_ok 'bind the final draft notes to the protected RC tag during the update' \
  publication_fixture prepare-draft "$tag" "$source_commit" "$release_assets" "$scratch/notes.md"
# shellcheck disable=SC2016
expect_ok 'keep the exact source and four assets on the draft prerelease' \
  jq -e --arg tag "$tag" --arg source "$source_commit" \
  '.tag_name == $tag and .target_commitish == $source and .draft and .prerelease and (.assets | length) == 4' "$fixture_state"

# A partial six-file upload retains its assigned ID. Anonymous downloads must reproduce each frozen byte.
v3_dir="$scratch/v3"
v3_json="$v3_dir/distribution-manifest.json"
jq --arg marker "<!-- shiftbox-release manifest-sha256=$(sha256 "$v3_json") source=$source_commit -->" \
  '.body=$marker | .assets[0].id=7654 | .assets |= .[:1]' "$partial_json" >"$fixture_state"
expect_ok 'complete a partial six-file draft' publication_fixture prepare-draft "$tag" "$source_commit" "$v3_dir" "$scratch/notes.md"
expect_ok 'retain pre-existing GitHub asset ID' jq -e '.assets[0].id == 7654 and (.assets|length)==6' "$fixture_state"
expect_ok 'publish frozen six-file draft' publication_fixture finalize "$tag" "$source_commit" "$v3_dir"
cat >"$fake_bin/curl" <<'CURL'
#!/usr/bin/env bash
set -eu
while [[ $# -gt 1 ]]; do
  case $1 in --output) out=$2; shift ;; esac
  shift
done
case "$1" in
  "https://api.github.com/repos/jflatten/ShiftBox/releases/tags/$FIXTURE_PUBLIC_TAG") cp "$RELEASE_FIXTURE_STATE" "$out" ;;
  "https://github.com/jflatten/ShiftBox/releases/download/$FIXTURE_PUBLIC_TAG/"*) cp "$FIXTURE_PUBLIC_DIR/${1##*/}" "$out" ;;
  *) exit 91 ;;
esac
CURL
chmod +x "$fake_bin/curl"
export FIXTURE_PUBLIC_TAG="$tag" FIXTURE_PUBLIC_DIR="$scratch/anonymous-files"
cp -R "$v3_dir" "$FIXTURE_PUBLIC_DIR"
expect_ok 'read back all anonymous downloads with public RC IDs' publication_fixture readback "$tag" "$source_commit" "$v3_dir"
cp "$scratch/stdout" "$scratch/public-ids.json"
expect_ok 'record all six public GitHub IDs and verified hashes' jq -e \
  '.assets | length == 6 and any(.[]; .id == 7654 and (.sha256 | length) == 64)' "$scratch/public-ids.json"
printf changed >>"$FIXTURE_PUBLIC_DIR/shiftbox-workspace.pkr.hcl"
expect_rejected 'reject changed anonymous template download' publication_fixture readback "$tag" "$source_commit" "$v3_dir"
rm "$FIXTURE_PUBLIC_DIR/shiftbox-workspace-guest.tar.gz"
expect_rejected 'reject unavailable anonymous guest archive' publication_fixture readback "$tag" "$source_commit" "$v3_dir"

# Each independent custom build passes with its own observations. Swapping either
# workspace observation between individually passing runs must stop stable publication.
for n in 2 3; do
  jq --slurpfile p "$v3_json" --slurpfile rc "$fixture_state" --arg run "sbq-100-$n" \
     --arg suffix "${n}0000000000000000" --arg agent "$(sha256 "$guest/shiftbox-agent")" \
     --arg key "$(sha256 "$guest/guest-update.pub")" -f "$here/tests/custom-qualification.jq" \
     "$qualification" >"$scratch/qualified-$n.json"
done
verify_custom() {
  "$promote_tool" verify "$v3_json" "$1" "$v3_dir" "$fixture_state" v1.4.2 "$source_commit" "$publisher"
}
expect_ok 'accept the first independently qualified custom build' verify_custom "$scratch/qualified-2.json"
expect_ok 'accept the second independently qualified custom build' verify_custom "$scratch/qualified-3.json"
expect_rejected 'legacy evidence cannot promote a six-asset release' verify_custom "$qualification"
for edit in '.customAmiBuild.workspaceImageId = $other[0].customAmiBuild.workspaceImageId' \
  '.customAmiBuild.markerValue = $other[0].customAmiBuild.markerValue' \
  '.customAmiBuild.custom.manifestSha256 = "wrong"' '.customAmiBuild.guestAgentRelease = "another"' \
  '.customAmiBuild.guestAgentSHA256 = ("a"*64)' '.customAmiBuild.guestUpdateKeySHA256 = ("b"*64)' \
  '.customAmiBuild.cleanup.snapshotsRemoved = false' 'del(.customAmiBuild.cleanup.canaryRemoved)' \
  '.customAmiBuild.profileReloaded = false' '.customAmiBuild.custom.keyPair = .customAmiBuild.baseline.keyPair' \
  '.candidate.assets["shiftbox-workspace.pkr.hcl"].id += 1'; do
  jq --slurpfile other "$scratch/qualified-3.json" "$edit" "$scratch/qualified-2.json" >"$mutated"
  expect_rejected "refuse incomplete or unrelated custom build evidence ($edit)" verify_custom "$mutated"
done

# Rehash a substituted regional catalog through the entire payload and evidence.
# Even consistent outer digests cannot make its key agree with the downloaded agent bundle.
(
  altered="$scratch/altered-catalog"
  cp -R "$v3_dir" "$altered"
  mkdir "$altered/support"
  tar -xzf "$altered/shiftbox-aws-support.tar.gz" -C "$altered/support"
  catalog="$altered/support/catalog/us-west-2.json"
  jq '.builds[0].custom_data.guestUpdateKeySHA256 = ("f"*64)' "$catalog" >"$mutated"
  cp "$mutated" "$catalog"
  tar -czf "$altered/shiftbox-aws-support.tar.gz" -C "$altered/support" catalog docs setup.sh stack-policy.json
  jq --arg catalog "$(sha256 "$catalog")" --arg support "$(sha256 "$altered/shiftbox-aws-support.tar.gz")" "$manifest_filter"'
    .regions["us-west-2"].workspaceImage.catalogSha256=$catalog | .supportAssets.sha256=$support | . as $p |
    .regions["us-west-2"].templateLocation |= (.quickCreateUrl=release_console_url($p;"us-west-2";.url))' \
    "$v3_json" >"$altered/distribution-manifest.json"
  jq --slurpfile p "$altered/distribution-manifest.json" --arg hash "$(sha256 "$altered/distribution-manifest.json")" '
    (.assets[] | select(.name=="distribution-manifest.json").digest)="sha256:"+$hash |
    (.assets[] | select(.name=="shiftbox-aws-support.tar.gz").digest)="sha256:"+$p[0].supportAssets.sha256' \
    "$fixture_state" >"$altered/release.json"
  jq --slurpfile r "$altered/release.json" '.candidate.assets |= with_entries(.key as $k |
    .value.sha256 = ($r[0].assets[] | select(.name==$k) | .digest | ltrimstr("sha256:")))' \
    "$scratch/qualified-2.json" >"$altered/evidence.json"
  "$manifest_tool" verify-assets "$altered/distribution-manifest.json" "$altered"
  if "$promote_tool" verify "$altered/distribution-manifest.json" "$altered/evidence.json" "$altered" \
      "$altered/release.json" v1.4.2 "$source_commit" "$publisher"; then exit 1; fi
)

printf '%s passed, %s failed\n' "$passed" "$failed"
[ "$failed" -eq 0 ]
