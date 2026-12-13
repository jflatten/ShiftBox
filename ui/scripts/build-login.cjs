// Dex expands the form action, retry email, and login state at runtime.
// Render Mantine at build time so the credential form needs no Node server.
const { copyFileSync, mkdirSync, writeFileSync } = require('node:fs');
const { join } = require('node:path');
const { createElement: h } = require('react');
const { renderToStaticMarkup } = require('react-dom/server');
const { Alert, Anchor, Button, ColorSchemeScript, Container, Divider, Group, Image, MantineProvider, PasswordInput, Stack, Text, TextInput, Title, createTheme, mantineHtmlProps } = require('@mantine/core');
const brandColors = require('../lib/brand-colors.json');

const root = join(__dirname, '../out/dex/frontend');
const templateDir = join(root, 'templates');
const themeDir = join(root, 'themes/light');
const theme = createTheme({ primaryColor: 'violet', defaultRadius: 'md', fontFamily: 'system-ui, sans-serif' });
const asset = '/dex/theme/';

function page(children, title = 'Log in to ShiftBox') {
  return '<!doctype html>' + renderToStaticMarkup(
    h('html', { lang: 'en', ...mantineHtmlProps },
      h('head', null,
        h('meta', { charSet: 'utf-8' }),
        h('meta', { name: 'viewport', content: 'width=device-width, initial-scale=1' }),
        h('meta', { name: 'theme-color', content: brandColors.violet }),
        h('meta', { name: 'referrer', content: 'no-referrer' }),
        h('title', null, title),
        h('link', { rel: 'icon', href: asset + 'favicon.svg' }),
        h('link', { rel: 'stylesheet', href: asset + 'mantine.css' }),
        h('link', { rel: 'stylesheet', href: asset + 'login.css' }),
        h(ColorSchemeScript, { defaultColorScheme: 'auto' }),
      ),
      h('body', null,
        h(MantineProvider, { theme, defaultColorScheme: 'auto' },
          h(Container, { component: 'main', size: 432, className: 'login', style: { '--shiftbox-violet': brandColors.violet } },
            h('header', null,
              h(Image, { className: 'brand-light', src: asset + 'shiftbox-logo-light.svg', alt: 'ShiftBox', w: 160, h: 40, fit: 'contain' }),
              h(Image, { className: 'brand-dark', src: asset + 'shiftbox-logo-dark.svg', alt: 'ShiftBox', w: 160, h: 40, fit: 'contain' }),
            ),
            children),
        ),
        h('script', { src: asset + 'login.js', defer: true }),
      ),
    ),
  );
}

const login = page(h(Stack, { gap: 24 },
  h(Title, { order: 1, fw: 700 }, 'Sign in'),
  h(Alert, { id: 'session-expired', className: 'session-notice', color: 'yellow' }, 'Your session expired. Log in again to continue.'),
  h(Alert, { id: 'organization-login', className: 'session-notice', color: 'blue', title: 'Sign in again' },
    'Your organization requires you to sign in again to continue using ShiftBox.'),
  h(Alert, { id: 'organization-denied', className: 'session-notice', color: 'red', title: 'Access denied' },
    'Your organization could not authorize this account. Try another account or contact your administrator.'),
  h(Alert, { id: 'session-ended', className: 'session-notice', color: 'yellow' }, 'Your session ended. Log in again to continue.'),
  h(Alert, { id: 'sign-in-retry', className: 'session-notice', color: 'yellow' }, 'We couldn’t complete your login. Please try again.'),
  h('form', { method: 'post', action: '/SHIFTBOX_POST_URL' },
    h(Stack, { gap: 16 },
      h(TextInput, { id: 'login', size: 'md', label: 'Email', name: 'login', type: 'email', autoComplete: 'username', autoCapitalize: 'none', spellCheck: false, required: true, withAsterisk: false, autoFocus: true, defaultValue: 'SHIFTBOX_EMAIL' }),
      h(PasswordInput, { id: 'password', size: 'md', label: 'Password', name: 'password', autoComplete: 'current-password', required: true, withAsterisk: false, visibilityToggleFocusable: true, visibilityToggleButtonProps: { id: 'password-visibility', 'aria-label': 'Show password', 'aria-controls': 'password', 'aria-pressed': false } }),
      'SHIFTBOX_ERROR',
      h(Button, { type: 'submit', fullWidth: true, size: 'md' }, 'Sign in'),
    ),
  ),
  'SHIFTBOX_LOGIN_OPTIONS',
));
const error = renderToStaticMarkup(h(MantineProvider, { env: 'test' },
  h(Alert, { color: 'red', variant: 'light', role: 'alert' }, 'Incorrect email or password. Try again.'),
));
const loginOptions = renderToStaticMarkup(h(MantineProvider, { env: 'test' },
  h('div', { id: 'provider', hidden: true },
    h(Stack, { gap: 24 },
      h(Divider, { label: 'OR', labelPosition: 'center' }),
      h(Button, { component: 'a', href: '/auth/external', variant: 'default', fullWidth: true, size: 'md' },
        h('span', null, 'Continue with ', h('span', { id: 'provider-label' }))),
    ),
  ),
));

// Dex supplies its own single-use form target and displays the QR only while
// enrollment is pending. Keep the code and enrollment secret inside this form.
const totpTitle = '{{ if .QRCode }}Set up your authenticator app{{ else }}Enter your verification code{{ end }}';

function codeField(invalid) {
  return h(TextInput, {
    id: 'totp', name: 'totp', label: '6-digit code', type: 'text', inputMode: 'numeric',
    pattern: '[0-9]{6}', minLength: 6, maxLength: 6, autoComplete: 'one-time-code',
    required: true, withAsterisk: false, maw: '14rem',
    error: invalid ? 'That code didn’t work. Enter the current code from your app.' : undefined,
  });
}

const totpVerification = page(h(Stack, { gap: 24 },
  h(Title, { order: 1, fw: 400 }, totpTitle),
  '{{ if .QRCode }}',
  h(Text, null, 'In your authenticator app, add an account and scan this QR code. Then enter the 6-digit code the app shows.'),
  h(Image, { src: 'data:image/png;base64,SHIFTBOX_QR', alt: 'QR code to add ShiftBox to your authenticator app', w: 200, h: 200 }),
  '{{ else }}',
  h(Text, null, 'Enter the 6-digit code for ShiftBox from your authenticator app.'),
  '{{ end }}',
  h('form', { method: 'post', action: '/SHIFTBOX_POST_URL' },
    h(Stack, { gap: 16 },
      '{{ if .Invalid }}', codeField(true), '{{ else }}', codeField(false), '{{ end }}',
      h(Group, null, h(Button, { type: 'submit', size: 'md' }, 'Verify code')),
    ),
  ),
), totpTitle + ' · ShiftBox');

const retry = page(h(Stack, { gap: 24 },
  h(Title, { order: 1, fw: 400 }, 'Log in to ShiftBox'),
  h(Alert, { color: 'red', variant: 'light', role: 'alert' }, 'We couldn’t complete your login. Start again.'),
  h(Anchor, { href: '/SHIFTBOX_RETRY_URL' }, 'Return to login'),
)).replace('/SHIFTBOX_RETRY_URL', '{{ extra "retryURL" }}');

mkdirSync(templateDir, { recursive: true });
mkdirSync(themeDir, { recursive: true });
writeFileSync(join(root, 'robots.txt'), 'User-agent: *\nDisallow: /\n');
writeFileSync(join(templateDir, 'password.html'), login
  .replace('/SHIFTBOX_POST_URL', '{{ .PostURL }}')
  .replace('SHIFTBOX_EMAIL', '{{ .Username }}')
  .replace('SHIFTBOX_ERROR', `{{ if .Invalid }}${error}{{ end }}`)
  .replace('SHIFTBOX_LOGIN_OPTIONS', `{{ if extra "loginOptionsURL" }}${loginOptions}{{ end }}`));
writeFileSync(join(templateDir, 'error.html'), retry);
writeFileSync(join(templateDir, 'totp_verify.html'), totpVerification
  .replace('/SHIFTBOX_POST_URL', '{{ .PostURL }}')
  .replace('SHIFTBOX_QR', '{{ .QRCode }}'));
// The managed authorization-code client selects its connector explicitly.
// All other pages Dex requires at startup share the branded recovery screen.
for (const name of ['login', 'approval', 'oob', 'device', 'device_success', 'webauthn_verify', 'home', 'logout']) {
  writeFileSync(join(templateDir, name + '.html'), `{{ template "error.html" . }}`);
}
copyFileSync(require.resolve('@mantine/core/styles.css'), join(themeDir, 'mantine.css'));
for (const name of ['favicon.svg', 'shiftbox-logo-light.svg', 'shiftbox-logo-dark.svg']) {
  copyFileSync(join(__dirname, '../public/brand', name), join(themeDir, name));
}
for (const name of ['login.css', 'login.js']) {
  copyFileSync(join(__dirname, 'login', name), join(themeDir, name));
}
