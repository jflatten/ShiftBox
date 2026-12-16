import { RuleInspector } from './rule-inspector';
import { MetadataBrowser } from './metadata';
import { useState } from 'react';
import { Select, Alert, MultiSelect, Button, Group, NativeSelect, Paper, PasswordInput, SimpleGrid, Stack, Stepper, Text, TextInput, Title } from '@mantine/core';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import type { components } from '../../lib/api-types';
import { readProblem } from '../../lib/api-problem';
import { RuleReview } from './rule-review';
import { State } from './agent-timeline';
import { base, type Settings, useSecurity } from './queries';

type Models = components['schemas'];
type Catalog = Models['SecurityCatalog'];
type Review = Models['SecurityReview'];
type Policy = Models['SecurityPolicy'];
type Props = { user: string; csrf: string; configure: boolean };

async function submit<T>(path: string, csrf: string, input: unknown, method = 'PUT'): Promise<T> {
  const response = await fetch(base + path, { method, headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf }, body: JSON.stringify(input) });
  if (!response.ok) {
    const { problem } = await readProblem(response);
    throw new Error([problem.title, problem.fields?.ruleId, problem.fields?.reason].filter(Boolean).join(' · '));
  }
  return response.json();
}

function Repository({ settings, user, csrf, configure }: Props & { settings: Settings }) {
  const client = useQueryClient();
  const [url, setUrl] = useState(settings.repository ?? '');
  const [auth, setAuth] = useState(settings.repositoryAuth ?? 'none');
  const [token, setToken] = useState('');
  const save = useMutation({
    mutationFn: () => submit<Settings>('/settings', csrf, {
      revision: settings.revision, historyDays: settings.historyDays, criticalNotices: settings.criticalNotices,
      repository: url.trim(), repositoryAuth: auth, ...(auth === 'manual' && token ? { repositoryCredential: token } : {}),
    }),
    onSuccess: value => {
      setToken('');
      client.setQueryData(['security', user, base + '/settings'], value);
      void client.invalidateQueries({ queryKey: ['security', user] });
    },
  });
  const disabled = !configure || save.isPending;
  const provider = auth === 'github_app' ? 'github.com' : auth === 'bitbucket' ? 'bitbucket.org' : '';
  const wrongHost = provider && !url.trim().startsWith('https://' + provider + '/');
  const unavailable = auth === 'github_app' && !settings.githubAppAvailable || auth === 'bitbucket' && !settings.bitbucketConfigured;
  return <Paper id="repository" withBorder p="lg" style={{ scrollMarginTop: 90 }}><Stack gap="sm">
    <Title order={2} size="lg">Rules repository</Title>
    <Text size="sm">All projects use this repository. Clear selected versions before changing the URL.</Text>
    <SimpleGrid cols={{ base: 1, md: 2 }}>
      <TextInput label="Repository URL" error={wrongHost ? 'Use an HTTPS repository on ' + provider : undefined}
        placeholder={'https://' + (provider || 'github.com') + '/owner/rules.git'} value={url} disabled={disabled} onChange={e => { setUrl(e.currentTarget.value); setToken(''); }} />
      <NativeSelect label="Authentication" value={auth} disabled={disabled} onChange={e => { setAuth(e.currentTarget.value as typeof auth); setToken(''); }}>
        <option value="none">Public repository</option>
        <option value="github_app" disabled={!settings.githubAppAvailable}>ShiftBox GitHub App</option>
        <option value="bitbucket" disabled={!settings.bitbucketConfigured}>Bitbucket Cloud</option>
        <option value="manual">Manual credential</option>
      </NativeSelect>
    </SimpleGrid>
    {auth === 'manual' && <PasswordInput label="Read-only token" autoComplete="new-password" disabled={disabled} value={token}
      placeholder={settings.credentialConfigured && url === settings.repository ? 'Leave blank to keep the saved token' : 'Enter a repository token'}
      onChange={e => setToken(e.currentTarget.value)} />}
    {auth === 'bitbucket' && <Text size="sm">Use your linked Bitbucket Cloud account to read the rules. Saved versions remain available offline.</Text>}
    {unavailable && <Alert color="yellow">Configure the selected integration before saving.</Alert>}
    {auth === 'github_app' && <Text size="sm">Grant the installed app access to this repository. The controller requests read access to its contents only.</Text>}
    <Group><Button variant="default" disabled={disabled || !!wrongHost || unavailable} loading={save.isPending} onClick={() => save.mutate()}>Save repository</Button>
      {settings.repository && <State value="configured" />}</Group>
    {save.error && <Alert color="red">{save.error.message}</Alert>}
  </Stack></Paper>;
}

export function Rulesets(props: Props) {
  const [project, setProject] = useState('');
  const settings = useSecurity<Settings>(props.user, base + '/settings');
  const catalog = useSecurity<Catalog>(props.user, base + '/rulesets');
  const path = '/policy/' + (project ? 'projects/' + project : 'global');
  const policy = useSecurity<Policy>(props.user, base + path);
  const global = useSecurity<Policy>(props.user, base + '/policy/global');
  if (!settings.data) return settings.isError ? <Alert color="red">Repository settings unavailable.</Alert> : <Text>Loading settings…</Text>;
  return <Stack maw={960}>
    <Group justify="space-between">
      <Title order={2} size="lg">Policy by project</Title>
      <Group gap="xs">
        {catalog.data?.metadataCatalog && <MetadataBrowser catalog={catalog.data.metadataCatalog} />}
        <Button component="a" variant="subtle" href="#repository">Manage repository</Button>
      </Group>
    </Group>
    <Text size="sm">Set a default for all projects or choose one project to override its mode or version.</Text>
    {!settings.data.repository && <Repository {...props} settings={settings.data} key={settings.data.revision} />}
    {catalog.isError || policy.isError || global.isError ? <Alert color="red">Policy unavailable. Reload to retry.</Alert> :
      catalog.data && policy.data && global.data ? <>
        {catalog.data.offline && <Alert color="yellow">Git unavailable. Check repository access. Saved versions remain available.</Alert>}
        <NativeSelect maw={440} label="Scope" value={project} onChange={e => setProject(e.currentTarget.value)}>
          <option value="">All projects</option>
          {catalog.data.projects.map(p => <option key={p.id} value={p.id}>{p.name}</option>)}
        </NativeSelect>
        <Editor {...props} key={path + ':' + policy.data.revision + ':' + settings.data.revision} path={path} project={project} catalog={catalog.data} policy={policy.data} global={global.data} />
      </> : <Text>Loading available versions…</Text>}
    {settings.data.repository && <Repository {...props} settings={settings.data} key={settings.data.revision} />}
  </Stack>;
}

function order(paths?: string[]) {
  return paths?.map((path, index) => paths.length === 1 ? path : (index + 1) + '. ' + path).join(' · ');
}

function OrderedFiles({ source, files, value, update, busy }: {
  source: string; files: string[]; value: string[]; update: (paths: string[]) => void; busy: boolean;
}) {
  function move(from: number, to: number) {
    const next = [...value];
    next.splice(to, 0, ...next.splice(from, 1));
    update(next);
  }
  return <Stack gap="xs" style={{ minWidth: 0 }}>
    <MultiSelect label={source + ' rules files'} data={files} searchable clearable disabled={busy}
      value={value} onChange={update} placeholder={value.length ? undefined : 'Search YAML files'}
      nothingFoundMessage="No matching YAML file" styles={{ option: { overflowWrap: 'anywhere' } }} />
    {value.length > 1 && <Stack gap={4} aria-live="polite">
      <Text size="xs" fw={600}>{source} load order</Text>
      {value.map((path, i) => <Group key={path} gap="xs" wrap="nowrap">
        <Text size="sm" style={{ flex: 1, minWidth: 0, overflowWrap: 'anywhere' }}>{i + 1}. {path}</Text>
        <Button variant="default" size="compact-xs" aria-label={'Move ' + path + ' up'}
          disabled={busy || i === 0} onClick={() => move(i, i - 1)}>Up</Button>
        <Button variant="default" size="compact-xs" aria-label={'Move ' + path + ' down'}
          disabled={busy || i === value.length - 1} onClick={() => move(i, i + 1)}>Down</Button>
      </Group>)}
    </Stack>}
  </Stack>;
}

function Paths({ pin }: { pin: Models['SecurityPin'] }) {
  return <Stack gap={0} style={{ overflowWrap: 'anywhere' }}>
    <Text size="sm">Falco · {order(pin.falcoPaths)}</Text>
    <Text size="sm">Prempti · {order(pin.premptiPaths)}</Text>
  </Stack>;
}

function Editor({ user, csrf, configure, catalog, policy, project, path, global }: Props & {
  catalog: Catalog; policy: Policy; project: string; path: string; global: Policy;
}) {
  const client = useQueryClient();
  const pins = catalog.snapshots;
  const pin = (id?: string | null) => pins.find(v => v.id === id);
  const choices = [...pins, ...catalog.items.filter(v => !pins.some(p => p.commit === v.commit && p.label === v.label))];
  const [mode, setMode] = useState(policy.mode ?? '');
  // Different refs can name one commit, and a single tag may move between reviews.
  const key = (v?: Models['SecurityPin']) => v ? v.id ?? v.label + ':' + v.commit : '';
  const [version, setVersion] = useState(key(pin(policy.snapshotId)));
  const [step, setStep] = useState(0);
  const selected = choices.find(v => key(v) === version);
  const commit = selected?.commit;
  const chosen = version ? selected : project ? pin(global.effectiveSnapshotId) : undefined;
  const [replace, setReplace] = useState(false);
  const [falco, setFalco] = useState<string[]>([]);
  const [prempti, setPrempti] = useState<string[]>([]);
  const pick = !!selected && (!selected.id || replace);
  const listing = useSecurity<Catalog>(user, base + '/rulesets?commit=' + encodeURIComponent(commit ?? ''), pick && step === 0);
  const files = listing.data?.files ?? [];
  const falcoPaths = pick ? falco : chosen?.falcoPaths;
  const premptiPaths = pick ? prempti : chosen?.premptiPaths;
  const native = pick || !!falcoPaths?.length;
  const missing = pick && (listing.isError || listing.data?.offline || !falco.length || !prempti.length ||
    [...falco, ...prempti].some(file => !files.includes(file)) || falco.some(file => prempti.includes(file)));
  function changeFiles(other: boolean) {
    setReplace(other);
    setFalco(other ? selected?.falcoPaths ?? [] : []);
    setPrempti(other ? selected?.premptiPaths ?? [] : []);
    review.reset();
  }
  const scope = catalog.projects.find(p => p.id === project)?.name ?? 'All projects';
  const [reviewOpen, setReviewOpen] = useState(false);
  // Repository text belongs only to this inspection, never to the shared policy cache.
  const inspection = useMutation({
    gcTime: 0,
    mutationFn: (input: Models['SecuritySelection']) => submit<Models['SecurityInspection']>('/rulesets/inspect', csrf, input, 'POST'),
  });
  const review = useMutation({
    mutationFn: async () => chosen ? submit<Review>('/rulesets/validate', csrf, {
      revision: policy.revision, projectId: project, label: chosen.label, commit: chosen.commit, falcoPaths, premptiPaths,
    }, 'POST') : null,
    onSuccess: () => setStep(1),
  });
  const save = useMutation({
    mutationFn: (reset: boolean) => submit<Policy>(path, csrf, {
      revision: policy.revision, mode: reset ? null : mode || null,
      snapshotId: reset || !commit ? null : review.data?.snapshot.id,
    }),
    onSuccess: async () => { await client.invalidateQueries({ queryKey: ['security', user] }); },
  });
  const saved = pin(policy.effectiveSnapshotId);
  const reviewed = review.data?.snapshot;
  const rollback = !!saved && !!reviewed && pins.some(p => p.id === reviewed.id) && pins.indexOf(saved) > pins.findIndex(p => p.id === reviewed.id);
  const busy = !configure || save.isPending || review.isPending || inspection.isPending;
  const options = choices.map(v => ({
    value: key(v),
    label: v.label + ' · ' + v.commit.slice(0, 12) + (v.id === saved?.id && v.id ? ' · Current' : ''),
    pin: v,
  }));
  const effective = mode || global.effectiveMode;
  return <Paper withBorder p="md"><Stack>
    <Group gap="sm"><Title order={2} size="lg">Effective policy</Title><State value={policy.effectiveMode} />
        <Text size="sm">{policy.pending} pending</Text>
    </Group>
    <Stack gap={4} style={{ overflowWrap: 'anywhere' }}>
      <Text fw={600} size="sm">{saved ? saved.label + ' · ' + saved.commit : 'No version selected'}</Text>
      <Text size="sm" c="dimmed">Mode from {policy.modeSource} · Version from {policy.snapshotSource}</Text>
      {!!saved?.falcoPaths?.length && <Paths pin={saved} />}
    </Stack>
    {reviewOpen && review.data && <RuleReview review={review.data} mode={effective} close={() => setReviewOpen(false)} />}
    <Title order={3} size="md" mt="sm">Change policy</Title>
    <Stepper active={step} size="xs" allowNextStepsSelect={false}>
      <Stepper.Step label="Select" />
      <Stepper.Step label="Validate" />
      <Stepper.Step label="Confirm" />
    </Stepper>
    {step === 0 ? <>
      <Group align="end" gap="sm">
        <NativeSelect style={{ flex: '1 1 10rem' }} label="Mode" value={mode} disabled={busy} onChange={e => setMode(e.currentTarget.value)}>
          {project && <option value="">Inherit global mode</option>}
          <option value="off">Off</option><option value="monitor">Monitor</option><option value="enforce">Enforce</option>
        </NativeSelect>
        <Group gap="xs" align="end" wrap="nowrap" style={{ flex: '3 1 24rem', minWidth: 0 }}>
          <Select style={{ flex: 1, minWidth: 0 }} label="Version" onFocus={event => event.currentTarget.select()} searchable allowDeselect={false} disabled={busy} value={version || 'none'}
            onChange={value => { setVersion(value === 'none' ? '' : value ?? ''); changeFiles(false); }}
            nothingFoundMessage="No matching versions" placeholder="Search by ref, commit or file"
            data={[{ value: 'none', label: project ? 'Inherit global version' : 'No version' },
              ...options.map(({ value, label }) => ({ value, label }))]}
            filter={({ options: items, search }) => items.filter(item => {
              const term = search.toLowerCase().trim();
              if (!term || !('value' in item)) return true;
              const v = options.find(o => o.value === item.value)?.pin;
              return [item.label, v?.commit, ...v?.falcoPaths ?? [], ...v?.premptiPaths ?? []].join(' ').toLowerCase().includes(term);
            })}
            renderOption={({ option }) => {
              const pin = options.find(o => o.value === option.value)?.pin;
              return <Stack gap={2} style={{ overflowWrap: 'anywhere', minWidth: 0 }}>
                <Text size="sm" fw={600}>{option.label}</Text>
                {pin && <Text size="xs" c="dimmed">{pin.id ? 'Saved' : 'Repository'}{pin.falcoPaths?.length
                  ? ' · ' + [...pin.falcoPaths, ...pin.premptiPaths ?? []].join(' · ') : !pin.id ? ' · Choose YAML files' : ''}</Text>}
              </Stack>;
            }} />
          <Button variant="default" aria-haspopup="dialog" disabled={busy || !chosen || missing}
            onClick={() => chosen && inspection.mutate({ revision: policy.revision, projectId: project,
              label: chosen.label, commit: chosen.commit, falcoPaths, premptiPaths })}>Inspect</Button>
        </Group>
      </Group>
      {chosen && !inspection.isIdle && <RuleInspector version={chosen} rules={inspection.data?.rules}
        error={inspection.error} close={inspection.reset} />}
      {selected?.id && <Group>
        {!!selected.falcoPaths?.length && selected.id !== saved?.id && !replace && <Paths pin={selected} />}
        <Button variant="subtle" size="xs" disabled={busy || !!catalog.offline}
          onClick={() => changeFiles(!replace)}>{replace ? 'Use saved version' : 'Choose other files'}</Button>
      </Group>}
      {pick && (listing.isError || listing.data?.offline ? <Alert color="red" title="Cannot load rules files">
        Check repository access and the selected commit. <Button variant="subtle" onClick={() => void listing.refetch()}>Retry</Button>
      </Alert> : listing.isPending ? <Text role="status">Loading YAML files…</Text>
        : files.length < 2 ? <Alert color="yellow">This commit contains fewer than two YAML files. Choose another version.</Alert>
          : <Stack gap="xs">
            <Text size="sm">Select at least one YAML file per sensor to inspect the rules. Files load in the order shown.</Text>
            <SimpleGrid cols={{ base: 1, sm: 2 }}>
              <OrderedFiles source="Falco" key={version + ':falco'} files={files.filter(file => !prempti.includes(file))}
                value={falco} update={setFalco} busy={busy} />
              <OrderedFiles source="Prempti" key={version + ':prempti'} files={files.filter(file => !falco.includes(file))}
                value={prempti} update={setPrempti} busy={busy} />
            </SimpleGrid>
          </Stack>)}
      <Text size="sm">{native ? effective === 'enforce' ?
          'Prempti blocks deny matches and requests approval for ask matches. Deny takes precedence. Other requests defer to Claude. An unavailable decision blocks a covered request. Falco only detects. Check Workspaces for partial coverage.' :
          'Monitor records native rule matches without blocking tools. Off retains the files and disables both sensors.' :
          'Off disables both sensors and can retain a version. Monitor records decisions. Enforce can deny a request or ask for approval.'}</Text>
      <Group><Button loading={review.isPending} disabled={busy || missing || (!!version && !selected) || (!chosen && effective !== 'off')} onClick={() => review.mutate()}>Validate selection</Button>
        {project && <Button variant="default" disabled={busy} onClick={() => save.mutate(true)}>Restore inheritance</Button>}</Group>
    </> : <>
      <Group><Text fw={600}>{scope}</Text><State value={effective} /></Group>
      {review.data ? <>
        <Text style={{ overflowWrap: 'anywhere' }}>{chosen?.label} · {review.data.snapshot.commit}</Text>
        {chosen?.label !== review.data.snapshot.label && <Text size="sm">First reviewed as {review.data.snapshot.label}</Text>}
        <Text>{review.data.affected} workspaces in scope{!native && ' · Supported actions include deny and ask'}</Text>
        {native && <Text size="sm">Each guest checks engine and plugin compatibility before applying the selected files. Check Workspaces for actual coverage.</Text>}
        {native && <Paths pin={review.data.snapshot} />}
        <Group>
          {(['falco', 'prempti'] as const).map(source => {
            const rules = review.data?.snapshot.manifest[source] ?? [];
            return <Text key={source} size="sm">{source === 'falco' ? 'Falco' : 'Prempti'} · {rules.length} rules · {rules.filter(r => r.disabled).length} disabled</Text>;
          })}
          <Button variant="default" onClick={() => setReviewOpen(true)}>Review rules</Button>
        </Group>
      </> : <Text>Both sensors will be disabled without a selected version.</Text>}
      <Group><Button variant="default" disabled={busy} onClick={() => setStep(step - 1)}>Back</Button>
        {step === 1 ? <Button onClick={() => setStep(2)}>Continue</Button> :
          <Button disabled={busy} onClick={() => save.mutate(false)}>{rollback ? 'Roll back' : 'Activate'}</Button>}</Group>
    </>}
    {(review.error || save.error) && <Alert color="red">{(review.error ?? save.error)?.message}</Alert>}
  </Stack></Paper>;
}
