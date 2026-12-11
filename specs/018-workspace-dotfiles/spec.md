# Feature Specification: Personal workspace dotfiles

**Feature** `018-workspace-dotfiles` · **Branch** `main` · **Created** 2026-12-10 · **Status** Approved for planning

Developers want their own shell, editor and tool settings in every new workspace. One personal Git repository supplies those settings across projects. This specification records the approved decisions Q1–Q9.

## User Scenarios & Testing

### User Story 1 — Choose my dotfiles in Personal settings (Priority: P1)

A developer opens Personal settings, saves one repository and sees the saved choice after reloading. This is the entry point for every personalized launch.

**Independent test.** Save and reload a private repository, attempt an inaccessible replacement, then clear and reload the field.

1. **Given** a connected developer with read access, **when** they save a supported public or private HTTPS repository, **then** the saved repository appears after reload.
2. **Given** a saved repository, **when** the replacement URL is invalid, the provider is unavailable or disconnected, or access is denied, **then** the developer sees the reason and a corrective action, and reload shows the previous value.
3. **Given** two accounts, **when** each opens Personal settings, **then** each sees and can change only their own choice. A developer can clear it even after disconnecting from the provider.

### User Story 2 — Open a personalized first session (Priority: P1)

A developer launches a project and opens the IDE or SSH. Their first shell sees the settings applied by their installer. Their personal repository can live on the other supported Git provider.

**Independent test.** Launch with a fixture installer that writes a shell setting. Hold the installer and project readiness independently. In both completion orders, verify access timing and the setting in the first IDE terminal and SSH shell.

1. **Given** the final development container and developer home are ready, **when** project startup hooks begin, **then** personal setup can run concurrently. Neither setup waits for the other to finish before starting.
2. **Given** either project readiness or personal setup is still pending, **when** the developer attempts the first connection, **then** both IDE and SSH wait. Once the project is ready and personal setup has ended, otherwise healthy services become available.
3. **Given** a project and a private dotfiles repository on different providers, **when** both integrations and owner connections permit access, **then** the correct personal repository is installed in either provider direction.
4. **Given** several supported installers, **when** installation runs, **then** exactly the first match runs. A repository with no installer produces only the checkout. A launch without a preference uses the usual readiness behavior.

### User Story 3 — Recover and keep my personal setup (Priority: P2)

A developer can open a healthy project after a dotfiles failure, diagnose the cause in workspace Logs and recover manually. Their edits and original repository follow the workspace across sessions.

**Independent test.** Exercise installer failure and timeout, change the preference from repository A to B, and pull A inside the original workspace after rebuilding with an uncommitted edit.

1. **Given** a bad clone, failing installer or timeout, **when** the attempt ends, **then** Logs identify what happened, and IDE and SSH can open as soon as the project is ready.
2. **Given** partially applied changes and an interrupted attempt, **when** the workspace recovers, **then** the owner can inspect and repair the files. Automatic startup does not run the installer a second time.
3. **Given** a local edit, **when** the developer reconnects, stops and starts, or rebuilds, **then** the checkout and edit survive. The developer can manually pull and rerun the installer.
4. **Given** workspace A launched with repo A, **when** the owner switches to repo B or clears the preference, **then** only new launches take the new choice. Workspace A can still pull A while authorized. Disconnecting the provider prevents fresh credential delivery.

### Edge Cases

- An existing entry at `~/dotfiles`, including a symlink, is preserved. Logs explain the skipped attempt.
- A loss of repository access or provider disconnection between save and the automatic clone, including for a public repository, produces a recoverable dotfiles failure. A separate project startup failure still follows ordinary project recovery.
- A newly launched workspace on an older guest that cannot install dotfiles reports the compatibility failure in Logs and continues ordinary project startup.
- A script waiting for input shares the same five-minute budget as its clone. A missing installer is a successful clone-only outcome.
- An older workspace without a recorded dotfiles choice has the same behavior as a workspace launched with the field empty.

## Requirements

### Functional Requirements

- **FR-001** Give each signed-in developer one optional repository in Personal settings, with save, change, clear and reload persistence. Derive ownership from the signed-in account.
- **FR-002** Accept credential-free HTTPS clone URLs on GitHub.com and Bitbucket Cloud. Verify current owner read access before saving, including public repositories. Preserve the saved value on failure and permit clear without a provider check.
- **FR-003** Capture the owner's repository choice when a new workspace launch is accepted. Use that choice throughout the workspace's life.
- **FR-004** Support same-provider and cross-provider repositories through the owner's configured connections. Authorize fresh credentials only for the workspace's project or recorded personal repository under current owner access.
- **FR-005** Start the automatic attempt once, as early as the primary development container and its retained developer home allow, in parallel with project setup. Run as the configured developer without an interactive terminal.
- **FR-006** Clone the repository's default branch into `~/dotfiles`. From its root run the first matching root-level file in this order: `install.sh`, `install`, `bootstrap.sh`, `bootstrap`, `setup.sh`, `setup`. A selected file that cannot execute produces an installer failure. Leave a clone-only checkout when none matches. Preserve any existing target, including one created concurrently by project setup.
- **FR-007** On first launch, admit normal IDE and SSH connections only after the project reaches its ordinary readiness point and the dotfiles attempt ends. Skip this additional wait when no repository was selected.
- **FR-008** Limit clone and install together to five minutes. End a timed-out attempt, surface skipped, interrupted, failed and successful outcomes in workspace Logs, and allow manual recovery. Dotfiles failure alone must permit access to an otherwise ready workspace.
- **FR-009** Preserve edits and the checkout across reconnect, stop/start and rebuild. Avoid automatic reinstall or update on these events, including after an interrupted attempt.
- **FR-010** Allow manual pull and installer execution in an existing workspace after preference changes. Recheck authorization for fresh credentials and stop delivery on disconnect or loss of access.

### Key Entities

- **Personal dotfiles preference** — the developer's optional repository for future workspaces.
- **Workspace dotfiles choice** — repository selected for one workspace at launch.
- **Automatic attempt** — the first-launch operation, its deadline and its outcome visible to the owner.

## Success Criteria

### Measurable Outcomes

- **SC-001** Save, rejected replacement and clear each produce the expected value after reload for two distinct users.
- **SC-002** Both cross-provider launch directions yield the expected personal setting in the first IDE terminal and SSH shell.
- **SC-003** In both completion orders, neither connection opens early. When personal setup ends first, reaching project readiness enables the existing service checks without another dotfiles wait. Verify this event order independently for IDE and SSH.
- **SC-004** A blocked installer exhausts a single five-minute allowance. In every tested dotfiles-only failure the owner can identify the outcome in Logs and open a healthy project.
- **SC-005** Across reconnect, stop/start and rebuild, a test installer's automatic invocation count stays at one and the developer's local edit survives. Changing A to B and clearing B each affect only subsequent launches.

## Assumptions

- A developer chooses and trusts the installer they run. It can use tools already in the container image. Tools installed by concurrent project hooks may become available later.
- The feature uses the existing provider integrations, owner access, network reachability and workspace storage policy. Tools installed outside retained storage may need manual reinstallation after rebuild.
- First-release configuration is personal and browser-based. Manual updates use ordinary Git commands inside the workspace.
