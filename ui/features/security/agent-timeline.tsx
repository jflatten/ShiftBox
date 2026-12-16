import { Group, Paper, Text } from '@mantine/core';
import type { ReactNode } from 'react';
import styles from './security.module.css';
import type { Occurrence } from './queries';

import { State, label } from './state';
import { MetadataBrowser, metadataRows, MetadataValue, type MetadataCatalog } from './metadata';
export { State, label };

function stage(item: Occurrence) {
  if (item.source === 'falco') return 'Runtime detection';
  if (item.kind === 'request') return 'Agent request';
  if (item.kind === 'outcome') return item.decision === 'unknown' ? 'Outcome unknown' : label(item.decision);
  if (item.decision === 'defer') return 'Deferred';
  return label(item.decision);
}

// Preserve the sensor's fractional seconds. JavaScript Date would truncate to milliseconds.
export function Timestamp({ value }: { value?: string }) {
  return value ? <time dateTime={value}>{value.replace('T', ' ').replace(/Z$/, ' UTC')}</time> : <>Unavailable</>;
}

export function Fact({ name, children }: { name: string; children: ReactNode }) {
  return <div className={styles.fact}>
    <Text component="dt" size="sm" c="dimmed">{name}</Text>
    <Text component="dd" size="sm">{children}</Text>
  </div>;
}

// Describe only what the pinned Falco predicates establish. Neither bytes read
// nor the particular socket alias can be reconstructed from a match.
function runtimeEvidence(reason?: string) {
  switch (reason) {
    case 'credential_read':
      return ['AWS credentials · path ending in /.aws/credentials', 'Primary devcontainer',
        'File opened for reading. The event does not establish whether any contents were read.'];
    case 'security_write':
      return ['Docker configuration · /etc/docker/daemon.json', 'Guest VM',
        'File opened for writing. A change to its contents is unconfirmed.'];
    case 'container_control':
      return ['Docker Unix socket · path ending in /run/docker.sock or /var/run/docker.sock', 'Primary devcontainer',
        'Socket connection attempted. The connection result is unknown.'];
    default:
      return ['Target unavailable', 'Location unavailable', 'System call observed'];
  }
}

function LegacyFacts({ item }: { item: Occurrence }) {
  const [target, location, method] = runtimeEvidence(item.reasonCode);
  return <dl className={styles.facts}>
    <Fact name="Observed"><Timestamp value={item.observedAt} /></Fact>
    {item.source === 'falco' ? <>
      <Fact name="Rule target">{target}</Fact>
      <Fact name="Location">{location}</Fact>
      <Fact name="Operation">{method}</Fact>
      <Fact name="Process">{item.process || "Unknown"}</Fact>
      <Fact name="Parent process">{item.parent || "Unknown"}</Fact>
    </> : <>
      {item.policyPath && <Fact name="Policy target">{item.policyPath} (project-relative)</Fact>}
      <Fact name="Method">{item.tool || 'Agent tool'} · PreToolUse hook</Fact>
      {item.policyAction && <Fact name="Rule action">{label(item.policyAction)}</Fact>}
      {item.sessionRef && <Fact name="Correlation">Session {item.sessionRef}</Fact>}
    </>}
    {item.resourceClass && <Fact name="Resource">{label(item.resourceClass)}</Fact>}
    <Fact name="Received"><Timestamp value={item.receivedAt} /></Fact>
    {item.commit && <Fact name="Policy">Revision {item.revision} · Commit {item.commit}</Fact>}
  </dl>;
}

function EventFacts({ item, catalog }: { item: Occurrence; catalog?: MetadataCatalog }) {
  // Older controllers and owner timelines supply the original reduced projection.
  if (!catalog && !item.planId) return <LegacyFacts item={item} />;
  const plan = catalog?.plans.find(p => p.id === item.planId && p.source === item.source && p.ruleId === item.ruleId);
  if (!plan || !catalog) return <Text size="sm">Evidence gap. This report's field plan is unavailable.</Text>;
  const summary = metadataRows(catalog, plan, item).filter(row => row.field.group === 'Summary');
  return <>
    <dl className={styles.facts}>
      <Fact name="Observed"><Timestamp value={item.observedAt} /></Fact>
      {summary.map(row => <Fact key={row.field.id} name={row.field.label}>
        {row.value === undefined ? <State value={row.status} /> : <MetadataValue value={row.value} />}
      </Fact>)}
      <Fact name="Received"><Timestamp value={item.receivedAt} /></Fact>
    </dl>
    <MetadataBrowser catalog={catalog} plan={plan} item={item} title={item.ruleName} />
  </>;
}

export function AgentTimeline({ occurrences: items, catalog }: { occurrences: Occurrence[]; catalog?: MetadataCatalog }) {
  return items.length ? items.map(item => <Paper withBorder key={item.id} p="sm">
    <Group gap="xs"><Text fw={600}>{item.ruleName}</Text><State value={item.severity} /><State value={stage(item)} /></Group>
    <Text size="sm">{[item.source, item.kind, item.phase, item.reasonCode, item.mode].filter(Boolean).map(label).join(' · ')}</Text>
    {item.kind === 'outcome' && item.decision === 'approved' && <Text size="sm">Execution unknown. Approval only confirms permission.</Text>}
    {item.kind === 'decision' && item.decision === 'defer' && <Text size="sm">Outcome unknown. Native permissions apply.</Text>}
    {item.source === 'prempti' && item.kind === 'decision' && <Text size="sm">
      {item.mode === 'monitor' ? 'Prediction only. Native permissions still apply.' : 'Policy decision only. Tool execution is unconfirmed.'}
    </Text>}
    <EventFacts item={item} catalog={catalog} />
  </Paper>) : <Text>No matching activity.</Text>;
}
