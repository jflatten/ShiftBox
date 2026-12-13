import { act, render } from '@testing-library/react';
import { Providers } from '../../app/providers';
import { AutomaticRenewal } from './external-reauthorization';
import { followRenewal } from '../../lib/login-navigation';
jest.mock('../../lib/login-navigation');

// Background tabs must not race the foreground tab or start another SSO attempt.
test('waits for visibility before starting SSO', async () => {
  const visibility = jest.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
  try {
    render(<Providers><AutomaticRenewal deadline={Date.now()} /></Providers>);
    expect(followRenewal).not.toHaveBeenCalled();
    visibility.mockReturnValue('visible');
    await act(async () => { document.dispatchEvent(new Event('visibilitychange')); });
    expect(followRenewal).toHaveBeenCalledTimes(1);
  } finally { visibility.mockRestore(); localStorage.clear(); }
});

// When a suspended tab wakes, its first 401 can arrive before the expiry timer.
test('a resumed SSO tab selects the silent entry point once, while local expiry stays local', () => {
  const { expiredLoginURL } = jest.requireActual('../../lib/login-navigation');
  expect(expiredLoginURL('external:2020-01-01T00:00:00Z', '/account/')).toBe('/auth/external?resume=1&return=%2Faccount%2F');
  expect(expiredLoginURL('2020-01-01T00:00:00Z', '/account/')).toBeUndefined();
  expect(expiredLoginURL('external:2099-01-01T00:00:00Z', '/account/')).toBeUndefined();
});
