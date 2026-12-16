import { render, screen } from '@testing-library/react';
import { Providers } from '../../app/providers';
import { AgentTimeline } from './agent-timeline';
import type { Occurrence } from './queries';

const at = '2026-12-15T15:00:00Z';
const request: Occurrence = {
  id: 'request', observedAt: at, receivedAt: at, source: 'prempti', mode: 'monitor',
  ruleName: 'Workflow edit', kind: 'request', decision: 'unknown',
  sessionRef: 'abcdef12-0000-4000-8000-000000000001',
};

function timeline(...occurrences: Occurrence[]) {
  render(<Providers><AgentTimeline occurrences={occurrences} /></Providers>);
}

// An approval records permission only. The Monitor prediction never stopped execution.
test('separates requests, predictions and known permission outcomes', () => {
  timeline(request,
    { ...request, id: 'prediction', kind: 'decision', decision: 'would_block' },
    { ...request, id: 'consent', kind: 'outcome', decision: 'approved' });
  expect(screen.getByText(/agent request/i)).toBeVisible();
  expect(screen.getByText(/would block/i)).toBeVisible();
  expect(screen.getByText(/approved/i)).toBeVisible();
  expect(screen.getByText(/execution unknown/i)).toBeVisible();
  expect(screen.getAllByText(/session abcdef12/i).length).toBeGreaterThan(0);
  expect(screen.queryByText(/\b(blocked|executed)\b/i)).toBeNull();
});

// Deferring to native permissions cannot establish the user's answer.
test('leaves the outcome unknown when no permission answer was reported', () => {
  timeline({ ...request, id: 'defer', kind: 'decision', decision: 'defer', ruleName: 'Unmatched' });
  expect(screen.getByText(/deferred/i)).toBeVisible();
  expect(screen.getByText(/outcome unknown/i)).toBeVisible();
  expect(screen.queryByText(/approved|denied/i)).toBeNull();
});

// A runtime observation and an uncorrelated request share a timestamp with
// the original request. Only the original carries an explicit session.
test('never infers a session from simultaneous activity', () => {
  timeline(request,
    { ...request, id: 'other', sessionRef: undefined },
    { id: 'runtime', observedAt: at, receivedAt: at, source: 'falco',
      ruleName: 'Credential read', kind: 'runtime', decision: 'detected' });
  expect(screen.getByText(/runtime detection/i)).toBeVisible();
  expect(screen.getByText('Credential read')).toBeVisible();
  expect(screen.getAllByText(/session abcdef12/i)).toHaveLength(1);
});

// A late report preserves the original fractional timestamp and only proves a file open.
test('identifies the runtime target, operation and process without inventing a user', () => {
  timeline({ id: 'runtime', observedAt: '2026-12-15T14:59:59.123456789Z', receivedAt: at,
    source: 'falco', kind: 'runtime', reasonCode: 'credential_read', resourceClass: 'credential',
    process: 'python', parent: 'shell', decision: 'detected' });
  expect(screen.getByText(/\.aws\/credentials/)).toBeVisible();
  expect(screen.getByText(/opened for reading/i)).toBeVisible();
  expect(screen.getByText(/14:59:59\.123456789/)).toBeVisible();
  expect(screen.getByText(/python/)).toBeVisible();
  expect(screen.getByText(/shell/)).toBeVisible();
});

// A configured policy path is not a raw tool argument or proof of execution.
test('shows the matched agent target with its provenance', () => {
  const event = { ...request, tool: 'Edit', policyPath: '.github/workflows/demo.yml' };
  timeline(event);
  expect(screen.getByText(/\.github\/workflows\/demo.yml/)).toBeVisible();
  expect(screen.getByText(/policy target/i)).toBeVisible();
  expect(screen.getByText(/PreToolUse/)).toBeVisible();
});

// A connect attempt and a writable open do not establish a successful API call or file change.
test('distinguishes container socket attempts from guest configuration opens', () => {
  timeline({ source: 'falco', id: 'socket', reasonCode: 'container_control' },
    { source: 'falco', id: 'config', reasonCode: 'security_write' });
  expect(screen.getByText(/connection result is unknown/i)).toBeVisible();
  expect(screen.getByText(/primary devcontainer/i)).toBeVisible();
  expect(screen.getByText(/daemon\.json/)).toBeVisible();
  expect(screen.getByText(/guest vm/i)).toBeVisible();
  expect(screen.getByText(/contents is unconfirmed/i)).toBeVisible();
});
