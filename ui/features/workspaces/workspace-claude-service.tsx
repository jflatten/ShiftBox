import { useCallback, useEffect, useRef, useState } from 'react';
import { Alert, Anchor, Stack, Text } from '@mantine/core';
import { readProblem } from '../../lib/api-problem';

type LaunchState = { phase: 'pending' } |
  { phase: 'failed'; title: string; detail?: string; setup?: boolean };
const setupError = { phase: 'failed', title: 'Set up the ShiftBox Local Helper', setup: true,
  detail: 'Install or update the helper, pair it with your ShiftBox account, then try again.' } as const;

export function useClaudeLaunch(workspaceId: string | undefined, accountId: string) {
  const active = useRef<AbortController | undefined>(undefined);
  const [state, setState] = useState<LaunchState>();
  useEffect(() => {
    setState(undefined);
    return () => {
      active.current?.abort();
      active.current = undefined;
    };
  }, [workspaceId, accountId]);

  async function launch() {
    if (!workspaceId || active.current) return;
    const attempt = new AbortController();
    active.current = attempt;
    setState({ phase: 'pending' });
    const timeout = window.setTimeout(() => {
      if (active.current !== attempt) return;
      active.current = undefined;
      attempt.abort();
      setState({ phase: 'failed', title: 'Workspace launch timed out', detail: 'Try opening the workspace again.' });
    }, 16 * 60_000 + 30_000);
    attempt.signal.addEventListener('abort', () => window.clearTimeout(timeout), { once: true });
    try {
      const options = { method: 'POST', headers: { 'Content-Type': 'application/json' },
        credentials: 'omit', cache: 'no-store', redirect: 'error', targetAddressSpace: 'loopback',
        body: JSON.stringify({ workspace: workspaceId, account: accountId }), signal: attempt.signal } as const;
      const response = await fetch('http://127.0.0.1:48652/v1/claude-launch', options);
      if (attempt.signal.aborted) return;
      if (response.status === 204) {
        setState(undefined);
        return;
      }
      const { problem } = await readProblem(response);
      if (attempt.signal.aborted) return;
      const legacyRoute = [404, 405].includes(response.status) && problem.code === 'request.unavailable';
      setState(legacyRoute ? setupError : { phase: 'failed', title: problem.title, detail: problem.detail,
        setup: ['helper.pairing_required', 'ssh.sign_in_required'].includes(problem.code) });
    } catch {
      if (active.current !== attempt) return;
      setState(setupError);
    } finally {
      window.clearTimeout(timeout);
      if (active.current === attempt) active.current = undefined;
    }
  }

  const cancel = useCallback(() => {
    active.current?.abort();
    active.current = undefined;
    setState(undefined);
  }, []);

  return { state, launch, cancel };
}

export function WorkspaceClaudeFeedback({ name, state }: { name: string; state?: LaunchState }) {
  if (state?.phase !== 'failed') return null;
  return <Alert color="red" title={state.title}>
    <Stack gap={4}>
      <Text size="sm">Could not open {name} in Claude Desktop.</Text>
      {state.detail ? <Text size="sm">{state.detail}</Text> : null}
      {state.setup ? <Anchor href="/account/helper/">Helper setup</Anchor> : null}
    </Stack>
  </Alert>;
}
