// @jest-environment node
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';

// The shipped Dex template must preserve the provider's QR, POST target and
// error condition or a valid local sign-in can never complete enrollment.
test('builds the native Dex TOTP enrollment and verification form', () => {
  const ui = join(__dirname, '..');
  execFileSync(process.execPath, [join(ui, 'scripts/build-login.cjs')]);
  const template = readFileSync(join(ui, 'out/dex/frontend/templates/totp_verify.html'), 'utf8');
  expect(template).toContain('data:image/png;base64,{{ .QRCode }}');
  expect(template).toContain('{{ if .QRCode }}');
  expect(template).toContain('action="{{ .PostURL }}"');
  expect(template).toContain('name="totp"');
  expect(template).toContain('autoComplete="one-time-code"');
  expect(template).toContain('{{ if .Invalid }}');
  expect(template).toContain('{{ if .QRCode }}Set up your authenticator app{{ else }}Enter your verification code{{ end }}');
  expect(template).not.toContain('mantine-Stepper');
  expect(template).toContain('inputMode="numeric"');
  expect(template).toContain('pattern="[0-9]{6}"');
  expect(template).toContain('aria-invalid="true"');
  expect(template).toContain('aria-describedby="totp-error"');
  expect(template).toContain('id="totp-error"');
});
