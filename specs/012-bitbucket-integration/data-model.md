# Data model

- **Installation registration.** One active consumer per installation. Persist enablement, key and encrypted secret with an installation-bound identity. Disable or replacement fences pending authorizations and token use. Never return the saved secret.
- **Developer grant.** One current connection per owner for the active registration. Store encrypted access/refresh tokens, expiry and a version used to prevent stale renewal or release. States distinguish connected, disconnected and reconnect required. A transient network failure preserves retryability.
- **Consent attempt.** Expiring, single-use state bound to owner, provider, registration and management callback. A stale callback cannot revive a disconnected or replaced grant.
- **Project and workspace.** Existing revision and workspace snapshot hold the repository URL, ref and config path. Resolve the provider from that source. Keep existing GitHub rows and retained checkout receipts valid.
- **Cache evidence.** Carry the canonical provider-qualified repository, resolved commit, verified config digest and owner authorization version into existing project-scoped cache checks.
