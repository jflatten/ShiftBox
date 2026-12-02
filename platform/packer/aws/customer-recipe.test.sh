#!/usr/bin/env bash
# Verify the standalone customer download without creating a builder or resolving an AWS image.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
cd "$scratch"
template=shiftbox-workspace.pkr.hcl
cp "$here/$template.in" "$template"
export PKR_VAR_region=us-east-2 PKR_VAR_cluster_name=customer-test PKR_VAR_release_id=build-1
export PKR_VAR_build_subnet_id=subnet-0123456789abcdef0 PKR_VAR_build_security_group_id=sg-0123456789abcdef0
unset PKR_VAR_source_ami PKR_VAR_build_private_key_file PKR_VAR_build_key_pair
packer=${PACKER:-packer}
"$packer" fmt -check "$template"
"$packer" init "$template"
validate() { "$packer" validate -evaluate-datasources=false "$@" "$template"; }
# Both latest eligible and pinned Canonical builds validate on the pinned plugin.
validate
ssh-keygen -q -t ed25519 -N '' -f "$scratch/key"
validate -var source_ami=ami-0123456789abcdef0 -var build_private_key_file="$scratch/key" -var build_key_pair=supplied
# Partial credentials and malformed pins must be rejected before AWS calls.
for setting in source_ami=not-an-ami build_private_key_file="$scratch/key" build_key_pair=supplied; do
    if validate -var "$setting" >error 2>&1; then
        echo "Accepted invalid customer setting $setting" >&2
        exit 1
    fi
done
# A syntactically valid foreign AMI cannot override the required owner and eligibility filters.
python3 - "$template" <<'PY'
from pathlib import Path
import re
import sys

hcl = Path(sys.argv[1]).read_text()
assert re.search(r'data "amazon-ami" "ubuntu"', hcl)
for value in ("099720109477", "ubuntu-minimal/images/hvm-ssd-gp3/ubuntu-noble-24.04-amd64-minimal-*",
              "x86_64", "/dev/sda1", "available", "hvm", "ebs"):
    assert '"' + value + '"' in hcl
for name, value in {"required_version": '"= 1.14.2"', "version": '"= 1.8.4"',
                    "source_ami": "data.amazon-ami.ubuntu.id", "ssh_interface": '"private_ip"',
                    "associate_public_ip_address": "false", "ssh_disable_agent_forwarding": "true",
                    "http_tokens": '"required"', "volume_type": '"gp3"', "volume_size": "32",
                    "encrypted": "true", "imds_support": '"v2.0"'}.items():
    assert re.search(r"^\s*" + name + r"\s*=\s*" + re.escape(value) + r"\s*$", hcl, re.M), name
assert hcl.count("= var.region") >= 2 and hcl.count("= var.aws_profile") == 2
assert '"image-id" = var.source_ami' in hcl
PY
# The standalone template must order local verification, generated upload, installation, sealing, and capture.
for stage in 'provisioner "shell-local"' 'generated' 'sudo systemctl enable shiftbox-agent.service' 'shiftbox-seal-aws-image private' 'post-processor "manifest"'; do
    grep -F "$stage" "$template" >/dev/null || { echo "Missing customer build stage: $stage" >&2; exit 1; }
done

# Invalid profiles and missing SSH keys must fail before starting a local provisioner.
if AWS_CONFIG_FILE="$scratch/no-config" AWS_SHARED_CREDENTIALS_FILE="$scratch/no-credentials" AWS_EC2_METADATA_DISABLED=true \
    "$packer" validate -evaluate-datasources=true -var aws_profile=shiftbox-nonexistent-fixture "$template" >error 2>&1; then exit 1; fi
grep -Ei 'profile|credential' error >/dev/null
if validate -var build_key_pair=supplied -var build_private_key_file="$scratch/missing-key" >error 2>&1; then exit 1; fi
test ! -e build-build-1

# Exercise Packer's generated-file and manifest plugins locally. The null source replaces
# EC2. A fixture copies the verified upload to a disposable guest and stubs privileged commands.
mkdir -p bin guest/tmp guest/usr/local/bin guest/etc/systemd/system payload
printf 'official guest bytes' >payload/shiftbox-agent
printf '0123456789abcdef0123456789abcdef' >payload/guest-update.pub
for file in shiftbox-agent.service shiftbox-start-agent extend-devcontainer-cli.cjs code-server.env; do
    echo "fixture $file" >"payload/$file"
done
printf '#!/bin/sh\ntest "$1" = amd64\n' >payload/install-toolchain.sh
printf '#!/bin/sh\necho Running-private-fixture-seal\ntest "$1" = private && test "$FIXTURE_CASE" != seal-failure\n' >payload/seal-image.sh
tar -czf fixture.tar.gz -C payload .
export FIXTURE_ROOT=$scratch FIXTURE_CASE=valid PATH="$scratch/bin:$PATH"
cat >bin/curl <<'CURL'
#!/bin/sh
set -eu
case "$FIXTURE_CASE" in missing) exit 22 ;; corrupt) printf corrupt >guest.partial ;; *) cp "$FIXTURE_ROOT/fixture.tar.gz" guest.partial ;; esac
if [ "$FIXTURE_CASE" = manifest-failure ]; then mkdir manifest.pending.json; fi
CURL
cat >bin/sudo <<'SUDO'
#!/bin/sh
set -eu
case "$1" in
    apt-get|systemctl) exit 0 ;;
    /bin/sh|ln) exec "$@" ;;
    install)
        # BSD install has no -D. Create the test destination's parent for both platforms.
        shift
        if [ "$1" = -D ]; then shift; fi
        for dest; do :; done
        mkdir -p "$(dirname "$dest")"
        exec install "$@" ;;
    *) exit 99 ;;
esac
SUDO
printf '#!/bin/sh\ntest "$*" = "status --wait"\n' >bin/cloud-init
chmod +x bin/*
python3 - "$template" <<'PY'
import hashlib
from pathlib import Path
import re
import sys

root = Path.cwd()
hcl = Path(sys.argv[1]).read_text()
assert hcl.count('provisioner "file"') == 1
hcl = re.sub(r'data "amazon-ami" "ubuntu" \{.*?\n\}\n\nsource "amazon-ebs" "workspace" \{.*?\n\}',
             'source "null" "workspace" {\n  communicator = "none"\n}', hcl, flags=re.S)
hcl = hcl.replace('source.amazon-ebs.workspace', 'source.null.workspace')
hcl = hcl.replace('data.amazon-ami.ubuntu.id', '"ami-0123456789abcdef0"')
hcl = hcl.replace('@GUEST_BUNDLE_SHA256@', hashlib.sha256(Path('fixture.tar.gz').read_bytes()).hexdigest())
hcl = hcl.replace('@GUEST_BUNDLE_URL@', 'https://fixture.invalid/guest.tar.gz')
hcl = hcl.replace('@SOURCE_COMMIT@', '0123456789abcdef0123456789abcdef01234567')
hcl = hcl.replace('@GUEST_RELEASE@', 'v1.4.2-rc.1')
for field in ('GUEST_AGENT_SHA256', 'GUEST_UPDATE_KEY_SHA256', 'TOOLCHAIN_RECIPE_SHA256', 'CODE_SERVER_RECIPE_SHA256'):
    hcl = hcl.replace(f'@{field}@', hashlib.sha256(field.encode()).hexdigest())
Path("transfer.pkr.hcl").write_text(hcl)

# Replace only the transport and the privileged host in the full local build exercise.
hcl = re.sub(r'provisioner "file" \{.*?\n  \}', '''provisioner "shell-local" {
    inline = ["cp '${local.output_dir}/guest.tar.gz' /tmp/shiftbox-workspace-guest.tar.gz"]
  }''', hcl, flags=re.S)
hcl = hcl.replace('provisioner "shell"', 'provisioner "shell-local"')
for prefix in ('/usr/local/', '/etc/systemd/', '/tmp/shiftbox-'):
    hcl = hcl.replace(prefix, str(root / "guest") + prefix)
Path("local.pkr.hcl").write_text(hcl)
PY

run_fixture() {
    FIXTURE_CASE=$1 PKR_VAR_release_id=$1 "$packer" build -color=false "${2:-local.pkr.hcl}" >"$1.log" 2>&1
}
# The actual generated upload is reached with verified bytes on the pinned toolchain.
# A null builder's disabled communicator deliberately rejects the transfer at this boundary.
if run_fixture transfer transfer.pkr.hcl; then exit 1; fi
grep -F 'Upload is not implemented' transfer.log >/dev/null
cmp fixture.tar.gz build-transfer/guest.tar.gz

# Download outages, substitution and a failing private seal cannot yield success output.
for scenario in missing corrupt seal-failure; do
    if run_fixture "$scenario"; then exit 1; fi
    test ! -e "build-$scenario/manifest.json"
    if grep -F 'AMI provenance manifest:' "$scenario.log"; then exit 1; fi
done
grep -F 'Guest archive checksum mismatch' corrupt.log >/dev/null
grep -F Running-private-fixture-seal seal-failure.log >/dev/null
rm guest/usr/local/bin/shiftbox

# A completed build produces a fresh Packer manifest with exactly one matching run and all provenance fields.
run_fixture valid || { cat valid.log >&2; exit 1; }
jq -e '
  (.builds | length) == 1 and (.last_run_uuid | test("^[0-9a-f-]{36}$")) and .last_run_uuid == .builds[0].packer_run_uuid and
  (.builds[0].custom_data |
    .releaseId == "valid" and .sourceAmiId == "ami-0123456789abcdef0" and .region == "us-east-2" and
    (keys == (["provider","region","sourceRegion","architecture","platformVersion","protocolVersion","minimumRootDiskGiB",
    "releaseId","sourceAmiId","sourceAmiOwnerId","sourceRevision","guestAgentRelease","guestAgentSHA256",
    "guestUpdateKeySHA256","toolchainRecipeSHA256","codeServerRecipeSHA256"] | sort)))' build-valid/manifest.json >/dev/null
# The admin request fixture comes from the pinned Packer manifest plugin. A null builder
# supplies the local artifact, so only its builder and artifact identity need replacement.
if [[ -n ${CUSTOMER_RECIPE_TEST_MANIFEST:-} ]]; then
    jq '.builds[0] |= (.builder_type = "amazon-ebs" | .artifact_id = "us-east-2:ami-0123456789abcdef1")' \
        build-valid/manifest.json >"$CUSTOMER_RECIPE_TEST_MANIFEST"
fi
jq -se '.[0].builds[0].custom_data == .[1].builds[0].custom_data' \
    build-valid/manifest.json "$here/testdata/customer-manifest.json" >/dev/null
cp build-valid/manifest.json previous.json
# Duplicate IDs preserve the earlier successful build and never report its manifest as a new success.
if run_fixture valid; then exit 1; fi
cmp previous.json build-valid/manifest.json
grep -F 'Cannot reserve build-valid' valid.log >/dev/null
if grep -F 'AMI provenance manifest:' valid.log; then exit 1; fi

# A post-capture disk error reports the tagged AMI and snapshot lookup before manifest writing.
rm guest/usr/local/bin/shiftbox
if run_fixture manifest-failure; then exit 1; fi
grep -F 'shiftbox-cluster-name=customer-test and shiftbox-build-id=manifest-failure' manifest-failure.log >/dev/null
test ! -f build-manifest-failure/manifest.json
if grep -F 'AMI provenance manifest:' manifest-failure.log; then exit 1; fi

# The baseline already built without a customize.sh file. Enable the published example verbatim
# in the local test harness and prove the guest is installed before the script runs.
test ! -e customize.sh
python3 - <<'PY'
from pathlib import Path
import re

recipe = Path("local.pkr.hcl").read_text()
example = re.search(r'(?m)^  # provisioner "shell-local" \{\n  #   script = "customize.sh"\n  # \}$', recipe)
assert example, "Missing commented customize.sh example"
recipe = recipe[:example.start()] + example.group().replace("  # ", "  ") + recipe[example.end():]
Path("custom.pkr.hcl").write_text(recipe)
PY
cat >customize.sh <<'CUSTOM'
#!/bin/sh
set -eu
test -x "$FIXTURE_ROOT/guest/usr/local/bin/shiftbox-agent"
echo "Customizing the installed guest"
test "$FIXTURE_CASE" != custom-failure
CUSTOM
chmod +x customize.sh
for scenario in custom custom-failure; do
    rm -f guest/usr/local/bin/shiftbox
    if [ "$scenario" = custom ]; then
        run_fixture "$scenario" custom.pkr.hcl
        test -f build-custom/manifest.json
        awk '/Customizing the installed guest/{customized=1} /Running-private-fixture-seal/{if(customized) sealed=1} END{exit !sealed}' custom.log
    else
        if run_fixture "$scenario" custom.pkr.hcl; then exit 1; fi
        grep -F 'Customizing the installed guest' custom-failure.log >/dev/null
        if grep -F Running-private-fixture-seal custom-failure.log; then exit 1; fi
        test ! -f build-custom-failure/manifest.json
    fi
done
