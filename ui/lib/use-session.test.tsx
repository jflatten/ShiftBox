import { act, renderHook, waitFor } from '@testing-library/react';
import { Providers } from '../app/providers';
import { useSession } from './use-session';

// Another tab renewed while this tab stayed visible. Only a new controller
// response can replace the deadline and CSRF token in the old tab.
test('refreshes the session on a newer external authorization in another tab', async () => {
  const original = globalThis.fetch;
  const due = Date.now() + 15000;
  const session = (deadline: number, csrfToken: string) => ({
    ok: true, status: 200, json: async () => ({
      user: { id: 'member', role: 'member' }, authMethod: 'external', csrfToken,
      expiresAt: new Date(deadline).toISOString(), permissions: ['session.external_reauthorize'],
    }),
  });
  const request = jest.fn().mockResolvedValueOnce(session(due, 'old')).mockResolvedValueOnce(session(due + 300000, 'new'));
  globalThis.fetch = request;
  try {
    const { result } = renderHook(() => useSession(), { wrapper: Providers });
    await waitFor(() => expect(result.current.session?.csrfToken).toBe('old'));
    const key = 'shiftbox.externalDeadline';
    expect(localStorage.getItem(key)).toBe(String(due));
    const notify = (value: number) => window.dispatchEvent(new StorageEvent('storage', { key, newValue: String(value) }));
    act(() => { notify(due); });
    expect(request).toHaveBeenCalledTimes(1);
    act(() => { notify(due + 600000); });
    await waitFor(() => expect(result.current.session?.csrfToken).toBe('new'));
    expect(result.current.session?.expiresAt).toBe(new Date(due + 300000).toISOString());
    expect(request).toHaveBeenCalledTimes(2);
  } finally { globalThis.fetch = original; localStorage.clear(); }
});
