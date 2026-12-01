import { QueryClient, QueryObserver, type FetchQueryOptions } from '@tanstack/react-query';
import { availableWorkspaceCommands, workspaceDetailOptions } from './workspace-commands';
import { workspaceSSHOptions } from './workspace-ssh-service';
import { servicesTransitioning, workspaceName, type Workspace } from './workspace';

const commandLabels = {
  interrupt: 'Stop deployment', start: 'Start', stop: 'Stop', rebuild: 'Rebuild', ide: 'Open IDE',
  'repair-ide': 'Open repair IDE', repair: 'Start repair', retry: 'Exit repair and retry setup',
  update: 'Update now', preview: 'Open preview', 'open-workspace': 'Open workspace',
  progress: 'View progress', delete: 'Delete workspace',
} as const;

export const inventoryActionOptions = Object.entries(commandLabels).map(([value, label]) => ({ value, label }));

type Command = { value: keyof typeof commandLabels; label: string; disabled: boolean; port?: number };

// The row and the inventory use the same entries. A busy lifecycle command can
// remain visible in its menu, but is excluded from available-action searches.
export function inventoryMenuCommands(workspace?: Workspace, progressId = workspace?.currentOperationId) {
  const available = availableWorkspaceCommands(workspace);
  const busy = !!workspace?.currentOperationId;
  const commands: Command[] = [];
  const add = (value: Command['value'], disabled = false, port?: number) => {
    commands.push({ value, label: port === undefined ? commandLabels[value] : `${commandLabels[value]} ${port}`, disabled, port });
  };
  if (available.interrupt) add('interrupt');
  else if (available.lifecycle) add(available.lifecycle, busy);
  if (available.rebuild) add('rebuild', busy);
  if (workspace?.canOpenIde) add('ide');
  if (workspace?.canOpenRepair) add('repair-ide');
  if (available.lifecycle && workspace?.canStartRepair) add('repair', busy);
  if (available.lifecycle && workspace?.canRetryAfterRepair) add('retry', busy);
  if (available.update) add('update', busy);
  if (workspace?.canOpenPreviews) {
    for (const port of workspace.previewPorts ?? []) add('preview', false, port);
  }
  add('open-workspace');
  if (progressId) add('progress');
  if (available.delete) add('delete', busy);
  return commands;
}

interface InventoryOptions {
  client: QueryClient;
  accountId: string;
  service?: string;
  action?: string;
  sort?: 'services' | 'actions';
  direction: 'asc' | 'desc';
  signal: AbortSignal;
}

type RowCommands = { row: Workspace; labels: string[] };

const byLabel = new Intl.Collator('en', { numeric: true, sensitivity: 'base' });

// Subscribe for the lifetime of this inventory read. TanStack cancels an
// unobserved fetch on abort but keeps it for a menu or another active filter.
async function readShared<T>(options: FetchQueryOptions<T, Error, T, string[]>, { client, signal }: InventoryOptions) {
  signal.throwIfAborted();
  const observer = new QueryObserver(client, { ...options, enabled: false });
  const release = observer.subscribe(() => {});
  signal.addEventListener('abort', release, { once: true });
  try {
    const data = await client.fetchQuery(options);
    signal.throwIfAborted();
    return data;
  } finally {
    signal.removeEventListener('abort', release);
    release();
  }
}

async function inspectRow(row: Workspace, options: InventoryOptions): Promise<string[] | null> {
  const labels: string[] = [];
  if (options.service || options.sort === 'services') {
    const services = servicesTransitioning(row) ? [] : row.services;
    const ide = services?.includes('code-server') === true;
    const claude = services?.includes('claude-code') === true;
    if ((options.service === 'ide' && !ide) || (options.service === 'claude-code' && !claude) ||
      (options.service === 'none' && (ide || claude))) return null;
    const needsAlias = options.sort === 'services' || options.service === 'ssh' || options.service === 'none';
    const ssh = needsAlias && services?.includes('ssh') && (
      (row.desiredState === 'stopped' && row.observedState === 'stopped') ||
      (row.desiredState === 'running' && row.observedState === 'running' &&
        !!await readShared(workspaceSSHOptions(row.id, options.accountId), options)));
    if ((options.service === 'ssh' && !ssh) || (options.service === 'none' && ssh)) return null;
    if (options.sort === 'services') {
      if (claude) labels.push('Open in Claude Code');
      if (ide) labels.push('Open VS Code');
      if (ssh) labels.push('SSH');
    }
  }
  if (options.action || options.sort === 'actions') {
    let workspace = row;
    const actionsFromList = options.sort !== 'actions' && (options.action === 'open-workspace' || options.action === 'progress');
    if (!actionsFromList && !(row.desiredState === 'deleted' && row.observedState === 'deleted')) {
      const query = workspaceDetailOptions(row.id, options.accountId);
      const cached = options.client.getQueryData(query.queryKey);
      // The list can report a new lifecycle operation before the usual detail
      // refresh. Keep reads bounded when otherwise unchanged rows poll again.
      const changed = cached && (cached.version < row.version || cached.currentOperationId !== row.currentOperationId ||
        cached.desiredState !== row.desiredState || cached.observedState !== row.observedState);
      workspace = await readShared({ ...query, staleTime: changed ? 0 : 30_000 }, options);
    }
    const enabled = inventoryMenuCommands(workspace).filter(command => !command.disabled);
    if (options.action && !enabled.some(command => command.value === options.action)) return null;
    if (options.sort === 'actions') labels.push(...enabled.map(command => command.label));
  }
  return labels.sort(byLabel.compare);
}

export async function applyInventoryCapabilities(rows: Workspace[], options: InventoryOptions): Promise<Workspace[]> {
  options.signal.throwIfAborted();
  if (!options.service && !options.action && !options.sort) return rows;
  const stop = new AbortController();
  const readOptions = { ...options, signal: AbortSignal.any([options.signal, stop.signal]) };
  const labels: (string[] | null)[] = new Array(rows.length);
  let next = 0;
  async function worker() {
    while (next < rows.length) {
      readOptions.signal.throwIfAborted();
      const index = next++;
      labels[index] = await inspectRow(rows[index], readOptions);
    }
  }
  try {
    await Promise.all(Array.from({ length: Math.min(rows.length, 6) }, worker));
  } finally {
    stop.abort();
  }
  options.signal.throwIfAborted();
  const matches: RowCommands[] = [];
  rows.forEach((row, index) => {
    const keys = labels[index];
    if (keys !== null) matches.push({ row, labels: keys });
  });
  if (options.sort) {
    const direction = options.direction === 'asc' ? 1 : -1;
    matches.sort((a, b) => direction * compareLabels(a.labels, b.labels)
      || byLabel.compare(workspaceName(a.row), workspaceName(b.row)) || a.row.id.localeCompare(b.row.id));
  }
  return matches.map(match => match.row);
}

function compareLabels(a: string[], b: string[]) {
  for (let i = 0; i < Math.min(a.length, b.length); i++) {
    const order = byLabel.compare(a[i], b[i]);
    if (order) return order;
  }
  return a.length - b.length;
}
