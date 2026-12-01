import { useId, useLayoutEffect, useRef, useState, type FormEvent } from 'react';
import {
  Button, Checkbox, Drawer, Group, NativeSelect, Pill, SimpleGrid, Stack, Table, Text, TextInput, UnstyledButton,
} from '@mantine/core';
import { inventoryActionOptions } from './inventory-capabilities';
import { workspaceMilestones, workspaceState } from './workspace';
import classes from './inventory-controls.module.css';

type SortField = 'name' | 'owner' | 'state' | 'cpu' | 'memory' | 'disk' | 'activity' | 'services' | 'actions';
export type InventorySort = { by: SortField; direction: 'asc' | 'desc' } | null;

const resourceMetrics = [
  { value: 'cpu', label: 'CPU' },
  { value: 'memory', label: 'Memory' },
  { value: 'disk', label: 'Disk' },
] as const;
type ResourceMetric = typeof resourceMetrics[number]['value'];

function sortDirection(sort: InventorySort, field: SortField) {
  if (sort?.by !== field) return undefined;
  return sort.direction === 'asc' ? 'ascending' : 'descending';
}

function SortIcon({ direction }: { direction?: 'ascending' | 'descending' }) {
  return <svg className={classes.sortIcon} width={14} height={14} viewBox="0 0 16 16" fill="none" stroke="currentColor"
    strokeWidth={1.5} aria-hidden="true" focusable="false">
    {direction === 'ascending' ? <path d="M8 14V2m-5 5 5-5 5 5" /> :
      direction === 'descending' ? <path d="M8 2v12m-5-5 5 5 5-5" /> :
      <path d="m4 6 4-4 4 4m-8 4 4 4 4-4" />}
  </svg>;
}

export function InventoryHeaders({ admin, sort, onSort }: {
  admin: boolean; sort: InventorySort; onSort: (sort: InventorySort) => void;
}) {
  const activeMetric = resourceMetrics.find(item => item.value === sort?.by);
  const [metric, setMetric] = useState<ResourceMetric>(activeMetric?.value ?? 'cpu');
  const resource = activeMetric ?? resourceMetrics.find(item => item.value === metric)!;
  function header(label: string, field: SortField, isResource = false) {
    const direction = sortDirection(sort, field);
    return <Table.Th className={classes.sortHeader} scope="col" aria-label={label} aria-sort={direction}>
      <Group gap={4} wrap="nowrap">
        <UnstyledButton fw={600} py={6} type="button" aria-label={`Sort by ${isResource ? resource.label : label}`}
          onClick={() => onSort(direction === 'descending' ? null : { by: field, direction: direction ? 'desc' : 'asc' })}>
          <Group component="span" gap={4} wrap="nowrap">{label}<SortIcon direction={direction} /></Group>
        </UnstyledButton>
        {isResource ? <NativeSelect aria-label="Resource sort metric" size="xs" w={90} value={resource.value}
          data={[...resourceMetrics]} onChange={event => {
            const next = event.currentTarget.value as ResourceMetric;
            setMetric(next);
            onSort({ by: next, direction: 'asc' });
          }} /> : null}
      </Group>
    </Table.Th>;
  }
  return <Table.Thead><Table.Tr>
    {header('Workspace', 'name')}{admin ? header('Owner', 'owner') : null}
    {header('State', 'state')}{header('Resources', resource.value, true)}
    {header('Last activity', 'activity')}{header('Services', 'services')}{header('Actions', 'actions')}
  </Table.Tr></Table.Thead>;
}

const fieldLabels = {
  name: 'Workspace name', ownerName: 'Owner name',
  minCpu: 'Minimum vCPU', maxCpu: 'Maximum vCPU',
  minMemory: 'Minimum memory (MiB)', maxMemory: 'Maximum memory (MiB)',
  minDisk: 'Minimum disk (MiB)', maxDisk: 'Maximum disk (MiB)',
  activityFrom: 'Activity from', activityBefore: 'Activity through', activityMissing: 'No recorded activity',
  lifecycleMode: 'Lifecycle mode', nextState: 'Next state', service: 'Available service', action: 'Available action',
} as const;
type FilterField = keyof typeof fieldLabels;
export type InventoryFilters = Partial<Record<FilterField, string>>;

const ranges = [
  ['minCpu', 'maxCpu'], ['minMemory', 'maxMemory'], ['minDisk', 'maxDisk'],
] as const;
const selectOptions = {
  lifecycleMode: [
    { value: 'settled', label: 'Settled' }, { value: 'transitioning', label: 'Transitioning' },
    { value: 'timed_out', label: 'Timed out' }, { value: 'failed', label: 'Failed' },
  ],
  nextState: [...workspaceMilestones, 'deleted', 'failed'].map(value => ({ value, label: workspaceState(value) })),
  service: [{ value: 'claude-code', label: 'Claude Code' }, { value: 'ide', label: 'VS Code' }, { value: 'ssh', label: 'SSH' }, { value: 'none', label: 'No available services' }],
  action: inventoryActionOptions,
};

function filterLabel(field: FilterField, value: string) {
  if (field === 'activityMissing') return fieldLabels[field];
  const options = selectOptions[field as keyof typeof selectOptions];
  return `${fieldLabels[field]} · ${options?.find(option => option.value === value)?.label ?? value}`;
}

function validate(draft: InventoryFilters) {
  const errors: InventoryFilters = {};
  for (const [minimum, maximum] of ranges) {
    for (const field of [minimum, maximum]) {
      const value = draft[field];
      if (value && (!/^\d+$/.test(value) || !Number.isSafeInteger(Number(value)))) {
        errors[field] = 'Enter a whole number of zero or more.';
      }
    }
    if (draft[minimum] && draft[maximum] && !errors[minimum] && !errors[maximum] && Number(draft[minimum]) > Number(draft[maximum])) {
      errors[maximum] = 'Use a maximum at least as large as the minimum.';
    }
  }
  for (const field of ['activityFrom', 'activityBefore'] as const) {
    if (draft[field] && !/^\d{4}-\d{2}-\d{2}$/.test(draft[field])) errors[field] = 'Enter a date with a four-digit year.';
  }
  if (draft.activityFrom && draft.activityBefore && !errors.activityFrom && !errors.activityBefore && draft.activityBefore < draft.activityFrom) {
    errors.activityBefore = 'Choose the same day as the start date or later.';
  }
  return errors;
}

export type InventoryFilterKey = 'state' | 'showDeleted' | 'onlyMine' | FilterField;

interface AppliedFilter {
  key: InventoryFilterKey;
  label: string;
}

export function appliedInventoryFilters(
  { state, showDeleted, filters }: { state: string; showDeleted: boolean; filters: InventoryFilters },
  admin: boolean, onlyMine: boolean,
) {
  const applied: AppliedFilter[] = [];
  if (state) applied.push({ key: 'state', label: `Current state · ${workspaceState(state)}` });
  if (showDeleted) applied.push({ key: 'showDeleted', label: 'Show deleted workspaces' });
  if (admin && onlyMine) applied.push({ key: 'onlyMine', label: 'Only my workspaces' });
  for (const field of Object.keys(fieldLabels) as FilterField[]) {
    const value = filters[field];
    if (value && (admin || field !== 'ownerName')) applied.push({ key: field, label: filterLabel(field, value) });
  }
  return applied;
}

export function InventoryFilterSummary({ applied, onRemove, onClear, focusToolbar }: {
  applied: AppliedFilter[]; onRemove: (key: InventoryFilterKey) => void; onClear: () => void; focusToolbar: () => void;
}) {
  const list = useRef<HTMLDivElement>(null);
  const focusIndex = useRef<number | null>(null);
  // After removal, focus the next surviving tag or return to the toolbar if empty.
  useLayoutEffect(() => {
    if (focusIndex.current === null) return;
    const buttons = list.current?.querySelectorAll('button');
    if (buttons?.length) buttons[Math.min(focusIndex.current, buttons.length - 1)].focus();
    else focusToolbar();
    focusIndex.current = null;
  }, [applied, focusToolbar]);

  if (!applied.length) return null;
  return <Group gap="xs" className={classes.appliedRow}>
    <Text size="sm" fw={600} aria-live="polite">Applied filters ({applied.length})</Text>
    <Group ref={list} gap={8} maw="100%" role="list" aria-label="Applied filters">
      {applied.map(({ key, label }, index) => (
        <Pill key={key} withRemoveButton size="md" flex="0 0 auto" className={classes.filterPill}
          role="listitem" title={label}
          removeButtonProps={{ 'aria-label': `Remove ${label}`, title: `Remove ${label}`, 'aria-hidden': undefined, tabIndex: 0 }}
          onRemove={() => { focusIndex.current = index; onRemove(key); }}>
          {label}
        </Pill>
      ))}
    </Group>
    <Button variant="subtle" size="compact-sm" onClick={() => { focusIndex.current = 0; onClear(); }}>Clear all</Button>
  </Group>;
}

export function InventoryFiltersControl({ admin, filters, onApply }: {
  admin: boolean; filters: InventoryFilters; onApply: (filters: InventoryFilters) => void;
}) {
  const [opened, setOpened] = useState(false);
  const panelID = useId();
  const toggle = useRef<HTMLButtonElement>(null);
  function close() {
    setOpened(false);
    toggle.current?.focus();
  }
  return <>
    <Button variant="default" ref={toggle} aria-expanded={opened} aria-controls={opened ? panelID : undefined} aria-haspopup="dialog"
      onClick={() => setOpened(true)}>
      Column filters
    </Button>
    <Drawer opened={opened} onClose={close} position="right" size="lg" title="Column filters"
      closeButtonProps={{ 'aria-label': 'Close column filters' }} transitionProps={{ duration: 0 }}>
      {opened ? <div id={panelID}><FilterForm key={JSON.stringify(filters)} admin={admin} filters={filters} onCancel={close}
        onApply={value => { onApply(value); close(); }} /></div> : null}
    </Drawer>
  </>;
}

function FilterForm({ admin, filters, onCancel, onApply }: {
  admin: boolean; filters: InventoryFilters; onCancel: () => void; onApply: (filters: InventoryFilters) => void;
}) {
  const [draft, setDraft] = useState(filters);
  const [submitted, setSubmitted] = useState(false);
  const errors = validate(draft);
  function change(field: FilterField, value: string) {
    setDraft(current => ({ ...current, [field]: value }));
  }
  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setSubmitted(true);
    const firstError = Object.keys(errors)[0];
    if (firstError) {
      const input = event.currentTarget.elements.namedItem(firstError);
      if (input instanceof HTMLElement) input.focus();
      return;
    }
    const cleaned: InventoryFilters = {};
    for (const field of Object.keys(fieldLabels) as FilterField[]) {
      const value = draft[field]?.trim();
      if (value && (admin || field !== 'ownerName')) cleaned[field] = value;
    }
    onApply(cleaned);
  }
  function input(field: FilterField, type: 'text' | 'number' | 'date') {
    return <TextInput key={field} label={fieldLabels[field]} name={field} type={type} value={draft[field] ?? ''}
      min={type === 'number' ? 0 : undefined} step={type === 'number' ? 1 : undefined}
      disabled={type === 'date' && draft.activityMissing === 'true'}
      error={submitted ? errors[field] : undefined} onChange={event => change(field, event.currentTarget.value)} />;
  }
  function select(field: keyof typeof selectOptions, emptyLabel: string) {
    return <NativeSelect label={fieldLabels[field]} value={draft[field] ?? ''} onChange={event => change(field, event.currentTarget.value)}
      data={[{ value: '', label: emptyLabel }, ...selectOptions[field]]} />;
  }
  return <form aria-label="Workspace column filters" noValidate onSubmit={submit}>
    <Stack gap="md">
      <SimpleGrid cols={{ base: 1, sm: 2 }}>
        {input('name', 'text')}{admin ? input('ownerName', 'text') : null}
        {select('lifecycleMode', 'All modes')}{select('nextState', 'All next states')}
      </SimpleGrid>
      <SimpleGrid cols={{ base: 1, sm: 3 }}>
        {ranges.map(([minimum, maximum]) => <Stack gap="xs" key={minimum}>
          {input(minimum, 'number')}{input(maximum, 'number')}
        </Stack>)}
      </SimpleGrid>
      <SimpleGrid cols={{ base: 1, sm: 2 }}>
        {input('activityFrom', 'date')}{input('activityBefore', 'date')}
      </SimpleGrid>
      <Checkbox label={fieldLabels.activityMissing} checked={draft.activityMissing === 'true'} onChange={event => {
        const checked = event.currentTarget.checked;
        setDraft(current => checked ? { ...current, activityFrom: '', activityBefore: '', activityMissing: 'true' } : { ...current, activityMissing: '' });
      }} />
      <SimpleGrid cols={{ base: 1, sm: 2 }}>
        {select('service', 'All services')}{select('action', 'All actions')}
      </SimpleGrid>
      <Group justify="space-between">
        <Button variant="subtle" onClick={() => { setDraft({}); setSubmitted(false); }}>Reset fields</Button>
        <Group gap="xs">
          <Button variant="default" onClick={onCancel}>Cancel</Button>
          <Button type="submit">Apply filters</Button>
        </Group>
      </Group>
    </Stack>
  </form>;
}
