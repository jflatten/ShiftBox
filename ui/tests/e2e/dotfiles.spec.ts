import { execFile } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { readFile } from 'node:fs/promises';
import { promisify } from 'node:util';
import { expect, test, type Page } from '@playwright/test';

const endpoint = '/api/v1/account/dotfiles';
const ownerState = process.env.SHIFTBOX_DOTFILES_OWNER_STATE;
const secondState = process.env.SHIFTBOX_DOTFILES_SECOND_STATE;
const ownerRepo = process.env.SHIFTBOX_DOTFILES_OWNER_REPO;
const secondRepo = process.env.SHIFTBOX_DOTFILES_SECOND_REPO;
const deniedRepo = process.env.SHIFTBOX_DOTFILES_DENIED_REPO;

test.use({ channel: 'chrome', trace: 'off', video: 'off', screenshot: 'off' });
test.skip(({ browserName }) => browserName !== 'chromium', 'Use one browser for the shared fixture accounts.');

async function putFromForm(page: Page, action: () => Promise<void>) {
  const [response] = await Promise.all([
    page.waitForResponse(res => new URL(res.url()).pathname === endpoint && res.request().method() === 'PUT'),
    action(),
  ]);
  return response;
}

function repositoryField(page: Page) {
  return page.getByRole('region', { name: 'Workspace dotfiles' }).getByRole('textbox', { name: 'Dotfiles repository' });
}

async function saveRepository(page: Page, repository: string) {
  const field = repositoryField(page);
  if ((await field.inputValue()).replace(/\.git$/, '').toLowerCase() === repository.replace(/\.git$/, '').toLowerCase()) {
    return field.inputValue();
  }
  await field.fill(repository);
  const response = await putFromForm(page, () => page.getByRole('button', { name: 'Save dotfiles' }).press('Enter'));
  expect(response.ok(), 'the owner can save a verified repository').toBe(true);
  const { repositoryUrl }: { repositoryUrl: string } = await response.json();
  expect(repositoryUrl.replace(/\.git$/, '').toLowerCase()).toBe(repository.replace(/\.git$/, '').toLowerCase());
  await page.reload();
  await expect(repositoryField(page)).toHaveValue(repositoryUrl);
  return repositoryUrl;
}

async function initialPreference(page: Page) {
  const session = await page.request.get('/api/v1/session');
  expect(session.ok(), 'use a signed-in fixture account').toBe(true);
  const { csrfToken, user }: { csrfToken: string; user: { id: string; role: string } } = await session.json();
  expect(user.id).toBeTruthy();
  expect(user.role, 'qualification uses ordinary member accounts').toBe('member');
  const response = await page.request.get(endpoint);
  expect(response.ok()).toBe(true);
  const { repositoryUrl }: { repositoryUrl: string | null } = await response.json();
  return { csrfToken, userId: user.id, repositoryUrl };
}

// Two real sessions save different repositories. A failed replacement and a subsequent
// clear must survive reload without changing the second owner's personal preference.
test('personal dotfiles persist across reload and stay scoped to the signed-in owner', async ({ browser, baseURL }) => {
  test.skip(!process.env.SHIFTBOX_TEST_URL || !ownerState || !secondState || !ownerRepo || !secondRepo || !deniedRepo,
    'Supply two signed-in storage states plus readable and denied provider repositories for the test deployment.');
  const origin = new URL(baseURL!).origin;
  const options = { baseURL: origin, ignoreHTTPSErrors: ['localhost', '127.0.0.1'].includes(new URL(origin).hostname) };
  const owner = await browser.newContext({ ...options, storageState: ownerState });
  const second = await browser.newContext({ ...options, storageState: secondState });
  try {
    const pages = await Promise.all([owner.newPage(), second.newPage()]);
    const [firstPage, secondPage] = pages;
    const saved = await Promise.all(pages.map(initialPreference));
    expect(saved[0].userId).not.toBe(saved[1].userId);
    expect(ownerRepo!.toLowerCase().replace(/\.git$/, '')).not.toBe(secondRepo!.toLowerCase().replace(/\.git$/, ''));
    try {
      await Promise.all(pages.map(page => page.goto('/account/')));
      // Exercise an actual change even if the live fixtures already use these URLs.
      for (const [index, page] of pages.entries()) {
        if (saved[index].repositoryUrl) {
          const clear = await putFromForm(page, () => page.getByRole('button', { name: 'Clear dotfiles' }).press('Enter'));
          expect(clear.ok()).toBe(true);
          await expect(repositoryField(page)).toHaveValue('');
        }
      }
      const secondValue = await saveRepository(secondPage, secondRepo!);
      const firstValue = await saveRepository(firstPage, ownerRepo!);
      await repositoryField(firstPage).fill(deniedRepo!);
      const denied = await putFromForm(firstPage, () => firstPage.getByRole('button', { name: 'Save dotfiles' }).press('Enter'));
      expect(denied.ok(), 'an inaccessible replacement must be rejected').toBe(false);
      await expect(firstPage.getByRole('region', { name: 'Workspace dotfiles' }).getByRole('alert')).toContainText(/access|repository/i);
      await expect(repositoryField(firstPage)).toBeFocused();
      await expect(repositoryField(firstPage)).toHaveAttribute('aria-invalid', 'true');
      await firstPage.reload();
      await expect(repositoryField(firstPage)).toHaveValue(firstValue);
      const clear = await putFromForm(firstPage, () => firstPage.getByRole('button', { name: 'Clear dotfiles' }).press('Enter'));
      expect(clear.ok()).toBe(true);
      await firstPage.reload();
      await expect(repositoryField(firstPage)).toHaveValue('');
      await secondPage.reload();
      await expect(repositoryField(secondPage)).toHaveValue(secondValue);
    } finally {
      for (const [index, page] of pages.entries()) {
        const initial = saved[index];
        const restored = await page.request.put(endpoint, {
          headers: { Origin: origin, 'X-CSRF-Token': initial.csrfToken },
          data: { repositoryUrl: initial.repositoryUrl },
        });
        expect.soft(restored.ok(), 'restore the fixture account preference').toBe(true);
      }
    }
  } finally {
    await Promise.all([owner.close(), second.close()]);
  }
});

type PersonalFixture = { repository: string; marker: string };
type LaunchFixture = {
  projectName: string; projectRepository: string; first: PersonalFixture; second: PersonalFixture; timeoutRepository: string;
};
const launchFixture = process.env.SHIFTBOX_DOTFILES_LAUNCH_FIXTURE;
const startup = 12 * 60_000;
const runSSH = promisify(execFile);

async function readLaunchFixture(): Promise<LaunchFixture> {
  const fixture: LaunchFixture = JSON.parse(await readFile(launchFixture!, 'utf8'));
  for (const repository of [fixture.first.repository, fixture.second.repository, fixture.projectRepository, fixture.timeoutRepository]) {
    if (!/^https:\/\/(?:github\.com|bitbucket\.org)\/[\w.-]+\/[\w.-]+$/.test(repository)) throw new Error('Expected credential-free fixture clone URLs');
  }
  expect(new URL(fixture.first.repository).hostname).not.toBe(new URL(fixture.projectRepository).hostname);
  for (const { marker } of [fixture.first, fixture.second]) expect(marker).toMatch(/^[\w-]{1,32}$/);
  expect(fixture.first.marker).not.toBe(fixture.second.marker);
  return fixture;
}

async function deleteTestWorkspace(page: Page, origin: string, id: string, name: string, csrf: string) {
  const path = '/api/v1/workspaces/' + id;
  const key = randomUUID();
  await expect.poll(async () => {
    const response = await page.request.get(path);
    if (response.status() === 404) return 'deleted';
    expect(response.ok()).toBe(true);
    const row = await response.json();
    expect(row.name, 'only clean up the unique workspace created by this test').toBe(name);
    if (row.observedState === 'deleted' || row.desiredState === 'deleted') return row.observedState;
    const deletion = await page.request.post(path + '/actions/delete', {
      headers: { Origin: origin, 'X-CSRF-Token': csrf, 'If-Match': '"' + row.version + '"', 'Idempotency-Key': key },
      data: { confirmDataLoss: true },
    });
    if (![202, 409, 412].includes(deletion.status())) throw new Error('Workspace cleanup returned ' + deletion.status() + ' for ' + id);
    return 'deleting';
  }, { timeout: startup, intervals: [2000, 5000], message: 'Delete disposable workspace ' + name + ' (' + id + ')' }).toBe('deleted');
}

async function withWorkspace(page: Page, fixture: LaunchFixture, repository: string,
  check: (workspaceId: string, ownerId: string, name: string, launchedAt: number) => Promise<void>) {
  const { userId, csrfToken, repositoryUrl } = await initialPreference(page);
  await page.goto('/account/');
  const origin = new URL(page.url()).origin;
  const name = 'dotfiles-' + randomUUID().slice(0, 8);
  let workspaceId = '';
  try {
    await saveRepository(page, repository);
    await page.goto('/workspaces/?launch=1');
    await page.getByRole('button', { name: 'Launch workspace for ' + fixture.projectName, exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'Review launch' });
    await expect(dialog.getByText(fixture.projectRepository, { exact: true })).toBeVisible();
    await dialog.getByRole('textbox', { name: /Workspace name/ }).fill(name);
    const launchedAt = performance.now();
    const [response] = await Promise.all([
      page.waitForResponse(r => new URL(r.url()).pathname === '/api/v1/workspaces' && r.request().method() === 'POST'),
      dialog.getByRole('button', { name: 'Launch workspace', exact: true }).click(),
    ]);
    expect(response.status()).toBe(202);
    workspaceId = (await response.json()).workspaceId;
    expect(workspaceId).toMatch(/^[a-f0-9-]{36}$/);
    await expect(page).toHaveURL(origin + '/workspaces/?id=' + workspaceId);
    await check(workspaceId, userId, name, launchedAt);
  } finally {
    try {
      const restore = await page.request.put(endpoint, { headers: { Origin: origin, 'X-CSRF-Token': csrfToken }, data: { repositoryUrl } });
      expect(restore.ok(), 'restore the saved personal preference').toBe(true);
    } finally {
      if (workspaceId) await deleteTestWorkspace(page, origin, workspaceId, name, csrfToken);
    }
  }
}

// Open the first integrated shell and obtain a per-command receipt from its accessible output.
async function firstTerminal(page: Page) {
  await page.bringToFront();
  const [workbench] = await Promise.all([
    page.context().waitForEvent('page', { timeout: startup }),
    page.getByRole('button', { name: 'Open VS Code in a new tab' }).click({ timeout: startup }),
  ]);
  await workbench.bringToFront();
  await expect(workbench.locator('.monaco-workbench')).toBeVisible({ timeout: startup });
  const trust = workbench.getByRole('dialog', { name: /Do you trust the authors/ });
  if (await trust.isVisible()) await trust.getByRole('button', { name: /Yes, I trust/ }).click();
  await workbench.keyboard.press('F1');
  const palette = workbench.locator('.quick-input-widget input:visible');
  await palette.fill('>Terminal: Create New Terminal');
  await workbench.getByRole('option', { name: /Terminal: Create New Terminal/ }).first().click();
  const allow = workbench.getByRole('button', { name: 'Trust Folder & Continue' });
  const active = workbench.locator('.terminal-wrapper.active:visible');
  await expect.poll(async () => (await allow.isVisible()) ||
    (await active.locator('.xterm-accessibility-tree').allTextContents()).some(text => /[$#]/.test(text)),
  { timeout: 60_000 }).toBe(true);
  if (await allow.isVisible()) await allow.click();

  async function run(command: string, timeout: number) {
    const nonce = randomUUID().slice(0, 8);
    // VS Code can mount a generic "Terminal input" beside the live shell during restoration.
    const input = active.getByRole('textbox', { name: /^Terminal \d+\b/ }).first();
    await workbench.bringToFront();
    await input.focus({ timeout });
    await expect(input).toBeFocused({ timeout });
    await workbench.keyboard.type(command + "; printf 'SB%s:%s\\n' '" + nonce + "' \"$?\"");
    await workbench.keyboard.press('Enter');
    // A restored tab can move the widget or update its title after Enter.
    // The random receipt identifies its output even if another tab is active.
    const status = new RegExp('SB' + nonce + ':([0-9]+)');
    const output = workbench.locator('.xterm-accessibility-tree').filter({ hasText: status }).first();
    await expect(output).toBeAttached({ timeout });
    const text = await output.textContent({ timeout });
    expect(text?.match(status)?.[1], 'terminal command exit status').toBe('0');
    return text;
  }

  // Reconnect may initially paint a previous prompt while restoring terminals.
  // Retry only a harmless round trip and issue each real command exactly once.
  await expect(() => run(':', 3000)).toPass({ timeout: 60_000, intervals: [500] });
  return (command: string) => run(command, 60_000);
}

async function checkPersonalShell(page: Page, personal: PersonalFixture, priorBuild?: string) {
  const terminal = await firstTerminal(page);
  // The controlled Dockerfile creates a random build nonce. Equal nonces across
  // different machines prove the same built image served both owners.
  const receipt = randomUUID().slice(0, 8);
  const remote = personal.repository.replace(/\.git$/, '') + '.git';
  const output = await terminal([
    'test "$SHIFTBOX_DOTFILES_SAMPLE" = ' + personal.marker,
    'test "$(cat ~/.shiftbox-dotfiles-installs)" = ' + personal.marker,
    'test ! -e ~/.shiftbox-unexpected-second-installer',
    'test "$(git -C ~/dotfiles remote get-url origin)" = ' + remote,
    'printf "IMG%s=%s\\n" ' + receipt + ' "$(cat /usr/local/share/shiftbox-dotfiles-build-id)"',
  ].join(' && '));
  const build = output?.match(new RegExp('IMG' + receipt + '=([a-f0-9-]{36})'))?.[1];
  expect(build, 'expected a UUID created once by the project Dockerfile').toBeTruthy();
  if (priorBuild) expect(build).toBe(priorBuild);
  await page.getByRole('tab', { name: 'Logs', exact: true }).click();
  await expect(page.getByText('Dotfiles installed.', { exact: true })).toHaveCount(1, { timeout: 60_000 });
  return { build: build!, terminal };
}

// Closing the panel drops its stream. End the first reopened connection before
// it carries any data so Chromium must reconnect to the real owner endpoint.
async function checkLogsReconnect(owner: Page, otherMember: Page, workspace: string) {
  const url = new URL('/api/v1/workspaces/' + workspace + '/logs', owner.url()).href;
  const denied = await otherMember.request.get(url, { headers: { Accept: 'text/event-stream' }, timeout: 10_000 })
    .catch(() => { throw new Error('The other Member did not receive a bounded Logs denial.'); });
  try {
    expect(denied.status(), 'another Member cannot discover or stream these workspace logs').toBe(404);
    expect((await denied.json()).code).toBe('workspace.not_found');
  } finally {
    await denied.dispose();
  }
  const panel = owner.getByRole('region', { name: 'Workspace logs' });
  await owner.getByRole('tab', { name: 'Overview', exact: true }).click();
  await expect(panel).toHaveCount(0);
  let disconnected = false;
  await owner.route(url, async route => {
    disconnected = true;
    await route.fulfill({ contentType: 'text/event-stream', body: 'retry: 100\n\n' });
  }, { times: 1 });
  await owner.getByRole('tab', { name: 'Logs', exact: true }).click();
  const result = panel.getByText('Dotfiles installed.', { exact: true });
  await expect(result).toHaveCount(1, { timeout: 60_000 });
  await expect(result).toBeVisible();
  expect(disconnected, 'the browser reconnected after the first stream ended').toBe(true);
}

async function managedAlias(page: Page, workspace: string, account: string, name: string) {
  const origin = new URL(page.url()).origin;
  const alias = 'shiftbox-' + name;
  // The browser's copy-SSH dialog waits for readiness. Inspect the helper's
  // already-saved OpenSSH stanza directly so the handshake can start earlier.
  await expect.poll(async () => {
    const { stdout } = await runSSH('ssh', ['-G', alias], { timeout: 5000 });
    const proxy = stdout.split(/\r?\n/).find(line => line.startsWith('proxycommand '));
    return !!proxy && [workspace, account, origin].every(binding => proxy.includes(binding));
  }, { timeout: 120_000, intervals: [1000, 2000] }).toBe(true);
  return alias;
}

// Both owners launch the same private project revision. The identical build nonce,
// distinct shell markers, authenticated remotes and one-line counters prove isolation.
test('private cross-provider dotfiles personalize the first terminal for two owners of one cached image', async ({ browser, baseURL }) => {
  test.skip(!launchFixture || !ownerState || !secondState || !process.env.SHIFTBOX_TEST_URL, 'Provide the cross-provider launch fixture and signed-in accounts.');
  test.setTimeout(85 * 60_000);
  const fixture = await readLaunchFixture();
  const warmupBuild = process.env.SHIFTBOX_DOTFILES_WARMUP_BUILD_ID;
  if (warmupBuild !== undefined) {
    expect(warmupBuild, 'expected the UUID read from the operator warm-up terminal').toMatch(/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/);
  }
  const contexts = await Promise.all([ownerState, secondState].map(storageState => browser.newContext({ baseURL, storageState })));
  try {
    const [first, second] = await Promise.all(contexts.map(context => context.newPage()));
    expect((await initialPreference(first)).userId).not.toBe((await initialPreference(second)).userId);
    await withWorkspace(first, fixture, fixture.first.repository, async workspace => {
      const { build, terminal } = await checkPersonalShell(first, fixture.first, warmupBuild);
      await checkLogsReconnect(first, second, workspace);
      await terminal("printf '%s\\n' local-change > ~/dotfiles/.shiftbox-test-local");
      await withWorkspace(second, fixture, fixture.second.repository, async secondWorkspace => {
        await checkPersonalShell(second, fixture.second, warmupBuild ?? build);
        await checkLogsReconnect(second, first, secondWorkspace);
      });
      await first.getByRole('button', { name: 'Rebuild container' }).click({ timeout: startup });
      await expect(first.getByRole('button', { name: 'Rebuild the development container: Completed', exact: true })).toBeVisible({ timeout: startup });
      const rebuilt = await firstTerminal(first);
      await rebuilt('test "$(cat ~/dotfiles/.shiftbox-test-local)" = local-change && test "$(cat ~/.shiftbox-dotfiles-installs)" = ' + fixture.first.marker);
    });
  } finally {
    await Promise.all(contexts.map(context => context.close()));
  }
});

// The first saved SSH connection opens a shell with the owner's personal marker.
test('saved SSH opens the first shell with the private dotfiles marker', async ({ browser, baseURL }) => {
  test.skip(!launchFixture || !ownerState || !process.env.SHIFTBOX_TEST_URL, 'Provide the cross-provider fixture and a helper paired as the first Member.');
  test.setTimeout(40 * 60_000);
  const fixture = await readLaunchFixture();
  const context = await browser.newContext({ baseURL, storageState: ownerState });
  try {
    const page = await context.newPage();
    await withWorkspace(page, fixture, fixture.first.repository, async (workspace, account, name) => {
      const alias = await managedAlias(page, workspace, account, name);
      const { stdout } = await runSSH('ssh', ['-o', 'BatchMode=yes', alias,
        "bash -ic 'test \"$SHIFTBOX_DOTFILES_SAMPLE\" = " + fixture.first.marker + " && echo dotfiles-ssh-personalized'"], { timeout: startup });
      expect(stdout.trim()).toBe('dotfiles-ssh-personalized');
    });
  } finally {
    await context.close();
  }
});

// Start stock OpenSSH against the real saved helper alias before installation finishes.
// One process must survive the full timeout and receive a working shell on that attempt.
test('saved SSH stays connected through the five-minute dotfiles timeout', async ({ browser, baseURL }) => {
  test.skip(!launchFixture || !ownerState || !process.env.SHIFTBOX_TEST_URL, 'Provide the timeout fixture and a paired local helper.');
  test.setTimeout(40 * 60_000);
  const fixture = await readLaunchFixture();
  const context = await browser.newContext({ baseURL, storageState: ownerState });
  try {
    const page = await context.newPage();
    await withWorkspace(page, fixture, fixture.timeoutRepository, async (workspace, account, name, launchedAt) => {
      await page.getByRole('tab', { name: 'Logs', exact: true }).click();
      await expect(page.getByText('Live', { exact: true })).toBeVisible();
      const timedOut = page.getByText(/^Dotfiles installation timed out after five minutes\./);
      const alias = await managedAlias(page, workspace, account, name);
      const connection = runSSH('ssh', ['-o', 'BatchMode=yes', '-o', 'ConnectionAttempts=1', alias,
        // PID 1 starts in this fresh final container before the personal claim. This
        // measures real guest time even when alias discovery finishes after cloning.
        'test "$(ps -o etimes= -p 1)" -ge 300 && test -d ~/dotfiles/.git && echo dotfiles-ssh-ready && sleep 15 && test ! -e ~/.shiftbox-dotfiles-late'],
      { timeout: startup });
      // The paired helper prints this only after this connection joins a pending admission.
      // Observe the durable timeout on the already-live log stream after joining the wait.
      let progress = '';
      connection.child.stderr?.on('data', chunk => { progress += String(chunk); });
      try {
        const [terminal] = await Promise.all([
          connection,
          (async () => {
            await expect.poll(() => progress, { timeout: 60_000 }).toContain('Waiting for workspace SSH');
            await expect(timedOut).toHaveCount(0);
            await expect(timedOut).toHaveCount(1, { timeout: startup });
            expect(performance.now() - launchedAt, 'the first launch spent the full personal setup budget').toBeGreaterThanOrEqual(5 * 60_000);
          })(),
        ]);
        expect(terminal.stdout.trim()).toBe('dotfiles-ssh-ready');
      } finally {
        if (connection.child.exitCode === null) connection.child.kill();
      }
    });
  } finally {
    await context.close();
  }
});
