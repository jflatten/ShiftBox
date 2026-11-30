import { useEffect, useRef, useState } from 'react';
import { Button, Chip, Group, Modal, Stack, Stepper, Text, Title } from '@mantine/core';
import { APIProblemView } from '../../components/api-problem';
import { APIProblemError, readProblem } from '../../lib/api-problem';
import { readAuthorizationLink } from '../../lib/authorization-link';
import { useAuthorizationExpired } from '../../lib/use-authorization-expired';
import { gitProviders, type GitProvider, useGitAuthorization } from './use-git-authorization';

export function GitConnection({ userID, csrfToken, description, provider = 'GitHub' }: {
  userID: string; csrfToken: string; description?: string; provider?: GitProvider;
}) {
  const status = useGitAuthorization(userID, provider);
  const { endpoint, origin, path } = gitProviders[provider];
  const stateLabels = {
    connected: `${provider} is connected.`,
    refreshing: `Refreshing ${provider} authorization…`,
    reconnect_required: `Reconnect your ${provider} account to restore workspace Git access.`,
    revoked: `${provider} is disconnected.`,
  };
  const [link, setLink] = useState<ReturnType<typeof readAuthorizationLink>>();
  const [pending, setPending] = useState<'POST' | 'DELETE'>();
  const [error, setError] = useState<unknown>();
  const [invalidLink, setInvalidLink] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const next = useRef<HTMLAnchorElement>(null);
  const expired = useAuthorizationExpired(link?.expiresAt ?? NaN);
  const ready = link !== undefined && !expired;
  useEffect(() => { if (ready) next.current?.focus(); }, [ready]);

  async function change(method: 'POST' | 'DELETE') {
    if (pending) return;
    setPending(method);
    setError(undefined);
    setInvalidLink(false);
    setLink(undefined);
    try {
      const response = await fetch(endpoint, { method, headers: { 'X-CSRF-Token': csrfToken }, cache: 'no-store' });
      if (!response.ok) throw await readProblem(response);
      if (method === 'DELETE') {
        setConfirm(false);
        await status.refetch();
      } else {
        const result = readAuthorizationLink(await response.json(), origin, path);
        if (result) setLink(result);
        else setInvalidLink(true);
      }
    } catch (error) {
      setError(error);
    } finally {
      setPending(undefined);
    }
  }

  const state = !status.isError ? status.data?.state : undefined;
  const disabled = status.error instanceof APIProblemError && status.error.problem.code === 'git.unavailable';
  const canConnect = state === 'revoked' || state === 'reconnect_required';
  const canDisconnect = state === 'connected' || state === 'refreshing' || state === 'reconnect_required';
  return (
    <Stack align="flex-start" gap="sm">
      <Title order={2}>{provider}</Title>
      {description ? <Text size="sm" c="dimmed">{description}</Text> : null}
      {status.isPending ? <Text role="status">Checking {provider} authorization…</Text> : null}
      {disabled ? <Chip checked readOnly hidden color="gray" icon={false} variant="light" wrapperProps={{ role: 'status' }}>
        {provider} is unavailable for this installation.
      </Chip> : null}
      {status.isError && !disabled ? <>
        <APIProblemView error={status.error} />
        <Button variant="default" onClick={() => void status.refetch()}>Retry</Button>
      </> : null}
      {state ? <Chip checked readOnly hidden color={state === 'connected' ? 'green' : 'gray'} icon={state === 'connected' ? undefined : false}
        variant="light" wrapperProps={{ role: 'status' }}>{stateLabels[state]}</Chip> : null}
      {canConnect ? (
        <Stepper active={ready ? 1 : 0} size="xs" allowNextStepsSelect={false}>
          <Stepper.Step label="Start connection" allowStepSelect={false} loading={pending === 'POST'} />
          <Stepper.Step label={`Authorize on ${provider}`} allowStepSelect={false} />
        </Stepper>
      ) : null}
      {(invalidLink || expired) ? <Text role="alert">The {provider} authorization link is unavailable. Try again.</Text> : null}
      {!confirm && error !== undefined ? <APIProblemView error={error} /> : null}
      <Group>
        {canConnect && ready ? <Button component="a" href={link.href} ref={next}>Continue to {provider}</Button> : null}
        {canConnect && !ready ? <Button loading={pending === 'POST'} disabled={!!pending} onClick={() => void change('POST')}>
          {state === 'reconnect_required' ? `Reconnect ${provider}` : `Connect ${provider}`}
        </Button> : null}
        {canDisconnect ? <Button variant="default" disabled={!!pending} onClick={() => {
          setError(undefined);
          setConfirm(true);
        }}>Disconnect {provider}</Button> : null}
      </Group>
      {confirm ? (
        <Modal opened title={`Disconnect ${provider}`} closeButtonProps={{ 'aria-label': 'Close disconnect confirmation' }} onClose={() => setConfirm(false)} closeOnClickOutside={!pending}
          closeOnEscape={!pending} withCloseButton={!pending} transitionProps={{ duration: 0 }}>
          <Stack>
            <Text>Workspaces will stop receiving your {provider} credentials until you reconnect. Your checkout and unpushed edits stay in your workspace.</Text>
            {error !== undefined ? <APIProblemView error={error} /> : null}
            <Group justify="flex-end">
              <Button variant="default" disabled={!!pending} onClick={() => setConfirm(false)} data-autofocus>Cancel</Button>
              <Button color="red" loading={pending === 'DELETE'} onClick={() => void change('DELETE')}>Confirm disconnect</Button>
            </Group>
          </Stack>
        </Modal>
      ) : null}
    </Stack>
  );
}
