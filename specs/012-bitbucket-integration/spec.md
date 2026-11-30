# Feature Specification — Bitbucket Cloud integration

**Branch** `codex/bitbucket-integration` · **Created** 2026-11-30 · **Status** Approved product scope (Q1–Q13)

## User Scenarios & Testing

### User Story 1 — Connect the installation and developer (P1)

An administrator enables Bitbucket after activation. Each developer consents with their own account. This makes a Bitbucket-only installation useful and keeps developer permissions personal.

**Independent test.** Save and reload Integrations, connect a member from Account, then reload Account. Confirm the saved states and member permissions.

1. Given a fresh installation, when the operator activates ShiftBox, setup succeeds with neither Git provider configured.
2. Given a Bitbucket workspace administrator, when they register the displayed callback and save valid credentials, the setting persists. A member cannot change it. Invalid input gives actionable feedback.
3. Given a signed-in member, when they start consent, they first see that code in their workspace can access other repositories covered by their Bitbucket permissions. Returning from consent connects only that member.

### User Story 2 — Launch and work on a shared project (P1)

A teammate launches a private project and runs ordinary Git commands in the IDE or terminal. This is the first usable end-to-end increment with US1.

**Independent test.** Share a private project with a writer, a reader and a member without repository access. Check push, read-only launch and denied launch respectively.

1. Given a saved project URL, ref and devcontainer path, launching selects its host automatically. A developer with repository read access can launch and pull. A writer can push to an allowed branch with no credential setup.
2. Given a public project, launching still requires a personal Bitbucket connection. A GitHub connection alone cannot authorize it.
3. Given unavailable consent, inaccessible repository or temporary provider outage, show the appropriate connect/reconnect, check URL/request access, or retry action before provisioning.

### User Story 3 — Recover access without losing work (P1)

A developer can keep editing through a disconnection and later push the same checkout. An administrator can disable delivery installation-wide.

**Independent test.** Make an unpushed edit, disconnect, reopen the IDE, reconnect and push the original edit. Repeat the delivery check for two users on installation disable.

1. Given expired access, the next Git operation renews the connection automatically when possible, including after controller restart. Permanent renewal failure prompts reconnection.
2. Given personal disconnect or installation disable, future credential delivery stops within its scope. Existing files and IDE access survive. Previously copied access tokens can remain valid at Bitbucket until expiry or revocation.

### User Story 4 — Reuse a verified project image (P2)

A developer with current access can launch using a cached project image. A private build must respect the same access boundary as its source.

**Independent test.** Publish a private project build, launch again, then remove source access and repeat. Also exercise a successful checkout with cache-only verification unavailable.

1. Given current access and matching verified source configuration, reuse the eligible build.
2. Given missing repository access, deny reuse. Given successful checkout but unverifiable cache evidence, build from that checkout.

### Edge Cases

A template grant and the author's Bitbucket connection cannot substitute for the launching developer's read access. A read-only developer can launch even when Bitbucket denies a push. A provider outage during renewal must allow retry. A disconnect during renewal must win over the late result.

## Requirements

### Functional Requirements

- **FR-001** Support optional Bitbucket Cloud and GitHub independently and together, including existing GitHub installations and projects.
- **FR-002** Let administrators configure one Bitbucket connection after activation with the displayed callback, key and write-only secret. Enforce permissions, validation and save/reload status.
- **FR-003** Let each developer connect one personal Bitbucket account independently of ShiftBox sign-in. Explain token reach before consent.
- **FR-004** Accept a Bitbucket Cloud HTTPS repository URL in the project form, with existing ref, default branch and devcontainer path choices. Select the provider from the saved repository.
- **FR-005** Require the launching developer's personal connection and confirmed read access before allocating a VM for either a private or public Bitbucket project. Surface distinct recovery actions.
- **FR-006** Make ordinary pull and authorized push work in the IDE and terminal from first launch without user configuration. Apply Bitbucket repository and branch rules.
- **FR-007** Deliver only the current owner access token for the workspace's source provider. Keep renewal and installation credentials in the controller and saved credentials encrypted. Prevent credential disclosure in management responses and logs.
- **FR-008** Renew automatically, persist the replacement across restarts, and distinguish retryable failure from a requirement to reconnect.
- **FR-009** Allow personal disconnect and administrative disable. Stop subsequent delivery for the affected users, retain local work and IDE access, and allow Git to resume in the same checkout after access is restored.
- **FR-010** Gate cache use on current source access and verified configuration. Reuse eligible images, deny unauthorized access and fall back to local build when only the cache check fails.

### Key Entities

Installation registration, developer connection, project revision, workspace owner and checkout, verified project image. A Bitbucket workspace names a repository namespace. A ShiftBox workspace is a developer's isolated environment.

## Success Criteria

### Measurable Outcomes

- **SC-001** One administrator can activate a Bitbucket-only installation, save and reload its settings and connect a member. A member cannot edit the installation connection.
- **SC-002** In a shared project, a writer pulls and pushes without manual credential configuration, a reader launches and pulls, and a member lacking repository access causes zero VM allocations.
- **SC-003** With both accounts connected, each of two projects receives credentials for exactly one provider. An unconnected user cannot launch a public Bitbucket project.
- **SC-004** Personal disconnect and installation disable preserve all unpushed edits in the review checkout. The restored owner can push from the same workspace.
- **SC-005** Demonstrate eligible cache reuse, denied reuse after access loss, and successful local build after a cache-only failure.

## Assumptions

Release scope is bitbucket.org Git over HTTPS. Pull requests and Pipelines stay in Bitbucket. SSH transport, Data Center, repository browsing and anonymous launch are outside this feature. Testers supply authorized Bitbucket accounts, repositories and an OAuth consumer for human-led checkout on rc6.shiftbox.dev.
