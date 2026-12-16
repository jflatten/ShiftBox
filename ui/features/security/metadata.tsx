import { useState } from 'react';
import { Button, Drawer, Group, NativeSelect, Pagination, Stack, Table, Text, TextInput } from '@mantine/core';
import type { components } from '../../lib/api-types';
import type { Occurrence } from './queries';
import { label, State } from './state';
import styles from './security.module.css';

export type MetadataCatalog = components['schemas']['SecurityMetadataCatalog'];
type Plan = MetadataCatalog['plans'][number];
type Field = MetadataCatalog['fields'][number];
type Value = components['schemas']['SecurityValue']['value'];
type Row = { field: Field; status: string; value?: Value };
type Props = { catalog: MetadataCatalog; plan?: Plan; item?: Occurrence; title?: string };

function visible(status: string) {
  return status === 'observed' || status === 'policy_derived';
}

// Resolve only this occurrence's plan. The search index uses these same safe rows.
export function metadataRows(catalog: MetadataCatalog, plan?: Plan, item?: Occurrence): Row[] {
  if (!plan) return catalog.fields.map(field => ({ field, status: field.status }));
  const descriptors = new Map(catalog.fields.filter(f => f.source === plan.source).map(f => [f.id, f]));
  const values = new Map(item?.metadata?.map(v => [v.id, v]));
  const rows: Row[] = [];
  for (const id of plan.fields) {
    const field = descriptors.get(id);
    if (!field) continue;
    const entry = values.get(id);
    const status = item && visible(field.status) ? entry?.status ?? 'unavailable' : field.status;
    rows.push({ field, status, value: visible(status) ? entry?.value : undefined });
  }
  return rows;
}

export function MetadataValue({ value }: { value: Value }) {
  const [expanded, setExpanded] = useState(false);
  if (value == null) return <>—</>;
  if (!Array.isArray(value)) return <>{String(value)}</>;
  if (!value.length) return <>Empty list</>;
  return <>
    <Button variant="subtle" size="compact-sm" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
      {expanded ? 'Hide' : 'Show'} {value.length} {value.length === 1 ? 'value' : 'values'}
    </Button>
    {expanded && <ol className={styles.values}>{value.map((v, i) => <li key={i}>{v}</li>)}</ol>}
  </>;
}

const pageSize = 15;

export function FieldTable({ rows, event }: { rows: Row[]; event: boolean }) {
  const [query, setQuery] = useState('');
  const [source, setSource] = useState('');
  const [status, setStatus] = useState('');
  const [page, setPage] = useState(1);
  const term = query.trim().toLowerCase();
  const matching = rows.filter(({ field: f, status: s, value }) => (!source || source === f.source) &&
    (!status || status === s) && [f.label, f.key, f.type, f.group, f.origin, f.source, f.argument, label(s), value]
      .join(' ').toLowerCase().includes(term));
  const pages = Math.ceil(matching.length / pageSize);
  const current = Math.min(page, pages || 1);
  const start = (current - 1) * pageSize;
  const sources = [...new Set(rows.map(r => r.field.source))];
  const counts = new Map<string, number>();
  for (const row of rows) counts.set(row.status, (counts.get(row.status) ?? 0) + 1);
  return <Stack gap="sm">
    <Group align="end" gap="sm">
      <TextInput style={{ flex: '1 1 220px' }} data-autofocus label="Search fields" value={query}
        placeholder={event ? 'Field, key or value' : 'Field, key or type'}
        onChange={e => { setQuery(e.currentTarget.value); setPage(1); }} />
      {sources.length > 1 && <NativeSelect label="Source" value={source} onChange={e => { setSource(e.currentTarget.value); setPage(1); }}>
        <option value="">All sources</option>{sources.map(s => <option key={s} value={s}>{label(s)}</option>)}
      </NativeSelect>}
      <NativeSelect label="Field status" value={status} onChange={e => { setStatus(e.currentTarget.value); setPage(1); }}>
        <option value="">All states</option>{Array.from(counts, ([s, count]) => <option key={s} value={s}>{label(s)} ({count})</option>)}
      </NativeSelect>
    </Group>
    <Group justify="space-between">
      <Text size="sm" role="status">{matching.length ? `${start + 1}–${Math.min(start + pageSize, matching.length)} of ${matching.length} fields` : 'No matching fields.'}</Text>
      {(query || status || source) && <Button variant="subtle" size="compact-sm"
        onClick={() => { setQuery(''); setStatus(''); setSource(''); setPage(1); }}>Clear filters</Button>}
    </Group>
    {!!matching.length && <Table aria-label="Metadata fields" className={styles.metadata} highlightOnHover verticalSpacing="sm">
      <Table.Thead><Table.Tr>
        <Table.Th>Field and key</Table.Th>{event && <Table.Th>Value</Table.Th>}
        <Table.Th>Source and type</Table.Th><Table.Th>Status</Table.Th>
      </Table.Tr></Table.Thead>
      <Table.Tbody>{matching.slice(start, start + pageSize).map(({ field, status, value }) =>
        <Table.Tr key={field.id}>
          <Table.Td>
            <Text size="sm" fw={600}>{field.label}</Text>
            <Text size="xs" ff="monospace" c="dimmed">{field.key}</Text>
            {field.argument && <Text size="xs">Argument · {field.argument}</Text>}
          </Table.Td>
          {event && <Table.Td><MetadataValue value={value} /></Table.Td>}
          <Table.Td>
            <Text size="sm">{label(field.source)} · {label(field.origin)}</Text>
            <Text size="xs" c="dimmed">{field.type}{field.list ? ' list' : ''} · {field.group}</Text>
          </Table.Td>
          <Table.Td><State value={status} /></Table.Td>
        </Table.Tr>)}</Table.Tbody>
    </Table>}
    {pages > 1 && <Pagination size="sm" siblings={0} total={pages} value={current} onChange={setPage} />}
  </Stack>;
}

export function MetadataBrowser({ catalog, plan, item, title }: Props) {
  const [open, setOpen] = useState(false);
  const name = item ? 'All metadata' : plan ? 'Review fields' : 'Field catalog';
  const rows = open ? metadataRows(catalog, plan, item) : [];
  const missing = plan ? plan.fields.length - rows.length : 0;
  const available = rows.filter(row => visible(row.status)).length;
  return <>
    <Button aria-haspopup="dialog" variant={plan ? 'light' : 'default'} size={plan ? 'xs' : 'sm'}
      mt={item ? 'sm' : 0} onClick={() => setOpen(true)}>{name}</Button>
    <Drawer opened={open} onClose={() => setOpen(false)} position="right" size="min(100%, 56rem)"
      title={name} closeButtonProps={{ 'aria-label': 'Close metadata' }}>
      {open && <Stack className={styles.page} gap="sm">
        {title && <Text fw={600} size="lg">{title}</Text>}
        {item?.observedAt && <Text size="sm">Observed {item.observedAt.replace('T', ' ').replace(/Z$/, ' UTC')}</Text>}
        <Text size="sm" c="dimmed">{catalog.version}</Text>
        <Text size="sm">{item ? 'Observed values come from the report. Policy-derived values describe the matching rule.' :
          plan ? 'These fields describe the evidence this rule can provide. Availability varies by event.' :
          'Browse fields supported by the pinned sensors. Rules select a subset for each event.'}
          {' '}Withheld values stay private. Not collected means the sensor integration omits the field.</Text>
        {missing > 0 && <Text c="orange" role="status">Evidence gap. Missing field definitions · {missing}</Text>}
        <Group gap="md">
          <Text size="sm" fw={600}>{available} {item ? 'reported or derived' : 'eligible'}</Text>
          <Text size="sm" c="dimmed">{rows.length - available} restricted or missing</Text>
        </Group>
        <FieldTable rows={rows} event={!!item} />
      </Stack>}
    </Drawer>
  </>;
}
