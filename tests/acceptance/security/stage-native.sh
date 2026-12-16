#!/bin/sh
# Copy only the private recipe inputs. The manifest hashes the complete overlay.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
src=$here/../../../platform
dest=$1/platform
mkdir "$dest"
mkdir -p "$dest/guest" "$dest/packer/aws"
cp "$src/guest/shiftbox-agent.service" "$src/guest/shiftbox-start-agent" "$dest/guest/"
cp "$src/packer/aws/shiftbox.pkr.hcl" "$src/packer/aws/seal-image.sh" "$src/packer/aws/apt-https.cloud-config.yaml" "$dest/packer/aws/"
cp "$src/packer/install-toolchain.sh" "$src/packer/extend-devcontainer-cli.cjs" "$src/packer/code-server.env" "$dest/packer/"
cat >> "$dest/packer/extend-devcontainer-cli.cjs" <<'JS'

// Private trial only. CLI 0.90.0 cannot express readonly via its --mount flag.
if (require.main === module) {
  const file = process.argv[2];
  const source = readFileSync(file, "utf8");
  const anchor = 'B=n?e.cliVariant==="wslc"?Np(n):["--mount",n]:[]';
  if (source.split(anchor).length !== 2) throw Error("unexpected workspace mount");
  writeFileSync(file, source.replace(anchor,
    'B=["--mount","type=bind,src=/run/shiftbox-trial,dst=/run/shiftbox-trial,readonly",...(' +
    anchor.slice(2) + ')]'));
}
JS
{
    echo 'install -d -m 0755 /usr/local/lib/shiftbox/trial'
    for name in native.py handoff.py; do
        echo "cat > /usr/local/lib/shiftbox/trial/$name <<'TRIAL_PY'"
        cat "$here/$name"
        echo TRIAL_PY
    done
    cat <<'INSTALL'
cat > /usr/local/lib/shiftbox/trial/start <<'START'
#!/bin/sh
set -eu
cd /run/shiftbox-probes
export TMPDIR=$PWD HOME=$PWD SHIFTBOX_TRIAL=$PWD/security-trial
export SHIFTBOX_FALCO=/usr/local/lib/shiftbox/security/falco
export SHIFTBOX_PLUGIN=/usr/local/lib/shiftbox/security/libcoding_agent.so
mkdir -p security-trial/.aws security-trial/etc security-trial/.github/workflows
echo fixture-credential-canary > security-trial/.aws/credentials
echo fixture-setting-before > security-trial/etc/security.conf
echo '# fixture-before' > security-trial/.github/workflows/demo.yml
echo fixture-before > security-trial/ordinary.txt
install -m 0444 /usr/local/lib/shiftbox/trial/native.py /run/shiftbox-trial/native.py
exec /usr/bin/python3 -B /usr/local/lib/shiftbox/trial/native.py serve
START
cat > /etc/systemd/system/shiftbox-trial.service <<'UNIT'
[Unit]
Description=ShiftBox disposable paired sensor trial
Before=shiftbox-agent.service

[Service]
Type=exec
UMask=0077
LimitCORE=0
ExecStartPre=/usr/bin/install -d -m 0755 /run/shiftbox-trial
ExecStart=/bin/sh /usr/local/lib/shiftbox/trial/start
RuntimeDirectory=shiftbox-probes
RuntimeDirectoryMode=0700
PrivateNetwork=yes
StandardOutput=null
StandardError=null

[Install]
WantedBy=multi-user.target
UNIT
systemctl enable shiftbox-trial.service
INSTALL
} >> "$dest/packer/install-toolchain.sh"
