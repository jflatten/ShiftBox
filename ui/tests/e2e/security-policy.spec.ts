import { expect, test, type Page } from '@playwright/test';

const base = '/api/v1/admin/security';
const project = { id: '00000000-0000-4000-8000-000000000005', name: 'Payments' };
const pins = [
  { id: '00000000-0000-4000-8000-000000000020', label: 'Stable', commit: 'a'.repeat(40) },
  { id: '00000000-0000-4000-8000-000000000021', label: 'Candidate', commit: 'b'.repeat(40) },
];
const manifest = {
  version: 1,
  falco: [{ id: 'credential-read', name: 'Credential read', match: 'credential_read', severity: 'high' }],
  prempti: [
    { id: 'workflow-edit', name: 'Protected workflow', tool: 'Edit', path: 'demo.yml', action: 'deny', severity: 'critical' },
    { id: 'review-write', name: 'Review file', tool: 'Write', path: 'review.txt', action: 'ask', severity: 'medium' },
  ],
};
type Selection = { mode: string | null; snapshotId: string | null };
const tab = (page: Page, name: string) => page.getByRole('tab', { name, exact: true });
const button = (page: Page, name: RegExp) => page.getByRole('button', { name });
const panel = (page: Page) => page.getByRole('tabpanel');

// Keep saved values outside the page. Reload must reread both the selection
// and the earlier confirmed pair, even when the selected version has changed.
async function fixture(page: Page, member = false) {
  const state = {
    revision: 3, writes: 0, reviews: [] as string[], privilegedRequests: 0,
    global: { mode: 'monitor', snapshotId: pins[0].id } as Selection,
    override: { mode: 'off', snapshotId: pins[1].id } as Selection,
    incompatible: [] as string[], repository: 'https://example.test/rules', credentialConfigured: false, repositoryAuth: 'none',
  };
  await page.route('**/api/v1/**', async route => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    const json = (value: unknown, status = 200) => route.fulfill({ json: value, status });
    if (path === '/api/v1/session') return json({
      user: { id: 'user', role: member ? 'member' : 'administrator', displayName: 'Operator' },
      mode: 'normal', installationState: 'active', csrfToken: 'fixture',
      permissions: member ? ['workspace.list'] : ['security.read', 'security.configure', 'workspace.list'],
    });
    if (!path.startsWith(base)) return json({}, 404);
    state.privilegedRequests++;
    if (member) return json({ title: 'Administrator required' }, 403);
    if (path === base + '/overview') return json({ findingCount: 0, occurrenceCount: 0, blockedCount: 0, recent: [] });
    if (path === base + '/events') return route.fulfill({ contentType: 'text/event-stream', body: ': heartbeat\n\n' });
    if (path === base + '/workspaces') return json({ items: ['failed', 'current', 'offline', 'updating'].map((rollout, i) => ({
      id: 'workspace-' + i, name: ['API sandbox', 'Worker', 'Batch', 'Scheduler'][i], projectName: project.name,
      projectId: project.id, mode: 'enforce', appliedMode: i === 1 ? 'enforce' : 'monitor',
      desiredLabel: pins[1].label, desiredCommit: pins[1].commit, appliedLabel: pins[i === 1 ? 1 : 0].label,
      appliedCommit: pins[i === 1 ? 1 : 0].commit, revision: 5, rollout, runtimeStatus: 'healthy',
      agentStatus: i === 0 ? 'degraded' : 'healthy', gaps: [], confirmedAt: '2026-12-14T12:00:00Z',
      errorCode: i === 0 ? 'staging_failed' : '',
    })) });
    if (req.method() !== 'GET') {
      expect(req.headers()['x-csrf-token']).toBe('fixture');
      expect(req.postDataJSON().revision).toBe(state.revision);
    }
    if (path === base + '/settings') {
      if (req.method() === 'PUT') {
        const input = req.postDataJSON();
        state.repository = input.repository;
        state.credentialConfigured = Boolean(input.repositoryCredential);
        state.repositoryAuth = input.repositoryAuth;
        state.revision++;
      }
      return json({ revision: state.revision, historyDays: 30, criticalNotices: false,
        repository: state.repository, githubAppAvailable: true, repositoryAuth: state.repositoryAuth, credentialConfigured: state.credentialConfigured });
    }
    if (path === base + '/rulesets') return json({ items: [...pins.map(({ label, commit }) => ({ label, commit })), { label: "refs/tags/same", commit: pins[0].commit }],
      snapshots: pins, projects: [project], incompatible: state.incompatible });
    if (path === base + '/rulesets/validate') {
      expect(req.method()).toBe('POST');
      const input = req.postDataJSON();
      const selected = pins.find(pin => pin.commit === input.commit && pin.label === input.label);
      if (!selected) return json({ code: 'invalid_pin' }, 400);
      state.reviews.push(selected.commit);
      return json({ snapshot: { ...selected, manifest }, affected: 2, incompatible: state.incompatible });
    }
    const local = path === base + '/policy/projects/' + project.id;
    if (local || path === base + '/policy/global') {
      const current = local ? state.override : state.global;
      if (req.method() === 'PUT') {
        const { mode, snapshotId } = req.postDataJSON();
        Object.assign(current, { mode, snapshotId });
        state.revision++;
        state.writes++;
      }
      return json({ ...current, revision: state.revision, effectiveMode: current.mode ?? state.global.mode,
        effectiveSnapshotId: current.snapshotId ?? state.global.snapshotId, pending: state.writes,
        modeSource: local && current.mode ? 'project' : 'global',
        snapshotSource: local && current.snapshotId ? 'project' : 'global' });
    }
    return json({}, 404);
  });
  return state;
}

async function rulesets(page: Page) {
  await page.goto('/security/');
  await tab(page, 'Rulesets').click();
}

async function choose(page: Page, name: RegExp, option: RegExp) {
  const select = page.getByRole('combobox', { name });
  if (name.test('version')) {
    await select.click();
    await page.getByRole('option', { name: option }).click();
    return;
  }
  const entry = select.getByRole('option', { name: option });
  await expect(entry).toHaveCount(1);
  await select.selectOption({ label: (await entry.innerText()).trim() });
}

// Neither inspection nor validation may change the active selection. A
// rollback goes through review again and pins the earlier complete commit.
test('ruleset activation and rollback require both sections and explicit confirmation', async ({ page }) => {
  const state = await fixture(page);
  for (const [index, target] of [pins[1], pins[0]].entries()) {
    await rulesets(page);
    await choose(page, /mode/i, /enforce/i);
    await choose(page, /version|revision|ruleset/i, new RegExp(target.label));
    await button(page, /^validate/i).press('Enter');
    await expect.poll(() => state.reviews[index]).toBe(target.commit);
    for (const value of [target.commit, /falco/i, /prempti/i, /deny/i, /ask/i, /2.*workspace|workspace.*2/i]) {
      await expect(panel(page)).toContainText(value);
    }
    expect(state.writes).toBe(index);
    await button(page, /continue|review activation|next/i).click();
    expect(state.writes).toBe(index);
    await button(page, index ? /roll back|rollback/i : /activate|confirm activation/i).click();
    await expect.poll(() => state.writes).toBe(index + 1);
    expect(state.global).toEqual({ mode: 'enforce', snapshotId: target.id });
    await rulesets(page);
    await expect(panel(page)).toContainText(target.commit);
    await expect(page.getByRole('combobox', { name: /mode/i })).toHaveValue('enforce');
  }
});

// Explicit Off and a project pin must both clear before inheritance is restored.
test('project policy restores independent inheritance after reload', async ({ page }) => {
  const state = await fixture(page);
  await rulesets(page);
  await choose(page, /scope/i, /Payments/);
  await expect(page.getByRole('combobox', { name: /mode/i })).toHaveValue('off');
  await button(page, /restore inheritance|reset to global/i).click();
  await expect.poll(() => state.writes).toBe(1);
  expect(state.override).toEqual({ mode: null, snapshotId: null });
  await rulesets(page);
  await choose(page, /scope/i, /Payments/);
  await expect(panel(page)).toContainText(/inherit/i);
  await expect(panel(page)).toContainText(pins[0].commit);
  await expect(panel(page)).toContainText(/monitor/i);
});

// The Rulesets tab avoids duplicating workspace health warnings. A failed guest must still
// identify its last applied version separately from the new desired version.
test('incompatibility and failed rollout remain visible with the saved filter', async ({ page }) => {
  const state = await fixture(page);
  state.incompatible = ['Legacy Small'];
  await rulesets(page);
  await expect(panel(page)).not.toContainText('Legacy Small');
  await expect(panel(page)).not.toContainText(/incompatible or unverified profiles/i);
  await tab(page, 'Workspaces').click();
  for (const status of ['Current', 'Updating', 'Offline', 'Failed']) {
    await expect(panel(page).getByText(status, { exact: true }).first()).toBeVisible();
  }
  const filter = page.getByLabel('Rollout', { exact: true });
  await filter.selectOption('failed');
  await expect(page.getByRole('row').filter({ hasText: 'Scheduler' })).toHaveCount(0);
  await page.reload();
  await expect(tab(page, 'Workspaces')).toHaveAttribute('aria-selected', 'true');
  await expect(filter).toHaveValue('failed');
  const row = page.getByRole('row').filter({ hasText: 'API sandbox' });
  for (const value of [pins[0].commit, pins[1].commit, /monitor/i, /enforce/i, /degraded/i, /stag/i]) {
    await expect(row).toContainText(value);
  }
});

// Direct navigation by a member must never start an administrative fetch.
test('members cannot inspect repository versions or change policy', async ({ page }) => {
  const state = await fixture(page, true);
  await page.goto('/security/?tab=Rulesets');
  await expect(page.getByText(/administrator access required/i)).toBeVisible();
  await expect(tab(page, 'Rulesets')).toHaveCount(0);
  await expect(button(page, /activate|validate|roll back/i)).toHaveCount(0);
  expect(state.privilegedRequests).toBe(0);
});

// The saved authentication choice survives a new page without exposing a token.
test('the GitHub App can replace a manual credential', async ({ page }) => {
  const state = await fixture(page);
  await rulesets(page);
  await page.getByLabel('Repository URL').fill('https://github.com/example/rules.git');
  await choose(page, /authentication/i, /manual/i);
  await page.getByLabel('Read-only token', { exact: true }).fill('dummy-secret');
  await button(page, /save repository/i).click();
  await expect.poll(() => state.credentialConfigured).toBe(true);
  await rulesets(page);
  await expect(page.getByLabel('Read-only token', { exact: true })).toHaveValue('');
  await choose(page, /authentication/i, /GitHub App/i);
  await button(page, /save repository/i).click();
  await expect.poll(() => state.repositoryAuth).toBe('github_app');
  await rulesets(page);
  await expect(page.getByLabel('Authentication', { exact: true })).toHaveValue('github_app');
  expect(state.credentialConfigured).toBe(false);
});

// An offline Git server must not prevent review of an immutable cached pair.
// Exercise real controller persistence and CSRF using only the loopback database.
test('signed-in administrator rolls back while a guest still serves the previous version', async ({ browser, baseURL }) => {
  const storageState = process.env.SHIFTBOX_SECURITY_ADMIN_STATE;
  test.skip(!storageState || process.env.SHIFTBOX_SECURITY_DISPOSABLE !== '1' || !baseURL ||
    new URL(baseURL).hostname !== '127.0.0.1', 'Requires the disposable controller');
  const context = await browser.newContext({ baseURL, storageState });
  try {
    const page = await context.newPage();
    await rulesets(page);
    // Reviewers can inspect the source inventory before committing to a particular rule.
    await button(page, /^Field catalog$/).click();
    const drawer = page.getByRole('dialog');
    await drawer.getByLabel('Search fields').fill('proc.env');
    await expect(drawer.getByRole('row').filter({ hasText: 'proc.env' }).first()).toContainText('Withheld');
    await drawer.getByRole('button', { name: 'Close metadata' }).click();
    await choose(page, /mode/i, /enforce/i);
    await choose(page, /version/i, /^A · /);
    await button(page, /^validate/i).click();
    // Use the plan returned by validation, before activation.
    await button(page, /^Review rules/).click();
    await page.getByRole('dialog').getByRole('button', { name: /Show details/ }).first().click();
    await expect(page.getByRole('dialog').getByText('Rule target', { exact: true })).toBeVisible();
    await page.keyboard.press('Escape');
    await button(page, /^continue/i).click();
    await button(page, /roll back/i).click();
    await expect(page.getByLabel('Mode', { exact: true })).toHaveValue('enforce');
    await page.reload();
    await tab(page, 'Rulesets').click();
    await expect(page.getByLabel('Mode', { exact: true })).toHaveValue('enforce');
    await tab(page, 'Workspaces').click();
    const row = page.getByRole('row').filter({ hasText: 'API sandbox' });
    await expect(row).toContainText('Enforce');
    await expect(row).toContainText('Monitor');
    await expect(row).toContainText('Updating');
  } finally {
    await context.close();
  }
});

// A branch and a tag can legitimately identify the same immutable commit.
test('version selection retains the chosen ref when two labels share a commit', async ({ page }) => {
  await fixture(page);
  await rulesets(page);
  await choose(page, /version/i, /refs\/tags\/same/);
  await expect(page.getByRole('combobox', { name: 'Version', exact: true })).toHaveValue(/refs\/tags\/same · aaaaaaaa/);
});

// Reading and previewing ordered native YAML files leaves the old pin intact.
// A confirmed Monitor selection must reappear with both paths after reload.
test('selects native rules from one immutable commit and retains their paths', async ({ page }) => {
  const state = await fixture(page);
  const commit = 'c'.repeat(40);
  const ref = { label: 'main', commit };
  const paths = { falcoPaths: ['rules/runtime.yaml', 'rules/nested/extra.yaml'], premptiPaths: ['rules/agent.yml', 'rules/agent/extra.yml'] };
  const saved = { ...ref, ...paths, id: '00000000-0000-4000-8000-000000000022' };
  const native = {
    version: 1,
    falco: [{ id: 'open', name: 'Native open rule', severity: 'medium', disabled: true }],
    prempti: [{ id: 'agent', name: 'Native tool rule', severity: 'high', action: 'ask' }],
  };
  let validated = false;
  await page.route('**/api/v1/admin/security/rulesets**', async route => {
    const req = route.request();
    const url = new URL(req.url());
    if (req.method() === 'POST') {
      expect(req.postDataJSON()).toMatchObject({ ...ref, ...paths, revision: state.revision });
      if (url.pathname.endsWith('/inspect')) return route.fulfill({ json: { rules: [{
        name: 'Native open rule', description: 'Inspect an open operation', source: 'falco', file: paths.falcoPaths[0],
        priority: 'WARNING', enabled: false, yaml: '- rule: Native open rule\n  condition: evt.type=open\n  output: file=%fd.name',
      }] } });
      validated = true;
      return route.fulfill({ json: { snapshot: { ...saved, manifest: native }, incompatible: [], affected: 1 } });
    }
    if (url.searchParams.has('commit')) expect(url.searchParams.get('commit')).toBe(commit);
    return route.fulfill({ json: { items: [ref], snapshots: validated ? [...pins, saved] : pins,
      projects: [], incompatible: [], files: url.searchParams.has('commit') ? Object.values(paths).flat() : undefined } });
  });
  await rulesets(page);
  await choose(page, /version/i, /^main ·/);
  for (const [name, files] of [['Falco rules files', paths.falcoPaths], ['Prempti rules files', paths.premptiPaths]] as const) {
    await expect(button(page, /^validate/i)).toBeDisabled();
    const input = page.getByRole('combobox', { name });
    for (const file of [...files].reverse()) {
      await input.click();
      await input.fill(file);
      await page.getByRole('option', { name: file, exact: true }).click();
    }
    await input.press('Escape');
    await page.getByRole('button', { name: 'Move ' + files[0] + ' up' }).press('Enter');
  }
  // Enforce must persist alongside both ordered file lists after reload.
  await choose(page, /mode/i, /enforce/i);
  // Inspect must send the exact draft order without ever calling validation.
  await button(page, /^Inspect$/).click();
  const inspector = page.getByRole('dialog', { name: 'Inspect rules' });
  await expect(inspector).toContainText('Inspect an open operation');
  await inspector.getByRole('button', { name: 'Native open rule' }).click();
  await expect(inspector).toContainText('output: file=%fd.name');
  expect(validated).toBe(false);
  expect(state.writes).toBe(0);
  await page.keyboard.press('Escape');
  await button(page, /^validate/i).click();
  await button(page, /^Review rules/).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByText('Native open rule')).toBeVisible();
  await expect(dialog.getByText(/Native tool rule/)).toBeVisible();
  await page.keyboard.press('Escape');
  await button(page, /^continue/i).click();
  expect(state.writes).toBe(0);
  await button(page, /^activate/i).click();
  await expect.poll(() => state.global).toEqual({ mode: 'enforce', snapshotId: saved.id });
  await rulesets(page);
  await expect(page.getByLabel('Mode', { exact: true })).toHaveValue('enforce');
  for (const file of Object.values(paths).flat()) await expect(panel(page)).toContainText(file);
  await button(page, /Choose other files/).click();
  for (const files of Object.values(paths)) {
    await expect(page.getByRole('button', { name: 'Move ' + files[0] + ' up' })).toBeDisabled();
    await expect(page.getByRole('button', { name: 'Move ' + files[1] + ' up' })).toBeEnabled();
  }
});
