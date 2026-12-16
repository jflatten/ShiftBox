import { Investigation } from './investigation';
import { useEffect, useRef, useState } from 'react';
import { Alert, Button, Group, Paper, Stack, Table, Text, Title, UnstyledButton } from '@mantine/core';
import { base, useSecurity, type Health, type Finding, type Occurrence } from './queries';

import { AgentTimeline, Fact, State, Timestamp, label } from './agent-timeline';
import styles from './security.module.css';
export { State, label };

export function Alerts({ items, select, selected }: { items: Finding[]; select: (id: string) => void; selected?: string }) {
  if (!items.length) return <Paper withBorder p="xl">
    <Text fw={600}>No matching findings.</Text>
    <Text size="sm" c="dimmed">Try a wider time range or check workspace coverage in Workspaces.</Text>
  </Paper>;
  return <Paper withBorder style={{ containerType: 'inline-size' }}>
    <Table aria-label="Security findings" className={styles.results} highlightOnHover verticalSpacing="sm">
      <Table.Thead><Table.Tr>{['Finding and workspace', 'Severity', 'Decision', 'Review', 'Activity'].map(name =>
        <Table.Th key={name}>{name}</Table.Th>)}</Table.Tr></Table.Thead>
      <Table.Tbody>{items.map(item => <Table.Tr key={item.id} className={selected === item.id ? styles.selected : undefined}>
        <Table.Td>
          <UnstyledButton className={styles.rule} aria-current={selected === item.id || undefined}
            onClick={() => select(item.id!)}>{item.ruleName}</UnstyledButton>
          <Text size="sm">{[item.workspaceName, item.projectName, label(item.source)].filter(Boolean).join(' · ')}</Text>
          {item.ownerEmail && <Text size="sm" c="dimmed">Owner · {item.ownerEmail}</Text>}
        </Table.Td>
        <Table.Td><State value={item.severity} /></Table.Td>
        <Table.Td><State value={item.decision} /></Table.Td>
        <Table.Td><State value={item.state} /></Table.Td>
        <Table.Td>
          <Text size="sm">{item.occurrenceCount} {item.occurrenceCount === 1 ? 'occurrence' : 'occurrences'}</Text>
          <Text c="dimmed" size="xs">{item.latestObservedAt ? 'Observed' : 'Received'} <Timestamp value={item.latestObservedAt || item.lastReceivedAt} /></Text>
        </Table.Td>
      </Table.Tr>)}</Table.Tbody>
    </Table>
  </Paper>;
}

export function Detail({ user, id, filters, close, csrf, review }: { csrf: string; review: boolean; user: string; id: string; filters: string; close: () => void }) {
  const [cursor, setCursor] = useState('');
  const params = new URLSearchParams(filters);
  if (cursor) params.set('cursor', cursor);
  const result = useSecurity<Finding>(user, base + '/findings/' + encodeURIComponent(id) + '?' + params);
  const item = result.data;
  const panel = useRef<HTMLElement>(null);
  useEffect(() => { panel.current?.focus(); }, []);
  return <Paper component="section" tabIndex={-1} aria-label="Finding details" ref={panel} className={styles.details} withBorder p="md"><Stack>
    <Group justify="space-between">
      <Text size="sm" fw={600}>Finding details</Text>
      <Button variant="subtle" onClick={close}>Close details</Button>
    </Group>
    {result.isError ? <Alert color="red">Finding unavailable. Check access or filters.</Alert> : !item ? <Text>Loading details…</Text> : <>
      <Title order={2} size="xl">{item.ruleName}</Title>
      <Group gap="xs"><State value={item.severity} /><State value={item.decision} />{label(item.source)}</Group>
      <dl className={styles.facts}>
        <Fact name="Workspace">{item.workspaceName} · {item.occurrenceCount} {item.occurrenceCount === 1 ? 'occurrence' : 'occurrences'}</Fact>
        <Fact name="Project">{item.projectName || 'Unavailable'}</Fact>
        <Fact name="Workspace owner">{item.ownerEmail || 'Unavailable'}</Fact>
        <Fact name="Actor">Unverified. Workspace ownership alone does not identify who initiated the activity.</Fact>
        <Fact name="First received"><Timestamp value={item.firstReceivedAt} /></Fact>
      </dl>
      {item.predecessorId && <Button component="a" variant="subtle" href={'/security/?finding=' + encodeURIComponent(item.predecessorId)}>View previous resolved finding</Button>}
      <Title order={3} size="md">Evidence</Title>
      <Text size="sm" c="dimmed">Newest reports first. Observed is the sensor time. Received is the controller time.</Text>
      <Stack role="region" aria-label="Occurrence history" tabIndex={0} gap="xs" mah={560} style={{ overflowY: 'auto' }}><AgentTimeline catalog={item.metadataCatalog} occurrences={item.occurrences ?? []} /></Stack>
      {item.nextCursor && <Button onClick={() => setCursor(item.nextCursor!)}>Older occurrences</Button>}
      {cursor && <Button onClick={() => setCursor('')}>Latest occurrences</Button>}
      {review && item.history && <Investigation item={item} user={user} csrf={csrf} />}
    </>}
  </Stack></Paper>;
}

export function OwnerTimeline({ user, id }: { user: string; id: string }) {
  const [cursor, setCursor] = useState('');
  const result = useSecurity<{ mode: string; coverage: Health; occurrences: Occurrence[]; nextCursor?: string }>(
    user, '/api/v1/workspaces/' + encodeURIComponent(id) + '/security' + (cursor ? '?cursor=' + encodeURIComponent(cursor) : ''));
  if (result.isError) return <Alert color="red">Security history unavailable.</Alert>;
  const data = result.data;
  if (!data) return <Text>Loading security history…</Text>;
  return <Stack>
    <Title order={2}>Security activity</Title>
    <Group>Policy <State value={data.mode} /> Runtime <State value={data.coverage.runtimeStatus} /> Agent <State value={data.coverage.agentStatus} /></Group>
    {data.coverage.agentStatus === 'ready' && <Text size="sm">Waiting for the first tool request.</Text>}
    {data.coverage.agentRulesPartial && <Group gap="xs"><State value="partial_rules" /><Text size="sm">The hook can evaluate only some of the inputs required by the applied Prempti rules.</Text></Group>}
    {data.coverage.gaps?.map(gap => <Text key={gap.source + String(gap.startedAt)}>{label(gap.source)} gap · {label(gap.reasonCode)} · {gap.startedAt}</Text>)}
    <AgentTimeline occurrences={data.occurrences} />
    {data.nextCursor && <Button onClick={() => setCursor(data.nextCursor!)}>Older activity</Button>}
    <Button variant="default" onClick={() => cursor ? setCursor('') : void result.refetch()}>Refresh activity</Button>
  </Stack>;
}
