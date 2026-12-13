import { useEffect } from 'react';
import { Text } from '@mantine/core';
import { followRenewal, openLogin } from '../../lib/login-navigation';

const attemptKey = 'shiftbox.externalRenewal';

// A hidden tab must not overwrite another tab's browser-bound Dex attempt.
export function AutomaticRenewal({ deadline }: { deadline: number }) {
  useEffect(() => {
    let disposed = false;
    let timer: number | undefined;
    function start() {
      if (disposed || document.visibilityState !== 'visible') return;
      window.clearTimeout(timer);
      try {
        const [previous, started] = (localStorage.getItem(attemptKey) ?? '').split(':').map(Number);
        if (previous === deadline || Date.now() - started < 30000) {
          // The session query refreshes on successful sign-in in another tab.
          timer = window.setTimeout(() => openLogin('session-expired'), 30000);
          return;
        }
        localStorage.setItem(attemptKey, deadline + ':' + Date.now());
      } catch {
        openLogin('session-expired');
        return;
      }
      followRenewal('/auth/external?resume=1&return=' + encodeURIComponent(location.pathname));
    }
    function check() {
      if (navigator.locks) void navigator.locks.request(attemptKey, start);
      else start();
    }
    void Promise.resolve().then(check);
    document.addEventListener('visibilitychange', check);
    return () => {
      disposed = true;
      window.clearTimeout(timer);
      document.removeEventListener('visibilitychange', check);
    };
  }, [deadline]);
  return <Text role="status">Signing in…</Text>;
}
