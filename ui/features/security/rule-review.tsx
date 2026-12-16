import { Fragment, useState } from 'react';
import { Accordion, Button, Group, Modal, NativeSelect, Pagination, Stack, Table, Text, TextInput } from '@mantine/core';
import type { components } from '../../lib/api-types';
import { FieldTable, metadataRows } from './metadata';
import { label, State } from './state';

type Review = components['schemas']['SecurityReview'];
const size = 10;
const engines = ['falco', 'prempti'] as const;

export function RuleReview({ review, mode, close }: { review: Review; mode: string; close: () => void }) {
  const [query, search] = useState('');
  const [engine, filterEngine] = useState('');
  const [status, filterStatus] = useState('');
  const [severity, filterSeverity] = useState('');
  const [page, setPage] = useState(1);
  const [expanded, expand] = useState('');
  const { snapshot, metadataCatalog: catalog } = review;
  const rules = engines.flatMap(source => snapshot.manifest[source].map(rule => ({
    source, rule, info: review.ruleDetails?.[rule.id], state: rule.disabled ? 'disabled' : 'enabled',
  })));
  const enabled = rules.filter(row => !row.rule.disabled).length;
  const term = query.trim().toLowerCase();
  const matches = rules.filter(({ rule, info, source, state }) =>
    (!engine || engine === source) && (!status || status === state) && (!severity || severity === rule.severity) &&
    [rule.name, rule.id, rule.action, rule.tool, rule.path, rule.match, info?.file, info?.description, info?.priority, info?.tags?.join(' ')]
      .join(' ').toLowerCase().includes(term));
  const start = (page - 1) * size;
  function reset(next = 1) {
    setPage(next);
    expand('');
  }
  return <Modal opened onClose={close} title="Review rules" size="min(72rem, 96vw)" closeButtonProps={{ 'aria-label': 'Close rule review' }}>
    <Stack gap="sm" style={{ overflowWrap: 'anywhere' }}>
      <Group gap="sm">
        <Text fw={600}>{snapshot.label} · {snapshot.commit.slice(0, 12)}</Text>
        <State value={mode} />
        <Text size="sm">{enabled} enabled · {rules.length - enabled} disabled</Text>
      </Group>
      <Text size="sm">{mode === 'off' ? 'Neither sensor runs in Off mode.' : mode === 'monitor'
        ? 'Monitor records matches. Ask and deny actions are predictions only.'
        : 'Enforce applies agent actions. Falco records detections.'} Disabled rules are excluded in every mode.</Text>
      <Accordion variant="contained">
        <Accordion.Item value="files">
          <Accordion.Control>Version and file order</Accordion.Control>
          <Accordion.Panel>
            <Text size="sm">{snapshot.repository} · {snapshot.commit}</Text>
            {snapshot.validatedAt && <Text size="sm">Validated {snapshot.validatedAt} · {snapshot.validatorVersion}</Text>}
            {snapshot.digest && <Text size="sm">Digest · {snapshot.digest}</Text>}
            {engines.map(source => <Text key={source} size="sm" mt={4}>{label(source)} · {snapshot.manifest[source].length} rules
              {snapshot[source === 'falco' ? 'falcoPaths' : 'premptiPaths']?.map((file, i) =>
                <Text component="span" display="block" size="sm" key={file}>{i + 1}. {file}</Text>)}</Text>)}
          </Accordion.Panel>
        </Accordion.Item>
      </Accordion>
      <Group gap="xs" align="end">
        <TextInput data-autofocus type="search" style={{ flex: '1 1 14rem' }} label="Search rules" placeholder="Name, description, tag or file"
          value={query} onChange={e => { search(e.currentTarget.value); reset(); }} />
        <NativeSelect label="Sensor" value={engine} onChange={e => { filterEngine(e.currentTarget.value); reset(); }}>
          <option value="">All sensors</option>
          {engines.map(s => <option key={s} value={s}>{label(s)} ({snapshot.manifest[s].length})</option>)}
        </NativeSelect>
        <NativeSelect label="Severity" value={severity} onChange={e => { filterSeverity(e.currentTarget.value); reset(); }}>
          <option value="">All levels</option>
          {['critical','high','medium','low'].map(s => <option key={s} value={s}>{label(s)}</option>)}
        </NativeSelect>
        <NativeSelect label="Rule status" value={status} onChange={e => { filterStatus(e.currentTarget.value); reset(); }}>
          <option value="">All rules</option><option value="enabled">Enabled</option><option value="disabled">Disabled</option>
        </NativeSelect>
        <Button variant="subtle" disabled={!query && !status && !engine && !severity}
          onClick={() => { search(''); filterEngine(''); filterStatus(''); filterSeverity(''); reset(); }}>Clear filters</Button>
      </Group>
      {!!matches.length && <Table.ScrollContainer key={page} minWidth={640} maxHeight="45dvh" type="native">
        <Table aria-label="Version rules" stickyHeader highlightOnHover verticalSpacing="xs">
          <Table.Thead><Table.Tr>
            <Table.Th w="44%">Rule</Table.Th><Table.Th>Sensor</Table.Th><Table.Th>Severity</Table.Th><Table.Th>Action</Table.Th><Table.Th>Status</Table.Th>
          </Table.Tr></Table.Thead>
          <Table.Tbody>{matches.slice(start, start + size).map(({ rule, info, source, state }) => {
            const open = rule.id === expanded;
            const plan = open && catalog?.plans.find(p => p.source === source && p.ruleId === rule.id);
            return <Fragment key={rule.id}>
              <Table.Tr>
                <Table.Td>
                  <Button variant="transparent" p={0} h="auto" styles={{ label: { whiteSpace: 'normal', textAlign: 'left', lineHeight: 1.45 } }}
                    aria-label={(open ? 'Hide' : 'Show') + ' details for ' + rule.name} aria-expanded={open}
                    leftSection={<span aria-hidden>{open ? '▾' : '▸'}</span>} onClick={() => expand(open ? '' : rule.id)}>{rule.name}</Button>
                </Table.Td>
                <Table.Td>{label(source)}</Table.Td><Table.Td><State value={rule.severity} /></Table.Td>
                <Table.Td>{source === 'falco' ? 'Detect' : label(rule.action)}</Table.Td><Table.Td><State value={state} /></Table.Td>
              </Table.Tr>
              {open && <Table.Tr><Table.Td colSpan={5}>
                <Stack p="sm" gap="xs">
                  {info && <>
                    <Text size="sm">{info.description}</Text>
                    <Text size="sm">File · {info.file} · Priority · {info.priority}</Text>
                    {!!info.tags?.length && <Text size="sm">Tags · {info.tags.join(', ')}</Text>}
                  </>}
                  <Text size="sm">Rule ID · {rule.id}</Text>
                  {!info && <Text size="sm">{[rule.match, rule.tool, rule.path].filter(Boolean).join(' · ')}</Text>}
                  <Text fw={600} size="sm">Evidence fields</Text>
                  {catalog && plan ? <FieldTable rows={metadataRows(catalog, plan)} event={false} /> : <Text size="sm">Field plan unavailable</Text>}
                </Stack>
              </Table.Td></Table.Tr>}
            </Fragment>;
          })}</Table.Tbody>
        </Table>
      </Table.ScrollContainer>}
      <Group justify="space-between">
        <Text role="status" size="sm">{matches.length ? `${start + 1}–${Math.min(start + size, matches.length)} of ${matches.length} ${matches.length === 1 ? 'rule' : 'rules'}` : 'No matching rules.'}</Text>
        {matches.length > size && <Pagination size="sm" siblings={0} total={Math.ceil(matches.length / size)} value={page} onChange={reset} />}
        <Button variant="default" onClick={close}>Close</Button>
      </Group>
    </Stack>
  </Modal>;
}
