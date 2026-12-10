import { act, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Providers } from '../../providers';
import { LocalHelper } from './helper';

const request = {
  state: 's'.repeat(32),
  challenge: 'A'.repeat(43),
  redirectUri: 'http://127.0.0.1:43210/callback',
};
const query = new URLSearchParams(request).toString();
const callback = request.redirectUri + '?' + new URLSearchParams({ code: 'A'.repeat(43), state: request.state });
const current = {
  user: { id: 'account', role: 'member', displayName: 'Alex Developer', primaryEmail: 'alex@example.test' },
  mode: 'normal', installationState: 'active', permissions: ['workspace.list'], csrfToken: 'fixture-csrf',
  expiresAt: '2029-01-01T00:00:00Z',
};

const originalFetch = globalThis.fetch;
function browserProperty(name: string, value: unknown) {
  const original = Object.getOwnPropertyDescriptor(navigator, name);
  Object.defineProperty(navigator, name, { configurable: true, value });
  return () => {
    if (original) Object.defineProperty(navigator, name, original);
    else Reflect.deleteProperty(navigator, name);
  };
}
const restoreBrowser: (() => void)[] = [];
afterEach(() => {
  globalThis.fetch = originalFetch;
  window.sessionStorage.clear();
  window.history.replaceState(null, "", "/");
  for (const restore of restoreBrowser.splice(0).reverse()) restore();
  jest.restoreAllMocks();
});

function renderHelper(search = '', onReturn = jest.fn()) {
  render(<Providers><LocalHelper query={search} onReturn={onReturn} /></Providers>);
  return onReturn;
}

function json(body: unknown, status = 200) {
  return { ok: status < 400, status, json: async () => body, headers: { get: () => "application/json" } } as unknown as Response;
}

// The first-install download guides a standard user through Installer and deliberate first pairing.
test('offers the internal macOS artifact to the signed-in account', async () => {
  restoreBrowser.push(browserProperty('platform', 'MacIntel'));
  globalThis.fetch = jest.fn(async url => json(url === '/api/v1/account/paired-helpers' ? { helpers: [] } : current));
  renderHelper();
  expect(await screen.findByRole('heading', { name: 'Install Local Helper' })).toBeVisible();
  const download = await screen.findByRole('link', { name: 'Download for macOS' });
  expect(download).toHaveAttribute('href', '/api/v1/ssh/helper/download');
  expect(screen.getByText(/open the.+\.pkg/i)).toBeVisible();
  expect(screen.queryByText(/drag.+disk image/i)).not.toBeInTheDocument();
  expect(screen.getByText(/open ShiftBox Local Helper.+Connect/i)).toBeVisible();
  expect(screen.getByText(/Later.+Pair Helper/i)).toBeVisible();
});

// Windows receives a specific installer only when both architecture and bitness are known.
test.each([['arm', 'arm64'], ['x86', 'x64']])('selects the Windows download from %s 64-bit hints', async (architecture, suffix) => {
  restoreBrowser.push(browserProperty('userAgentData', { platform: 'Windows',
    getHighEntropyValues: async () => ({ architecture, bitness: '64' }) }));
  globalThis.fetch = jest.fn(async url => json(url === '/api/v1/account/paired-helpers' ? { helpers: [] } : current));
  renderHelper();
  const link = await screen.findByRole('link', { name: /Download for Windows 11/ });
  expect(link).toHaveAttribute('href', '/api/v1/ssh/helper/download?target=windows-' + suffix);
  // A successful installation starts the runner without a manual launch.
  expect(screen.getByText(/Setup starts ShiftBox Local Helper automatically/)).toBeVisible();
});

// Withheld architecture requires an explicit choice, and a late hint cannot undo a keyboard selection.
test('retains the manually selected download when Windows hints arrive late', async () => {
  let resolve!: (value: { architecture: string; bitness: string }) => void;
  const hints = new Promise(r => { resolve = r; });
  restoreBrowser.push(browserProperty('userAgentData', { platform: 'Windows', getHighEntropyValues: () => hints }));
  globalThis.fetch = jest.fn(async url => json(url === '/api/v1/account/paired-helpers' ? { helpers: [] } : current));
  const user = userEvent.setup();
  renderHelper();
  expect(await screen.findByRole('combobox', { name: 'Windows architecture' })).toHaveValue('');
  expect(screen.getByText(/Settings → System → About → System type/)).toBeVisible();
  expect(screen.queryByRole('link', { name: /Download for/ })).toBeNull();
  const more = screen.getByRole('button', { name: 'Other downloads' });
  more.focus();
  await user.keyboard('{Enter}');
  expect(more).toHaveAttribute('aria-expanded', 'true');
  await user.selectOptions(screen.getByRole('combobox', { name: 'Download platform' }), 'macos');
  await act(async () => resolve({ architecture: 'arm', bitness: '64' }));
  expect(screen.getByRole('link', { name: 'Download for macOS' })).toBeVisible();
  expect(screen.getByText(/your Applications folder/i)).toBeVisible();
  expect(screen.getByText(/Later.+Pair Helper/i)).toBeVisible();
  expect(fetch).not.toHaveBeenCalledWith(expect.stringContaining('/helper/download'), expect.anything());
  expect(screen.getByRole('combobox', { name: 'Download platform' })).toHaveValue('macos');
});

// iPad desktop mode may report MacIntel, but must offer all platforms and a manual copy fallback.
test('offers all downloads on mobile and keeps the URL visible when copying fails', async () => {
  restoreBrowser.push(browserProperty('platform', 'MacIntel'), browserProperty('maxTouchPoints', 5));
  globalThis.fetch = jest.fn(async url => json(url === '/api/v1/account/paired-helpers' ? { helpers: [] } : current));
  const user = userEvent.setup();
  jest.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error('Clipboard unavailable'));
  renderHelper();
  const selector = await screen.findByRole('combobox', { name: 'Download platform' });
  expect(selector).toHaveValue('');
  for (const name of ['Windows 11 (x64)', 'Windows 11 (ARM64)', 'macOS']) {
    expect(within(selector).getByRole('option', { name })).toBeInTheDocument();
  }
  await user.click(screen.getByRole('button', { name: 'Copy URL' }));
  expect(screen.getByText(/copy the address manually/i)).toBeVisible();
  expect(screen.getByText(window.location.origin)).toBeVisible();
});

// An asset-free controller returns a recoverable inline error only after the user requests the file.
test('shows a missing download after an explicit click', async () => {
  restoreBrowser.push(browserProperty('platform', 'MacIntel'));
  globalThis.fetch = jest.fn(async url => url === '/api/v1/session' ? json(current) : json({}, 404));
  renderHelper();
  await userEvent.setup().click(await screen.findByRole('link', { name: 'Download for macOS' }));
  expect(await screen.findByText(/macOS download is unavailable/i)).toBeVisible();
});

// Pairing presents the account and installation before the keyboard submits the bound request.
test('approves the exact loopback request with the signed-in account and redirects to the local helper', async () => {
  globalThis.fetch = jest.fn(async (url) => url === '/api/v1/session' ? json(current) : json({ callbackUrl: callback }));
  const redirect = renderHelper(query);
  const details = await screen.findByRole('region', { name: 'Pairing details' });
  expect(within(details).getByText('alex@example.test')).toBeVisible();
  expect(within(details).getByText(window.location.origin)).toBeVisible();

  const approve = screen.getByRole('button', { name: 'Pair helper' });
  approve.focus();
  await userEvent.setup().keyboard('{Enter}');
  expect(fetch).toHaveBeenCalledWith('/api/v1/ssh/helper/approve', expect.objectContaining({
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': 'fixture-csrf' },
    body: JSON.stringify(request),
  }));
  expect(await screen.findByText('Approval sent')).toBeVisible();
  expect(redirect).toHaveBeenCalledWith(callback);
});

// The controller can encode the same fields differently. Only the verified code and state go back to the helper.
test('constructs the helper return from the verified approval fields', async () => {
  const responseURL = request.redirectUri + '?state=' + request.state + '&code=' + '%41'.repeat(43);
  globalThis.fetch = jest.fn(async url => url === '/api/v1/session' ? json(current) : json({ callbackUrl: responseURL }));
  const redirect = renderHelper(query);
  await userEvent.setup().click(await screen.findByRole('button', { name: 'Pair helper' }));
  expect(await screen.findByText('Approval sent')).toBeVisible();
  expect(redirect).toHaveBeenCalledWith(callback);
});

// A substituted callback leaves the browser on ShiftBox with an actionable error.
test('refuses a returned callback at a different local port', async () => {
  globalThis.fetch = jest.fn(async (url) => url === '/api/v1/session' ? json(current) :
    json({ callbackUrl: callback.replace('43210', '43211') }));
  const redirect = renderHelper(query);
  await userEvent.setup().click(await screen.findByRole('button', { name: 'Pair helper' }));
  expect(await screen.findByText('Reopen ShiftBox Local Helper on this computer to restart pairing.')).toBeVisible();
  expect(redirect).not.toHaveBeenCalled();
});

// An incomplete or externally directed request cannot surface an approval action.
test('rejects a non-loopback request before approval', async () => {
  globalThis.fetch = jest.fn().mockResolvedValue(json(current));
  renderHelper(new URLSearchParams({ ...request, redirectUri: 'https://external.example.test/callback' }).toString());
  expect(await screen.findByText('Reopen ShiftBox Local Helper on this computer to restart pairing.')).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Pair helper' })).not.toBeInTheDocument();
});

// A declined native request returns only its state. Legacy helpers time out locally.
test.each([1, 2])('cancels version %i without granting approval', async version => {
  globalThis.fetch = jest.fn().mockResolvedValue(json(current));
  const suffix = version === 2 ? '&pairingVersion=2&expiresAt=' + (Math.floor(Date.now() / 1000) + 240) : '';
  const redirect = renderHelper(query + suffix);
  await userEvent.setup().click(await screen.findByRole('button', { name: 'Cancel' }));
  expect(await screen.findByText('Pairing canceled')).toBeVisible();
  expect(fetch).not.toHaveBeenCalledWith('/api/v1/ssh/helper/approve', expect.anything());
  if (version === 2) expect(redirect).toHaveBeenCalledWith(request.redirectUri + '?state=' + request.state + '&error=access_denied');
  else expect(redirect).not.toHaveBeenCalled();
});

// After sign-in, macOS handles the callback for either explicit decision. A wrong state stays on the controller.
test.each(['approve', 'cancel', 'wrong state'])('completes a managed pairing session after %s', async decision => {
  const redirectUri = 'com.shiftbox.local-helper://pairing/callback';
  const fields = { ...request, redirectUri, pairingVersion: '3', expiresAt: String(Math.floor(Date.now() / 1000) + 240) };
  const approved = redirectUri + '?' + new URLSearchParams({ code: 'A'.repeat(43), state: request.state });
  globalThis.fetch = jest.fn(async url => url === '/api/v1/session' ? json(current) :
    json({ callbackUrl: decision === 'wrong state' ? approved.replace(request.state, 'x'.repeat(32)) : approved }));
  const redirect = renderHelper(new URLSearchParams(fields).toString());
  const details = await screen.findByRole('region', { name: 'Pairing details' });
  expect(redirect).not.toHaveBeenCalled();
  await userEvent.setup().click(within(details).getByRole('button', { name: decision === 'cancel' ? 'Cancel' : 'Pair helper' }));
  if (decision === 'wrong state') {
    expect(await screen.findByText(/Reopen ShiftBox Local Helper/)).toBeVisible();
    expect(redirect).not.toHaveBeenCalled();
  } else if (decision === 'cancel') {
    expect(redirect).toHaveBeenCalledWith(redirectUri + '?state=' + request.state + '&error=access_denied');
    expect(fetch).not.toHaveBeenCalledWith('/api/v1/ssh/helper/approve', expect.anything());
  } else {
    expect(redirect).toHaveBeenCalledWith(approved);
    expect(fetch).toHaveBeenCalledWith('/api/v1/ssh/helper/approve', expect.objectContaining({
      body: JSON.stringify({ ...request, redirectUri, pairingVersion: 3 }),
    }));
  }
});

// A durable pairing names the Mac and explains persistent access before sending explicit consent.
test('approves durable access for the displayed Mac', async () => {
  const redirectUri = 'com.shiftbox.local-helper://pairing/callback';
  const deviceName = 'Alex’s Mac';
  const fields = { ...request, redirectUri, pairingVersion: '4', deviceName, expiresAt: String(Math.floor(Date.now() / 1000) + 240) };
  const approved = redirectUri + '?' + new URLSearchParams({ code: 'A'.repeat(43), state: request.state });
  globalThis.fetch = jest.fn(async url => url === '/api/v1/session' ? json(current) : json({ callbackUrl: approved }));
  const redirect = renderHelper(new URLSearchParams(fields).toString());
  const details = await screen.findByRole('region', { name: 'Pairing details' });
  expect(within(details).getByText(deviceName)).toBeVisible();
  expect(within(details).getByText(/after you sign out/i)).toBeVisible();
  await userEvent.setup().click(within(details).getByRole('button', { name: 'Pair helper' }));
  expect(await screen.findByText('Approval sent')).toBeVisible();
  const [, init] = jest.mocked(fetch).mock.calls.find(([url]) => url === '/api/v1/ssh/helper/approve')!;
  expect(JSON.parse(String(init?.body))).toEqual({ ...request, redirectUri, pairingVersion: 4, deviceName });
  expect(redirect).toHaveBeenCalledWith(approved);
});

// Revoking a named device requires confirmation, posts CSRF, and reloads the account's saved list.
test('revokes only the selected Mac and preserves that result after reloading', async () => {
  const user = userEvent.setup();
  const route = '/api/v1/account/paired-helpers';
  const timestamps = { createdAt: '2026-12-01T09:00:00Z', lastUsedAt: '2026-12-10T12:30:00Z' };
  let devices = [
    { id: 'one', name: 'Office Mac', ...timestamps }, { id: 'two', name: 'Travel Mac', ...timestamps },
  ];
  globalThis.fetch = jest.fn(async (url, init) => {
    if (url === route) return json({ helpers: devices });
    if (url === route + '/two' && init?.method === 'DELETE') {
      devices = devices.filter(device => device.id !== 'two');
      return json(null, 204);
    }
    return json(current);
  });
  const first = render(<Providers><LocalHelper query="" /></Providers>);
  const revoke = await screen.findByRole('button', { name: 'Revoke Travel Mac' });
  await user.click(revoke);
  const dialog = await screen.findByRole('dialog', { name: 'Revoke Travel Mac?' });
  await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
  expect(devices).toHaveLength(2);
  await user.click(revoke);
  await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Revoke access' }));
  expect(await screen.findByRole('status', { name: 'Revocation result' })).toHaveTextContent('Travel Mac');
  expect(fetch).toHaveBeenCalledWith(route + '/two', expect.objectContaining({ method: 'DELETE',
    headers: expect.objectContaining({ 'X-CSRF-Token': 'fixture-csrf' }) }));
  first.unmount();
  renderHelper();
  expect(await screen.findByRole('button', { name: 'Revoke Office Mac' })).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Revoke Travel Mac' })).toBeNull();
});
