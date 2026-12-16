'use client';

import { accountLabel, identityProviderLabel } from '../../lib/identity-label';
import { useEffect, useRef, useState } from 'react';
import { Alert, Button, Checkbox, Chip, Stack, Text, Title } from '@mantine/core';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { APIProblemView } from '../../components/api-problem';
import { WorkflowStepper, type WorkflowOperation } from '../../components/workflow-stepper';
import { readProblem } from '../../lib/api-problem';
import { SignInChoices } from '../session/sign-in';

interface Review {
  id: string;
  version: number;
  state: 'identity_review' | 'provider_reconcile' | 'blocked' | 'authorization_review' | 'ready' | 'activated';
  sections: {
    security?: {
      token: string; destination: string; enabled: boolean; pendingCount: number; credentialReady: boolean;
      conflicts: { workspaceName: string; guestRevision: number; restoredRevision: number }[];
    };
    identities?: { id: string; primaryEmail?: string; displayName?: string | null; identityProvider?: string; role: string; membershipState: string; credentialMode: string }[];
    workspaces?: { workspaceId: string; match: string; power?: string }[];
  };
}

const steps = [
  { key: 'identity_review', label: 'Review identities' },
  { key: 'provider_reconcile', label: 'Reconcile provider inventory' },
  { key: 'authorization_review', label: 'Review authorization and retention' },
  { key: 'ready', label: 'Activate the installation' },
];
const matchLabels: Record<string, string> = { matched: 'Matched', missing: 'Missing', ownership_conflict: 'Ownership conflict', unverified: 'Unverified' };

export function RecoveryReview({ csrfToken, reviewId }: { csrfToken: string; reviewId: string }) {
  const endpoint = `/api/v1/recovery/${encodeURIComponent(reviewId)}`;
  const client = useQueryClient();
  const queryKey = ['recovery-review', reviewId];
  const query = useQuery<Review>({
    queryKey, gcTime: 0, retry: false,
    queryFn: async ({ signal }) => {
      const response = await fetch(endpoint, { signal, cache: 'no-store' });
      if (!response.ok) throw await readProblem(response);
      return response.json();
    },
  });
  const [checked, setChecked] = useState<string[]>([]);
  const [approvedToken, setApprovedToken] = useState('');
  const [retention, setRetention] = useState(false);
  const [busy, setBusy] = useState(false);
  const [activated, setActivated] = useState<WorkflowOperation>();
  const [error, setError] = useState<unknown>();
  const review = query.isError ? undefined : query.data;
  const reviewHeading = useRef<HTMLHeadingElement>(null);
  const focusAfterDecision = useRef(false);

  // A submitted action can disappear when the next stage renders.
  useEffect(() => {
    if (focusAfterDecision.current && reviewHeading.current) {
      focusAfterDecision.current = false;
      reviewHeading.current.focus();
    }
  }, [review?.version, activated]);

  async function decide(section: string, decisions: object) {
    if (!review || busy) return;
    setBusy(true);
    setError(undefined);
    try {
      const response = await fetch(endpoint, {
        method: 'PATCH', cache: 'no-store',
        headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrfToken, 'If-Match': `"${review.version}"` },
        body: JSON.stringify({ section, decisions }),
      });
      if (!response.ok) {
        const problem = await readProblem(response);
        if ([401, 403, 409, 412].includes(response.status)) await query.refetch();
        throw problem;
      }
      const updated: Review = await response.json();
      focusAfterDecision.current = updated.version !== review.version;
      client.setQueryData(queryKey, updated);
      setRetention(false);
      setApprovedToken('');
    } catch (error) {
      setError(error);
    } finally {
      setBusy(false);
    }
  }

  async function activate() {
    if (review?.state !== 'ready' || busy) return;
    setBusy(true);
    setError(undefined);
    try {
      const response = await fetch(`${endpoint}/activate`, { method: 'POST', cache: 'no-store',
        headers: { 'X-CSRF-Token': csrfToken, 'Idempotency-Key': crypto.randomUUID() } });
      if (!response.ok) {
        const problem = await readProblem(response);
        if ([401, 403, 409].includes(response.status)) await query.refetch();
        throw problem;
      }
      const result: WorkflowOperation = await response.json();
      focusAfterDecision.current = true;
      setActivated(result);
    } catch (error) {
      setError(error);
    } finally {
      setBusy(false);
    }
  }

  if (activated) return <Stack>
    <Title order={2} tabIndex={-1} ref={reviewHeading}>Recovery complete</Title>
    <WorkflowStepper operation={activated} />
    <Text>Sign in again to continue.</Text>
    <SignInChoices />
  </Stack>;
  if (!review) return query.isError
    ? <Stack align="flex-start"><APIProblemView error={query.error} /><Button variant="default" onClick={() => void query.refetch()}>Retry review</Button></Stack>
    : <Text role="status">Loading recovery review…</Text>;

  const security = review.sections.security;
  const identities = review.sections.identities ?? [];
  const workspaces = review.sections.workspaces ?? [];
  const blocked = review.state === 'blocked';
  const state = blocked ? 'provider_reconcile' : review.state;
  const active = steps.findIndex(step => step.key === state);
  const operation: WorkflowOperation = {
    id: review.id, currentStep: state,
    status: state === 'activated' ? 'succeeded' : blocked ? 'failed' : 'waiting',
    steps: steps.map((step, index) => ({
      ...step, index,
      status: state === 'activated' || index < active ? 'succeeded' : index === active
        ? blocked ? 'failed' : 'active' : 'pending',
    })),
  };
  return <Stack align="flex-start">
    <Title order={2} tabIndex={-1} ref={reviewHeading}>Recovery review</Title>
    <Text>Workspace entry and destructive operations stay paused until activation. Restored sessions and grants must be issued again.</Text>
    <WorkflowStepper operation={operation} />
    {error !== undefined ? <APIProblemView error={error} /> : null}
    {state === 'identity_review' ? <Stack gap="sm">
      {identities.map(person => <Checkbox key={person.id} label={person.primaryEmail || accountLabel(person)}
        description={`${person.role} · ${person.membershipState} · ${person.identityProvider ? identityProviderLabel(person.identityProvider) : person.credentialMode}`}
        checked={checked.includes(person.id)} disabled={busy}
        onChange={event => {
          const selected = event.currentTarget.checked;
          setChecked(values => selected ? [...values, person.id] : values.filter(id => id !== person.id));
        }} />)}
      <Button disabled={identities.length === 0 || !identities.every(person => checked.includes(person.id))} loading={busy}
        onClick={() => void decide('identities', { userIds: identities.map(person => person.id) })}>Confirm identities</Button>
    </Stack> : null}
    {state === 'provider_reconcile' || state === 'authorization_review' || state === 'ready' ? <Stack gap="xs">
      {blocked ? <Alert color="red" title="Provider inventory needs attention">Resolve the listed workspace conditions on the controller host, then check the inventory again.</Alert> : null}
      {workspaces.map(workspace => <Text key={workspace.workspaceId} size="sm">
        {workspace.workspaceId} · {matchLabels[workspace.match] ?? 'Unverified'}{workspace.power ? ` · ${workspace.power}` : ''}
      </Text>)}
      {state === 'provider_reconcile' || state === 'ready' ? <Button variant={state === 'ready' ? 'default' : 'filled'}
        loading={busy} onClick={() => void decide('provider', {})}>Check provider inventory</Button> : null}
    </Stack> : null}
    {security && <Stack gap="xs">
      <Title order={3}>Restored workspace security</Title>
      <Text>Destination · {security.destination || 'No collector configured'}</Text>
      <Text>{security.pendingCount} pending exports. Replayed records keep their original IDs.</Text>
      <Chip checked readOnly color={security.credentialReady ? 'green' : 'orange'}>
        {security.credentialReady ? 'Credential ready' : 'Credential replacement required'}
      </Chip>
      <Text size="sm">{!security.credentialReady
        ? 'Delivery stays on hold. Replace the credential in Security settings after activation.'
        : security.enabled ? 'Activation resumes delivery. Confirm the destination and verify credential validity with the collector operator.'
          : 'Delivery remains disabled.'}</Text>
      <Text>Policy reconciliation</Text>
      <Text size="sm">These revisions come from the backup. Guests keep newer policies when they reconnect. Check rollout in Security after activation.</Text>
      {security.conflicts.map((item, index) => <Text key={index}>
        {item.workspaceName} · Last recorded guest revision {item.guestRevision || 'unknown'} · Restored revision {item.restoredRevision}
      </Text>)}
      {state === 'authorization_review' && <Checkbox
        label="I reviewed security delivery and guest revisions and approve reconciliation on activation."
        checked={!!approvedToken && approvedToken === security.token} disabled={busy}
        onChange={event => setApprovedToken(event.currentTarget.checked ? security.token : '')} />}
    </Stack>}
    {state === 'authorization_review' ? <Stack gap="sm">
      <Checkbox label="I reviewed authorization and retention settings and approve resuming the configured retention policy."
        checked={retention} disabled={busy} onChange={event => setRetention(event.currentTarget.checked)} />
      <Button disabled={!retention || !!security && (!approvedToken || approvedToken !== security.token)} loading={busy} onClick={() => void decide('authorization_retention', {
        acceptRetention: true, ...(security && { acceptSecurity: true, securityToken: approvedToken }),
      })}>
        Confirm authorization and retention
      </Button>
    </Stack> : null}
    {state === 'ready' ? <Button loading={busy} onClick={() => void activate()}>Activate installation</Button> : null}
  </Stack>;
}
