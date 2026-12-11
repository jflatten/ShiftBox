# Validate personal workspace dotfiles

Run these checks against an implementation of feature 018. The repository's [qualification procedure](../../platform/qualification/README.md) and [AWS development guide](../../platform/development/README.md) cover deployment and cleanup.

## Automated checks

From the repository root, with the project Go and Node toolchains and UI dependencies installed:

```sh
go test ./internal/database ./internal/identity ./internal/guest ./internal/workspace ./internal/workspacelog ./internal/web ./internal/app ./cmd/shiftbox-agent ./cmd/shiftbox-helper ./tests/contract
go test -race ./internal/guest ./internal/workspace
sh scripts/check-openapi.sh
npm --prefix ui run typecheck
npm --prefix ui test
```

For a local account check, build the browser assets with `npm --prefix ui run build`, then run `SHIFTBOX_DOTFILES_BROWSER=1 go test ./internal/web -run TestDotfilesPreferenceBrowser -count=1`. This uses installed Chrome, two signed-in SQLite-backed sessions, and deterministic upstream repository access.

Run the new signed-in browser scenarios using the existing Playwright environment configuration and `npm --prefix ui run test:e2e -- dotfiles.spec.ts`. Use deterministic barriers in guest and admission tests to hold either branch independently.

### Linux container qualification

Run the following block from the repository root with Docker available. The suite executes the mounted workspace command as the image’s non-root developer. It checks private clone and pull through both provider helpers, closed stdin, installer precedence, retained files, and cleanup after timeout or interruption. Git and credential fixtures communicate over loopback inside the container.

```sh
(
  set -eu
  artifacts=$(mktemp -d)
  trap 'rm -rf "$artifacts"' EXIT
  image=mcr.microsoft.com/devcontainers/base:ubuntu
  arch=$(go env GOARCH)
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -o "$artifacts/shiftbox" ./cmd/shiftbox-agent
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go test -c -o "$artifacts/guest.test" ./internal/guest
  docker run --rm --platform "linux/$arch" --network none --user vscode \
    --tmpfs /run/shiftbox-credentials:uid=1000,gid=1000,mode=0750,exec \
    -v "$artifacts/shiftbox:/run/shiftbox-credentials/shiftbox:ro" \
    -v "$artifacts/guest.test:/tmp/guest.test:ro" \
    -e SHIFTBOX_DOTFILES_CONTAINER_TEST=1 \
    "$image" /tmp/guest.test -test.run '^TestDotfiles' -test.v
)
```

## Live prerequisites

Verify the account with `aws sts get-caller-identity --profile shiftbox-testing --region us-east-2`. It must be `888293065132`. Inventory running deployments and select the intended stack and management URL per the repository instructions. Use a migrated controller and compatible guest, a signed-in test owner, a second account, a paired SSH helper and healthy private test projects on GitHub and Bitbucket. Both provider integrations must cover the intended fixtures.

For the signed-in preferences scenario set `SHIFTBOX_TEST_URL` to the selected management URL and point `SHIFTBOX_DOTFILES_OWNER_STATE` and `SHIFTBOX_DOTFILES_SECOND_STATE` at Playwright storage state files for two distinct active Member accounts. Supply different readable HTTPS URLs in `SHIFTBOX_DOTFILES_OWNER_REPO` and `SHIFTBOX_DOTFILES_SECOND_REPO`, and a valid clone URL inaccessible to the first account in `SHIFTBOX_DOTFILES_DENIED_REPO`. The scenario saves and restores both accounts' original preferences. Keep session files outside source control.

Prepare owner-readable fixture repositories on each provider. A success fixture has an executable root installer that appends one line to a counter in the retained home and adds a recognizable setting to the fixture shell's startup file. Include a lower-priority installer with a different marker. Use separate controlled fixtures for clone-only, nonzero exit and a process that waits beyond five minutes. Choose a shell whose startup file is read by both test sessions. Keep credentials out of fixtures and evidence.

For the launch and SSH browser scenarios, also set `SHIFTBOX_DOTFILES_LAUNCH_FIXTURE` to the path of a JSON fixture:

```json
{
  "projectName": "Private project",
  "projectRepository": "https://bitbucket.org/team/workspace.git",
  "first": { "repository": "https://github.com/team/personal-a.git", "marker": "github" },
  "second": { "repository": "https://github.com/team/personal-b.git", "marker": "second" },
  "timeoutRepository": "https://github.com/team/personal-timeout.git"
}
```

Use the repository URL shown in the project's launch dialog. Give both Member accounts launch access to the same private project revision. For the saved SSH scenarios, pair the local helper to the selected deployment as the first Member. Use a bash-based Linux fixture with VS Code terminal accessibility support and `ps -o etimes= -p 1` available to the developer. In the shared project Dockerfile, include `RUN cat /proc/sys/kernel/random/uuid > /usr/local/share/shiftbox-dotfiles-build-id`. Each successful installer appends its marker on one line in `~/.shiftbox-dotfiles-installs` and exports `SHIFTBOX_DOTFILES_SAMPLE` with that value from `~/.bashrc`. A lower-priority installer touches `~/.shiftbox-unexpected-second-installer`. The timeout fixture starts a child that waits 310 seconds before writing `~/.shiftbox-dotfiles-late`.

### Operator prewarm

Before the member journeys, use a separate administrator session to enable **Built devcontainer images** in **Infrastructure → Cache**. Launch the shared project revision once. Wait for the matching project to show a completed **Devcontainer build** under **Cached images**. In its IDE terminal, run `cat /usr/local/share/shiftbox-dotfiles-build-id`. Record the revision and UUID, then remove the warm-up workspace.

For qualification, export `SHIFTBOX_DOTFILES_WARMUP_BUILD_ID` with this UUID before running the two-owner test. The test requires both members’ first IDE terminals to report that exact build. With the variable unset, the test compares the two members’ values to each other. Use the corresponding warm-up UUID when switching projects.

Run `npm --prefix ui run test:e2e -- dotfiles.spec.ts --project=chromium` using only the two Member storage states. Select the two-owner browser, cache and rebuild journey with `--grep 'two owners of one cached image'`. Run the two saved SSH cases from the paired macOS login with `--grep 'saved SSH'`. The browser scenarios delete their workspaces and restore the original preferences. Repeat the cross-provider case with a second prewarmed fixture that selects the other project provider and swaps the personal repositories and markers.

## Run and observe

1. In Personal settings save the first private repository, reload, and verify the URL. Try an inaccessible repository, then reload again. Check the corrective message before reloading and the previous saved value after reloading. Sign in as the second account and confirm isolation. Verify keyboard-only save and clear, focus, and the announced validation error. Also save a readable public repository on each connected provider and verify that saving it while disconnected fails.
2. Launch a Bitbucket project with GitHub dotfiles. Attempt both IDE and SSH while installation is held and the project is ready. Release the installer. In the first shell on each path check the chosen setting, `git -C ~/dotfiles remote get-url origin`, and the counter. Only the highest-priority installer should have run.
3. Reverse the providers. Hold the required project hook while dotfiles finish, confirm both connections still wait, then release the project. Verify the timeline shows overlap and neither connection waits for optional later hooks. Use a fixture barrier or the automated admission tests for ordering evidence.
4. Repeat with no installer, an existing target, a public repository disconnected after save, a denied private clone, a nonzero exit and a timeout. Check workspace Logs for the distinct reason, both services for access, and the existing target for unchanged contents. Start a saved SSH connection using the refreshed managed alias before the timeout and keep the same connection attempt waiting. Verify that it opens after the five-minute limit once the project is otherwise ready. Verify the in-container process is gone and cannot write a late marker. Use the automated lost-acknowledgement and interrupted-agent tests to verify one terminal result and no replay.
5. Leave an uncommitted file in A. Switch to B and launch a second workspace. Clear the field and launch a third. Check that each has its original choice. Reconnect, stop/start and rebuild A, confirm the edit and counter survive, then run `git -C ~/dotfiles pull --ff-only` against a nonconflicting test update and manually rerun its installer. Disconnect the corresponding provider and verify fresh credential requests for A are denied. Repeat the fresh-credential check after revoking repository access.
6. With a warmed project image, launch as the second owner with different dotfiles. The two-owner test verifies each member’s marker and checkout, reopens each Logs panel, and interrupts its first connection before any events arrive. Chromium must reconnect and display one classified outcome. Each member’s direct Logs request for the other workspace must return HTTP 404. Verify controller-restart persistence in the automated receipt/stream tests.
7. Record the management URL, task revision, guest version, provider pairings, overlap/gate evidence, log outcomes and cleanup results. Remove test workspaces and fixture resources created for this run. Restore test-account preferences and connections.
