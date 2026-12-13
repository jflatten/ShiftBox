import { createHash, randomBytes } from 'node:crypto';
import { expect, test } from '@playwright/test';

// Exercise the controller's local login redirect and return using a fresh tab
// and an eligible disposable account. No credential-bearing browser recordings.
const fixtureHost = new URL(process.env.SHIFTBOX_TEST_URL ?? 'https://localhost').hostname;
test.use({
  trace: 'off', screenshot: 'off', video: 'off',
  ignoreHTTPSErrors: ['127.0.0.1', 'localhost'].includes(fixtureHost),
});
for (const version of [1, 3, 4]) {
  const managed = version > 1;
  // Dex must resume the original approval intent for both callback transports.
  test(`signed-out ${managed ? 'managed v' + version : 'legacy'} pairing resumes for explicit approval`, async ({ page, baseURL }) => {
    const email = process.env.SHIFTBOX_HELPER_TEST_EMAIL;
    const password = process.env.SHIFTBOX_HELPER_TEST_PASSWORD;
    test.skip(!process.env.SHIFTBOX_TEST_URL || !email || !password, 'Supply a disposable controller and fixture login.');
    const origin = new URL(baseURL!).origin;
    let approvals = 0;
    page.on('request', request => {
      if (request.method() === 'POST' && request.url() === origin + '/api/v1/ssh/helper/approve') approvals++;
    });
    // A legacy request cancels in the browser and needs no live workstation listener.
    const search = new URLSearchParams({
      state: randomBytes(24).toString('base64url'),
      challenge: randomBytes(32).toString('base64url'),
      redirectUri: managed ? 'com.shiftbox.local-helper://pairing/callback' : 'http://127.0.0.1:54321/callback',
    });
    if (managed) {
      search.set('pairingVersion', String(version));
      if (version === 4) search.set('deviceName', 'Developer Mac');
      search.set('expiresAt', String(Math.floor(Date.now() / 1000) + 240));
    }
    await page.goto('/account/helper/?' + search);
    const signIn = page.getByRole('link', { name: 'Sign in', exact: true });
    await expect(signIn).toHaveAttribute('href', '/auth/login?return=helper#helper');
    await signIn.click();
    await page.getByLabel('Email', { exact: true }).fill(email!);
    await page.getByLabel('Password', { exact: true }).fill(password!);
    await page.getByRole('button', { name: 'Sign in', exact: true }).click();
    await expect(page).toHaveURL(origin + '/account/helper/?resume=1');
    const details = page.getByRole('region', { name: 'Pairing details' });
    await expect(details.getByText(email!, { exact: true })).toBeVisible();
    await expect(details.getByRole('button', { name: 'Pair helper' })).toBeEnabled();
    // A real ASWebAuthenticationSession owns the managed callback. This Chromium
    // fixture exercises Dex resume without dispatching a custom URL to the host.
    if (managed) {
      if (version === 4) await expect(details.getByText(/after you sign out/i)).toBeVisible();
      expect(approvals).toBe(0);
      return;
    }
    await details.getByRole('button', { name: 'Cancel' }).click();
    await expect(page.getByText('Pairing canceled', { exact: true })).toBeVisible();
    await page.reload();
    await expect(page.getByText(/Reopen ShiftBox Local Helper on this computer/)).toBeVisible();
    expect(approvals).toBe(0);
  });
}

// A real account grants a disposable Mac access, revokes it in the UI, and reloads the saved state.
test('revoking a paired helper persists and blocks its next native refresh', async ({ page, baseURL, browser, playwright }) => {
  const storage = process.env.SHIFTBOX_HELPER_TEST_STORAGE_STATE;
  const email = process.env.SHIFTBOX_HELPER_TEST_EMAIL;
  const password = process.env.SHIFTBOX_HELPER_TEST_PASSWORD;
  test.skip(!process.env.SHIFTBOX_TEST_URL || (!storage && (!email || !password)), 'Supply a disposable controller and fixture account.');
  const origin = new URL(baseURL!).origin;
  const context = storage ? await browser.newContext({ storageState: storage, ignoreHTTPSErrors: ['localhost', '127.0.0.1'].includes(fixtureHost) }) : page.context();
  const account = storage ? await context.newPage() : page;
  const endpoint = origin + '/api/v1/account/paired-helpers';
  const native = await playwright.request.newContext({ ignoreHTTPSErrors: ['localhost', '127.0.0.1'].includes(fixtureHost) });
  let deviceId: string | undefined;
  let csrfToken = '';
  try {
    await account.goto(origin + '/account/helper/');
    if (!storage) {
      await account.getByRole('link', { name: 'Sign in', exact: true }).click();
      await account.getByLabel('Email', { exact: true }).fill(email!);
      await account.getByLabel('Password', { exact: true }).fill(password!);
      await account.getByRole('button', { name: 'Sign in', exact: true }).click();
      await expect(account.getByRole('button', { name: 'User menu' })).toBeVisible();
    }
    const session = await context.request.get(origin + '/api/v1/session');
    expect(session.status()).toBe(200);
    csrfToken = (await session.json()).csrfToken;
    // Native proof and callback stay in the fixture; no external URL is dispatched on this host.
    const verifier = randomBytes(32).toString('base64url');
    const state = randomBytes(32).toString('base64url');
    const redirectUri = 'com.shiftbox.local-helper://pairing/callback';
    const deviceName = 'Checkout Mac ' + randomBytes(3).toString('hex');
    const approval = await context.request.post(origin + '/api/v1/ssh/helper/approve', {
      headers: { Origin: origin, 'X-CSRF-Token': csrfToken },
      data: { state, redirectUri, deviceName, pairingVersion: 4, challenge: createHash('sha256').update(verifier).digest('base64url') },
    });
    expect(approval.status()).toBe(200);
    const code = new URL((await approval.json()).callbackUrl).searchParams.get('code');
    const exchange = await native.post(origin + '/api/v1/ssh/helper/exchange', { data: { state, verifier, code, redirectUri } });
    expect(exchange.status()).toBe(200);
    const device = await exchange.json();
    deviceId = device.deviceId;

    await account.goto(origin + '/account/helper/#paired-helpers');
    const list = account.getByRole('region', { name: 'Paired Helpers' });
    const revoke = list.getByRole('button', { name: 'Revoke ' + deviceName, exact: true });
    await revoke.click();
    await account.getByRole('dialog', { name: 'Revoke ' + deviceName + '?' }).getByRole('button', { name: 'Revoke access' }).click();
    await expect(list.getByRole('status', { name: 'Revocation result' })).toContainText(deviceName);
    await account.reload();
    const result = await context.request.get(endpoint);
    expect(result.status()).toBe(200);
    expect((await result.json()).helpers.some((row: {id: string}) => row.id === deviceId)).toBe(false);
    await expect(list.getByRole('status', { name: '' })).toHaveCount(0);
    await expect(revoke).toHaveCount(0);
    const denied = await native.post(origin + '/api/v1/ssh/helper/refresh', {
      data: { refreshToken: device.refreshToken, nextRefreshToken: randomBytes(32).toString('base64url') },
    });
    expect(denied.status()).toBe(401);
    deviceId = undefined;
  } finally {
    if (deviceId) await context.request.delete(endpoint + '/' + encodeURIComponent(deviceId), { headers: { Origin: origin, 'X-CSRF-Token': csrfToken } });
    await native.dispose();
    if (storage) await context.close();
  }
});
