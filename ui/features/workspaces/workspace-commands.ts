import { useRef, useState } from 'react';
import { queryOptions, useQuery } from '@tanstack/react-query';
import { ControllerUnavailableError, readControllerJSON, readProblem } from '../../lib/api-problem';
import { controllerPollInterval, controllerReadOptions } from '../../lib/query-client';
import type { Workspace } from './workspace';

export type WorkspaceAction = 'start' | 'stop' | 'rebuild' | 'repair' | 'retry' | 'delete' | 'update';
export type WorkspaceService = 'ide' | 'repair' | `preview-${number}`;

export function workspaceDetailOptions(id: string, accountId: string) {
  return queryOptions({
    queryKey: ['workspaces', 'detail', id, accountId],
    ...controllerReadOptions,
    queryFn: ({ signal }) => readControllerJSON<Workspace>('/api/v1/workspaces/' + encodeURIComponent(id), { signal, cache: 'no-store' }),
  });
}

export function useWorkspaceDetail(id: string, accountId: string, enabled = true) {
  return useQuery({
    ...workspaceDetailOptions(id, accountId),
    enabled,
    refetchInterval: query => {
      const workspace = query.state.data;
      if (query.state.error instanceof ControllerUnavailableError) return controllerPollInterval;
      return workspace?.desiredState === 'deleted' && workspace.observedState === 'deleted' ? false : controllerPollInterval;
    },
  });
}

export function availableWorkspaceCommands(workspace: Workspace | undefined) {
  const lifecycle: 'start' | 'stop' | undefined = workspace?.desiredState === 'running' && workspace.observedState === 'running' ? 'stop' :
    workspace?.desiredState === 'stopped' && workspace.observedState === 'stopped' && workspace.canStart !== false ? 'start' : undefined;
  const maintenance = workspace?.maintenance;
  return {
    lifecycle,
    interrupt: workspace?.canInterruptDeployment === true,
    rebuild: lifecycle === 'stop' && !workspace?.canOpenRepair && !workspace?.canRetryAfterRepair,
    update: !!lifecycle && !maintenance?.operationId && (maintenance?.state === 'pending' || maintenance?.state === 'waiting_safe'),
    delete: !!workspace && workspace.desiredState !== 'deleted' && workspace.observedState !== 'deleted',
  };
}

export function useWorkspaceCommand(workspace: Workspace | undefined, csrfToken: string,
  refresh: () => Promise<{ data?: Workspace; isSuccess: boolean }>,
  onAccepted: (action: WorkspaceAction, operationID: string, trigger: Element | null) => void,
) {
  const [submitting, setSubmitting] = useState<WorkspaceAction>();
  const [error, setError] = useState<unknown>();
  const request = useRef<{ action: WorkspaceAction; version: number; key: string }>(undefined);

  async function run(action: WorkspaceAction) {
    if (!workspace || submitting) return;
    const trigger = document.activeElement;
    setSubmitting(action);
    setError(undefined);
    try {
      if (request.current?.action !== action || request.current.version !== workspace.version) {
        request.current = { action, version: workspace.version, key: crypto.randomUUID() };
      }
      const key = request.current.key;
      const submit = (version: number) => fetch(`/api/v1/workspaces/${encodeURIComponent(workspace.id)}/actions/${action}`, {
        method: 'POST',
        headers: {
          'X-CSRF-Token': csrfToken, 'If-Match': `"${version}"`, 'Idempotency-Key': key,
          ...(action === 'delete' ? { 'Content-Type': 'application/json' } : {}),
        },
        body: action === 'delete' ? JSON.stringify({ confirmDataLoss: true }) : undefined,
      });
      let response = await submit(workspace.version);
      if (response.status === 412 && action === 'stop' && workspace.canInterruptDeployment) {
        // Provider observations can advance the version during deployment.
        // Replay the click only while the same deployment still owns the workspace.
        const refreshed = await refresh();
        const current = refreshed.data;
        if (refreshed.isSuccess && current?.canInterruptDeployment &&
          current.currentOperationId === workspace.currentOperationId && current.version !== workspace.version) {
          request.current = { action, version: current.version, key };
          response = await submit(current.version);
        }
      }
      if (!response.ok) {
        if (response.status === 412) void refresh();
        throw await readProblem(response);
      }
      const accepted: { id: string } = await response.json();
      request.current = undefined;
      onAccepted(action, accepted.id, trigger);
      await refresh();
    } catch (error) {
      setError(error);
    } finally {
      setSubmitting(undefined);
    }
  }

  return { run, submitting, error, setError };
}

export class WorkspaceStartEndedError extends Error {}

// Only a service click submits the versioned start. Later reads follow that exact operation,
// so a stop that supersedes it cannot trigger another start or a late handoff.
export async function startForService(row: Workspace, csrfToken: string, service: 'code-server' | 'ssh', signal: AbortSignal) {
  const { id } = await readControllerJSON<{ id: string }>(`/api/v1/workspaces/${encodeURIComponent(row.id)}/actions/start`, {
    method: 'POST', signal, credentials: 'same-origin', cache: 'no-store',
    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrfToken,
      'If-Match': `"${row.version}"`, 'Idempotency-Key': crypto.randomUUID() },
    body: JSON.stringify({ service }),
  });
  for (;;) {
    const operation = await readControllerJSON<{ status: string; steps: { key: string; status: string }[] }>(`/api/v1/operations/${encodeURIComponent(id)}`,
      { credentials: 'same-origin', cache: 'no-store', signal });
    if (operation.status === 'succeeded') return;
    if (!['pending', 'waiting', 'running'].includes(operation.status)) {
      throw new WorkspaceStartEndedError();
    }
    // After verification the developer may still have long-running post-start hooks.
    if (operation.steps?.some(step => step.key === 'verify_ide' && step.status === 'succeeded')) return;
    await new Promise(resolve => window.setTimeout(resolve, controllerPollInterval));
    signal.throwIfAborted();
  }
}

export async function openWorkspaceEntry(id: string, csrfToken: string, service: WorkspaceService,
  prepare?: () => Promise<void>, signal?: AbortSignal) {
  // Reserve the tab during the click, before waiting for the grant.
  const tab = window.open('about:blank', '_blank');
  if (!tab) return false;
  try {
    tab.opener = null;
    if (prepare) await prepare();
    signal?.throwIfAborted();
    if (tab.closed) return true;
    const response = await fetch(`/api/v1/workspaces/${encodeURIComponent(id)}/entry-grants`, {
      method: 'POST', cache: 'no-store', signal,
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrfToken },
      body: JSON.stringify({ service }),
    });
    if (!response.ok) throw await readProblem(response);
    const { exchangeUrl } = await response.json();
    signal?.throwIfAborted();
    const url = new URL(exchangeUrl);
    if (url.protocol !== 'https:' || url.origin === window.location.origin || url.pathname !== '/_shiftbox/entry' ||
        url.username || url.password || !url.searchParams.get('grant')) {
      throw new Error('Invalid workspace entry URL');
    }
    if (!tab.closed) {
      const entry = tab.document.createElement('a');
      entry.href = url.href;
      entry.rel = 'noreferrer';
      entry.click();
    }
    return true;
  } catch (error) {
    tab.close();
    throw error;
  }
}
