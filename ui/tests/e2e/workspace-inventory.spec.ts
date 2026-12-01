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
test('shows a transparent service loader while the workspace is stopping', async ({ page }) => {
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
  const loader = cell.locator('.mantine-Loader-root');
  for (const scheme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme: scheme });
    await expect(page.locator('html')).toHaveAttribute('data-mantine-color-scheme', scheme);
    await expect(loader).toBeVisible();
    await expect(cell.getByRole('button')).toHaveCount(0);
    const backgrounds = await loader.evaluate(element => {
      const colors: string[] = [];
      for (let el: Element | null = element; el && el.tagName !== 'TD'; el = el.parentElement) {
        colors.push(getComputedStyle(el).backgroundColor);
      }
      return colors;
    });
    expect(backgrounds.every(color => color === 'rgba(0, 0, 0, 0)' || color === 'transparent')).toBe(true);
  }
});
