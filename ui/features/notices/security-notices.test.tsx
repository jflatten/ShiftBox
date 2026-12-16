import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Providers } from '../../app/providers';
import { NoticeToast } from './notice-toast';

const originalFetch = globalThis.fetch;
afterEach(() => { globalThis.fetch = originalFetch; });

const general = { id: 'general', severity: 'info', title: 'Service update', body: 'General announcement' };
const restricted = {
  id: 'restricted', title: 'Critical workspace alert', severity: 'critical', body: 'Review the finding.',
  audience: 'admin', origin: 'system', findingId: '00000000-0000-4000-8000-000000000041',
};
const json = (data: unknown) => ({ ok: true, status: 200, headers: new Headers(), json: async () => data }) as Response;

function toast(admin: boolean) {
  const permissions = ['notice.list', 'notice.read', 'notice.dismiss'];
  if (admin) permissions.push('security.read');
  return <Providers><NoticeToast userId="reader" csrfToken="fixture" permissions={permissions} /></Providers>;
}

// The same user's cached admin rows must disappear immediately on permission loss,
// including when an old response still contains restricted items.
test('revokes the critical toast and keeps the next general announcement', async () => {
  globalThis.fetch = jest.fn(async () => json([restricted, general]));
  const view = render(toast(true));
  expect(await screen.findByText(restricted.title)).toBeVisible();
  view.rerender(toast(false));
  expect(screen.queryByText(restricted.title)).toBeNull();
  expect(screen.queryByText(restricted.body)).toBeNull();
  expect(await screen.findByText(general.title)).toBeVisible();
});

// A finding link targets the management view. Dismissal writes only personal receipts.
test('links to the finding and dismisses it only for this reader', async () => {
  const mutations: string[] = [];
  globalThis.fetch = jest.fn(async (input, init) => {
    if (init?.method === 'PATCH') {
      mutations.push(String(input) + ':' + JSON.parse(String(init.body)).state);
      return json(null);
    }
    return json(mutations.length === 2 ? [general] : [restricted, general]);
  });
  const user = userEvent.setup();
  render(toast(true));
  expect(await screen.findByRole('link', { name: /finding/i })).toHaveAttribute('href', '/security/?finding=' + restricted.findingId);
  await user.click(screen.getByRole('button', { name: 'Dismiss ' + restricted.title }));
  expect(await screen.findByText(general.title)).toBeVisible();
  expect(mutations).toEqual(['/api/v1/notices/restricted/receipt:read', '/api/v1/notices/restricted/receipt:dismissed']);
});
