import { fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Providers } from '../../app/providers';
import { Rulesets } from './rulesets';

const sha = 'a'.repeat(40);
const other = 'b'.repeat(40);
const files = ['rules/runtime.yml', 'rules/agent.yaml', 'rules/nested/other.yaml', 'rules/nested/extra.yml'];
const initialFetch = global.fetch;
afterEach(() => { global.fetch = initialFetch; });

function fixture(bitbucketConfigured = false, saved = false) {
  global.fetch = jest.fn(async url => {
    const uri = new URL(String(url), 'https://example.test');
    const value = uri.pathname.endsWith('/inspect') ? { rules: Array.from({ length: 12 }, (_, i) => ({
      name: 'Open file '+i, file: 'extra.yaml', source: 'falco', description: 'Review sensitive changes '+i, enabled: i !== 11,
      priority: 'WARNING', yaml: '- rule: Open file '+i+'\n  condition: evt.type=open\n  output: %fd.name',
    })) } : uri.pathname.endsWith('/validate') ? { snapshot: { label: 'main', commit: sha, manifest: { falco: Array.from({ length: 12 }, (_, i) => ({ id: 'file'+i, name: 'Open file '+i, severity: 'high', disabled: i === 11 })), prempti: [] } }, ruleDetails: { file11: { file: 'extra.yaml', description: 'Review sensitive changes', tags: ['audit'], priority: 'WARNING' } }, incompatible: [], affected: 0 } : uri.pathname.endsWith('/settings') ? {
      revision: 1, repository: 'https://github.com/owner/rules.git', githubAppAvailable: true, bitbucketConfigured,
    } : uri.pathname.endsWith('/rulesets') ? {
      snapshots: saved ? [{id: 'saved', label: 'main', commit: sha, falcoPaths: [files[2], files[0]], premptiPaths: [files[3], files[1]]}] : [], items: [{ label: 'main', commit: sha }, { label: 'old', commit: other }],
      projects: [], incompatible: ['Legacy Small'], files: uri.searchParams.get('commit') === sha ? files : [],
    } : { revision: 1, snapshotId: saved ? 'saved' : null, effectiveSnapshotId: saved ? 'saved' : null, mode: 'monitor', effectiveMode: 'monitor' };
    return { ok: true, json: async () => value } as Response;
  });
  render(<Providers><Rulesets user="administrator" configure csrf="csrf" /></Providers>);
}

// Switching commits clears both selections and never reuses a file listing.
test('requires disjoint nonempty YAML selections from one commit', async () => {
  fixture();
  const version = await screen.findByRole('combobox', { name: 'Version' });
  const validate = screen.getByRole('button', { name: 'Validate selection' });
  await userEvent.click(version);
  await userEvent.clear(version);
  await userEvent.type(version, 'main{ArrowDown}{Enter}');
  const falco = await screen.findByRole('combobox', { name: 'Falco rules files' });
  const prempti = screen.getByRole('combobox', { name: 'Prempti rules files' });
  expect(validate).toBeDisabled();
  const user = userEvent.setup();
  await user.click(falco);
  await user.type(falco, 'runtime{ArrowDown}{Enter}');
  expect(validate).toBeDisabled();
  await user.click(prempti);
  await user.type(prempti, 'agent{ArrowDown}{Enter}');
  expect(validate).toBeEnabled();
  // Switching mode must preserve the selected native files for validation.
  await user.selectOptions(screen.getByRole('combobox', { name: 'Mode' }), 'enforce');
  expect(screen.getByText(/Falco only detects/)).toBeVisible();
  expect(validate).toBeEnabled();
  await userEvent.click(version);
  await userEvent.clear(version);
  await userEvent.type(version, 'old{ArrowDown}{Enter}');
  expect(await screen.findByText(/fewer than two YAML files/i)).toBeVisible();
  expect(validate).toBeDisabled();
  expect(screen.queryByDisplayValue(files[0])).toBeNull();
});

// A configured integration must never send a token to another provider's URL.
test('pairs the available integration with its own repository host', async () => {
  fixture(true);
  const auth = await screen.findByLabelText('Authentication');
  const save = screen.getByRole('button', { name: 'Save repository' });
  expect(within(auth).getByRole('option', { name: /Bitbucket/ })).toBeEnabled();
  fireEvent.change(auth, { target: { value: 'bitbucket' } });
  expect(save).toBeDisabled();
  fireEvent.change(screen.getByLabelText('Repository URL'), { target: { value: 'https://bitbucket.org/example/rules.git' } });
  expect(save).toBeEnabled();
  expect(screen.queryByLabelText('Read-only token')).toBeNull();
});

// Editing a saved version retains both ordered selections. Keyboard moves
// change the sequence sent for validation without mutating the saved pin.
test('reopens saved files and reorders both sources with the keyboard', async () => {
  fixture(false, true);
  const user = userEvent.setup();
  await user.click(await screen.findByRole('button', { name: 'Choose other files' }));
  const move = await screen.findByRole('button', { name: 'Move rules/runtime.yml up' });
  move.focus();
  await user.keyboard('{Enter}');
  const down = screen.getByRole('button', { name: 'Move rules/nested/extra.yml down' });
  down.focus();
  await user.keyboard('{Enter}');
  await user.click(screen.getByRole('button', { name: 'Validate selection' }));
  expect(global.fetch).toHaveBeenCalledWith(expect.stringMatching(/rulesets\/validate$/), expect.objectContaining({
    body: JSON.stringify({ revision: 1, projectId: '', label: 'main', commit: sha, falcoPaths: [files[0], files[2]], premptiPaths: [files[1], files[3]] }),
  }));
});

// Browsing a version exposes source text without validating or changing the policy.
test('inspects the selected files before validation and clears source on close', async () => {
  fixture(false, true);
  const user = userEvent.setup();
  await user.click(await screen.findByRole('button', { name: 'Inspect' }));
  const modal = within(await screen.findByRole('dialog'));
  expect(await modal.findByText(/1–10 of 12/)).toBeVisible();
  await user.click(modal.getByRole('button', { name: '2' }));
  expect(modal.getByText('Review sensitive changes 11')).toBeVisible();
  await user.type(modal.getByLabelText('Search rules'), 'changes 11');
  expect(modal.getByText('WARNING')).toBeVisible();
  expect(modal.getByText('Disabled')).toBeVisible();
  await user.click(modal.getByRole('button', { name: /Open file 11/ }));
  expect(modal.getByText(/condition: evt.type=open/)).toHaveTextContent('output: %fd.name');
  await user.keyboard('{Escape}');
  expect(screen.queryByText(/condition: evt.type=open/)).toBeNull();
  expect(screen.getByRole('button', { name: 'Validate selection' })).toBeEnabled();
  expect(global.fetch).not.toHaveBeenCalledWith(expect.stringMatching(/validate$/), expect.anything());
  expect(global.fetch).not.toHaveBeenCalledWith(expect.anything(), expect.objectContaining({ method: 'PUT' }));
});
