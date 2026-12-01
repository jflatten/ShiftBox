import { useEffect, useRef, useState } from 'react';
import { ActionIcon, Alert, Anchor, Image, Loader, Stack, Text, Tooltip } from '@mantine/core';
import { readProblem } from '../../lib/api-problem';

type LaunchState = { phase: 'pending' } |
  { phase: 'failed'; title: string; detail?: string; setup?: boolean };
const setupError = { phase: 'failed', title: 'Set up the ShiftBox Local Helper', setup: true,
  detail: 'Install or update the helper, pair it with your ShiftBox account, then try again.' } as const;
const launchLabel = 'Open in Claude Code';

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
    }, 330_000);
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

  function cancel() {
    active.current?.abort();
    active.current = undefined;
    setState(undefined);
  }

  return { state, launch, cancel };
}

export function WorkspaceClaudeService({ name, handoff }: { name: string; handoff: ReturnType<typeof useClaudeLaunch> }) {
  const { state, launch } = handoff;
  const pending = state?.phase === 'pending';
  return <Stack gap={4} align="flex-start">
    <Tooltip label={launchLabel} disabled={pending} events={{ hover: true, focus: true, touch: false }}>
      <ActionIcon size={48} variant="subtle" disabled={pending} aria-busy={pending || undefined} style={pending ? { background: 'transparent' } : undefined}
        aria-label={pending ? `Opening ${name} in Claude Code` : launchLabel} onClick={() => void launch()}>
        {pending ? <Loader size={28} color="var(--mantine-primary-color-light-color)" aria-hidden /> : <Image src="/services/claude-icon.png" alt="" w={39} h={39} />}
      </ActionIcon>
    </Tooltip>
    {state?.phase === 'failed' ? <Alert color="red" title={state.title}>
      <Stack gap={4}>
        <Text size="sm">Could not open {name} in Claude Desktop.</Text>
        {state.detail ? <Text size="sm">{state.detail}</Text> : null}
        {state.setup ? <Anchor href="/account/helper/">Helper setup</Anchor> : null}
      </Stack>
    </Alert> : null}
  </Stack>;
}
