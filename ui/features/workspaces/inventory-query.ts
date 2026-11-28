import type { QueryClient } from '@tanstack/react-query';
import { readControllerJSON } from '../../lib/api-problem';
import { applyInventoryCapabilities } from './inventory-capabilities';
import type { InventoryFilters, InventorySort } from './inventory-controls';
import type { Workspace } from './workspace';

interface InventoryPage {
  items: Workspace[];
  nextCursor: string | null;
}

export interface InventoryView {
  state: string;
  showDeleted: boolean;
  filters: InventoryFilters;
  sort: InventorySort;
}

export function usesCapabilityIndex({ filters, sort }: InventoryView) {
  return !!(filters.action || filters.service || sort?.by === 'actions' || sort?.by === 'services');
}

function activityBoundary(date: string, nextDay: boolean) {
  // Users enter local dates. An exclusive next midnight includes the entire
  // selected day, including on a daylight-saving transition.
  const boundary = new Date(date + 'T00:00:00');
  if (nextDay) boundary.setDate(boundary.getDate() + 1);
  return boundary.toISOString();
}

export async function readInventoryPage(view: InventoryView, owner: string | null | undefined,
  cursor: string | undefined, client: QueryClient, accountId: string, signal: AbortSignal): Promise<InventoryPage> {
  const { state, filters, sort } = view;
  const params = new URLSearchParams();
  if (owner) params.set('owner', owner);
  if (state) params.set('lifecycleState', state);
  if (!view.showDeleted) params.set('excludeDeleted', 'true');
  for (const key of ['name', 'ownerName', 'minCpu', 'maxCpu', 'minMemory', 'maxMemory', 'minDisk', 'maxDisk',
    'activityMissing', 'nextState', 'lifecycleMode'] as const) {
    const value = filters[key];
    if (value) params.set(key, value);
  }
  if (filters.activityFrom) params.set('activityFrom', activityBoundary(filters.activityFrom, false));
  if (filters.activityBefore) params.set('activityBefore', activityBoundary(filters.activityBefore, true));
  const capabilitySort = sort?.by === 'services' || sort?.by === 'actions' ? sort.by : undefined;
  if (sort && !capabilitySort) {
    params.set('sortBy', sort.by);
    params.set('direction', sort.direction);
  }

  function readPage(after?: string) {
    if (after) params.set('cursor', after);
    return readControllerJSON<InventoryPage>('/api/v1/workspaces' + (params.size ? '?' + params : ''), { signal, cache: 'no-store' });
  }
  if (!usesCapabilityIndex(view)) return readPage(cursor);

  // SSH reachability belongs to this browser's helper and menu commands depend
  // on the signed-in account. Collect all server matches before comparing them.
  const rows = new Map<string, Workspace>();
  const seenCursors = new Set<string>();
  let page = await readPage();
  for (;;) {
    for (const row of page.items) rows.set(row.id, row);
    if (!page.nextCursor) break;
    if (seenCursors.has(page.nextCursor)) throw new Error('Workspace pagination did not advance');
    seenCursors.add(page.nextCursor);
    page = await readPage(page.nextCursor);
  }
  const items = await applyInventoryCapabilities([...rows.values()], {
    accountId, client, signal, service: filters.service, action: filters.action,
    sort: capabilitySort, direction: sort?.direction ?? 'asc',
  });
  return { items, nextCursor: null };
}
