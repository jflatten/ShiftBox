import { enterLocalCredentials } from './external-fixture';
import { expect, test } from '@playwright/test';

const env = process.env;
const endpoint = '/api/v1/admin/identity/external';
const sessionCookie = '__Host-shiftbox_session';
const configured =
  env.SHIFTBOX_TEST_URL &&
  env.SHIFTBOX_TEST_OIDC_ISSUER &&
  env.SHIFTBOX_TEST_ADMIN_EMAIL &&
  env.SHIFTBOX_TEST_ADMIN_PASSWORD &&
  env.SHIFTBOX_TEST_MEMBER_EMAIL &&
  env.SHIFTBOX_TEST_MEMBER_PASSWORD;

test.use({ channel: 'chrome', trace: 'off', screenshot: 'off', video: 'off', ignoreHTTPSErrors: true });
test.skip(!configured, 'Supply a disposable HTTPS controller, separate-site issuer, local administrator and member.');
test.skip(({ browserName }) => browserName !== 'chromium', 'Run the disposable cross-site fixture once.');

// Exercise the real Dex browser proxy, original-session completion, restricted
// admin actions, and activation from saved state on a disposable installation.
test('tests a separate-site provider and activates only the verified draft', async ({ page, browser, baseURL }) => {
  test.setTimeout(120000);
  const origin = new URL(baseURL!).origin;
  const issuer = new URL(env.SHIFTBOX_TEST_OIDC_ISSUER!);
  const local = ['127.0.0.1', 'localhost'];
  if (
    !local.includes(new URL(origin).hostname) ||
    !local.includes(issuer.hostname) ||
    issuer.hostname === new URL(origin).hostname
  ) {
    throw new Error('Use two different loopback hostnames to exercise cross-site cookie behavior.');
  }
  const member = await browser.newContext({ baseURL, ignoreHTTPSErrors: true });
  const secondAdmin = await browser.newContext({ baseURL, ignoreHTTPSErrors: true });
  const fresh = await browser.newContext({ baseURL, ignoreHTTPSErrors: true });
  try {
    await page.goto('/auth/login');
    await enterLocalCredentials(
      page,
      env.SHIFTBOX_TEST_ADMIN_EMAIL!,
      env.SHIFTBOX_TEST_ADMIN_PASSWORD!,
      env.SHIFTBOX_TEST_ADMIN_TOTP_SECRET,
    );
    await page.goto('/settings/?section=external');
    const session = await (await page.request.get('/api/v1/session')).json();
    expect(session.user.role).toBe('administrator');
    const initial = await (await page.request.get(endpoint)).json();
    expect(initial.active ?? null).toBeNull();
    const peopleBefore = await (await page.request.get('/api/v1/admin/users')).json();

    const memberPage = await member.newPage();
    await memberPage.goto('/auth/login');
    await enterLocalCredentials(
      memberPage,
      env.SHIFTBOX_TEST_MEMBER_EMAIL!,
      env.SHIFTBOX_TEST_MEMBER_PASSWORD!,
      env.SHIFTBOX_TEST_MEMBER_TOTP_SECRET,
    );
    await memberPage.goto('/settings/?section=external');
    await expect(memberPage.getByText('Administrator access required.')).toBeVisible();
    const memberSession = await (await member.request.get('/api/v1/session')).json();
    expect((await member.request.get(endpoint)).status()).toBe(403);
    expect(
      (
        await member.request.put(endpoint + '/draft', {
          headers: { Origin: origin, 'X-CSRF-Token': memberSession.csrfToken, 'If-Match': '"0"' },
          data: {},
        })
      ).status(),
    ).toBe(403);

    await page.getByRole('radio', { name: 'Generic OpenID Connect' }).check();
    await page.getByLabel('Provider name').fill('Fixture SSO');
    await page.getByLabel('Issuer URL').fill(issuer.href.replace(/\/$/, ''));
    await page.getByLabel('Client ID').fill('upstream-client');
    await page.getByLabel('Client secret').fill(env.SHIFTBOX_TEST_OIDC_CLIENT_SECRET ?? 'fixture');
    await page.getByRole('button', { name: 'Save draft' }).press('Enter');
    await expect(page.getByText('Untested', { exact: true })).toBeVisible();
    await page.reload();
    await expect(page.getByLabel('Provider name')).toHaveValue('Fixture SSO');
    await expect(page.getByLabel('Client secret')).toHaveValue('');
    const publicPage = await fresh.newPage();
    await publicPage.goto('/');
    await expect(publicPage.getByRole('link', { name: 'Continue with Fixture SSO' })).toHaveCount(0);

    const otherPage = await secondAdmin.newPage();
    await otherPage.goto('/auth/login');
    await enterLocalCredentials(
      otherPage,
      env.SHIFTBOX_TEST_ADMIN_EMAIL!,
      env.SHIFTBOX_TEST_ADMIN_PASSWORD!,
      env.SHIFTBOX_TEST_ADMIN_TOTP_SECRET,
    );
    const otherSession = await (await secondAdmin.request.get('/api/v1/session')).json();
    expect(otherSession.user.id === session.user.id && otherSession.csrfToken !== session.csrfToken).toBe(true);

    // Observe cookie presence only; authentication material must never reach diagnostics.
    let strictCookieOnCallback: boolean | undefined;
    let brokerCallback = false;
    page.on('request', async (request) => {
      const url = new URL(request.url());
      if (url.origin !== origin) return;
      if (url.pathname === '/dex/callback')
        strictCookieOnCallback = ((await request.headerValue('cookie')) ?? '').includes(sessionCookie + '=');
      if (url.pathname === '/auth/callback') brokerCallback = true;
    });
    let wrongSessionStatus = 0;
    await page.route('**' + endpoint + '/test/complete', async (route) => {
      // Even a second authenticated session for the same administrator cannot finalize this test.
      wrongSessionStatus = (
        await secondAdmin.request.post(endpoint + '/test/complete', {
          headers: { Origin: origin, 'X-CSRF-Token': otherSession.csrfToken },
          data: {},
        })
      ).status();
      await route.continue();
    });
    await page.getByRole('button', { name: 'Test sign-in', exact: true }).press('Enter');
    await expect(page.getByText('Test sign-in passed.')).toBeFocused();
    expect(strictCookieOnCallback).toBe(false);
    expect(brokerCallback).toBe(true);
    expect(wrongSessionStatus).toBeGreaterThanOrEqual(400);
    expect(
      (
        await page.request.post(endpoint + '/test/complete', {
          headers: { Origin: origin, 'X-CSRF-Token': session.csrfToken },
          data: {},
        })
      ).status(),
    ).toBeGreaterThanOrEqual(400);
    const sameSession = await (await page.request.get('/api/v1/session')).json();
    expect(sameSession.user.id === session.user.id && sameSession.csrfToken === session.csrfToken).toBe(true);
    expect(
      JSON.stringify(await (await page.request.get('/api/v1/admin/users')).json()) === JSON.stringify(peopleBefore),
    ).toBe(true);
    await page.getByRole('button', { name: 'Verify local sign-in' }).press('Enter');
    await expect(page.getByRole('heading', { name: 'Verify local sign-in' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Cancel and return to Settings' })).toHaveAttribute('href', '/settings/?section=external');
    await expect(page.getByText('Other login options')).toHaveCount(0);
    await enterLocalCredentials(
      page,
      env.SHIFTBOX_TEST_ADMIN_EMAIL!,
      env.SHIFTBOX_TEST_ADMIN_PASSWORD!,
      env.SHIFTBOX_TEST_ADMIN_TOTP_SECRET,
    );
    await page.getByRole('button', { name: 'Activate provider', exact: true }).press('Enter');
    await expect(page.getByText('Active', { exact: true }).first()).toBeVisible();
    await page.reload();
    await expect(page.getByText('Active', { exact: true }).first()).toBeVisible();
    await publicPage.reload();
    await expect(publicPage.getByLabel('Password', {exact: true})).toBeVisible();
    await expect(publicPage.getByRole('link', { name: 'Continue with Fixture SSO' })).toHaveAttribute(
      'href',
      '/auth/external',
    );
    // After signing out, users must still have both sign-in methods.
    await page.getByRole('button', { name: 'User menu' }).click();
    await page.getByRole('menuitem', { name: 'Sign out' }).click();
    await expect(page.getByRole('link', { name: 'Continue with Fixture SSO' })).toBeVisible();
    await expect(page.getByLabel('Password', {exact: true})).toBeVisible();
  } finally {
    await Promise.all([member.close(), fresh.close(), secondAdmin.close()]);
  }
});
