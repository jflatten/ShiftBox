package release_test

import (
	"crypto/ed25519"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestPackerGuestUpdateKey checks that the image carries only the supplied
// publisher public key in a root-owned location and discards the upload.
func TestPackerGuestUpdateKey(t *testing.T) {
	root := filepath.Join("..", "..", "platform", "packer")
	for name, markers := range map[string][]string{
		"build-image.sh":   {"guest-update-public-key", "wc -c", "guest_update_public_key=$build_dir/guest-update.pub"},
		"shiftbox.pkr.hcl": {"source      = var.guest_update_public_key", "install -D -o root -g root -m 0644 /tmp/shiftbox-guest-update.pub /usr/local/share/shiftbox/guest-update.pub"},
		"seal-image.sh":    {"/tmp/shiftbox-guest-update.pub"},
	} {
		raw, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, marker := range markers {
			if !strings.Contains(string(raw), marker) {
				t.Errorf("%s missing public-key provisioning marker %q", name, marker)
			}
		}
	}
	key := filepath.Join(t.TempDir(), "truncated-key.pub")
	if err := os.WriteFile(key, []byte("truncated"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(t.Context(), "/bin/sh", filepath.Join(root, "build-image.sh"), "fixture", key).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "32 raw bytes") {
		t.Errorf("build with a truncated public key = %v/%q, want validation before the VM build", err, out)
	}
}

// TestPackerBuildPlan checks the pinned UTM cloud recipe with the real plugin
// and ensures its build seed uses a temporary SSH key.
func TestPackerBuildPlan(t *testing.T) {
	recipe := filepath.Join("..", "..", "platform", "packer", "shiftbox.pkr.hcl")
	raw, err := os.ReadFile(recipe)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"utm-cloud", "required_version", "sha256:d99d1abe3284e568161b3b7dabfbd6cf67956a7f4274b13842f10aa9c7807a2c", "release-20260716",
		"ssh_private_key_file", "lock_passwd: true", "ssh_pwauth: false", "shiftbox-start-agent"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("Packer recipe missing %q", want)
		}
	}
	if strings.Contains(string(raw), "ssh_password ") {
		t.Error("Packer recipe uses password-based SSH")
	}
	packer := os.Getenv("SHIFTBOX_TEST_PACKER_BINARY")
	if packer == "" {
		return
	}
	dir := t.TempDir()
	key := filepath.Join(dir, "build-key")
	if out, err := exec.CommandContext(t.Context(), "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("create temporary fixture key: %v\n%s", err, out)
	}
	public, err := os.ReadFile(key + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	publisher, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	publisherPath := filepath.Join(dir, "publisher.pub")
	if err := os.WriteFile(publisherPath, publisher, 0644); err != nil {
		t.Fatal(err)
	}
	args := []string{"validate", "-var", "build_public_key=" + strings.TrimSpace(string(public)), "-var", "build_private_key=" + key,
		"-var", "guest_update_public_key=" + publisherPath,
		"-var", "agent_binary=" + key, "-var", "output_directory=" + filepath.Join(dir, "export"),
		"-var", "build_name=shiftbox-packer-fixture"}
	for _, architecture := range []string{"amd64", "arm64"} {
		plan := append(append([]string(nil), args...), "-var", "architecture="+architecture, recipe)
		if out, err := exec.CommandContext(t.Context(), packer, plan...).CombinedOutput(); err != nil {
			t.Errorf("packer validate (%s): %v\n%s", architecture, err, out)
		}
	}
}

// TestPackerGuestToolchain ensures the image recipe installs pinned tools
// and verifies the running Docker service before sealing the artifact.
func TestPackerGuestToolchain(t *testing.T) {
	root := filepath.Join("..", "..", "platform")
	for file, expected := range map[string][]string{
		"packer/shiftbox.pkr.hcl": {"install-toolchain.sh", "sudo /bin/sh /tmp/shiftbox-install-toolchain"},
		"packer/install-toolchain.sh": {"5:29.9.3-1~ubuntu.24.04~noble", "2.4.2-4~ubuntu.24.04~noble",
			"0.39.0-1~ubuntu.24.04~noble", "v24.22.3", "0.90.0", "sha256sum --check",
			"docker version", "docker buildx version", "devcontainer --version", "git --version"},
		"packer/seal-image.sh": {"/tmp/shiftbox-install-toolchain"},
	} {
		path := filepath.Join(root, file)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Error(err)
			continue
		}
		for _, marker := range expected {
			if !strings.Contains(string(raw), marker) {
				t.Errorf("%s missing pinned install or validation marker %q", path, marker)
			}
		}
	}
}

// TestPackerDevContainerImageCacheExtension checks that both guest recipes
// install the same extension before sealing and include it in EC2 provenance.
func TestPackerDevContainerImageCacheExtension(t *testing.T) {
	root := filepath.Join("..", "..", "platform", "packer")
	for file, markers := range map[string][]string{
		"shiftbox.pkr.hcl":     {`source      = "${path.root}/extend-devcontainer-cli.cjs"`, `/tmp/shiftbox-extend-devcontainer-cli.cjs`},
		"aws/shiftbox.pkr.hcl": {`source      = "${path.root}/../extend-devcontainer-cli.cjs"`, `sha256(file("${path.root}/../extend-devcontainer-cli.cjs"))`},
		"install-toolchain.sh": {`node /tmp/shiftbox-extend-devcontainer-cli.cjs`, `node --check`, `rm -f /tmp/shiftbox-extend-devcontainer-cli.cjs`},
	} {
		data, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			t.Error(err)
			continue
		}
		for _, marker := range markers {
			if !strings.Contains(string(data), marker) {
				t.Errorf("%s is missing the devcontainer extension marker %q", file, marker)
			}
		}
	}
}

// TestPackerBrowserIDE requires a checksum-pinned IDE, preserved notices,
// and a sealed export whose manifest identifies the packaged component.
func TestPackerBrowserIDE(t *testing.T) {
	root := filepath.Join("..", "..", "platform", "packer")
	for file, expected := range map[string][]string{
		"code-server.env":      {"CODE_SERVER_VERSION=4.145.2", "2f6db6c3e8b733dd6b3aeee83532e148b2bae2e392353ba85452d03572348962"},
		"install-toolchain.sh": {"code-server-$CODE_SERVER_VERSION-linux-$architecture.tar.gz", "ThirdPartyNotices", "code-server --version"},
		"shiftbox.pkr.hcl":     {"code-server.env", "/tmp/shiftbox-code-server.env"},
		"seal-image.sh":        {"/tmp/shiftbox-code-server.env"},
		"build-image.sh":       {"go run ./platform/packer/manifest", "manifest.json", "CODE_SERVER_SHA256"},
	} {
		raw, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			t.Error(err)
			continue
		}
		for _, marker := range expected {
			if !strings.Contains(string(raw), marker) {
				t.Errorf("%s missing browser IDE build marker %q", file, marker)
			}
		}
	}
}

// TestPackerRepairImage checks that Packer preloads an independent Ubuntu
// repair container and verifies the packaged IDE without network access.
func TestPackerRepairImage(t *testing.T) {
	path := filepath.Join("..", "..", "platform", "packer", "install-toolchain.sh")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"ubuntu@sha256:77eb101c607d6e3d4f5ad0c8a02c2136c689b98aba1f359e6502ba517e5c57ec",
		"shiftbox/repair:ubuntu-24.04", "COPY . /opt/shiftbox-code-server/", "--pull=never --network=none"} {
		if !strings.Contains(string(raw), marker) {
			t.Errorf("%s missing repair image build or verification marker %q", path, marker)
		}
	}
}

// TestPackerARM64DevContainerCache checks that the bake pins the native base
// by digest and seeds the reference used by the measured workspace.
func TestPackerARM64DevContainerCache(t *testing.T) {
	path := filepath.Join("..", "..", "platform", "packer", "install-toolchain.sh")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"mcr.microsoft.com/devcontainers/base:ubuntu-24.04",
		"sha256:309df9dde7aeb9e734a8f7ead76ab4d18ee4eb17b6047d2a2d008fa52fdea67b",
		`docker pull --platform linux/arm64 "$devcontainer_pin"`, `docker tag "$devcontainer_pin" "$devcontainer_base"`} {
		if !strings.Contains(string(raw), marker) {
			t.Errorf("ARM64 bake missing base-image preload step %q", marker)
		}
	}
}

// TestPackerSecuritySensors prevents unverified downloads or automatic activation in fresh guests.
func TestPackerSecuritySensors(t *testing.T) {
	root := filepath.Join("..", "..", "platform")
	raw, err := os.ReadFile(filepath.Join(root, "packer", "install-toolchain.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{
		"falco-0.45.2-x86_64.tar.gz",
		"b2e9961e51601095765c6c644329673e6af2f06c02357d0e77da0f680e4910da",
		"cf0dbb7afa7e65303429c107247fc3bc625e9bac",
		"587fadcb0fe952b8f746cc4ee9539439cc4c41e8d65aca83f1ead8d42f4d95c4", "cargo build --release --locked -p coding-agents-plugin", "Version: 0.3.0",
		"falco.LICENSE", "prempti.LICENSE", "libcoding_agent.so", "libcontainer.so", "Version: 0.7.6", "falco --version", "--list-plugins",
	} {
		if !strings.Contains(string(raw), marker) {
			t.Errorf("missing guest sensor input %q", marker)
		}
	}
	for name, required := range map[string][]string{
		"guest/shiftbox-agent.service":             {"ExecStart=/usr/local/libexec/shiftbox-start-agent", "PrivateMounts=yes"},
		"packer/aws/shiftbox.pkr.hcl":              {"sudo /bin/sh /tmp/shiftbox-install-tools amd64", "sudo systemctl enable shiftbox-agent.service", `sha256(file("${path.root}/../install-toolchain.sh"))`},
		"packer/aws/shiftbox-workspace.pkr.hcl.in": {`sudo /bin/sh "$stage/install-toolchain.sh" amd64`, "sudo systemctl enable shiftbox-agent.service"},
		"packer/install-toolchain.sh":              {"sha256sum --check --strict", "/usr/local/share/shiftbox/licenses falco.LICENSE prempti.LICENSE"},
	} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, marker := range required {
			if !strings.Contains(string(data), marker) {
				t.Errorf("%s missing %q", name, marker)
			}
		}
		for _, forbidden := range []string{"handoff.py", "prempti.service", "falco.service", "claude-interceptor"} {
			if strings.Contains(string(data), forbidden) {
				t.Errorf("%s includes %s", name, forbidden)
			}
		}
	}
}

// TestGuestBundleSensorPins prevents a release builder from packaging a changed
// sensor or license checksum even when the surrounding installer is valid.
func TestGuestBundleSensorPins(t *testing.T) {
	root := filepath.Join("..", "..", "platform")
	dir := t.TempDir()
	recipe := filepath.Join(dir, "packer", "aws")
	if err := os.MkdirAll(recipe, 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"packer/aws/guest-bundle.py", "packer/aws/seal-image.sh", "packer/extend-devcontainer-cli.cjs", "packer/code-server.env", "guest/shiftbox-agent.service", "guest/shiftbox-start-agent"} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"guest-update.pub", "shiftbox-agent"} {
		if err := os.WriteFile(filepath.Join(dir, name), make([]byte, 32), 0600); err != nil {
			t.Fatal(err)
		}
	}
	installer, err := os.ReadFile(filepath.Join(root, "packer", "install-toolchain.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, pin := range []string{"", "b2e9961e51601095", "587fadcb0fe952b8", "908a8e97d551fac9", "c71d239df91726fc"} {
		data := string(installer)
		if pin != "" {
			data = strings.Replace(data, pin, strings.Repeat("0", len(pin)), 1)
		}
		if err := os.WriteFile(filepath.Join(dir, "packer", "install-toolchain.sh"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.CommandContext(t.Context(), "python3", filepath.Join(recipe, "guest-bundle.py"), "package", filepath.Join(dir, pin+"guest.tgz")).CombinedOutput()
		if pin == "" && err != nil || pin != "" && (err == nil || !strings.Contains(string(out), "sensor pin")) {
			t.Errorf("package with changed pin %q = %v %s", pin, err, out)
		}
	}
}
