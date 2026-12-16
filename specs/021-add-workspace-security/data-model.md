# Security data model

Logical records for paired Goose migrations in PostgreSQL (production) and SQLite (bootstrap/demo). Use existing ID and UTC conventions, installation ownership and transaction helpers. Existing installations start Off with no overrides, notices or exports enabled. No Dex schema changes.

## Configuration and application

| Record | Identity and fields | Invariants |
| --- | --- | --- |
| Security settings | Singleton revision, repository identity, sealed credential reference, default mode, selected ruleset, history days, Critical notices switch | One repository. Default history 30 days. First enablement proposes Monitor. Require validated selection to enable. |
| Ruleset snapshot | Immutable repository identity, full commit, ordered Falco and Prempti paths, safe display label, manifest version, normalized sections, digest, validator version and validation time | Both sections valid together. Labels are advisory. Revalidate against changed engine capabilities. Retain referenced snapshots across tag deletion. |
| Project policy | Stable project template ID, optional mode, optional snapshot, edit revision | Inherit independently. Explicit Off differs from null. Clear both to remove override. Apply to running workspaces even on earlier template revisions. |
| Deployment | Workspace, generation, desired revision, mode, snapshot, last confirmed tuple, status, error category and time | Increment on any effective change including rollback to an old commit. Only matching acknowledgements advance Current. Preserve issued revisions for delayed evidence. |
| Coverage | Workspace generation and source, capability versions, supported actions, fresh probe time, last receipt, loss counters and gap intervals | Disabled, inactive, unverified, healthy, degraded or unavailable. Separate from rollout. Close gaps on recovery without erasing them. |

Resolve mode and snapshot separately from project then global. Compare settings revisions inside a transaction, validate affected policies and record the actor and old/new values. A different repository cannot silently rebind pins. Require explicit review of replacement selections before switching a referenced repository. Store resulting desired tuples and audit together. Signal waiting guests only after commit. A missed wake reads durable state on reconnect. Serialize changes per scope and recheck inherited values against concurrent global edits.

## Evidence and review

| Record | Fields and constraints |
| --- | --- |
| Occurrence | Controller ID, ordered receipt cursor, received and observed times, workspace, owner and project references from controller, generation, per-report source ID, rule identity, severity, decision, event kind, issued policy revision and applied mode/commit, phase, safe process/parent labels, optional opaque session reference, reason/resource codes, finding ID where applicable |
| Finding | ID, workspace, source, stable rule key, decision, first/last receipt, peak severity, state, optional assigned reviewer, predecessor, first Critical time, review revision |
| Review entry | Finding, actor, time, change type, old/new state or assignee, restricted note, resolution code or existing workspace operation reference. Append changes. Keep note content out of audit. |
| Notice | Extend notices with audience, origin and optional finding reference. Existing rows default to general audience. System security notices require admin audience and permit a null creator only for system origin. Preserve existing user receipts. |

Deduplicate on workspace, generation, source and stable source event ID before side effects. Compare a digest of canonical safe fields for each replay. Identical duplicates return the original acknowledgement and different content is rejected. Accept only current authenticated generation and recognized issued revisions, including first-launch runtime setup before agent readiness. Use controller receipt order for review boundaries and retention. Late timestamps cannot reopen a closed record. Index receipt time with workspace, project and source for filtered reads. Order ties by cursor. Store evidence kinds separately from decision categories. Non-alert context records do not create findings or exports.

For each new alert, serialize on the grouping key. Enforce one unresolved finding per (workspace, source, stable rule, decision) with a partial unique index and conflict retry. Attach to Open or Under review, otherwise create Open with the most recent retained resolved predecessor. Record occurrence, update peak, claim first Critical transition, record an eligible notice intent and admit eligible export in the same local transaction. After commit materialize the administrator notice idempotently by finding ID. Retry failed publication without duplicating the notice or losing evidence. Never backfill a transition that occurred while disabled. Record a counted loss instead of blocking local capture when the export queue is full. Publish invalidations after commit. A replay creates no second side effect.

Open → Under review → Resolved or Open → Resolved. Require a reason from FR-026. Compare review revision for simultaneous edits. Assignment conveys no access. Record manual response and outcome through the existing operation journal. Audit transitions independently from evidence retention. Never copy operator note text into alert payloads.

Filter occurrences before grouping. Use matching first/last, maximum severity and count, preserving the finding's review state. Count occurrences and distinct finding IDs separately. Retain history across stops and rebuilds. Expire occurrences by receipt time, expire dependent reviews when their last evidence ages out, remove stale links gracefully and never cascade cleanup to workspace, audit or policy records. Keep the first-Critical marker even after notice expiry. Preserve deleted workspace evidence for authorized administrators through retention with safe historical labels.

## Export and recovery

- **Export settings** — Singleton edit revision, endpoint identity and version, enabled flag, authentication kind, installation-bound encrypted material, certificate expiry, filter sets and positive age/count limits. Empty filter sets are unrestricted. Endpoint identity changes separately from credential rotation. Track a queue membership revision independent of count. Bind confirmation to the reviewed membership and destination pair.
- **Pending delivery** — Unique occurrence ID, sanitized immutable export fields, endpoint version, creation and next-attempt times, attempt count and bounded claim deadline. Index due time and age. Preserve original age and ID on transfer. Enforce maximum age within history retention.
- **Delivery health** — Persist last success, next retry, safe failure category and cumulative counts by loss reason. Derive count and oldest age from queue. Maintain counts after successful recovery.
- **Recovery** — Quiesce dispatch and all mutating workers under the existing [backup and recovery gates](../../documentation/architecture/operations-state-and-recovery.md). Include sealed settings, snapshots, queue and history in the management checkpoint. On restore hold exports and rollout until administrator review of restored destinations, credentials and current workspace generations. Reconcile acknowledgement state before retry. Previously delivered records can replay with the same IDs. Do not rewind guest policies from stale backup data automatically.
