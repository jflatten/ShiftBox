#!/usr/bin/env bash
# Build a local checkout for iteration and push only to the private testing ECR repository.
set -euo pipefail
umask 077
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
root=$(cd -- "$here/../.." && pwd)
if [[ $# -lt 1 || $# -gt 2 || ! $1 =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)-rc\.[1-9][0-9]*$ ]]; then
  printf 'Usage on macOS: %s <existing guest compatibility version> [management HTTPS origin]\n' "$0" >&2
  exit 2
fi
windows_helpers=${SHIFTBOX_WINDOWS_HELPER_DIR:?Set SHIFTBOX_WINDOWS_HELPER_DIR to the verified Windows installer handoff directory}
revision=$(git -C "$root" rev-parse HEAD)
windows_revision=${SHIFTBOX_DEVELOPMENT_WINDOWS_REVISION:-$revision}
# The standalone Windows handoff always verifies against its actual producer.
SHIFTBOX_DEVELOPMENT_WINDOWS_REVISION= sh "$root/platform/container/verify-helper-assets.sh" "$windows_helpers" "$windows_revision" windows
account=888293065132
region=us-east-2
repository=shiftbox-development
registry="$account.dkr.ecr.$region.amazonaws.com"
export AWS_PAGER='' AWS_CLI_AUTO_PROMPT=off AWS_IGNORE_CONFIGURED_ENDPOINT_URLS=true
testing_aws() { aws --profile shiftbox-testing --region "$region" "$@"; }
[[ $(testing_aws sts get-caller-identity --query Account --output text) == "$account" ]] || exit 1
testing_aws ecr describe-repositories --registry-id "$account" --repository-names "$repository" --output json |
  jq -e --arg uri "$registry/$repository" '.repositories | length == 1 and
    (.[0].repositoryUri == $uri and .[0].imageTagMutability == "IMMUTABLE")' >/dev/null

context=$(docker context show)
endpoint=$(docker context inspect "$context" --format '{{.Endpoints.docker.Host}}')
buildx=$(docker info --format '{{json .ClientInfo.Plugins}}' |
  jq -er '.[] | select(.Name == "buildx") | .Path | select(startswith("/"))')
[[ -x $buildx ]]
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
go_binary="$root/.cache/toolchains/go/bin/go"
if [[ ! -x $go_binary ]]; then go_binary=go; fi
mkdir "$scratch/source" "$scratch/helper"
# Build the macOS package at this checkout's revision. Windows can retain its
# independently pinned producer for an explicitly mixed development deployment.
git -C "$root" archive "$revision" | tar -x -C "$scratch/source"
SHIFTBOX_HELPER_SOURCE_REVISION="$revision" GO="$go_binary" sh "$scratch/source/platform/helper/macos/package.sh" "${2:---portable}" "$scratch/macos" >&2
cp "$scratch/macos/macos-helper-release.json" "$scratch/macos/ShiftBox-Local-Helper.dmg" "$scratch/macos/ShiftBox-Local-Helper.pkg" "$windows_helpers/ShiftBox-Local-Helper-windows-x64.exe" \
  "$windows_helpers/ShiftBox-Local-Helper-windows-arm64.exe" "$scratch/helper/"
awk '1' "$windows_helpers/SHA256SUMS" > "$scratch/helper/SHA256SUMS"
(cd "$scratch/helper" && shasum -a 256 ShiftBox-Local-Helper.dmg ShiftBox-Local-Helper.pkg macos-helper-release.json >> SHA256SUMS)
printf '%s\n' "$revision" > "$scratch/helper/SOURCE_REVISION"
mixed_windows_revision=
if [[ $windows_revision != "$revision" ]]; then
  mixed_windows_revision=$windows_revision
  mkdir "$scratch/helper/windows-source"
  cp "$windows_helpers/SOURCE_REVISION" "$windows_helpers/SHA256SUMS" "$scratch/helper/windows-source/"
fi
mkdir "$scratch/cli-plugins"
ln -s -- "$buildx" "$scratch/cli-plugins/docker-buildx"
export DOCKER_CONFIG="$scratch" DOCKER_HOST="$endpoint"
unset DOCKER_CONTEXT BUILDX_BUILDER
docker buildx version >/dev/null
tag="dev-$(date -u +%Y%m%d%H%M%S)-${revision:0:12}"
testing_aws ecr get-login-password | docker login --username AWS --password-stdin "$registry" >&2
docker buildx build --platform linux/amd64 --build-arg "RELEASE_CANDIDATE=$1" --build-arg "CONTROLLER_BUILD_VERSION=$tag" \
  --build-arg "SHIFTBOX_DEVELOPMENT_WINDOWS_REVISION=$mixed_windows_revision" \
  --build-context "helper-assets=$scratch/helper" --build-arg "HELPER_SOURCE_REVISION=$revision" \
  --tag "$registry/$repository:$tag" --push --file "$root/platform/container/Dockerfile" "$root" >&2
digest=$(testing_aws ecr describe-images --registry-id "$account" --repository-name "$repository" \
  --image-ids "imageTag=$tag" --query 'imageDetails[0].imageDigest' --output text)
[[ $digest =~ ^sha256:[0-9a-f]{64}$ ]] || exit 1
printf '%s/%s@%s\n' "$registry" "$repository" "$digest"
