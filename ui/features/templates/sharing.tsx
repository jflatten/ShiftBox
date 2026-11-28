import { useState, type FormEvent } from 'react';
import { Alert, Button, Checkbox, Group, Modal, Stack, Text } from '@mantine/core';
import { useQuery } from '@tanstack/react-query';
import { APIProblemView } from '../../components/api-problem';
import { RecipientSelect } from '../../components/recipient-select';
import { readControllerJSON, readProblem } from '../../lib/api-problem';
import type { components } from '../../lib/api-types';
import type { TemplateRevision } from './use-templates';

type Grants = components['schemas']['ProjectSharing'];

interface SharingProps {
  template: TemplateRevision;
  csrfToken: string;
  onClose: () => void;
  refresh: () => Promise<unknown>;
}

export function TemplateSharing({ template, csrfToken, onClose, refresh }: SharingProps) {
  const [busy, setBusy] = useState(false);
  const path = `/api/v1/templates/${encodeURIComponent(template.id)}/grants`;
  const grants = useQuery({
    queryKey: ['template-sharing', template.id, csrfToken],
    queryFn: ({ signal }) => readControllerJSON<Grants>(path, { signal, cache: 'no-store' }),
    gcTime: 0, refetchOnWindowFocus: false, refetchOnReconnect: false,
  });
  return <Modal opened title="Share launch access" size="lg" onClose={onClose} closeOnClickOutside={!busy}
    closeOnEscape={!busy} withCloseButton={!busy} transitionProps={{ duration: 0 }}>
    <Stack>
      <Text fw={600}>{template.name}</Text>
      {grants.isPending ? <Text role="status">Loading launch access…</Text> : null}
      {grants.isError ? <>
        <APIProblemView error={grants.error} />
        <Button variant="default" onClick={() => void grants.refetch()}>Retry</Button>
      </> : null}
      {grants.data && !grants.isError ? <SharingForm key={grants.data.version} grants={grants.data}
        archived={template.state === 'archived'} path={path} csrfToken={csrfToken} busy={busy} setBusy={setBusy}
        onClose={onClose} onSaved={async () => { await refresh(); onClose(); }} /> : null}
    </Stack>
  </Modal>;
}

function SharingForm({ grants, archived, path, csrfToken, busy, setBusy, onClose, onSaved }: {
  grants: Grants; archived: boolean; path: string; csrfToken: string; busy: boolean;
  setBusy: (busy: boolean) => void; onClose: () => void; onSaved: () => Promise<void>;
}) {
  const [userIds, setUsers] = useState(grants.userIds);
  const [groupIds, setGroups] = useState(grants.groupIds);
  const [acknowledged, setAcknowledged] = useState(false);
  const [error, setError] = useState<unknown>();
  const adding = userIds.some(id => !grants.userIds.includes(id)) || groupIds.some(id => !grants.groupIds.includes(id));
  const changed = adding || userIds.length !== grants.userIds.length || groupIds.length !== grants.groupIds.length;
  const canSave = changed && (!adding || (!archived && acknowledged));
  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || !canSave) return;
    setBusy(true);
    setError(undefined);
    try {
      const response = await fetch(path, {
        method: 'PUT', headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrfToken },
        body: JSON.stringify({ userIds, groupIds, version: grants.version, acknowledgeProjectSecretExposure: adding && acknowledged }),
      });
      if (!response.ok) throw await readProblem(response);
      await onSaved();
    } catch (error) {
      setError(error);
    } finally {
      setBusy(false);
    }
  }
  return <form onSubmit={save}>
    <Stack>
      <RecipientSelect label="Users" value={userIds} onChange={setUsers} data-autofocus
        data={archived ? grants.users.filter(user => grants.userIds.includes(user.value)) : grants.users}
        disabled={busy} nothingFoundMessage="No matching users" />
      <RecipientSelect label="Groups" value={groupIds} onChange={setGroups}
        data={archived ? grants.groups.filter(group => grants.groupIds.includes(group.value)) : grants.groups}
        disabled={busy} nothingFoundMessage="No matching groups" />
      <Text size="sm" c="dimmed">Group access follows current membership. Removing the last grant blocks future launches and project-secret retrieval. Existing workspaces and files are preserved.</Text>
      {archived ? <Text size="sm">You can remove access from this archived project.</Text> : <>
        <Alert color="yellow">Authorized workspace code can retrieve project secrets for selected users and group members.</Alert>
        {adding ? <Checkbox label="I acknowledge project secret access" checked={acknowledged} disabled={busy}
          onChange={event => setAcknowledged(event.currentTarget.checked)} /> : null}
      </>}
      {error !== undefined ? <APIProblemView error={error} /> : null}
      <Group justify="flex-end">
        <Button variant="default" disabled={busy} onClick={onClose}>Cancel</Button>
        <Button type="submit" loading={busy} disabled={!canSave}>Save changes</Button>
      </Group>
    </Stack>
  </form>;
}
