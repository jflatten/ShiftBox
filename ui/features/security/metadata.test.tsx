import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { Providers } from '../../app/providers';
import { AgentTimeline } from './agent-timeline';
import { MetadataBrowser } from './metadata';
import type { components } from '../../lib/api-types';

const fields = ['target', 'zero', 'flag', 'names', 'empty', 'when', 'private'].map(id => ({
  source: 'falco', id, key: 'new.' + id, label: 'Example ' + id, origin: 'runtime',
  group: id === 'target' ? 'Summary' : 'Extension', type: id === 'flag' ? 'bool' : 'string',
  list: ['names', 'empty'].includes(id), status: id === 'private' ? 'withheld' : 'observed',
}));
const plan = { id: 'old', ruleId: 'example', source: 'falco', fields: fields.map(field => field.id) };
const catalog = { version: 'fixture', fields, plans: [plan] };
const event: components['schemas']['SecurityOccurrence'] = {
  source: 'falco', ruleId: 'example', id: 'fire', planId: 'old', ruleName: 'New plugin',
  metadata: [
    { id: 'target', status: 'observed', value: 'Reviewed file' },
    { id: 'zero', status: 'observed', value: 0 },
    { id: 'flag', status: 'observed', value: false },
    { id: 'names', status: 'observed', value: ['<strong>literal</strong>', 'second'] },
    { id: 'empty', status: 'observed', value: [] },
    { id: 'when', status: 'observed', value: '1797368169438311422' },
    { id: 'private', status: 'withheld', value: 'NEVER_SHOW' },
  ],
};

// An unfamiliar field should render without adding a new branch for its rule or plugin.
test('searchable event details preserve zero, false, lists and nanoseconds', async () => {
  render(<Providers><AgentTimeline occurrences={[event]} catalog={catalog} /></Providers>);
  expect(screen.getByText('Reviewed file')).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: 'All metadata' }));
  const drawer = await screen.findByRole('dialog');
  await waitFor(() => expect(drawer).toBeVisible());
  const detail = within(drawer);
  for (const value of ['0', 'false', 'Empty list', '1797368169438311422', 'Withheld']) {
    expect(within(detail.getByRole('table')).getByText(value)).toBeVisible();
  }
  expect(document.body).not.toHaveTextContent('NEVER_SHOW');
  fireEvent.click(detail.getByRole('button', { name: 'Show 2 values' }));
  expect(detail.getByText('<strong>literal</strong>')).toBeVisible();
  fireEvent.change(detail.getByLabelText('Search fields'), { target: { value: 'new.flag' } });
  expect(detail.getByText('false')).toBeVisible();
  expect(detail.queryByText('new.target')).toBeNull();
});

// The same rule ID may appear in another deployment with a different historical plan.
test('a missing plan cannot expose even a valid-looking summary', () => {
  render(<Providers><AgentTimeline occurrences={[{ ...event, planId: 'missing' }]} catalog={catalog} /></Providers>);
  expect(screen.getByText(/evidence gap/i)).toBeVisible();
  expect(screen.queryByText('Reviewed file')).toBeNull();
});

// The inventory is source-wide while validation limits the reviewer to one rule's fields.
test('shows only the chosen plan during rule validation', async () => {
  render(<Providers><MetadataBrowser catalog={catalog} plan={{ ...plan, fields: ['private'] }} title="New plugin" /></Providers>);
  fireEvent.click(screen.getByRole('button', { name: /Review fields/ }));
  const drawer = await screen.findByRole('dialog');
  await waitFor(() => expect(drawer).toBeVisible());
  const detail = within(drawer);
  expect(detail.getByText('new.private')).toBeVisible();
  expect(detail.queryByText('new.target')).toBeNull();
});
