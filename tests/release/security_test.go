package release_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jflatten/ShiftBox/internal/guest"
	"github.com/jflatten/ShiftBox/internal/security"
	"github.com/jflatten/ShiftBox/internal/web"
	"go.yaml.in/yaml/v2"
)

// TestSecurityInstallation keeps both ingress modes on the original one-stack,
// one-browser-claim flow even when no repository, seat or collector exists.
func TestSecurityInstallation(t *testing.T) {
	raw, err := os.ReadFile("../../platform/cloudformation/aws/template.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var stack struct {
		Parameters map[string]struct {
			Allowed []string `yaml:"AllowedValues"`
		} `yaml:"Parameters"`
		Resources map[string]struct {
			Condition  string `yaml:"Condition"`
			Properties struct {
				Containers []struct {
					Command []string            `yaml:"Command"`
					Image   map[string][]string `yaml:"Image"`
				} `yaml:"ContainerDefinitions"`
			} `yaml:"Properties"`
		} `yaml:"Resources"`
		Outputs map[string]any `yaml:"Outputs"`
	}
	if err := yaml.Unmarshal(raw, &stack); err != nil {
		t.Fatal(err)
	}
	if got := stack.Parameters["BrowserAccess"].Allowed; !slices.Contains(got, "Public") || !slices.Contains(got, "Private") {
		t.Errorf("BrowserAccess.AllowedValues = %v, want Public and Private", got)
	}
	for _, name := range []string{"EcsHost", "SetupClaim", "PostgresService", "ControllerService", "ControllerTask", "PostgresTask"} {
		if r, ok := stack.Resources[name]; !ok || r.Condition != "" {
			t.Errorf("Resources[%s] present=%t condition=%q, want unconditional bootstrap for both access modes", name, ok, r.Condition)
		}
	}
	if stack.Outputs["ManagementOrigin"] == nil || stack.Outputs["SetupClaimSecretArn"] == nil {
		t.Error("stack outputs missing management URL or setup claim")
	}
	containers := stack.Resources["ControllerTask"].Properties.Containers
	if len(containers) != 1 || !slices.Equal(containers[0].Command, []string{"one-pass"}) ||
		!slices.Equal(containers[0].Image["Fn::GetAtt"], []string{"LaunchDiscovery", "ControllerImage"}) {
		t.Error("ControllerTask must run the pinned one-pass controller without a sensor sidecar")
	}
	for _, name := range []string{"SetupTask", "SetupSession"} {
		if _, exists := stack.Resources[name]; exists {
			t.Errorf("stack contains %q, want first-login activation without a separate setup task", name)
		}
	}
	extraInput := regexp.MustCompile("(?i)^phase$|falco|prempti|anthropic|claude|otlp|ruleset|collector|token|password")
	for name := range stack.Parameters {
		if extraInput.MatchString(name) {
			t.Errorf("stack parameter %q introduces an extra setup input", name)
		}
	}
	db := openCatalogDatabase(t, "sqlite")
	var fresh bool
	if err := db.QueryRowContext(t.Context(), `SELECT s.default_mode='off' AND s.repository IS NULL
 AND s.snapshot_id IS NULL AND s.credential_id IS NULL AND s.critical_notices=0
 AND e.enabled=0 AND e.endpoint IS NULL
 FROM security_settings s JOIN security_export_settings e USING(singleton) WHERE singleton=1`).Scan(&fresh); err != nil {
		t.Fatal(err)
	}
	if !fresh {
		t.Error("fresh installation must have sensors, export and notices off and no configured credentials or policy")
	}
}

// TestSecurityLegacyImage checks that a previous image with no negotiated
// capability can still poll without receiving policy or an implicit upgrade.
func TestSecurityLegacyImage(t *testing.T) {
	versions := web.GuestCompatibility{Protocol: "1", CurrentRelease: "current", PreviousRelease: "previous"}
	handler := web.GuestPollHandler(versions, func(_ context.Context, _ *x509.Certificate, _ time.Time, report guest.PollReport) (guest.Contact, *guest.PollOperation, error) {
		if report.SecurityCapable || report.SecurityWatch {
			t.Error("legacy poll opted into security without negotiating a supported capability")
		}
		return guest.Contact{Generation: 1, DesiredState: "running", Security: &guest.RuntimeOffer{Mode: security.Enforce, Revision: 2, Label: "private-rule-marker"}}, nil, nil
	}, time.Now, "")
	for _, header := range []string{"", "unknown"} {
		r := httptest.NewRequest(http.MethodPost, "https://guest.test/internal/v1/guest/poll", strings.NewReader(`{"protocolVersion":"1","guestRelease":"previous"}`))
		r.TLS = &tls.ConnectionState{Version: tls.VersionTLS13, VerifiedChains: [][]*x509.Certificate{{{}}}}
		r.Header.Set("Content-Type", "application/json")
		if header != "" {
			r.Header.Set(guest.SecurityHeader, header)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		var reply map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil || w.Code != http.StatusOK {
			t.Errorf("GuestPollHandler(header=%q) status=%d decode=%v, want 200 and a valid poll reply", header, w.Code, err)
			continue
		}
		if reply["security"] != nil || string(reply["operation"]) != "null" || strings.Contains(w.Body.String(), "private-rule-marker") {
			t.Errorf("GuestPollHandler(header=%q) returned unexpected policy or operation to a legacy guest", header)
		}
	}
	for _, src := range []security.Source{security.Falco, security.Prempti} {
		c := security.Coverage{Source: src, Running: true, Mode: security.Enforce, Generation: 1, Revision: 2}
		if got := c.Status(time.Now()); got != "unverified" {
			t.Errorf("Coverage.Status(legacy %s) = %s, want unverified", src, got)
		}
	}
}

// TestSecurityGuestArchive packages real release inputs alongside synthetic
// secrets. Only pinned build tools may fetch sensors, never guest startup.
func TestSecurityGuestArchive(t *testing.T) {
	dir := t.TempDir()
	const marker = "synthetic-private-release-marker"
	for name, data := range map[string]string{
		"shiftbox-agent": "fixture-agent", "guest-update.pub": strings.Repeat("a", 32),
		".env": marker, "guest-update.key": marker, "credentials.json": marker,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("ANTHROPIC_API_KEY", marker)
	t.Setenv("GITHUB_TOKEN", marker)
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", marker)
	archive := filepath.Join(dir, "guest.tgz")
	cmd := exec.CommandContext(t.Context(), "python3", "../../platform/packer/aws/guest-bundle.py", "package", archive)
	out, err := cmd.CombinedOutput()
	if err != nil || bytes.Contains(out, []byte(marker)) {
		t.Fatalf("package guest bundle = %v, want successful packaging without sensitive output", err)
	}
	var pins struct {
		Recipe string `json:"toolchainRecipeSHA256"`
	}
	if err := json.Unmarshal(out, &pins); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	z, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	tr := tar.NewReader(z)
	files := map[string][]byte{}
	for {
		entry, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(marker)) || bytes.Contains(data, []byte("BEGIN PRIVATE KEY")) {
			t.Errorf("guest bundle member %q contains private material", entry.Name)
		}
		files[entry.Name] = data
	}
	installer := files["install-toolchain.sh"]
	recipe := fmt.Sprintf("%x:%x", sha256.Sum256(installer), sha256.Sum256(files["extend-devcontainer-cli.cjs"]))
	if want := fmt.Sprintf("%x", sha256.Sum256([]byte(recipe))); pins.Recipe != want {
		t.Errorf("toolchainRecipeSHA256 = %q, want %q for shipped files", pins.Recipe, want)
	}
	for _, artifact := range []string{"falco-0.45.2-x86_64.tar.gz", "cf0dbb7afa7e65303429c107247fc3bc625e9bac"} {
		if !bytes.Contains(installer, []byte(artifact)) {
			t.Errorf("guest installer missing reviewed artifact %q", artifact)
		}
	}
	update := regexp.MustCompile(`(?i)\b(curl|wget|falcoctl|apt-get|apt|pip|npm|claude|git)\b`)
	for _, name := range []string{"shiftbox-agent.service", "shiftbox-start-agent"} {
		if len(files[name]) == 0 {
			t.Errorf("guest bundle missing %s", name)
		}
		for line := range strings.SplitSeq(string(files[name]), "\n") {
			command, _, _ := strings.Cut(line, "#")
			if tool := update.FindString(command); tool != "" {
				t.Errorf("guest bundle %s invokes %q, want only the signed agent at startup", name, tool)
			}
		}
	}
}
