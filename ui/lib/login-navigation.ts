import { resolveHelperPairing, resumeHelperPairing } from './helper-pairing';

const sessionKey = 'shiftbox:session-deadline';
let observedDeadline: string | undefined;
let openingLogin = false;

// Remember the sign-in method and deadline so a denial after a full page load can explain
// the loss of a previously authenticated session in this tab.
export function rememberSession(expiresAt: string | undefined, method?: string) {
  observedDeadline = (method === 'external' ? 'external:' : '') + (expiresAt ?? 'unknown');
  try { window.sessionStorage.setItem(sessionKey, observedDeadline); } catch { /* The in-memory deadline still works. */ }
}

export function openLogin(reason?: 'session-expired' | 'session-ended', helper = false) {
  if (openingLogin) return;
  if (reason) {
    const { pathname, search } = window.location;
    if (pathname === '/account/helper/' && search) {
      // A failed session fetch can navigate before the pairing view has mounted.
      // Persist directly from the URL while the browser is still on this page.
      if (!resolveHelperPairing(search)) return;
      helper = true;
    } else if (pathname === '/') {
      helper = !!resumeHelperPairing();
    }
  }
  openingLogin = true;
  observedDeadline = undefined;
  try { window.sessionStorage.removeItem(sessionKey); } catch { /* Navigation still works. */ }
  window.location.replace(loginURL(helper, reason));
}

// The controller records the local destination. The fragment lets the Dex
// page offer the same fixed destination when a user chooses their organization.
export function loginURL(helper: boolean, reason?: 'session-expired' | 'session-ended') {
  const path = helper ? '/auth/login?return=helper' : '/auth/login';
  const fragment = [helper && 'helper', reason].filter(Boolean).join(':');
  return fragment ? path + '#' + fragment : path;
}

// This tab hint only chooses a sign-in flow. The controller requires a signed
// browser hint, an expired session and a fresh proof of the same identity.
export function expiredLoginURL(previous: string, path: string) {
  if (previous.startsWith('external:') && Date.parse(previous.slice(9)) <= Date.now()) {
    return '/auth/external?resume=1&return=' + encodeURIComponent(path);
  }
}

export function returnToLoginOnSessionLoss() {
  let previous = observedDeadline;
  try { previous ??= window.sessionStorage.getItem(sessionKey) ?? undefined; } catch { /* Use the in-memory deadline. */ }
  if (!previous) return false;
  const resume = expiredLoginURL(previous, location.pathname);
  if (resume) {
    followRenewal(resume);
  } else {
    openLogin(Date.parse(previous) <= Date.now() ? 'session-expired' : 'session-ended');
  }
  return true;
}

// Replace the old page so Back cannot replay a completed authorization attempt.
export function followRenewal(href: string) {
  if (openingLogin) return;
  openingLogin = true;
  observedDeadline = undefined;
  try { window.sessionStorage.removeItem(sessionKey); } catch { /* Navigation still works. */ }
  window.location.replace(href);
}

// Keep the settings page in browser history during an administrator handoff.
export function openBroker(href: string) {
  window.location.assign(href);
}
