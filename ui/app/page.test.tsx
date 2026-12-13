import { render, screen, waitFor } from '@testing-library/react';
import Home from './page';
import { Providers } from './providers';

const mockReplace = jest.fn();
jest.mock('next/navigation', () => ({ usePathname: () => '/', useRouter: () => ({ replace: mockReplace }) }));

// An authenticated visit to the site root opens Projects without an overview.
test('opens Projects from the root for a normal session', async () => {
  const original = globalThis.fetch;
  globalThis.fetch = jest.fn().mockResolvedValue({ ok: true, json: async () => ({
    user: { id: 'owner', role: 'member' }, mode: 'normal', installationState: 'active', permissions: [],
  }) });
  try {
    render(<Providers><Home /></Providers>);
    await waitFor(() => expect(mockReplace).toHaveBeenCalledWith('/templates/'));
    expect(screen.queryByRole('heading', { name: 'Your development environments' })).not.toBeInTheDocument();
  } finally { globalThis.fetch = original; mockReplace.mockClear(); }
});

// An unavailable controller must remain an explicit condition, not an empty successful workspace list.
test('shows a persistent connection error when the session API is unavailable', async () => {
  const original = globalThis.fetch;
  globalThis.fetch = jest.fn().mockResolvedValue({ ok: false, status: 503, headers: new Headers() });
  try {
    render(<Providers><Home /></Providers>);
    expect(await screen.findByRole('alert')).toHaveTextContent('Unable to complete the request');
    expect(screen.queryByRole('link', { name: 'Workspaces' })).not.toBeInTheDocument();
  } finally { globalThis.fetch = original; }
});

// Public controller guidance and request references survive the session-read boundary.
test('shows the controller problem from a failed session read', async () => {
  const original = globalThis.fetch;
  globalThis.fetch = jest.fn().mockResolvedValue({ ok: false, status: 503, headers: new Headers({ 'Content-Type': 'application/problem+json' }), json: async () => ({ type: 'about:blank', title: 'Installation needs attention', status: 503, code: 'installation.blocked', requestId: 'session-reference', detail: 'Contact your administrator.' }) });
  try {
    render(<Providers><Home /></Providers>);
    expect(await screen.findByRole('alert')).toHaveTextContent('Installation needs attention');
    expect(screen.getByRole('alert')).toHaveTextContent('session-reference');
  } finally { globalThis.fetch = original; }
});

const mockLogin = jest.fn();
jest.mock('../lib/login-navigation', () => ({ ...jest.requireActual('../lib/login-navigation'), returnToLoginOnSessionLoss: () => false, openLogin: (...args: unknown[]) => mockLogin(...args) }));

// Only the active upstream is public; both choices preserve an outstanding helper request.
test('opens Dex directly while preserving session expiry and helper pairing', async () => {
  const original = globalThis.fetch;
  window.history.replaceState(null, '', '/#session-expired');
  sessionStorage.setItem(
    'shiftbox:pending-helper',
    JSON.stringify({
      version: 1,
      deadline: Date.now() + 60000,
      request: {
        state: 'x'.repeat(24),
        challenge: 'y'.repeat(43),
        redirectUri: 'http://127.0.0.1:51234/callback',
      },
    }),
  );
  globalThis.fetch = jest.fn().mockResolvedValue({ ok: false, status: 401 });
  try {
    render(<Providers><Home /></Providers>);
    await waitFor(() => expect(mockLogin).toHaveBeenCalledWith('session-expired', true));
    expect(screen.queryByRole('link', {name: /Sign in/})).toBeNull();
  } finally {
    globalThis.fetch = original;
    window.history.replaceState(null, '', '/');
    sessionStorage.removeItem('shiftbox:pending-helper');
  }
});

// The home page should never wait for provider discovery before opening local login.
test('opens the combined login without a chooser', async () => {
  const original = globalThis.fetch;
  globalThis.fetch = jest.fn().mockResolvedValue({ ok: false, status: 401 });
  try {
    render(<Providers><Home /></Providers>);
    await waitFor(() => expect(mockLogin).toHaveBeenCalledWith(undefined, false));
    expect(globalThis.fetch).not.toHaveBeenCalledWith('/auth/options', expect.anything());
  } finally { globalThis.fetch = original; }
});
