import { useEffect, useState } from 'react';
import { Button, Chip, Group, Paper, Stack, Text, Title } from '@mantine/core';
import { useQuery } from '@tanstack/react-query';
import { APIProblemView } from '../../components/api-problem';
import { APIProblemError, fallbackProblem, readProblem } from '../../lib/api-problem';
import type { operations } from '../../lib/api-types';

type Policy = operations['getLocalMFAPolicy']['responses'][200]['content']['application/json'];
type Change = { changeId: string; version: number; mode: Policy['mode'] };
const endpoint = '/api/v1/admin/settings/local-mfa';
const login = '/auth/login?return=local-mfa';

function readChange(key: string): Change | undefined {
  const raw = window.sessionStorage.getItem(key);
  if (!raw) return;
  try {
    const change = JSON.parse(raw);
    if (typeof change?.changeId === 'string' && change.changeId && Number.isSafeInteger(change.version) &&
        change.version > 0 && (change.mode === 'required' || change.mode === 'off')) return change;
  } catch {
    // An interrupted or older tab may have an unreadable handle.
  }
}

function clearReturn(key: string) {
  window.sessionStorage.removeItem(key);
  const url = new URL(window.location.href);
  url.searchParams.delete('verified');
  window.history.replaceState(window.history.state, '', url);
}

export function LocalMFA({ userId, csrfToken }: { userId: string; csrfToken: string }) {
  const key = 'shiftbox:local-mfa:' + userId;
  const [change, setChange] = useState<Change>();
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState('');
  const [error, setError] = useState<unknown>();
  const policy = useQuery<Policy>({
    queryKey: ['local-mfa', userId],
    queryFn: async ({ signal }) => {
      const response = await fetch(endpoint, { signal, cache: 'no-store' });
      if (response.status === 401) {
        window.location.assign(login);
        throw new APIProblemError(fallbackProblem(401));
      }
      if (!response.ok) throw await readProblem(response);
      return response.json();
    },
  });
  useEffect(() => {
    const verified = new URLSearchParams(window.location.search).get('verified') === '1';
    const stored = readChange(key);
    if (verified && stored) setChange(stored);
    else if (verified || window.sessionStorage.getItem(key)) {
      clearReturn(key);
      setMessage('Verification did not finish. Start again to change the policy.');
    }
  }, [key]);

  const current = policy.data;
  const pending = current?.canChange && change?.version === current.version && change.mode !== current.mode ? change : undefined;
  const target = current?.mode === 'required' ? 'off' : 'required';
  async function submit() {
    if (!current?.canChange || busy || policy.isError) return;
    setBusy(true);
    setError(undefined);
    setMessage('');
    try {
      const response = await fetch(endpoint + (pending ? '/confirm' : '/begin'), {
        method: 'POST', cache: 'no-store',
        headers: { 'Content-Type': 'application/json', 'If-Match': '"' + current.version + '"', 'X-CSRF-Token': csrfToken },
        body: JSON.stringify(pending ? { changeId: pending.changeId } : { mode: target }),
      });
      if (response.status === 401) {
        clearReturn(key);
        window.location.assign(login);
        return;
      }
      if (!response.ok) throw await readProblem(response);
      if (pending) {
        const result: operations['confirmLocalMFAChange']['responses'][200]['content']['application/json'] = await response.json();
        clearReturn(key);
        setChange(undefined);
        if (result.signInRequired) {
          window.location.assign(login);
          return;
        }
        await policy.refetch({ throwOnError: true });
        setMessage('Local sign-in policy saved.');
      } else {
        const result: operations['beginLocalMFAChange']['responses'][200]['content']['application/json'] = await response.json();
        const url = new URL(result.authorizationUrl, window.location.origin);
        if (url.origin !== window.location.origin || url.username || url.password ||
            !['/dex/auth', '/dex/auth/local'].includes(url.pathname) || !result.changeId) throw new Error('Invalid verification destination');
        window.sessionStorage.setItem(key, JSON.stringify({ changeId: result.changeId, mode: target, version: current.version }));
        window.location.assign(url.href);
      }
    } catch (failure) {
      // A lost response can follow a committed activation. Read the saved
      // version before allowing the administrator to start another attempt.
      clearReturn(key);
      setChange(undefined);
      const refreshed = await policy.refetch();
      if (pending && refreshed.data?.mode === pending.mode && refreshed.data.version > pending.version && !refreshed.isError) {
        setMessage('Local sign-in policy saved.');
      } else setError(failure);
    } finally {
      setBusy(false);
    }
  }

  return <Paper component="section" aria-labelledby="local-mfa-heading" withBorder radius="md" p="lg">
    <Stack gap="md">
      <Title order={2} size="h3" id="local-mfa-heading">Authenticator app</Title>
      {policy.isPending ? <Text role="status">Loading local sign-in policy…</Text> : null}
      {policy.isError ? <>
        <APIProblemView error={policy.error} />
        <Group><Button variant="default" onClick={() => void policy.refetch()}>Reload policy</Button></Group>
      </> : current ? <>
        <Group gap="xs">
          <Text size="sm">Local MFA</Text>
          <Chip checked readOnly hidden icon={false} color={current.mode === 'required' ? 'green' : 'gray'} variant="light"
            styles={{ label: { cursor: 'default' } }} wrapperProps={{ role: 'status' }}>
            {current.mode === 'required' ? 'Required' : 'Off'}
          </Chip>
        </Group>
        <Text size="sm">{current.mode === 'required'
          ? 'All local accounts sign in with a password and a code from their authenticator app.'
          : 'Local accounts can sign in with their password.'} External accounts use their identity provider’s sign-in policy.</Text>
        {current.canChange ? <>
          {pending ? <>
            <Title order={3} size="h4">{target === 'off' ? 'Turn off MFA' : 'Require MFA'} for local accounts?</Title>
            <Text size="sm">{target === 'off'
              ? 'Local users will be able to sign in with just their password. Their enrolled authenticators will be kept if you require MFA again.'
              : 'Local users who signed in with just a password will be signed out and disconnected from their workspaces. Their workspaces will keep running.'}</Text>
          </> : <Text size="sm" c="dimmed">You’ll verify your identity with your authenticator app before confirming this change.</Text>}
          {change && !pending ? <Text role="status">The policy changed during verification. Start again with the current policy.</Text> : null}
          <Group>
            {pending ? <Button variant="default" disabled={busy} onClick={() => {
              clearReturn(key);
              setChange(undefined);
              setMessage('Policy change canceled. You can start again at any time.');
            }}>Cancel</Button> : null}
            <Button loading={busy} onClick={() => void submit()}>{target === 'off' ? 'Turn off MFA' : 'Require MFA'}</Button>
          </Group>
        </> : <Text size="sm">{current.reason || 'Sign in with a local administrator account to change this setting.'}</Text>}
      </> : null}
      {error !== undefined ? <APIProblemView error={error} /> : null}
      {message ? <Text role="status" size="sm">{message}</Text> : null}
    </Stack>
  </Paper>;
}
