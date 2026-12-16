import { useState } from 'react';
import { Button, Drawer, Group, NativeSelect, Pagination, Stack, Table, Text, TextInput, Title } from '@mantine/core';
import type { Health } from './queries';
import { label, State } from './state';

type Rules = NonNullable<Health['agentRuleScope']>;
const statuses = ['supported', 'partial', 'unsupported', 'inapplicable'] as const;
const pageSize = 15;

function RuleTable({ rules }: { rules: Rules }) {
  const [search, setSearch] = useState('');
  const [support, setSupport] = useState('');
  const [page, setPage] = useState(1);
  const term = search.trim().toLowerCase();
  const matches = rules.filter(rule => (!support || support === rule.status) &&
    [rule.name, ...rule.reasons].some(value => value.toLowerCase().includes(term)));
  const pages = Math.ceil(matches.length / pageSize);
  const current = Math.min(page, pages || 1);
  const start = (current - 1) * pageSize;
  const counts = statuses.map(status => ({ status, count: rules.filter(rule => rule.status === status).length }));

  return <Stack gap="sm">
    <Group gap="sm" aria-label="Enabled rules by support" role="group">
      {counts.map(({ status, count }) => <Group key={status} gap={4}>
        <Text fw={600}>{count}</Text><State value={status} />
      </Group>)}
    </Group>
    <Group align="end" gap="sm">
      <TextInput type="search" style={{ flex: '1 1 210px' }} data-autofocus label="Search rules and reasons"
        value={search} onChange={e => { setSearch(e.currentTarget.value); setPage(1); }} />
      <NativeSelect label="Rule support" value={support} onChange={e => { setSupport(e.currentTarget.value); setPage(1); }}>
        <option value="">All enabled ({rules.length})</option>
        {counts.map(({ status, count }) =>
          <option key={status} value={status}>{label(status)} ({count})</option>)}
      </NativeSelect>
      <Button variant="subtle" disabled={!support && !search}
        onClick={() => { setSearch(''); setSupport(''); setPage(1); }}>Clear filters</Button>
    </Group>
    <Text role="status" size="sm">{matches.length
      ? `Showing ${start + 1}–${Math.min(start + pageSize, matches.length)} of ${matches.length} enabled rules`
      : 'No matching rules.'}</Text>
    {!!matches.length && <Table highlightOnHover verticalSpacing="sm" aria-label="Prempti rules" style={{ overflowWrap: 'anywhere' }}>
      <Table.Thead><Table.Tr><Table.Th>Rule and reason</Table.Th><Table.Th>Support</Table.Th></Table.Tr></Table.Thead>
      <Table.Tbody>{matches.slice(start, start + pageSize).map(rule =>
        <Table.Tr key={rule.name}>
          <Table.Td>
            <Text size="sm" fw={600}>{rule.name}</Text>
            {rule.reasons.map(reason => <Text key={reason} size="sm" c="dimmed">{reason}</Text>)}
          </Table.Td>
          <Table.Td w={125}><State value={rule.status} /></Table.Td>
        </Table.Tr>)}</Table.Tbody>
    </Table>}
    {pages > 1 && <Pagination size="sm" siblings={0} total={pages} value={current} onChange={setPage} />}
  </Stack>;
}

// A rule for a different client or OS cannot lower coverage for this workspace.
export function RuleCoverage({ row }: { row: Health }) {
  const [open, setOpen] = useState(false);
  const rules = row.agentRuleScope;
  if (!rules) return row.agentRulesPartial ? <State value="partial_rules" /> : null;
  if (!rules.length) return <Text size="sm">No enabled rules</Text>;
  const applicable = rules.filter(rule => rule.status !== 'inapplicable').length;
  const supported = rules.filter(rule => rule.status === 'supported').length;
  const summary = applicable ? `${supported} of ${applicable} supported` : 'No applicable rules';
  return <>
    <Button variant="subtle" size="compact-sm" px={0} aria-haspopup="dialog"
      aria-label={`Review Prempti rules for ${row.name}, ${summary}`} onClick={() => setOpen(true)}>
      {summary}
    </Button>
    <Drawer opened={open} onClose={() => setOpen(false)} position="right" size="min(100%, 48rem)"
      title="Prempti rule coverage" closeButtonProps={{ 'aria-label': 'Close rule coverage' }}>
      <Stack>
        <Stack gap={2}>
          <Title order={3} size="lg">{row.name}</Title>
          {row.appliedCommit && <Text size="sm" c="dimmed">Applied commit {row.appliedCommit.slice(0, 12)}</Text>}
        </Stack>
        <Text size="sm">Coverage compares enabled rules with the inputs available to Claude Code on Linux.
          It does not confirm that a tool ran. Rules for other clients or platforms are excluded from the applicable total.</Text>
        <RuleTable key={row.appliedCommit} rules={rules} />
      </Stack>
    </Drawer>
  </>;
}
