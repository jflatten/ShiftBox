import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Providers } from '../../app/providers';
import { Groups } from './groups';

const originalFetch = globalThis.fetch;
beforeEach(() => {
  // Mantine hides detached dropdown anchors; give jsdom a visible viewport.
  jest.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({
    x: 0, y: 0, top: 0, left: 0, right: 100, bottom: 40, width: 100, height: 40, toJSON: () => ({}),
  });
  jest.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1024);
  jest.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(768);
});
afterEach(() => { globalThis.fetch = originalFetch; jest.restoreAllMocks(); });

const session = {
  user: { id: 'admin', role: 'administrator' }, mode: 'normal', installationState: 'active',
  permissions: ['user.list', 'group.list', 'group.manage'], csrfToken: 'fixture',
};
const users = [
  { id: 'one', primaryEmail: 'one@example.test', membershipState: 'active' },
  { id: 'two', primaryEmail: 'two@example.test', membershipState: 'disabled' },
];
function json(payload: unknown) {
  return { ok: true, status: 200, json: async () => payload } as Response;
}

// A group must retain a member. A disabled account already in a group can
// be removed, and the update uses the version the administrator reviewed.
test('replaces a disabled member only after another member is selected', async () => {
  globalThis.fetch = jest.fn(async path => json(path === '/api/v1/session' ? session :
    path === '/api/v1/admin/users' ? users : { items: [{ id: 'eng', name: 'Engineering', memberIds: ['two'], version: 3 }] }));
  const user = userEvent.setup();
  render(<Providers><Groups /></Providers>);
  await user.click(await screen.findByRole('button', { name: 'Edit Engineering' }));
  const dialog = screen.getByRole('dialog', { name: 'Edit group' });
  const save = within(dialog).getByRole('button', { name: 'Save changes' });
  await user.click(within(dialog).getByRole('button', { name: /Remove two@example.test/ }));
  expect(save).toBeDisabled();
  await user.click(within(dialog).getByRole('combobox', { name: /Members/ }));
  await user.click(await screen.findByRole('option', { name: 'one@example.test' }));
  await user.click(save);
  expect(globalThis.fetch).toHaveBeenCalledWith('/api/v1/admin/groups/eng', expect.objectContaining({
    method: 'PUT', headers: expect.objectContaining({ 'If-Match': '"3"', 'X-CSRF-Token': 'fixture' }),
    body: JSON.stringify({ name: 'Engineering', memberIds: ['one'] }),
  }));
});

// Direct navigation by a member must leave the administrative directories private.
test('keeps group management unavailable to a member', async () => {
  globalThis.fetch = jest.fn(async () => json({ ...session, user: { id: 'member', role: 'member' } }));
  render(<Providers><Groups /></Providers>);
  expect(await screen.findByText('Administrator access required.')).toBeVisible();
  expect(screen.queryByRole('link', { name: 'Groups' })).toBeNull();
  expect(globalThis.fetch).not.toHaveBeenCalledWith('/api/v1/admin/groups', expect.anything());
  expect(globalThis.fetch).not.toHaveBeenCalledWith('/api/v1/admin/users', expect.anything());
});
