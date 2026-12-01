import { Fragment, useEffect, useRef, useState } from 'react';
import { ActionIcon, Alert, Anchor, Button, Center, Group, Image, Loader, Menu, Modal, Stack, Table, Text, Tooltip } from '@mantine/core';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { APIProblemView } from '../../components/api-problem';
import { DeleteWorkspaceDialog, WorkspaceProgress } from './workspace-detail';
import { availableWorkspaceCommands, openWorkspaceEntry, startForService, WorkspaceStartEndedError, useWorkspaceCommand, useWorkspaceDetail, type WorkspaceService } from './workspace-commands';
import { servicesTransitioning, workspaceName, type Workspace } from './workspace';
import { inventoryMenuCommands } from './inventory-capabilities';
import { WorkspaceSSHAction, WorkspaceSSHDialog, workspaceSSHOptions } from './workspace-ssh-service';
import { useClaudeLaunch, WorkspaceClaudeService } from './workspace-claude-service';
import { WorkspaceLifecycleStatus, WorkspaceTime } from './workspace-summary';

const openCodeServerLabel = 'Open VS Code in a new tab';

export function WorkspaceInventoryRow({ row, href, csrfToken, accountId, showOwner }: {
  row: Workspace; href: string; csrfToken: string; accountId: string; showOwner: boolean;
}) {
  const client = useQueryClient();
  const trigger = useRef<HTMLButtonElement>(null);
  const [opened, setOpened] = useState(false);
  const [dialog, setDialog] = useState<'delete' | 'progress'>();
  const [operationID, setOperationID] = useState<string>();
  const [openingService, setOpeningService] = useState(false);
  const [entryError, setEntryError] = useState<unknown>();
  const sshTrigger = useRef<HTMLButtonElement>(null);
  const [sshAlias, setSSHAlias] = useState<string>();
  const activeEntry = useRef<AbortController | undefined>(undefined);
  useEffect(() => () => {
    activeEntry.current?.abort();
  }, [row.id, accountId]);
  const stopped = row.desiredState === 'stopped' && row.observedState === 'stopped';
  const transitioning = servicesTransitioning(row);
  const hasSSH = row.services?.includes('ssh') === true;
  const aliasOptions = workspaceSSHOptions(row.id, accountId);
  const alias = useQuery({ ...aliasOptions, enabled: hasSSH && !transitioning &&
    row.desiredState === 'running' && row.observedState === 'running', refetchInterval: 30_000 });
  const detail = useWorkspaceDetail(row.id, accountId, opened || dialog === 'delete');
  const workspace = !detail.isError ? detail.data : undefined;
  const commands = availableWorkspaceCommands(workspace);
  const hasClaude = row.services?.includes('claude-code');
  const claude = useClaudeLaunch(row.id, accountId);
  const command = useWorkspaceCommand(workspace, csrfToken, detail.refetch, (action, id) => {
    setOperationID(id);
    void client.invalidateQueries({ queryKey: ['workspaces', 'list'] });
    if (action === 'delete') close();
    if (action === 'stop') {
      activeEntry.current?.abort();
      claude.cancel();
      if (commands.interrupt) setDialog('progress');
    }
  });
  const currentID = workspace && (opened || dialog === 'delete') ? workspace.currentOperationId : row.currentOperationId;
  const progressID = currentID ?? operationID;
  const busy = !!currentID || !!command.submitting;
  const name = workspaceName(row);

  function close() {
    setDialog(undefined);
    trigger.current?.focus();
  }

  async function openEntry(service: WorkspaceService | 'ssh') {
    if (activeEntry.current) return;
    const attempt = new AbortController();
    activeEntry.current = attempt;
    const signal = AbortSignal.any([attempt.signal, AbortSignal.timeout(300_000)]);
    setOpeningService(true);
    setEntryError(undefined);
    try {
      if (service === 'ssh') {
        if (stopped) await startForService(row, csrfToken, 'ssh', signal);
        const current = stopped ? await client.fetchQuery({ ...aliasOptions, staleTime: 0 }) : alias.data;
        signal.throwIfAborted();
        if (current) setSSHAlias(current);
        else setEntryError('helper-unavailable');
      } else {
        const prepare = stopped && service === 'ide' ? () => startForService(row, csrfToken, 'code-server', signal) : undefined;
        if (!await openWorkspaceEntry(row.id, csrfToken, service, prepare, signal)) setEntryError('popup-blocked');
      }
    } catch (error) {
      if (!attempt.signal.aborted) setEntryError(signal.aborted ? 'service-timeout' : error);
    } finally {
      activeEntry.current = undefined;
      setOpeningService(false);
      if (stopped && !attempt.signal.aborted) void client.invalidateQueries({ queryKey: ['workspaces', 'list'] });
    }
  }

  return (
    <Table.Tr>
      <Table.Td style={{ maxWidth: 250, overflowWrap: 'anywhere' }}>
        <Anchor fw={600} href={href}>{name}</Anchor>
      </Table.Td>
      {showOwner ? <Table.Td style={{ maxWidth: 240, overflowWrap: 'anywhere' }}>
        <Text size="sm">{row.ownerId === accountId ? 'You' : row.ownerName || 'Unknown owner'}</Text>
      </Table.Td> : null}
      <Table.Td>
        <WorkspaceLifecycleStatus compact lifecycle={row.lifecycle} />
      </Table.Td>
      <Table.Td><Stack gap={2}>
        <Text size="sm">{row.resources.cpuCount} vCPU · {row.resources.memoryMiB.toLocaleString()} MiB memory</Text>
        <Text size="xs" c="dimmed">{row.resources.diskMiB.toLocaleString()} MiB disk</Text>
      </Stack></Table.Td>
      <Table.Td><Text size="sm"><WorkspaceTime value={row.lastActivityAt} fallback="Not recorded" /></Text></Table.Td>
      <Table.Td><Group gap={4} wrap="nowrap">
        {transitioning || (stopped && openingService) ? (
          <Center w={48} h={48}>
            <Loader size={28} color="var(--mantine-primary-color-light-color)" role="status" aria-label="Preparing workspace services" />
          </Center>
        ) : <>
          {hasClaude ? <WorkspaceClaudeService name={name} handoff={claude} /> : null}
          {row.services?.includes('code-server') ? (
            <Tooltip label={openCodeServerLabel} events={{ hover: true, focus: true, touch: false }}>
              <ActionIcon variant="subtle" size={48} aria-label={openCodeServerLabel} disabled={openingService}
                onClick={() => void openEntry('ide')}>
                <Image src="/services/vscode-icon.png" alt="" w={39} h={39} />
              </ActionIcon>
            </Tooltip>
          ) : null}
          {hasSSH && (stopped || alias.data) ? <WorkspaceSSHAction trigger={sshTrigger} open={() => void openEntry('ssh')} /> : null}
        </>}
        {sshAlias ? <WorkspaceSSHDialog alias={sshAlias} close={() => { setSSHAlias(undefined); sshTrigger.current?.focus(); }} /> : null}
      </Group></Table.Td>
      <Table.Td><Stack gap={4} align="flex-start">
        <Menu opened={opened} onChange={setOpened} position="bottom-end" withinPortal transitionProps={{ duration: 0 }}>
          <Menu.Target><Button ref={trigger} variant="default" size="compact-sm" aria-label={`Actions for ${name}`}>Actions</Button></Menu.Target>
          <Menu.Dropdown mah="min(24rem, 65vh)" style={{ overflowY: 'auto' }}>
            {claude.state?.phase === 'pending' ? <Menu.Item onClick={claude.cancel}>Cancel Claude launch</Menu.Item> : null}
            {detail.isFetching ? <Menu.Label>Checking available actions…</Menu.Label> : detail.isError ? (
              <Menu.Item closeMenuOnClick={false} onClick={() => void detail.refetch()}>Retry loading actions</Menu.Item>
            ) : null}
            {inventoryMenuCommands(detail.isError || detail.isFetching ? undefined : workspace, progressID).map(item => {
              const { value, label } = item;
              if (value === 'open-workspace') return <Menu.Item key={value} component="a" href={href}>{label}</Menu.Item>;
              if (value === 'progress') return <Menu.Item key={value} onClick={() => { setOperationID(progressID); setDialog('progress'); }}>{label}</Menu.Item>;
              if (value === 'delete') return <Fragment key={value}>
                <Menu.Divider />
                <Menu.Item color="red" disabled={busy} onClick={() => { command.setError(undefined); setDialog('delete'); }}>{label}</Menu.Item>
              </Fragment>;
              if (value === 'ide' || value === 'repair-ide' || value === 'preview') {
                const service: WorkspaceService = value === 'preview' ? `preview-${item.port!}` : value === 'repair-ide' ? 'repair' : 'ide';
                return <Menu.Item key={label} disabled={openingService} onClick={() => void openEntry(service)}>{label}</Menu.Item>;
              }
              return <Menu.Item key={value} disabled={item.disabled || !!command.submitting}
                onClick={() => void command.run(value === 'interrupt' ? 'stop' : value)}>{label}</Menu.Item>;
            })}
          </Menu.Dropdown>
        </Menu>
        {command.error !== undefined && dialog !== 'delete' ? <APIProblemView error={command.error} /> : null}
        {entryError instanceof WorkspaceStartEndedError ? (
          <Alert color="red" title="Workspace startup did not complete">Check the workspace operation in Actions before trying again.</Alert>
        ) : entryError === 'service-timeout' ? (
          <Alert color="red" title="Service launch timed out">Check workspace progress in Actions before trying again.</Alert>
        ) : entryError === 'helper-unavailable' ? (
          <Alert color="red" title="SSH command unavailable">Check your <Anchor href="/account/helper/">Local Helper setup</Anchor> and try again.</Alert>
        ) : entryError === 'popup-blocked' ? (
          <Alert color="red" title="Browser tab blocked">Allow pop-ups for ShiftBox and try again.</Alert>
        ) : entryError !== undefined ? <APIProblemView error={entryError} /> : null}
        <DeleteWorkspaceDialog name={workspace?.name || name} opened={dialog === 'delete'} busy={busy || !commands.delete}
          submitting={command.submitting === 'delete'} error={command.error} cancel={close} confirm={() => void command.run('delete')} />
        {operationID ? (
          <Modal opened={dialog === 'progress'} onClose={close} title="Workspace operation" transitionProps={{ duration: 0 }}>
            <WorkspaceProgress key={operationID} workspaceId={row.id} operationId={operationID} />
          </Modal>
        ) : null}
      </Stack></Table.Td>
    </Table.Tr>
  );
}
