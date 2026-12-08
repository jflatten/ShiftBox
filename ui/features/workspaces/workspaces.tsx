'use client';

import { useRef, useState } from 'react';
import { Anchor, Button, Checkbox, Group, NativeSelect, Paper, Stack, Table, Text, Title } from '@mantine/core';
import { useSessionStorage } from '@mantine/hooks';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useControllerUnavailable } from '../../app/providers';
import { ShiftBoxShell } from '../../components/app-shell';
import { APIProblemView } from '../../components/api-problem';
import { ControllerUnavailableError } from '../../lib/api-problem';
import { controllerPollInterval, controllerReadOptions } from '../../lib/query-client';
import { SignInChoices } from '../session/sign-in';
import { ProjectCatalog } from '../templates/project-catalog';
import { useProjectCatalog, type TemplateRevision } from '../templates/use-templates';
import { useSession } from '../../lib/use-session';
import { LaunchFlow } from './launch-flow';
import { WorkspaceDetail } from './workspace-detail';
import { WorkspaceInventoryRow } from './workspace-inventory-row';

import { appliedInventoryFilters, InventoryFiltersControl, InventoryFilterSummary, InventoryHeaders, type InventoryFilterKey } from './inventory-controls';
import { readInventoryPage, usesCapabilityIndex, useWorkspaceServiceEvents, type InventoryView } from './inventory-query';
import { workspaceMilestones, workspaceState, workspaceURL } from './workspace';

export function Workspaces({ workspaceId, ownerId, launch = false, showLogs = false }: {
  workspaceId: string | null;
  ownerId?: string | null;
  launch?: boolean;
  showLogs?: boolean;
}) {
  const session = useSession();
  const unavailable = useControllerUnavailable();
  const visibleSession = session.session ?? session.cachedSession;
  const current = visibleSession?.mode === 'normal' && visibleSession.installationState === 'active' ? visibleSession : undefined;
  const sessionUnavailable = session.error instanceof ControllerUnavailableError;
  return (
    <ShiftBoxShell session={unavailable ? visibleSession : session.session} alerts={[]} error={sessionUnavailable ? undefined : session.error ?? undefined}>
      {!current ? (
        <>
          <Title order={1}>Workspaces</Title>
          {session.isPending ? <Text role="status">Checking your session…</Text> : null}
          {session.data === null ? <SignInChoices /> : null}
        </>
      ) : (
        <div style={{ display: 'contents' }} inert={sessionUnavailable && !unavailable}>
          {launch ? <LaunchFlow key={current.user.id} csrfToken={current.csrfToken}
            gitUserID={current.permissions.includes('git.manage') ? current.user.id : undefined}>
            {onReview => <WorkspaceLaunchPicker userID={current.user.id} admin={current.role === 'administrator'} onReview={onReview} />}
          </LaunchFlow>
            : workspaceId ? <WorkspaceDetail key={workspaceId} id={workspaceId} showLogs={showLogs} userId={current.user.id} csrfToken={current.csrfToken}
                admin={current.role === 'administrator'} />
              : <WorkspaceList key={`${current.user.id}/${ownerId ?? ''}`} ownerId={ownerId} csrfToken={current.csrfToken}
                accountId={current.user.id} admin={current.role === 'administrator'} />}
        </div>
      )}
    </ShiftBoxShell>
  );
}

function WorkspaceLaunchPicker({ userID, admin, onReview }: {
  userID: string; admin: boolean; onReview: (project: TemplateRevision) => void;
}) {
  const catalog = useProjectCatalog(userID, admin);
  return <>
    <Anchor href="/workspaces/">All workspaces</Anchor>
    <Title order={1}>Launch workspace</Title>
    <ProjectCatalog catalog={catalog} onProjectAction={onReview} />
  </>;
}

function WorkspaceList({ ownerId, csrfToken, accountId, admin }: {
  ownerId?: string | null; csrfToken: string; accountId: string; admin: boolean;
}) {
  const unavailable = useControllerUnavailable();
  const client = useQueryClient();
  useWorkspaceServiceEvents(accountId);
  const [view, setView] = useSessionStorage<InventoryView>({
    key: `shiftbox.workspaces.view.${accountId}.${admin ? 'admin' : 'member'}.${ownerId ?? 'all'}`,
    defaultValue: { state: '', showDeleted: false, sort: null, filters: {} }, getInitialValueInEffect: false,
  });
  const { state, showDeleted, filters, sort } = view;
  const [onlyMine, setOnlyMine] = useSessionStorage({
    key: `shiftbox.workspaces.onlyMine.${accountId}`, defaultValue: false, getInitialValueInEffect: false,
  });
  const showOwnerFilter = admin && !ownerId;
  const filteringMine = showOwnerFilter && onlyMine;
  const stateSelect = useRef<HTMLSelectElement>(null);
  const applied = appliedInventoryFilters(view, admin, filteringMine);
  const selectedOwner = filteringMine ? accountId : ownerId;
  const [cursors, setCursors] = useState<string[]>([]);
  const capabilityIndex = usesCapabilityIndex(view);
  const [capabilityPage, setCapabilityPage] = useState(0);
  const cursor = capabilityIndex ? undefined : cursors.at(-1);
  function resetPage() {
    setCursors([]);
    setCapabilityPage(0);
  }
  function changeView(update: Partial<InventoryView>) {
    setView({ ...view, ...update });
    resetPage();
  }
  function changeShowDeleted(checked: boolean) {
    changeView({ showDeleted: checked, state: !checked && state === 'deleted' ? '' : state });
  }
  function changeOnlyMine(checked: boolean) {
    setOnlyMine(checked);
    resetPage();
  }
  function removeFilter(key: InventoryFilterKey) {
    switch (key) {
      case 'state': return changeView({ state: '' });
      case 'showDeleted': return changeShowDeleted(false);
      case 'onlyMine': return changeOnlyMine(false);
      default: {
        const remaining = { ...filters };
        delete remaining[key];
        changeView({ filters: remaining });
      }
    }
  }
  const page = useQuery({
    queryKey: ['workspaces', 'list', accountId, admin, selectedOwner ?? '', view, cursor ?? ''],
    ...controllerReadOptions,
    refetchInterval: capabilityIndex ? 30_000 : controllerPollInterval,
    queryFn: ({ signal }) => readInventoryPage(view, selectedOwner, cursor, client, accountId, signal),
  });
  const readUnavailable = page.error instanceof ControllerUnavailableError;
  const data = !page.isError || readUnavailable ? page.data : undefined;
  const pageSize = 50;
  const index = capabilityIndex
    ? Math.min(capabilityPage, Math.max(0, Math.ceil((data?.items.length ?? 0) / pageSize) - 1))
    : cursors.length;
  const rows = capabilityIndex ? data?.items.slice(index * pageSize, (index + 1) * pageSize) : data?.items;
  const hasNext = capabilityIndex ? (data?.items.length ?? 0) > (index + 1) * pageSize : !!data?.nextCursor;
  const hasColumnFilters = Object.values(filters).some(Boolean);
  const states = showDeleted ? [...workspaceMilestones, 'deleted'] : workspaceMilestones;
  return (
    <Stack gap="lg" inert={readUnavailable && !unavailable}>
      <Group justify="space-between" align="flex-start">
        <Stack gap={4}>
          <Title order={1}>Workspaces</Title>
          <Text c="dimmed" size="sm">{ownerId ? 'Workspaces for the selected user.' : 'Your development environments, resources, and lifecycle status.'}</Text>
        </Stack>
        {ownerId ? <Anchor href="/workspaces/">All workspaces</Anchor> : <Anchor href="/templates/" fw={600}>
          <Group component="span" gap="xs" wrap="nowrap">
            Launch Project
            <svg width="18" height="18" viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" aria-hidden="true">
              <path d="M4 10h11m-5-5 5 5-5 5" />
            </svg>
          </Group>
        </Anchor>}
      </Group>
      <Paper withBorder radius="md" p="md">
        <Stack gap="md">
          <Group justify="space-between" align="flex-end">
            <Group align="flex-end">
              <NativeSelect ref={stateSelect} label="Current state" value={state} data={[
                { value: '', label: 'All states' }, ...states.map(value => ({ value, label: workspaceState(value) })),
              ]} onChange={event => { changeView({ state: event.currentTarget.value }); }} />
              <Checkbox label="Show deleted workspaces" checked={showDeleted} mb={8}
                onChange={event => changeShowDeleted(event.currentTarget.checked)} />
              {showOwnerFilter ? <Checkbox label="Only my workspaces" checked={onlyMine} mb={8}
                onChange={event => changeOnlyMine(event.currentTarget.checked)} /> : null}
              <InventoryFiltersControl admin={admin} filters={filters} onApply={next => changeView({ filters: next })} />
            </Group>
            <Button variant="default" onClick={() => {
              if (capabilityIndex) {
                void client.invalidateQueries({ queryKey: ['workspaces', 'detail'], refetchType: 'none' });
              }
              void page.refetch();
            }}>Refresh</Button>
          </Group>
          <InventoryFilterSummary applied={applied} onRemove={removeFilter} focusToolbar={() => stateSelect.current?.focus()}
            onClear={() => {
              if (filteringMine) setOnlyMine(false);
              changeView({ state: '', showDeleted: false, filters: {} });
            }} />
          {page.isError && !readUnavailable ? <Stack align="flex-start">
            <APIProblemView error={page.error} />
            <Button variant="default" onClick={() => void page.refetch()}>Retry</Button>
          </Stack> : null}
          {page.isPending ? <Text role="status">Loading workspaces…</Text> : null}
          {data && data.items.length === 0 ? <Stack align="center" py="xl" gap="xs">
            <Text fw={600}>{index > 0 ? 'No workspaces on this page.' : state || filteringMine || hasColumnFilters ? 'No workspaces match this filter.' : 'No workspaces yet.'}</Text>
            <Text size="sm" c="dimmed">{hasColumnFilters ? 'Change or clear your column filters.' : filteringMine ? 'Clear the filters to see other owners’ workspaces.' : state ? 'Choose another state or clear the filters.' :
              cursor ? 'Return to the previous page to see more workspaces.' :
              showDeleted ? 'Launch a workspace from a project to get started.' : 'Launch a workspace to get started, or show deleted workspaces to view history.'}</Text>
          </Stack> : null}
          {data || (page.isPending && (sort || hasColumnFilters)) ? (
            <Table.ScrollContainer minWidth={admin ? 800 : 680}>
              <Table aria-label="Workspaces" highlightOnHover verticalSpacing="md">
                <InventoryHeaders admin={admin} sort={sort} onSort={next => changeView({ sort: next })} />
                <Table.Tbody>
                  {rows?.map(workspace => (
                    <WorkspaceInventoryRow key={accountId + ':' + workspace.id} row={workspace} href={workspaceURL(workspace.id)} csrfToken={csrfToken} accountId={accountId} showOwner={admin} />
                  ))}
                </Table.Tbody>
              </Table>
            </Table.ScrollContainer>
          ) : null}
          <Group justify="space-between">
            <Text size="sm" c="dimmed" role="status">{rows ? `${rows.length} ${rows.length === 1 ? 'workspace' : 'workspaces'} on this page` : 'Workspace list unavailable'}</Text>
            <Group gap="xs">
              <Button variant="default" disabled={index === 0 || page.isPending} onClick={() => {
                if (capabilityIndex) setCapabilityPage(index - 1);
                else setCursors(current => current.slice(0, -1));
              }}>Previous page</Button>
              <Text size="sm">Page {index + 1}</Text>
              <Button variant="default" disabled={!hasNext} onClick={() => {
                if (capabilityIndex) setCapabilityPage(index + 1);
                else if (data?.nextCursor) setCursors([...cursors, data.nextCursor]);
              }}>Next page</Button>
            </Group>
          </Group>
        </Stack>
      </Paper>
    </Stack>
  );
}
