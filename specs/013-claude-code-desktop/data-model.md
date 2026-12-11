# Data model — Claude Code Desktop

## Installation setting

One setting belongs to the authenticated installation. Add the next paired PostgreSQL and SQLite migration (currently 00047), following the integer-boolean and revision conventions on `installations`.

| Field | Initial value | Rule |
| --- | --- | --- |
| `claude_code_enabled` | 0 | Accept 0 or 1. Existing and fresh rows start with support off. |
| `claude_code_version` | 1 | Positive revision. A successful conditional update advances it. A conflicting save returns the current-setting refresh path. |

Persist a successful change and its administrator audit event in the same transaction. The state chip reflects the value read back from the controller. A write failure leaves the prior committed setting effective. The setting controls ShiftBox launch admission only.

## Workspace launch target

A derived target joins the authenticated installation, user/session, workspace ID, current generation, exact connection grant when required, current primary container and configured project folder. The Mac resolves the alias locally from its active managed SSH stanza. A human-readable alias is scoped to that Mac, installation and account. The controller never assigns or reconstructs it.

A launch progresses from requested to waiting for the existing start operation (if needed), then to an authorized ready target and one native handoff. Stale permissions, expired credentials, a failed start, an unusable guest or an invalid folder end the attempt. Only a fresh explicit action may initiate a retry after terminal failure. Existing operation records carry power intent. Handoff itself needs no durable record, token, or second SSH identity.

## Durable stop intent

Migration 00048 records `automatic_start_blocked` and `last_manual_stop_version` on the workspace in SQLite and PostgreSQL. Accepting a manual or inactivity stop sets the block and records the new workspace version in the same transaction as the operation. An authorized deliberate start clears the block. The recorded stop version stays in place so a connection already waiting before that stop can be rejected even after a subsequent restart. For older inactivity stops, SSH admission reads the latest recorded power operation for this generation. During upgrade, a stopped workspace inherits a block if its latest recorded power operation for the current generation unambiguously identifies a manual stop.

## Task activity

Maintain ephemeral observations per current workspace generation and primary container. The guest tracks whether its last *conclusive* aggregate was active or quiescent and the most recent reportable event or observation time. The first conclusive quiescent sample following observed work produces a single terminal renewal. Multiple sessions share one aggregate. No per-task content is stored in the controller.

| Observation | Activity effect |
| --- | --- |
| At least one currently working task | Record the sample time. Repeat while working, including when the Mac disconnects. |
| Last working task finishes, stops, or waits for a human | Record the time the transition is observed once. The full idle interval starts here unless another recognized activity advances it. |
| Turn starts and ends between two status samples | Two quiet samples cannot establish the intervening turn. The clock keeps its prior value unless another recognized input advances it. |
| Repeated idle/waiting/finished, or first conclusive idle sample with no new activity evidence | Generate no new activity. |
| Probe error, incomplete enumeration, incompatible runtime or unknown status | No synthetic time and no invented transition. Discard expired samples. Retry at the bounded cadence. |
| New primary, generation change, or workspace stop | Clear the old aggregate and event. Fence any late result to its original target. |

A current active task wins over an idle sibling. The controller applies validated observation time to the workspace’s existing monotonic activity clock and retention deadline. Disabling the organization setting leaves that clock and all existing activity sources in operation. [Guest protocol](../001-shiftbox-mvp/contracts/guest-protocol.md) · [Feature activity contract](contracts/guest.md)
