import { SecurityExport } from './export';
import { useState } from 'react';
import { Alert, Button, Checkbox, Group, Paper, NumberInput, Stack, Text, Title } from '@mantine/core';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { base, useSecurity, type Settings } from './queries';

const path = base + '/settings';

export function SecuritySettings({ user, csrf, configure }: { user: string; csrf: string; configure: boolean }) {
  const client = useQueryClient();
  const query = useSecurity<Settings>(user, path);
  const [draft, setDraft] = useState<Settings>();
  const save = useMutation({
    mutationFn: async (input: Settings): Promise<Settings> => {
      const response = await fetch(path, { method: 'PUT', headers: { 'Content-Type': 'application/json',
        'X-CSRF-Token': csrf }, body: JSON.stringify(input) });
      if ([401, 403].includes(response.status)) void client.invalidateQueries({ queryKey: ['session'] });
      if (!response.ok) throw new Error(response.status === 409 ? 'Settings changed. Reload before saving.' :
        'Unable to save. Check the history period and pending delivery age.');
      return response.json();
    },
    onSuccess: value => { client.setQueryData(['security', user, path], value); setDraft(undefined); },
  });
  if (query.isError) return <Alert color="red">Unable to load settings.</Alert>;
  const value = draft ?? query.data;
  if (!value) return <Text>Loading settings…</Text>;
  const invalid = !Number.isSafeInteger(value.historyDays) || value.historyDays < 1;
  return <Stack maw={880}>
    <Group justify="space-between">
      <Text size="sm">These settings apply to all projects.</Text>
      <Button component="a" variant="subtle" href="#export">Go to export</Button>
    </Group>
    <Paper withBorder p="lg"><Stack>
    <Title order={2} size="lg">History and notifications</Title>
    <NumberInput label="History days" description="Older security activity and its reviews expire after this period."
      disabled={!configure || save.isPending} min={1} allowDecimal={false} value={value.historyDays || ''}
      error={invalid && 'Enter a positive whole number.'}
      onChange={n => setDraft({ ...value, historyDays: Number(n) })} />
    <Checkbox label="Critical notices" description="Notify administrators when a finding first reaches Critical."
      disabled={!configure || save.isPending} checked={value.criticalNotices}
      onChange={e => setDraft({ ...value, criticalNotices: e.currentTarget.checked })} />
    <Button w="fit-content" disabled={!configure || !draft || invalid} loading={save.isPending} onClick={() => save.mutate(value)}>Save settings</Button>
    {save.isError && <Alert color="red">{save.error.message}</Alert>}
    {save.isSuccess && !draft && <Text role="status">Settings saved.</Text>}
    </Stack></Paper>
    <SecurityExport user={user} csrf={csrf} configure={configure} />
  </Stack>;
}
