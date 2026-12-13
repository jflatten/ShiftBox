import { useEffect, useRef, useState } from 'react';
import {
  Button,
  Chip,
  Group,
  Modal,
  CopyButton,
  Radio,
  Alert,
  Divider,
  Paper,
  PasswordInput,
  Stack,
  Stepper,
  Text,
  TextInput,
  Title,
} from '@mantine/core';
import { useMediaQuery } from '@mantine/hooks';
import { useForm } from '@mantine/form';
import { useQuery } from '@tanstack/react-query';
import { APIProblemView } from '../../components/api-problem';
import { openBroker } from '../../lib/login-navigation';
import { brokerAuthorizationURL } from '../../lib/authorization-link';
import { readProblem } from '../../lib/api-problem';
import type { components } from '../../lib/api-types';

const endpoint = '/api/v1/admin/identity/external';
const providers = [
  { value: 'google', label: 'Google Workspace' },
  { value: 'microsoft', label: 'Microsoft Entra' },
  { value: 'oidc', label: 'Generic OpenID Connect' },
];
type Profile = components['schemas']['ExternalIdentityProfile'];
type Kind = Profile['kind'];
type Settings = components['schemas']['ExternalIdentitySettings'] & { active?: Profile & { revision: number } };
type Draft = components['schemas']['ExternalDraftInput'];
type Change = { operation: 'activate' | 'disable'; changeId: string; generation: number; revision: number };

const states = {
  active: 'Active',
  untested: 'Untested',
  testing: 'Testing',
  passed: 'Passed',
  failed: 'Failed',
} as const;

function StateChip({ state }: { state: Profile['testStatus'] }) {
  return (
    <Chip
      checked
      readOnly
      hidden
      icon={false}
      variant="light"
      color={state === 'failed' ? 'red' : state === 'active' || state === 'passed' ? 'green' : 'gray'}
      wrapperProps={{ role: 'status' }}
    >
      {states[state]}
    </Chip>
  );
}

function takeReturnFlag(name: string) {
  const url = new URL(window.location.href);
  if (url.searchParams.get(name) !== '1') return false;
  url.searchParams.delete(name);
  window.history.replaceState(window.history.state, '', url);
  return true;
}

export function ExternalSignIn({ userId, csrfToken }: { userId: string; csrfToken: string }) {
  const compact = useMediaQuery('(max-width: 40em)');
  const storageKey = 'shiftbox:external-change:' + userId;
  const settings = useQuery<Settings>({
    queryKey: ['external-settings', userId],
    queryFn: async ({ signal }) => {
      const result = await fetch(endpoint, { signal, cache: 'no-store' });
      if (!result.ok) throw await readProblem(result);
      return result.json();
    },
  });
  const [change, setChange] = useState<Change>();
  const [message, setMessage] = useState('');
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);
  const [replacing, setReplacing] = useState(false);
  const [editing, setEditing] = useState(false);
  const returned = useRef(false);
  const outcome = useRef<HTMLDivElement>(null);
  const current = settings.data;
  // Activation retains the saved revision for editing, including its masked secret.
  const draft = current?.active && current.active.revision === current.revision ? undefined : current?.draft;
  const configuring = !current?.active || !!draft || replacing;
  const passed = draft?.testStatus === 'passed' && !editing;
  const step = passed ? 2 : draft && !editing ? 1 : 0;

  async function mutate(path: string, method: string, body: unknown, version?: number) {
    const response = await fetch(endpoint + path, {
      method,
      cache: 'no-store',
      headers: {
        'Content-Type': 'application/json',
        'X-CSRF-Token': csrfToken,
        ...(version === undefined ? {} : { 'If-Match': '"' + version + '"' }),
      },
      body: JSON.stringify(body),
    });
    if (!response.ok) throw await readProblem(response);
    return response;
  }

  async function perform(work: () => Promise<void>) {
    if (busy) return;
    setBusy(true);
    setMessage('');
    setError(undefined);
    try {
      await work();
    } catch (failure) {
      setError(failure);
      await settings.refetch();
    } finally {
      setBusy(false);
    }
  }

  useEffect(() => {
    if (!current || returned.current) return;
    returned.current = true;
    if (takeReturnFlag('test')) {
      void perform(async () => {
        await mutate('/test/complete', 'POST', {});
        const saved = await settings.refetch({ throwOnError: true });
        setMessage(
          saved.data?.draft?.testStatus === 'passed'
            ? 'Test sign-in passed.'
            : 'Test sign-in failed. Check the provider configuration and try again.',
        );
      });
      return;
    }
    const verified = takeReturnFlag('verified');
    const raw = window.sessionStorage.getItem(storageKey);
    if (raw && verified) {
      try {
        const item: Change = JSON.parse(raw);
        if (
          item &&
          typeof item.changeId === 'string' &&
          item.changeId &&
          item.generation === current.generation &&
          current.canVerify &&
          ((item.operation === 'activate' &&
            item.revision === current.revision &&
            current.draft?.testStatus === 'passed') ||
            (item.operation === 'disable' && current.active && item.revision === current.active.revision))
        ) {
          setChange(item);
          if (item.operation === 'activate') setMessage('Local sign-in verified. Confirm activation.');
          return;
        }
      } catch {
        /* An interrupted tab may contain an incomplete verification handle. */
      }
    }
    if (verified || raw) {
      window.sessionStorage.removeItem(storageKey);
      setMessage('Verification did not finish for these settings. Verify your local sign-in again.');
    }
  }, [current, storageKey]);
  useEffect(() => {
    if (message || error) outcome.current?.focus();
  }, [message, error]);

  useEffect(() => {
    if (editing) setMessage('');
  }, [editing]);

  async function startTest(revision: number) {
    const response = await mutate('/test', 'POST', {}, revision);
    openBroker(brokerAuthorizationURL((await response.json()).authorizationUrl));
  }

  async function save(value: Draft, test: boolean) {
    if (!current || (test && !current.canVerify)) return;
    await perform(async () => {
      await mutate('/draft', 'PUT', value, current.revision);
      window.sessionStorage.removeItem(storageKey);
      setChange(undefined);
      setReplacing(false);
      setEditing(false);
      const saved = await settings.refetch({ throwOnError: true });
      if (test) {
        // Never launch a different administrator's intervening edit.
        if (!saved.data?.draft || saved.data.revision !== current.revision + 1 || !saved.data.canVerify) {
          setMessage('Settings changed. Review the saved draft before testing.');
          return;
        }
        await startTest(saved.data.revision);
      } else {
        setMessage('Provider draft saved.');
      }
    });
  }
  async function verify(operation: Change['operation']) {
    if (!current?.canVerify || (operation === 'activate' && !passed)) return;
    const revision = operation === 'disable' ? current.active?.revision : current.revision;
    if (revision === undefined) return;
    await perform(async () => {
      const { generation } = current;
      const info = await (await mutate('/verify', 'POST', { operation, generation, revision })).json();
      const location = brokerAuthorizationURL(info.authorizationUrl);
      if (typeof info.changeId !== 'string' || !info.changeId) throw new Error('Missing verification reference');
      window.sessionStorage.setItem(
        storageKey,
        JSON.stringify({ operation, generation, revision, changeId: info.changeId }),
      );
      openBroker(location + '#verify-settings');
    });
  }
  function cancelDisable() {
    setChange(undefined);
    window.sessionStorage.removeItem(storageKey);
  }
  async function confirm(operation: Change['operation']) {
    if (!current?.canVerify || change?.operation !== operation || current.generation !== change.generation) return;
    const revision = operation === 'disable' ? current.active?.revision : current.revision;
    if (revision !== change.revision || (operation === 'activate' && !passed)) return;
    await perform(async () => {
      window.sessionStorage.removeItem(storageKey);
      setChange(undefined);
      setReplacing(false);
      await mutate('/' + operation, 'POST', { changeId: change.changeId, revision }, change.generation);
      await settings.refetch({ throwOnError: true });
      setMessage(operation === 'activate' ? 'External sign-in activated.' : 'External sign-in disabled.');
    });
  }
  return (
    <Paper component="section" aria-labelledby="external-sign-in-heading" withBorder radius="md" p="lg">
      <Stack gap="lg" maw={720}>
        <Title order={2} size="h3" id="external-sign-in-heading">
          External sign-in
        </Title>
        {settings.isPending ? <Text role="status">Loading provider settings…</Text> : null}
        {settings.isError ? (
          <>
            <APIProblemView error={settings.error} />
            <Group>
              <Button onClick={() => void settings.refetch()}>Reload settings</Button>
            </Group>
          </>
        ) : null}
        {current && !settings.isError ? (
          <>
            {current.active ? (
              <Stack component="section" aria-label="Active provider" gap="xs">
                <Group justify="space-between" gap="sm">
                  <Group gap="xs">
                    <Title order={3} size="h4">
                      {current.active.kind === 'microsoft' ? 'Microsoft Entra' :
                        current.active.kind === 'google' ? 'Google Workspace' : current.active.label}
                    </Title>
                    <StateChip state="active" />
                  </Group>
                  {!configuring ? (
                    <Button onClick={() => setReplacing(true)} disabled={busy}>Edit provider</Button>
                  ) : null}
                </Group>
                <Text size="sm">Users can sign in with {current.active.label} or an active local account.</Text>
                <Stack component="dl" gap="sm" m={0} style={{ overflowWrap: 'anywhere' }}>
                  <div>
                    <Text component="dt" size="sm" fw={600}>
                      {current.active.kind === 'google' ? 'Workspace domain' :
                        current.active.kind === 'microsoft' ? 'Tenant ID' : 'Issuer URL'}
                    </Text>
                    <Text component="dd" m={0} size="sm" c="dimmed">
                      {current.active.domain || current.active.tenantId || current.active.issuer}
                    </Text>
                  </div>
                  <div>
                    <Text component="dt" size="sm" fw={600}>Client ID</Text>
                    <Text component="dd" m={0} size="sm" c="dimmed">{current.active.clientId}</Text>
                  </div>
                </Stack>
                <Modal
                  opened={change?.operation === 'disable' && current.generation === change.generation &&
                    current.active.revision === change.revision && current.canVerify}
                  onClose={busy ? () => {} : cancelDisable}
                  withCloseButton={!busy}
                  title="Disable external sign-in?"
                  transitionProps={{ duration: 0 }}
                >
                  <Stack>
                    <Text>
                      Disabling {current.active.label} ends its external sessions and closes their workspace
                      connections. Workspaces keep running. Active local accounts can still sign in.
                    </Text>
                    <Group justify="flex-end">
                      <Button variant="default" data-autofocus onClick={cancelDisable} disabled={busy}>
                        Cancel
                      </Button>
                      <Button color="red" onClick={() => void confirm('disable')} loading={busy}>
                        Disable external sign-in
                      </Button>
                    </Group>
                  </Stack>
                </Modal>
              </Stack>
            ) : (
              <Text size="sm">Local sign-in is available. Activate a provider to add external sign-in.</Text>
            )}
            <Stack gap={4}>
              <Group justify="space-between" gap="xs">
                <Text fw={600} size="sm">Callback URL</Text>
                <CopyButton value={current.callbackUrl}>
                  {({ copied, copy }) => (
                    <Button variant="subtle" size="compact-sm" onClick={copy}>
                      {copied ? 'Copied' : 'Copy callback URL'}
                    </Button>
                  )}
                </CopyButton>
              </Group>
              <Text size="sm" style={{ overflowWrap: 'anywhere' }}>{current.callbackUrl}</Text>
              {configuring ? <Text size="sm" c="dimmed">Register this URL as the redirect URI in your provider’s application.</Text> : null}
            </Stack>
            {configuring ? (
              <>
                <Divider />
                {current.active ? (
                  <Stack gap={4}>
                    <Title order={3} size="h4">{draft ? 'Pending changes' : 'Edit provider'}</Title>
                    <Text size="sm" c="dimmed">{current.active.label} stays active until you test and confirm the changes.</Text>
                  </Stack>
                ) : null}
                {!current.active && current.canVerify ? (
                  <Stepper active={step} size="xs" allowNextStepsSelect={false} orientation={compact ? 'vertical' : 'horizontal'}>
                    <Stepper.Step label="Configure" aria-label="Step 1, configure provider" aria-current={step === 0 ? 'step' : undefined} />
                    <Stepper.Step label="Test sign-in" aria-label="Step 2, test sign-in" aria-current={step === 1 ? 'step' : undefined} />
                    <Stepper.Step label="Activate" aria-label="Step 3, activate provider" aria-current={step === 2 ? 'step' : undefined} />
                  </Stepper>
                ) : current.canVerify ? null : (
                  <Text size="sm">Sign in with a local administrator account to test and activate a provider.</Text>
                )}
              </>
            ) : null}
            <div ref={outcome} tabIndex={-1} role="status" hidden={!message && !error}>
              {message}
              {error ? <APIProblemView error={error} /> : null}
            </div>
            {draft && !editing ? (
              <Stack gap="sm">
                <Group gap="sm">
                  <Text fw={600}>Draft status</Text>
                  <StateChip state={draft.testStatus} />
                  {draft.testAccount ? <Text size="sm">Tested account: <strong>{draft.testAccount}</strong></Text> : null}
                </Group>
                {draft.testStatus === 'failed' ? (
                  <Alert color="red" role="alert">
                    Check the callback registration, client credentials, and account eligibility, then test again.
                  </Alert>
                ) : null}
                {current.active && passed ? (
                  <Alert color="yellow">
                    Replacing {current.active.label} with {draft.label} ends its external sessions and closes their
                    workspace connections. Memberships, grants, and workspaces are preserved.
                  </Alert>
                ) : null}
                {current.canVerify ? (
                  <Group gap="xs">
                    {passed && change?.operation === 'activate' && current.revision === change.revision &&
                      current.generation === change.generation ? (
                      <Button color={current.active ? 'red' : undefined} onClick={() => void confirm('activate')} disabled={busy}>
                        {current.active ? 'Replace provider' : 'Activate provider'}
                      </Button>
                    ) : passed ? (
                      <Button onClick={() => void verify('activate')} disabled={busy}>Verify local sign-in</Button>
                    ) : null}
                    <Button variant={passed ? 'subtle' : 'filled'} onClick={() => void perform(() => startTest(current.revision))}
                      disabled={busy}>Test sign-in</Button>
                  </Group>
                ) : null}
              </Stack>
            ) : null}
            {configuring ? (
              <ProviderForm
                key={current.revision + '/' + current.generation}
                profile={current.draft ?? current.active}
                savedSecret={!!current.draft?.hasSecret}
                canVerify={current.canVerify}
                busy={busy}
                save={save}
                cancel={replacing ? () => { setReplacing(false); setEditing(false); } : undefined}
                onEdit={setEditing}
              />
            ) : null}
            {current.active && !replacing ? (
              <>
                <Divider />
                <Group justify="space-between" gap="sm">
                  <Text size="sm" c="dimmed" flex="1 1 16rem">
                    {current.canVerify
                      ? 'To disable external sign-in, verify your local administrator account and confirm.'
                      : 'Sign in locally as an administrator to disable this provider.'}
                  </Text>
                  {current.canVerify ? (
                    <Button color="red" variant="outline" onClick={() => void verify('disable')}
                      disabled={busy || editing}>Disable provider</Button>
                  ) : null}
                </Group>
              </>
            ) : null}
          </>
        ) : null}
      </Stack>
    </Paper>
  );
}

function ProviderForm({
  profile,
  savedSecret,
  canVerify,
  cancel,
  busy,
  save,
  onEdit,
}: {
  profile?: Profile;
  savedSecret: boolean;
  canVerify: boolean;
  cancel?: () => void;
  busy: boolean;
  save: (value: Draft, test: boolean) => Promise<void>;
  onEdit: (dirty: boolean) => void;
}) {
  const form = useForm({
    initialValues: {
      kind: profile?.kind ?? 'google',
      label: profile?.label ?? '',
      issuer: profile?.issuer ?? '',
      domain: profile?.domain ?? '',
      tenantId: profile?.tenantId ?? '',
      clientId: profile?.clientId ?? '',
      secret: '',
    },

    validate: {
      label: (v, f) => (f.kind === 'oidc' && !v.trim() ? 'Enter a name for the sign-in button.' : null),
      issuer: (v, f) => (f.kind === 'oidc' && !/^https:\/\//.test(v.trim()) ? 'Enter the HTTPS issuer URL.' : null),
      domain: (v, f) => (f.kind === 'google' && !v.trim() ? 'Enter your Google Workspace domain.' : null),
      tenantId: (v, f) => (f.kind === 'microsoft' && !v.trim() ? 'Enter your Entra tenant ID.' : null),
      clientId: (v) => (!v.trim() ? 'Enter the client ID.' : null),
      secret: (v, f) => (!v && !canRetain(f) ? 'Enter a client secret for this registration.' : null),
    },
  });
  const dirty = form.isDirty();
  useEffect(() => {
    onEdit(dirty);
  }, [dirty, onEdit]);
  function canRetain(values: { kind: Kind; issuer: string; tenantId: string; clientId: string }) {
    return (
      savedSecret &&
      profile?.kind === values.kind &&
      profile.clientId === values.clientId.trim() &&
      (values.kind !== 'oidc' || profile.issuer === values.issuer.trim()) &&
      (values.kind !== 'microsoft' || profile.tenantId.toLowerCase() === values.tenantId.trim().toLowerCase())
    );
  }
  const kind = form.values.kind;
  return (
    <form
      noValidate
      onSubmit={form.onSubmit(
        (values, event) =>
          save({
            kind,
            label: kind === 'oidc' ? values.label.trim() : kind === 'google' ? 'Google' : 'Microsoft',
            domain: kind === 'google' ? values.domain.trim() : '',
            tenantId: kind === 'microsoft' ? values.tenantId.trim() : '',
            issuer: kind === 'oidc' ? values.issuer.trim() : '',
            clientId: values.clientId.trim(),
            retainSecret: !!canRetain(values) && !values.secret,
            ...(values.secret ? { clientSecret: values.secret } : {}),
          }, (event?.nativeEvent as SubmitEvent)?.submitter?.getAttribute('value') === 'test'),
        (errors) => form.getInputNode(Object.keys(errors)[0])?.focus(),
      )}
    >
      <Stack gap="md" maw={600}>
        <Radio.Group label="Provider type" {...form.getInputProps('kind')}>
          <Group mt="xs" gap="md">
            {providers.map(provider => <Radio key={provider.value} {...provider} />)}
          </Group>
        </Radio.Group>
        {kind === 'google' ? (
          <TextInput label="Workspace domain" description="Only accounts in this domain can sign in." withAsterisk={false} required {...form.getInputProps('domain')} />
        ) : null}
        {kind === 'microsoft' ? (
          <TextInput label="Tenant ID" description="Use the directory ID of your Microsoft Entra tenant." withAsterisk={false} required {...form.getInputProps('tenantId')} />
        ) : null}
        {kind === 'oidc' ? (
          <>
            <TextInput label="Provider name" withAsterisk={false} required {...form.getInputProps('label')} />
            <TextInput
              label="Issuer URL"
              description="The provider must return a verified email in its ID token."
              withAsterisk={false}
              required
              {...form.getInputProps('issuer')}
            />
          </>
        ) : null}
        <TextInput label="Client ID" withAsterisk={false} required {...form.getInputProps('clientId')} />
        <PasswordInput
          label="Client secret"
          autoComplete="new-password"
          withAsterisk={false}
          required={!canRetain(form.values)}
          description={canRetain(form.values) ? 'A secret is saved. Leave blank to keep it.' :
            profile ? 'Enter the client secret for this registration.' : undefined}
          {...form.getInputProps('secret')}
        />
        {dirty ? <Text role="status" size="sm">You have unsaved changes.</Text> : null}
        {dirty || !profile || cancel ? (
          <Group gap="xs">
            {canVerify ? (
              <Button type="submit" value="test" disabled={busy || (!!profile && !dirty)}>Save and test sign-in</Button>
            ) : null}
            <Button type="submit" variant={canVerify ? 'default' : 'filled'} disabled={busy || (!!profile && !dirty)}>
              Save draft
            </Button>
            {cancel || dirty ? (
              <Button type="button" variant="subtle" disabled={busy} onClick={cancel ?? (() => form.reset())}>
                {cancel ? 'Cancel' : 'Discard changes'}
              </Button>
            ) : null}
          </Group>
        ) : null}
      </Stack>
    </form>
  );
}
