#!/usr/bin/env bash
# Prepares a local RC payload and finalizes it after independently verified versioned URLs exist.
set -euo pipefail
umask 022

usage() {
  cat >&2 <<'HELP'
Usage:
  build-candidate.sh prepare <pins.json> <catalog-directory> <public-guide-directory> <stage-directory> [<original-build-directory>]
  build-candidate.sh finalize <pins.json> <template-locations.json> <stage-directory>
HELP
  exit 2
}

here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=platform/release/manifest.sh
source "$here/manifest.sh"

case "${1:-}:$#" in
  prepare:5|prepare:6) operation=$1 pins=$2 catalog=$3 guides=$4 stage=$5 build=${6:-} ;;
  finalize:4) operation=$1 pins=$2 locations=$3 stage=$4 ;;
  *) usage ;;
esac
schema=$(jq -er '.schemaVersion | select(. == 2 or . == 3)' "$pins") || manifest_fail 'unsupported candidate schema'
[[ -n "$stage" && "${stage%/}" != "" ]] || usage
stage=${stage%/}
mkdir -p -- "$(dirname -- "$stage")"
lock="$stage.lock"
mkdir -- "$lock" || { manifest_fail 'another process is using this candidate stage'; exit 1; }
scratch=''
cleanup() {
  if [[ -n "$scratch" ]]; then
    rm -rf -- "$scratch"
  fi
  rmdir -- "$lock"
}
trap cleanup EXIT
scratch=$(mktemp -d "$(dirname -- "$stage")/.shiftbox-candidate.XXXXXXXX")

# A prepared stage is reusable only when every existing artifact matches.
check_destination() {
  local artifact=$1 target=$2
  if [[ -L "$target" || -e "$target" ]] && { [[ ! -f "$target" || -L "$target" ]] || ! cmp -s "$artifact" "$target"; }; then
    manifest_fail "candidate already has different bytes for ${target##*/}"
    return 1
  fi
}

asset_checksums() {
  local directory=$1
  local custom='{}'
  if [[ $schema == 3 ]]; then
    local hcl_sha bundle_sha
    hcl_sha=$(manifest_sha256 "$directory/shiftbox-workspace.pkr.hcl") || return 1
    bundle_sha=$(manifest_sha256 "$directory/shiftbox-workspace-guest.tar.gz") || return 1
    custom=$(jq -n --arg hcl "$hcl_sha" --arg bundle "$bundle_sha" '
      {customAmi:{template:{name:"shiftbox-workspace.pkr.hcl",sha256:$hcl},
        guestBundle:{name:"shiftbox-workspace-guest.tar.gz",sha256:$bundle}}}')
  fi
  jq -n --argjson custom "$custom" --arg template "$(manifest_sha256 "$directory/shiftbox-aws-cloudformation.yaml")" \
    --arg installer "$(manifest_sha256 "$directory/install.sh")" \
    --arg support "$(manifest_sha256 "$directory/shiftbox-aws-support.tar.gz")" '
    {template:{name:"shiftbox-aws-cloudformation.yaml",sha256:$template},
     installer:{name:"install.sh",sha256:$installer},
     supportAssets:{name:"shiftbox-aws-support.tar.gz",sha256:$support}} + $custom
  '
}

stage_custom_recipe() {
  local recipe="$here/../packer/aws" name=shiftbox-workspace-guest.tar.gz region
  local tag commit publisher bundle_sha fingerprints
  [[ -n "$build" && -f "$build/$name" && ! -L "$build/$name" ]] ||
    { manifest_fail 'restore the original Ohio build archive'; return 1; }
  tag=$(jq -er .candidateTag "$pins")
  commit=$(jq -er .sourceCommit "$pins")
  publisher=$(jq -er .publisherAccountId "$pins")
  "$here/amis.sh" packer-handoff "$tag" "$commit" "$publisher" "$build/packer.json" >"$scratch/ohio.json"
  cp -- "$build/$name" "$scratch/assets/$name"
  fingerprints=$(python3 "$recipe/guest-bundle.py" verify "$scratch/assets/$name")
  # All regional catalogs descend from this Ohio build. Only region and output AMI vary.
  for region in us-east-1 us-east-2 us-west-1 us-west-2; do
    jq -e --arg region "$region" --argjson observed "$fingerprints" --slurpfile ohio "$scratch/ohio.json" '
      . as $catalog | $ohio[0] as $original | $original.builds[0] as $source |
      ($source.custom_data.region == "us-east-2") and
      ($region != "us-east-2" or $source.artifact_id == .builds[0].artifact_id) and
      all($observed | to_entries[]; . as $field | $source.custom_data[$field.key] == $field.value) and
      . == ($original | .builds[0].artifact_id = $catalog.builds[0].artifact_id |
        .builds[0].custom_data |= (.region = $region | del(.publicBuild,.publisherAccountId)))
    ' "$catalog/$region.json" >/dev/null || { manifest_fail "guest archive or Ohio build differs from $region catalog"; return 1; }
  done
  bundle_sha=$(manifest_sha256 "$scratch/assets/$name")
  sed -e "s|@GUEST_BUNDLE_URL@|https://github.com/jflatten/ShiftBox/releases/download/$tag/$name|g" \
    -e "s/@GUEST_BUNDLE_SHA256@/$bundle_sha/g" -e "s/@SOURCE_COMMIT@/$commit/g" -e "s/@GUEST_RELEASE@/$tag/g" \
    -e "s/@GUEST_AGENT_SHA256@/$(jq -r .guestAgentSHA256 <<<"$fingerprints")/g" \
    -e "s/@GUEST_UPDATE_KEY_SHA256@/$(jq -r .guestUpdateKeySHA256 <<<"$fingerprints")/g" \
    -e "s/@TOOLCHAIN_RECIPE_SHA256@/$(jq -r .toolchainRecipeSHA256 <<<"$fingerprints")/g" \
    -e "s/@CODE_SERVER_RECIPE_SHA256@/$(jq -r .codeServerRecipeSHA256 <<<"$fingerprints")/g" \
    "$recipe/shiftbox-workspace.pkr.hcl.in" >"$scratch/assets/shiftbox-workspace.pkr.hcl"
}

if [[ "$operation" == prepare ]]; then
  "$here/bundle.sh" "$pins" "$catalog" "$guides" "$scratch/assets"
  if [[ $schema == 3 ]]; then stage_custom_recipe; fi
  asset_checksums "$scratch/assets" >"$scratch/checksums"
  jq --arg pins "$(manifest_sha256 "$pins")" '. + {pinsSha256: $pins}' \
    "$scratch/checksums" >"$scratch/assets/.candidate-stage.json"

  if [[ -L "$stage" || ( -e "$stage" && ! -d "$stage" ) ]]; then
    manifest_fail 'candidate stage must be an ordinary directory'
    exit 1
  fi
  mkdir -p -- "$stage"
  artifacts=(shiftbox-aws-cloudformation.yaml install.sh shiftbox-aws-support.tar.gz .candidate-stage.json)
  if [[ $schema == 3 ]]; then artifacts+=(shiftbox-workspace.pkr.hcl shiftbox-workspace-guest.tar.gz); fi
  for name in "${artifacts[@]}"; do
    check_destination "$scratch/assets/$name" "$stage/$name"
  done
  for name in "${artifacts[@]}"; do
    if [[ ! -e "$stage/$name" ]]; then
      mv -- "$scratch/assets/$name" "$stage/$name"
    fi
  done
  exit 0
fi

for path in "$stage" "$stage/.candidate-stage.json" "$stage/shiftbox-aws-cloudformation.yaml" "$stage/install.sh" "$stage/shiftbox-aws-support.tar.gz"; do
  [[ ! -L "$path" && -e "$path" ]] || { manifest_fail 'candidate stage is incomplete'; exit 1; }
done
cmp -s "$here/../cloudformation/aws/template.yaml" "$stage/shiftbox-aws-cloudformation.yaml" ||
  manifest_fail 'staged template differs from the checked-in CloudFormation template'
asset_checksums "$stage" >"$scratch/checksums"
jq -e --arg pin_hash "$(manifest_sha256 "$pins")" --slurpfile expected "$scratch/checksums" '
  .pinsSha256 == $pin_hash and del(.pinsSha256) == $expected[0]
' "$stage/.candidate-stage.json" >/dev/null || {
  manifest_fail 'candidate pins or staged artifact bytes changed'
  exit 1
}

# Object locations are supplied by the checked publisher workflow, never invented by packaging.
jq -e --slurpfile locations "$locations" --slurpfile checksums "$scratch/checksums" "$manifest_filter"'
  if ($locations | length == 1 and (.[0] | shape(supported_regions) and
    all(.[]; shape(["bucket", "key", "versionId"])) and ([.[].bucket] | unique | length) == 4)) then
    . + $checksums[0] | . as $release |
    .regions |= with_entries(.key as $region | .value.templateLocation =
      ($locations[0][$region] + {sha256: $release.template.sha256} |
        .url = location_url($region) | .quickCreateUrl = release_console_url($release; $region; .url)))
  else error("expected one minimal object location for each release region") end
' <"$pins" >"$scratch/distribution-manifest.json"

tag=$(jq -er '.candidateTag' <"$pins")
source_commit=$(jq -er '.sourceCommit' <"$pins")
publisher=$(jq -er '.publisherAccountId' <"$pins")
manifest_validate "$scratch/distribution-manifest.json" "$tag" "$source_commit" "$publisher"
manifest_verify_assets "$scratch/distribution-manifest.json" "$stage"
check_destination "$scratch/distribution-manifest.json" "$stage/distribution-manifest.json"
if [[ ! -e "$stage/distribution-manifest.json" ]]; then
  mv -- "$scratch/distribution-manifest.json" "$stage/distribution-manifest.json"
fi
