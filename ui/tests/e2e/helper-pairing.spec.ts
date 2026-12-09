import { randomBytes } from 'node:crypto';
import { expect, test } from '@playwright/test';

// Exercise the controller's local login redirect and return using a fresh tab
// and an eligible disposable account. No credential-bearing browser recordings.
const fixtureHost = new URL(process.env.SHIFTBOX_TEST_URL ?? 'https://localhost').hostname;
test.use({
  trace: 'off', screenshot: 'off', video: 'off',
  ignoreHTTPSErrors: ['127.0.0.1', 'localhost'].includes(fixtureHost),
});
for (const managed of [false, true]) {
  // Dex must resume the original approval intent for both callback transports.
  test(`signed-out ${managed ? 'managed' : 'legacy'} pairing resumes for explicit approval`, async ({ page, baseURL }) => {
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
      search.set('pairingVersion', '3');
      search.set('expiresAt', String(Math.floor(Date.now() / 1000) + 240));
    }
    await page.goto('/account/helper/?' + search);
    const signIn = page.getByRole('link', { name: 'Sign in', exact: true });
    await expect(signIn).toHaveAttribute('href', '/auth/login?return=helper');
    await signIn.click();
    await page.getByLabel('Email', { exact: true }).fill(email!);
    await page.getByLabel('Password', { exact: true }).fill(password!);
    await page.getByRole('button', { name: 'Log in', exact: true }).click();
    await expect(page).toHaveURL(origin + '/account/helper/?resume=1');
    const details = page.getByRole('region', { name: 'Pairing details' });
    await expect(details.getByText(email!, { exact: true })).toBeVisible();
    await expect(details.getByRole('button', { name: 'Pair helper' })).toBeEnabled();
    // A real ASWebAuthenticationSession owns the managed callback. This Chromium
    // fixture exercises Dex resume without dispatching a custom URL to the host.
    if (managed) {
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
