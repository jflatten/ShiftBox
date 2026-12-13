'use client';

import { useEffect } from 'react';
import { useRouter } from 'next/navigation';
import { Text, Title } from '@mantine/core';
import { ShiftBoxShell } from '../components/app-shell';
import { ActivePasswordForm } from '../features/session/password';
import { openLogin } from '../lib/login-navigation';
import { resumeHelperPairing } from '../lib/helper-pairing';
import { useSession } from '../lib/use-session';

export default function Home() {
  const router = useRouter();
  const session = useSession();
  const current = session.session;
  const passwordRequired = current?.mode === 'password_change' && current.installationState === 'active' &&
    current.permissions.includes('session.change_password');
  const destination = current && !passwordRequired
    ? current.mode === 'recovery_review' ? '/recovery/' : '/templates/'
    : undefined;
  useEffect(() => {
    if (destination) router.replace(destination);
    if (session.data === null) {
      const hash = window.location.hash;
      const reason = hash === '#session-ended' ? 'session-ended' : hash === '#session-expired' ? 'session-expired' : undefined;
      openLogin(reason, !!resumeHelperPairing());
    }
  }, [destination, router, session.data]);

  return (
    <ShiftBoxShell session={current} alerts={[]} error={session.isError ? session.error : undefined}>
      {passwordRequired
        ? <><Title order={1}>Change your password</Title><ActivePasswordForm key={current.user.id} csrfToken={current.csrfToken} /></>
        : session.data === null
        ? <Text role="status">Opening sign-in…</Text>
        : session.isPending ? <Text role="status">Checking your session…</Text> : null}
    </ShiftBoxShell>
  );
}
