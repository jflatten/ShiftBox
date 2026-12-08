import type { components } from '../../lib/api-types';
import type { KeepAlivePolicy } from '../../lib/keep-alive';

export type WorkspaceLifecycle = components['schemas']['WorkspaceLifecycle'];
export type WorkspaceMilestone = WorkspaceLifecycle['current'];
export const workspaceMilestones: readonly WorkspaceMilestone[] = [
  'unknown', 'provisioned', 'stopped', 'vm-running', 'container-ready', 'ready', 'repair-ready', 'updated', 'unreachable',
];

export interface Workspace {
  id: string;
  name?: string;
  ownerId: string;
  ownerName?: string;
  templateId: string;
  templateRevision: number;
  platformRelease: string;
  providerKind?: string;
  desiredState: string;
  observedState: string;
  currentOperationId: string | null;
  launchOperationId?: string;
  lifecycle: WorkspaceLifecycle;
  canOpenIde?: boolean;
  imageCache?: components['schemas']['WorkspaceImageCache'];
  probes?: components['schemas']['ProbeResult'][];
  services?: components['schemas']['Workspace']['services'];
  serviceStates?: components['schemas']['Workspace']['serviceStates'];
  serviceReasons?: components['schemas']['Workspace']['serviceReasons'];
  requestableServices?: components['schemas']['Workspace']['requestableServices'];
  previewPorts?: number[];
  canOpenPreviews?: boolean;
  canEditPreviewPorts?: boolean;
  keepAlivePolicy?: KeepAlivePolicy;
  keepAliveMinutes?: number;
  keepAliveOverrideMinutes?: number | null;
  inactivityShutdownAt?: string | null;
  inactivityMinutes?: number;
  canEditKeepAlive?: boolean;
  canOpenRepair?: boolean;
  canStartRepair?: boolean;
  canRetryAfterRepair?: boolean;
  canInterruptDeployment?: boolean;
  canStart?: boolean;
  lastActivityAt: string | null;
  retentionDeadline: string | null;
  retention?: { state: 'disabled' | 'paused' | 'grace' | 'ready'; graceUntil?: string };
  maintenance?: {
    releaseId: string;
    deadline: string;
    state: 'pending' | 'waiting_safe' | 'updating' | 'verified' | 'restoring_state' | 'failed';
    operationId: string | null;
  };
  version: number;
  resources: { cpuCount: number; memoryMiB: number; diskMiB: number };
}

export function servicesTransitioning(row: Workspace) {
  if (row.lifecycle.mode === 'failed' || row.observedState === 'deleted') return false;
  if (['starting', 'stopping', 'provisioning', 'deleting'].includes(row.observedState)) return true;
  if (row.currentOperationId && row.desiredState !== row.observedState) return true;
  return row.lifecycle.mode === 'transitioning' || row.lifecycle.mode === 'timed_out';
}

export function workspaceState(value: string) {
  return value === 'vm-running' ? 'VM-running' : value.charAt(0).toUpperCase() + value.slice(1);
}

export function workspaceName(workspace: Workspace) {
  return workspace.name && workspace.name !== workspace.id ? workspace.name : 'Unnamed workspace';
}

export function workspaceURL(id: string) {
  return `/workspaces/?id=${encodeURIComponent(id)}`;
}

const launchFocusKey = 'shiftbox.workspace.launch-focus';

export function markWorkspaceLaunch(id: string) {
  try { window.sessionStorage.setItem(launchFocusKey, id); } catch { /* Navigation still works. */ }
}

export function consumeWorkspaceLaunchFocus(id: string) {
  try {
    if (window.sessionStorage.getItem(launchFocusKey) !== id) return false;
    window.sessionStorage.removeItem(launchFocusKey);
    return true;
  } catch {
    return false;
  }
}
