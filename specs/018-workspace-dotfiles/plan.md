# Implementation Plan: Personal workspace dotfiles

**Feature** `018-workspace-dotfiles` · **Checkout branch** `main` · **Date** 2026-12-10 · [Specification](spec.md)

## Summary

Add one owner-managed dotfiles URL to Personal settings and snapshot it at workspace admission. The guest clones and installs the owner's configuration once in the final primary container. Project setup runs concurrently. First IDE and SSH admission waits for the project readiness milestone and a terminal dotfiles outcome, with a single five-minute allowance for clone plus install.

## Technical Context

| Area | Plan |
| --- | --- |
| Runtime | Existing Go 1.27 controller and Linux guest, PostgreSQL for AWS and SQLite for local use. Use existing Git, Docker and Dev Container CLI. |
| Management UI | Extend the static Next.js/React/TypeScript account page, Mantine controls, existing session handling and TanStack Query. Update canonical OpenAPI and regenerate UI types. |
| Storage | Two optional URL columns, a durable first-launch claim on the guest disk and one nullable terminal outcome code on the workspace. The owner-only Logs view projects the stored code independently of the bounded in-memory console buffer. Keep checkout and local edits in the retained developer home. |
| Execution | Run using the configured developer, without a TTY and with stdin closed. Check current provider access before automatic clone, including public sources. Use argument-safe Git invocation and the workspace credential socket. Clone into an attempt-owned temporary sibling and publish it to the target with an atomic no-replace operation before running the installer there. If project setup wins the name, preserve its entry and report a skip. Clean up only the attempt-owned temporary checkout after failure or reconciliation. Run only the six root-level candidates in spec order. |
| Timing | Start after final home and helper availability, before waiting for required hooks. Apply the five-minute deadline to clone and installer together, including credential waits. Enforce cancellation inside the container. Keep ordinary project errors and independent service proofs intact. Align the managed SSH alias handshake timeout with the existing helper startup wait so a first connection can span the five-minute attempt. |
| Verification | Commented test-first Go unit/integration tests, database migration tests, UI Jest and Playwright checks, real private GitHub/Bitbucket and signed-in IDE/SSH qualification. |
| Deployment | Ship a compatible controller and guest agent/image through existing release mechanisms. Apply matching database migrations before switching the controller. Fresh installs keep the existing two operator steps. |

## Constitution Check

| Principle | Before research | After design |
| --- | --- | --- |
| Simplicity | Reuse existing UI, identity and guest paths. | Two optional URLs, one bounded outcome code, one first-launch worker and existing credential and report transports. |
| Ownership and trust | Controller owns the choice, grants and admission. | Derive owner from session or guest certificate, verify exact repositories, recheck grants and keep refresh credentials at the controller. Apply personal setup only to the final container and retained home, including on an image-cache hit. Verify that a second owner of the same project receives only their own setup. |
| Preservation and reconciliation | Preserve retained home and reconcile uncertain work. | Check target before cloning, record claim before side effects, recover pending work without replay. Repair, restart and rebuild preserve edits. |
| Test first | Require realistic failure and concurrency tests. | Tasks put commented tests before code. Live qualification exercises provider access, both entry paths, cleanup and persistence. |
| Visible workflow | Use discoverable personal controls and actionable failures. | Personal settings provides save/clear and inline validation. Workspace Logs report the terminal result. Verify keyboard access and reload. |

Both design reviews pass. Implementation and release verification are scheduled in the [tasks](tasks.md).

## Project Structure

### Documentation

[Specification](spec.md) · [Research decisions](research.md) · [Data model](data-model.md) · [Interface contracts](contracts/dotfiles.md) · [Qualification guide](quickstart.md) · [Implementation tasks](tasks.md)

### Source code

| Delivery slice | Integration points |
| --- | --- |
| Account settings | `internal/web`, `internal/app/management.go`, `internal/identity`, `ui/app/account/page.tsx`, `ui/features/git`, and the canonical OpenAPI under `specs/001-shiftbox-mvp/contracts/` |
| Persistence and authority | `migrations/{postgres,sqlite}`, `internal/workspace/launch.go`, `internal/guest/protocol.go`, `internal/web/credential_routes.go`, `internal/app/guest_server.go` |
| Installation and admission | `internal/guest/{controller_poll,agent_poll,devcontainer,executor,local_journal}.go`, `internal/workspace/service_startup.go`, `internal/web/workspace_logs.go`, `ui/features/workspaces/workspace-logs.tsx` and `cmd/shiftbox-helper/ssh_config.go` |
| End-to-end evidence | `ui/tests/e2e`, `platform/qualification` and the feature quickstart |

Deliver a working settings slice first. Next prove concurrent installation and both admission paths. Then verify interruption, lifecycle preservation, manual private pulls and the full AWS workflow.
