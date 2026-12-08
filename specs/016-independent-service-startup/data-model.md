# Data model for independent service startup

## Startup and shared prerequisites

| Identity or field | Owner and lifetime | Use |
| --- | --- | --- |
| Installation, workspace ID, workspace generation | Existing controller workspace record | Scope every lookup and tunnel open. Require active installation and owner, running intent, provider-confirmed running VM and active guest for entry. |
| Startup operation ID, admission time, manual-stop version | Existing operation journal and workspace row | Identify a fresh provision or retained start, even if the generation and container ID survive a stop. Repeated clicks join the admitted operation. |
| Dispatch version, final container ID, waitFor receipt | Existing guest journal and authenticated controller dispatch | Bind the receipt to the current operation. Before the receipt, an admitted operation can be followed but cannot grant entry. Verify checkout, home, mounts, permissions and required commands before recording the final ID. |
| Current tunnel registration | Controller’s live tunnel registry | Scope probes to the authenticated guest and current connection. Discard completions from a superseded registration. Use the SSH host key from that same registration. |
| Browser preparation and remaining setup | Guest operation and existing progress/log surface | Track settings applied, browser startup outcome, extension progress and later hook outcome for the same primary. A later hook failure can coexist with a reached gate. |

A workspace has one current startup and one final primary at a time. Each accepted stop, rebuild, repair entry, replacement primary or deletion invalidates earlier primary evidence. Reconcile using the current operation and dispatch after restart. The provider instance and final primary can be absent during provisioning. Neither is required merely to attach a waiter to that operation.

## Service availability

Each enabled service has one controller observation associated with the startup above. Use the IDs `code-server`, `ssh` and `claude-code`. Store the service ID, startup identity, current primary and tunnel binding, state, bounded reason, check time, freshness expiry and absolute startup deadline. The Claude result may carry the validated project folder internally for the authorized helper handoff. Keep the folder, host key and guest identifiers out of list/detail health updates.

| State | Entered when | Next action |
| --- | --- | --- |
| `starting` | A provision/start is active, including time spent waiting for the shared gate. A transient startup miss keeps this state. | Wake on prerequisites. Once probeable, retry immediately after each missed attempt until success, confirmed failure, cancellation or the deadline. |
| `available` | This service obtained its required evidence on the current route. | Publish immediately, resolve eligible waiters and schedule ordinary checks. A new caller still needs entry authorization. |
| `failed` | Shared setup definitively failed, or the specific route reported a confirmed failure. | Publish a bounded shared or service-specific reason and end affected waiters. Monitor recoverable service failures at ordinary cadence. Shared failure requires a valid new gate. |
| `timed_out` | Startup reached its absolute deadline while this service was still starting. | End affected waiters and leave other services in their own states. Monitor for recovery. |
| `unknown` | A settled running workspace lacks current evidence after restart, previous evidence has expired, or its route has been lost. | Disable immediate entry and seek a fresh check as soon as prerequisites permit. Show **Status unknown**. |

Keep the last confirmed success only within its freshness window and while its binding is still valid. During startup, a backend that is still starting or has yet to accept its WebSocket upgrade is an expected miss while its binding remains current. A reported required-hook failure is shared. A reported browser preparation failure affects VS Code, a verified host-key mismatch affects both SSH-backed routes, and an invalid Claude target affects Claude. Discard results for superseded bindings. A missing prerequisite waits for its next change or deadline. An explicit current failure, tunnel loss, stop or replacement invalidates a success immediately. Never clear a failure or timeout to `starting` on routine monitoring misses. A later successful check enables a **new** click. When a workspace is settled and stopped, show eligible deliberate-start actions using workspace power state. There is no live observation or spinner until a start is accepted.

Keep one cancellable check per workspace/service across lifecycle workers, helper requests and viewers. On replacement, cancel and join the prior check, compare all captured identity fields before publishing, and wake subscribers only after the accepted change. Expiry also signals subscribers. Publish meaningful state/reason changes without sending an event for every expected miss. A controller restart discards observations and outstanding opens. For an active startup, reconstruct the original deadline from operation admission time. While awaiting its first proof, use starting before that deadline and timed out at or after it. Preserve any definitive shared failure in the journal. For a settled running workspace, show unknown until fresh proof arrives. A fresh available result permits a new authorized open even after the original startup deadline.

## Pending open

An open belongs to **one initiating request**. Record its selected service, actor/session and grant scope, workspace/generation, operation and manual-stop version, final primary when known, deadline and terminal outcome. A new request can follow a current provision before EC2 assigns an instance ID. Resolve and bind the final primary once as its receipt arrives. Check it again at handoff.

| From | Event | Outcome |
| --- | --- | --- |
| Requested | Service already available | Recheck authority and binding, then perform the selected handoff once. |
| Requested | Start needed, or startup underway | Authorize start when required and connect authority, then atomically admit or join. Register the waiter and inspect current state without a lost-wakeup gap. |
| Waiting | Expected miss or another service changes | Continue waiting for the selected service. |
| Waiting | Selected success | Reauthorize, check current evidence and finish once. |
| Waiting | Confirmed failure, timeout, stop, changed primary/authority, cancellation or disconnect | Record the first terminal outcome for that request, retire it and release resources. Recovery cannot reverse it. |

The monitor completes waiters independently of UI delivery. A slow subscriber may coalesce display updates, but a failure followed rapidly by success must still end the original open. A rejected client-side handoff, including missing Desktop or an unpaired helper, affects only that request. Pending opens carry no reusable entry credential.

## Persistence and compatibility

Use the existing SQLite/PostgreSQL workspace, dispatch, operation and origin-grant records. New live observations, subscribers and waiters require no schema migration. Retire old primary IDE origin grants/cookies through the existing revocation update when stop or primary replacement is accepted, including replacements within a generation. Close the corresponding registered streams. Mint browser grants and forward helper traffic only after a fresh, matching result and current permission. Keep repair and preview scopes distinct.
