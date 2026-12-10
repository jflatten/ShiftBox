'use client';

import { useEffect, useRef, useState } from 'react';
import { clearHelperPairing, managedPairingCallback, resolveHelperPairing, resumeHelperPairing, type PendingPairing } from '../../../lib/helper-pairing';
import { SignInChoices } from '../../../features/session/sign-in';
import { useMutation } from '@tanstack/react-query';
import { Alert, Button, Chip, Group, Paper, Stack, Text, Title } from '@mantine/core';
import { APIProblemView } from '../../../components/api-problem';
import { ShiftBoxShell } from '../../../components/app-shell';
import { readControllerJSON } from '../../../lib/api-problem';
import { useSession } from '../../../lib/use-session';
import type { operations } from '../../../lib/api-types';
import { HelperDownload } from './helper-download';
import { PairedHelpers } from './paired-helpers';

type Approval = operations['approveWorkspaceSSHHelper']['requestBody']['content']['application/json'];
type ApprovalResponse = operations['approveWorkspaceSSHHelper']['responses'][200]['content']['application/json'];

const proofPattern = /^[A-Za-z0-9_-]{43}$/;
class InvalidCallback extends Error {}

function helperCallback(redirectUri: string, fields: Record<string, string>) {
  // Construct the return from fixed destinations; only the legacy listener port varies.
  const managed = redirectUri === managedPairingCallback;
  const callback = new URL(managed ? managedPairingCallback : 'http://127.0.0.1/callback');
  if (!managed) callback.port = new URL(redirectUri).port;
  callback.search = new URLSearchParams(fields).toString();
  return callback.href;
}

function verifyCallback(value: string, request: Approval) {
  if (typeof value !== 'string' || !value.startsWith(request.redirectUri + '?')) throw new InvalidCallback();
  const params = new URL(value).searchParams;
  const code = params.get('code');
  if (value.includes('#') || params.size !== 2 || params.get('state') !== request.state ||
      code === null || !proofPattern.test(code)) throw new InvalidCallback();
  return helperCallback(request.redirectUri, { code, state: request.state });
}

function openCallback(url: string) {
  window.location.assign(url);
}

export function LocalHelper({ query, onReturn = openCallback }: { query: string; onReturn?: (url: string) => void }) {
  const session = useSession();
  const current = session.session;
  const eligible = current?.mode === 'normal' && current.installationState === 'active' &&
    current.permissions.includes('workspace.list');
  const pairing = query !== '';
  const [pending, setPending] = useState<PendingPairing | null>();
  const [canceled, setCanceled] = useState(false);
  const submitting = useRef(false);
  useEffect(() => {
    if (!pairing) return;
    const captured = resolveHelperPairing(query);
    setPending(captured);
    if (!captured) return;
    if (query !== 'resume=1') {
      window.history.replaceState(window.history.state, '', '/account/helper/?resume=1');
    }
    const timer = window.setTimeout(() => {
      if (!resumeHelperPairing()) setPending(null);
    }, Math.max(0, captured.deadline - Date.now()));
    return () => window.clearTimeout(timer);
  }, [pairing, query]);

  function currentRequest() {
    const stored = resumeHelperPairing();
    if (pending && stored && pending.version === stored.version && pending.deadline === stored.deadline &&
        pending.request.state === stored.request.state && pending.request.challenge === stored.request.challenge &&
        pending.request.redirectUri === stored.request.redirectUri && pending.request.deviceName === stored.request.deviceName) return stored;
    setPending(null);
    return null;
  }
  const approval = useMutation({
    mutationFn: async ({ input, csrfToken }: { input: Approval; csrfToken: string }) => {
      const response = await readControllerJSON<ApprovalResponse>('/api/v1/ssh/helper/approve', {
        method: 'POST',
        cache: 'no-store',
        redirect: 'error',
        headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrfToken },
        body: JSON.stringify(input),
      });
      return verifyCallback(response.callbackUrl, input);
    },
    onSuccess: url => {
      if (!currentRequest()) return;
      clearHelperPairing();
      onReturn(url);
    },
    onError: () => { submitting.current = false; },
  });
  function cancel() {
    if (submitting.current) return;
    const stored = currentRequest();
    if (!stored) return;
    submitting.current = true;
    clearHelperPairing();
    setCanceled(true);
    if (stored.version !== 1) {
      onReturn(helperCallback(stored.request.redirectUri, { state: stored.request.state, error: 'access_denied' }));
    }
  }

  return (
    <ShiftBoxShell session={current} alerts={[]} error={session.error ?? undefined}>
      <Stack gap="lg" maw={760}>
        <Title order={1}>{pairing ? 'Pair Local Helper' : 'Install Local Helper'}</Title>
        {canceled ? <Text role="status">Pairing canceled</Text> : approval.isSuccess && pending ? <Stack role="status">
          <Chip checked readOnly icon={false} size="sm">Approval sent</Chip>
          <Text>Your helper will finish pairing on this computer.</Text>
        </Stack> : pairing && pending === undefined ? <Text role="status">Checking pairing request…</Text>
          : pairing && !pending ? <PairingError /> : <>
          {session.isPending ? <Text role="status">Checking your session…</Text> : null}
          {session.isError ? <Group><Button variant="default" onClick={() => void session.refetch()}>Retry session check</Button></Group> : null}
          {session.data === null ? <Paper withBorder radius="md" p="lg">
            <Stack>
              <Text>{pairing ? 'Sign in to review this pairing request.' : 'Sign in to download ShiftBox Local Helper.'}</Text>
              <SignInChoices helperPairing={pairing} />
            </Stack>
          </Paper> : null}
          {current && !eligible ? <Alert color="blue" title="Workspace access is required">
            <Button component="a" href="/account/" variant="default" mt="sm">Open personal settings</Button>
          </Alert> : null}
          {eligible && current && !pairing ? <>
            <HelperDownload />
            <PairedHelpers key={current.user.id} userId={current.user.id} csrfToken={current.csrfToken} />
          </> : null}

          {eligible && current && pending ? <Paper component="section" aria-label="Pairing details" withBorder radius="md" p="lg">
            <Stack gap="md">
              <Stack gap={4}>
                <Title order={2} size="h3">Controller</Title>
                <Text style={{ overflowWrap: 'anywhere' }}>{window.location.origin}</Text>
              </Stack>
              <Stack gap={4}>
                <Title order={2} size="h3">Account</Title>
                {current.user.displayName ? <Text>{current.user.displayName}</Text> : null}
                <Text style={{ overflowWrap: 'anywhere' }}>{current.user.primaryEmail ?? (current.user.displayName ? null : 'Your signed-in account')}</Text>
              </Stack>
              {pending.version === 4 && <Stack gap={4}>
                <Title order={2} size="h3">Mac</Title>
                <Text style={{ overflowWrap: 'anywhere' }}>{pending.request.deviceName}</Text>
                <Text size="sm">This Mac will stay paired after you sign out of your browser. You can revoke its access from Paired Helpers in your account menu.</Text>
              </Stack>}
              <Text size="sm">Approve only if you opened ShiftBox Local Helper on this computer. The app will be able to discover and connect to workspaces available to this account.</Text>
              {approval.error instanceof InvalidCallback ? <PairingError /> : approval.error ? <APIProblemView error={approval.error} /> : null}
              <Group>
                <Button loading={approval.isPending} disabled={approval.error instanceof InvalidCallback} onClick={() => {
                  if (submitting.current) return;
                  const stored = currentRequest();
                  if (!stored) return;
                  submitting.current = true;
                  approval.mutate({ input: stored.request, csrfToken: current.csrfToken });
                }}>Pair helper</Button>
                <Button variant="default" disabled={approval.isPending} onClick={cancel}>Cancel</Button>
              </Group>
            </Stack>
          </Paper> : null}
        </>}
      </Stack>
    </ShiftBoxShell>
  );
}

function PairingError() {
  return <Alert color="red" title="Pairing request is invalid">Reopen ShiftBox Local Helper on this computer to restart pairing.</Alert>;
}
