import { useState } from 'react';
import { Alert, Button, Group, Modal, NativeSelect, Paper, Stack, Text, Textarea, Title } from '@mantine/core';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import type { components } from '../../lib/api-types';
import { readProblem } from '../../lib/api-problem';
import { State, label } from './agent-timeline';
import { base, type Finding } from './queries';

type Entry = components['schemas']['SecurityReviewEntry'];
const reasons = ['confirmed_security_incident', 'false_positive', 'expected_development_activity', 'accepted_risk', 'remediated'];
const pending = (entry: Entry) => entry.type === 'response' &&
  ['pending', 'running', 'waiting', 'pending_reconciliation'].includes(entry.operationStatus ?? '');

function ReviewHistory({ history }: { history: Entry[] }) {
  return <Stack gap="xs">
    <Title order={3} size="lg">Review history</Title>
    {!history.length && <Text c="dimmed">No review activity yet.</Text>}
    {history.map((entry, index) => <Paper key={index} p="sm" withBorder>
      <Text size="sm" c="dimmed">{entry.actor} · {new Date(entry.at).toLocaleString()}</Text>
      {entry.type === 'assignment' && <Text>{entry.oldAssignee ? 'Reassigned from ' + entry.oldAssignee + ' to ' : 'Assigned to '}{entry.newAssignee}</Text>}
      {entry.type === 'note' && <Text style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{entry.note}</Text>}
      {entry.type === 'state' && <Group gap="xs">
        <State value={entry.oldState} /> → <State value={entry.newState} />
        {entry.reason && <Text>{label(entry.reason)}</Text>}
      </Group>}
      {entry.type === 'response' && <Group gap="xs">Workspace stop
        <State value={pending(entry) ? 'pending_reconciliation' : entry.operationStatus} />
      </Group>}
    </Paper>)}
  </Stack>;
}

type Change = { assigneeId: string } | { note: string } | { state: 'under_review' } | { state: 'resolved'; reason: string };
type Stop = { key: string; version: number };

export function Investigation({ item, user, csrf }: { item: Finding; user: string; csrf: string }) {
  const client = useQueryClient();
  const [reviewer, setReviewer] = useState('');
  const [note, setNote] = useState('');
  const [reason, setReason] = useState('');
  const [reasonError, setReasonError] = useState(false);
  const [stop, setStop] = useState<Stop>();
  const [uncertain, setUncertain] = useState(false);
  const history = item.history ?? [];
  const refresh = () => client.invalidateQueries({ queryKey: ['security', user] });
  const save = useMutation({
    retry: false,
    mutationFn: async (change: Change | Stop) => {
      const headers = new Headers({ 'Content-Type': 'application/json', 'X-CSRF-Token': csrf });
      let path = base + '/findings/' + encodeURIComponent(item.id!) + '/reviews';
      let body;
      if ('key' in change) {
        path = '/api/v1/workspaces/' + encodeURIComponent(item.workspaceId!) + '/actions/stop';
        headers.set('If-Match', '"' + change.version + '"');
        headers.set('Idempotency-Key', change.key);
        body = { findingId: item.id };
      } else {
        body = { revision: item.reviewRevision, ...change };
      }
      const response = await fetch(path, { method: 'POST', headers, body: JSON.stringify(body) });
      if (!response.ok) {
        if ([401, 403].includes(response.status)) void client.invalidateQueries({ queryKey: ['session'] });
        if ('key' in change && response.status >= 500) setUncertain(true);
        throw new Error((await readProblem(response)).problem.title);
      }
      if (!('key' in change)) return await response.json() as Finding;
    },
    onSuccess: (saved, change) => {
      if (saved) {
        // Publish the new review revision immediately, preserving the filtered evidence page.
        client.setQueriesData<Finding>({ queryKey: ['security', user], predicate: query =>
          String(query.queryKey[2]).startsWith(base + '/findings/' + item.id + '?') }, old =>
            old && { ...old, state: saved.state, reviewRevision: saved.reviewRevision,
              assignee: saved.assignee, assigneeId: saved.assigneeId, history: saved.history });
      }
      if ('note' in change) setNote('');
      if ('assigneeId' in change) setReviewer('');
    },
    onError: (error, change) => {
      if ('key' in change && error instanceof TypeError) setUncertain(true);
    },
    onSettled: () => refresh(),
  });
  const busy = save.isPending;
  const waiting = history.some(pending);
  return <Paper p="md" withBorder><Stack>
    <Group justify="space-between">
      <Title order={3} size="lg">Investigation</Title>
      <State value={item.state} />
    </Group>
    <Text>{item.assignee ? 'Assigned to ' + item.assignee : 'Unassigned'}</Text>
    {save.isError && !uncertain && <Alert color="red" role="alert">{save.error.message}</Alert>}
    <Group align="end">
      <NativeSelect label="Reviewer" value={reviewer} onChange={e => setReviewer(e.currentTarget.value)}
        data={[{ value: '', label: 'Select a reviewer' }, ...(item.reviewers ?? []).map(r => ({ value: r.id, label: r.name }))]} />
      <Button variant="default" disabled={busy || !reviewer || reviewer === item.assigneeId} onClick={() => save.mutate({ assigneeId: reviewer })}>Assign reviewer</Button>
      {item.state === 'open' && <Button disabled={busy} variant="default" onClick={() => save.mutate({ state: 'under_review' })}>Start review</Button>}
    </Group>
    <Textarea label="Internal note" description="Only administrators can read this note. Leave out secrets and credentials."
      autosize minRows={2} maxRows={8} value={note} disabled={busy} onChange={e => setNote(e.currentTarget.value)} />
    <Group><Button disabled={busy || !note.trim()} onClick={() => save.mutate({ note })}>Add note</Button></Group>
    {item.state !== 'resolved' && <>
      <Text size="sm">Resolving closes this finding and leaves the workspace running if it is active.</Text>
      <Group align="end">
      <NativeSelect label="Resolution reason" value={reason} error={reasonError && 'Choose a reason before resolving.'}
        data={[{ value: '', label: 'Select a reason' }, ...reasons.map(value => ({ value, label: label(value) }))]}
        onChange={e => { setReason(e.currentTarget.value); setReasonError(false); }} />
      <Button disabled={busy} onClick={() => reason ? save.mutate({ state: 'resolved', reason }) : setReasonError(true)}>Resolve finding</Button>
    </Group></>}
    <ReviewHistory history={history} />
    {uncertain && !waiting && item.canStop && <Alert title="Stop outcome unknown">Check workspace activity before trying again.</Alert>}
    {item.canStop && !waiting && <Group mt="md">
      <Text size="sm">Need to interrupt active sessions? Stopping the workspace is a separate action.</Text>
      <Button color="red" variant="outline" disabled={busy || uncertain} onClick={() => setStop({ key: crypto.randomUUID(), version: item.workspaceVersion! })}>Stop workspace</Button>
    </Group>}
    <Modal opened={!!stop} onClose={() => setStop(undefined)} title="Stop workspace" centered closeButtonProps={{ 'aria-label': 'Close stop dialog' }}>
      <Stack>
        <Text>Stopping {item.workspaceName} disconnects active sessions and interrupts running work. Project files, the developer home and named volumes are preserved.</Text>
        <Text>Stopping does not resolve this finding or prevent a later restart.</Text>
        <Group justify="flex-end">
          <Button variant="default" data-autofocus onClick={() => setStop(undefined)}>Cancel</Button>
          <Button color="red" disabled={busy || !item.canStop || waiting} onClick={() => {
            if (stop) save.mutate(stop);
            setStop(undefined);
          }}>Confirm stop</Button>
        </Group>
      </Stack>
    </Modal>
  </Stack></Paper>;
}
