# Operations, state and recovery

[AWS deployment](aws-deployment-architecture.md) · [Operator upgrade and recovery guide](../../docs/site/upgrade-recovery.md)

## Deployment and database ownership

CloudFormation provisions the installation's PostgreSQL ECS service and encrypted retained installation volume. One active controller connects with verified database TLS. The application and Dex use separate roles and schemas in one database. Role-specific search paths and scoped privileges keep their migrations in the correct schema. SQLite remains available for restricted bootstrap and local demos. [AWS deployment](aws-deployment-architecture.md)

## First-run state machine

![Stack bootstrap, first administrator claim, activation and guarded restore](diagrams/setup-and-recovery.svg)

1. The operator executes the reviewed stack change set. The deployment prepares database TLS and browser trust, starts the services and exposes the management URL and setup claim secret reference.
2. At that URL the operator claims the first administrator and sets a password. The restricted browser workflow validates database TLS, schema access, certificate coverage and workspace capacity. Activation binds the installation to its configuration and requires fresh sign-in at the same URL.

A retry preserves the original installation and owner. The controller must never fall back to stale bootstrap state after activation. The [installation guide](../../docs/site/install.md) covers both browser access modes and regional release inputs.

## Encryption and live-state protection

Application secret values and persisted OAuth token material use authenticated encryption, contextual binding and key versions. Metadata is not promised field encryption. Keep a cryptographically random installation key in a protected persistent file outside the database, or accept an operator-supplied mounted key file. Do not bake a shared key into the executable/image or place the only key in a disposable container layer.

Enforce platform-appropriate ownership/permissions; a raw key should not appear in command-line arguments or diagnostic logs. Missing/wrong keys for existing ciphertext fail clearly. A key stored beside the application is not protection against a compromised controller account/root; it reduces database-only exposure. Application-key rotation is phase II, separately from TLS, GitHub token renewal and Dex signing-key behavior.

Dex's database contains identity-sensitive records not automatically covered by the application encryption layer. Production requires restricted access, verified DB TLS and encrypted installation storage. Authorized DB administrators can read live Dex records. Demo storage protection follows its host; make that limit visible. [Dex storage](https://dexidp.io/docs/configuration/storage/), [PostgreSQL encryption options](https://www.postgresql.org/docs/current/encryption-options.html)

## Backup contract

A manually initiated UI/CLI backup creates one independently password-encrypted management archive. The operator supplies and separately retains the password; ShiftBox does not retain it. ShiftBox uses age passphrase encryption with a versioned archive manifest and integrity checks. [age library](https://pkg.go.dev/filippo.io/age)

Include owned application and Dex data, configuration, schema/release compatibility, scoped role/search-path reconstruction information, encryption-key versions—including supplied mounted keys needed by the archive—and CA/trust/OIDC material required for recovery. The archive is highly sensitive even though its outer payload is encrypted. Exclude VM disks, unrelated PostgreSQL data/server state, developer file backups and external identity and repository-provider state.

A coordinated checkpoint briefly drains management/sign-in/background writes, including embedded identity and token-state mutations. Capture consistent schema snapshots plus matching local files; resume live activity once secured, then complete encryption/export. Workspace VMs keep computing. Avoid a privileged permanent DB backup account where scoped schema snapshots suffice. Role definitions and local keys are not automatically covered by one database dump.

The controller image bundles compatible PostgreSQL client utilities for scoped exports and restores. Use a shared consistent snapshot when separate scoped exports are necessary. For SQLite, use supported consistent backup/checkpoint operations; do not copy arbitrarily changing live files. Do not promise a fixed pause duration before testing. [PostgreSQL snapshots](https://www.postgresql.org/docs/current/functions-admin.html#FUNCTIONS-SNAPSHOT-SYNCHRONIZATION), [pg_dump](https://www.postgresql.org/docs/current/app-pgdump.html)

## Restore and authority recovery

AWS recovery restores the same installation using its retained volume, installation key, provider binding, matching controller build and an empty replacement PostgreSQL target. Keep the normal controller stopped. Validate the archive and target before activation, then use the private recovery listener for administrator review. [Recovery procedure](../../docs/site/upgrade-recovery.md#recover-from-a-failed-migration)

Validate the complete archive/password, version compatibility, keys, target ownership and DB prerequisites before activation. Recreate only owned schemas/roles. Never silently overwrite a supplied mounted key or unrelated DB; use a protected destination or the operator's validated matching key. A failed preactivation attempt remains recoverable.

Enter an administrator-reviewed recovery mode. Restored browser sessions, outstanding enrollment grants, stale revocations and obsolete permission state must not automatically regain authority. Gate management mutations, user workspace access and overdue deletion while reviewing identity/membership and reconciling provider resources. Running VMs may continue computing. OAuth refresh state in an old backup may already be invalid at the repository provider; revalidate/reconnect rather than claiming the archive reverses token rotation.

## Release and update safety

Preflight each release: platform/provider versions, image/agent compatibility, writable persistent storage, DB connectivity/privileges, backup utility compatibility, key access, browser certificate validity and internal CA lifetime. Preserve persistent state; no fresh installation beside the existing state by accident.

Before irreversible application or Dex schema changes, require a completed, verified management backup and satisfy the all-retained-workspaces-current gate. An old executable alone is not a safe rollback after migration. Recovery uses the matching older release and coordinated archive through the review gate; VM disks and external operations do not rewind. Dex migration rollback is not promised.

ECS manages service startup. Review the stack change set, preserve the retained volume and complete any required schema migration before switching the controller digest. Verify both ECS services, the installation identity and an authorized workspace connection after replacement. [Upgrade procedure](../../docs/site/upgrade-recovery.md#review-the-upgrade-change-set)

## Notices, administration and resource pressure

Admins publish systemwide notices. Users can read/dismiss them individually and retain history; dismissal neither proves understanding nor cancels maintenance. Certificate expiry warnings begin at 30 days remaining; expired/invalid certificates remain prominent until valid replacement. Maintenance deadline/progress stays visible on the workspace.

Archived templates are available only in a filtered admin view; existing workspaces retain captured provenance and authorized project-secret access. Permanent purge and owner-transfer features are deferred. Administrators can manage orphaned/archived templates without silently assigning another owner.

Audit and notice retention are configurable. Preserve current authorization, active maintenance, unresolved operations and workspace provenance independently of history cleanup. Storage pressure blocks new allocations and alerts; it creates no permission to delete retained workspace files, identity state or keys. Existing explicitly configured workspace-retention policy remains separate.

## Failure handling

| Failure | Required response |
| --- | --- |
| Controller/DB unavailable | No unsafe mutation or stale SQLite fallback; workloads may compute; proxy/secret reads can fail |
| Missing encryption key | Fail closed for dependent operations; retain ciphertext and offer local recovery |
| Backup cannot establish consistency | Fail visibly; no successful-backup claim or irreversible update based on it |
| Irreversible migration fails | Stop normal operation; use validated recovery procedure, not arbitrary binary rollback |
| Provider response lost | Reconcile authoritative inventory; retain reservations and operation identity |
| Disk pressure | Block new allocations, warn, preserve persistent state; do not silently purge user data |
| Certificate recovery cannot be verified | Block guest access, surface provider/clock/trust recovery; never accept expired identity alone |

See [validation and defaults](validation-and-engineering-defaults.md) for measurable release gates and [certificate recovery](certificates-and-guest-trust.md) for the long-offline path.
