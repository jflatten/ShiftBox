import { useState } from 'react';
import { Alert, Button, Checkbox, Chip, Group, Modal, MultiSelect, NativeSelect, NumberInput,
  Paper, PasswordInput, Radio, SimpleGrid, Stack, Text, Textarea, TextInput, Title } from '@mantine/core';
import { useQueryClient } from '@tanstack/react-query';
import type { components } from '../../lib/api-types';
import { base, useSecurity, type Health } from './queries';

type Input = components['schemas']['ExportInput'];
type Status = components['schemas']['ExportStatus'];
type Review = components['schemas']['ExportReview'];
const path = base + '/export';

// Explicitly separate writable fields from server-owned health and secret indicators.
function editable(s: Status): Input {
  const { revision, endpoint, enabled, authKind, minimumSeverity, sources, projects, decisions,
    maxCount, maxAgeSeconds } = s;
  return { revision, endpoint, enabled, authKind, minimumSeverity, sources, projects, decisions,
    maxCount, maxAgeSeconds };
}

export function SecurityExport({ user, csrf, configure }: { user: string; csrf: string; configure: boolean }) {
  const client = useQueryClient();
  const query = useSecurity<Status>(user, path);
  const workspaces = useSecurity<{items: Health[]}>(user, base + '/workspaces');
  const [draft, setDraft] = useState<Input>();
  const [headers, setHeaders] = useState('');
  const [review, setReview] = useState<Review>();
  const [choice, setChoice] = useState<Input['choice']>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [message, setMessage] = useState('');
  const saved = query.data;
  if (!saved) return query.isError ? <Alert color="red">Unable to load export settings.</Alert> : null;
  const input = draft ?? editable(saved);
  const disabled = busy || !configure;
  const changed = input.endpoint !== saved.endpoint;
  const projects = new Map((workspaces.data?.items ?? []).filter(w => w.projectId).map(w => [w.projectId!, w.projectName!]));
  for (const id of input.projects) if (!projects.has(id)) projects.set(id, 'Unavailable project');
  const invalid = !Number.isSafeInteger(input.maxCount) || input.maxCount < 1 ||
    !Number.isSafeInteger(input.maxAgeSeconds) || input.maxAgeSeconds < 1 ||
    (input.enabled && !input.endpoint.startsWith('https://'));
  function update(patch: Partial<Input>) {
    setDraft({ ...input, ...patch });
    setError(''); setMessage('');
  }
  function close() { setReview(undefined); setChoice(undefined); setError(''); }
  async function submit(action: 'test' | 'save' | 'retry') {
    setBusy(true); setError(''); setMessage('');
    try {
      const body: Input = { ...input };
      if (action !== 'retry' && input.authKind === 'headers' && headers) {
        try {
          const values = JSON.parse(headers);
          if (!values || Array.isArray(values) || typeof values !== 'object' ||
            !Object.values(values).length || Object.values(values).some(v => typeof v !== 'string')) throw new Error();
          body.headers = values;
        } catch { setError('Enter a JSON object with header names and string values.'); return; }
      }
      if (review) { body.reviewToken = review.reviewToken; body.choice = choice; }
      const response = await fetch(path + (action === 'save' ? '' : '/' + action), {
        method: action === 'save' ? 'PUT' : 'POST', headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf },
        body: JSON.stringify(action === 'retry' ? { revision: saved!.revision } : body),
      });
      if ([401, 403].includes(response.status)) void client.invalidateQueries({ queryKey: ['session'] });
      if (response.status === 409) {
        const conflict = await response.json();
        setChoice(undefined);
        if (conflict.code === 'review_required') {
          if (review) setError('The queue changed or the confirmation expired. Review the details again.');
          setReview(conflict);
        } else {
          setReview(undefined);
          setError('Settings changed. Reload and enter your changes again.');
        }
        return;
      }
      if (!response.ok) throw new Error();
      if (action === 'save') {
        client.setQueryData(['security', user, path], await response.json());
        close(); setDraft(undefined); setHeaders(''); setMessage('Export settings saved.');
      } else if (action === 'retry') {
        void query.refetch(); setMessage('Retry scheduled. Receiver backoff still applies.');
      } else setMessage('The receiver accepted the synthetic test. Check downstream routing at the collector.');
    } catch {
      setError(action === 'test' ? 'Test failed. Check connectivity, trust and credentials.' :
        'Check the destination, credentials and limits. Queue age must fit within history retention.');
    } finally { setBusy(false); }
  }
  const moving = review?.previousEndpoint !== review?.proposedEndpoint;
  return <Paper id="export" withBorder p="lg" style={{ scrollMarginTop: 90 }}><Stack>
    <Title order={2} size="lg">Export</Title>
    <Text size="sm" c="dimmed">Send matching security events to an external collector. Test the connection before enabling delivery.</Text>
    <Group>
      <Chip checked readOnly color={saved.enabled && !saved.dispatchHeld ? 'green' : 'gray'}>
        {saved.dispatchHeld ? 'Delivery held' : saved.enabled ? 'Delivery enabled' : 'Delivery paused'}
      </Chip>
      <Text>{saved.pendingCount} pending</Text>
      <Button variant="default" disabled={disabled || !saved.enabled || saved.dispatchHeld || !saved.pendingCount}
        onClick={() => submit('retry')}>Retry now</Button>
    </Group>
    <Text size="sm">Capacity losses: {saved.capacityLosses} · Expired: {saved.expiryLosses} · Rejected: {saved.rejectionLosses}</Text>
    {saved.oldestPendingAt && <Text size="sm">Oldest pending age {Math.max(0, Math.floor((Date.now() - Date.parse(saved.oldestPendingAt)) / 1000))} seconds</Text>}
    {!!(saved.capacityLosses || saved.expiryLosses || saved.rejectionLosses) &&
      <Alert color="orange">Some deliveries were lost. Local security history is preserved.</Alert>}
    <Text size="sm">Last success {saved.lastSuccessAt || '—'} · Next retry {saved.nextRetryAt || '—'}</Text>
    {saved.failureCode && <Alert color="orange">{saved.failureCode}</Alert>}
    <Title order={3} size="md" mt="sm">Destination and access</Title>
    <Checkbox label="Enable export" checked={input.enabled} disabled={disabled}
      description="Pausing stops new deliveries and admissions. Pending records still expire."
      onChange={e => update({ enabled: e.currentTarget.checked })} />
    <TextInput label="Endpoint" placeholder="https://collector.example/v1/logs" disabled={disabled}
      value={input.endpoint} onChange={e => {
        setHeaders('');
        update({ endpoint: e.currentTarget.value, bearer: '', certificate: '', privateKey: '', ca: '', clearCA: false });
      }} />
    {changed && saved.endpoint && <Alert>Enter fresh credentials and any private CA for the new destination.</Alert>}
    <NativeSelect label="Authentication" disabled={disabled} value={input.authKind}
      data={[{value:'none', label:'None'}, {value:'bearer',label:'Bearer token'}, {value:'headers',label:'Custom headers'}, {value:'mtls',label:'Mutual TLS'}]}
      onChange={e => { setHeaders(''); update({ authKind: e.currentTarget.value as Input['authKind'], bearer: '', certificate: '', privateKey: '' }); }} />
    {!changed && input.authKind === saved.authKind && saved.credentialConfigured && <>
      <Text size="sm">Credential configured</Text>
      <Text size="sm">Leave the credential fields empty to keep the saved values.</Text>
      {saved.certificateExpiresAt && <Text>{Date.parse(saved.certificateExpiresAt) <= Date.now() ? 'Certificate expired' : 'Certificate expires'} {saved.certificateExpiresAt}</Text>}
    </>}
    {input.authKind === 'bearer' && <PasswordInput label="Bearer token" autoComplete="new-password" disabled={disabled}
      value={input.bearer ?? ''} onChange={e => update({ bearer: e.currentTarget.value })} />}
    {input.authKind === 'headers' && <PasswordInput label="Secret headers (JSON object)" autoComplete="new-password"
      disabled={disabled} value={headers} onChange={e => { setHeaders(e.currentTarget.value); update({}); }} />}
    {input.authKind === 'mtls' && <>
      <Textarea label="Client certificate (PEM)" disabled={disabled} value={input.certificate ?? ''}
        onChange={e => update({ certificate: e.currentTarget.value })} />
      <Textarea label="Private key (PEM)" autoComplete="off" spellCheck={false} disabled={disabled}
        styles={{ input: { WebkitTextSecurity: 'disc' } }} value={input.privateKey ?? ''}
        onChange={e => update({ privateKey: e.currentTarget.value })} />
    </>}
    {saved.caConfigured && !changed && <Checkbox label="Remove configured private CA" checked={!!input.clearCA}
      disabled={disabled} onChange={e => update({ clearCA: e.currentTarget.checked, ca: '' })} />}
    <Textarea label="Private CA (PEM, optional)" disabled={disabled || input.clearCA} value={input.ca ?? ''}
      onChange={e => update({ ca: e.currentTarget.value })} />
    <Title order={3} size="md" mt="sm">Events to send</Title>
    <Text size="sm">Leave a filter empty to include all values. Events must match every selected filter.</Text>
    <SimpleGrid cols={{ base: 1, sm: 2 }}>
    <NativeSelect label="Minimum severity" disabled={disabled} data={['low','medium','high','critical']}
      value={input.minimumSeverity} onChange={e => update({ minimumSeverity: e.currentTarget.value as Input['minimumSeverity'] })} />
    <MultiSelect label="Sources" data={['falco','prempti']} value={input.sources} disabled={disabled}
      onChange={v => update({ sources: v as Input['sources'] })} />
    <MultiSelect label="Projects" data={Array.from(projects, ([value,label]) => ({value,label}))} value={input.projects}
      disabled={disabled} onChange={projects => update({ projects })} />
    <MultiSelect label="Decisions" data={['detected','would_ask','would_block','ask','deny','defer']}
      value={input.decisions} disabled={disabled} onChange={v => update({ decisions: v as Input['decisions'] })} />
    </SimpleGrid>
    <Title order={3} size="md" mt="sm">Delivery limits</Title>
    <SimpleGrid cols={{ base: 1, sm: 2 }}>
    <NumberInput label="Maximum queued occurrences" disabled={disabled} min={1} allowDecimal={false}
      value={input.maxCount || ''} onChange={v => update({ maxCount: Number(v) })} />
    <NumberInput label="Maximum age (seconds)" disabled={disabled} min={1} allowDecimal={false}
      value={input.maxAgeSeconds || ''} onChange={v => update({ maxAgeSeconds: Number(v) })} />
    </SimpleGrid>
    {input.maxAgeSeconds < saved.maxAgeSeconds && <Alert color="orange">Older pending records may expire immediately.</Alert>}
    <Group>
      <Button disabled={disabled || invalid || !draft} onClick={() => submit('save')}>Save export settings</Button>
      <Button variant="default" disabled={disabled || invalid || !input.endpoint} onClick={() => submit('test')}>Test connection</Button>
    </Group>
    {message && <Text role="status">{message}</Text>}
    {error && !review && <Alert color="red">{error}</Alert>}
    <Modal centered size="lg" closeButtonProps={{ 'aria-label': 'Close export dialog' }} opened={!!review} onClose={() => { if (!busy) close(); }} title={moving ? 'Change export destination' : 'Reduce maximum age'}>
      {review && <Stack>
        {error && <Alert color="red">{error}</Alert>}
        <Text>This affects {review.pendingCount} pending deliveries.</Text>
        {moving && <Text style={{overflowWrap:'anywhere'}}>Current destination<br />{review.previousEndpoint}<br /><br />New destination<br />{review.proposedEndpoint}</Text>}
        {!!review.expiringCount && <Alert color="orange">{review.expiringCount} pending records will expire under the new age limit.</Alert>}
        <Text>This change cannot be undone. Local findings remain available.</Text>
        <Radio.Group label="What should happen to pending deliveries?" value={choice ?? ''} onChange={v => setChoice(v as Input['choice'])}>
          {moving ? <Stack>
            <Radio value="transfer" label="Transfer pending records to the new destination" />
            <Radio value="discard" label="Discard pending deliveries permanently" />
          </Stack> : <Radio value="expire" label="Expire the affected records now" />}
        </Radio.Group>
        <Group justify="flex-end">
          <Button variant="default" data-autofocus disabled={busy} onClick={close}>Cancel</Button>
          <Button color={choice && choice !== 'transfer' ? 'red' : undefined} disabled={!choice || busy} onClick={() => submit('save')}>Confirm change</Button>
        </Group>
      </Stack>}
    </Modal>
  </Stack></Paper>;
}
