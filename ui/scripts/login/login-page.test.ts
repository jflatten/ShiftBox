import { waitFor } from '@testing-library/dom';
function showLogin(hash: string) {
  window.history.replaceState(null, '', '/dex/auth/local/login' + hash);
  document.body.innerHTML = '<h1>Log in to ShiftBox</h1><form action="/dex/login?state=test"><input id="login"><input id="password"></form><div id="provider" hidden><a href="/auth/external">Continue with <span id="provider-label"></span></a></div>';
  jest.isolateModules(() => require('./login.js'));
}

afterEach(() => { document.body.replaceChildren(); window.history.replaceState(null, '', '/'); });

// Local proof must explain why SSO is unavailable and preserve the destination on retry.
test.each([['settings', '/settings/?section=external'], ['users', '/users/?review=link']])('returns to %s when verification is cancelled', (target, path) => {
  showLogin('#verify-' + target);
  expect(document.querySelector('h1')).toHaveTextContent('Verify local sign-in');
  expect(document.body).toHaveTextContent(/local administrator/);
  expect(document.querySelector('#login-options')).toHaveAttribute('href', path);
  expect(document.querySelector('#login-options')).toHaveTextContent(/Cancel and return/);
  expect(document.forms[0].action).toContain('?state=test#verify-' + target);
});

// A provider label is untrusted display text, never markup or a destination.
test.each(['', '#helper'])('offers the active provider beside the password form %s', async hash => {
  const original = globalThis.fetch;
  globalThis.fetch = jest.fn().mockResolvedValue({ok:true, json: async () => ({label:'<b>Company</b>'})});
  try {
    showLogin(hash);
    await waitFor(() => expect(document.getElementById('provider')).toBeVisible());
    expect(document.querySelector('a')).toHaveTextContent('Continue with <b>Company</b>');
    expect(document.querySelector('a')).toHaveAttribute('href', '/auth/external' + (hash ? '?return=helper' : ''));
  } finally { globalThis.fetch = original; }
});

// A failed lookup or an inactive draft should leave just the working local form.
test.each([false, true])('keeps local access without provider metadata (ok=%s)', async ok => {
  const original = globalThis.fetch;
  globalThis.fetch = jest.fn().mockResolvedValue({ok, json: async () => ({label:''})});
  try {
    showLogin('');
    await waitFor(() => expect(globalThis.fetch).toHaveBeenCalledWith('/auth/options', {cache: 'no-store'}));
    expect(document.getElementById('provider')).not.toBeVisible();
    expect(document.forms[0]).toBeVisible();
  } finally { globalThis.fetch = original; }
});
