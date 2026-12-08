import { useEffect, useRef, useState } from 'react';
import { ActionIcon, Alert, Anchor, Box, Group, Image, Paper, Stack, Text, Title, Tooltip } from '@mantine/core';
import { APIProblemView } from '../../components/api-problem';
import { openWorkspaceEntry, requestPrimaryOpen, type WorkspaceService } from './workspace-commands';
import { useClaudeLaunch, WorkspaceClaudeFeedback } from './workspace-claude-service';
import { WorkspaceSSHIcon, WorkspaceSSHDialog, workspaceSSHAlias } from './workspace-ssh-service';
import { servicesTransitioning, workspaceName, type Workspace } from './workspace';
import { WorkspaceStatus } from './workspace-summary';
import classes from './workspace-services.module.css';

const services = ['claude-code', 'code-server', 'ssh'] as const;
const names = { 'code-server': 'VS Code', ssh: 'SSH', 'claude-code': 'Claude Code' };
const actions = { 'code-server': 'Open VS Code in a new tab', ssh: 'Connect with SSH', 'claude-code': 'Open in Claude Code' };
const states = { starting: 'Starting', available: 'Available', failed: 'Failed', timed_out: 'Timed out', unknown: 'Status unknown' };

type EntryService = WorkspaceService | 'ssh';
type LocalRequest = { controller: AbortController; trigger: Element | null };

export function useWorkspaceServices(row: Workspace | undefined, accountId: string, csrfToken: string) {
  const claude = useClaudeLaunch(row?.id, accountId);
  const active = useRef(new Map<EntryService, LocalRequest>());
  const sshTrigger = useRef<HTMLButtonElement>(null);
  const [opening, setOpening] = useState<EntryService[]>([]);
  const [alias, setAlias] = useState<string>();
  const [error, setError] = useState<{ service: EntryService; value: unknown }>();
  const id = row?.id;
  useEffect(() => {
    setAlias(undefined);
    setError(undefined);
    setOpening([]);
    const requests = active.current;
    return () => {
      for (const request of requests.values()) request.controller.abort();
      requests.clear();
    };
  }, [id, accountId]);

  const requestable = row?.requestableServices ?? row?.services;
  const sshAllowed = requestable?.includes('ssh') === true;
  const ideAllowed = requestable?.includes('code-server') === true;
  const claudeAllowed = requestable?.includes('claude-code') === true;
  const cancelClaude = claude.cancel;
  useEffect(() => {
    if (!claudeAllowed) cancelClaude();
    if (!sshAllowed) setAlias(undefined);
    // A previously successful controller wait may already be resolving its
    // local alias. Withdraw that handoff as soon as this view loses proof.
    const requests = active.current;
    for (const [service, allowed] of [['ssh', sshAllowed], ['ide', ideAllowed]] as const) {
      if (allowed) continue;
      const request = requests.get(service);
      if (request) {
        request.controller.abort();
        requests.delete(service);
        setOpening([...requests.keys()]);
      }
      setError(current => current?.service === service ? undefined : current);
    }
  }, [sshAllowed, claudeAllowed, ideAllowed, cancelClaude]);

  function cancel(service?: EntryService) {
    const requests = active.current;
    if (service) {
      const request = requests.get(service);
      request?.controller.abort();
      requests.delete(service);
      const trigger = request?.trigger;
      if (trigger instanceof HTMLElement) requestAnimationFrame(() => trigger.focus());
    } else {
      for (const request of requests.values()) request.controller.abort();
      requests.clear();
      cancelClaude();
    }
    setOpening([...requests.keys()]);
  }
  async function open(service: EntryService) {
    const requests = active.current;
    if (!row || requests.has(service)) return;
    const attempt = new AbortController();
    requests.set(service, { controller: attempt, trigger: document.activeElement });
    const signal = AbortSignal.any([attempt.signal, AbortSignal.timeout(15 * 60_000)]);
    setOpening([...requests.keys()]);
    setError(undefined);
    try {
      if (service === 'ssh') {
        await requestPrimaryOpen(row, csrfToken, 'ssh', signal);
        const managed = await workspaceSSHAlias(row.id, accountId, signal);
        signal.throwIfAborted();
        if (managed) setAlias(managed);
        else setError({ service, value: 'helper-unavailable' });
      } else if (!await openWorkspaceEntry(row.id, csrfToken, service, row, signal)) {
        setError({ service, value: 'popup-blocked' });
      }
    } catch (error) {
      if (!attempt.signal.aborted) setError({ service, value: signal.aborted ? 'service-timeout' : error });
    } finally {
      if (requests.get(service)?.controller === attempt) {
        requests.delete(service);
        setOpening([...requests.keys()]);
      }
    }
  }
  return { claude, open, cancel, opening, alias, error: error?.value, sshTrigger,
    closeSSH: () => { setAlias(undefined); sshTrigger.current?.focus(); } };
}

function ServiceProbe({ row, service }: { row: Workspace; service: typeof services[number] }) {
  const state = row.serviceStates?.[service];
  const reason = row.serviceReasons?.[service];
  if (!state) return null;
  return <Stack gap={2} align="flex-start">
    <WorkspaceStatus value={state} label={`${names[service]} · ${states[state]}`} />
    {reason ? <Text size="xs" maw={200}>{reason}</Text> : null}
  </Stack>;
}

export function WorkspaceProbes({ row }: { row: Workspace }) {
  if (!services.some(service => row.serviceStates?.[service])) return null;
  return <Paper component="section" aria-labelledby="workspace-probes-title" withBorder radius={0} p="md">
    <Stack gap="sm">
      <Title id="workspace-probes-title" order={2} size="h4">Probes</Title>
      <Group align="flex-start" gap="md">
        {services.map(service => <ServiceProbe key={service} row={row} service={service} />)}
      </Group>
    </Stack>
  </Paper>;
}

type ServiceEntry = ReturnType<typeof useWorkspaceServices>;

export function WorkspaceServices({ row, entry }: { row: Workspace; entry: ServiceEntry }) {
  const requestable = row.requestableServices ?? row.services ?? [];
  const legacyTransition = !row.serviceStates && servicesTransitioning(row);
  return <Group role="group" aria-label="Workspace services" gap="xs" wrap="nowrap">
    {services.map(service => {
      const state = row.serviceStates?.[service];
      const allowed = requestable.includes(service) && (row.serviceStates ? state === 'available' : !legacyTransition);
      const target = service === 'code-server' ? 'ide' : service;
      const pending = allowed && (target === 'claude-code' ? entry.claude.state?.phase === 'pending' : entry.opening.includes(target));
      const status = state ? states[state] : allowed ? 'Available' : 'Unavailable';
      const stateLabel = `${names[service]} · ${status}`;
      const label = allowed ? actions[service] : stateLabel;
      const reason = row.serviceReasons?.[service] ??
        (state === 'starting' ? 'Waiting for the service readiness check.' :
          state === 'unknown' ? 'ShiftBox has no current readiness result.' : undefined);
      const marker = allowed ? undefined : state === 'failed' ? 'failed' : 'minus';

      return <Tooltip key={service} label={reason ? `${stateLabel}. ${reason}` : stateLabel}
        multiline maw={300} events={{ focus: true, hover: true, touch: false }}>
        <Box component="span" className={classes.iconTarget}>
          <ActionIcon size={48} variant="subtle" className={classes.action} aria-label={label} aria-description={reason}
            disabled={!allowed || pending} aria-busy={pending || undefined}
            ref={service === 'ssh' ? entry.sshTrigger : undefined} aria-haspopup={service === 'ssh' && allowed ? 'dialog' : undefined}
            onClick={() => target === 'claude-code' ? void entry.claude.launch() : void entry.open(target)}>
            <Box component="span" className={classes.art} data-muted={marker ? '' : undefined}>
              {service === 'ssh' ? <WorkspaceSSHIcon /> :
                <Image src={service === 'claude-code' ? '/services/claude-icon.png' : '/services/vscode-icon.png'} alt="" w={39} h={39} />}
            </Box>
            {marker ? <span className={classes.marker} data-probe-marker={marker} aria-hidden="true" /> : null}
          </ActionIcon>
        </Box>
      </Tooltip>;
    })}
  </Group>;
}

export function WorkspaceServiceFeedback({ row, entry }: { row: Workspace; entry: ServiceEntry }) {
  const { error } = entry;
  return <>
    <WorkspaceClaudeFeedback name={workspaceName(row)} state={entry.claude.state} />
    {entry.alias ? <WorkspaceSSHDialog alias={entry.alias} close={entry.closeSSH} /> : null}
    {error === 'helper-unavailable' ? <Alert color="red" title="SSH command unavailable">
      Check your <Anchor href="/account/helper/">Local Helper setup</Anchor> and try again.
    </Alert> : error === 'popup-blocked' ? <Alert color="red" title="Browser tab blocked">Allow pop-ups for ShiftBox and try again.</Alert> :
      error === 'service-timeout' ? <Alert color="red" title="Service launch timed out">Check workspace progress before trying again.</Alert> :
        error !== undefined ? <APIProblemView error={error} /> : null}
  </>;
}
