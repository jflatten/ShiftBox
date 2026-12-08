import { useState } from 'react';
import { Table } from '@mantine/core';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { WorkspaceInventoryRow } from './workspace-inventory-row';
import type { Workspace } from './workspace';
import { Providers } from '../../app/providers';
import { appliedInventoryFilters, InventoryFiltersControl, InventoryFilterSummary, InventoryHeaders, type InventoryFilters, type InventorySort } from './inventory-controls';

// An unusually long workspace filter can be truncated visually. Hovering
// the chip must still reveal the complete field name and original value.
test('exposes the full label of a width-limited filter chip', () => {
  const name = 'regional-engineering-'.repeat(12);
  const applied = appliedInventoryFilters({ state: '', showDeleted: false, filters: { name } }, true, false);
  render(<Providers><InventoryFilterSummary applied={applied} onRemove={jest.fn()} onClear={jest.fn()} focusToolbar={jest.fn()} /></Providers>);
  expect(screen.getByRole('listitem')).toHaveAttribute('title', `Workspace name · ${name}`);
});

function SortTable({ admin = true }: { admin?: boolean }) {
  const [sort, setSort] = useState<InventorySort>(null);
  return <Table><InventoryHeaders admin={admin} sort={sort} onSort={setSort} /></Table>;
}

// Keyboard sorting cycles through both directions and back to the default.
// Switching resource metrics moves the active sort to the requested dimension.
test('cycles header sorting and distinguishes CPU, memory and disk', async () => {
  const user = userEvent.setup();
  render(<Providers><SortTable /></Providers>);
  const header = screen.getByRole('columnheader', { name: 'Workspace' });
  const button = within(header).getByRole('button', { name: 'Sort by Workspace' });
  button.focus();
  await user.keyboard('{Enter}');
  expect(header).toHaveAttribute('aria-sort', 'ascending');
  await user.keyboard(' ');
  expect(header).toHaveAttribute('aria-sort', 'descending');
  await user.keyboard('{Enter}');
  expect(header).not.toHaveAttribute('aria-sort');
  const resources = screen.getByRole('columnheader', { name: 'Resources' });
  await user.selectOptions(within(resources).getByRole('combobox', { name: 'Resource sort metric' }), 'memory');
  expect(resources).toHaveAttribute('aria-sort', 'ascending');
  await user.click(within(resources).getByRole('button', { name: 'Sort by Memory' }));
  expect(resources).toHaveAttribute('aria-sort', 'descending');
  await user.selectOptions(within(resources).getByRole('combobox'), 'disk');
  expect(resources).toHaveAttribute('aria-sort', 'ascending');
  await user.click(screen.getByRole('button', { name: 'Sort by Actions' }));
  expect(resources).not.toHaveAttribute('aria-sort');
});

// Applying a compound query is explicit. Invalid limits and reversed dates
// must be explained before the caller receives any inventory change.
test('applies validated ranges, owner and service together', async () => {
  const user = userEvent.setup();
  const onApply = jest.fn();
  function FilterHarness() {
    const [filters, setFilters] = useState<InventoryFilters>({});
    return <>
      <InventoryFiltersControl admin filters={filters} onApply={next => { onApply(next); setFilters(next); }} />
      <InventoryFilterSummary applied={appliedInventoryFilters({ state: '', showDeleted: false, filters }, true, false)}
        onRemove={jest.fn()} onClear={jest.fn()} focusToolbar={jest.fn()} />
    </>;
  }
  render(<Providers><FilterHarness /></Providers>);
  const toggle = screen.getByRole('button', { name: /Column filters/ });
  expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await user.click(toggle);
  await user.type(screen.getByLabelText('Owner name'), '  Taylor  ');
  await user.type(screen.getByLabelText('Minimum vCPU'), '8');
  await user.type(screen.getByLabelText('Maximum vCPU'), '2');
  fireEvent.change(screen.getByLabelText('Activity from'), { target: { value: '2026-11-10' } });
  fireEvent.change(screen.getByLabelText('Activity through'), { target: { value: '2026-11-08' } });
  await user.selectOptions(screen.getByLabelText('Available service'), 'ssh');
  expect(onApply).not.toHaveBeenCalled();
  await user.click(screen.getByRole('button', { name: 'Apply filters' }));
  expect(screen.getByLabelText('Maximum vCPU')).toHaveAttribute('aria-invalid', 'true');
  expect(screen.getByLabelText('Activity through')).toHaveAttribute('aria-invalid', 'true');
  expect(onApply).not.toHaveBeenCalled();
  await user.clear(screen.getByLabelText('Maximum vCPU'));
  await user.type(screen.getByLabelText('Maximum vCPU'), '10');
  fireEvent.change(screen.getByLabelText('Activity through'), { target: { value: '2026-11-10' } });
  await user.click(screen.getByRole('button', { name: 'Apply filters' }));
  expect(onApply).toHaveBeenLastCalledWith({
    ownerName: 'Taylor', minCpu: '8', maxCpu: '10', activityFrom: '2026-11-10', activityBefore: '2026-11-10', service: 'ssh',
  });
  expect(toggle).toHaveAttribute('aria-expanded', 'false');
  expect(toggle).toHaveFocus();
  const summary = screen.getByRole('list', { name: 'Applied filters' });
  expect(within(summary).getByText('Owner name · Taylor')).toBeVisible();
  expect(within(summary).getByText('Available service · SSH')).toBeVisible();
  await user.click(toggle);
  const panel = screen.getByRole('dialog', { name: 'Column filters' });
  await user.click(within(panel).getByRole('button', { name: 'Reset fields' }));
  expect(onApply).toHaveBeenCalledTimes(1);
  await user.click(within(panel).getByRole('button', { name: 'Apply filters' }));
  expect(onApply).toHaveBeenLastCalledWith({});
});

// Missing activity is exclusive of date ranges, and non-administrators
// cannot choose another owner or sort by the hidden owner column.
test('handles missing activity and hides the owner controls from members', async () => {
  const user = userEvent.setup();
  const onApply = jest.fn();
  render(<Providers><SortTable admin={false} /><InventoryFiltersControl admin={false}
    filters={{ activityFrom: '2026-11-01' }} onApply={onApply} /></Providers>);
  expect(screen.queryByRole('columnheader', { name: 'Owner' })).toBeNull();
  await user.click(screen.getByRole('button', { name: /Column filters/ }));
  expect(screen.queryByLabelText('Owner name')).toBeNull();
  await user.click(screen.getByLabelText('No recorded activity'));
  expect(screen.getByLabelText('Activity from')).toBeDisabled();
  await user.click(screen.getByRole('button', { name: 'Apply filters' }));
  expect(onApply).toHaveBeenCalledWith({ activityMissing: 'true' });
});

// The requesting tab reserves its browser destination during the click. An SSH
// click instead waits for its own 204 before asking the local helper for an alias.
test.each(['code-server', 'ssh'] as const)('opens only the selected %s once its probe is available', async service => {
  const row = { id: 'work', name: 'Editor project', ownerId: 'owner', version: 7, currentOperationId: 'launch',
    desiredState: 'running', observedState: 'provisioning', services: [],
    serviceStates: { 'code-server': 'starting', ssh: 'starting' }, requestableServices: ['code-server', 'ssh'],
    resources: { cpuCount: 1, memoryMiB: 1024, diskMiB: 2048 },
    lifecycle: { current: 'provisioned', next: 'ready', mode: 'transitioning' } } as unknown as Workspace;
  let complete!: (response: Response) => void;
  const previous = globalThis.fetch;
  const calls: string[] = [];
  const navigate = jest.fn();
  const tab = { opener: window, closed: false, close: jest.fn(),
    document: { createElement: () => ({ click: navigate }) } } as unknown as Window;
  const popup = jest.spyOn(window, 'open').mockReturnValue(tab);
  globalThis.fetch = jest.fn(async (input, init) => {
    const url = String(input);
    calls.push(url);
    if (url.includes('/v1/ssh-alias?')) return { ok: true, json: async () => ({ alias: 'shiftbox-project' }) } as Response;
    expect(url).toBe('/api/v1/workspaces/work/service-opens');
    expect(init?.method).toBe('POST');
    expect(JSON.parse(String(init?.body))).toEqual({ service, operationId: 'launch' });
    return new Promise<Response>(resolve => { complete = resolve; });
  });
  try {
    const name = service === 'ssh' ? 'SSH' : 'VS Code';
    const view = render(serviceRow(row));
    const starting = screen.getByRole('button', { name: name + ' · Starting' });
    expect(starting).toBeDisabled();
    fireEvent.click(starting);
    expect(calls).toEqual([]);
    view.rerender(serviceRow({ ...row, serviceStates: { ...row.serviceStates, [service]: 'available' } }));
    const action = screen.getByRole('button', { name: service === 'ssh' ? 'Connect with SSH' : 'Open VS Code in a new tab' });
    fireEvent.click(action);
    expect(popup).toHaveBeenCalledTimes(service === 'code-server' ? 1 : 0);
    expect(calls).toHaveLength(1);
    expect(navigate).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    await act(async () => complete({ ok: true, status: service === 'ssh' ? 204 : 201,
      json: async () => ({ exchangeUrl: 'https://work.ide.test/_shiftbox/entry?grant=one' }) } as Response));
    if (service === 'ssh') {
      expect(await screen.findByRole('dialog')).toHaveTextContent('ssh shiftbox-project');
      expect(calls).toHaveLength(2);
    } else {
      await waitFor(() => expect(navigate).toHaveBeenCalledTimes(1));
      expect(calls).toHaveLength(1);
    }
  } finally {
    globalThis.fetch = previous;
    popup.mockRestore();
  }
});

const readyProject: Workspace = {
  id: 'project', name: 'Shared project', ownerId: 'owner', version: 5, templateId: 'project-template', templateRevision: 1,
  platformRelease: 'test', currentOperationId: 'startup', desiredState: 'running', observedState: 'running',
  lastActivityAt: null, retentionDeadline: null, lifecycle: { current: 'container-ready', next: 'ready', mode: 'transitioning', workflowOperationId: 'startup' },
  resources: { cpuCount: 1, memoryMiB: 1024, diskMiB: 2048 }, services: ['code-server', 'ssh', 'claude-code'],
  requestableServices: ['code-server', 'ssh', 'claude-code'], serviceStates: { 'code-server': 'available', ssh: 'available', 'claude-code': 'available' },
};

function serviceRow(row: Workspace) {
  return <Providers><Table><Table.Tbody><WorkspaceInventoryRow row={row} href="/workspaces/?id=project" csrfToken="token"
    accountId="owner" showOwner={false} /></Table.Tbody></Table></Providers>;
}

function localProblem(status: number, code: string, title: string): Response {
  return { ok: false, status, headers: { get: () => 'application/problem+json' },
    json: async () => ({ status, code, title, type: 'about:blank', requestId: 'fixture' }) } as unknown as Response;
}

// A failed shared prerequisite blocks every entry. A browser failure, deadline,
// stale proof and recovery each update only that service and never replay a click.
test('renders shared and individual service outcomes through recovery', () => {
  const previous = globalThis.fetch;
  globalThis.fetch = jest.fn();
  const popup = jest.spyOn(window, 'open');
  try {
    const view = render(serviceRow({ ...readyProject, services: [], serviceStates: {
      'code-server': 'starting', ssh: 'starting', 'claude-code': 'starting' } }));
    for (const name of ['Claude Code', 'VS Code', 'SSH']) {
      const starting = screen.getByRole('button', { name: name + ' · Starting' });
      expect(starting).toBeDisabled();
      expect(starting.querySelector('[data-probe-marker="minus"]')).toBeVisible();
    }
    const reason = 'Required workspace setup failed. Review the setup log and retry.';
    view.rerender(serviceRow({ ...readyProject, services: [], requestableServices: [],
      serviceStates: { 'code-server': 'failed', ssh: 'failed', 'claude-code': 'failed' },
      serviceReasons: { 'code-server': reason, ssh: reason, 'claude-code': reason } }));
    expect(screen.queryByText(reason)).not.toBeInTheDocument();
    for (const name of ['Claude Code', 'VS Code', 'SSH']) {
      const failed = screen.getByRole('button', { name: name + ' · Failed' });
      expect(failed).toBeDisabled();
      expect(failed.querySelector('[data-probe-marker="failed"]')).toBeVisible();
    }
    for (const [state, label, reason] of [
      ['failed', 'Failed', 'VS Code could not start.'],
      ['timed_out', 'Timed out', 'VS Code did not start within twelve minutes.'],
      ['unknown', 'Status unknown', undefined],
    ] as const) {
      view.rerender(serviceRow({ ...readyProject, services: ['ssh', 'claude-code'], requestableServices: ['ssh', 'claude-code'],
        serviceStates: { ...readyProject.serviceStates, 'code-server': state }, serviceReasons: reason ? { 'code-server': reason } : {} }));
      expect(screen.queryByText('VS Code · ' + label)).not.toBeInTheDocument();
      if (reason) expect(screen.queryByText(reason)).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /Open VS Code/ })).not.toBeInTheDocument();
      expect(screen.getByRole('button', { name: /Connect with SSH/ })).toBeEnabled();
      expect(screen.getByRole('button', { name: /Open in Claude Code/ })).toBeEnabled();
    }
    view.rerender(serviceRow(readyProject));
    expect(screen.getByRole('button', { name: /Open VS Code/ }).closest('td')).toHaveTextContent(/^$/);
    expect(screen.getByRole('button', { name: /Open VS Code/ })).toBeEnabled();
    expect(globalThis.fetch).not.toHaveBeenCalled();
    expect(popup).not.toHaveBeenCalled();
  } finally {
    globalThis.fetch = previous;
    popup.mockRestore();
  }
});

// A loopback error belongs to the computer that clicked. A second authorized
// view sees healthy services throughout and never tries to launch a client.
test.each([
  ['alias', /Connect with SSH/, /Local Helper setup/i],
  ['pairing', /Open in Claude Code/, /pair ShiftBox Local Helper/i],
  ['desktop', /Open in Claude Code/, /update Claude Desktop/i],
] as const)('keeps a local %s problem on the requesting computer', async (problem, action, guidance) => {
  const previous = globalThis.fetch;
  globalThis.fetch = jest.fn(async input => {
    if (String(input).includes('/service-opens')) return { ok: true, status: 204 } as Response;
    if (problem === 'alias') return { ok: false, status: 404 } as Response;
    if (problem === 'pairing') return localProblem(403, 'helper.pairing_required', 'Open or pair ShiftBox Local Helper for this account');
    return localProblem(409, 'claude.desktop_update_required', 'Install or update Claude Desktop to version 2.31226.0 or later');
  });
  try {
    const requester = within(render(serviceRow(readyProject)).container);
    const observer = within(render(serviceRow(readyProject)).container);
    fireEvent.click(requester.getByRole('button', { name: action }));
    expect(await requester.findByText(guidance)).toBeVisible();
    expect(observer.queryByText(guidance)).toBeNull();
    for (const view of [requester, observer]) {
      expect(view.getByRole('button', { name: /Open in Claude Code/ })).toBeEnabled();
      expect(view.getByRole('button', { name: /Connect with SSH/ })).toBeEnabled();
      expect(view.getByRole('button', { name: action })).toBeEnabled();
    }
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(globalThis.fetch).toHaveBeenCalledTimes(problem === 'alias' ? 2 : 1);
  } finally {
    globalThis.fetch = previous;
  }
});

// A late local alias response cannot finish an interrupted SSH handoff after
// the controller has withdrawn proof. Recovery offers a new explicit action.
test('ends local SSH handoff when proof expires during alias lookup', async () => {
  const previous = globalThis.fetch;
  let alias!: (response: Response) => void;
  globalThis.fetch = jest.fn(async input => String(input).includes('/service-opens') ?
    { ok: true, status: 204 } as Response : new Promise<Response>(resolve => { alias = resolve; }));
  try {
    const view = render(serviceRow(readyProject));
    fireEvent.click(screen.getByRole('button', { name: /Connect with SSH/ }));
    await waitFor(() => expect(globalThis.fetch).toHaveBeenCalledTimes(2));
    view.rerender(serviceRow({ ...readyProject, services: ['code-server', 'claude-code'], requestableServices: ['code-server', 'claude-code'],
      serviceStates: { ...readyProject.serviceStates, ssh: 'unknown' } }));
    expect(screen.queryByRole('button', { name: /Connect with SSH/ })).not.toBeInTheDocument();
    await act(async () => alias({ ok: true, json: async () => ({ alias: 'shiftbox-project' }) } as Response));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByText('Opening SSH…')).toBeNull();
    view.rerender(serviceRow(readyProject));
    expect(screen.getByRole('button', { name: /Connect with SSH/ })).toBeEnabled();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(globalThis.fetch).toHaveBeenCalledTimes(2);
  } finally {
    globalThis.fetch = previous;
  }
});
