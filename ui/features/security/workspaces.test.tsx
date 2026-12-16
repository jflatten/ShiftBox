import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Providers } from '../../app/providers';
import { Coverage } from './workspaces';

// An unsupported tool is a scope limitation. A real sensor error must
// remain visible, even when the scope limitation is also present.
test('shows Prempti rule scope separately from sensor errors', () => {
  render(<Providers><Coverage rows={[
    { id: 'a', name: 'Native', agentStatus: 'unavailable', runtimeStatus: 'degraded', rejectedCount: 1, agentRulesPartial: true,
      agentRuleScope: [{name: 'File write', status: 'partial', reasons: ['Limited file paths.']}] },
    { id: 'b', name: 'Legacy', agentStatus: 'healthy', runtimeStatus: 'healthy' },
  ]} /></Providers>);
  const row = within(screen.getByRole('row', { name: /Native/ }));
  expect(row.getByRole('button', { name: /Review Prempti rules for Native/ })).toHaveTextContent('0 of 1 supported');
  expect(row.getByText('Unavailable')).toBeVisible();
  expect(row.getByText('Degraded')).toBeVisible();
  expect(row.getByText(/1 rejected/)).toBeVisible();
  expect(screen.queryByText(/Some Prempti rules/)).toBeNull();
  expect(within(screen.getByRole('row', { name: /Legacy/ })).queryByRole('button', {name: /Review Prempti/})).toBeNull();
});

// Other agents' rules should not inflate the denominator. A reviewer can locate the exact
// missing input, reset a search with no results, and review the complete enabled list.
test('reviews applicable Prempti rules independently of tool activity', async () => {
  const user = userEvent.setup();
  render(<Providers><Coverage rows={[{ id: 'a', name: 'Trial', agentStatus: 'healthy', agentRulesPartial: true,
    agentRuleScope: [
      { name: 'File read', status: 'supported', reasons: [] },
      { name: 'Search', status: 'partial', reasons: ['Search applies to project paths only.'] },
      { name: 'Submit form', status: 'unsupported', reasons: ['Missing form input.'] },
      { name: 'Other platform', status: 'inapplicable', reasons: ['Windows only.'] },
    ] }]} /></Providers>);
  const trigger = screen.getByRole('button', {name: /Review Prempti rules for Trial/});
  expect(trigger).toHaveTextContent('1 of 3 supported');
  await user.click(trigger);
  const dialog = within(await screen.findByRole('dialog', {name: /Prempti rule coverage/}));
  for (const label of ['Supported', 'Partial', 'Unsupported', 'Inapplicable']) {
    expect(dialog.getByRole('option', {name: label + ' (1)'})).toBeInTheDocument();
  }
  await user.selectOptions(dialog.getByLabelText('Rule support'), 'unsupported');
  expect(dialog.getByText('Missing form input.')).toBeVisible();
  expect(dialog.queryByText('File read')).toBeNull();
  await user.type(dialog.getByLabelText('Search rules and reasons'), 'Windows');
  expect(dialog.getByText('No matching rules.')).toBeVisible();
  await user.click(dialog.getByRole('button', {name: 'Clear filters'}));
  expect(dialog.getByText('File read')).toBeVisible();
  expect(dialog.getByText('Windows only.')).toBeVisible();
});

// An inapplicable-only policy has no denominator and should never show a failure or NaN.
test('distinguishes no applicable rules from fully supported rules', () => {
  render(<Providers><Coverage rows={[
    { id: 'a', name: 'One', agentRuleScope: [{name: 'Only Windows', status: 'inapplicable', reasons: ['Windows only.']}] },
    { id: 'b', name: 'Two', agentRuleScope: [{name: 'Read', status: 'supported', reasons: []}] },
  ]} /></Providers>);
  expect(screen.getByRole('button', {name: /Review Prempti rules for One/})).toHaveTextContent('No applicable rules');
  expect(screen.getByRole('button', {name: /Review Prempti rules for Two/})).toHaveTextContent('1 of 1 supported');
});

// An installed hook needs no corrective action. Missing evidence must stay distinct.
test('explains Ready only for a verified installation waiting for a request', () => {
  render(<Providers><Coverage rows={[
    { id: 'a', name: 'Idle', agentStatus: 'ready', runtimeStatus: 'healthy' },
    { id: 'b', name: 'Starting', agentStatus: 'unverified' },
  ]} /></Providers>);
  const idle = within(screen.getByRole('row', { name: /Idle/ }));
  expect(idle.getByText('Ready')).toBeVisible();
  expect(idle.getByText('Waiting for the first tool request.')).toBeVisible();
  expect(screen.getByText('Unverified')).toBeVisible();
  expect(screen.getAllByText(/Waiting for/)).toHaveLength(1);
});
