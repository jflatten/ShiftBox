package guest

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

type vsCodeCustomization struct {
	Settings   map[string]json.RawMessage `json:"settings"`
	Extensions []string                   `json:"extensions"`
}

const codeServerExtensionTimeout = 5 * time.Minute

var (
	extensionID      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*\.[a-z0-9][a-z0-9-]*$`)
	extensionVersion = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.+-]*$`)
)

// applyCodeServerSettings merges project then personal settings into the Machine file,
// using the same home and XDG defaults as the bundled code-server CLI.
const applyCodeServerSettings = `
const fs = require('node:fs');
const path = require('node:path');
const { paths } = require('` + codeServerDir + `/out/node/util.js');
const directory = path.join(paths.data, 'Machine');
const file = path.join(directory, 'settings.json');
let original = '{}';
try {
    original = fs.readFileSync(file, 'utf8');
} catch (error) {
    if (error.code !== 'ENOENT') throw error;
}
// VS Code settings permit comments and trailing commas. Leave quoted text intact.
const json = original.replace(/"(?:[^"\\]|\\[\s\S])*"|\/\/[^\r\n]*|\/\*[\s\S]*?\*\//g,
    token => token.startsWith('/') ? ' ' : token).replace(/"(?:[^"\\]|\\[\s\S])*"|,\s*(?=[}\]])/g,
    token => token.startsWith(',') ? '' : token);
const existing = JSON.parse(json.trim() || '{}');
if (!existing || Array.isArray(existing) || typeof existing !== 'object') {
    throw new Error('Machine settings must be a JSON object');
}
// Restore only values still equal to our last override. Keep subsequent
// manual edits when a setting is removed from the developer's preferences.
const state = path.join(directory, '.shiftbox-overrides.json');
const personal = JSON.parse(process.argv[2] || '{}');
const base = { ...existing };
let previous = {};
try {
    previous = JSON.parse(fs.readFileSync(state, 'utf8'));
} catch (error) {
    if (error.code !== 'ENOENT') throw error;
}
for (const [key, entry] of Object.entries(previous)) {
    if (JSON.stringify(base[key]) !== JSON.stringify(entry.value)) continue;
    if (Object.hasOwn(entry, 'original')) base[key] = entry.original;
    else delete base[key];
}
const environment = { ...base, ...JSON.parse(process.argv[1]) };
const merged = { ...environment, ...personal };
const overrides = Object.fromEntries(Object.entries(personal).map(([key, value]) =>
    [key, { value, original: Object.hasOwn(environment, key) ? environment[key] : undefined }]));

function writeSettings(target, data) {
    fs.mkdirSync(directory, { recursive: true, mode: 0o700 });
    const temp = fs.mkdtempSync(path.join(directory, '.shiftbox-settings-'));
    try {
        const staged = path.join(temp, 'settings.json');
        fs.writeFileSync(staged, JSON.stringify(data, null, 4) + '\n', { mode: 0o600 });
        fs.renameSync(staged, target);
    } finally {
        fs.rmSync(temp, { recursive: true, force: true });
    }
}
if (JSON.stringify(previous) !== JSON.stringify(overrides)) {
    if (Object.keys(overrides).length) writeSettings(state, overrides);
    else fs.rmSync(state, { force: true });
}
if (JSON.stringify(merged) !== JSON.stringify(existing)) writeSettings(file, merged);
`

// applyEditorSettings runs in the configured developer's home before the workbench starts.
func (d devContainer) applyEditorSettings(ctx context.Context, id string, customizations []vsCodeCustomization) error {
	settings := make(map[string]json.RawMessage)
	for _, customization := range customizations {
		maps.Copy(settings, customization.Settings)
	}
	if len(settings) == 0 && d.personalSettings == "" {
		return nil
	}
	started := time.Now()
	d.setupLog("Applying VS Code settings.")
	data, err := json.Marshal(settings)
	if err == nil {
		settingsCtx, cancel := context.WithTimeout(ctx, codeServerStartTimeout)
		defer cancel()
		args := []string{"--container-id", id, "--", codeServerDir + "/lib/node", "-e", applyCodeServerSettings, "--", string(data)}
		if d.personalSettings != "" {
			// Keep personal settings out of the CLI output captured in launch logs.
			d.logOutput = nil
			args = append(args, d.personalSettings)
		}
		_, err = d.command(settingsCtx, "exec", args...)
	}
	d.measurePhase("ide_settings", started, err)
	return err
}

func requestedExtensions(ctx context.Context, customizations []vsCodeCustomization) []string {
	extensions := make(map[string]string)
	for _, customization := range customizations {
		for _, extension := range customization.Extensions {
			name, excluded := strings.CutPrefix(extension, "-")
			identifier, version, versioned := strings.Cut(name, "@")
			identifier = strings.ToLower(identifier)
			if !extensionID.MatchString(identifier) || (versioned && !extensionVersion.MatchString(version)) {
				slog.WarnContext(ctx, "Ignoring invalid Dev Container extension identifier")
				continue
			}
			if excluded {
				delete(extensions, identifier)
				continue
			}
			extensions[identifier] = identifier
			if versioned {
				extensions[identifier] += "@" + version
			}
		}
	}
	return slices.Sorted(maps.Values(extensions))
}

func (d devContainer) installExtensions(ctx context.Context, id string, requested []string) error {
	if len(requested) == 0 {
		return nil
	}
	args := []string{"--container-id", id, "--", codeServerDir + "/bin/code-server", "--config=/dev/null", "--disable-telemetry"}
	for _, extension := range requested {
		d.setupLog("Requested VS Code extension: " + extension)
		args = append(args, "--install-extension="+extension)
	}
	installCtx, cancel := context.WithTimeout(ctx, codeServerExtensionTimeout)
	defer cancel()
	started := time.Now()
	_, err := d.command(installCtx, "exec", args...)
	d.measurePhase("ide_extensions", started, err)
	return err
}
