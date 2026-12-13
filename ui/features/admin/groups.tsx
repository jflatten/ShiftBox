'use client';

import { useState, type FormEvent } from 'react';
import { Button, Group, Modal, Paper, Stack, Table, Text, TextInput, Title } from '@mantine/core';
import { useQuery } from '@tanstack/react-query';
import { ShiftBoxShell } from '../../components/app-shell';
import { APIProblemView } from '../../components/api-problem';
import { RecipientSelect } from '../../components/recipient-select';
import { readControllerJSON, readProblem } from '../../lib/api-problem';
import type { components } from '../../lib/api-types';
import { accountLabel as identityLabel } from '../../lib/identity-label';
import { useSession } from '../../lib/use-session';
import { SignInChoices } from '../session/sign-in';
import { usePeople, type Person } from './use-people';

type UserGroup = components['schemas']['UserGroup'];
type GroupAction = { type: 'create' } | { type: 'edit' | 'delete'; group: UserGroup };
const groupsPath = '/api/v1/admin/groups';

function accountLabel(person: Person) {
  return person.displayName && person.primaryEmail ? `${person.displayName} (${person.primaryEmail})` : identityLabel(person);
}

export function Groups() {
  const session = useSession();
  const current = session.session;
  const allowed = current?.role === 'administrator' && current.mode === 'normal' &&
    current.installationState === 'active' && current.permissions.includes('group.list');
  const canManage = allowed && current.permissions.includes('group.manage');
  const groups = useQuery({
    queryKey: ['groups', current?.user.id], enabled: allowed,
    queryFn: ({ signal }) => readControllerJSON<components['schemas']['GroupList']>(groupsPath, { signal, cache: 'no-store' }),
  });
  const people = usePeople(current?.user.id, allowed && current.permissions.includes('user.list'));
  const [action, setAction] = useState<GroupAction>();
  const error = session.error ?? (allowed ? groups.error ?? people.error : undefined);
  const ready = allowed && groups.data && people.data && !error;
  const labels = new Map(people.data?.map(person => [person.id, accountLabel(person)]));
  return <ShiftBoxShell session={current} alerts={[]} error={error ?? undefined}>
    <Group justify="space-between" align="flex-start">
      <Stack gap={4}>
        <Title order={1}>Groups</Title>
        <Text size="sm" c="dimmed">Manage the accounts that share project launch access.</Text>
      </Stack>
      {canManage && ready ? <Button onClick={() => setAction({ type: 'create' })}>New group</Button> : null}
    </Group>
    {session.isPending ? <Text role="status">Checking your session…</Text> : null}
    {session.data === null ? <SignInChoices /> : null}
    {current && !allowed ? <Text>Administrator access required.</Text> : null}
    {allowed && !error && !ready ? <Text role="status">Loading groups…</Text> : null}
    {allowed && error ? <Button variant="default" style={{ alignSelf: 'flex-start' }}
      onClick={() => { void groups.refetch(); void people.refetch(); }}>Retry</Button> : null}
    {ready ? <Paper withBorder p="md">
      {groups.data.items.length === 0 ? <Text>No groups yet.</Text> : <Table.ScrollContainer minWidth={480} type="native">
        <Table aria-label="User groups" highlightOnHover verticalSpacing="sm">
          <Table.Thead><Table.Tr>
            <Table.Th scope="col">Group</Table.Th><Table.Th scope="col">Members</Table.Th>
            {canManage ? <Table.Th scope="col">Actions</Table.Th> : null}
          </Table.Tr></Table.Thead>
          <Table.Tbody>{groups.data.items.map(group => <Table.Tr key={group.id}>
            <Table.Th scope="row" style={{ overflowWrap: 'anywhere' }}>{group.name}</Table.Th>
            <Table.Td style={{ overflowWrap: 'anywhere' }}>{group.memberIds.map(id => labels.get(id) ?? 'Unavailable account').join(', ')}</Table.Td>
            {canManage ? <Table.Td><Group gap="xs">
              <Button size="compact-sm" variant="default" aria-label={`Edit ${group.name}`}
                onClick={() => setAction({ type: 'edit', group })}>Edit</Button>
              <Button size="compact-sm" variant="subtle" color="red" aria-label={`Delete ${group.name}`}
                onClick={() => setAction({ type: 'delete', group })}>Delete</Button>
            </Group></Table.Td> : null}
          </Table.Tr>)}</Table.Tbody>
        </Table>
      </Table.ScrollContainer>}
    </Paper> : null}
    {ready && canManage && action ? <GroupDialog action={action} people={people.data}
      csrfToken={current.csrfToken} onClose={() => setAction(undefined)} onSaved={async () => {
        await groups.refetch();
        setAction(undefined);
      }} /> : null}
  </ShiftBoxShell>;
}

function GroupDialog({ action, people, csrfToken, onClose, onSaved }: {
  action: GroupAction; people: Person[]; csrfToken: string; onClose: () => void; onSaved: () => Promise<void>;
}) {
  const group = action.type === 'create' ? undefined : action.group;
  const deleting = action.type === 'delete';
  const [name, setName] = useState(group?.name ?? '');
  const [memberIds, setMembers] = useState(group?.memberIds ?? []);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const options = people.filter(person => person.membershipState === 'active' || group?.memberIds.includes(person.id)).map(person => ({
    value: person.id, label: person.membershipState === 'active' ? accountLabel(person) : `${accountLabel(person)} (${person.membershipState})`,
  }));
  const nameLength = Array.from(name.trim()).length;
  const valid = deleting || (nameLength > 0 && nameLength <= 120 && memberIds.length > 0);
  const title = deleting ? 'Delete group' : group ? 'Edit group' : 'New group';
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || !valid) return;
    setBusy(true);
    setError(undefined);
    try {
      const headers: Record<string, string> = { 'X-CSRF-Token': csrfToken };
      if (group) headers['If-Match'] = `"${group.version}"`;
      if (!deleting) headers['Content-Type'] = 'application/json';
      const response = await fetch(group ? `${groupsPath}/${encodeURIComponent(group.id)}` : groupsPath, {
        method: deleting ? 'DELETE' : group ? 'PUT' : 'POST', headers,
        body: deleting ? undefined : JSON.stringify({ name: name.trim(), memberIds }),
      });
      if (!response.ok) throw await readProblem(response);
      await onSaved();
    } catch (error) {
      setError(error);
    } finally {
      setBusy(false);
    }
  }
  return <Modal opened title={title} onClose={onClose} closeOnEscape={!busy} closeOnClickOutside={!busy}
    withCloseButton={!busy} transitionProps={{ duration: 0 }}>
    <form onSubmit={submit}><Stack>
      {deleting ? <Text>Delete <strong>{group?.name}</strong>? Members will lose project access provided by this group. Their other grants and existing workspaces are preserved.</Text> : <>
        <TextInput label="Group name" withAsterisk data-autofocus value={name} disabled={busy}
          error={nameLength > 120 ? 'Use 120 characters or fewer.' : undefined}
          onChange={event => setName(event.currentTarget.value)} />
        <RecipientSelect label="Members" withAsterisk description="Choose at least one account." data={options}
          disabled={busy} value={memberIds} onChange={setMembers} nothingFoundMessage="No matching accounts" />
      </>}
      {error !== undefined ? <APIProblemView error={error} /> : null}
      <Group justify="flex-end">
        <Button variant="default" data-autofocus={deleting || undefined} disabled={busy} onClick={onClose}>Cancel</Button>
        <Button type="submit" color={deleting ? 'red' : undefined} loading={busy} disabled={!valid}>
          {deleting ? 'Delete group' : group ? 'Save changes' : 'Create group'}
        </Button>
      </Group>
    </Stack></form>
  </Modal>;
}
