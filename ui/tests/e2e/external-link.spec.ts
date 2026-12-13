import { expect, test } from '@playwright/test';
import { enterLocalCredentials } from './external-fixture';

const env = process.env;
test.use({ channel: 'chrome', trace: 'off', screenshot: 'off', video: 'off', ignoreHTTPSErrors: true });
test.skip(
  !env.SHIFTBOX_TEST_URL ||
    !env.SHIFTBOX_TEST_OIDC_ISSUER ||
    !env.SHIFTBOX_TEST_ADMIN_EMAIL ||
    !env.SHIFTBOX_TEST_ADMIN_PASSWORD ||
    !env.SHIFTBOX_TEST_MEMBER_EMAIL,
  'Supply the disposable controller, issuer and seeded administrator/member accounts.',
);
test.skip(({ browserName }) => browserName !== 'chromium', 'Exercise the disposable installation once.');

// Qualify both review paths against matching contact addresses, including
// an interrupted administrator verification and repeat sign-in as each owner.
test('links two reviewed identities and preserves member and administrator accounts', async ({
  page,
  browser,
  playwright,
  baseURL,
}) => {
  test.setTimeout(120000);
  const issuer = new URL(env.SHIFTBOX_TEST_OIDC_ISSUER!);
  if (![issuer.hostname, new URL(baseURL!).hostname].every((host) => ['127.0.0.1', 'localhost'].includes(host)))
    throw new Error('Use the disposable local fixture.');
  const fixture = await playwright.request.newContext({ baseURL: issuer.origin, ignoreHTTPSErrors: true });
  try {
    await page.goto('/auth/login');
    await enterLocalCredentials(
      page,
      env.SHIFTBOX_TEST_ADMIN_EMAIL!,
      env.SHIFTBOX_TEST_ADMIN_PASSWORD!,
      env.SHIFTBOX_TEST_ADMIN_TOTP_SECRET,
    );
    for (const role of ['member', 'administrator'] as const) {
      const email = role === 'member' ? env.SHIFTBOX_TEST_MEMBER_EMAIL! : env.SHIFTBOX_TEST_ADMIN_EMAIL!;
      const target = (
        (await (await page.request.get('/api/v1/admin/users')).json()) as {
          id: string;
          role: string;
          membershipState: string;
          primaryEmail?: string;
        }[]
      ).find((u) => u.primaryEmail === email && u.role === role && u.membershipState === 'active');
      expect(!!target).toBe(true);
      expect(
        (
          await fixture.put('/fixture/profile', { data: { subject: 'link-' + role, name: 'Incoming ' + role, email } })
        ).ok(),
      ).toBe(true);
      const guest = await browser.newContext({ baseURL, ignoreHTTPSErrors: true });
      try {
        const external = await guest.newPage();
        await external.goto('/auth/external');
        expect((await guest.request.get('/api/v1/session')).status()).toBe(401);
        await page.goto('/users/');
        await page.getByRole('combobox', { name: 'Filter by status' }).selectOption('pending');
        const row = page.getByRole('row').filter({ hasText: email });
        await row.getByRole('button', { name: /Actions for/ }).click();
        await page.getByRole('menuitem', { name: 'Approve account' }).click();
        await page.getByRole('button', { name: 'Link to existing account' }).click();
        const dialog = page.getByRole('dialog', { name: 'Link external identity' });
        const select = dialog.getByLabel('Existing account');
        await expect(select).toHaveValue('');
        await select.selectOption(target!.id);
        if (role === 'administrator') {
          await dialog.getByRole('button', { name: 'Verify local sign-in' }).press('Enter');
          await enterLocalCredentials(page, env.SHIFTBOX_TEST_ADMIN_EMAIL!, 'incorrect-fixture-password');
          await expect(page.getByText(/incorrect email or password/i)).toBeVisible();
          await page.goto('/users/?review=link');
          await expect(dialog.getByText(/verification did not finish/i)).toBeVisible();
          await dialog.getByRole('button', { name: 'Verify local sign-in' }).press('Enter');
          await enterLocalCredentials(
            page,
            env.SHIFTBOX_TEST_ADMIN_EMAIL!,
            env.SHIFTBOX_TEST_ADMIN_PASSWORD!,
            env.SHIFTBOX_TEST_ADMIN_TOTP_SECRET,
          );
        }
        await dialog.getByRole('button', { name: 'Confirm link' }).press('Enter');
        await expect(page.getByText(/^Identity linked to /)).toBeVisible();
        await page.reload();
        await page.getByRole('combobox', { name: 'Filter by status' }).selectOption('pending');
        await expect(page.getByRole('row').filter({ hasText: email })).toHaveCount(0);
        await external.goto('/auth/external');
        const linked = await (await guest.request.get('/api/v1/session')).json();
        expect(linked.user.id === target!.id && linked.user.role === role && linked.authMethod === 'external').toBe(
          true,
        );
        const local = await (await page.request.get('/api/v1/session')).json();
        expect(local.authMethod).toBe('local');
      } finally {
        await guest.close();
      }
    }
  } finally {
    await fixture.dispose();
  }
});
