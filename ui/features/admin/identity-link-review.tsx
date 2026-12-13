import { useEffect, useRef, useState } from 'react';
import { Button, Group, Modal, NativeSelect, Stack, Text } from '@mantine/core';
import { APIProblemView } from '../../components/api-problem';
import { APIProblemError, readProblem } from '../../lib/api-problem';
import { brokerAuthorizationURL } from '../../lib/authorization-link';
import { accountLabel, identityProviderLabel } from '../../lib/identity-label';
import { linkIdentity, type Person } from './use-people';

export type LinkReturn = {
  pendingId: string;
  pendingVersion: number;
  targetId: string;
  targetVersion: number;
  changeId?: string;
  verified: boolean;
};
export const linkKey = (userId: string) => 'shiftbox:identity-link:' + userId;

// Restore the user's explicit choices only after reading the current directory.
// The server checks the one-use proof again at submission.
export function readLinkReturn(userId: string): LinkReturn | undefined {
  const url = new URL(window.location.href);
  const key = linkKey(userId);
  const raw = window.sessionStorage.getItem(key);
  window.sessionStorage.removeItem(key);
  if (url.searchParams.get('review') !== 'link') return;
  const verified = url.searchParams.get('verified') === '1';
  url.searchParams.delete('verified');
  url.searchParams.delete('review');
  window.history.replaceState(window.history.state, '', url);
  if (!raw) return;
  try {
    const value = JSON.parse(raw);
    if (
      typeof value?.pendingId === 'string' &&
      Number.isInteger(value.pendingVersion) &&
      typeof value.targetId === 'string' &&
      Number.isInteger(value.targetVersion) &&
      typeof value.changeId === 'string' &&
      value.changeId
    )
      return { ...value, verified };
  } catch {
    /* An old or interrupted tab can start a new review from People. */
  }
}

const roleName = (p: Person) => (p.role === 'administrator' ? 'Administrator' : 'Member');
function optionLabel(p: Person) {
  const email = p.primaryEmail && p.primaryEmail !== accountLabel(p) ? ' (' + p.primaryEmail + ')' : '';
  const provider = p.credentialMode === 'local' ? 'Local account' : identityProviderLabel(p.identityProvider);
  return [accountLabel(p) + email, roleName(p), provider].join(' · ');
}

export function IdentityLinkReview({
  incoming,
  people,
  csrfToken,
  userId,
  local,
  returned,
  onClose,
  onLinked,
  refresh,
}: {
  incoming: Person;
  people: Person[];
  csrfToken: string;
  userId: string;
  local: boolean;
  returned?: LinkReturn;
  onClose: () => void;
  onLinked: (name: string) => void;
  refresh: () => Promise<unknown>;
}) {
  const matches =
    returned &&
    incoming.id === returned.pendingId &&
    incoming.version === returned.pendingVersion &&
    people.some(
      (p) => p.id === returned.targetId && p.version === returned.targetVersion && p.membershipState === 'active',
    );
  const [targetId, setTargetId] = useState(matches ? returned.targetId : '');
  const [targetVersion, setTargetVersion] = useState(matches ? returned.targetVersion : 0);
  const [proof, setProof] = useState(matches && returned.verified ? returned.changeId : undefined);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const candidates = people.filter((p) => p.id !== incoming.id && p.membershipState === 'active');
  const target = candidates.find((p) => p.id === targetId);
  const needsProof = target?.role === 'administrator';
  const changedTarget = !!targetId && target?.version !== targetVersion;
  const stale = changedTarget || (error instanceof APIProblemError && [409, 412].includes(error.problem.status));
  const providerLabel = identityProviderLabel(incoming.identityProvider);
  const returnOutcome = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    if (returned) returnOutcome.current?.focus();
  }, [returned]);
  const canConfirm = !!target && (!needsProof || (local && !!proof)) && !busy && !stale;
  async function verify() {
    if (!target || !local || !needsProof || busy) return;
    setBusy(true);
    setError(undefined);
    try {
      const details = {
        pendingId: incoming.id,
        pendingVersion: incoming.version,
        targetId: target.id,
        targetVersion: target.version,
      };
      const response = await fetch('/api/v1/admin/identity/external/verify', {
        method: 'POST',
        cache: 'no-store',
        headers: {
          'Content-Type': 'application/json',
          'X-CSRF-Token': csrfToken,
        },
        body: JSON.stringify({ operation: 'link', ...details }),
      });
      if (!response.ok) throw await readProblem(response);
      const authorization = await response.json();
      const url = brokerAuthorizationURL(authorization.authorizationUrl);
      if (typeof authorization.changeId !== 'string' || !authorization.changeId)
        throw new Error('Invalid verification reference');
      window.sessionStorage.setItem(linkKey(userId), JSON.stringify({ ...details, changeId: authorization.changeId }));
      window.location.assign(url + '#verify-users');
    } catch (failure) {
      setError(failure);
    } finally {
      setBusy(false);
    }
  }
  async function confirm() {
    if (!canConfirm || !target) return;
    setBusy(true);
    setError(undefined);
    try {
      await linkIdentity(incoming, target, csrfToken, needsProof ? proof : undefined);
      await refresh();
      onLinked(accountLabel(target));
    } catch (failure) {
      setError(failure);
      setProof(undefined);
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      opened
      title="Link external identity"
      onClose={busy ? () => {} : onClose}
      returnFocus={false}
      closeOnClickOutside={false}
      closeOnEscape={!busy}
      withCloseButton={!busy}
      transitionProps={{ duration: 0 }}
    >
      <Stack>
        <Text fw={600}>{accountLabel(incoming)}</Text>
        <Text size="sm">
          {providerLabel}
          {incoming.primaryEmail && incoming.primaryEmail !== accountLabel(incoming)
            ? ' · ' + incoming.primaryEmail
            : ''}
        </Text>
        <NativeSelect
          label="Existing account"
          value={targetId}
          disabled={busy || stale}
          data={[
            { value: '', label: 'Choose an account' },
            ...candidates.map((p) => ({ value: p.id, label: optionLabel(p) })),
          ]}
          onChange={(e) => {
            const id = e.currentTarget.value;
            setTargetId(id);
            setTargetVersion(candidates.find((p) => p.id === id)?.version ?? 0);
            setProof(undefined);
          }}
        />
        {target ? (
          <>
            <Text size="sm">Target role</Text>
            <Text fw={600}>{roleName(target)}</Text>
            <Text size="sm">
              Signing in with this identity will grant access to {accountLabel(target)}’s existing permissions and
              workspaces.
            </Text>
          </>
        ) : null}
        {changedTarget || (returned && !matches) ? (
          <Text ref={returnOutcome} tabIndex={-1} data-autofocus role="alert">
            The request or account changed. Review the current account before linking.
          </Text>
        ) : null}
        {returned && matches ? (
          <Text ref={returnOutcome} tabIndex={-1} data-autofocus role={returned.verified ? 'status' : 'alert'}>
            {returned.verified
              ? 'Local sign-in verified. Review the account before confirming.'
              : 'Verification did not finish. The request is still pending.'}
          </Text>
        ) : null}
        {needsProof && !local ? (
          <Text role="status">Sign in locally as an administrator to approve this link.</Text>
        ) : null}
        {error ? <APIProblemView error={error} /> : null}
        <Group justify="flex-end">
          <Button variant="default" data-autofocus={returned ? undefined : true} disabled={busy} onClick={onClose}>
            Cancel
          </Button>
          {stale ? (
            <Button
              onClick={async () => {
                await refresh();
                onClose();
              }}
            >
              Refresh request
            </Button>
          ) : needsProof && !proof ? (
            <Button disabled={!local || busy} onClick={() => void verify()}>
              Verify local sign-in
            </Button>
          ) : (
            <Button disabled={!canConfirm} onClick={() => void confirm()}>
              Confirm link
            </Button>
          )}
        </Group>
      </Stack>
    </Modal>
  );
}
