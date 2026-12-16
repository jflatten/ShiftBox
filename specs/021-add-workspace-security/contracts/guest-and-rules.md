# Ruleset and guest contract

## Native YAML selections

Resolve one repository commit and enumerate regular YAML blobs recursively. The administrator selects one or more paths per sensor. Maintain a separate load order for each sensor. Preserve helper-only macro and list files, unique rule names within each source and disabled states. Reject duplicate paths, invalid sources, missing files, symlinks and submodules. Native selections support Off and Monitor. Retain JSON snapshots for earlier versions.

The controller checks the structure and indexes the selected files. A snapshot binds both ordered path lists, source contents and the index to the commit. The guest loads native files in selection order followed by a trusted output override. Guest engine checks must succeed before the selected policy can be reported current. The controller does not forward YAML in reviewer responses. The native Monitor and Enforce adapter accepts project-local Read, Edit, Write, Glob and Grep targets, the WebFetch HTTP(S) scheme and hostname and a bounded Bash command (4,096 bytes). The expanded adapter also accepts proposed Write content, Edit old and new strings (256 KiB combined per request), replace_all, Glob and Grep search patterns up to 4,096 bytes and the Bash dangerouslyDisableSandbox flag. Reject oversized payloads without truncating them. Evaluate these inputs only within the private guest worker. A native Monitor or Enforce heartbeat advertises expandedInputs independently of broker readiness. An absent flag uses the conservative original Edit and Write path baseline. Never include command text, URL components, search patterns or file contents in reports, storage or logs. Legacy Enforce policies cover Edit and Write only. Native Enforce uses the guardrails broker with a defer default. Verify enabled rule matches against the correlated verdict. Deny wins over ask. A missing or inconsistent verdict blocks the covered request. Report native partial rule coverage separately from deployment success and sensor health.

## Legacy Git artifact v1

The older layout uses a single UTF-8 `shiftbox-security.json` at the reviewed commit. Use strict decoding, unique keys, schema version 1 and two required sections. This example describes the paired validation fixture.

```json
{
  "version": 1,
  "falco": [
    {"id":"credential-read","name":"Credential read","match":"credential_read","severity":"high"},
    {"id":"security-change","name":"Security setting changed","match":"security_write","severity":"critical"},
    {"id":"engine-access","name":"Container manager access","match":"container_control","severity":"high"}
  ],
  "prempti": [
    {"id":"workflow-edit","name":"Protected workflow edit","tool":"Edit","path":".github/workflows/demo.yml","action":"deny","severity":"critical"},
    {"id":"review-write","name":"Review test file","tool":"Write","path":"review.txt","action":"ask","severity":"medium"}
  ]
}
```

Use stable IDs per source, safe bounded names, severity low/medium/high/critical, release-tested runtime predicates and supported native tools. Runtime predicates cover designated credential opens for read, writes to protected guest settings and container management endpoint access. Map static predicate definitions to named, versioned engine templates with fixed safe outputs. Agent paths are workspace-relative exact targets resolved in the actual tool namespace. Validate path containment and symlinks, reject unsupported fields, unsafe paths, duplicate IDs, executable configuration and unsupported actions. Reject files over 1 MiB or non-regular Git entries. These proposed limits and grammar are implementation choices for qualification.

Resolve refs once, peel annotated tags to commits and validate the full object identity. Bind review to repository, commit, artifact digest and validator version. Serve only validated rules from that snapshot. Validators exercise both sections against the pinned template catalog. Surface section, rule and safe error code. Do not send Git credentials, arbitrary engine configuration or source-controlled output formats. No automatic promotion on repository updates.

## Guest protocol v1

Use the established internal client certificate, release compatibility checks and controller workspace/generation lookup. Negotiate an optional security capability without changing legacy poll behavior. Installations with earlier clients must receive neither mandatory new fields nor a false coverage claim. All new calls are outbound from the VM under `/internal/v1/guest/security`. No browser credentials.

| Method and suffix | Request | Result |
| --- | --- | --- |
| POST /watch | Generation, supported engine/catalog versions, tools, active revision | Immediately return newer desired revision, mode, repository identity, commit and digest. Otherwise wait up to 20 seconds, return 204 and renew. Recheck revision after subscribing. |
| GET /bundle/{revision} | Current authenticated generation | Only its assigned normalized sections and digest. Reject obsolete assignments and re-read desired state. |
| POST /status | Generation, revision, component acknowledgements, probe results, counters, safe failure code | 204 on accepted report. Confirm both sections and mode together. Stale acknowledgements cannot advance rollout. |
| POST /events | Generation, bounded list of occurrence envelopes | Acknowledge accepted and identical duplicate IDs after commit. Reject changed content for a reused ID. Identify invalid records by index and code only. |

Recheck identity on long-poll completion. Reject invalid identity, stale generation or incompatible release before mutation. Bound concurrent waits and payloads per authenticated workspace. Start with 100 records or 256 KiB per report. Use bounded retries with stable IDs on uncertain receipt. Track dropped reports and restore gaps on reconnection. A workspace cannot select another target. Security traffic never counts as developer activity.

Event fields are sourceEventId, observedAt, revision, source, ruleId, kind, decision, phase, reasonCode, resourceClass and optional safe process, parent and session references. Map names, severity, action and version against issued rules. Disallow free text and unknown fields. Use controlled process labels or unknown. Derive reason and resource labels from the validated rule. Record explicit sensor losses and rejected unsafe envelopes as gaps without logging their contents. Keep agent request, policy decision, known native outcome and runtime evidence distinct. Correlate only explicit opaque references. Never infer native approval from deferral. Publish a safe alert for a matched rule and separate context for other stages. Exclude synthetic probes from findings and exports.

## Apply and recover

1. Run the host runtime sensor before monitored setup. Provision the remote adapter and stable hook through guest devcontainer setup before SSH readiness. In Off the adapter returns neutral without collection. Scope the Prempti worker to the developer's filesystem view and isolate its socket and loopback feedback from project processes as far as the guest permits. Reports remain untrusted.
2. For initial enablement before container creation, start runtime coverage first and show agent coverage as unverified. Accept runtime setup evidence under the generation’s issued revision before the first paired acknowledgement. Keep the rollout Updating until both components confirm. This exception never admits staged events during replacement. A single guest coordinator serializes revision changes. Stage the pair in isolated locations with separate sockets and feedback ports, validate digests and run known probes for detection, neutral, deny and supported ask. Do not forward staging events. Verify simultaneous driver support on the actual kernel.
3. Keep the previous pair serving until ready. Switch one persisted active selection for both the event reader and hook dispatcher. Bind in-flight decisions to their original revision, fence duplicate sensor emissions, drain old work and acknowledge only the complete new tuple. Off confirms both paths inactive. A mode-only switch still changes revision.
4. On failure before commit discard the candidate. Journal the local switch before acknowledging. On lost acknowledgement or restart, re-probe the locally committed pair and resend status without switching again. If a switch never committed, restore the previous local selection. Reject the same revision with a different digest. Never claim Current during partial failure. If old coverage cannot be proven, show loss and fail qualification. No restart of the workspace, container or developer session.
5. Report at least every 30 seconds while connected and on failure. Mark a running source unavailable after 90 seconds without a fresh report. Show Unverified after generation, session or policy changes until fresh evidence. An installed hook with a successful broker check and no observed request shows Ready without opening a gap. A successful tool request establishes Healthy. Explicit drops mean Degraded. Distinguish inactive stopped machines, offline rollout and missing agents.

| Situation | Monitor | Enforce |
| --- | --- | --- |
| Runtime match | Detected | Detected |
| Supported deny | Would block, defer | Deny before tool runs |
| Supported approval | Would ask, defer | Ask through native client |
| No match | Defer | Defer |
| Installed adapter has no valid verdict | Defer and show degradation | Deny with safe reason |
| Missing hook | Unverified or unavailable | Unavailable, no claim of blocking |

Deny wins over ask. Emit no affirmative permission override. An unanswered ask cannot run. Enforce locally on the last confirmed policy during controller loss. Prove no raw hook payloads, command lines, paths, transcript data or environment contents reach security logs, journal, persisted queues or exported events.
