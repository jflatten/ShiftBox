'use client';

import { useEffect, useState } from 'react';
import { Alert, Button, Group, NativeSelect, Paper, SimpleGrid, Stack, Tabs, Text, TextInput, Title } from '@mantine/core';
import { Activity, Metrics } from './activity';
import styles from './security.module.css';
import { ShiftBoxShell } from '../../components/app-shell';
import { useSession } from '../../lib/use-session';
import { Alerts, Detail, label } from './alerts';
import { base, useSecurity, useUpdates, type Health, type Page } from './queries';
import { Rulesets } from './rulesets';
import { Coverage } from './workspaces';
import { SecuritySettings } from './settings';

export function Security() {
  const { session, error, isPending } = useSession();
  const allowed = session?.role === 'administrator' && session.mode === 'normal' &&
    session.installationState === 'active' && session.permissions.includes('security.read');
  return <ShiftBoxShell session={session} alerts={[]} error={error ?? undefined}>
    {allowed ? <Dashboard key={session.user.id} user={session.user.id} csrf={session.csrfToken}
      review={session.permissions.includes('security.review')} configure={session.permissions.includes('security.configure')} /> :
      <Text>{isPending ? 'Loading security…' : 'Administrator access required.'}</Text>}
  </ShiftBoxShell>;
}

const filters = {
  severity: ['critical', 'high', 'medium', 'low'], source: ['falco', 'prempti'],
  kind: ['runtime', 'request', 'decision', 'outcome'],
  decision: ['detected', 'deny', 'ask', 'would_block', 'would_ask'],
  state: ['open', 'under_review', 'resolved'],
};

function Dashboard({ user, csrf, configure, review }: { review: boolean; user: string; csrf: string; configure: boolean }) {
  const [tab, setTab] = useState<string | null>('Overview');
  const [expanded, setExpanded] = useState(false);
  const [selected, setSelected] = useState('');
  const [values, setValues] = useState<Record<string, string>>({});
  const [coverage, setCoverage] = useState('');
  const [rollout, setRollout] = useState('');
  const [cursor, setCursor] = useState('');
  const [paused, setPaused] = useState<Page>();
  const [snapshot, setSnapshot] = useState('');
  const offline = useUpdates(user, !!paused);
  const [ready, setReady] = useState(false);
  useEffect(() => {
    const search = new URLSearchParams(window.location.search);
    const id = search.get('finding');
    const view = search.get('tab');
    if (view && ['Workspaces', 'Alerts', 'Settings', 'Rulesets'].includes(view)) setTab(view);
    setRollout(search.get('rollout') || '');
    setCoverage(search.get('coverage') || '');
    setValues({ projectId: search.get('projectId') || '', workspaceId: search.get('workspaceId') || '' });
    if (id) { setSelected(id); setTab('Alerts'); }
    setReady(true);
  }, []);
  useEffect(() => {
    if (!ready) return;
    const url = new URL(window.location.href);
    const fields = { tab: tab === 'Overview' ? '' : tab, finding: tab === 'Alerts' ? selected : '',
      rollout: tab === 'Workspaces' ? rollout : '', coverage: tab === 'Workspaces' ? coverage : '',
      projectId: values.projectId, workspaceId: values.workspaceId };
    for (const [key, value] of Object.entries(fields)) {
      if (value) url.searchParams.set(key, value);
      else url.searchParams.delete(key);
    }
    window.history.replaceState(window.history.state, '', url);
  }, [ready, tab, rollout, coverage, values, selected]);
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(values)) {
    if (value) params.set(key, ['from', 'to'].includes(key) ? new Date(value).toISOString() : value);
  }
  const query = params.toString();
  const summary = useSecurity<Page>(user, base + '/overview?' + query);
  const listParams = new URLSearchParams(params);
  if (cursor || snapshot) listParams.set('cursor', cursor || snapshot);
  const list = useSecurity<Page>(user, base + '/findings?' + listParams, tab === 'Alerts' && !paused);
  const workspaces = useSecurity<{ items: Health[] }>(user, base + '/workspaces');
  const rows = workspaces.data?.items ?? summary.data?.workspaces ?? [];
  const result = tab === 'Alerts' ? list : summary;
  const data = paused || result.data;
  const incoming = Math.max(0, (summary.data?.occurrenceCount ?? 0) - (paused?.occurrenceCount ?? 0));
  function reset() { setCursor(''); setSnapshot(''); setSelected(''); setPaused(undefined); }
  function change(key: string, value: string) {
    reset();
    setValues({ ...values, [key]: value, ...(key === 'projectId' ? { workspaceId: '' } : {}) });
  }
  function drill(blocked = false, id = '') {
    reset();
    setSnapshot(data?.snapshot ?? '');
    if (blocked) setValues({ ...values, decision: 'deny' });
    setSelected(id);
    setTab('Alerts');
  }
  const projects = new Map(rows.filter(row => row.projectId).map(row => [row.projectId!, row.projectName!]));
  const visible = rows.filter(row => (!values.projectId || row.projectId === values.projectId) && (!values.workspaceId || row.id === values.workspaceId));
  const healthStates = ['healthy', 'ready', 'unverified', 'unavailable', 'degraded', 'inactive', 'disabled'];
  const rolloutStates = ['current', 'updating', 'failed', 'offline'];
  const partial = visible.filter(w => w.agentRulesPartial).length;
  function matchesHealth(w: Health, key: string) {
    return key === 'partial' ? w.agentRulesPartial : w.agentStatus === key || w.runtimeStatus === key;
  }
  function openBreakdown(title: string, name: string) {
    const field = { Severity: 'severity', Source: 'source', 'Review state': 'state' }[title];
    if (field) setValues({ ...values, [field]: name });
    else {
      const day = Date.parse(name + 'T00:00:00Z');
      const from = Math.max(day, Date.parse(values.from) || day);
      const to = Math.min(day + 86400000, Date.parse(values.to) || day + 86400000);
      const local = (stamp: number) => new Date(stamp - new Date(stamp).getTimezoneOffset() * 60000).toISOString().slice(0, 16);
      setValues({ ...values, from: local(from), to: local(to) });
    }
    drill();
  }
  const workspaceView = tab === 'Workspaces';
  const active = Object.entries(workspaceView ? { projectId: values.projectId, workspaceId: values.workspaceId, coverage, rollout } : values)
    .filter(([, value]) => value);
  function describe(key: string, value: string) {
    if (key === 'coverage' && value === 'partial') return 'Partial Prempti coverage';
    if (key === 'projectId') return projects.get(value) || 'Selected project';
    if (key === 'workspaceId') return rows.find(row => row.id === value)?.name || 'Selected workspace';
    if (key === 'from' || key === 'to') return label(key) + ' ' + new Date(value).toLocaleString();
    return label(value);
  }
  function closeDetails() {
    const trigger = document.querySelector<HTMLButtonElement>('#alert-queue button[aria-current="true"]');
    setSelected('');
    (trigger || document.getElementById('alert-queue'))?.focus();
  }
  return <Stack className={styles.page}>
    <Group justify="space-between">
      <Title order={1}>Security</Title>
      {['Overview', 'Alerts'].includes(tab ?? '') && <Group>
        <Text size="sm" c={offline ? 'orange' : 'dimmed'}>{offline ? 'Reconnecting · data may be stale' :
          paused ? 'Updates paused' : result.dataUpdatedAt ? 'Live · Updated ' + new Date(result.dataUpdatedAt).toLocaleTimeString() : 'Connecting…'}</Text>
        {paused && <Text role="status">{incoming} new occurrence{incoming === 1 ? '' : 's'}</Text>}
        <Button variant="default" disabled={!data} onClick={() => {
          if (!paused) setPaused(data);
          else { setPaused(undefined); setSnapshot(''); setCursor(''); void result.refetch(); }
        }}>{paused ? 'Resume live updates' : 'Pause live updates'}</Button>
      </Group>}
    </Group>
    <Tabs value={tab} onChange={value => { setSelected(''); setTab(value); setPaused(undefined); }} keepMounted={false}>
      <Tabs.List aria-label="Security views">{['Overview', 'Alerts', 'Workspaces', 'Rulesets', 'Settings'].map(name =>
        <Tabs.Tab key={name} value={name}>{name}</Tabs.Tab>)}</Tabs.List>
      {tab !== 'Settings' && tab !== 'Rulesets' && <Stack my="md" gap="sm">
        <Group gap="xs">
          {!workspaceView && <Button variant="default" aria-expanded={expanded} aria-controls="security-filters"
            onClick={() => setExpanded(!expanded)}>Filters</Button>}
          {!active.length && <Text size="sm" c="dimmed">{workspaceView ? 'Current coverage across all workspaces' : 'All projects · All available activity'}</Text>}
          {active.map(([key, value]) => <Button key={key} size="xs" variant="light" aria-label={'Remove ' + key.replace('Id', '') + ' filter'}
            onClick={() => key === 'coverage' ? setCoverage('') : key === 'rollout' ? setRollout('') : change(key, '')}>
            {describe(key, value)} ×
          </Button>)}
          {!!active.length && <Button variant="subtle" onClick={() => { reset(); setValues({}); setCoverage(''); setRollout(''); }}>Clear filters</Button>}
        </Group>
        <div hidden={!expanded && !workspaceView} id="security-filters">
        <SimpleGrid cols={{ base: 1, xs: 2, md: workspaceView ? 4 : 3 }}>
          <NativeSelect label="Project" value={values.projectId || ''} onChange={e => change('projectId', e.currentTarget.value)}>
            <option value="">All projects</option>{Array.from(projects, ([id, name]) => <option key={id} value={id}>{name}</option>)}
          </NativeSelect>
          <NativeSelect label="Workspace" value={values.workspaceId || ''} onChange={e => change('workspaceId', e.currentTarget.value)}>
            <option value="">All workspaces</option>{rows.filter(row => !values.projectId || row.projectId === values.projectId).map(row =>
              <option key={row.id} value={row.id}>{row.name}</option>)}
          </NativeSelect>
          {tab !== 'Workspaces' && Object.entries(filters).map(([key, options]) =>
            <NativeSelect label={key === 'kind' ? 'Event kind' : key === 'state' ? 'Review state' : label(key)} key={key} value={values[key] || ''} onChange={e => change(key, e.currentTarget.value)}>
              <option value="">All</option>{options.map(option => <option key={option} value={option}>{label(option)}</option>)}
            </NativeSelect>)}
          {tab !== 'Workspaces' && ['from', 'to'].map(key =>
            <TextInput type="datetime-local" key={key} label={label(key)} value={values[key] || ''} onChange={e => change(key, e.currentTarget.value)} />)}
          {tab === 'Workspaces' && <>
            <NativeSelect label="Coverage" value={coverage} onChange={e => setCoverage(e.currentTarget.value)}>
              <option value="">All</option>
              <optgroup label="Sensor health">{healthStates.map(name => <option key={name} value={name}>{label(name)}</option>)}</optgroup>
              <optgroup label="Rule scope"><option value="partial">Partial Prempti coverage</option></optgroup>
            </NativeSelect>
            <NativeSelect label="Rollout" value={rollout} onChange={e => setRollout(e.currentTarget.value)}>
              <option value="">All</option>{rolloutStates.map(name => <option key={name} value={name}>{label(name)}</option>)}
            </NativeSelect>
          </>}
        </SimpleGrid>
        </div>
      </Stack>}
      {['Overview', 'Alerts'].includes(tab ?? '') && (result.isError ? <Alert color="red">Could not load findings. Check filters and connection.</Alert> :
        !data && <Text>Loading findings…</Text>)}
      <Tabs.Panel value="Overview">
        {data && !result.isError && <Stack>
          <Metrics data={data} open={drill} />
          <Paper withBorder p="md"><Stack gap="xs">
          <Group justify="space-between">
            <Title order={2} size="lg">Workspace coverage</Title>
            <Button variant="subtle" onClick={() => { setRollout(''); setCoverage(''); setTab('Workspaces'); }}>View workspaces</Button>
          </Group>
          {workspaces.isError ? <Alert color="red">Current coverage is unavailable.</Alert> :
            workspaces.isPending ? <Text>Loading coverage…</Text> : !visible.length ? <Text>No matching workspaces.</Text> :
            <Text size="sm">{visible.every(w => w.agentStatus === 'disabled' && w.runtimeStatus === 'disabled')
              ? 'Monitoring is disabled for all selected workspaces.'
              : visible.some(w => [w.agentStatus, w.runtimeStatus].some(s => s !== 'healthy' && s !== 'ready'))
                ? 'Check sensor status in Workspaces.'
                : visible.some(w => w.agentStatus === 'ready')
                  ? 'Prempti is ready and waiting for the first tool request.' : 'Both sources are healthy.'} Current status for {visible.length} {visible.length === 1 ? 'workspace' : 'workspaces'}.</Text>}
          <Group gap="xs">{healthStates.map(name => {
            const n = visible.filter(w => matchesHealth(w, name)).length;
            return n > 0 && <Button variant="light" color={name === 'healthy' ? 'teal' : name === 'ready' ? 'blue' : name === 'unavailable' ? 'red' : name === 'disabled' || name === 'inactive' ? 'gray' : 'orange'} key={name} onClick={() => { setCoverage(name); setRollout(''); setTab('Workspaces'); }}>
              {label(name)} {n}</Button>;
          })}
          {rolloutStates.map(name => {
            const n = visible.filter(w => w.rollout === name).length;
            return n > 0 && <Button variant="default" key={name} onClick={() => { setRollout(name); setCoverage(''); setTab('Workspaces'); }}>
              Rollout {label(name)} {n}</Button>;
          })}</Group>
          {!!partial && <Group gap="sm">
            <Button variant="light" color="blue" onClick={() => { setCoverage('partial'); setRollout(''); setTab('Workspaces'); }}>
              Partial Prempti coverage {partial}
            </Button>
            <Text size="sm">Review enabled rules with limited or missing inputs.</Text>
          </Group>}
          </Stack></Paper>
          {!!data.occurrenceCount && <Title order={2} size="lg">Occurrence breakdown</Title>}
          <Activity data={data} open={openBreakdown} />
          <Group justify="space-between">
            <Title order={2} size="lg">Recent alerts</Title>
            <Button variant="subtle" onClick={() => drill()}>View all alerts</Button>
          </Group>
          <Alerts items={data.recent ?? []} select={id => drill(false, id)} />
        </Stack>}
      </Tabs.Panel>
      <Tabs.Panel value="Alerts">
        <div id="alert-queue" tabIndex={-1} className={selected ? styles.split : undefined}>
          <Stack>
          {data && !result.isError && <>
            <Title order={2} size="lg">Alert queue</Title>
            <Text>{data.findingCount} {data.findingCount === 1 ? 'finding' : 'findings'} · {data.occurrenceCount} {data.occurrenceCount === 1 ? 'occurrence' : 'occurrences'}</Text>
            <Alerts items={data.items ?? []} selected={selected} select={setSelected} />
            <Group>{cursor && <Button disabled={!!paused} onClick={() => setCursor('')}>First page</Button>}
              {data.nextCursor && <Button disabled={!!paused} onClick={() => setCursor(data.nextCursor!)}>Next page</Button>}</Group>
          </>}
          </Stack>
          {selected && <Detail csrf={csrf} review={review} key={selected} user={user} filters={snapshot ? query + '&cursor=' + encodeURIComponent(snapshot) : query} id={selected} close={closeDetails} />}
        </div>
      </Tabs.Panel>
      <Tabs.Panel value="Workspaces">{workspaces.isError ? <Alert color="red">Coverage unavailable.</Alert> :
        workspaces.isPending ? <Text>Loading coverage…</Text> : <Coverage rows={visible.filter(w => (!coverage || matchesHealth(w, coverage)) && (!rollout || w.rollout === rollout))} />}</Tabs.Panel>
      <Tabs.Panel value="Rulesets" pt="md"><Rulesets user={user} csrf={csrf} configure={configure} /></Tabs.Panel>
      <Tabs.Panel value="Settings" pt="md"><SecuritySettings user={user} csrf={csrf} configure={configure} /></Tabs.Panel>
    </Tabs>
  </Stack>;
}
