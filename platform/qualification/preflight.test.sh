#!/usr/bin/env bash
set -euo pipefail

here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
export GITHUB_REPOSITORY=jflatten/ShiftBox GITHUB_REF=refs/heads/main GITHUB_EVENT_NAME=workflow_dispatch
export GITHUB_ACTOR=jflatten GITHUB_TRIGGERING_ACTOR=jflatten
export GITHUB_RUN_ID=11122233344 GITHUB_RUN_ATTEMPT=3
export SHIFTBOX_QUALIFICATION_ACCOUNT_ID=111111111111 SHIFTBOX_RELEASE_PUBLISHER_ACCOUNT_ID=222222222222
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT

cat >"$scratch/aws" <<'AWS'
#!/usr/bin/env bash
set -eu
case "$*" in
  '--region us-east-2 sts get-caller-identity --query Account --output text')
    printf '%s\n' "${FIXTURE_ACCOUNT:-111111111111}" ;;
  *'service-quotas get-service-quota '*)
    printf '%s\n' "${FIXTURE_QUOTA:-5}" ;;
  *'ec2 describe-instances '*)
    if [[ $* == '--region us-east-2 '* ]]; then printf '%s\n' "${FIXTURE_OHIO_TYPES:-[]}";
    else printf '[]\n'; fi ;;
  *'ec2 describe-instance-types '*)
    known='{"InstanceTypes":[{"InstanceType":"t4g.large","VCpuInfo":{"DefaultVCpus":2}}]}'
    printf '%s\n' "${FIXTURE_INSTANCE_TYPES:-$known}" ;;
  *) exit 2 ;;
esac
AWS
chmod +x "$scratch/aws"
export PATH="$scratch:$PATH"

reject() {
  if "$@" >"$scratch/rejected" 2>&1; then
    printf 'Expected rejection for %s\n' "$*" >&2
    exit 1
  fi
}

# Only the maintainer dispatching from reviewed main may start qualification.
test "$(bash "$here/preflight.sh" guard qualify)" = sbq-11122233344-3
GITHUB_ACTOR=another reject bash "$here/preflight.sh" guard qualify
GITHUB_TRIGGERING_ACTOR=another reject bash "$here/preflight.sh" guard qualify
GITHUB_EVENT_NAME=pull_request reject bash "$here/preflight.sh" guard qualify
GITHUB_EVENT_NAME=schedule reject bash "$here/preflight.sh" guard qualify
GITHUB_REF=refs/heads/feature/mvp reject bash "$here/preflight.sh" guard qualify
GITHUB_REPOSITORY=example/other reject bash "$here/preflight.sh" guard qualify
GITHUB_RUN_ID=0 reject bash "$here/preflight.sh" guard qualify

# The independent job allows the scheduled sweep and only maintainer manual cleanup.
test "$(GITHUB_EVENT_NAME=schedule GITHUB_ACTOR=cron GITHUB_TRIGGERING_ACTOR=cron bash "$here/preflight.sh" guard cleanup)" = sbq-11122233344-3
GITHUB_EVENT_NAME=push reject bash "$here/preflight.sh" guard cleanup
GITHUB_TRIGGERING_ACTOR=another reject bash "$here/preflight.sh" guard cleanup

# The account fence checks STS and rejects shared, publisher and malformed targets.
bash "$here/preflight.sh" account
FIXTURE_ACCOUNT=333333333333 reject bash "$here/preflight.sh" account
SHIFTBOX_QUALIFICATION_ACCOUNT_ID=524941137496 FIXTURE_ACCOUNT=524941137496 reject bash "$here/preflight.sh" account
SHIFTBOX_QUALIFICATION_ACCOUNT_ID=222222222222 FIXTURE_ACCOUNT=222222222222 reject bash "$here/preflight.sh" account
SHIFTBOX_RELEASE_PUBLISHER_ACCOUNT_ID=missing reject bash "$here/preflight.sh" account

# Staffed Ohio needs four additional vCPUs after removing the disposable router.
bash "$here/preflight.sh" capacity automated
FIXTURE_QUOTA=4 bash "$here/preflight.sh" capacity staffed
FIXTURE_QUOTA=3 reject bash "$here/preflight.sh" capacity staffed
# The external router can coexist with a run if Ohio has enough remaining quota.
FIXTURE_OHIO_TYPES='["t4g.large"]' FIXTURE_QUOTA=6 bash "$here/preflight.sh" capacity staffed
FIXTURE_OHIO_TYPES='["t4g.large"]' FIXTURE_QUOTA=5 reject bash "$here/preflight.sh" capacity staffed
grep -q 'after accounting for existing EC2 instances' "$scratch/rejected"
# Count both instances of the same type and refuse unverifiable inventory.
FIXTURE_OHIO_TYPES='["t4g.large","t4g.large"]' FIXTURE_QUOTA=7 reject bash "$here/preflight.sh" capacity staffed
FIXTURE_OHIO_TYPES='["t4g.large"]' FIXTURE_INSTANCE_TYPES='{"InstanceTypes":[]}' reject bash "$here/preflight.sh" capacity automated
FIXTURE_OHIO_TYPES='null' reject bash "$here/preflight.sh" capacity automated
FIXTURE_QUOTA=null reject bash "$here/preflight.sh" capacity automated

# Stable tags and user-controlled paths fail before any remote release access.
for tag in v1.0.0 'v01.0.0-rc.1' 'v1.0.0-rc.0' '../v1.0.0-rc.1'; do
  reject bash "$here/preflight.sh" fetch "$tag" "$scratch/assets"
  grep -q 'explicit canonical RC' "$scratch/rejected"
done

# Preflight downloads the precise public inventory for both legacy versions and v3
# before delegating byte, GitHub ID/digest, S3 and OCI verification to the release tools.
mkdir -p "$scratch/platform/qualification" "$scratch/platform/release"
cp "$here/preflight.sh" "$scratch/platform/qualification/"
cp "$here/../release/manifest.sh" "$scratch/platform/release/manifest-source.sh"
cat >"$scratch/platform/release/manifest.sh" <<'MOCK'
#!/usr/bin/env bash
source "$(dirname "${BASH_SOURCE[0]}")/manifest-source.sh"
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then [[ $1 == verify-controller ]]; fi
MOCK
cat >"$scratch/platform/release/publish.sh" <<'MOCK'
#!/usr/bin/env bash
set -eu
[[ $1 == verify-draft ]]
for name in $(jq -r '.assets[].name' "$5"); do [[ -s $4/$name ]] || exit 1; done
[[ $(find "$4" -type f | wc -l) -eq $(jq '.assets | length' "$5") ]]
printf 'published\n'
MOCK
cat >"$scratch/platform/release/templates.sh" <<'MOCK'
#!/usr/bin/env bash
[[ $1 == verify ]]
MOCK
cat >"$scratch/gh" <<'MOCK'
#!/usr/bin/env bash
set -eu
tag=v1.0.0-rc.1
commit=0123456789abcdef0123456789abcdef01234567
case "$*" in
  api*releases/tags/*)
    jq -n --arg tag "$tag" --arg sha "$commit" --argjson names "$FIXTURE_NAMES" '
      {tag_name:$tag,target_commitish:$sha,draft:false,prerelease:true,immutable:true,published_at:"2026-12-01",
       assets:($names | map({name:.}))}' ;;
  api*git/ref/tags/*)
    jq -n --arg tag "$tag" --arg sha "$commit" '{ref:("refs/tags/"+$tag),object:{type:"commit",sha:$sha}}' ;;
  api*contents/platform/cloudformation/aws/template.yaml*) printf 'template\n' ;;
  'release download '*)
    while (( $# )); do
      case "$1" in
        --dir) out=$2; shift 2 ;;
        --pattern) name=$2; shift 2
          case "$name" in
            distribution-manifest.json) jq -n --argjson v "$FIXTURE_SCHEMA" '{schemaVersion:$v,controller:{repository:"example",digest:"fixture"}}' >"$out/$name" ;;
            shiftbox-aws-cloudformation.yaml) printf '%s\n' "${FIXTURE_TEMPLATE:-template}" >"$out/$name" ;;
            *) printf '%s\n' "$name" >"$out/$name" ;;
          esac ;;
        *) shift ;;
      esac
    done ;;
  *) exit 1 ;;
esac
MOCK
chmod +x "$scratch/gh"
# shellcheck source=platform/release/manifest.sh
source "$here/../release/manifest.sh"
export FIXTURE_NAMES FIXTURE_SCHEMA
for version in 1 2 3; do
  FIXTURE_SCHEMA=$version
  FIXTURE_NAMES=$(jq -nc --argjson v "$version" "$manifest_filter"' asset_names($v)')
  bash "$scratch/platform/qualification/preflight.sh" fetch v1.0.0-rc.1 "$scratch/assets-v$version"
done
# A six-file release must use the template at the exact source commit just as v2 does.
FIXTURE_TEMPLATE=changed reject bash "$scratch/platform/qualification/preflight.sh" fetch v1.0.0-rc.1 "$scratch/bad-template"
grep -q 'differs from the single YAML' "$scratch/rejected"
# Decline unrecognized filenames and a mismatched four-file listing on a v3 manifest.
FIXTURE_NAMES='["distribution-manifest.json","unexpected"]' reject bash "$scratch/platform/qualification/preflight.sh" fetch v1.0.0-rc.1 "$scratch/bad-assets"
FIXTURE_NAMES=$(jq -nc "$manifest_filter"' asset_names(1)') reject bash "$scratch/platform/qualification/preflight.sh" fetch v1.0.0-rc.1 "$scratch/bad-schema"
