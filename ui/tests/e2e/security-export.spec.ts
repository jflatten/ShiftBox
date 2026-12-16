import { expect, test, type Page } from '@playwright/test';

const base = '/api/v1/admin/security';
const original = 'https://a.collector.test/v1/logs';
const replacement = 'https://b.collector.test/v1/logs';
const save = (page: Page) => page.getByRole('button', { name: 'Save export settings' });

async function openExport(page: Page) {
  await page.goto('/security/');
  await page.getByRole('tab', { name: 'Settings' }).click();
  await expect(page.getByRole('heading', { name: /export/i })).toBeVisible();
}

// The server retains only public values in its read model. A replacement
// destination requires a review of the exact queue, even at equal count.
async function fixture(page: Page) {
  const state = {
    queue: ['first', 'second'], tests: 0, retries: 0, saves: 0, conflicts: 0, choices: [] as string[],
    settings: {
      revision: 7, endpoint: original, enabled: true, authKind: 'bearer', credentialConfigured: true,
      caConfigured: false, minimumSeverity: 'medium', sources: [], projects: [], decisions: [],
      maxCount: 100, maxAgeSeconds: 86400, lastSuccessAt: '2026-12-14T12:00:00Z',
      nextRetryAt: '2026-12-14T12:05:00Z', failureCode: 'timeout', dispatchHeld: false,
      capacityLosses: 3, expiryLosses: 1, rejectionLosses: 2,
    },
  };
  await page.route('**/api/v1/**', async route => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    const json = (value: unknown, status = 200) => route.fulfill({ json: value, status });
    if (path === '/api/v1/session') return json({
      user: { id: 'admin', role: 'administrator', displayName: 'Operator' }, mode: 'normal',
      installationState: 'active', csrfToken: 'fixture', permissions: ['security.read', 'security.configure'],
    });
    if (path === base + '/settings') return json({ revision: 1, historyDays: 30, criticalNotices: false });
    if (path === base + '/overview') return json({ findingCount: 0, occurrenceCount: 0, blockedCount: 0, recent: [] });
    if (path === base + '/workspaces') return json({ items: [] });
    if (path === base + '/events') return route.fulfill({ contentType: 'text/event-stream', body: ': heartbeat\n\n' });
    if (!path.startsWith(base + '/export')) return json({}, 404);
    const view = () => json({ ...state.settings, pendingCount: state.queue.length });
    if (req.method() === 'GET') return view();
    expect(req.headers()['x-csrf-token']).toBe('fixture');
    const input = req.postDataJSON();
    if (path === base + '/export/test') {
      expect(req.method()).toBe('POST');
      expect(input).toMatchObject({ endpoint: original, bearer: 'synthetic-replacement' });
      state.tests++;
      return route.fulfill({ status: 204 });
    }
    expect(input.revision).toBe(state.settings.revision);
    if (path === base + '/export/retry') {
      expect(req.method()).toBe('POST');
      expect(input).toEqual({ revision: state.settings.revision });
      state.retries++;
      return route.fulfill({ status: 204 });
    }
    expect(req.method()).toBe('PUT');
    if (input.endpoint !== state.settings.endpoint && state.queue.length) {
      expect(input.endpoint).toBe(replacement);
      expect(input.bearer).toBe('new-destination-only');
      const reviewToken = 'fixture-' + state.queue.join('-');
      if (input.reviewToken !== reviewToken) {
        if (input.reviewToken) state.conflicts++;
        return json({ code: 'review_required', reviewToken, previousEndpoint: state.settings.endpoint,
          proposedEndpoint: input.endpoint, pendingCount: state.queue.length }, 409);
      }
      expect(['transfer', 'discard']).toContain(input.choice);
      state.choices.push(input.choice);
      if (input.choice === 'discard') state.queue = [];
    } else {
      expect(input.bearer).toBe('synthetic-replacement');
      expect(input.choice).toBeFalsy();
    }
    const { endpoint, enabled, minimumSeverity, maxCount, maxAgeSeconds } = input;
    Object.assign(state.settings, { endpoint, enabled, minimumSeverity, maxCount, maxAgeSeconds,
      revision: state.settings.revision + 1 });
    state.saves++;
    return view();
  });
  await openExport(page);
  return state;
}

// Same-target rotation is write-only, and testing proposed credentials cannot
// change saved filters, publish a real event, or consume queued occurrences.
test('export saves and reloads masked settings, health and retry state', async ({ page }) => {
  const state = await fixture(page);
  const token = page.getByLabel('Bearer token');
  const severity = page.getByLabel('Minimum severity');
  const count = page.getByLabel('Maximum queued occurrences');
  const age = page.getByLabel('Maximum age (seconds)');
  await expect(page.getByText(/credential configured/i).first()).toBeVisible();
  await expect(token).toHaveValue('');
  await expect(token).toHaveAttribute('type', 'password');
  await expect(page.getByLabel('Enable export')).toBeChecked();
  for (const text of [/2 pending/i, /capacity losses:? 3/i, /expired:? 1/i, /rejected:? 2/i, /timeout/i]) {
    await expect(page.getByText(text).first()).toBeVisible();
  }
  await page.getByRole('button', { name: 'Retry now' }).click();
  await expect.poll(() => state.retries).toBe(1);
  await token.fill('synthetic-replacement');
  await severity.selectOption('critical');
  await count.fill('200');
  await age.fill('172800');
  await page.getByRole('button', { name: 'Test connection' }).click();
  await expect.poll(() => state.tests).toBe(1);
  expect(state.saves).toBe(0);
  expect(state.settings.minimumSeverity).toBe('medium');
  await save(page).click();
  await expect.poll(() => state.saves).toBe(1);
  await expect(token).toHaveValue('');
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await openExport(page);
  await expect(severity).toHaveValue('critical');
  await expect(count).toHaveValue('200');
  await expect(age).toHaveValue('172800');
  await expect(token).toHaveValue('');
  expect(await page.content()).not.toContain('synthetic-replacement');
  expect(state.queue).toEqual(['first', 'second']);
});

async function changeDestination(page: Page) {
  await page.getByLabel('Endpoint', { exact: true }).fill(replacement);
  await page.getByLabel('Bearer token').fill('new-destination-only');
  await save(page).click();
  const dialog = page.getByRole('dialog', { name: /change export destination/i });
  await expect(dialog).toContainText(original);
  await expect(dialog).toContainText(replacement);
  await expect(dialog).toContainText(/\b2\b/);
  await expect(dialog.getByRole('radio', { checked: true })).toHaveCount(0);
  await expect(dialog.getByRole('button', { name: 'Confirm change' })).toBeDisabled();
  return dialog;
}

// Neither cancellation nor a stale confirmation can silently retarget a queue.
test('transfer requires explicit fresh consent after equal-count arrivals', async ({ page }) => {
  const state = await fixture(page);
  const dialog = await changeDestination(page);
  await dialog.getByRole('button', { name: 'Cancel' }).press('Enter');
  await expect(dialog).toHaveCount(0);
  expect(state.saves).toBe(0);
  expect(state.settings.endpoint).toBe(original);
  await openExport(page);
  await changeDestination(page);
  const transfer = dialog.getByRole('radio', { name: /transfer/i });
  const confirm = dialog.getByRole('button', { name: 'Confirm change' });
  await transfer.check();
  state.queue = ['second', 'third'];
  await confirm.click();
  await expect.poll(() => state.conflicts).toBe(1);
  await expect(page.getByText(/review.*again/i).first()).toBeVisible();
  await expect(transfer).not.toBeChecked();
  await expect(confirm).toBeDisabled();
  expect(state.saves).toBe(0);
  await transfer.check();
  await confirm.click();
  await expect(dialog).toHaveCount(0);
  expect(state.choices).toEqual(['transfer']);
  expect(state.queue).toEqual(['second', 'third']);
  await openExport(page);
  await expect(page.getByLabel('Endpoint', { exact: true })).toHaveValue(replacement);
  await expect(page.getByLabel('Bearer token')).toHaveValue('');
});

// Irreversible discard must be described and explicitly selected before saving.
test('discard removes only the reviewed pending deliveries', async ({ page }) => {
  const state = await fixture(page);
  const dialog = await changeDestination(page);
  await expect(dialog).toContainText(/permanent|cannot be undone|irreversible/i);
  await dialog.getByRole('radio', { name: /discard/i }).check();
  expect(state.queue).toHaveLength(2);
  await dialog.getByRole('button', { name: 'Confirm change' }).click();
  await expect(dialog).toHaveCount(0);
  expect(state.choices).toEqual(['discard']);
  await openExport(page);
  await expect(page.getByText(/0 pending/i).first()).toBeVisible();
  await expect(page.getByLabel('Endpoint', { exact: true })).toHaveValue(replacement);
});
