import { useState } from 'react';
import { Table } from '@mantine/core';
import { fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Providers } from '../../app/providers';
import { appliedInventoryFilters, InventoryFiltersControl, InventoryFilterSummary, InventoryHeaders, type InventoryFilters, type InventorySort } from './inventory-controls';

// An unusually long workspace filter can be truncated visually. Hovering
// the chip must still reveal the complete field name and original value.
test('exposes the full label of a width-limited filter chip', () => {
  const name = 'regional-engineering-'.repeat(12);
  const applied = appliedInventoryFilters({ state: '', showDeleted: false, filters: { name } }, true, false);
  render(<Providers><InventoryFilterSummary applied={applied} onRemove={jest.fn()} onClear={jest.fn()} focusToolbar={jest.fn()} /></Providers>);
  expect(screen.getByRole('listitem')).toHaveAttribute('title', `Workspace name · ${name}`);
});

function SortTable({ admin = true }: { admin?: boolean }) {
  const [sort, setSort] = useState<InventorySort>(null);
  return <Table><InventoryHeaders admin={admin} sort={sort} onSort={setSort} /></Table>;
}

// Keyboard sorting cycles through both directions and back to the default.
// Switching resource metrics moves the active sort to the requested dimension.
test('cycles header sorting and distinguishes CPU, memory and disk', async () => {
  const user = userEvent.setup();
  render(<Providers><SortTable /></Providers>);
  const header = screen.getByRole('columnheader', { name: 'Workspace' });
  const button = within(header).getByRole('button', { name: 'Sort by Workspace' });
  button.focus();
  await user.keyboard('{Enter}');
  expect(header).toHaveAttribute('aria-sort', 'ascending');
  await user.keyboard(' ');
  expect(header).toHaveAttribute('aria-sort', 'descending');
  await user.keyboard('{Enter}');
  expect(header).not.toHaveAttribute('aria-sort');
  const resources = screen.getByRole('columnheader', { name: 'Resources' });
  await user.selectOptions(within(resources).getByRole('combobox', { name: 'Resource sort metric' }), 'memory');
  expect(resources).toHaveAttribute('aria-sort', 'ascending');
  await user.click(within(resources).getByRole('button', { name: 'Sort by Memory' }));
  expect(resources).toHaveAttribute('aria-sort', 'descending');
  await user.selectOptions(within(resources).getByRole('combobox'), 'disk');
  expect(resources).toHaveAttribute('aria-sort', 'ascending');
  await user.click(screen.getByRole('button', { name: 'Sort by Actions' }));
  expect(resources).not.toHaveAttribute('aria-sort');
});

// Applying a compound query is explicit. Invalid limits and reversed dates
// must be explained before the caller receives any inventory change.
test('applies validated ranges, owner and service together', async () => {
  const user = userEvent.setup();
  const onApply = jest.fn();
  function FilterHarness() {
    const [filters, setFilters] = useState<InventoryFilters>({});
    return <>
      <InventoryFiltersControl admin filters={filters} onApply={next => { onApply(next); setFilters(next); }} />
      <InventoryFilterSummary applied={appliedInventoryFilters({ state: '', showDeleted: false, filters }, true, false)}
        onRemove={jest.fn()} onClear={jest.fn()} focusToolbar={jest.fn()} />
    </>;
  }
  render(<Providers><FilterHarness /></Providers>);
  const toggle = screen.getByRole('button', { name: /Column filters/ });
  expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await user.click(toggle);
  await user.type(screen.getByLabelText('Owner name'), '  Taylor  ');
  await user.type(screen.getByLabelText('Minimum vCPU'), '8');
  await user.type(screen.getByLabelText('Maximum vCPU'), '2');
  fireEvent.change(screen.getByLabelText('Activity from'), { target: { value: '2026-11-10' } });
  fireEvent.change(screen.getByLabelText('Activity through'), { target: { value: '2026-11-08' } });
  await user.selectOptions(screen.getByLabelText('Available service'), 'ssh');
  expect(onApply).not.toHaveBeenCalled();
  await user.click(screen.getByRole('button', { name: 'Apply filters' }));
  expect(screen.getByLabelText('Maximum vCPU')).toHaveAttribute('aria-invalid', 'true');
  expect(screen.getByLabelText('Activity through')).toHaveAttribute('aria-invalid', 'true');
  expect(onApply).not.toHaveBeenCalled();
  await user.clear(screen.getByLabelText('Maximum vCPU'));
  await user.type(screen.getByLabelText('Maximum vCPU'), '10');
  fireEvent.change(screen.getByLabelText('Activity through'), { target: { value: '2026-11-10' } });
  await user.click(screen.getByRole('button', { name: 'Apply filters' }));
  expect(onApply).toHaveBeenLastCalledWith({
    ownerName: 'Taylor', minCpu: '8', maxCpu: '10', activityFrom: '2026-11-10', activityBefore: '2026-11-10', service: 'ssh',
  });
  expect(toggle).toHaveAttribute('aria-expanded', 'false');
  expect(toggle).toHaveFocus();
  const summary = screen.getByRole('list', { name: 'Applied filters' });
  expect(within(summary).getByText('Owner name · Taylor')).toBeVisible();
  expect(within(summary).getByText('Available service · SSH')).toBeVisible();
  await user.click(toggle);
  const panel = screen.getByRole('dialog', { name: 'Column filters' });
  await user.click(within(panel).getByRole('button', { name: 'Reset fields' }));
  expect(onApply).toHaveBeenCalledTimes(1);
  await user.click(within(panel).getByRole('button', { name: 'Apply filters' }));
  expect(onApply).toHaveBeenLastCalledWith({});
});

// Missing activity is exclusive of date ranges, and non-administrators
// cannot choose another owner or sort by the hidden owner column.
test('handles missing activity and hides the owner controls from members', async () => {
  const user = userEvent.setup();
  const onApply = jest.fn();
  render(<Providers><SortTable admin={false} /><InventoryFiltersControl admin={false}
    filters={{ activityFrom: '2026-11-01' }} onApply={onApply} /></Providers>);
  expect(screen.queryByRole('columnheader', { name: 'Owner' })).toBeNull();
  await user.click(screen.getByRole('button', { name: /Column filters/ }));
  expect(screen.queryByLabelText('Owner name')).toBeNull();
  await user.click(screen.getByLabelText('No recorded activity'));
  expect(screen.getByLabelText('Activity from')).toBeDisabled();
  await user.click(screen.getByRole('button', { name: 'Apply filters' }));
  expect(onApply).toHaveBeenCalledWith({ activityMissing: 'true' });
});
