import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Providers } from '../../app/providers';
import { DotfilesPreference } from './dotfiles-preference';

const endpoint = '/api/v1/account/dotfiles';
const first = 'https://github.com/ada/dotfiles.git';
const replacement = 'https://bitbucket.org/ada/dotfiles';
const approved = replacement + '.git';
const originalFetch = globalThis.fetch;

afterEach(() => { globalThis.fetch = originalFetch; });

function preference(repositoryUrl: string | null) {
  return { ok: true, json: async () => ({ repositoryUrl }) };
}

// A keyboard save displays the controller's canonical URL; clearing uses explicit null and the same CSRF protection.
test('loads the saved URL, submits on Enter and clears the preference', async () => {
  const user = userEvent.setup();
  const request = jest.fn(async (_url: string, init?: RequestInit) => {
    if (init?.method !== 'PUT') return preference(first);
    const body = JSON.parse(String(init.body));
    return preference(body.repositoryUrl === null ? null : approved);
  });
  globalThis.fetch = request as unknown as typeof fetch;
  render(<Providers><DotfilesPreference userID="ada" csrfToken="csrf-ada" /></Providers>);

  const field = await screen.findByDisplayValue(first);
  expect(field).toHaveAccessibleName('Dotfiles repository');
  await user.clear(field);
  await user.type(field, replacement + '{Enter}');
  expect(await screen.findByDisplayValue(approved)).toBeVisible();
  expect(request).toHaveBeenCalledWith(endpoint, expect.objectContaining({
    method: 'PUT', headers: expect.objectContaining({ 'X-CSRF-Token': 'csrf-ada' }),
    body: JSON.stringify({ repositoryUrl: replacement }),
  }));
  await user.click(screen.getByRole('button', { name: 'Clear dotfiles' }));
  await waitFor(() => expect(screen.getByRole('textbox', { name: 'Dotfiles repository' })).toHaveValue(''));
  expect(request).toHaveBeenCalledWith(endpoint, expect.objectContaining({
    method: 'PUT', headers: expect.objectContaining({ 'X-CSRF-Token': 'csrf-ada' }),
    body: JSON.stringify({ repositoryUrl: null }),
  }));
});

// A denied replacement keeps the edit available for correction and ties the announced server guidance to the focused input.
test('focuses and describes the invalid URL after a denied save', async () => {
  const user = userEvent.setup();
  const request = jest.fn(async (_url: string, init?: RequestInit) => {
    if (init?.method !== 'PUT') return preference(first);
    return {
      ok: false, status: 403, headers: new Headers({ 'Content-Type': 'application/problem+json' }),
      json: async () => ({ type: 'about:blank', title: 'Access denied', status: 403, code: 'git.repository_denied',
        detail: 'Check your access to this repository.', requestId: 'fixture' }),
    };
  });
  globalThis.fetch = request as unknown as typeof fetch;
  const page = render(<Providers><DotfilesPreference userID="ada" csrfToken="csrf" /></Providers>);
  const field = await screen.findByDisplayValue(first);
  await user.clear(field);
  await user.type(field, replacement);
  await user.click(screen.getByRole('button', { name: 'Save dotfiles' }));
  expect(await screen.findByRole('alert')).toHaveTextContent('Check your access to this repository.');
  expect(field).toHaveAccessibleDescription(/Check your access to this repository/);
  expect(field).toHaveAttribute('aria-invalid', 'true');
  expect(field).toHaveFocus();
  expect(field).toHaveValue(replacement);
  page.unmount();
  render(<Providers><DotfilesPreference userID="ada" csrfToken="csrf" /></Providers>);
  expect(await screen.findByDisplayValue(first)).toBeVisible();
});

// Changing the signed-in account discards the previous draft and reads that account's own preference from the controller.
test('isolates the fetched URL and unsaved edit by account', async () => {
  const user = userEvent.setup();
  let owner = 'ada';
  const request = jest.fn(async () => preference(owner === 'ada' ? first : null));
  globalThis.fetch = request as unknown as typeof fetch;
  const page = render(<Providers><DotfilesPreference userID="ada" csrfToken="first" /></Providers>);
  const field = await screen.findByDisplayValue(first);
  await user.clear(field);
  await user.type(field, replacement);
  owner = 'grace';
  page.rerender(<Providers><DotfilesPreference userID="grace" csrfToken="second" /></Providers>);
  const newField = await screen.findByRole('textbox', { name: 'Dotfiles repository' });
  expect(newField).toHaveValue('');
  expect(request).toHaveBeenCalledTimes(2);
});
