#!/usr/bin/env bash
# Exercise the hosted Packer handoff with no AWS or GitHub calls.
set -euo pipefail
umask 077
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
fixture=$(mktemp -d)
trap 'rm -rf -- "$fixture"' EXIT
mkdir -p "$fixture/platform/packer/aws" "$fixture/platform/release" "$fixture/job"
cp "$here"/{hosted-build.sh,workflow-log.jq} "$fixture/platform/packer/aws/"
export RUNNER_TEMP="$fixture/job" FIXTURE_DIR="$fixture"
ssh-keygen -q -t ed25519 -N '' -f "$fixture/build-key"
export SHIFTBOX_RELEASE_BUILD_SSH_KEY
SHIFTBOX_RELEASE_BUILD_SSH_KEY=$(cat "$fixture/build-key")
digest=$(awk '{print $2}' "$fixture/build-key.pub" | tr -d '\n' | shasum -a 256)
export SHIFTBOX_RELEASE_GUEST_SIGNING_PUBLIC_KEY
SHIFTBOX_RELEASE_GUEST_SIGNING_PUBLIC_KEY=$(head -c 32 /dev/zero | openssl base64 -A)
deadline=$(python3 -c 'from datetime import datetime,timedelta,timezone; print((datetime.now(timezone.utc)+timedelta(minutes=100)).strftime("%Y-%m-%dT%H:%M:%SZ"))')
export SHIFTBOX_RELEASE_BUILD_NETWORK
SHIFTBOX_RELEASE_BUILD_NETWORK=$(jq -cn --arg deadline "$deadline" --arg digest "${digest%% *}" '
  {account:"111122223333",region:"us-east-2",candidate_tag:"v1.0.0-rc.1",attempt_id:"fixture",
   vpc_id:"vpc-00000000000000001",private_subnet_id:"subnet-00000000000000002",private_subnet_cidr:"10.42.0.64/26",
   builder_group_id:"sg-00000000000000003",endpoint_id:"eice-00000000000000004",source_ami:"ami-00000000000000005",
   packer_key_pair:"shiftbox-publisher-fixture-packer",packer_public_key_sha256:$digest,deadline:$deadline}')
approved_network=$SHIFTBOX_RELEASE_BUILD_NETWORK

cat > "$fixture/platform/packer/aws/eice-socks.py" <<'PY'
import os
import pathlib
import sys
import time

assert "SHIFTBOX_RELEASE_BUILD_SSH_KEY" not in os.environ
assert sys.argv[sys.argv.index("--attempt-id") + 1] == os.environ.get("REHEARSAL_ATTEMPT", "fixture")
assert sys.argv[sys.argv.index("--subnet-cidr") + 1] == "10.42.0.64/26"
port_file = pathlib.Path(sys.argv[sys.argv.index("--port-file") + 1])
assert port_file.parent.stat().st_mode & 0o777 == 0o700
port_file.write_text("4125\n")
time.sleep(120)
PY
cat > "$fixture/platform/packer/aws/build-image.sh" <<'PACKER'
#!/usr/bin/env bash
set -euo pipefail
test "$PUBLIC_AMI_BUILD" = 1
test "$RELEASE_CANDIDATE" = "$1"
test -z "${SHIFTBOX_RELEASE_BUILD_SSH_KEY+x}"
test "$(wc -c < "$2" | tr -d ' ')" = 32
jq -e '
  .publisher_attempt==(env.REHEARSAL_ATTEMPT // "fixture") and .environment=="release-v1.0.0-rc.1" and .build_ssh_proxy_host=="127.0.0.1" and
  .build_ssh_proxy_port==4125 and .build_subnet_id=="subnet-00000000000000002"
' "$3" >/dev/null
test -s "$(jq -er .build_private_key_file "$3")"
touch "$FIXTURE_DIR/packer-called"
printf '%s\n' 'ShiftBox Packer checkpoint: publisher-preflight'
printf '%s\n' 'ShiftBox Packer checkpoint: guest-binary' >&2
if [[ "${FIXTURE_PACKER_FAIL:-}" == toolchain ]]; then
    printf '%s\n' 'ShiftBox Packer checkpoint: packer-build' \
        '    amazon-ebs.shiftbox: ShiftBox Packer checkpoint: guest-bootstrap' \
        '==> amazon-ebs.shiftbox: ShiftBox Packer checkpoint: guest-toolchain' \
        '==> amazon-ebs.shiftbox: ShiftBox Packer checkpoint: unexpected-secret-marker' \
        'Do not copy this diagnostic including fixture-sensitive-value'
    printf '%s\n' 'An error occurred (UnauthorizedOperation) when calling the RunInstances operation: fixture-sensitive-value' >&2
    cat "$(jq -er .build_private_key_file "$3")"
    exit 1
fi
if [[ "${FIXTURE_PACKER_FAIL:-}" != missing-bundle ]]; then
    printf 'fixture archive' > "$FIXTURE_DIR/shiftbox-workspace-guest.tar.gz"
fi
printf '{"builds":[{}]}\n' > "$FIXTURE_DIR/manifest.json"
printf 'AMI provenance manifest: %s\n' "$FIXTURE_DIR/manifest.json"
PACKER
cat > "$fixture/platform/release/amis.sh" <<'AMI'
#!/usr/bin/env bash
set -euo pipefail
test "$1" = packer-handoff
test "$5" = "$FIXTURE_DIR/manifest.json"
printf '{"sanitized":true}\n'
AMI
chmod 700 "$fixture/platform/packer/aws/build-image.sh" "$fixture/platform/release/amis.sh"
git -C "$fixture" init -q
git -C "$fixture" -c user.name=Fixture -c user.email=fixture@example.test -c commit.gpgsign=false \
    commit --allow-empty -qm fixture
sha=$(git -C "$fixture" rev-parse HEAD)
hosted_build() {
    bash "$fixture/platform/packer/aws/hosted-build.sh" v1.0.0-rc.1 "${1:-$sha}" \
        111122223333 "$RUNNER_TEMP/handoff.json"
}

# A stale checkout must fail before Packer can create an image for a different RC commit.
if hosted_build 0123456789abcdef0123456789abcdef01234567 >"$fixture/error" 2>&1; then
    echo 'Hosted build accepted a checkout different from the approved commit.' >&2
    exit 1
fi
test ! -e "$fixture/packer-called"

# Invalid network identity, CIDRs, deadlines, and key pins fail before creating a build.
for edit in '.account="000000000000"' '.deadline="2020-01-01T00:00:00Z"' \
    '.private_subnet_cidr="10.42.0.0/24"' '.packer_key_pair="unrelated"' \
    '.packer_public_key_sha256=("0"*64)' '.extra="unexpected"'; do
    SHIFTBOX_RELEASE_BUILD_NETWORK=$(jq -c "$edit" <<< "$approved_network")
    if hosted_build >"$fixture/error" 2>&1; then
        echo "Hosted fixture accepted invalid network data: $edit" >&2
        exit 1
    fi
    test ! -e "$fixture/packer-called"
    test -z "$(ls -A "$RUNNER_TEMP")"
    if grep -Fq 'BEGIN OPENSSH PRIVATE KEY' "$fixture/error"; then
        echo 'Private build key reached the fixture log.' >&2
        exit 1
    fi
done

# An approved nonproduction account and Terraform-shaped CIDR round-trip to the bridge.
# The build emits only sanitized metadata and removes the secrets and bridge.
SHIFTBOX_RELEASE_BUILD_NETWORK=$approved_network
# A missing archive must stop before any sanitized RC handoff is exposed.
if FIXTURE_PACKER_FAIL=missing-bundle hosted_build >"$fixture/error" 2>&1; then
    echo 'Hosted build accepted a missing guest bundle.' >&2
    exit 1
fi
test -z "$(ls -A "$RUNNER_TEMP")"
hosted_build >"$fixture/success" 2>&1
grep -Fxq 'ShiftBox Packer checkpoint: publisher-preflight' "$fixture/success"
grep -Fxq 'ShiftBox Packer checkpoint: guest-binary' "$fixture/success"
if grep -Fq 'AMI provenance manifest:' "$fixture/success"; then exit 1; fi
jq -e '.sanitized == true' "$RUNNER_TEMP/handoff.json" >/dev/null
test -f "$fixture/packer-called"
cmp "$FIXTURE_DIR/shiftbox-workspace-guest.tar.gz" "$RUNNER_TEMP/shiftbox-workspace-guest.tar.gz"
test "$(ls -A "$RUNNER_TEMP" | wc -l)" -eq 2

# Packer 1.14 prefixes guest stdout with an arrow. Use the last recognized stage
# while discarding the raw diagnostic and the build key.
if FIXTURE_PACKER_FAIL=toolchain hosted_build >"$fixture/error" 2>&1; then exit 1; fi
grep -Fxq 'Hosted Packer build: Packer failed at guest-toolchain. Check the scoped AWS attempt and reconcile any private artifacts before retrying.' "$fixture/error"
grep -Fxq 'ShiftBox Packer checkpoint: guest-toolchain' "$fixture/error"
grep -Fxq 'Packer AWS diagnostic: RunInstances UnauthorizedOperation' "$fixture/error"
if grep -Eq 'fixture-sensitive-value|BEGIN OPENSSH PRIVATE KEY|unexpected-secret-marker' "$fixture/error"; then exit 1; fi
cmp "$FIXTURE_DIR/shiftbox-workspace-guest.tar.gz" "$RUNNER_TEMP/shiftbox-workspace-guest.tar.gz"
test "$(ls -A "$RUNNER_TEMP" | wc -l)" -eq 2

# The normal release rejects a rehearsal network and the rehearsal produces only a private result receipt.
export REHEARSAL_ATTEMPT=rehearsal-fixture
SHIFTBOX_RELEASE_BUILD_NETWORK=$(jq -c --arg attempt "$REHEARSAL_ATTEMPT" '
    .attempt_id = $attempt | .packer_key_pair = ("shiftbox-publisher-" + $attempt + "-packer")
' <<< "$approved_network")
rm "$fixture/packer-called"
if hosted_build >"$fixture/error" 2>&1; then exit 1; fi
grep -Fq 'the release cannot consume a rehearsal attempt' "$fixture/error"
test ! -e "$fixture/packer-called"
bash "$fixture/platform/packer/aws/hosted-build.sh" v1.0.0-rc.1 "$sha" 111122223333 \
    "$RUNNER_TEMP/rehearsal.json" --rehearsal
jq -e '. == {result:"private-rehearsal-built",count:1}' "$RUNNER_TEMP/rehearsal.json" >/dev/null
test -f "$fixture/packer-called"
printf 'Hosted Packer input and handoff fixtures passed.\n'
