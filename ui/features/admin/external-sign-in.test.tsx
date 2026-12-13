import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Providers } from '../../app/providers';
import { AdministrationSettings } from './settings';

import { openBroker } from '../../lib/login-navigation';

jest.mock('../../lib/login-navigation', () => ({ ...jest.requireActual('../../lib/login-navigation'), openBroker: jest.fn() }));

const endpoint = '/api/v1/admin/identity/external';
const original = globalThis.fetch;
const draft = {
  kind: 'oidc',
  label: 'Development SSO',
  issuer: 'https://id.example',
  clientId: 'client',
  domain: '',
  tenantId: '',
  hasSecret: true,
  testStatus: 'passed',
  testAccount: 'Developer',
  authorizationIntervalSeconds: 14400,
};
const state = {
  generation: 0,
  revision: 1,
  callbackUrl: 'https://management.example/dex/callback',
  canVerify: true,
  draft,
};
function respond(value: unknown) {
  return { ok: true, status: 200, json: async () => value } as Response;
}
function requests(settings: () => unknown, method?: (url: string, init: RequestInit) => Response) {
  globalThis.fetch = jest.fn(async (input, init) => {
    const url = String(input);
    if (url === '/api/v1/session')
      return respond({
        user: { id: 'admin', role: 'administrator' },
        mode: 'normal',
        authMethod: 'local',
        installationState: 'active',
        permissions: ['infrastructure.manage'],
        csrfToken: 'fixture',
      });
    if (url === endpoint) return respond(settings());
    if (url.startsWith(endpoint + '/') && method) return method(url, init!);
    throw new Error('unexpected request');
  });
}
beforeEach(() => {
  window.history.replaceState(null, '', '/settings/?section=external');
});
afterEach(() => {
  globalThis.fetch = original;
  sessionStorage.clear();
  jest.clearAllMocks();
  window.history.replaceState(null, '', '/');
});

// Editing a saved provider exposes only applicable fields, removes activation
// eligibility, and requires a new secret if a credential registration changes.
test('edits provider-specific inputs and reloads a masked saved draft', async () => {
  const user = userEvent.setup();
  let saved = state;
  let body: Record<string, unknown> | undefined;
  requests(
    () => saved,
    (url, init) => {
      expect(url).toBe(endpoint + '/draft');
      expect(init.headers).toEqual(expect.objectContaining({ 'If-Match': '"1"', 'X-CSRF-Token': 'fixture' }));
      body = JSON.parse(String(init.body));
      saved = { ...state, revision: 2, draft: { ...draft, ...body, testStatus: 'untested', testAccount: '' } };
      return { ok: true, status: 204 } as Response;
    },
  );
  const view = render(
    <Providers>
      <AdministrationSettings />
    </Providers>,
  );
  expect(await screen.findByText(state.callbackUrl)).toBeVisible();
  expect(screen.getByText('Developer')).toBeVisible();
  expect(screen.getByLabelText('Client secret')).toHaveValue('');
  await user.click(screen.getByRole('radio', { name: 'Microsoft Entra' }));
  expect(screen.getByLabelText('Tenant ID')).toBeVisible();
  expect(screen.queryByLabelText('Issuer URL')).toBeNull();
  await user.click(screen.getByRole('radio', { name: 'Google Workspace' }));
  await user.type(screen.getByLabelText('Workspace domain'), 'team.example');
  expect(screen.queryByLabelText('Tenant ID')).toBeNull();
  await user.click(screen.getByRole('button', { name: 'Save draft' }));
  expect(screen.getByLabelText('Client secret')).toHaveFocus();
  expect(body).toBeUndefined();
  await user.type(screen.getByLabelText('Client secret'), 'fixture-secret');
  await user.click(screen.getByRole('button', { name: 'Save draft' }));
  await waitFor(() =>
    expect(body).toMatchObject({
      kind: 'google',
      domain: 'team.example',
      retainSecret: false,
      clientSecret: 'fixture-secret',
    }),
  );
  view.unmount();
  render(
    <Providers>
      <AdministrationSettings />
    </Providers>,
  );
  expect(await screen.findByLabelText('Workspace domain')).toHaveValue('team.example');
  expect(screen.getByLabelText('Client secret')).toHaveValue('');
  expect(screen.getByText('Untested')).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Verify local sign-in' })).toBeNull();
});

// A browser return must finalize the result under the original local session,
// refresh persisted state, and direct keyboard focus to the outcome.
test('completes the test once and focuses the returned result', async () => {
  window.history.replaceState(null, '', '/settings/?section=external&test=1');
  let complete = 0;
  requests(
    () => ({ ...state, draft: { ...draft, testStatus: complete ? 'passed' : 'testing' } }),
    (url, init) => {
      expect(url).toBe(endpoint + '/test/complete');
      expect(init.method).toBe('POST');
      expect(init.headers).toEqual(expect.objectContaining({ 'X-CSRF-Token': 'fixture' }));
      complete++;
      return { ok: true, status: 204 } as Response;
    },
  );
  render(
    <Providers>
      <AdministrationSettings />
    </Providers>,
  );
  await waitFor(() => expect(complete).toBe(1));
  const result = await screen.findByText('Test sign-in passed.');
  expect(result).toHaveFocus();
  expect(screen.getByRole('button', { name: 'Verify local sign-in' })).toBeEnabled();
});

// Approved external administrators may read saved settings but cannot start a privileged test.
test('preserves an actionable failure and hides local-only controls', async () => {
  requests(() => ({ ...state, canVerify: false, draft: { ...draft, testStatus: 'failed', testAccount: '' } }));
  render(
    <Providers>
      <AdministrationSettings />
    </Providers>,
  );
  expect(await screen.findByText('Failed')).toBeVisible();
  expect(screen.getByText(/callback registration/i)).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Test sign-in' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Verify local sign-in' })).toBeNull();
});

// Cancel is the safe default during an outage. A returned disable proof can
// affect only the currently active revision, even if an untested draft exists.
test('confirms offline disable with the active revision and preserves the draft', async () => {
  const user = userEvent.setup();
  const active = { ...draft, revision: 3, label: 'Old provider', testStatus: 'active' };
  let disabled = false;
  requests(
    () => ({
      ...state,
      generation: 4,
      revision: 8,
      active: disabled ? undefined : active,
      draft: { ...draft, testStatus: 'untested' },
    }),
    (url, init) => {
      expect(url).toBe(endpoint + '/disable');
      expect(init.headers).toEqual(expect.objectContaining({ 'If-Match': '"4"', 'X-CSRF-Token': 'fixture' }));
      expect(JSON.parse(String(init.body))).toEqual({ revision: 3, changeId: 'fixture-proof' });
      disabled = true;
      return { ok: true, status: 204 } as Response;
    },
  );
  window.sessionStorage.setItem(
    'shiftbox:external-change:admin',
    JSON.stringify({ operation: 'disable', generation: 4, revision: 3, changeId: 'fixture-proof' }),
  );
  window.history.replaceState(null, '', '/settings/?section=external&verified=1');
  render(
    <Providers>
      <AdministrationSettings />
    </Providers>,
  );
  await waitFor(() => expect(screen.getByRole('button', { name: 'Cancel' })).toHaveFocus());
  expect(disabled).toBe(false);
  await user.click(await screen.findByRole('button', { name: 'Disable external sign-in' }));
  expect(await screen.findByText('External sign-in disabled.')).toHaveFocus();
  expect(screen.getByText('Untested')).toBeVisible();
});

// Saving and testing must use the newly persisted revision without activating it.
test('copies the callback and saves and tests the exact draft in one action', async () => {
  const user = userEvent.setup();
  const writes: string[] = [];
  let revision = 1;
  requests(() => ({ ...state, revision, draft: { ...draft, testStatus: 'untested' } }), (url, init) => {
    writes.push(url);
    if (url.endsWith('/draft')) { revision++; return respond({}); }
    expect(init.headers).toMatchObject({ 'If-Match': '"2"' });
    return respond({ authorizationUrl: '/dex/auth?state=valid' });
  });
  render(<Providers><AdministrationSettings /></Providers>);
  await user.click(await screen.findByRole('button', { name: 'Copy callback URL' }));
  expect(await navigator.clipboard.readText()).toBe(state.callbackUrl);
  await user.type(screen.getByLabelText('Provider name'), ' updated');
  await user.click(screen.getByRole('button', { name: 'Save and test sign-in' }));
  await waitFor(() => expect(openBroker).toHaveBeenCalledWith(location.origin + '/dex/auth?state=valid'));
  expect(writes).toEqual([endpoint + '/draft', endpoint + '/test']);
});

// A configured deployment should not show an idle wizard or require a
// redundant confirmation before local proof. No disable write happens here.
test('summarizes an active provider and starts verification directly', async () => {
  const user = userEvent.setup();
  const writes: string[] = [];
  requests(() => ({ ...state, draft: undefined, active: { ...draft, revision: 3, testStatus: 'active' } }), url => {
    writes.push(url);
    return respond({ changeId: 'change', authorizationUrl: '/dex/auth/local?state=valid' });
  });
  render(<Providers><AdministrationSettings /></Providers>);
  expect(await screen.findByText('Active')).toBeVisible();
  expect(screen.queryByLabelText('Step 1, configure provider')).toBeNull();
  expect(screen.queryByLabelText('Client secret')).toBeNull();
  await user.click(screen.getByRole('button', { name: 'Edit provider' }));
  expect(screen.queryByText(/Reauthorization interval/i)).toBeNull();
  expect(screen.getByLabelText('Client ID')).toHaveValue('client');
  await user.click(screen.getByRole('button', { name: 'Cancel' }));
  await user.click(screen.getByRole('button', { name: 'Disable provider' }));
  await waitFor(() => expect(openBroker).toHaveBeenCalledWith(location.origin + '/dex/auth/local?state=valid#verify-settings'));
  expect(writes).toEqual([endpoint + '/verify']);
});

// A second administrator can replace the draft between save and refetch.
// Never send the first administrator to a provider they did not configure.
test('stops before testing when the saved draft has changed again', async () => {
  const user = userEvent.setup();
  let revision = 1;
  const writes: string[] = [];
  requests(() => ({ ...state, revision, draft: { ...draft, testStatus: 'untested' } }), url => {
    writes.push(url);
    revision += 2;
    return respond({});
  });
  render(<Providers><AdministrationSettings /></Providers>);
  await user.type(await screen.findByLabelText('Provider name'), ' updated');
  await user.click(screen.getByRole('button', { name: 'Save and test sign-in' }));
  expect(await screen.findByText(/review the saved draft before testing/i)).toHaveFocus();
  expect(writes).toEqual([endpoint + '/draft']);
  expect(openBroker).not.toHaveBeenCalled();
});

// Activation retains the saved credentials and resets the same revision to untested.
test('shows only the active summary until the administrator edits the retained registration', async () => {
  const user = userEvent.setup();
  requests(() => ({ ...state, active: { ...draft, revision: 1, testStatus: 'active' },
    draft: { ...draft, testStatus: 'untested', testAccount: '' } }));
  render(<Providers><AdministrationSettings /></Providers>);
  expect(await screen.findByText('Active')).toBeVisible();
  expect(screen.queryByLabelText('Step 2, test sign-in')).toBeNull();
  expect(screen.queryByText('Untested')).toBeNull();
  expect(screen.queryByLabelText('Client secret')).toBeNull();
  await user.click(screen.getByRole('button', { name: 'Edit provider' }));
  expect(screen.getByLabelText('Client ID')).toHaveValue('client');
  expect(screen.queryByText('Draft status')).toBeNull();
  await user.click(screen.getByRole('button', { name: 'Cancel' }));
  expect(screen.queryByLabelText('Client ID')).toBeNull();
});

// A newer draft still needs review even when only the secret changed.
test('keeps a newer replacement available without restarting the setup stepper', async () => {
  requests(() => ({ ...state, revision: 2, active: { ...draft, revision: 1, testStatus: 'active' } }));
  render(<Providers><AdministrationSettings /></Providers>);
  expect(await screen.findByText('Passed')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Verify local sign-in' })).toBeVisible();
  expect(screen.queryByLabelText('Step 3, activate provider')).toBeNull();
});
