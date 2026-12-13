import { expect, test } from '@playwright/test';

// A reviewer starts with a mixed inventory, narrows it by numeric resources
// and an available command, then reloads the same tab to revisit that view.
test('combines workspace column filters, keeps sort on reload and restores all rows', async ({ page }) => {
  const rows = ['API sandbox', 'Previous sandbox'].map((name, i) => ({
    id: 'workspace-' + i, name, ownerId: i === 0 ? 'operator' : 'engineer', ownerName: i === 0 ? 'Operator' : 'Engineer',
    desiredState: i === 0 ? 'stopped' : 'deleted', observedState: i === 0 ? 'stopped' : 'deleted',
    version: 1, resources: { cpuCount: 4, memoryMiB: 8192, diskMiB: 65536 },
    currentOperationId: null, canStart: i === 0, services: [], lastActivityAt: null,
    lifecycle: { current: i === 0 ? 'stopped' : 'deleted', mode: 'settled', next: null },
  }));
  const requests: string[] = [];
  await page.route('**/api/v1/**', route => {
    const url = new URL(route.request().url());
    expect(route.request().method()).toBe('GET');
    if (url.pathname.endsWith('/session')) return route.fulfill({ json: {
      user: { id: 'operator', role: 'administrator' }, mode: 'normal', installationState: 'active', permissions: [], csrfToken: 'fixture',
    } });
    if (url.pathname === '/api/v1/workspaces') {
      requests.push(url.search);
      const items = rows.filter(row => (!url.searchParams.has('excludeDeleted') || row.observedState !== 'deleted') &&
        row.resources.cpuCount >= Number(url.searchParams.get('minCpu') || 0));
      return route.fulfill({ json: { items, nextCursor: null } });
    }
    const item = rows.find(row => url.pathname === '/api/v1/workspaces/' + row.id);
    if (item) return route.fulfill({ json: item });
    return route.fulfill({ status: 404, json: {} });
  });
  await page.goto('/workspaces/');
  await page.getByLabel('Show deleted workspaces').check();
  await expect(page.getByRole('link', { name: 'Previous sandbox' })).toBeVisible();
  await page.getByLabel('Current state', { exact: true }).selectOption('stopped');
  await page.getByLabel('Resource sort metric').selectOption('memory');
  await page.getByRole('button', { name: 'Sort by Memory' }).click();
  const resources = page.getByRole('columnheader', { name: 'Resources' });
  await expect(resources).toHaveAttribute('aria-sort', 'descending');
  await page.getByRole('button', { name: 'Column filters', exact: true }).click();
  await page.getByLabel('Minimum vCPU').fill('3');
  await page.getByLabel('Minimum memory (MiB)').fill('1024');
  await page.getByLabel('Minimum disk (MiB)').fill('4096');
  await page.getByLabel('Available action').selectOption('start');
  await page.getByRole('button', { name: 'Apply filters' }).click();
  await expect(page.getByRole('link', { name: 'API sandbox' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Previous sandbox' })).toHaveCount(0);
  await page.reload();
  await expect(resources).toHaveAttribute('aria-sort', 'descending');
  await expect(page.getByRole('list', { name: 'Applied filters' })).toContainText('Start');
  await expect(page.getByRole('link', { name: 'API sandbox' })).toBeVisible();
  expect(requests.some(query => {
    const params = new URLSearchParams(query);
    return params.get('minCpu') === '3' && params.get('sortBy') === 'memory' && params.get('direction') === 'desc';
  })).toBe(true);
  // On a narrow screen, entire filters move to a new row while each
  // label stays on one line and fits inside its chip.
  await page.setViewportSize({ width: 390, height: 844 });
  const chips = page.getByRole('list', { name: 'Applied filters' }).getByRole('listitem');
  await expect(chips).toHaveCount(6);
  // The exported stylesheet must keep tags visibly distinct from the table
  // surface in either theme, including when the OS color scheme changes.
  for (const scheme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme: scheme });
    await expect(chips.first()).toHaveCSS('background-color',
      scheme === 'light' ? 'rgb(229, 219, 255)' : 'rgb(95, 61, 196)');
  }
  const layout = await chips.evaluateAll(items => items.map(item => {
    const label = item.querySelector('span')!;
    const text = document.createRange();
    text.selectNodeContents(label);
    return { top: item.getBoundingClientRect().top, lines: text.getClientRects().length,
      fits: label.scrollWidth <= label.clientWidth };
  }));
  expect(layout.every(chip => chip.lines === 1 && chip.fits)).toBe(true);
  expect(new Set(layout.map(chip => chip.top)).size).toBeGreaterThan(1);
  await expect(page.getByText('Applied filters (6)', { exact: true })).toBeVisible();
  const removeState = page.getByRole('button', { name: 'Remove Current state · Stopped' });
  await removeState.focus();
  await removeState.press('Enter');
  await expect(page.getByLabel('Current state', { exact: true })).toHaveValue('');
  await expect(page.getByText('Applied filters (5)', { exact: true })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Remove Show deleted workspaces' })).toBeFocused();
  await page.getByRole('button', { name: 'Clear all', exact: true }).click();
  await expect(chips).toHaveCount(0);
  await expect(resources).toHaveAttribute('aria-sort', 'descending');
  await page.getByLabel('Show deleted workspaces').check();
  await expect(page.getByRole('link', { name: 'Previous sandbox' })).toBeVisible();
});

// A pending power transition replaces the Services controls without painting a patch over the row in either theme.
test('shows disabled service icons while the workspace is stopping', async ({ page }) => {
  await page.route('**/api/v1/**', route => {
    const path = new URL(route.request().url()).pathname;
    if (path === '/api/v1/session') return route.fulfill({ json: {
      user: { id: 'owner', role: 'member' }, mode: 'normal', installationState: 'active', permissions: [],
    } });
    if (path === '/api/v1/workspaces') return route.fulfill({ json: { items: [{
      id: 'stopping-workspace', name: 'Stopping sandbox', ownerId: 'owner', desiredState: 'stopped',
      observedState: 'stopping', currentOperationId: 'stop-operation', version: 3, services: [],
      resources: { cpuCount: 2, memoryMiB: 4096, diskMiB: 65536 },
      lifecycle: { current: 'ready', next: 'stopped', mode: 'transitioning', workflowOperationId: 'stop-operation' },
    }], nextCursor: null } });
    return route.fulfill({ status: 404, json: {} });
  });
  await page.goto('/workspaces/');
  const row = page.getByRole('row').filter({ has: page.getByRole('link', { name: 'Stopping sandbox' }) });
  const servicesIndex = await page.getByRole('columnheader', { name: 'Services' }).evaluate(th => (th as HTMLTableCellElement).cellIndex);
  const cell = row.getByRole('cell').nth(servicesIndex);
  for (const scheme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme: scheme });
    await expect(page.locator('html')).toHaveAttribute('data-mantine-color-scheme', scheme);
    await expect(cell.locator('.mantine-Loader-root')).toHaveCount(0);
    await expect(cell.locator('[data-probe-marker="minus"]')).toHaveCount(3);
    for (const name of ['Claude Code', 'VS Code', 'SSH']) {
      await expect(cell.getByRole('button', { name: name + ' · Unavailable' })).toBeDisabled();
    }
  }
});

// Both signed-in views follow the same gate. Only the clicking tab reaches
// the local helper after its probe has passed.
for (const scenario of ['fresh launch', 'retained resume', 'required hook failure'] as const) {
  test(`shows the Claude probe in both views during a ${scenario}`, async ({ page, context }) => {
    const resume = scenario === 'retained resume';
    const failed = scenario === 'required hook failure';
    const row = { id: 'fresh', name: 'Shared project', ownerId: 'owner', version: 1,
      desiredState: resume ? 'stopped' : 'running', observedState: resume ? 'stopped' : 'starting',
      currentOperationId: resume ? null : 'launch', services: [],
      serviceStates: (resume ? {} : { 'code-server': 'starting', 'claude-code': 'starting', ssh: 'starting' }) as Record<string, string>,
      serviceReasons: {} as Record<string, string>,
      requestableServices: ['code-server', 'claude-code', 'ssh'], resources: { cpuCount: 1, memoryMiB: 1024, diskMiB: 4096 },
      lifecycle: { current: resume ? 'stopped' : 'provisioned', next: resume ? null : 'vm-running',
        mode: resume ? 'stable' : 'transitioning', workflowOperationId: resume ? null : 'launch' } };
    const detail = await context.newPage();
    const posts: string[] = [];
    let release!: () => void;
    const held = new Promise<void>(resolve => { release = resolve; });
    const changed = new Promise<void>(resolve => {
      let streams = 0;
      void context.route('**/api/v1/workspaces/service-events', async route => {
        if (++streams === 2) resolve();
        await held;
        await route.fulfill({ contentType: 'text/event-stream',
          body: 'retry: 60000\nevent: workspace.services.changed\ndata: {"workspaceId":"fresh"}\n\n' });
      });
    });
    await context.route('**/api/v1/**', route => {
      const path = new URL(route.request().url()).pathname;
      if (path.endsWith('/service-events')) return route.fallback();
      if (route.request().method() !== 'GET') posts.push(path);
      if (path.endsWith('/session')) return route.fulfill({ json: { user: { id: 'owner', role: 'member' },
        mode: 'normal', installationState: 'active', permissions: [], csrfToken: 'fixture' } });
      if (path === '/api/v1/workspaces') return route.fulfill({ json: { items: [row], nextCursor: null } });
      if (path === '/api/v1/workspaces/fresh') return route.fulfill({ json: row });
      if (path === '/api/v1/operations/launch') return route.fulfill({ json: { id: 'launch', type: resume ? 'start' : 'provision', status: 'running', steps: [] } });
      return route.fulfill({ status: 404, json: {} });
    });
    await context.route('http://127.0.0.1:48652/**', async route => {
      const origin = route.request().headers().origin ?? '';
      const headers = { 'Access-Control-Allow-Origin': origin, 'Access-Control-Allow-Headers': 'Content-Type',
        'Access-Control-Allow-Private-Network': 'true', 'Access-Control-Allow-Methods': 'POST' };
      if (route.request().method() === 'OPTIONS') return route.fulfill({ status: 204, headers });
      posts.push(new URL(route.request().url()).pathname);
      expect(route.request().frame().page()).toBe(page);
      expect(route.request().postDataJSON()).toEqual({ workspace: row.id, account: 'owner' });
      await held;
      if (failed) {
        await route.fulfill({ status: 409, headers, contentType: 'application/problem+json',
          json: { code: 'workspace.required_hook_failed', title: 'Workspace setup failed', detail: 'Required hook failed' } });
      } else {
        await route.fulfill({ status: 204, headers });
      }
    });
    try {
      await Promise.all([page.goto('/workspaces/'), detail.goto('/workspaces/?id=fresh')]);
      const initial = resume ? 'Claude Code · Unavailable' : 'Claude Code · Starting';
      for (const view of [page, detail]) {
        await expect(view.getByRole('button', { name: initial })).toBeDisabled();
      }
      await changed;
      expect(posts).toEqual([]);
      row.desiredState = 'running';
      row.observedState = 'running';
      row.currentOperationId = 'launch';
      row.serviceStates = { 'code-server': 'starting', 'claude-code': 'available', ssh: 'available' };
      if (failed) {
        row.requestableServices = [];
        for (const id of Object.keys(row.serviceStates)) {
          row.serviceStates[id] = 'failed';
          row.serviceReasons[id] = 'Required hook failed';
        }
      }
      release();
      if (failed) {
        const probes = detail.getByRole('region', { name: 'Probes' });
        for (const name of ['Claude Code', 'SSH', 'VS Code']) {
          await expect(probes.getByText(`${name} · Failed`, { exact: true })).toBeVisible();
        }
        await expect(probes.getByText('Required hook failed', { exact: true }).first()).toBeVisible();
      }
      for (const view of [page, detail]) {
        if (failed) {
          const failedIcon = view.getByRole('button', { name: 'Claude Code · Failed' });
          await expect(failedIcon).toBeDisabled();
          await expect(failedIcon.locator('[data-probe-marker="failed"]')).toBeVisible();
          await failedIcon.locator('..').hover();
          const tooltip = view.getByRole('tooltip');
          await expect(tooltip).toContainText('Claude Code · Failed');
          await expect(tooltip).toContainText('Required hook failed');
        } else {
          await expect(view.getByRole('button', { name: 'Open in Claude Code' })).toBeEnabled();
          await expect(view.getByRole('button', { name: 'VS Code · Starting' })).toBeDisabled();
        }
        await expect(view.getByRole('dialog')).toHaveCount(0);
      }
      if (!failed) {
        await page.getByRole('button', { name: 'Open in Claude Code' }).click();
        await expect.poll(() => posts).toEqual(['/v1/claude-launch']);
      } else {
        expect(posts).toEqual([]);
      }
      expect(context.pages()).toHaveLength(2);
    } finally { release(); }
  });
}

// Each completion pushes the matching second-page row into the inventory.
// A pending request in detail must leave the other healthy link interactive.
for (const first of ['ssh', 'code-server'] as const) {
  test(`keeps both views usable when ${first} finishes first`, async ({ page, context }) => {
    const detail = await context.newPage();
    const row = { id: 'project', name: 'Shared project', ownerId: 'owner', version: 4, desiredState: 'running',
      observedState: 'running', currentOperationId: 'start', serviceStates: { ssh: 'starting', 'code-server': 'starting' },
      requestableServices: ['ssh', 'code-server'],
      resources: { cpuCount: 1, memoryMiB: 1024, diskMiB: 4096 },
      lifecycle: { current: 'container-ready', next: 'ready', mode: 'transitioning', workflowOperationId: 'start' } };
    const sample = { ...row, id: 'other', name: 'Another project', serviceStates: { ssh: 'available', 'code-server': 'available' } };
    const reads: string[] = [];
    const opens: string[] = [];
    const local: string[] = [];
    const streams = new Set<() => void>();
    const setup = ['Installing requested VS Code extensions.'];
    let finish!: () => void;
    const pending = new Promise<void>(resolve => { finish = resolve; });
    async function invalidate() {
      await expect.poll(() => streams.size).toBe(2);
      const current = [...streams];
      streams.clear();
      current.forEach(release => release());
    }
    await context.route('**/api/v1/**', async route => {
      const url = new URL(route.request().url());
      if (url.pathname.endsWith('/session')) return route.fulfill({ json: { user: { id: 'owner', role: 'member' },
        mode: 'normal', installationState: 'active', permissions: [], csrfToken: 'fixture' } });
      if (url.pathname.endsWith('/logs')) {
        return route.fulfill({ contentType: 'text/event-stream', body: 'retry: 75\n' + setup.map((text, i) =>
          `event: workspace.log\nid: ${i + 1}\ndata: ${JSON.stringify({ text: text + '\n' })}\n\n`).join('') });
      }
      if (url.pathname.endsWith('/service-events')) {
        await new Promise<void>(resolve => streams.add(resolve));
        return route.fulfill({ contentType: 'text/event-stream',
          body: 'retry: 50\nevent: workspace.services.changed\ndata: {"workspaceId":"project"}\n\n' });
      }
      if (url.pathname === '/api/v1/workspaces') {
        reads.push(url.search);
        const next = url.searchParams.get('cursor') === 'page-two';
        const included = !url.searchParams.has('service') || row.serviceStates[first] === 'available';
        return route.fulfill({ json: { items: next ? (included ? [row] : []) : [sample], nextCursor: next ? null : 'page-two' } });
      }
      if (url.pathname.endsWith('/service-opens')) {
        opens.push(route.request().postDataJSON().service);
        await pending;
        if (first === 'code-server') return route.fulfill({ status: 204 });
        return route.fulfill({ status: 201, json: { exchangeUrl: 'https://workspace.test/_shiftbox/entry?grant=one' } });
      }
      if (url.pathname.endsWith('/project')) return route.fulfill({ json: row });
      if (url.pathname.endsWith('/start')) return route.fulfill({ json: { id: 'start', type: 'start', status: 'running', steps: [] } });
      return route.fulfill({ status: 404, json: {} });
    });
    await context.route('https://workspace.test/**', route => route.fulfill({ contentType: 'text/html', body: 'Project workbench' }));
    await context.route('http://127.0.0.1:48652/**', route => {
      local.push(new URL(route.request().url()).pathname);
      return route.fulfill({ headers: { 'Access-Control-Allow-Origin': new URL(page.url()).origin }, json: { alias: 'shiftbox-project' } });
    });
    try {
      await Promise.all([page.goto('/workspaces/'), detail.goto('/workspaces/?id=project')]);
      await page.getByRole('button', { name: 'Column filters' }).click();
      await page.getByLabel('Available service').selectOption(first === 'ssh' ? 'ssh' : 'ide');
      await page.getByRole('button', { name: 'Apply filters' }).click();
      await page.getByRole('button', { name: 'Next page' }).click();
      await expect(page.getByText('No workspaces on this page.')).toBeVisible();
      await detail.getByRole('tab', { name: 'Logs' }).click();
      await expect(detail.getByRole('region', { name: 'Workspace launch output' })).toContainText(setup[0]);
      const waiting = first === 'ssh' ? 'VS Code · Starting' : 'SSH · Starting';
      await expect(detail.getByRole('button', { name: waiting })).toBeDisabled();
      expect(opens).toEqual([]);
      row.serviceStates[first] = 'available';
      await invalidate();
      const ready = first === 'ssh' ? 'Connect with SSH' : 'Open VS Code in a new tab';
      await expect(page.getByRole('link', { name: row.name })).toBeVisible();
      await expect(page.getByRole('button', { name: ready })).toBeEnabled();
      await expect(detail.getByRole('button', { name: ready })).toBeEnabled();
      expect(reads.some(read => new URLSearchParams(read).get('cursor') === 'page-two' && new URLSearchParams(read).get('service') === first)).toBe(true);
      expect(local).toEqual([]);
      const second = first === 'ssh' ? 'code-server' : 'ssh';
      row.serviceStates[second] = 'available';
      setup.push('Could not install all requested VS Code extensions.');
      await invalidate();
      const trigger = detail.getByRole('button', { name: second === 'ssh' ? 'Connect with SSH' : 'Open VS Code in a new tab' });
      await trigger.focus();
      await trigger.press('Enter');
      await expect.poll(() => opens).toEqual([second]);
      finish();
      await expect(detail.getByRole('region', { name: 'Probes' }).getByText('VS Code · Available')).toBeVisible();
      await expect(page.getByRole('button', { name: 'Open VS Code in a new tab' })).toBeVisible();
      if (second === 'ssh') {
        const dialog = detail.getByRole('dialog', { name: 'Connect with SSH' });
        await expect(dialog.getByText('ssh shiftbox-project')).toBeVisible();
        await dialog.press('Escape');
        await expect(detail.getByRole('button', { name: 'Connect with SSH' })).toBeFocused();
        expect(local).toEqual(['/v1/ssh-alias']);
      } else {
        await expect.poll(() => context.pages().filter(tab => tab.url().startsWith('https://workspace.test/')).length).toBe(1);
        expect(local).toEqual([]);
      }
      await expect(detail.getByRole('region', { name: 'Workspace launch output' })).toContainText(setup[1]);
      await page.getByRole('button', { name: `Actions for ${row.name}` }).click();
      const setupLogs = page.getByRole('menuitem', { name: 'View setup logs' });
      const logsURL = await setupLogs.getAttribute('href');
      expect(logsURL).toContain('id=project');
      row.serviceStates[first] = 'failed';
      row.requestableServices = [second];
      await invalidate();
      await expect(page.getByText('No workspaces on this page.')).toBeVisible();
      await expect(detail.getByRole('button', { name: ready })).toHaveCount(0);
      await page.goto(logsURL!);
      await expect(page.getByRole('tab', { name: 'Logs' })).toHaveAttribute('aria-selected', 'true');
      await expect(page.getByRole('region', { name: 'Workspace launch output' })).toContainText(setup[1]);
    } finally {
      finish();
      for (const release of streams) release();
    }
  });
}

// Policy and grant mutations send a scope-wide refresh even with no new probe
// result. A reconnect restores only the latest authorized controls. A prior
// local failure belongs to the retired grant and must never replay the click.
test('retires revoked actions and local handoffs on coalesced refresh and reconnect', async ({ page, context }) => {
  const detail = await context.newPage();
  const row = { id: 'granted', name: 'Granted project', ownerId: 'developer', version: 5,
    desiredState: 'running', observedState: 'running', currentOperationId: null,
    serviceStates: { ssh: 'available', 'claude-code': 'available' } as Record<string, string>,
    requestableServices: ['ssh', 'claude-code'], resources: { cpuCount: 1, memoryMiB: 1024, diskMiB: 4096 },
    lifecycle: { current: 'ready', next: null, mode: 'settled' } };
  const other = { ...row, id: 'other', name: 'Unrelated project', ownerId: 'admin', serviceStates: { ssh: 'available' },
    requestableServices: ['ssh'] };
  let signedIn = true;
  const actions: string[] = [];
  const streams = new Set<(frame: string) => void>();
  async function deliver(frame: string) {
    await expect.poll(() => streams.size).toBe(2);
    const subscribers = [...streams];
    streams.clear();
    subscribers.forEach(send => send(frame));
  }
  await context.route('**/auth/login', route => route.fulfill({ contentType: 'text/html', body: '<h1>Sign in</h1>' }));
  await context.route('**/api/v1/**', async route => {
    const { pathname } = new URL(route.request().url());
    if (pathname.endsWith('/session')) return signedIn ? route.fulfill({ json: { user: { id: 'admin', role: 'administrator' },
      mode: 'normal', installationState: 'active', permissions: [], csrfToken: 'fixture' } }) :
      route.fulfill({ status: 401, contentType: 'application/problem+json', json: { type: 'about:blank', status: 401, code: 'auth.required', title: 'Sign in', requestId: 'fixture' } });
    if (pathname.endsWith('/service-events')) {
      if (!signedIn) return route.fulfill({ status: 204 });
      const frame = await new Promise<string>(resolve => streams.add(resolve));
      return route.fulfill({ contentType: 'text/event-stream', body: 'retry: 50\n' + frame + '\n\n' });
    }
    if (pathname.endsWith('/service-opens')) {
      actions.push(route.request().postDataJSON().service);
      return route.fulfill({ status: 204 });
    }
    if (pathname.endsWith('/workspaces')) return route.fulfill({ json: { items: [row, other], nextCursor: null } });
    if (pathname.endsWith('/granted')) return route.fulfill({ json: row });
    return route.fulfill({ status: 404, json: {} });
  });
  await context.route('http://127.0.0.1:48652/**', route => {
    actions.push(new URL(route.request().url()).pathname);
    return route.fulfill({ status: 404, headers: { 'Access-Control-Allow-Origin': new URL(page.url()).origin }, json: {} });
  });
  try {
    await Promise.all([page.goto('/workspaces/'), detail.goto('/workspaces/?id=granted')]);
    const target = page.getByRole('row').filter({ has: page.getByRole('link', { name: row.name }) });
    const unaffected = page.getByRole('row').filter({ has: page.getByRole('link', { name: other.name }) });
    await target.getByRole('button', { name: 'Connect with SSH' }).click();
    await expect(target.getByText('SSH command unavailable')).toBeVisible();
    await expect(detail.getByText('SSH command unavailable')).toHaveCount(0);
    delete row.serviceStates['claude-code'];
    row.requestableServices = ['ssh'];
    // The initial Claude tick and its policy removal coalesce before either
    // viewer refetches. Neither stale tick can launch a native application.
    await deliver('event: workspace.services.changed\ndata: {"workspaceId":"granted"}\n\nevent: workspace.services.refresh\ndata: {}');
    for (const view of [target, detail]) {
      await expect(view.getByRole('button', { name: 'Open in Claude Code' })).toHaveCount(0);
      await expect(view.getByRole('button', { name: 'Connect with SSH' })).toBeEnabled();
    }
    row.serviceStates = {};
    row.requestableServices = [];
    await deliver('event: workspace.services.refresh\ndata: {}');
    for (const view of [target, detail]) {
      await expect(view.getByRole('button', { name: 'Connect with SSH' })).toHaveCount(0);
      await expect(view.getByText('SSH command unavailable')).toHaveCount(0);
    }
    await expect(unaffected.getByRole('button', { name: 'Connect with SSH' })).toBeEnabled();
    // A new connection refreshes authority even if its first frame is only a comment.
    row.serviceStates = { ssh: 'available' };
    row.requestableServices = ['ssh'];
    await deliver(': connected');
    await expect(detail.getByRole('button', { name: 'Connect with SSH' })).toBeEnabled();
    await expect(target.getByRole('button', { name: 'Connect with SSH' })).toBeEnabled();
    await expect.poll(() => streams.size).toBe(2);
    signedIn = false;
    await deliver(': closing');
    for (const view of [page, detail]) {
      await expect(view).toHaveURL(/\/auth\/login#session-ended$/);
      await expect(view.getByRole('button', { name: 'Connect with SSH' })).toHaveCount(0);
    }
    expect(actions).toEqual(['ssh', '/v1/ssh-alias']);
    expect(context.pages()).toHaveLength(2);
  } finally {
    for (const send of streams) send(': closing');
  }
});
