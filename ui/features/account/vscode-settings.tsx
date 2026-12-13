import { useRef, useState } from 'react';
import { Button, Chip, Group, Input, JsonInput, Paper, Stack, Text, Title } from '@mantine/core';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { APIProblemView } from '../../components/api-problem';
import { APIProblemError, readControllerJSON } from '../../lib/api-problem';
import type { components } from '../../lib/api-types';
import classes from './vscode-settings.module.css';

type Settings = components['schemas']['VSCodeSettings'];
const endpoint = '/api/v1/account/vscode-settings';

function validationError(value: string) {
  if (new TextEncoder().encode(value).length > 32768) return 'VS Code settings must fit in 32 KiB.';
  try {
    const parsed = JSON.parse(value);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return 'JSON object required. Use {} for no overrides.';
  } catch {
    return 'Enter valid JSON with double-quoted names and no trailing commas.';
  }
}

// Keep the real textarea in charge of selection, paste and keyboard access.
// The matching, non-interactive text layer colors tokens even during edits.
function highlight(value: string) {
  const tokens = /("(?:\\.|[^"\\])*"|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?|true|false|null)/g;
  const parts = value.split(tokens);
  return parts.map((part, i) => {
    if (i % 2 === 0) return part;
    const type = part.startsWith('"') ? (/^\s*:/.test(parts[i + 1]) ? 'key' : 'string')
      : part === 'null' ? 'null' : part === 'true' || part === 'false' ? 'boolean' : 'number';
    return <span key={i} data-token={type}>{part}</span>;
  });
}

export function VSCodeSettings({ userID, csrfToken }: { userID: string; csrfToken: string }) {
  const client = useQueryClient();
  const queryKey = ['vscode-settings', userID];
  const query = useQuery({
    queryKey, queryFn: ({ signal }) => readControllerJSON<Settings>(endpoint, { signal, cache: 'no-store' }),
  });
  const paint = useRef<HTMLPreElement>(null);
  const [draft, setDraft] = useState<string>();
  const [saving, setSaving] = useState<'save' | 'clear'>();
  const [failure, setFailure] = useState('');
  const [notice, setNotice] = useState('');
  const saved = JSON.stringify(query.data ?? {}, null, 2);
  const value = draft ?? saved;
  const error = validationError(value);

  async function save(action: 'save' | 'clear') {
    if (saving || (action === 'save' && error)) return;
    setSaving(action);
    setNotice('');
    setFailure('');
    try {
      const updated = await readControllerJSON<Settings>(endpoint, {
        method: 'PUT', cache: 'no-store', body: action === 'clear' ? '{}' : value,
        headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrfToken },
      });
      await client.cancelQueries({ queryKey, exact: true });
      client.setQueryData(queryKey, updated);
      setDraft(undefined);
      setNotice(Object.keys(updated).length ? 'VS Code settings saved.' : 'VS Code settings cleared.');
    } catch (err) {
      setFailure(err instanceof APIProblemError ? err.problem.title : 'Could not save VS Code settings. Try again.');
    } finally {
      setSaving(undefined);
    }
  }

  return <Paper component="section" aria-label="VS Code customizations" withBorder radius="md" p="lg">
    <Stack gap="sm">
      <Title order={2}>VS Code customizations</Title>
      <Text size="sm">Paste a settings.json object to override matching workspace settings the next time you launch, start, or rebuild a workspace.</Text>
      {query.isPending && <Text role="status">Loading VS Code settings…</Text>}
      {query.isError && <>
        <APIProblemView error={query.error} />
        <Button variant="default" onClick={() => void query.refetch()}>Retry</Button>
      </>}
      {query.data && <>
        <Input.Wrapper id="vscode-settings" label="VS Code settings"
          description={'Example: {"editor.fontSize": 16, "editor.wordWrap": "on"}. Up to 32 KiB. Workspace code can read these values. Keep secrets out.'}
          error={error || failure} errorProps={{ role: 'alert' }}>
          <div className={classes.editor}>
            <pre aria-hidden="true" ref={paint} className={classes.paint}>{highlight(value)}{'\n'}</pre>
            <JsonInput id="vscode-settings" value={value} readOnly={!!saving} wrap="off" spellCheck={false}
              autoCorrect="off" autoCapitalize="off" classNames={{ input: classes.input }}
              aria-invalid={!!error || !!failure} onScroll={event => {
                if (paint.current) {
                  paint.current.scrollLeft = event.currentTarget.scrollLeft;
                  paint.current.scrollTop = event.currentTarget.scrollTop;
                }
              }}
              onChange={text => { setDraft(text); setFailure(''); setNotice(''); }} />
          </div>
        </Input.Wrapper>
        <Group>
          <Button disabled={!!saving || !!error || saved === value} loading={saving === 'save'}
            onClick={() => void save('save')}>Save VS Code settings</Button>
          <Button variant="default" disabled={!!saving || saved === '{}'} loading={saving === 'clear'}
            onClick={() => void save('clear')}>Clear VS Code settings</Button>
          {notice && <Chip checked readOnly hidden variant="light" color="green" wrapperProps={{ role: 'status' }}>{notice}</Chip>}
        </Group>
      </>}
    </Stack>
  </Paper>;
}
