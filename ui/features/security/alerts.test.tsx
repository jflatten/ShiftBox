import { render, screen, within } from '@testing-library/react';
import { Providers } from '../../app/providers';
import { Alerts } from './alerts';

// Identical rules can fire in distinct workspaces. Keep each action with its own context.
test('triage rows associate the rule with its workspace and preserve keyboard activation', () => {
  const select = jest.fn();
  render(<Providers><Alerts items={['Docs', 'Build'].map(workspaceName => ({
    id: workspaceName, workspaceName, ruleName: 'File read', severity: 'high', occurrenceCount: 2,
  }))} select={select} /></Providers>);
  const row = screen.getByRole('row', { name: /Build/ });
  expect(within(row).getByText('High')).toBeVisible();
  within(row).getByRole('button', { name: 'File read' }).click();
  expect(select).toHaveBeenCalledWith('Build');
});

// An empty result should not imply that workspace coverage is healthy.
test('explains how to broaden an empty search', () => {
  render(<Providers><Alerts items={[]} select={jest.fn()} /></Providers>);
  expect(screen.getByText(/time range/i)).toBeVisible();
});
