import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, Group, Modal, Paper, Stack, Text, Title } from '@mantine/core';
import { APIProblemView } from '../../../components/api-problem';
import { readControllerJSON, readProblem } from '../../../lib/api-problem';
import type { operations } from '../../../lib/api-types';

type PairedHelpersResponse = operations['listPairedHelpers']['responses'][200]['content']['application/json'];
type Device = PairedHelpersResponse['helpers'][number];
const endpoint = '/api/v1/account/paired-helpers';

export function PairedHelpers({ userId, csrfToken }: { userId: string; csrfToken: string }) {
  const client = useQueryClient();
  const key = ['paired-helpers', userId];
  const [selected, setSelected] = useState<Device>();
  const [notice, setNotice] = useState('');
  const list = useQuery({
    queryKey: key,
    queryFn: ({ signal }) => readControllerJSON<PairedHelpersResponse>(endpoint, { signal, cache: 'no-store' }),
  });
  const revoke = useMutation({
    mutationFn: async (device: Device) => {
      const response = await fetch(endpoint + '/' + encodeURIComponent(device.id), {
        method: 'DELETE', headers: { 'X-CSRF-Token': csrfToken }, cache: 'no-store', redirect: 'error',
      });
      if (!response.ok) throw await readProblem(response);
    },
    onSuccess: async (_, device) => {
      setSelected(undefined);
      setNotice(`Access revoked for ${device.name}.`);
      await client.invalidateQueries({ queryKey: key });
    },
  });
  const close = () => {
    if (!revoke.isPending) setSelected(undefined);
  };

  return <Paper component="section" aria-labelledby="paired-helpers" withBorder p="lg">
    <Stack>
      <Title order={2} id="paired-helpers">Paired Helpers</Title>
      {list.isPending && <Text role="status">Loading paired helpers…</Text>}
      {list.error && <><APIProblemView error={list.error} /><Button variant="default" onClick={() => void list.refetch()}>Retry</Button></>}
      {list.data?.helpers.length === 0 && <Text>No helpers are paired for ongoing access.</Text>}
      {list.data?.helpers.map(device => <Group key={device.id} justify="space-between">
        <Stack gap={2}>
          <Text fw={600}>{device.name}</Text>
          <Text size="sm">Paired <time dateTime={device.createdAt}>{new Date(device.createdAt).toLocaleString()}</time></Text>
          <Text size="sm">Last used <time dateTime={device.lastUsedAt}>{new Date(device.lastUsedAt).toLocaleString()}</time></Text>
        </Stack>
        <Button variant="default" aria-label={`Revoke ${device.name}`} onClick={() => {
          setNotice('');
          revoke.reset();
          setSelected(device);
        }}>Revoke</Button>
      </Group>)}
      {notice && <Text role="status" aria-label="Revocation result">{notice}</Text>}
    </Stack>
    <Modal opened={!!selected} onClose={close} title={selected && `Revoke ${selected.name}?`}
      closeButtonProps={{ 'aria-label': 'Cancel revocation' }} centered>
      <Stack>
        <Text>This helper will lose access to your workspaces. Pair it again to restore access.</Text>
        {revoke.error && <APIProblemView error={revoke.error} />}
        <Group justify="flex-end">
          <Button variant="default" disabled={revoke.isPending} onClick={close} data-autofocus>Cancel</Button>
          <Button color="red" loading={revoke.isPending} onClick={() => selected && revoke.mutate(selected)}>Revoke access</Button>
        </Group>
      </Stack>
    </Modal>
  </Paper>;
}
