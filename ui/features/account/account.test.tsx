import { TextEncoder } from 'node:util';
import { render, screen, within, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import Account from '../../app/account/page';
import { Providers } from '../../app/providers';

const originalFetch = globalThis.fetch;
const originalEncoder = globalThis.TextEncoder;
beforeAll(() => { globalThis.TextEncoder = TextEncoder; });
afterAll(() => { globalThis.TextEncoder = originalEncoder; });
afterEach(() => { globalThis.fetch = originalFetch; });
const local = { user: { id: 'owner', displayName: 'Alex Developer', primaryEmail: 'alex@example.test', role: 'member', credentialMode: 'local' },
  mode: 'normal', installationState: 'active', permissions: ['session.change_password', 'git.manage', 'secret.manage_user'], csrfToken: 'fixture' };
const json = (data: unknown) => ({ ok: true, status: 200, json: async () => data }) as Response;
function fixture(session = local) {
  globalThis.fetch = jest.fn(async path => {
    if (path === '/api/v1/session') return json(session);
    if (path === '/api/v1/git/authorization') return json({ state: 'connected' });
    if (String(path).startsWith('/api/v1/secrets?')) return json([]);
    throw new Error('Unexpected request');
  });
}

// Opening and cancelling password editing must not change credentials or
// leave a draft password behind when the user opens the dialog again.
test('groups personal settings and clears a cancelled password draft', async () => {
  fixture();
  const user = userEvent.setup();
  render(<Providers><Account /></Providers>);
  expect(await screen.findByText('alex@example.test')).toBeVisible();
  expect(screen.getByRole('heading', { name: 'Personal settings', level: 1 })).toBeVisible();
  expect(screen.getByRole('region', { name: 'Sign-in & security' })).toBeVisible();
  expect(screen.getByRole('region', { name: 'GitHub connection' })).toBeVisible();
  expect(screen.getByRole('region', { name: 'Personal secrets' })).toBeVisible();
  expect(screen.queryByLabelText(/^Current password/)).toBeNull();
  const trigger = screen.getByRole('button', { name: 'Change password' });
  await user.click(trigger);
  const dialog = screen.getByRole('dialog', { name: 'Change password' });
  expect(within(dialog).getByText(/signs you out/i)).toBeVisible();
  expect(within(dialog).getByText(/at least 12 characters/i)).toBeVisible();
  await user.type(within(dialog).getByLabelText(/^Current password/), 'draft-current');
  await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
  await waitFor(() => expect(trigger).toHaveFocus());
  await user.click(trigger);
  expect(screen.getByLabelText(/^Current password/)).toHaveValue('');
  expect((globalThis.fetch as jest.Mock).mock.calls.some(([, init]) => init?.method === 'PUT')).toBe(false);
});

// Organizational accounts explain where credentials are managed and never
// offer the local password form or load settings without permission.
test('explains organizational sign-in without offering local password controls', async () => {
  fixture({ ...local, user: { ...local.user, credentialMode: 'external' }, permissions: [] });
  render(<Providers><Account /></Providers>);
  expect(await screen.findByText(/managed by your organization’s identity provider/i)).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Change password' })).toBeNull();
  expect(screen.queryByRole('region', { name: 'GitHub connection' })).toBeNull();
  expect(screen.queryByRole('region', { name: 'Personal secrets' })).toBeNull();
  expect((globalThis.fetch as jest.Mock).mock.calls.every(([path]) => path === '/api/v1/session')).toBe(true);
});

// A forced password change stays visible immediately and does not load
// GitHub or personal secrets even if an inconsistent session lists permissions.
test('keeps the required password change inline and gates other settings', async () => {
  fixture({ ...local, mode: 'password_change' });
  render(<Providers><Account /></Providers>);
  expect(await screen.findByLabelText(/^Current password/)).toBeVisible();
  expect(screen.getByText(/change your password to continue/i)).toBeVisible();
  expect(screen.queryByRole('region', { name: 'GitHub connection' })).toBeNull();
  expect(screen.queryByRole('region', { name: 'Personal secrets' })).toBeNull();
});

// While a password request is in flight the dialog cannot be dismissed;
// success removes personal settings and requires a fresh sign-in.
test('waits for a password change before retiring the session', async () => {
  let finish: (response: Response) => void = () => {};
  globalThis.fetch = jest.fn(async (path, init) => {
    if (path === '/api/v1/session') return json({ ...local, permissions: ['session.change_password'] });
    if (init?.method === 'PUT') return new Promise<Response>(resolve => { finish = resolve; });
    throw new Error('Unexpected request');
  });
  const user = userEvent.setup();
  render(<Providers><Account /></Providers>);
  await user.click(await screen.findByRole('button', { name: 'Change password' }));
  const dialog = screen.getByRole('dialog', { name: 'Change password' });
  await user.type(within(dialog).getByLabelText(/^Current password/), 'current-fixture');
  await user.type(within(dialog).getByLabelText(/^New password/), 'replacement-fixture');
  await user.type(within(dialog).getByLabelText(/^Confirm password/), 'replacement-fixture');
  await user.click(within(dialog).getByRole('button', { name: 'Change password' }));
  expect(within(dialog).getByRole('button', { name: 'Cancel' })).toBeDisabled();
  await user.keyboard('{Escape}');
  expect(dialog).toBeVisible();
  finish({ ok: true, status: 204 } as Response);
  expect(await screen.findByRole('link', { name: 'Sign in' })).toBeVisible();
  expect(screen.queryByRole('region', { name: 'Your profile' })).toBeNull();
});

// Personal Bitbucket consent explains the grant and never redirects to another provider.
test('discloses the reach of the Bitbucket token before consent', async () => {
  const endpoint = '/api/v1/git/bitbucket/authorization';
  const authorizationUrl = 'https://bitbucket.org/site/oauth2/authorize?state=fixture';
  globalThis.fetch = jest.fn(async (path, init) => {
    if (path === '/api/v1/session') return json({ ...local, permissions: ['git.manage'] });
    if (path === '/api/v1/git/authorization') return json({ state: 'connected' });
    if (path === endpoint && init?.method === 'POST') return json({ authorizationUrl, expiresAt: '2040-01-01T00:00:00Z' });
    if (path === endpoint) return json({ state: 'revoked' });
    throw new Error('Unexpected request');
  });
  const user = userEvent.setup();
  render(<Providers><Account /></Providers>);
  const connection = within(await screen.findByRole('region', { name: 'Bitbucket connection' }));
  expect(connection.getByText(/other Bitbucket repositories/)).toBeVisible();
  await user.click(await connection.findByRole('button', { name: 'Connect Bitbucket' }));
  expect(await connection.findByRole('link', { name: 'Continue to Bitbucket' })).toHaveAttribute('href', authorizationUrl);
  expect(globalThis.fetch).toHaveBeenCalledWith(endpoint, expect.objectContaining({
    method: 'POST', headers: { 'X-CSRF-Token': 'fixture' },
  }));
});

// A Microsoft guest may have no address. A linked local account retains its
// local credential, but the profile must describe the method used this session.
test.each([
  ['external', 'external', 'Microsoft Entra'],
  ['local', 'external', 'Microsoft Entra'],
  ['local', 'local', 'Local sign-in'],
])('shows %s account signed in via %s', async (credentialMode, authMethod, label) => {
  const user = { id: 'guest', role: 'member', displayName: 'Guest Developer', identityProvider: 'microsoft', credentialMode };
  globalThis.fetch = jest.fn(async path => {
    if (path === '/api/v1/session') return json({ ...local, user, authMethod, permissions: [] });
    throw new Error('Unexpected request');
  });
  render(<Providers><Account /></Providers>);
  const profile = await screen.findByRole('region', { name: 'Your profile' });
  expect(within(profile).getByRole('heading', { name: 'Guest Developer' })).toBeVisible();
  expect(within(profile).getByText(label)).toBeVisible();
  expect(profile).not.toHaveTextContent(/undefined|@/);
});

// An active SSO session needs no manual renewal or visible countdown.
test('keeps renewal out of personal settings', async () => {
  const external = { ...local, authMethod: 'external', permissions: ['session.external_reauthorize'],
    externalAuthorizationDueAt: new Date(Date.now() + 300000).toISOString() };
  fixture(external);
  render(<Providers><Account /></Providers>);
  const region = await screen.findByRole('region', { name: 'Sign-in & security' });
  expect(region).toHaveTextContent(/managed by your organization/);
  expect(region).not.toHaveTextContent(/renew|authorization/i);
});

// Pasted snippets must stay editable, highlight tokens, and survive a fresh session read.
test('saves personal VS Code settings, rejects non-objects and clears overrides', async () => {
  const user = userEvent.setup();
  let saved = {};
  const put = jest.fn();
  globalThis.fetch = jest.fn(async (path, init) => {
    if (path === '/api/v1/session') return json({ ...local, permissions: ['vscode.manage'] });
    if (path !== '/api/v1/account/vscode-settings') throw new Error('Unexpected request');
    if (init?.method === 'PUT') {
      put(init.headers);
      saved = JSON.parse(String(init.body));
    }
    return json(saved);
  });
  const page = render(<Providers><Account /></Providers>);
  const editor = await screen.findByRole('textbox', { name: 'VS Code settings' });
  const save = screen.getByRole('button', { name: 'Save VS Code settings' });
  await user.clear(editor);
  await user.paste('[]');
  expect(save).toBeDisabled();
  expect(screen.getByText(/JSON object required/i)).toBeVisible();
  await user.clear(editor);
  await user.paste('{"editor.tabSize":4,"editor.formatOnSave":false}');
  expect(document.querySelector('[data-token="key"]')).toHaveTextContent('"editor.tabSize"');
  expect(document.querySelector('[data-token="boolean"]')).toHaveTextContent('false');
  await user.click(save);
  expect(await screen.findByText('VS Code settings saved.')).toBeVisible();
  expect(put).toHaveBeenCalledWith(expect.objectContaining({ 'X-CSRF-Token': 'fixture' }));
  page.unmount();
  render(<Providers><Account /></Providers>);
  expect(await screen.findByRole('textbox', { name: 'VS Code settings' })).toHaveValue(JSON.stringify(saved, null, 2));
  await user.click(screen.getByRole('button', { name: 'Clear VS Code settings' }));
  await waitFor(() => expect(saved).toEqual({}));
});
