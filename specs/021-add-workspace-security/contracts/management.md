# Management and browser contract

Proposed extensions to [management OpenAPI](../../001-shiftbox-mvp/contracts/openapi.yaml). Register each route, authorization resolver and generated browser type together during implementation. Reuse the management origin, active session, CSRF and audit conventions. Check permissions on direct requests, subscriptions and before committing delayed actions. Accept no client-provided owner or acting user.

## Routes

All admin suffixes below follow `/api/v1/admin/security`. Require current administrator status. Use JSON, existing problem responses, opaque cursors, UTC times and revision-checked writes. Return safe field errors for invalid input, forbidden for unauthorized access, 409 for stale edits or unconfirmed transfers and retryable failure for unavailable dependencies. Never echo destination responses, credentials or raw events.

| Method and suffix | Inputs and observable result |
| --- | --- |
| GET /overview | Filtered totals, time buckets, severity, source and review breakdown, actual blocks, recent alerts, separate current coverage and rollout counts |
| GET /findings | Filters and cursor → grouped page, distinct and occurrence totals, first/last, severity and state |
| GET /findings/{id} | Applied context per occurrence, retained predecessor, investigation, allowed actions and review revision |
| POST /findings/{id}/reviews | Expected revision and one assignment, note or transition with required reason on resolution → updated record and history |
| GET /workspaces | Project, workspace, coverage and rollout filters → readable names, last reports, losses, desired/applied modes, versions, status and errors |
| GET /events | Revocable event stream carrying change cursors and heartbeats only. Re-read authorized data after reconnect. |
| GET, PUT /settings | Revision, positive history days, Critical notice switch and repository settings. Reject history shorter than the configured queue age. Write-only repository secret, masked status on read. |
| GET /rulesets | Read-only labels, commits and cached selections. With a commit query return the recursive regular YAML path list in files |
| POST /rulesets/inspect | Administrator-only, CSRF-protected read of the selected commit and ordered files. Returns rule source, description, priority and enabled flag without saving or validating. Never include observed values. |
| POST /rulesets/validate | Repository revision, commit and ordered falcoPaths and premptiPaths arrays → immutable reviewed identity, two rule summaries, errors, affected workspaces, compatibility and supported decisions |
| GET, PUT /policy/global and /policy/projects/{id} | Expected revision, mode and validated snapshot. Explicit null per project field restores inheritance. Return sources, effective values and rollout summary. Rollback uses identical validation. |
| GET, PUT /export | [Delivery settings](export.md), health, pending count and revision. Validate before persisting or applying a pending-queue decision. |
| POST /export/test and /export/retry | Synthetic masked test of proposed settings or wake due work against saved settings. No pending data in tests. |

Use existing `POST /api/v1/workspaces/{workspaceId}/actions/stop` with the established authorization, idempotency and operation journal. Validate any finding association against the actual workspace and review permission. Show disruption and preserved files before confirmation. Cancellation does nothing. A lost reply leaves a pending operation pending reconciliation.

Owner-only `GET /api/v1/workspaces/{workspaceId}/security` returns the workspace's safe timeline, effective policy, coverage, gaps and denial explanations. Project grants are insufficient. Use distinct owner response types without internal notes, assignment, repository access, export configuration or cross-owner counts. Keep each administrator investigation on the management routes.

## External checks and recovery

The management handler authorizes inside a transaction. Use its post-commit response stage for bounded Git and collector calls. Recheck the active principal, revision and validated target inside a fresh transaction before saving results. Never hold a transaction open across remote I/O. Reauthorize before exposing results. Validation never sends pending records.

Extend the existing recovery review to show restored destination, pending count, credential readiness and conflicting guest revisions. Keep dispatch and rollout fenced through reconciliation. Reuse existing administrator recovery authorization, confirm and audit the selected resolution before releasing the fence. A routine restart does not enter restore review.

The workspace coverage response includes `agentRulesPartial` for applied native Monitor policies. The flag is true when an enabled applicable rule is partial or unsupported. Administrator responses include agentRuleScope entries with a rule name, status and safe reasons for the confirmed selection. Exclude disabled rules from the count and inapplicable rules from the denominator. The owner view omits these details. The `agentStatus` field describes sensor health. A limited input scope alone never opens a gap. Preserve earlier gap records for review.

## Browser behavior

- Use the branded Mantine shell and Carbon hierarchy. Administration → Security opens Overview. Provide Alerts, Workspaces, Rulesets and Settings tabs. Add Security to workspace detail. Use labeled state chips, keyboard-operable controls, accessible summaries for trends, visible focus, inline failures and focus return after dialogs.
- Share project, workspace, time, source, severity, decision, event kind and review filters across applicable views. Snapshot the upper receipt cursor and time bounds for drill-down and pagination. Filter occurrences before grouping. Exclude predictions from actual blocks. Coverage and rollout include quiet workspaces and use current status independently of historical time. Distinguish zero results, loading, disabled, partial coverage and failure.
- Drive summaries from authorized refreshes. Preserve the selected row and draft when newer records arrive. Show incoming matching occurrence count, last refresh and stale state. Pause freezes displayed queries only. Resume from a fresh snapshot, preserving filters and selection. Keep connection warnings active while paused. Revoke streams and clear user-scoped caches and drafts on authority loss.
- Finding detail exposes safe history, decision context, predecessor, administrator assignment, internal notes, documented resolution choices and confirmed stop. Reject stale writes without losing unsaved notes. Resolution never issues a stop.
- Use a Stepper for select revision → validate and review both sections → confirm activation. Show scope, independent inheritance, capabilities, affected workspaces, full commit beside readable label and prior selection. Reject unsupported decisions. Display incompatible images as uncovered. Reload every setting and check actual applied state separately.
- Keep ordinary Notices behavior. Filter administrator notices in list, toast, history, read and dismissal operations. Check role again on linked investigation access. A receipt belongs only to its reader and cannot change review state. Never downgrade delivery to a global announcement.

## Administrator metadata

The rulesets response includes a versioned `metadataCatalog` of public field descriptors. Validation adds plans for the candidate commit. Finding details return only the descriptors and plans used on the requested page. Resolve each occurrence's `planId` against the source and rule in that response. Field IDs are source-scoped. A plan identifies a projection, while the occurrence revision identifies the historical policy deployment. Older reports use the matching historical rule and the controller's current safe projection.

Only observed and policy-derived entries can contain values. Preserve false, zero, lists and decimal strings for wide integers. A missing plan is an evidence gap. Never substitute a recent rule or use another occurrence's values. No catalog or per-field extensions appear on the grouped list, owner timeline, notice or OTLP export.
