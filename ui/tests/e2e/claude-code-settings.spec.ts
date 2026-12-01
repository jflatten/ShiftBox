import { expect, test } from '@playwright/test';

const endpoint = '/api/v1/admin/settings/claude-code';
const adminSession = process.env.SHIFTBOX_CLAUDE_TEST_ADMIN_STATE;
const memberSession = process.env.SHIFTBOX_CLAUDE_TEST_MEMBER_STATE;

test.use({ channel: 'chrome', trace: 'off', video: 'off', screenshot: 'off' });
test.skip(!adminSession || !memberSession, 'Supply signed-in administrator and member browser states from a disposable local controller.');
test.skip(({ browserName }) => browserName !== 'chromium', 'Run the local controller journey once.');

// Exercise the exported Integrations page against the persisted installation setting under both signed-in roles.
test('saves and reloads Claude Code settings and denies the member', async ({ browser, baseURL }) => {
  if (!baseURL || !['127.0.0.1', 'localhost'].includes(new URL(baseURL).hostname)) {
    throw new Error('Use a disposable local controller for this test.');
  }
  const admin = await browser.newContext({ baseURL, ignoreHTTPSErrors: true, storageState: adminSession });
  const member = await browser.newContext({ baseURL, ignoreHTTPSErrors: true, storageState: memberSession });
  try {
    const page = await admin.newPage();
    const session = await (await page.request.get('/api/v1/session')).json();
    expect(session.user.role).toBe('administrator');
    const initial = await page.request.get(endpoint);
    expect(initial.status()).toBe(200);
    const { enabled, version } = await initial.json();
    await page.goto('/integrations/');
    const card = page.getByRole('region', { name: 'Claude Code' });
    try {
      for (const [index, next] of [!enabled, enabled].entries()) {
        await card.getByRole('switch').press('Space');
        await card.getByRole('button', { name: 'Save' }).press('Enter');
        await expect(card.getByText(next ? 'On' : 'Off', { exact: true })).toBeVisible();
        await page.reload();
        await expect(card.getByRole('switch')).toBeChecked({ checked: next });
        await expect(card.getByText(next ? 'On' : 'Off', { exact: true })).toBeVisible();
        expect(await (await page.request.get(endpoint)).json()).toEqual({ enabled: next, version: version + index + 1 });
      }
      const denied = await member.newPage();
      await denied.goto('/integrations/');
      await expect(denied.getByText('Administrator access required.')).toBeVisible();
      await expect(denied.getByRole('region', { name: 'Claude Code' })).toHaveCount(0);
      expect((await denied.request.get(endpoint)).status()).toBe(403);
      const memberAuth = await (await denied.request.get('/api/v1/session')).json();
      expect(memberAuth.user.role).toBe('member');
      expect((await denied.request.put(endpoint, { data: { enabled: !enabled }, headers: {
        Origin: new URL(baseURL).origin, 'If-Match': '"' + (version + 2) + '"', 'X-CSRF-Token': memberAuth.csrfToken,
      } })).status()).toBe(403);
    } finally {
      const saved = await (await page.request.get(endpoint)).json();
      if (saved.enabled !== enabled) {
        expect((await page.request.put(endpoint, { data: { enabled }, headers: {
          Origin: new URL(baseURL).origin, 'If-Match': '"' + saved.version + '"', 'X-CSRF-Token': session.csrfToken,
        } })).status()).toBe(204);
      }
    }
  } finally {
    await Promise.all([admin.close(), member.close()]);
  }
});
