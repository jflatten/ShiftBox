import { useState } from 'react';
import { Button, Chip, Group, Stack, Switch, Text, Title } from '@mantine/core';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { APIProblemView } from '../../components/api-problem';
import { APIProblemError, readControllerJSON, readProblem } from '../../lib/api-problem';
import type { operations } from '../../lib/api-types';

type Settings = operations['getClaudeCodeSettings']['responses'][200]['content']['application/json'];
const endpoint = '/api/v1/admin/settings/claude-code';

export function ClaudeCodeSettings({ userId, csrfToken }: { userId: string; csrfToken: string }) {
  const client = useQueryClient();
  const setting = useQuery({
    queryKey: ['claude-code-settings', userId],
    queryFn: ({ signal }) => readControllerJSON<Settings>(endpoint, { signal, cache: 'no-store' }),
  });
  const [edit, setEdit] = useState<Settings>();
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>();
  const stale = (edit && setting.data && edit.version !== setting.data.version) ||
    (error instanceof APIProblemError && error.problem.status === 412);

  async function reload() {
    const result = await setting.refetch();
    if (result.isSuccess) {
      setEdit(undefined);
      setError(undefined);
    }
  }

  async function save() {
    if (!edit || stale || saving) return;
    setSaving(true);
    setError(undefined);
    try {
      const response = await fetch(endpoint, {
        method: 'PUT', cache: 'no-store', headers: {
          'Content-Type': 'application/json', 'X-CSRF-Token': csrfToken, 'If-Match': '"' + edit.version + '"',
        }, body: JSON.stringify({ enabled: edit.enabled }),
      });
      if (!response.ok) throw await readProblem(response);
      setEdit(undefined);
      await Promise.all([setting.refetch(), client.invalidateQueries({ queryKey: ['workspaces', 'list'] })]);
    } catch (err) {
      setError(err);
    } finally {
      setSaving(false);
    }
  }

  return <Stack align="flex-start">
    <Group gap="sm"><Title order={2} id="claude-code-settings-heading">Claude Code</Title>
      {setting.data ? <Chip checked readOnly hidden color={setting.data.enabled ? 'green' : 'gray'}
        icon={setting.data.enabled ? undefined : false} variant="light" wrapperProps={{ role: 'status' }}>
        {setting.data.enabled ? 'On' : 'Off'}
      </Chip> : null}
    </Group>
    {setting.isPending ? <Text size="sm" role="status">Loading Claude Code settings…</Text> : null}
    {setting.isError ? <><APIProblemView error={setting.error} />
      <Button variant="default" onClick={() => void reload()}>Reload</Button></> : null}
    {setting.data ? <>
      <Switch role="switch" label="Let developers open workspaces in Claude Desktop"
        checked={edit?.enabled ?? setting.data.enabled} disabled={saving || stale} onChange={event => {
          setEdit({ enabled: event.currentTarget.checked, version: setting.data!.version });
          setError(undefined);
        }} />
      <Button disabled={saving || stale || !edit || edit.enabled === setting.data.enabled || setting.isError}
        loading={saving} onClick={() => void save()}>Save</Button>
    </> : null}
    {error !== undefined ? <APIProblemView error={error} /> : null}
    {stale && !setting.isError ? <>
      {error === undefined ? <Text role="status">The setting changed. Reload before editing.</Text> : null}
      <Button variant="default" onClick={() => void reload()}>Reload</Button>
    </> : null}
  </Stack>;
}
