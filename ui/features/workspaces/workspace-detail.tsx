import { OwnerTimeline } from '../security/alerts';
import { useEffect, useId, useRef, useState } from 'react';
import { Alert, Anchor, Box, Button, Checkbox, Group, Modal, Paper, Scroller, SimpleGrid, Stack, Tabs, Text, TextInput, Title } from '@mantine/core';
import { useQueryClient } from '@tanstack/react-query';
import { useControllerUnavailable } from '../../app/providers';
import { APIProblemView } from '../../components/api-problem';
import { HistoricalLaunchPerformance, LaunchPerformance } from './launch-performance';
import { WorkflowStepper } from '../../components/workflow-stepper';
import { ControllerUnavailableError, readProblem } from '../../lib/api-problem';
import { providerLabel } from '../../lib/provider-label';
import { useOperation } from '../../lib/use-operation';
import { consumeWorkspaceLaunchFocus, workspaceName, workspaceState, type Workspace } from './workspace';
import { WorkspaceLifecycleStatus, WorkspaceStatus, WorkspaceTime } from './workspace-summary';
import { useWorkspaceServices, WorkspaceProbes, WorkspaceServiceFeedback, WorkspaceServices } from './workspace-services';
import { useWorkspaceServiceEvents } from './inventory-query';
import { RetentionWarning } from './retention';
import { WorkspaceConnectionGrants } from './connection-grants';
import { WorkspaceKeepAlive } from './keep-alive';
import { WorkspaceImageCache } from './workspace-image-cache';
import { WorkspaceLogs } from './workspace-logs';
import { availableWorkspaceCommands, openWorkspaceEntry, useWorkspaceCommand, useWorkspaceDetail, workspaceDetailOptions, type WorkspaceService } from './workspace-commands';

const probeNames = { 'code-server': 'Code-server' } satisfies Record<NonNullable<Workspace['probes']>[number]['id'], string>;

export function WorkspaceDetail({ id, userId, csrfToken, admin, showLogs = false }: { id: string; userId: string; csrfToken: string; admin: boolean; showLogs?: boolean }) {
  const unavailable = useControllerUnavailable();
  const client = useQueryClient();
  useWorkspaceServiceEvents(userId);
  const workspace = useWorkspaceDetail(id, userId);
  const readUnavailable = workspace.error instanceof ControllerUnavailableError;
  const data = !workspace.isError || readUnavailable ? workspace.data : undefined;
  const entry = useWorkspaceServices(data, userId, csrfToken);
  const repairDescriptionId = useId();
  const [section, setSection] = useState<string | null>(showLogs ? 'logs' : 'overview');
  const [operationId, setOperationId] = useState<string>();
  const [operationBusy, setOperationBusy] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const workspaceHeading = useRef<HTMLHeadingElement>(null);
  const progressHeading = useRef<HTMLHeadingElement>(null);
  const progressFocus = useRef<{ id: string; trigger: Element | null }>(undefined);
  const recordedWorkflow = data?.lifecycle.workflowOperationId;
  const displayedOperation = data?.currentOperationId
    ? recordedWorkflow ?? data.currentOperationId
    : operationBusy ? operationId : recordedWorkflow ?? operationId;
  const { lifecycle: action, rebuild, interrupt, update, delete: canDelete } = availableWorkspaceCommands(data);
  const { run: requestAction, submitting, error, setError } = useWorkspaceCommand(data, csrfToken, workspace.refetch,
    (action, acceptedId, trigger) => {
      if (action === 'stop' || action === 'delete') entry.cancel();
      if (action === 'start') {
        client.setQueryData<Workspace>(workspaceDetailOptions(id, userId).queryKey, current =>
          current ? { ...current, launchOperationId: acceptedId } : current);
      }
      progressFocus.current = { id: acceptedId, trigger };
      setOperationBusy(true);
      setOperationId(acceptedId);
      setSection('overview');
      if (action === 'delete') setConfirmDelete(false);
    });
  const busy = !!data?.currentOperationId || operationBusy || !!submitting;
  const maintenance = data?.maintenance;
  const probes = data?.probes ?? [];
  const operation = useWorkspaceProgress(id, displayedOperation, setOperationBusy);
  const canViewLogs = !!data && data.ownerId === userId && data.desiredState !== 'deleted';
  const hasPreviews = data?.canOpenPreviews || data?.canEditPreviewPorts;
  const hasKeepAlive = !!data?.keepAlivePolicy && data.keepAliveMinutes !== undefined;
  const loadedWorkspaceId = data?.id;

  useEffect(() => {
    // Continue keyboard navigation from the launched workspace's heading.
    // Preserve any focus the user chose while the workspace loaded.
    if (loadedWorkspaceId && consumeWorkspaceLaunchFocus(loadedWorkspaceId) && document.activeElement === document.body) {
      workspaceHeading.current?.focus();
    }
  }, [loadedWorkspaceId]);

  useEffect(() => {
    const handoff = progressFocus.current;
    if (!handoff || handoff.id !== displayedOperation || !progressHeading.current) return;
    progressFocus.current = undefined;
    // The submitted action becomes disabled. Keep the next Tab in its
    // workflow unless the user already moved to another control.
    if (document.activeElement === document.body || document.activeElement === handoff.trigger) {
      progressHeading.current.focus();
    }
  }, [displayedOperation]);

  return (
    <div style={{ display: 'contents' }} inert={readUnavailable && !unavailable}>
      <Anchor href="/workspaces/">All workspaces</Anchor>
      <Group justify="space-between" align="flex-start">
        <Title order={1} ref={workspaceHeading} tabIndex={-1} style={{ minWidth: 0, overflowWrap: 'anywhere' }}>
          {data ? workspaceName(data) : 'Workspace'}
        </Title>
        <Button variant="default" onClick={() => void workspace.refetch()}>Refresh</Button>
      </Group>
      {workspace.isError && !readUnavailable ? <Stack align="flex-start">
        <APIProblemView error={workspace.error} />
        <Button variant="default" onClick={() => void workspace.refetch()}>Retry</Button>
      </Stack> : null}
      {workspace.isPending ? <Text role="status">Loading workspace…</Text> : null}
      {data ? (
        <Stack gap="lg">
          <Paper component="section" aria-label="Workspace controls" withBorder radius="md" p="md">
            <Stack gap="md">
              <Group align="center" justify="space-between" gap="md">
                <Box style={{ flex: '1 1 auto', minWidth: 0 }}>
                  <WorkspaceLifecycleStatus lifecycle={data.lifecycle} />
                </Box>
                <WorkspaceServices row={data} entry={entry} />
                <Group align="center">
                  {!data.serviceStates && data.canOpenIde ? <WorkspaceEntryButton id={id} csrfToken={csrfToken} /> : null}
                  {data.canOpenRepair ? <WorkspaceEntryButton id={id} csrfToken={csrfToken} service="repair" describedBy={repairDescriptionId} /> : null}
                  {interrupt ? (
                    <Button variant="default" loading={submitting === 'stop'} disabled={!!submitting}
                      onClick={() => void requestAction('stop')}>Stop deployment</Button>
                  ) : null}
                  {action && !interrupt ? (
                    <Group>
                      <Button variant={data.canOpenIde ? "default" : "filled"} loading={submitting === action} disabled={!!data.currentOperationId || operationBusy || !!submitting}
                        onClick={() => void requestAction(action)}>
                        {action === 'start' ? 'Start workspace' : 'Stop workspace'}
                      </Button>
                      {rebuild ? (
                        <Button variant="default" loading={submitting === 'rebuild'} disabled={!!data.currentOperationId || operationBusy || !!submitting}
                          onClick={() => void requestAction('rebuild')}>
                          Rebuild container
                        </Button>
                      ) : null}
                      {data.canStartRepair ? (
                        <Button variant="default" loading={submitting === 'repair'} disabled={!!data.currentOperationId || operationBusy || !!submitting}
                          aria-describedby={repairDescriptionId} onClick={() => void requestAction('repair')}>
                          Start repair
                        </Button>
                      ) : null}
                      {data.canRetryAfterRepair ? (
                        <Button variant="default" loading={submitting === 'retry'} disabled={!!data.currentOperationId || operationBusy || !!submitting}
                          onClick={() => void requestAction('retry')}>
                          Exit repair and retry setup
                        </Button>
                      ) : null}
                    </Group>
                  ) : null}
                </Group>
              </Group>
              <WorkspaceServiceFeedback row={data} entry={entry} />
              {entry.opening.filter(service => service === 'ide' || service === 'ssh').map(service =>
                <Button key={service} variant="subtle" onClick={() => entry.cancel(service)}>
                  Cancel opening {service === 'ide' ? 'VS Code' : 'SSH'}
                </Button>)}
              {entry.claude.state?.phase === 'pending' ? <Button variant="subtle" onClick={entry.claude.cancel}>Cancel Claude launch</Button> : null}
              {error !== undefined && !confirmDelete ? <APIProblemView error={error} /> : null}
              {data.observedState === 'stopped' && data.desiredState === 'stopped' && data.canStart === false ? (
                <Text size="sm">This deployment stopped before a VM was created. Launch a new workspace from Projects.</Text>
              ) : null}
              <Text size="sm" c="dimmed">Stop and start preserve project files, the developer home, and named application volumes. Rebuilding also preserves this data and replaces the container’s writable layer.</Text>
              {data.canStartRepair || data.canOpenRepair || data.canRetryAfterRepair ? (
                <Text id={repairDescriptionId} size="sm">Repair opens your project files in a separate IDE and skips project hooks, tasks, and extensions.</Text>
              ) : null}
            </Stack>
          </Paper>
          <WorkspaceProbes row={data} />
          <RetentionWarning workspace={data} />
          <WorkspaceImageCache cache={data.imageCache} />
          {maintenance ? <Alert title="Scheduled maintenance" color={maintenance.state === 'failed' ? 'red' : 'yellow'}>
            <Stack align="flex-start" gap="xs">
              <Text size="sm">Guest release {maintenance.releaseId} · Deadline <WorkspaceTime value={maintenance.deadline} fallback="Unavailable" /></Text>
              {update ? (
                <Button variant="default" loading={submitting === 'update'} disabled={busy} onClick={() => void requestAction('update')}>
                  Update now
                </Button>
              ) : null}
            </Stack>
          </Alert> : null}
          <Tabs value={section === 'logs' && !canViewLogs ? 'overview' : section} onChange={setSection} keepMounted={false} keepMountedMode="display-none">
            <Tabs.List aria-label="Workspace details">
              <Scroller>
                <Tabs.Tab value="overview">Overview</Tabs.Tab>
                <Tabs.Tab value="performance">Performance</Tabs.Tab>
                {canViewLogs ? <Tabs.Tab value="logs">Logs</Tabs.Tab> : null}
                {canViewLogs && <Tabs.Tab value="security">Security</Tabs.Tab>}
                <Tabs.Tab value="connections">Connections</Tabs.Tab>
                <Tabs.Tab value="settings">Settings</Tabs.Tab>
              </Scroller>
            </Tabs.List>
            <Tabs.Panel value="overview" pt="lg" tabIndex={displayedOperation ? undefined : 0} keepMounted>
              <Stack gap="lg">
                {displayedOperation ? <Stack gap="xs">
                  <Title order={2} size="h4" tabIndex={-1} ref={progressHeading}>Workspace operation</Title>
                  <WorkspaceOperationStepper key={displayedOperation} operation={operation} showFailureWarning />
                </Stack> : null}
                <Paper component="section" aria-label="Workspace configuration" withBorder radius="md" p="md">
                  <Stack gap="md">
                    <Title order={2} size="h3">Configuration</Title>
                    <Text fw={600}>{data.resources.cpuCount} vCPU · {data.resources.memoryMiB} MiB memory · {data.resources.diskMiB} MiB disk</Text>
                    <SimpleGrid component="dl" cols={{ base: 1, sm: 2 }} spacing="md" m={0}>
                      <div>
                        <Text component="dt" size="sm" c="dimmed">Project revision</Text>
                        <Text component="dd" m={0}>Revision {data.templateRevision}</Text>
                      </div>
                      <div>
                        <Text component="dt" size="sm" c="dimmed">Platform image</Text>
                        <Text component="dd" m={0} style={{ overflowWrap: 'anywhere' }}>{data.platformRelease}</Text>
                      </div>
                      <div>
                        <Text component="dt" size="sm" c="dimmed">Provider</Text>
                        <Text component="dd" m={0}>{providerLabel(data.providerKind)}</Text>
                      </div>
                      <div>
                        <Text component="dt" size="sm" c="dimmed">Last activity</Text>
                        <Text component="dd" m={0}><WorkspaceTime value={data.lastActivityAt} fallback="No activity recorded" /></Text>
                      </div>
                      <div>
                        <Text component="dt" size="sm" c="dimmed">Retention deadline</Text>
                        <Text component="dd" m={0}><WorkspaceTime value={data.retentionDeadline} fallback="No deadline scheduled" /></Text>
                      </div>
                    </SimpleGrid>
                  </Stack>
                </Paper>
                {!data.serviceStates && <Paper component="section" aria-label="Probes" withBorder radius="md" p="md">
                  <Stack gap="md">
                    <Title order={2} size="h3">Probes</Title>
                    {probes.length ? (
                      <Group gap="xs">
                        {probes.map(probe => (
                          <WorkspaceStatus key={probe.id} value={probe.status}
                            label={`${probeNames[probe.id]} · ${workspaceState(probe.status)}`} />
                        ))}
                      </Group>
                    ) : <Text size="sm" c="dimmed">No recent probe results.</Text>}
                  </Stack>
                </Paper>}
              </Stack>
            </Tabs.Panel>
            <Tabs.Panel value="performance" pt="lg" tabIndex={0}>
              {data.launchOperationId && data.launchOperationId !== displayedOperation ? (
                <HistoricalLaunchPerformance operationId={data.launchOperationId} />
              ) : operation.data?.launchPerformance ? (
                <LaunchPerformance performance={operation.data.launchPerformance} />
              ) : data.launchOperationId && operation.isPending ? (
                <Text role="status">Loading launch performance…</Text>
              ) : (
                <Text size="sm" c="dimmed">No launch timings are available for this workspace.</Text>
              )}
            </Tabs.Panel>
            {canViewLogs ? (
              <Tabs.Panel value="logs" pt="lg">
                <WorkspaceLogs key={id} workspaceId={id} />
              </Tabs.Panel>
            ) : null}
            {canViewLogs && <Tabs.Panel value="security" pt="lg"><OwnerTimeline user={userId} id={id} /></Tabs.Panel>}
            <Tabs.Panel value="connections" pt="lg" tabIndex={hasPreviews || admin ? undefined : 0} keepMounted>
              <Stack gap="lg">
                {hasPreviews ? (
                  <Paper component="section" aria-label="Previews" withBorder radius="md" p="md">
                    <Stack gap="md">
                      <Title order={2} size="h3">Previews</Title>
                      <WorkspacePreviews key={(data.previewPorts ?? []).join(',')} workspace={data} csrfToken={csrfToken}
                        disabled={busy || data.desiredState === 'deleted'} refresh={workspace.refetch} />
                    </Stack>
                  </Paper>
                ) : null}
                {admin ? <Paper withBorder radius="md" p="md"><WorkspaceConnectionGrants workspaceId={id} csrfToken={csrfToken} /></Paper> : null}
                {!hasPreviews && !admin ? <Text size="sm" c="dimmed">No workspace connections are available.</Text> : null}
              </Stack>
            </Tabs.Panel>
            <Tabs.Panel value="settings" pt="lg" tabIndex={canDelete || data.canEditKeepAlive ? undefined : 0} keepMounted>
              <Stack gap="lg">
                {hasKeepAlive ? <Paper component="section" aria-label="Inactivity shutdown" withBorder radius="md" p="md">
                  <WorkspaceKeepAlive key={data.id} workspace={data} csrfToken={csrfToken}
                    disabled={busy || data.desiredState === 'deleted'} refresh={workspace.refetch} />
                </Paper> : null}
                {canDelete ? (
                  <Paper component="section" aria-label="Delete workspace" withBorder radius="md" p="md">
                    <Stack gap="sm" align="flex-start">
                      <Title order={2} size="h3">Delete workspace</Title>
                      <Text size="sm" c="dimmed">Permanently remove this environment and its files. Push work you need to keep before deleting.</Text>
                      <Button variant="light" color="red" disabled={busy}
                        onClick={() => { setError(undefined); setConfirmDelete(true); }}>Delete workspace</Button>
                    </Stack>
                  </Paper>
                ) : null}
                {!hasKeepAlive && !canDelete ? <Text size="sm" c="dimmed">No workspace settings are available.</Text> : null}
              </Stack>
            </Tabs.Panel>
          </Tabs>
          <DeleteWorkspaceDialog name={data.name || id} opened={confirmDelete} busy={busy} submitting={submitting === 'delete'} error={error}
            cancel={() => setConfirmDelete(false)} confirm={() => void requestAction('delete')} />
        </Stack>
      ) : null}
    </div>
  );
}

export function DeleteWorkspaceDialog({ name, opened, busy, submitting, error, cancel, confirm }: {
  name: string;
  opened: boolean;
  busy: boolean;
  submitting: boolean;
  error: unknown;
  cancel: () => void;
  confirm: () => void;
}) {
  const [typedName, setTypedName] = useState('');
  const [accepted, setAccepted] = useState(false);
  const enabled = typedName === name && accepted && !busy;
  return (
    <Modal opened={opened} onClose={cancel} onExitTransitionEnd={() => { setTypedName(''); setAccepted(false); }}
      title="Delete workspace" closeOnClickOutside={false} closeOnEscape={!submitting} withCloseButton={!submitting}
      transitionProps={{ duration: 0 }}>
      <form onSubmit={event => { event.preventDefault(); if (enabled) confirm(); }}>
        <Stack>
          <Text>Permanently delete this workspace, including project files, the developer home, and named application volumes.</Text>
          <Text size="sm">Management backups exclude workspace VM disks.</Text>
          <Text size="sm">Workspace name <Text span fw={600}>{name}</Text></Text>
          <TextInput label="Type the workspace name" value={typedName} onChange={event => setTypedName(event.currentTarget.value)}
            disabled={submitting} autoComplete="off" />
          <Checkbox label="I have pushed work I need to keep." checked={accepted}
            onChange={event => setAccepted(event.currentTarget.checked)} disabled={submitting} />
          {error !== undefined ? <APIProblemView error={error} /> : null}
          <Group justify="flex-end">
            <Button type="button" variant="default" data-autofocus disabled={submitting} onClick={cancel}>Cancel</Button>
            <Button type="submit" color="red" disabled={!enabled} loading={submitting}>Delete permanently</Button>
          </Group>
        </Stack>
      </form>
    </Modal>
  );
}

function WorkspacePreviews({ workspace, csrfToken, disabled, refresh }: {
  workspace: Workspace; csrfToken: string; disabled: boolean; refresh: () => Promise<unknown>;
}) {
  const [value, setValue] = useState((workspace.previewPorts ?? []).join(', '));
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>();
  const save = async () => {
    const values = value.trim() ? value.split(',').map(port => port.trim()) : [];
    const ports = values.map(Number);
    if (ports.length > 32 || new Set(ports).size !== ports.length ||
        values.some((port, index) => !/^\d{1,5}$/.test(port) || ports[index] < 1 || ports[index] > 65535)) {
      setError(new Error('Enter up to 32 distinct ports from 1 to 65535.'));
      return;
    }
    setSaving(true);
    setError(undefined);
    try {
      const response = await fetch(`/api/v1/workspaces/${encodeURIComponent(workspace.id)}`, {
        method: 'PATCH', headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrfToken, 'If-Match': `"${workspace.version}"` },
        body: JSON.stringify({ previewPorts: ports }),
      });
      if (!response.ok) throw await readProblem(response);
      await refresh();
    } catch (err) {
      setError(err);
    } finally {
      setSaving(false);
    }
  };
  return (
    <Stack gap="xs">
      {workspace.canEditPreviewPorts ? <form onSubmit={event => { event.preventDefault(); void save(); }}>
        <Stack gap="xs" align="flex-start">
          <TextInput label="Preview ports" description="Comma-separated ports on the workspace VM." value={value}
            onChange={event => setValue(event.currentTarget.value)} disabled={disabled || saving} />
          <Button type="submit" variant="default" disabled={disabled} loading={saving}>Save preview ports</Button>
        </Stack>
      </form> : null}
      {error !== undefined ? <APIProblemView error={error} /> : null}
      {workspace.canOpenPreviews ? <Group>
        {(workspace.previewPorts ?? []).map(port => <WorkspaceEntryButton key={port} id={workspace.id} csrfToken={csrfToken} service={`preview-${port}`} />)}
      </Group> : null}
    </Stack>
  );
}

function WorkspaceEntryButton({ id, csrfToken, service = 'ide', describedBy }: {
  id: string; csrfToken: string; service?: WorkspaceService; describedBy?: string;
}) {
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<unknown>();

  const open = async () => {
    if (submitting) return;
    setSubmitting(true);
    setError(undefined);
    try {
      if (!await openWorkspaceEntry(id, csrfToken, service)) setError('popup-blocked');
    } catch (error) {
      setError(error);
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Stack align="flex-start" gap="xs">
      <Button loading={submitting} aria-describedby={describedBy} onClick={() => void open()}>
        {service === 'ide' ? 'Open IDE' : service === 'repair' ? 'Open repair IDE' : `Open preview ${service.slice(8)}`}
      </Button>
      {error === 'popup-blocked' ? (
        <Alert color="red" title="Browser tab blocked">Allow pop-ups for ShiftBox and try again.</Alert>
      ) : error !== undefined ? <APIProblemView error={error} /> : null}
    </Stack>
  );
}

export function WorkspaceProgress({ workspaceId, operationId }: {
  workspaceId: string; operationId: string;
}) {
  const operation = useWorkspaceProgress(workspaceId, operationId);
  return <>
    <WorkspaceOperationStepper operation={operation} />
    {operation.data?.launchPerformance ? <LaunchPerformance performance={operation.data.launchPerformance} /> : null}
  </>;
}

function useWorkspaceProgress(workspaceId: string, operationId: string | undefined, onFinished?: (busy: boolean) => void) {
  const operation = useOperation(operationId);
  const client = useQueryClient();
  const state = operation.data?.status;
  const lastVerifiedStep = operation.data?.steps.findLast(step => step.status === 'succeeded')?.key;
  const lastTimedOutStep = operation.data?.steps.findLast(step => step.timeout)?.key;
  useEffect(() => {
    const finished = state === 'succeeded' || state === 'failed' || state === 'cancelled';
    if (finished) {
      onFinished?.(false);
      void client.invalidateQueries({ queryKey: ['workspaces', 'list'] });
    }
    if (finished || lastVerifiedStep || lastTimedOutStep) void client.invalidateQueries({ queryKey: ['workspaces', 'detail', workspaceId] });
  }, [client, lastTimedOutStep, lastVerifiedStep, onFinished, state, workspaceId]);
  return operation;
}

function WorkspaceOperationStepper({ operation, showFailureWarning = false }: {
  operation: ReturnType<typeof useOperation>; showFailureWarning?: boolean;
}) {
  if (operation.accessDenied) return <Text role="alert">You no longer have access to this operation.</Text>;
  if (operation.isError && !(operation.error instanceof ControllerUnavailableError)) return <APIProblemView error={operation.error} />;
  if (!operation.data) return <Text role="status">Loading operation…</Text>;
  const failureTitle = showFailureWarning
    ? operation.data.type === 'provision' ? 'Workspace launch failed' : 'Workspace operation failed'
    : undefined;
  return <WorkflowStepper operation={operation.data} failureTitle={failureTitle} />;
}
