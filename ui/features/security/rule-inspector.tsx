import { Fragment, useState } from 'react';
import { Alert, Button, Code, Group, Modal, NativeSelect, Pagination, Stack, Table, Text, TextInput } from '@mantine/core';
import type { components } from '../../lib/api-types';
import { State, label } from './state';

type Rules = components['schemas']['SecurityInspection']['rules'];
const pageSize = 10;

export function RuleInspector({ version, rules, error, close }: {
  version: components['schemas']['SecurityPin']; rules?: Rules; error?: Error | null; close: () => void;
}) {
  return <Modal opened onClose={close} title={<Text fw={600}>Inspect rules</Text>} size="min(72rem, 96vw)"
    closeButtonProps={{ 'aria-label': 'Close inspector' }}>
    <Stack gap="sm">
      <Text size="sm" style={{ overflowWrap: 'anywhere' }}>{version.label} · {version.commit}</Text>
      {error ? <Alert color="red" title="Could not inspect this version">{error.message}</Alert>
        : !rules ? <Text role="status">Reading rule definitions…</Text>
        : !rules.length ? <Text role="status">No rule declarations in these files.</Text>
        : <InspectionTable rules={rules} />}
    </Stack>
  </Modal>;
}

function InspectionTable({ rules }: { rules: Rules }) {
  const [query, setQuery] = useState('');
  const [sensor, setSensor] = useState('');
  const [status, setStatus] = useState('');
  const [page, setPage] = useState(1);
  const [expanded, expand] = useState(-1);
  const term = query.toLowerCase().trim();
  const matches = rules.filter(rule => (!sensor || sensor === rule.source) &&
    (!status || rule.enabled === (status === 'on')) &&
    (!term || [rule.name, rule.description, rule.file, rule.priority, rule.yaml].join(' ').toLowerCase().includes(term)));
  const start = (page - 1) * pageSize;
  function reset(next = 1) {
    expand(-1);
    setPage(next);
  }
  return <>
    <Group align="end" gap="sm">
      <TextInput data-autofocus type="search" label="Search rules" style={{ flex: '1 1 15rem' }}
        placeholder="Name, description, file or YAML" value={query} onChange={e => { setQuery(e.currentTarget.value); reset(); }} />
      <NativeSelect label="Sensor" value={sensor} onChange={e => { setSensor(e.currentTarget.value); reset(); }}>
        <option value="">All sensors</option>
        {['falco', 'prempti'].map(source =>
          <option key={source} value={source}>{label(source)} ({rules.filter(r => r.source === source).length})</option>)}
      </NativeSelect>
      <NativeSelect label="Status" value={status} onChange={e => { setStatus(e.currentTarget.value); reset(); }}>
        <option value="">All rules</option><option value="on">Enabled only</option><option value="off">Disabled only</option>
      </NativeSelect>
      <Button variant="subtle" disabled={!term && !sensor && !status}
        onClick={() => { setQuery(''); setSensor(''); setStatus(''); reset(); }}>Clear filters</Button>
    </Group>
    <Text size="sm" c="dimmed">Select a rule to see its full definition. Inspection leaves the policy unchanged.</Text>
    {!!matches.length && <Table.ScrollContainer type="native" key={page} minWidth={560} maxHeight="55dvh">
      <Table aria-label="Rule definitions" stickyHeader verticalSpacing="sm" highlightOnHover style={{ tableLayout: 'fixed', overflowWrap: 'anywhere' }}>
        <Table.Thead><Table.Tr>
          <Table.Th>Rule and description</Table.Th><Table.Th w="9rem">Priority</Table.Th><Table.Th w="7rem">Status</Table.Th>
        </Table.Tr></Table.Thead>
        <Table.Tbody>{matches.slice(start, start + pageSize).map((r, index) => {
          const id = start + index;
          const open = expanded === id;
          return <Fragment key={id}>
            <Table.Tr style={{ verticalAlign: 'top' }}>
              <Table.Td>
                <Button variant="transparent" p={0} h="auto" maw="100%" aria-expanded={open}
                  styles={{ label: { whiteSpace: 'normal', textAlign: 'left', lineHeight: 1.45 } }}
                  leftSection={<span aria-hidden>{open ? '▾' : '▸'}</span>} onClick={() => expand(open ? -1 : id)}>{r.name}</Button>
                <Text size="sm" mt={4} lineClamp={open ? undefined : 3}>{r.description || 'No description'}</Text>
                <Text size="xs" c="dimmed" mt={4}>{label(r.source)} · {r.file}</Text>
              </Table.Td>
              <Table.Td>{r.priority || 'Unspecified'}</Table.Td>
              <Table.Td><State value={r.enabled ? 'enabled' : 'disabled'} /></Table.Td>
            </Table.Tr>
            {open && <Table.Tr><Table.Td colSpan={3}>
              <Text size="xs" fw={600} mb={6}>{r.file === 'shiftbox-security.json' ? 'Legacy JSON' : r.formatted ? 'Formatted YAML' : 'Raw YAML'}</Text>
              <Code block style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{r.yaml}</Code>
            </Table.Td></Table.Tr>}
          </Fragment>;
        })}</Table.Tbody>
      </Table>
    </Table.ScrollContainer>}
    <Group justify="space-between">
      <Text role="status" size="sm">{matches.length ? `${start + 1}–${Math.min(start + pageSize, matches.length)} of ${matches.length} rules` : 'No matching rules.'}</Text>
      {matches.length > pageSize && <Pagination size="sm" siblings={0} total={Math.ceil(matches.length / pageSize)} value={page} onChange={reset} />}
    </Group>
  </>;
}
