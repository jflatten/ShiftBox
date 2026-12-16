import { Fragment, useState } from 'react';
import { Button, Stack, Table, Text, Title } from '@mantine/core';
import { State, label } from './agent-timeline';
import { RuleCoverage } from './rule-coverage';
import type { Health } from './queries';

function Version({ mode, name, commit }: { mode?: string; name?: string; commit?: string }) {
  return <Stack gap={4} miw={145}>
    <State value={mode || 'unconfirmed'} />
    {name && <Text size="sm">{name}</Text>}
    {commit && <Text size="xs" ff="monospace" style={{ overflowWrap: 'anywhere' }}>{commit}</Text>}
  </Stack>;
}

export function Coverage({ rows }: { rows: Health[] }) {
  const [open, setOpen] = useState('');

  const selected = rows.find(row => row.id === open);
  return <Stack>
    <Title order={2} size="lg">Workspace coverage</Title>
    <Text size="sm">Compare the requested policy with the last confirmed version. Select a supported rule count to review Prempti inputs or a gap count to inspect missing activity.</Text>
    {!rows.length ? <Text>No matching workspaces.</Text> : <Table.ScrollContainer minWidth={880}>
      <Table highlightOnHover verticalSpacing="sm">
        <Table.Thead><Table.Tr>{['Workspace', 'Desired', 'Applied', 'Falco runtime', 'Prempti agent', 'Rollout', 'History'].map(title =>
          <Table.Th key={title}>{title}</Table.Th>)}</Table.Tr></Table.Thead>
        <Table.Tbody>{rows.map(row => <Fragment key={row.id}><Table.Tr>
          <Table.Td>{row.name}<Text size="xs">{row.projectName}</Text></Table.Td>
          <Table.Td><Version mode={row.mode} name={row.desiredLabel} commit={row.desiredCommit} /></Table.Td>
          <Table.Td><Version mode={row.appliedMode} name={row.appliedLabel} commit={row.appliedCommit} /></Table.Td>
          <Table.Td><Stack gap={4} align="flex-start">
            <State value={row.runtimeStatus} />
            {!!(row.droppedCount || row.rejectedCount) && <Text size="xs">{row.droppedCount ?? 0} dropped · {row.rejectedCount ?? 0} rejected</Text>}
            {row.lastReceivedAt?.falco && <Text size="xs">{new Date(row.lastReceivedAt.falco).toLocaleString()}</Text>}
          </Stack></Table.Td>
          <Table.Td><Stack gap={4} align="flex-start">
            <State value={row.agentStatus} />
            {row.agentStatus === 'ready' && <Text size="xs">Waiting for the first tool request.</Text>}
            <RuleCoverage row={row} />
            {row.lastReceivedAt?.prempti && <Text size="xs">{new Date(row.lastReceivedAt.prempti).toLocaleString()}</Text>}
          </Stack></Table.Td>
          <Table.Td><State value={row.rollout} />
            <Text size="xs">{row.confirmedAt ? 'Last success ' + new Date(row.confirmedAt).toLocaleString() : 'No confirmation'}</Text>
            {row.errorCode && <Text c="red" size="xs">{label(row.errorCode)} {row.errorAt && new Date(row.errorAt).toLocaleString()}</Text>}</Table.Td>
          <Table.Td><Button variant="subtle" aria-expanded={row.id === open} onClick={() => setOpen(open === row.id ? '' : row.id!)}>
            {row.gaps?.length ?? 0} gaps</Button></Table.Td>
        </Table.Tr>
          {selected && selected.id === row.id && <Table.Tr><Table.Td colSpan={7}>
      <Title order={3} size="md">{selected.name}</Title>
      <Text>Applied mode {label(selected.appliedMode)} · {selected.droppedCount ?? 0} dropped · {selected.rejectedCount ?? 0} rejected</Text>
      {selected.gaps?.map(gap => <Text key={String(gap.source) + gap.startedAt}>{label(gap.source)} · {label(gap.reasonCode)} · {gap.startedAt ? new Date(gap.startedAt).toLocaleString() : 'Unknown start'} – {gap.endedAt ? new Date(gap.endedAt).toLocaleString() : 'Ongoing'}</Text>)}
    </Table.Td></Table.Tr>}
        </Fragment>)}</Table.Tbody>
      </Table>
    </Table.ScrollContainer>}
  </Stack>;
}
