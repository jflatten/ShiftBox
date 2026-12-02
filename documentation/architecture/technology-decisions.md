# Technology decisions

This register explains which component owns each technology and where its build inputs are pinned. Use the selected release manifest for the deployed digest, regional AMI and compatibility information. The [original decision record](shiftbox-design-decisions.md) preserves the selection history.

## Controller and browser application

| Choice | Role and source |
| --- | --- |
| Go controller, agent and local helper | The controller serves HTTPS, APIs, authentication integration and the reverse proxy. Separate executables run in the workspace guest and on a paired developer Mac. [Go dependencies](../../go.mod) · [Commands](../../cmd/) |
| React, Next.js static export, TypeScript and Mantine | The browser application is built with Node and shipped as static assets in the controller image. Go serves production requests. Mantine controls use the shared ShiftBox branding and Carbon interaction guidance. [UI packages](../../ui/package.json) · [Controller build](../../platform/container/Dockerfile) |
| Dex and OIDC | The controller image packages the pinned Dex executable. Dex handles local credentials, local TOTP and upstream authentication. ShiftBox owns membership and resource authorization. [Image recipe](../../platform/container/Dockerfile) · [Identity and access](identity-access-and-browser-security.md) |

## Workspace platform and release artifacts

| Choice | Role and source |
| --- | --- |
| AWS CloudFormation and ECS on EC2 | One reviewed stack provisions the installation in an existing VPC. Separate controller and PostgreSQL services run on one host. Terraform manages the release publisher, qualification infrastructure and shared development registry. [Deployment](aws-deployment-architecture.md) |
| Packer and the Amazon plugin | The AWS recipe pins the builder and plugin and produces an Ubuntu 24.04 LTS Minimal amd64 workspace AMI. The release manifest binds the regional image IDs. Each workspace receives a private EC2 instance and independent encrypted disk. [AWS image recipe](../../platform/packer/aws/) |
| Docker, Dev Container CLI and systemd | The workspace image supplies the container runtime, CLI and supervised Go guest agent. Repository configuration selects one primary devcontainer. The agent supports signed compatible updates. [Toolchain](../../platform/packer/install-toolchain.sh) · [Guest unit](../../platform/guest/shiftbox-agent.service) |
| code-server | Supplies VS Code Browser inside the workspace. The image recipe consumes the version and checksum in the [code-server pin](../../platform/packer/code-server.env). |
| SSH and Claude Desktop | A paired macOS helper reaches the primary devcontainer through controller authorization and the guest tunnel. Claude Desktop requires an enabled installation and compatible guest. [Workspace access](../../docs/site/workspaces.md#opening-services-and-checking-progress) |
| OCI caching | The controller can retain public layers and project-scoped built images with a shared cache budget. [Storage and reuse](workspace-lifecycle-and-providers.md#storage-and-repair) |

## Identity, data and recovery

| Choice | Role and source |
| --- | --- |
| PostgreSQL, SQLite and Goose migrations | AWS uses stack-owned PostgreSQL over verified TLS, with distinct Dex and application roles and schemas. SQLite supports bootstrap and local demo stores. Goose versions the application schema. [Database model](shiftbox-database-erd.md) · [Migrations](../../migrations/) |
| Application-value encryption | The controller uses AES-256-GCM with a fresh nonce and contextual binding for protected values. The installation key stays outside the database. [Encryption implementation](../../internal/cryptostore/store.go) · [Key custody](operations-state-and-recovery.md#encryption-and-live-state-protection) |
| PostgreSQL client tools and age | The controller image packages PostgreSQL client tools. The backup service uses age passphrase encryption for a versioned archive of installation state, identity data and recoverable keys. [Image recipe](../../platform/container/Dockerfile) · [Backup implementation](../../internal/backup/backup.go) |
| Certbot, Route 53 and installation CA | Certbot handles managed browser certificate issuance and renewal. The controller uses installation-issued certificates for guest mTLS. Database TLS has its own trust configuration. [Certificates](certificates-and-guest-trust.md) |
| GitHub App and Bitbucket Cloud OAuth | Administrators configure each provider. The developer authorizes their own repository access. Provider refresh credentials stay in the control plane. [Templates, secrets and Git](templates-secrets-and-git.md) |

## Historical choices and qualification

The native Mac/UTM host, QEMU-based image production and media delivery belong to the legacy installation. The November decision record explains why they were selected originally. The current deployment baseline and exact-candidate validation requirements are defined in the [constitution](../../.specify/memory/constitution.md#architecture-constraints) and [release gates](validation-and-engineering-defaults.md#mandatory-release-validation).
