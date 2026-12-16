import { expect, test, type Page } from '@playwright/test';

const base = '/api/v1/admin/security';
const workspace = '00000000-0000-4000-8000-000000000007';
const first = '00000000-0000-4000-8000-000000000041';
const next = '00000000-0000-4000-8000-000000000042';
const reviewer = '00000000-0000-4000-8000-000000000043';
const at = '2026-12-14T12:00:00Z';
const marker = 'Restricted <b>review</b> marker';
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });
async function enter(page: Page, name: string) {
  const control = button(page, name);
  await expect(control).toBeEnabled();
  await control.press('Enter');
}
const note = (page: Page) => page.getByRole('textbox', { name: 'Internal note' });

// Exercise the exported application with controlled stream disconnects and
// receipt failures. The authenticated controller contract tests cover storage.
async function trial(page: Page, source = 'prempti', mode = 'enforce', count = 12) {
  const state = { streams: 0, stops: 0, admin: true, count, successor: 0, lost: false, dismissed: false };
  const history: Record<string, string>[] = [];
  const row = {
    id: first, source, workspaceId: workspace, workspaceName: 'API sandbox', projectName: 'Demo',
    ruleId: 'protected', ruleName: 'Protected change', severity: 'critical', state: 'open',
    decision: source === 'falco' ? 'detected' : mode === 'monitor' ? 'would_block' : 'deny',
    firstReceivedAt: at, lastReceivedAt: at, reviewRevision: 1,
  };
  let assigneeId = '';
  const matrix = count === 10;
  await page.route('**/api/v1/**', async route => {
    const req = route.request();
    const { pathname, searchParams } = new URL(req.url());
    const json = (value: unknown, status = 200) => route.fulfill({ json: value, status });
    const notices = ['notice.list', 'notice.read', 'notice.dismiss'];
    if (pathname === '/api/v1/session') return json({
      user: { id: state.admin ? 'admin' : 'owner', role: state.admin ? 'administrator' : 'member', displayName: 'Alex' },
      mode: 'normal', installationState: 'active', csrfToken: 'fixture',
      permissions: state.admin ? [...notices, 'security.read', 'security.review', 'workspace.stop'] : notices,
    });
    if (pathname === '/api/v1/notices') {
      if (state.lost) return route.abort('failed');
      // A late privileged response must still be suppressed after demotion.
      return json(matrix ? [first, ...(state.successor ? [next] : [])].filter(id => id !== first || !state.dismissed)
        .map(id => ({ id, findingId: id, severity: 'critical', audience: 'admin', origin: 'system',
          title: 'Critical workspace alert', body: 'Review the finding.', effectiveAt: at })) : []);
    }
    if (!state.admin) return json({ code: 'authorization.denied', title: 'Access denied' }, 403);
    if (pathname === '/api/v1/notices/' + first + '/receipt') {
      if (req.postDataJSON().state === 'dismissed') state.dismissed = true;
      return route.fulfill({ status: 204 });
    }
    if (pathname === base + '/events') {
      state.streams++;
      return route.fulfill({ contentType: 'text/event-stream', body: 'event: change\ndata: {}\n\n' });
    }
    if (pathname === base + '/workspaces') return json({ items: [
      { id: workspace, name: row.workspaceName, runtimeStatus: 'healthy', agentStatus: 'healthy' },
      { id: 'quiet', name: 'Quiet guest', runtimeStatus: 'unavailable', agentStatus: 'unverified' },
    ] });
    if (pathname === '/api/v1/workspaces/' + workspace + '/actions/stop') {
      expect(req.method()).toBe('POST');
      expect(req.postDataJSON()).toMatchObject({ findingId: first });
      expect(req.headers()['if-match']).toBe('"7"');
      expect(req.headers()['idempotency-key']).toBeTruthy();
      expect(req.headers()['x-csrf-token']).toBe('fixture');
      state.stops++;
      history.push({ type: 'response', actor: 'Alex', at, operationId: 'stop-one', operationStatus: 'pending_reconciliation' });
      return route.abort('failed');
    }
    const detail = base + '/findings/' + first;
    if (pathname === detail + '/reviews') {
      expect(req.method()).toBe('POST');
      expect(req.headers()['x-csrf-token']).toBe('fixture');
      const change = req.postDataJSON();
      expect(change.revision).toBe(row.reviewRevision);
      const entry = { actor: 'Alex', at };
      if (change.assigneeId) {
        expect(change.assigneeId).toBe(reviewer);
        assigneeId = reviewer;
        history.push({ ...entry, type: 'assignment', newAssignee: 'Robin' });
      } else if (change.note) {
        history.push({ ...entry, type: 'note', note: change.note });
      } else {
        if (change.state === 'resolved') expect(change.reason).toBe('expected_development_activity');
        else expect(change.state).toBe('under_review');
        history.push({ ...entry, type: 'state', oldState: row.state, newState: change.state, reason: change.reason });
        row.state = change.state;
      }
      row.reviewRevision++;
    }
    const findings = [
      ...(state.successor ? [{ ...row, id: next, predecessorId: first, state: 'open', occurrenceCount: state.successor }] : []),
      { ...row, occurrenceCount: state.count },
      ...(!matrix ? [{ ...row, id: 'prediction', state: 'open', decision: 'would_block', severity: 'high', occurrenceCount: 1 }] : []),
    ];
    const selected = findings.find(f => pathname === base + '/findings/' + f.id || pathname === base + '/findings/' + f.id + '/reviews');
    if (selected) return json({ ...selected, assigneeId: selected.id === first ? assigneeId : '',
      history: selected.id === first ? history : [], reviewers: [{ id: reviewer, name: 'Robin' }],
      canStop: state.stops === 0, workspaceVersion: 7,
      occurrences: Array.from({ length: selected.occurrenceCount }, (_, i) => ({
        ...selected, id: 'event-' + i, mode, kind: source === 'falco' ? 'runtime' : 'decision', receivedAt: at, observedAt: at,
      })) });
    const items = findings.filter(f => ['decision', 'severity', 'state'].every(key =>
      !searchParams.get(key) || searchParams.get(key) === f[key as keyof typeof f]));
    if ([base + '/overview', base + '/findings'].includes(pathname)) return json({
      items, recent: items, findingCount: items.length, occurrenceCount: items.reduce((n, item) => n + item.occurrenceCount, 0),
      blockedCount: items.filter(item => item.decision === 'deny').reduce((n, item) => n + item.occurrenceCount, 0),
    });
    return json({}, 404);
  });
  return { state, row, history };
}

async function resolveFinding(page: Page) {
  const reason = page.getByLabel('Resolution reason', { exact: true });
  await reason.selectOption({ label: 'Expected development activity' });
  await enter(page, 'Resolve finding');
  await expect(page.getByText(/expected development activity/i).filter({ visible: true }).first()).toBeVisible();
}

// Keyboard-only review must retain its draft through a disconnect, avoid
// double counting during catch-up and persist only the submitted changes.
test('review survives pause, reconnect, resolution and a linked recurrence', async ({ page }) => {
  const { state, row, history } = await trial(page);
  await page.goto('/security/');
  for (const name of ['2 findings', '13 occurrences', '12 blocked', 'Unavailable 1']) await expect(button(page, name)).toBeVisible();
  await enter(page, '12 blocked');
  const decision = page.getByLabel('Decision', { exact: true });
  await expect(decision).toHaveValue('deny');
  await enter(page, 'Protected change');
  await page.getByLabel('Reviewer', { exact: true }).selectOption({ label: 'Robin' });
  await enter(page, 'Assign reviewer');
  await expect(page.getByText('Assigned to Robin', { exact: true }).first()).toBeVisible();
  expect(history).toHaveLength(1);
  await enter(page, 'Start review');
  await expect.poll(() => row.state).toBe('under_review');
  await note(page).fill(marker);
  await enter(page, 'Pause live updates');
  const streams = state.streams;
  state.count++;
  await expect.poll(() => state.streams).toBeGreaterThan(streams);
  await expect(page.getByText('1 new occurrence')).toBeVisible();
  await expect(page.getByText('1 finding · 12 occurrences')).toBeVisible();
  await enter(page, 'Resume live updates');
  await expect(page.getByText('1 finding · 13 occurrences')).toBeVisible();
  await expect(button(page, 'Protected change')).toHaveCount(1);
  await expect(decision).toHaveValue('deny');
  await expect(note(page)).toHaveValue(marker);
  await enter(page, 'Add note');
  await expect(note(page)).toHaveValue('');
  await expect(page.getByText(marker, { exact: true })).toBeVisible();
  await enter(page, 'Resolve finding');
  await expect(page.getByText('Choose a reason before resolving.', { exact: true })).toBeVisible();
  expect(history).toHaveLength(3);
  await resolveFinding(page);
  await expect.poll(() => row.state).toBe('resolved');
  state.successor = 3;
  await page.goto('/security/?finding=' + next);
  await expect(page.getByText('3 findings · 17 occurrences')).toBeVisible();
  await expect(page.getByText('API sandbox · 3 occurrences')).toBeVisible();
  await expect(page.getByText(marker, { exact: true })).toHaveCount(0);
  await page.getByRole('link', { name: 'View previous resolved finding' }).press('Enter');
  await expect(page.getByText('API sandbox · 13 occurrences')).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Review history' })).toBeVisible();
  await expect(page.getByText(marker, { exact: false })).toBeVisible();
  await expect(page.locator('b', { hasText: 'review' })).toHaveCount(0);
  await expect(page.getByText(/expected development activity/i).filter({ visible: true }).first()).toBeVisible();
  await expect(page.getByText(/Robin/).filter({ visible: true }).first()).toBeVisible();
  expect(state.stops).toBe(0);
});

// Even a cached detail and an unfinished private draft disappear on role loss.
test('a demoted reviewer cannot reopen a private investigation as the owner', async ({ page }) => {
  const { state } = await trial(page);
  await page.goto('/security/?finding=' + first);
  await note(page).fill(marker);
  await enter(page, 'Add note');
  await expect(page.getByText(marker)).toBeVisible();
  await note(page).fill('Unsubmitted private draft');
  state.admin = false;
  await expect(page.getByText('Administrator access required.')).toBeVisible();
  await expect(note(page)).toHaveCount(0);
  await page.reload();
  await expect(page.getByText('Administrator access required.')).toBeVisible();
  await expect(page.getByText(marker)).toHaveCount(0);
  await expect(page.getByRole('link', { name: 'Security' })).toHaveCount(0);
});

// Cancel is side-effect free. A dropped acceptance must reconcile from the
// operation in history without reissuing the stop or claiming completion.
test('cancel then lose a manual stop reply and recover its pending state', async ({ page }) => {
  const { state } = await trial(page);
  await page.goto('/security/?finding=' + first);
  await enter(page, 'Stop workspace');
  const dialog = page.getByRole('dialog');
  await expect(dialog).toContainText(/files/i);
  await expect(dialog).toContainText(/disconnect|interrupt/i);
  await enter(page, 'Cancel');
  expect(state.stops).toBe(0);
  await enter(page, 'Stop workspace');
  await enter(page, 'Confirm stop');
  await expect.poll(() => state.stops).toBe(1);
  await page.reload();
  await expect(page.getByText(/pending reconciliation/i).first()).toBeVisible();
  await expect(page.getByText('stop-one')).toHaveCount(0);
  expect(state.stops).toBe(1);
});

for (const source of ['falco', 'prempti']) for (const mode of ['monitor', 'enforce']) {
  // Closing the dashboard and losing a notice response cannot lose the
  // linked recurrence. Dismissing the first notice must not hide its successor.
  test('critical notice and recurrence across a lost response · ' + source + ' ' + mode, async ({ page }) => {
    const { state, row } = await trial(page, source, mode, 10);
    await page.goto('/security/?finding=' + first);
    const link = page.getByRole('link', { name: 'Review finding', exact: true });
    await expect(link).toHaveAttribute('href', '/security/?finding=' + first);
    await expect(page.getByText('API sandbox · 10 occurrences')).toBeVisible();
    await enter(page, 'Pause live updates');
    await enter(page, 'Dismiss Critical workspace alert');
    await expect(link).toHaveCount(0);
    await enter(page, 'Resume live updates');
    await resolveFinding(page);
    await expect.poll(() => row.state).toBe('resolved');
    await page.goto('about:blank');
    state.successor = 1;
    state.lost = true;
    await page.goto('/security/');
    await expect(page.getByText('Notices could not be loaded.')).toBeVisible();
    state.lost = false;
    await page.reload();
    await expect(link).toHaveAttribute('href', '/security/?finding=' + next);
    await expect(link).toHaveCount(1);
    await link.press('Enter');
    await expect(page.getByRole('link', { name: 'View previous resolved finding' })).toHaveAttribute('href', '/security/?finding=' + first);
    state.admin = false;
    await expect(page.getByText('Administrator access required.')).toBeVisible();
    await expect(link).toHaveCount(0);
  });
}

// Exercise real writes and reloads on the isolated TLS controller only.
// Neither the owner nor the other signed-in member may retrieve the note.
test('signed-in investigation persists through reload and stays private', async ({ browser, baseURL }) => {
  const { SHIFTBOX_SECURITY_ADMIN_STATE: admin, SHIFTBOX_SECURITY_OWNER_STATE: owner,
    SHIFTBOX_SECURITY_OTHER_STATE: other, SHIFTBOX_SECURITY_WORKSPACE_ID: id } = process.env;
  test.skip(!admin || !owner || !other || !id || !baseURL || new URL(baseURL).hostname !== '127.0.0.1' ||
    process.env.SHIFTBOX_SECURITY_DISPOSABLE !== '1', 'Requires the isolated review fixture');
  const context = await browser.newContext({ baseURL, storageState: admin });
  let path: string;
  try {
    const page = await context.newPage();
    const list = await context.request.get(base + '/findings');
    expect(list.status()).toBe(200);
    const before = await list.json();
    const finding = before.items.find((item: { ruleId: string }) => item.ruleId === 'credential-read');
    path = base + '/findings/' + finding.id;
    const started = Date.now();
    await page.goto('/security/?finding=' + finding.id);
    await expect(page.getByRole('heading', { name: /credential read/i })).toBeVisible();
    await expect(page.getByText(/Falco · Runtime · Interactive/)).toBeVisible();
    // The authenticated workspace owner is independent of the administrator reviewing the alert.
    const evidence = page.getByRole('region', { name: 'Finding details' });
    await expect(evidence.getByText(/actor2@example.test/)).toBeVisible();
    await expect(evidence.getByText(/\.aws\/credentials/)).toBeVisible();
    // A withheld field stays discoverable by key even on a narrow display.
    await page.setViewportSize({ width: 390, height: 844 });
    const metadata = evidence.getByRole('button', { name: 'All metadata' }).first();
    await metadata.press('Enter');
    const drawer = page.getByRole('dialog', { name: 'All metadata' });
    await drawer.getByLabel('Search fields').fill('proc.env');
    await expect(drawer.getByRole('table').getByText('Withheld', { exact: true })).toBeVisible();
    await expect.poll(() => drawer.evaluate(node => node.scrollWidth <= node.clientWidth)).toBe(true);
    await page.keyboard.press('Escape');
    await expect(metadata).toBeFocused();
    await page.setViewportSize({ width: 1280, height: 720 });
    const read = async () => {
      const response = await context.request.get(path);
      expect(response.status()).toBe(200);
      return response.json();
    };
    const initial = await read();
    const alternate = initial.reviewers.find((item: { id: string }) => item.id !== initial.assigneeId);
    await page.getByLabel('Reviewer', { exact: true }).selectOption({ label: alternate.name });
    await enter(page, 'Assign reviewer');
    await expect(page.getByText('Assigned to ' + alternate.name, { exact: true }).first()).toBeVisible();
    expect((await read()).assigneeId).toBe(alternate.id);
    await enter(page, 'Start review');
    await expect.poll(async () => (await read()).state).toBe('under_review');
    await note(page).fill(marker);
    await enter(page, 'Add note');
    await expect(page.getByText(marker)).toBeVisible();
    await resolveFinding(page);
    await expect.poll(async () => (await read()).state).toBe('resolved');
    const elapsed = Date.now() - started;
    console.log('Signed-in investigation duration in milliseconds', elapsed);
    expect(elapsed).toBeLessThan(180_000);
    await page.reload();
    await expect(page.getByText(marker)).toBeVisible();
    await expect(page.getByText(/expected development activity/i).filter({ visible: true }).first()).toBeVisible();
    const saved = await read();
    expect(saved.assigneeId).toBe(alternate.id);
    expect(saved.history).toEqual(expect.arrayContaining([
      expect.objectContaining({ type: 'assignment', newAssignee: alternate.name }),
      expect.objectContaining({ type: 'note', note: marker }),
      expect.objectContaining({ type: 'state', newState: 'resolved', reason: 'expected_development_activity' }),
    ]));
    const after = await (await context.request.get(base + '/findings')).json();
    expect(after.findingCount).toBe(before.findingCount);
    expect(after.occurrenceCount).toBe(before.occurrenceCount);
    expect(JSON.stringify(after)).not.toContain(marker);
  } finally {
    await context.close();
  }
  for (const storageState of [owner, other]) {
    const member = await browser.newContext({ baseURL, storageState });
    try {
      expect((await member.request.get(path)).status()).toBe(403);
      const result = await member.request.get('/api/v1/workspaces/' + id + '/security');
      if (storageState === owner) expect(result.status()).toBe(200);
      else expect([403, 404]).toContain(result.status());
      expect(JSON.stringify(await result.json())).not.toMatch(/Restricted|assigneeId|reviewRevision|history|reviewers/);
    } finally {
      await member.close();
    }
  }
});
