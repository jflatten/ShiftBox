import { useState } from 'react';
import { Button, Group, Modal, Stack, Text } from '@mantine/core';
import { APIProblemView } from '../../components/api-problem';
import { APIProblemError, readProblem } from '../../lib/api-problem';
import type { Person } from './use-people';

export function ResetAuthenticator({ person, csrfToken, refresh, onClose, onSuccess }: {
  person: Person; csrfToken: string; refresh: () => Promise<unknown>; onClose: () => void; onSuccess: () => void;
}) {
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>();
  // A durably started reset may have advanced the version before Dex failed.
  // Reopening from the refreshed directory obtains the next precondition.
  const reviewAccount = error instanceof APIProblemError && (error.problem.status === 412 ||
    error.problem.code === 'user.authenticator_reset_unavailable');
  async function reset() {
    if (saving || reviewAccount) return;
    setSaving(true);
    setError(undefined);
    try {
      const response = await fetch('/api/v1/admin/users/' + encodeURIComponent(person.id) + '/authenticator-reset', {
        method: 'POST', cache: 'no-store',
        headers: { 'If-Match': '"' + person.version + '"', 'X-CSRF-Token': csrfToken },
      });
      if (!response.ok) throw await readProblem(response);
    } catch (failure) {
      setError(failure);
      await refresh();
      setSaving(false);
      return;
    }
    await refresh();
    onSuccess();
  }
  return <Modal opened returnFocus={false} title="Reset authenticator" onClose={saving ? () => {} : onClose}
    aria-describedby="authenticator-reset-impact" closeOnClickOutside={false} closeOnEscape={!saving} withCloseButton={!saving} transitionProps={{ duration: 0 }}>
    <Stack>
      <Text fw={600}>{person.primaryEmail}</Text>
      <Text size="sm" id="authenticator-reset-impact">
        This removes their authenticator, signs them out, and closes their workspace connections.
        If local MFA is required, they’ll need to set up an authenticator the next time they sign in.
      </Text>
      {error !== undefined ? <APIProblemView error={error} /> : null}
      {reviewAccount ? <Text size="sm">Review this account in People, then choose Reset authenticator again to retry.</Text> : null}
      <Group justify="flex-end">
        <Button variant="default" data-autofocus disabled={saving} onClick={onClose}>{reviewAccount ? 'Review account' : 'Cancel'}</Button>
        {!reviewAccount ? <Button color="red" loading={saving} onClick={() => void reset()}>{error === undefined ? 'Reset authenticator' : 'Retry reset'}</Button> : null}
      </Group>
    </Stack>
  </Modal>;
}
