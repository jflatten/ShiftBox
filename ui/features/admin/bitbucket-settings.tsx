import { useState } from 'react';
import { Button, Chip, Group, Modal, PasswordInput, Stack, Text, TextInput, Title } from '@mantine/core';
import { useForm } from '@mantine/form';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { APIProblemView } from '../../components/api-problem';
import { readControllerJSON, readProblem } from '../../lib/api-problem';
import type { components } from '../../lib/api-types';

const endpoint = '/api/v1/admin/settings/bitbucket';
type Settings = components['schemas']['BitbucketSettings'];

export function BitbucketSettings({ userId, csrfToken }: { userId: string; csrfToken: string }) {
  const cache = useQueryClient();
  const key = ['bitbucket-settings', userId];
  const status = useQuery({ queryKey: key, queryFn: ({ signal }) => readControllerJSON<Settings>(endpoint, { cache: 'no-store', signal }) });
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const form = useForm({
    mode: 'uncontrolled',
    initialValues: { clientId: '', clientSecret: '' },
    validate: {
      clientId: value => value.trim() ? null : 'Enter the Bitbucket consumer key.',
      clientSecret: value => value.trim() ? null : 'Enter the Bitbucket consumer secret.',
    },
  });

  async function change(credentials?: typeof form.values) {
    setBusy(true);
    setError(undefined);
    try {
      const response = await fetch(endpoint, {
        method: credentials ? 'PUT' : 'DELETE', cache: 'no-store',
        headers: { 'X-CSRF-Token': csrfToken, ...(credentials && { 'Content-Type': 'application/json' }) },
        body: credentials ? JSON.stringify({ clientId: credentials.clientId.trim(), clientSecret: credentials.clientSecret.trim() }) : undefined,
      });
      if (!response.ok) throw await readProblem(response);
      const result: Settings = await response.json();
      cache.setQueryData(key, result);
      await cache.invalidateQueries({ queryKey: ['git-authorization', userId, 'Bitbucket'] });
      form.reset();
      setConfirm(false);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  }

  const configured = status.data?.state === 'configured';
  return <Stack align="flex-start">
    <Group gap="sm">
      <Title order={2} id="bitbucket-settings-heading">Bitbucket Cloud</Title>
      {status.data ? <Chip checked readOnly hidden color={configured ? 'green' : 'gray'} icon={configured ? undefined : false}
        variant="light" wrapperProps={{ role: 'status' }}>{configured ? 'Configured' : 'Disabled'}</Chip> : null}
    </Group>
    {status.isPending ? <Text size="sm" role="status">Loading Bitbucket settings…</Text> : null}
    {status.isError ? <><APIProblemView error={status.error} /><Button variant="default" onClick={() => void status.refetch()}>Retry</Button></> : null}
    {status.data ? <>
      {!configured ? <Text size="sm">In Bitbucket workspace settings, add an OAuth consumer with this callback URL.
        Select the repository write permission, then enter the generated key and secret.</Text> : null}
      <TextInput w="100%" label="Callback URL" value={status.data.callbackUrl} readOnly />
      {error !== undefined && !confirm ? <APIProblemView error={error} /> : null}
      {configured ? <Button variant="default" onClick={() => { setError(undefined); setConfirm(true); }}>Disable Bitbucket</Button> :
        <form onSubmit={form.onSubmit(change)} style={{ width: '100%' }}>
          <Stack align="stretch">
            <TextInput label="Consumer key" required autoComplete="off" disabled={busy} key={form.key('clientId')} {...form.getInputProps('clientId')} />
            <PasswordInput label="Consumer secret" required autoComplete="new-password" disabled={busy} key={form.key('clientSecret')}
              visibilityToggleButtonProps={{ 'aria-label': 'Show or hide consumer secret' }} {...form.getInputProps('clientSecret')} />
            <Button type="submit" loading={busy} style={{ alignSelf: 'flex-start' }}>Save Bitbucket connection</Button>
          </Stack>
        </form>}
    </> : null}
    <Modal opened={confirm} title="Disable Bitbucket?" onClose={() => { if (!busy) setConfirm(false); }}
      closeOnEscape={!busy} closeOnClickOutside={!busy} withCloseButton={!busy} transitionProps={{ duration: 0 }}>
      <Stack>
        <Text>All developers will stop receiving Bitbucket credentials. Their workspaces and unpushed edits will remain available.</Text>
        {error !== undefined ? <APIProblemView error={error} /> : null}
        <Group justify="flex-end">
          <Button variant="default" disabled={busy} onClick={() => setConfirm(false)} data-autofocus>Cancel</Button>
          <Button color="red" loading={busy} onClick={() => void change()}>Disable Bitbucket</Button>
        </Group>
      </Stack>
    </Modal>
  </Stack>;
}
