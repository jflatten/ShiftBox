import { useEffect } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { ShellSession } from '../components/app-shell';
import { APIProblemError, ControllerUnavailableError, readControllerJSON } from './api-problem';
import { rememberSession, returnToLoginOnSessionLoss } from './login-navigation';
import { controllerPollInterval, controllerReadOptions } from './query-client';

interface SessionView extends Omit<ShellSession, 'role'> {
  user: { id: string; role: ShellSession['role']; mustChangePassword?: boolean;
    identityProvider?: string; primaryEmail?: string; displayName?: string | null; credentialMode?: 'local' | 'external' };
  authMethod?: 'local' | 'external';
  csrfToken: string;
  expiresAt: string;
  organizationSecretScopeId?: string;
  recoveryReviewId?: string;
}

/** Read the current management session without retaining stale authority after a failed refresh. */
export function useSession() {
  const query = useQuery<SessionView | null>({
    queryKey: ['session'],
    ...controllerReadOptions,
    refetchInterval: query => query.state.error instanceof ControllerUnavailableError ? controllerPollInterval : false,
    queryFn: async ({ signal }) => {
      try {
        const session = await readControllerJSON<SessionView>('/api/v1/session', { signal, cache: 'no-store' });
        rememberSession(session.expiresAt, session.authMethod);
        return session;
      } catch (error) {
        if (error instanceof APIProblemError && error.problem.status === 401) {
          if (error.problem.code !== 'auth.required') returnToLoginOnSessionLoss();
          return null;
        }
        throw error;
      }
    },
  });
  // Renewal rotates the shared cookie. Other tabs need the controller's
  // current CSRF token too. Storage is only a notification, never authority.
  const deadline = Date.parse(query.data?.authMethod === 'external' ? query.data.expiresAt : '');
  const refetch = query.refetch;
  useEffect(() => {
    if (!Number.isFinite(deadline)) return;
    const key = 'shiftbox.externalDeadline';
    const onRenewal = (event: StorageEvent) => {
      if (event.key === key && Number(event.newValue) > deadline) void refetch();
    };
    window.addEventListener('storage', onRenewal);
    try { window.localStorage.setItem(key, String(deadline)); }
    catch { /* Session queries also refresh on focus when storage is blocked. */ }
    return () => window.removeEventListener('storage', onRenewal);
  }, [deadline, refetch]);

  const session = query.data ? {
    ...query.data,
    role: query.data.user.role,
    mode: query.data.mode === 'normal' && query.data.user.mustChangePassword ? 'password_change' : query.data.mode,
  } : undefined;
  return { ...query, session: query.isError ? undefined : session,
    cachedSession: query.error instanceof ControllerUnavailableError ? session : undefined };
}
