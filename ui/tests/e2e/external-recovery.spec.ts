import { expect, test } from '@playwright/test';
import { enterLocalCredentials } from './external-fixture';

const env = process.env;
const endpoint = '/api/v1/admin/identity/external';
test.use({ channel: 'chrome', trace: 'off', video: 'off', screenshot: 'off', ignoreHTTPSErrors: true });
test.skip(
  !env.SHIFTBOX_TEST_URL ||
    !env.SHIFTBOX_TEST_OIDC_ISSUER ||
    !env.SHIFTBOX_TEST_ADMIN_EMAIL ||
    !env.SHIFTBOX_TEST_ADMIN_PASSWORD,
  'Supply a disposable controller and separate-site OIDC fixture with an active provider.',
);
test.skip(({ browserName }) => browserName !== 'chromium', 'Exercise the disposable installation once.');

// A saved replacement cannot interrupt the working provider. An outage cannot
// interrupt local administrator verification, cancellation or offline disablement.
test('rotates the active provider and disables it during an upstream outage', async ({
  page,
  browser,
  baseURL,
  playwright,
}) => {
  test.setTimeout(120000);
  const issuer = new URL(env.SHIFTBOX_TEST_OIDC_ISSUER!);
  const origin = new URL(baseURL!).origin;
  if (![new URL(origin).hostname, issuer.hostname].every((host) => ['localhost', '127.0.0.1'].includes(host)))
    throw new Error('Use the disposable local fixture.');
  const fixture = await playwright.request.newContext({ baseURL: issuer.origin, ignoreHTTPSErrors: true });
  const fresh = await browser.newContext({ baseURL, ignoreHTTPSErrors: true });
  const verify = () =>
    enterLocalCredentials(
      page,
      env.SHIFTBOX_TEST_ADMIN_EMAIL!,
      env.SHIFTBOX_TEST_ADMIN_PASSWORD!,
      env.SHIFTBOX_TEST_ADMIN_TOTP_SECRET,
    );
  try {
    await page.goto('/auth/login');
    await verify();
    await page.goto('/settings/?section=external');
    const initial = await (await page.request.get(endpoint)).json();
    expect(initial.active?.kind).toBe('oidc');
    const people = await (await page.request.get('/api/v1/admin/users')).json();
    const active = page.getByRole('region', { name: 'Active provider' });
    await expect(active.getByText(initial.active.label, { exact: true })).toBeVisible();
    const next = initial.active.label === 'Rotated SSO' ? 'Updated SSO' : 'Rotated SSO';
    await page.getByRole('button', { name: 'Edit provider' }).press('Enter');
    await page.getByLabel('Provider name').fill(next);
    await page.getByLabel('Client secret').fill(env.SHIFTBOX_TEST_OIDC_CLIENT_SECRET ?? 'fixture');
    await page.getByRole('button', { name: 'Save and test sign-in' }).press('Enter');
    expect((await (await page.request.get('/auth/options')).json()).label).toBe(initial.active.label);
    await expect(page.getByText('Test sign-in passed.')).toBeFocused();
    await page.getByRole('button', { name: 'Verify local sign-in' }).press('Enter');
    await verify();
    await expect(page.getByText(/external sessions.*workspace connections/i)).toBeVisible();
    await page.getByRole('button', { name: 'Replace provider', exact: true }).press('Enter');
    await expect(active.getByText(next, { exact: true })).toBeVisible();
    const publicPage = await fresh.newPage();
    await publicPage.goto('/');
    await expect(publicPage.getByRole('link', { name: 'Continue with ' + next })).toBeVisible();

    expect((await fixture.put('/fixture/availability', { data: { available: false } })).ok()).toBe(true);
    await page.reload();
    await page.getByRole('button', { name: 'Disable provider' }).press('Enter');
    await verify();
    const dialog = page.getByRole('dialog', { name: 'Disable external sign-in?' });
    await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused();
    await dialog.getByRole('button', { name: 'Cancel' }).press('Enter');
    expect((await (await page.request.get('/auth/options')).json()).label).toBe(next);
    await page.getByRole('button', { name: 'Disable provider' }).press('Enter');
    await verify();
    await expect(dialog.getByText(/external sessions.*workspace connections/i)).toBeVisible();
    await dialog.getByRole('button', { name: 'Disable external sign-in', exact: true }).press('Enter');
    await expect(page.getByText('External sign-in disabled.')).toBeFocused();
    await page.reload();
    await expect(active).toHaveCount(0);
    expect((await page.request.get('/api/v1/session')).status()).toBe(200);
    expect(
      JSON.stringify(await (await page.request.get('/api/v1/admin/users')).json()) === JSON.stringify(people),
    ).toBe(true);
    await publicPage.reload();
    await expect(publicPage.getByLabel('Password', {exact: true})).toBeVisible();
    await expect(publicPage.getByRole('link', { name: 'Continue with ' + next })).toHaveCount(0);
    // Prove a new local session works while the upstream is still offline.
    await enterLocalCredentials(
      publicPage,
      env.SHIFTBOX_TEST_ADMIN_EMAIL!,
      env.SHIFTBOX_TEST_ADMIN_PASSWORD!,
      env.SHIFTBOX_TEST_ADMIN_TOTP_SECRET,
    );
    expect((await (await fresh.request.get('/api/v1/session')).json()).authMethod).toBe('local');
  } finally {
    await fixture.put('/fixture/availability', { data: { available: true } });
    await Promise.all([fixture.dispose(), fresh.close()]);
  }
});
