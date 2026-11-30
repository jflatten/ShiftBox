# Implementation Plan — Bitbucket Cloud integration

**Branch** `codex/bitbucket-integration` · **Date** 2026-11-30 · [Specification](spec.md)

## Summary

Add one optional controller-owned Bitbucket integration and personal OAuth grants. Derive provider selection from the recorded project URL at every credential and cache boundary. Preserve the existing GitHub endpoints, grants, templates and single-controller deployment.

## Technical Context

Go controller and guest, static Next.js/Mantine UI, PostgreSQL on AWS and SQLite in local tests. Use the existing protected storage, management authorization, guest mTLS, Git helper and built-image cache. Target the active repository toolchain. The release checkout uses rc6.shiftbox.dev. Keep validation focused on changed paths and reserve real account consent and the final workflow for the human-led review.

## Constitution Check

| Principle | Design and verification |
| --- | --- |
| Simplicity | Add provider-specific behavior at existing Git boundaries. No additional service or installation step. |
| Ownership | Resolve owner and source from controller records. Keep signing, renewal and consumer credentials outside guests. Disclose user-token reach before consent. |
| Preserve work | Disconnect fences delivery. Existing checkout, lifecycle and IDE access continue. Honor admission idempotency on retry. |
| Test first | Write commented tests for changed authority and failure paths before implementation. Validate the supported AWS combination with the user. |
| Visible workflows | Permissioned Integrations controls with masked secret, state chips, validation and reload. Personal settings and launch explain the required action. Use existing branding and Mantine components. |

Pre-design and post-design gates pass for planning. Live acceptance remains outstanding.

## Project Structure

| Area | Work |
| --- | --- |
| `internal/identity`, `internal/app`, `internal/web` | OAuth registration, personal connection, encrypted rotation, guest dispatch and admission. Follow app installation and authorized handler conventions. |
| `internal/template`, `internal/guest`, `cmd/shiftbox-agent` | Validate repository host/path once per trust boundary. Clone with host-specific HTTPS credentials. Configure an origin-specific helper in the retained checkout. |
| `internal/app/built_image_*.go`, `internal/identity` | Resolve authorized source and configuration by provider for cache lookup and publication. Verify immutable ref/config, compare digest, recheck current authority before serving. |
| `ui/features/admin`, `ui/app/account`, `ui/features/workspaces` | Integrations, personal consent and provider-aware launch messages. |
| `specs/001-shiftbox-mvp/contracts/openapi.yaml` | Extend canonical management API while keeping existing clients compatible. |

## Delivery sequence

1. Establish provider URL, identity and transport contracts. Implement settings and consent with focused tests.
2. Route Bitbucket admission, checkout, guest helper and cache calls using persisted project context. Preserve GitHub behavior and management APIs.
3. Check changed code locally. Prepare the selected AWS deployment, coordinate browser consent and walk through the [review](quickstart.md). The same controller and compatible guest must run for checkout.

[Research](research.md) · [Data model](data-model.md) · [Interfaces](contracts/bitbucket.md) · [Tasks](tasks.md)
