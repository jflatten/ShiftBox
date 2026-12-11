import { useRef, useState } from 'react';
import { Button, Chip, Group, Stack, Text, TextInput, Title } from '@mantine/core';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { APIProblemView } from '../../components/api-problem';
import { APIProblemError, readControllerJSON } from '../../lib/api-problem';
import type { components } from '../../lib/api-types';

type Preference = components['schemas']['DotfilesPreference'];
const endpoint = '/api/v1/account/dotfiles';
const preferenceKey = (userID: string) => ['dotfiles-preference', userID] as const;

export function DotfilesPreference({ userID, csrfToken }: { userID: string; csrfToken: string }) {
  const preference = useQuery({
    queryKey: preferenceKey(userID),
    queryFn: ({ signal }) => readControllerJSON<Preference>(endpoint, { signal, cache: 'no-store' }),
  });
  return <Stack gap="sm">
    <Title order={2}>Workspace dotfiles</Title>
    {preference.isPending ? <Text role="status">Loading your dotfiles preference…</Text> : null}
    {preference.isError ? <>
      <APIProblemView error={preference.error} />
      <Button variant="default" style={{ alignSelf: 'flex-start' }} onClick={() => void preference.refetch()}>Retry</Button>
    </> : null}
    {preference.data ? <RepositoryForm key={userID} userID={userID} csrfToken={csrfToken} saved={preference.data} /> : null}
  </Stack>;
}

function RepositoryForm({ userID, csrfToken, saved }: { userID: string; csrfToken: string; saved: Preference }) {
  const client = useQueryClient();
  const input = useRef<HTMLInputElement>(null);
  const [draft, setDraft] = useState<string>();
  const [pending, setPending] = useState<'save' | 'clear'>();
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const value = draft ?? saved.repositoryUrl ?? '';

  async function update(repositoryUrl: string | null, action: 'save' | 'clear') {
    if (pending) return;
    setPending(action);
    setError('');
    setNotice('');
    try {
      const result = await readControllerJSON<Preference>(endpoint, {
        method: 'PUT', cache: 'no-store', headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrfToken },
        body: JSON.stringify({ repositoryUrl }),
      });
      // Finish any older preference read before publishing the canonical URL returned by the save.
      await client.cancelQueries({ queryKey: preferenceKey(userID), exact: true });
      client.setQueryData(preferenceKey(userID), result);
      setDraft(undefined);
      setNotice(result.repositoryUrl ? 'Dotfiles repository saved.' : 'Dotfiles repository cleared.');
    } catch (failure) {
      const problem = failure instanceof APIProblemError ? failure.problem : undefined;
      setError(problem ? [problem.title, problem.fields?.repositoryUrl || problem.detail].filter(Boolean).join(' ')
        : 'Could not save your dotfiles preference. Check your connection and try again.');
      input.current?.focus();
    } finally {
      setPending(undefined);
    }
  }

  return <form noValidate onSubmit={event => {
    event.preventDefault();
    void update(value.trim() || null, 'save');
  }}>
    <Stack gap="sm">
      <TextInput ref={input} label="Dotfiles repository" type="url" autoComplete="off" spellCheck={false}
        description="Use a GitHub.com or Bitbucket Cloud HTTPS repository to configure your new workspaces."
        value={value} readOnly={!!pending} error={error || undefined} errorProps={{ role: 'alert' }} onChange={event => {
          setDraft(event.currentTarget.value);
          setError('');
          setNotice('');
        }} />
      <Group>
        <Button type="submit" disabled={!!pending || value === (saved.repositoryUrl ?? '')} loading={pending === 'save'}>Save dotfiles</Button>
        <Button type="button" variant="default" disabled={!!pending || !saved.repositoryUrl} loading={pending === 'clear'}
          onClick={() => void update(null, 'clear')}>Clear dotfiles</Button>
      </Group>
      {notice ? <Chip checked readOnly hidden variant="light" color="green" wrapperProps={{ role: 'status' }}>{notice}</Chip> : null}
    </Stack>
  </form>;
}
