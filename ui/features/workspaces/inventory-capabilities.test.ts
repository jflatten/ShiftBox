import { QueryClient } from '@tanstack/react-query';
import { applyInventoryCapabilities } from './inventory-capabilities';
import type { Workspace } from './workspace';

const originalFetch = globalThis.fetch;
let client: QueryClient;
beforeEach(() => { client = new QueryClient({ defaultOptions: { queries: { retry: false } } }); });
afterEach(() => { client.clear(); globalThis.fetch = originalFetch; });

function row(id: string, changes: Partial<Workspace> = {}): Workspace {
  return {
    id, name: id, ownerId: 'owner', templateId: 'project', templateRevision: 1,
    platformRelease: 'release', currentOperationId: null, desiredState: 'running', observedState: 'running',
    resources: { cpuCount: 2, memoryMiB: 4096, diskMiB: 16384 }, version: 1,
    retentionDeadline: null, lastActivityAt: null, lifecycle: { current: 'ready', next: null, workflowOperationId: null, mode: 'settled' },
    ...changes,
  };
}

function options(extra: Partial<Parameters<typeof applyInventoryCapabilities>[1]> = {}) {
  return { accountId: 'owner', signal: new AbortController().signal, direction: 'asc' as const, client, ...extra };
}

function json(value: unknown) { return { ok: true, json: async () => value } as Response; }

// Command availability comes from the authorized detail. An operation disables
// lifecycle commands while its permitted interrupt and preview entries still work.
test('filters enabled menu commands and reuses detail reads across inventory polls', async () => {
  const rows = [row('idle'), row('deploy', { currentOperationId: 'op' }), row('deleted', { desiredState: 'deleted', observedState: 'deleted' })];
  const details = [row('idle'), row('deploy', { currentOperationId: 'op', canInterruptDeployment: true, canOpenPreviews: true, previewPorts: [3000] })];
  globalThis.fetch = jest.fn(async (input, init) => {
    expect(init?.method).toBeUndefined();
    return json(details.find(item => String(input) === '/api/v1/workspaces/' + item.id));
  });
  for (const [action, expected] of [['preview', 'deploy'], ['interrupt', 'deploy'], ['delete', 'idle'], ['stop', 'idle']]) {
    expect((await applyInventoryCapabilities(rows, options({ action }))).map(item => item.id)).toEqual([expected]);
  }
  expect(fetch).toHaveBeenCalledTimes(2);
  await applyInventoryCapabilities(rows, options({ action: 'ide', accountId: 'different' }));
  expect(fetch).toHaveBeenCalledTimes(4);
});

// A configured SSH alias is local to the signed-in account. VS Code filtering
// needs no helper lookup, and offline or malformed aliases cannot match SSH.
test('reads live services on demand and preserves server order for filters', async () => {
  const rows = [row('zeta', { services: ['code-server', 'ssh'] }), row('test', { services: ['ssh'] }), row('alpha', { services: ['code-server', 'ssh'] }), row('off', { observedState: 'stopped' })];
  globalThis.fetch = jest.fn(async input => {
    const url = new URL(String(input));
    expect(url.hostname).toBe('127.0.0.1');
    expect(url.searchParams.get('account')).toBe('owner');
    return json({ alias: url.searchParams.get('workspace') === 'test' ? 'shiftbox-test' : 'invalid' });
  });
  expect((await applyInventoryCapabilities(rows, options({ service: 'ide' }))).map(item => item.id)).toEqual(['zeta', 'alpha']);
  expect(fetch).not.toHaveBeenCalled();
  expect((await applyInventoryCapabilities(rows, options({ service: 'ssh' }))).map(item => item.id)).toEqual(['test']);
  expect((await applyInventoryCapabilities(rows, options({ service: 'none' }))).map(item => item.id)).toEqual(['off']);
  expect((await applyInventoryCapabilities(rows, options({ sort: 'services' }))).map(item => item.id)).toEqual(['off', 'alpha', 'zeta', 'test']);
  expect(fetch).toHaveBeenCalledTimes(3);
});

// Claude-enabled stopped rows remain discoverable through the service filter without probing or starting the guest.
test('filters and sorts the Claude Code service on stopped workspaces', async () => {
  const rows = [row('alpha', { desiredState: 'stopped', observedState: 'stopped', services: ['claude-code'] }), row('bravo', { observedState: 'stopped' })];
  globalThis.fetch = jest.fn();
  expect((await applyInventoryCapabilities(rows, options({ service: 'claude-code' }))).map(item => item.id)).toEqual(['alpha']);
  expect((await applyInventoryCapabilities(rows, options({ service: 'none' }))).map(item => item.id)).toEqual(['bravo']);
  expect((await applyInventoryCapabilities(rows, options({ sort: 'services' }))).map(item => item.id)).toEqual(['bravo', 'alpha']);
  expect(fetch).not.toHaveBeenCalled();
});

// Filtering a stopped workspace uses the authorized service projection before its helper can report readiness.
test('filters stopped SSH and VS Code without probing or waking the workspace', async () => {
  const rows = [row('sleeping', { desiredState: 'stopped', observedState: 'stopped', services: ['ssh', 'code-server'] })];
  globalThis.fetch = jest.fn();
  for (const service of ['ssh', 'ide']) {
    expect(await applyInventoryCapabilities(rows, options({ service }))).toEqual(rows);
  }
  expect(await applyInventoryCapabilities(rows, options({ service: 'none' }))).toEqual([]);
  expect(fetch).not.toHaveBeenCalled();
});

// Canceling a superseded action filter releases its read requests and prevents
// the remaining off-page rows from starting requests.
test('bounds concurrent detail reads and stops the queue on cancellation', async () => {
  const controller = new AbortController();
  const pending: AbortSignal[] = [];
  globalThis.fetch = jest.fn((_input, init) => new Promise((_resolve, reject) => {
    const signal = init!.signal!;
    pending.push(signal);
    signal.addEventListener('abort', () => reject(signal.reason), { once: true });
  }));
  const rows = Array.from({ length: 30 }, (_, index) => row('row-' + index));
  const result = applyInventoryCapabilities(rows, options({ sort: 'actions', signal: controller.signal }));
  await Promise.resolve();
  expect(pending.length).toBeGreaterThan(0);
  expect(pending.length).toBeLessThanOrEqual(6);
  controller.abort();
  await expect(result).rejects.toBeDefined();
  expect(pending.every(signal => signal.aborted)).toBe(true);
});

// Port-specific preview commands participate in ordering. A changed workspace
// version immediately drops a permission the next controller detail withdraws.
test('orders actual action sets with stable ties and rechecks version changes', async () => {
  const rows = [row('last', { name: 'Same' }), row('first', { name: 'Same' }), row('other'), row('history', { desiredState: 'deleted', observedState: 'deleted' })];
  let version = 1;
  globalThis.fetch = jest.fn(async input => {
    const id = String(input).split('/').at(-1)!;
    const workspace = rows.find(item => item.id === id)!;
    return json({ ...workspace, version, canOpenPreviews: version === 1, previewPorts: [id === 'other' ? 8080 : 3000] });
  });
  const sorted = await applyInventoryCapabilities(rows, options({ sort: 'actions' }));
  expect(sorted.map(item => item.id)).toEqual(['first', 'last', 'other', 'history']);
  const descending = await applyInventoryCapabilities(rows, options({ sort: 'actions', direction: 'desc' }));
  expect(descending.map(item => item.id)).toEqual(['history', 'other', 'first', 'last']);
  expect(fetch).toHaveBeenCalledTimes(3);
  version++;
  expect(await applyInventoryCapabilities([{ ...rows[0], version }], options({ action: 'preview' }))).toEqual([]);
  expect(fetch).toHaveBeenCalledTimes(4);
});

// When one controller detail fails, the inventory reports that failure, releases
// other in-flight detail reads, and never starts looking up the rest of the list.
test('stops sibling reads and pending rows after a controller failure', async () => {
  const pending: { signal: AbortSignal; reject: (error: Error) => void }[] = [];
  globalThis.fetch = jest.fn((_input, init) => new Promise((_resolve, reject) => {
    const signal = init!.signal!;
    pending.push({ signal, reject });
    signal.addEventListener('abort', () => reject(signal.reason), { once: true });
  }));
  const rows = Array.from({ length: 30 }, (_, index) => row('row-' + index));
  const result = applyInventoryCapabilities(rows, options({ sort: 'actions' }));
  await Promise.resolve();
  const started = pending.length;
  expect(started).toBeGreaterThan(1);
  pending[0].reject(new Error('Connection closed'));
  await expect(result).rejects.toThrow('controller is unavailable');
  expect(pending.slice(1).every(request => request.signal.aborted)).toBe(true);
  expect(fetch).toHaveBeenCalledTimes(started);
  expect(started).toBeLessThan(rows.length);
});
