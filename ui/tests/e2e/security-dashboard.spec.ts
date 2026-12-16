import { expect, test, type Page } from '@playwright/test';

const workspace = {
  id: '00000000-0000-4000-8000-000000000007', name: 'API sandbox', ownerId: 'owner', ownerName: 'Alex',
  desiredState: 'running', observedState: 'running', version: 1, services: [], currentOperationId: null,
  resources: { cpuCount: 2, memoryMiB: 4096, diskMiB: 32768 },
  lifecycle: { current: 'running', mode: 'settled', next: null },
};
const at = '2026-12-14T12:00:00Z';
const base = '/api/v1/admin/security';
const tab = (page: Page, name: string) => page.getByRole('tab', { name, exact: true });

// Only stub controller responses. The exported app must provide the real navigation,
// permission checks, filter state and live update handling.
async function dashboard(page: Page, owner = false, ready = false) {
  const state = { revoked: false, blocked: 12, streams: 0, writes: 0, filters: [] as string[] };
  let settings = { revision: 1, historyDays: 30, criticalNotices: false };
  const rows = [
    { id: workspace.id, name: workspace.name, runtimeStatus: 'healthy', agentStatus: ready ? 'ready' : 'healthy', agentRulesPartial: true, gaps: [],
      agentRuleScope: [
        { name: 'File read', status: 'supported', reasons: [] },
        { name: 'Sensitive write', status: 'partial', reasons: ['Only project files are available.'] },
      ] },
    { id: 'quiet', name: 'Quiet project', runtimeStatus: 'unavailable', agentStatus: 'unverified',
      gaps: [{ source: 'falco', startedAt: at, reasonCode: 'stale' }] },
  ];
  await page.route('**/api/v1/**', async route => {
    const request = route.request();
    const { pathname, searchParams } = new URL(request.url());
    const json = (value: unknown) => route.fulfill({ json: value });
    const admin = !owner && !state.revoked;
    if (pathname === '/api/v1/session') return json({
      user: { id: owner ? 'owner' : 'admin', role: admin ? 'administrator' : 'member', displayName: 'Alex' },
      mode: 'normal', installationState: 'active', csrfToken: 'fixture',
      permissions: admin ? ['security.read', 'security.review', 'security.configure', 'workspace.list'] : ['workspace.list'],
    });
    if (pathname === '/api/v1/workspaces') return json({ items: [workspace], nextCursor: null });
    if (pathname === '/api/v1/workspaces/' + workspace.id) return json(workspace);
    if (pathname === '/api/v1/workspaces/' + workspace.id + '/security' && owner) return json({
      mode: 'monitor', coverage: rows[0], gaps: [], occurrences: [{
        id: 'read', source: 'falco', ruleId: 'credential-read', ruleName: 'Credential read', severity: 'high',
        kind: 'runtime', decision: 'detected', receivedAt: at, observedAt: at, reasonCode: 'credential_read',
      }],
    });
    if (!pathname.startsWith(base + '/')) return route.fulfill({ status: 404, json: {} });
    if (!admin) return route.fulfill({ status: 403, json: { code: 'authorization.denied', title: 'Access denied' } });
    if (pathname === base + '/events') {
      state.streams++;
      // End each stream so the browser must reconnect and reauthorize.
      return route.fulfill({ contentType: 'text/event-stream',
        body: 'retry: 250\nid: ' + state.blocked + '\nevent: change\ndata: ' + JSON.stringify({ cursor: String(state.blocked) }) + '\n\n' });
    }
    if (pathname === base + '/workspaces') return json({ items: rows, nextCursor: null });
    if (pathname === base + '/settings') {
      if (request.method() === 'PUT') {
        expect(request.headers()['x-csrf-token']).toBe('fixture');
        const input = request.postDataJSON();
        expect(input).toMatchObject({ revision: settings.revision, historyDays: 14, criticalNotices: true });
        settings = { ...input, revision: settings.revision + 1 };
        state.writes++;
      }
      return json(settings);
    }
    const common = { workspaceId: workspace.id, workspaceName: workspace.name, source: 'prempti', kind: 'decision',
      ruleId: 'workflow-edit', ruleName: 'Protected workflow edit', state: 'open', firstReceivedAt: at, lastReceivedAt: at };
    const findings = [
      { ...common, id: 'block', decision: 'deny', severity: 'critical', occurrenceCount: state.blocked },
      { ...common, id: 'prediction', decision: 'would_block', severity: 'high', occurrenceCount: 1 },
    ];
    const severity = searchParams.get('severity');
    const items = findings.filter(row => (!severity || row.severity === severity) &&
      (!searchParams.get('decision') || row.decision === searchParams.get('decision')));
    const counts = { findingCount: items.length, occurrenceCount: items.reduce((n, row) => n + row.occurrenceCount, 0),
      blockedCount: items.find(row => row.decision === 'deny')?.occurrenceCount ?? 0 };
    if (pathname === base + '/overview') return json({ ...counts, recent: items, workspaces: rows,
      severities: { critical: counts.blockedCount, high: 1 }, sources: { prempti: counts.occurrenceCount } });
    if (pathname === base + '/findings') {
      state.filters.push(severity ?? '');
      return json({ ...counts, items, nextCursor: null });
    }
    const selected = findings.find(row => pathname === base + '/findings/' + row.id);
    if (selected) return json({ ...selected, occurrences: Array.from({ length: selected.occurrenceCount }, (_, i) => ({
      ...selected, id: 'event-' + i, receivedAt: at, observedAt: at,
    })) });
    return route.fulfill({ status: 404, json: {} });
  });
  return state;
}

// Overview counts must lead to matching rows and include a quiet coverage failure.
test('security overview separates predictions from blocks and exposes gaps by keyboard', async ({ page }) => {
  await dashboard(page);
  await page.goto('/security/');
  await expect(page.getByRole('heading', { name: 'Security', exact: true })).toBeVisible();
  const nav = page.getByRole('navigation', { name: 'Main navigation' });
  await expect(nav.getByRole('link', { name: 'Security' })).toHaveAttribute('aria-current', 'page');
  for (const name of ['Overview', 'Alerts', 'Workspaces', 'Rulesets', 'Settings']) await expect(tab(page, name)).toBeVisible();
  await expect(page.getByRole('button', { name: /2 findings/i })).toBeVisible();
  await expect(page.getByRole('button', { name: /13 occurrences/i })).toBeVisible();
  await page.getByRole('button', { name: /critical 12/i }).click();
  await expect(page.getByLabel('Severity', { exact: true })).toHaveValue('critical');
  await page.getByRole('button', { name: 'Clear filters' }).click();
  await tab(page, 'Overview').click();
  await page.getByRole('button', { name: /12 blocked/i }).press('Enter');
  await expect(tab(page, 'Alerts')).toHaveAttribute('aria-selected', 'true');
  await expect(page.getByRole('button', { name: /Protected workflow edit/i })).toHaveCount(1);
  await expect(page.getByRole('tabpanel')).toContainText(/12 occurrences/i);
  await tab(page, 'Alerts').press('ArrowRight');
  await page.keyboard.press('Enter');
  await expect(tab(page, 'Workspaces')).toHaveAttribute('aria-selected', 'true');
  const quiet = page.getByRole('row').filter({ hasText: 'Quiet project' });
  await expect(quiet).toContainText(/unavailable/i);
  await expect(quiet).toContainText(/unverified/i);
  await quiet.getByRole('button', { name: /gap/i }).press('Enter');
  await expect(page.getByText(/stale/i).first()).toBeVisible();
  await expect(page.getByRole('row').filter({ hasText: /stale/i })).toHaveCount(1);
  await expect(page.getByText(workspace.id, { exact: true })).toHaveCount(0);
});

// A reconnect while paused cannot replace the visible snapshot or reset a selection.
test('security alerts preserve a filtered detail across pause, reconnect and resume', async ({ page }) => {
  const state = await dashboard(page);
  await page.goto('/security/');
  await tab(page, 'Alerts').click();
  const severity = page.getByLabel('Severity', { exact: true });
  await page.getByRole('button', { name: 'Filters', exact: true }).click();
  await severity.selectOption('critical');
  await expect.poll(() => state.filters.includes('critical')).toBe(true);
  const finding = page.getByRole('button', { name: /Protected workflow edit/i });
  await expect(finding).toHaveCount(1);
  await finding.press('Enter');
  await expect(page.getByRole('heading', { name: 'Protected workflow edit' })).toBeVisible();
  await page.getByRole('button', { name: /pause live updates/i }).click();
  const streams = state.streams;
  state.blocked++;
  await expect.poll(() => state.streams).toBeGreaterThan(streams);
  await expect(page.getByText(/1 new occurrence/i).first()).toBeVisible();
  await expect(page.getByRole('tabpanel')).toContainText(/12 occurrences/i);
  await page.getByRole('button', { name: /resume live updates/i }).click();
  await expect(page.getByRole('tabpanel')).toContainText(/13 occurrences/i);
  await expect(severity).toHaveValue('critical');
  await expect(finding).toHaveCount(1);
  await expect(page.getByRole('heading', { name: 'Protected workflow edit' })).toBeVisible();
});

// Verify a revision-checked save survives reload. A demoted reader loses existing data.
test('security settings persist and revoked access clears the open dashboard', async ({ page }) => {
  const state = await dashboard(page);
  await page.goto('/security/');
  await tab(page, 'Settings').click();
  const days = page.getByLabel('History days');
  const notices = page.getByLabel('Critical notices');
  await days.fill('14');
  await notices.check();
  await page.getByRole('button', { name: /save settings/i }).click();
  await expect.poll(() => state.writes).toBe(1);
  await page.reload();
  await tab(page, 'Settings').click();
  await expect(days).toHaveValue('14');
  await expect(notices).toBeChecked();
  await tab(page, 'Alerts').click();
  const sensitive = page.getByRole('button', { name: /Protected workflow edit/i });
  await expect(sensitive).toHaveCount(2);
  state.revoked = true;
  await expect(sensitive).toHaveCount(0);
  await expect(page.getByRole('tab', { name: 'Settings' })).toHaveCount(0);
  await expect(page.getByRole('link', { name: 'Security' })).toHaveCount(0);
});

// A ready hook can be filtered separately from a workspace lacking fresh proof.
test('Ready links to the waiting agent and survives reload', async ({ page }) => {
  await dashboard(page, false, true);
  await page.goto('/security/');
  await page.getByRole('button', { name: /^Ready 1$/ }).click();
  await page.reload();
  await expect(page.getByText('Waiting for the first tool request.')).toBeVisible();
  await expect(page.getByRole('row').filter({ hasText: 'Quiet project' })).toHaveCount(0);
});

// The owner can reach their own timeline without an administrative capability.
test('owner security timeline stays inside workspace detail', async ({ page }) => {
  await dashboard(page, true, true);
  await page.goto('/workspaces/?id=' + workspace.id);
  await tab(page, 'Security').press('Enter');
  await expect(page.getByRole('tabpanel')).toContainText(/credential read/i);
  await expect(page.getByText('Waiting for the first tool request.')).toBeVisible();
  await expect(page.getByRole('link', { name: 'Security' })).toHaveCount(0);
  await expect(page.getByText(/assignment|internal notes|repository credentials/i)).toHaveCount(0);
});

// T034 runs this read-only path against the disposable controller with actual
// signed-in sessions and a seeded workspace. Never intercept these requests.
test('live security projections enforce administrator and owner boundaries', async ({ browser, baseURL }) => {
  const { SHIFTBOX_SECURITY_ADMIN_STATE: admin, SHIFTBOX_SECURITY_OWNER_STATE: owner,
    SHIFTBOX_SECURITY_OTHER_STATE: other, SHIFTBOX_SECURITY_WORKSPACE_ID: id } = process.env;
  test.skip(!admin || !owner || !other || !id, 'Requires the T034 signed-in security fixture');
  for (const [role, storageState] of [['admin', admin], ['owner', owner], ['other', other]] as const) {
    const context = await browser.newContext({ baseURL, storageState });
    try {
      const page = await context.newPage();
      const session = await context.request.get('/api/v1/session');
      expect(session.status()).toBe(200);
      const overview = await context.request.get(base + '/overview');
      expect(overview.status()).toBe(role === 'admin' ? 200 : 403);
      if (role === 'admin') {
        await page.goto('/security/');
        await expect(tab(page, 'Overview')).toHaveAttribute('aria-selected', 'true');
        const { occurrenceCount } = await overview.json();
        expect(occurrenceCount).toBeGreaterThan(0);
        await expect(page.getByRole('button', { name: new RegExp(occurrenceCount + ' occurrences?', 'i') })).toBeVisible();
        // Mutating checks are restricted to the loopback fixture owned by this test.
        if (process.env.SHIFTBOX_SECURITY_DISPOSABLE === '1' && new URL(baseURL!).hostname === '127.0.0.1') {
          await tab(page, 'Settings').click();
          await page.getByLabel('History days').fill('16');
          await page.getByLabel('Critical notices').uncheck();
          await page.getByRole('button', { name: 'Save settings' }).click();
          await expect(page.getByText('Settings saved.')).toBeVisible();
          await page.reload();
          await tab(page, 'Settings').click();
          await expect(page.getByLabel('History days')).toHaveValue('16');
          await expect(page.getByLabel('Critical notices')).not.toBeChecked();
          // Save a disabled destination so this fixture never contacts a real collector.
          await page.getByLabel('Endpoint', { exact: true }).fill('https://receiver.test/v1/logs');
          await page.getByLabel('Authentication', { exact: true }).selectOption('bearer');
          await page.getByLabel('Bearer token').fill('TEST_ONLY_browser');
          await page.getByRole('button', { name: 'Save export settings' }).click();
          await expect(page.getByText('Export settings saved.')).toBeVisible();
          await page.reload();
          await tab(page, 'Settings').click();
          await expect(page.getByLabel('Endpoint', { exact: true })).toHaveValue('https://receiver.test/v1/logs');
          await expect(page.getByLabel('Bearer token')).toHaveValue('');
          await expect(page.getByText('Credential configured')).toBeVisible();
          expect(await page.content()).not.toContain('TEST_ONLY_browser');
        }
      } else {
        const timeline = await context.request.get('/api/v1/workspaces/' + id + '/security');
        if (role === 'other') {
          expect([403, 404]).toContain(timeline.status());
          continue;
        }
        expect(timeline.status()).toBe(200);
        await page.goto('/workspaces/?id=' + id);
        await tab(page, 'Security').click();
        await expect(page.getByRole('tabpanel')).toContainText(/credential read/i);
  await expect(page.getByText('Waiting for the first tool request.')).toBeVisible();
      }
    } finally {
      await context.close();
    }
  }
});

// A narrow screen must keep active filters visible and return focus after investigation.
test('triage keeps context on a phone', async ({ page }) => {
  await dashboard(page);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('/security/');
  await page.getByRole('button', { name: /critical 12/i }).click();
  await expect(page.getByRole('button', { name: 'Remove severity filter' })).toBeVisible();
  const rule = page.getByRole('button', { name: /Protected workflow edit/i });
  await rule.click();
  await expect(page.getByRole('region', { name: 'Finding details' }).getByRole('heading', { name: 'Evidence' })).toBeVisible();
  await expect(tab(page, 'Settings')).toBeInViewport({ ratio: 0.95 });
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  await page.getByRole('button', { name: 'Close details' }).click();
  await expect(rule).toBeFocused();
  await page.getByRole('button', { name: 'Remove severity filter' }).click();
  await expect(page.getByLabel('Severity', { exact: true })).toHaveValue('');
});

// A healthy hook can still lack inputs needed by some rules. Keep this
// navigation independent of the sensor failure and rollout filters.
test('partial Prempti rules link to the matching healthy workspace', async ({ page }) => {
  await dashboard(page);
  await page.goto('/security/');
  await page.getByRole('button', { name: 'Partial Prempti coverage 1' }).click();
  await expect(tab(page, 'Workspaces')).toHaveAttribute('aria-selected', 'true');
  await expect(page.getByRole('row').filter({ hasText: 'Quiet project' })).toHaveCount(0);
  const row = page.getByRole('row').filter({ hasText: workspace.name });
  await expect(row.getByText('Healthy')).toHaveCount(2);
  const review = row.getByRole('button', { name: /Review Prempti rules for API sandbox/ });
  await expect(review).toHaveText('1 of 2 supported');
  await page.reload();
  await expect(page.getByLabel('Coverage', { exact: true })).toHaveValue('partial');
  await review.click();
  const panel = page.getByRole('dialog', {name: /Prempti rule coverage/});
  await panel.getByLabel('Rule support').selectOption('partial');
  await expect(panel.getByText('Only project files are available.')).toBeVisible();
  await expect(panel.getByText('File read')).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(review).toBeFocused();
});
