# Primary service availability and entry

Proposed additive management contract for T013, T015–T024, T032 and T035–T038. During implementation, update the [canonical OpenAPI document](../../001-shiftbox-mvp/contracts/openapi.yaml) and regenerate `ui/lib/api-types.ts`. The [data model](../data-model.md) defines the state transitions.

## Workspace inventory and detail

`GET /api/v1/workspaces` items and `GET /api/v1/workspaces/{workspaceId}` use the same caller-specific projection. Preserve current fields, including legacy `services`, `probes` and `canOpenIde`, for existing clients. Compute `canOpenIde` from current IDE proof and connection authority. Use fresh caller-visible availability for the running inventory’s **Available service** filter and service sort, including while another service starts. Preserve eligible start actions on stopped rows. Helper pairing and alias lookup belong to the explicit local handoff. A filter, sort or refetch must never probe the local helper to determine workspace health.

| Additive field | Meaning |
| --- | --- |
| `serviceStates` | Map from enabled, caller-visible primary service ID to `starting`, `available`, `failed`, `timed_out` or `unknown`. An empty map is valid. A settled stopped workspace has no live states. |
| `serviceReasons` | Optional map with bounded human-readable failure, timeout or setup detail for the corresponding service. Use classified messages, with developer-facing names. |
| `requestableServices` | IDs for which this caller can act now. On a stopped workspace this means deliberately start and wait. During startup it means join and wait. For an available service it means request entry. Unknown, failed and timed-out services cannot be opened. |

For an owner on a running workspace with Claude enabled and a delayed browser, the **same** fragment appears in inventory and detail:

```json
{
  "serviceStates": {
    "code-server": "starting",
    "ssh": "available",
    "claude-code": "available"
  },
  "requestableServices": ["code-server", "ssh", "claude-code"],
  "canOpenIde": false
}
```

The starting browser control may request a wait, while a direct IDE entry grant is unavailable. Its accessible name must convey the difference. The requester sees a separate opening indicator. A viewer with lifecycle authority alone receives no launch affordance. Organization-disabled Claude is omitted. Pairing, local alias lookup and Desktop compatibility are local setup outcomes. They never rewrite `serviceStates`.

## Live workspace updates

Proposed `GET /api/v1/workspaces/service-events` streams `text/event-stream` to a signed-in management session. Use one subscription per mounted inventory or detail view and the existing event-stream headers, cancellation, heartbeat and revocation registry. Register before the initial refresh. On a relevant change, authorize visibility for that workspace and emit a bounded invalidation. Example wire frame:

```text
event: workspace.services.changed
data: {"workspaceId":"<visible-workspace-id>"}

```

Refetch the affected detail and active list queries immediately on delivery, including filtered inventories an item could enter or leave. On connection or reconnection, refresh current queries. Emit `workspace.services.refresh` with data `{}` for a change in view or connection permission or Claude policy, even while the stream is idle. On refresh, remove rows the caller can no longer view and clear launch controls for services the caller can no longer enter. Clear inaccessible data on a permission change, close on session loss and stop watching on unmount. Register by account/session and recheck visibility before exposing any identifier. Reads and SSE issue no grants, initiate no starts and create no per-view probe loops. A disconnected observer cannot open an application from a recovered snapshot.

## Deliberate browser opens

Proposed `POST /api/v1/workspaces/{workspaceId}/service-opens` handles browser VS Code and SSH clicks with body `{"service":"code-server"}` or `{"service":"ssh"}`. Use the existing same-origin session, CSRF, workspace version and idempotency-key conventions. The controller shares power admission with the versioned start action. Under the power lock, first match a qualifying current provision/start or an already accepted request for this attempt. Check version for a new mutation. When the view shows an active provision/start, send its `currentOperationId` as the optional JSON field `operationId` alongside `service` and require an exact match. Omit that field for a stopped or settled row. A click from a stopped row can join a start admitted from that row version. Reject an intervening stop, replacement or unrelated operation even if a later start is already healthy. Keep the existing `actions/start` response and ordinary lifecycle semantics for old clients.

1. Recheck current connect permission and service policy. Starting a stopped workspace additionally requires start permission, capacity and the existing manual-versus-automatic rules. An authorized caller can join the existing operation without a second power admission.
2. Wait for the selected result outside the database transaction. Pin the wait to the admitted attempt, actor/session, grant and manual-stop fence. Register with live revocation. While starting, enforce the earliest startup, request or authority deadline. Test the absolute startup deadline at result acceptance, including when the timer callback is delayed. A late success can enable a new click but cannot complete the expired one. Once available, an explicit new open uses its own request and authority deadlines. Cancel on request disconnect. Infrastructure reconciliation continues if the originating tab closes.
3. Recheck identity, primary, current proof and authority immediately before handoff. For VS Code return `201` and the existing scoped `{exchangeUrl, expiresAt}` response. Exchange and forwarding retain origin/cookie, revocation and generation checks. The initiating tab reserves its destination on the user gesture, closes it on failure and navigates once. For SSH return `204`, then resolve the local managed alias and open the existing SSH command dialog. The eventual SSH connection authorizes again. Preserve the existing audit record for an administrator entering under an explicit workspace grant. Background checks and passive views cannot generate a user connection audit. Missing local setup shows guidance.
4. Use the existing problem response shape for denial, stale version, cancelled attempt, confirmed failure and deadline (`403`, `412`, `409`, `503` and `504` respectively, and existing sign-in handling for expired sessions). Include a bounded actionable reason. A repeated request key is scoped to its actor, workspace, service and attempt. Reject conflicting reuse with the existing action-conflict response. A duplicate cannot mint a second grant or repeat a client handoff. An ambiguous or interrupted response does not cause an automatic second handoff. Other tabs receive display updates only.

## Helper, guest and tunnel

| Interface | Planned behavior |
| --- | --- |
| Browser → local Claude helper | Keep the existing click-only `POST /v1/claude-launch` and local origin/account checks. Check paired account and compatible Desktop. For a newly provisioned workspace refresh an absent alias once through authorized discovery. Honor cancellation and native confirmation. |
| Helper → workspace discovery | Include an authorized, joinable fresh provision before an instance ID, host key or live proof exists. Discovery returns the existing alias metadata and starts no workspace. Entry still requires fresh proof. |
| Helper → Claude prepare | Preserve the bearer-authenticated endpoint and bounded `{projectFolder}` reply. Join the same controller waiter using the Claude result and recheck organization toggle, grants and helper binding before returning the validated folder. The Desktop handoff and later SSH connection retain their existing security checks. |
| Helper → SSH readiness and connect | Keep non-starting GET readiness semantics and the existing SSH WebSocket control and byte-stream protocol. Answer readiness from fresh controller proof plus current authorization. Connect rechecks scope and host pin. Saved connections may automatically resume eligible inactivity-stopped workspaces. Accepted manual stop blocks automatic resumes. |
| Guest → controller | Keep authenticated operation ID/version, generation and final-container receipt. Negotiate on the authenticated poll using the existing capability-header pattern. Keep the initial JSON exchange compatible with strict decoders. Omission of the capability selects legacy behavior. Classify browser preparation failure separately from required-hook failure. Emit gate and bounded setup changes promptly. A stale report or tunnel cannot supersede the current attempt. |
| Controller → guest route | Permit only the mapped service and protocol on the authenticated registration. A controller-internal SSH readiness subsystem accepts no user input or commands, executes its fixed check in the bound final container as the developer, and contributes no activity. Pin the host key and check the primary at both ends of the request. Reuse the fixed Claude target codec and the IDE workbench/upgrade proof. |

Browser-only failure affects browser admission, including new IDE grants. Healthy SSH and Claude still admit currently authorized clients, and existing authorized streams remain usable. Disabling Claude launch suppresses new Claude handoffs according to the existing setting. Preview ports, repair entry and saved SSH authority keep their existing contracts. [Proxy routes](../../../internal/web/proxy_routes.go) · [SSH contract](../../006-workspace-ssh/contracts/ssh.md) · [Claude feature](../../013-claude-code-desktop/spec.md)
