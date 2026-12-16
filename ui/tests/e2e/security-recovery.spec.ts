import { expect, test } from '@playwright/test';

// A restored collector and a newer guest require explicit approval. A reviewer
// losing authority after reload must lose the private details and activation.
test('binds the recovery decision to security evidence and checks authority again at activation', async ({ page }) => {
  const id = '42c5a1d9-fc7a-4fc7-9905-0037e6bf0065';
  const endpoint = '/api/v1/recovery/' + id;
  const security = {
    destination: 'https://collector.example.test/v1/logs', pendingCount: 1, credentialReady: true,
    conflicts: [{ workspaceName: 'workspace-first', guestRevision: 9, restoredRevision: 3 }],
    token: 'reviewed-queue-membership',
  };
  let revoked = false;
  let saves = 0;
  const review = () => ({
    id, version: 3 + saves, state: saves ? 'ready' : 'authorization_review', sections: { security },
  });
  await page.route('**/api/v1/**', async route => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    if (path === '/api/v1/session') return route.fulfill({ json: {
      user: { id: 'admin', role: 'administrator' }, mode: 'recovery_review', installationState: 'recovery',
      recoveryReviewId: id, permissions: ['recovery.review'], csrfToken: 'recovery-fixture',
    } });
    if (path === endpoint && request.method() === 'PATCH') {
      expect(request.headers()['if-match']).toBe('"3"');
      expect(request.headers()['x-csrf-token']).toBe('recovery-fixture');
      expect(request.postDataJSON()).toEqual({
        section: 'authorization_retention',
        decisions: { acceptRetention: true, acceptSecurity: true, securityToken: security.token },
      });
      saves++;
      return route.fulfill({ json: review() });
    }
    if (path === endpoint + '/activate' && request.method() === 'POST') {
      expect(saves).toBe(1);
      revoked = true;
    }
    if (revoked) return route.fulfill({ status: 403, json: { title: 'Review access revoked' } });
    if (path === endpoint) return route.fulfill({ json: review() });
    return route.fulfill({ status: 404, json: {} });
  });

  await page.goto('/recovery/');
  const confirm = page.getByRole('button', { name: 'Confirm authorization and retention' });
  const activate = page.getByRole('button', { name: 'Activate installation' });
  const body = page.locator('body');
  await expect(body).toContainText(security.destination);
  await expect(body).toContainText(/1 pending/i);
  await expect(body).toContainText(/credential.*ready/i);
  await expect(body).toContainText(/workspace-first.*9.*3/i);
  await expect(body).not.toContainText(security.token);
  await page.getByRole('checkbox', { name: /I reviewed authorization/ }).press('Space');
  await expect(confirm).toBeDisabled();
  await page.getByRole('checkbox', { name: /I reviewed.*security/i }).press('Space');
  await confirm.press('Enter');
  await expect(activate).toBeEnabled();
  await page.reload();
  await expect(activate).toBeEnabled();
  await expect(body).toContainText(security.destination);
  await activate.press('Enter');
  await expect(activate).toHaveCount(0);
  await expect(body).not.toContainText(security.destination);
  await expect(body).not.toContainText('workspace-first');
  await expect(page.getByRole('button', { name: 'Retry review' })).toBeVisible();
  expect(revoked).toBe(true);
  expect(saves).toBe(1);
});

// Confirm the real restricted listener persists a decision across independent
// page loads and releases the installation only on explicit activation.
test('signed-in operator approves a restored collector before activation', async ({ browser }) => {
  const baseURL = process.env.SHIFTBOX_SECURITY_RECOVERY_URL;
  const storageState = process.env.SHIFTBOX_SECURITY_RECOVERY_STATE;
  test.skip(!storageState || !baseURL || new URL(baseURL).hostname !== '127.0.0.1' ||
    process.env.SHIFTBOX_SECURITY_DISPOSABLE !== '1', 'Requires isolated recovery listener');
  const context = await browser.newContext({ baseURL, storageState });
  try {
    const page = await context.newPage();
    await page.goto('/recovery/');
    await expect(page.getByText(/collector.example.test/)).toBeVisible();
    await page.getByRole('checkbox', { name: /I reviewed authorization/ }).press('Space');
    await page.getByRole('checkbox', { name: /I reviewed.*security/i }).press('Space');
    await page.getByRole('button', { name: 'Confirm authorization and retention' }).press('Enter');
    const activate = page.getByRole('button', { name: 'Activate installation' });
    await expect(activate).toBeEnabled();
    await page.reload();
    await expect(page.getByText(/collector.example.test/)).toBeVisible();
    await activate.press('Enter');
    await expect(page.getByRole('heading', { name: 'Recovery complete' })).toBeVisible();
  } finally {
    await context.close();
  }
});
