import { Fragment, useRef, useState } from 'react';
import { Anchor, Button, Menu, Modal, Stack, Table, Text } from '@mantine/core';
import { useQueryClient } from '@tanstack/react-query';
import { APIProblemView } from '../../components/api-problem';
import { DeleteWorkspaceDialog, WorkspaceProgress } from './workspace-detail';
import { availableWorkspaceCommands, useWorkspaceCommand, useWorkspaceDetail, type WorkspaceService } from './workspace-commands';
import { workspaceName, type Workspace } from './workspace';
import { inventoryMenuCommands } from './inventory-capabilities';
import { useWorkspaceServices, WorkspaceServiceFeedback, WorkspaceServices } from './workspace-services';
import { WorkspaceLifecycleStatus, WorkspaceTime } from './workspace-summary';

export function WorkspaceInventoryRow({ row, href, csrfToken, accountId, showOwner }: {
  row: Workspace; href: string; csrfToken: string; accountId: string; showOwner: boolean;
}) {
  const client = useQueryClient();
  const trigger = useRef<HTMLButtonElement>(null);
  const [opened, setOpened] = useState(false);
  const [dialog, setDialog] = useState<'delete' | 'progress'>();
  const [operationID, setOperationID] = useState<string>();
  const entry = useWorkspaceServices(row, accountId, csrfToken);
  const detail = useWorkspaceDetail(row.id, accountId, opened || dialog === 'delete');
  const workspace = !detail.isError ? detail.data : undefined;
  const commands = availableWorkspaceCommands(workspace);
  const command = useWorkspaceCommand(workspace, csrfToken, detail.refetch, (action, id) => {
    setOperationID(id);
    void client.invalidateQueries({ queryKey: ['workspaces', 'list'] });
    if (action === 'delete') close();
    if (action === 'stop') {
      entry.cancel();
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
      <Table.Td><WorkspaceServices row={row} entry={entry} /></Table.Td>
      <Table.Td><Stack gap={4} align="flex-start">
        <Menu opened={opened} onChange={setOpened} position="bottom-end" withinPortal transitionProps={{ duration: 0 }}>
          <Menu.Target><Button ref={trigger} variant="default" size="compact-sm" aria-label={`Actions for ${name}`}>Actions</Button></Menu.Target>
          <Menu.Dropdown mah="min(24rem, 65vh)" style={{ overflowY: 'auto' }}>
            {row.serviceStates && row.ownerId === accountId && row.desiredState === 'running' ?
              <Menu.Item component="a" href={href + '&tab=logs'}>View setup logs</Menu.Item> : null}
            {entry.opening.filter(service => service === 'ide' || service === 'ssh').map(service =>
              <Menu.Item key={service} onClick={() => entry.cancel(service)}>Cancel opening {service === 'ide' ? 'VS Code' : 'SSH'}</Menu.Item>)}
            {entry.claude.state?.phase === 'pending' ? <Menu.Item onClick={entry.claude.cancel}>Cancel Claude launch</Menu.Item> : null}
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
                return <Menu.Item key={label} disabled={entry.opening.includes(service)} onClick={() => void entry.open(service)}>{label}</Menu.Item>;
              }
              return <Menu.Item key={value} disabled={item.disabled || !!command.submitting}
                onClick={() => void command.run(value === 'interrupt' ? 'stop' : value)}>{label}</Menu.Item>;
            })}
          </Menu.Dropdown>
        </Menu>
        <WorkspaceServiceFeedback row={row} entry={entry} />
        {command.error !== undefined && dialog !== 'delete' ? <APIProblemView error={command.error} /> : null}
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
