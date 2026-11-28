import { expect, test } from '@playwright/test';

// The administrator can create, rename, change membership and delete a group
// through navigation. Reload after each save to exercise the persisted view.
test('administers groups from the Users navigation section', async ({ page }) => {
  type Group = { id: string; name: string; memberIds: string[]; version: number };
  let saved: Group | undefined;
  await page.route('**/api/v1/**', async route => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    if (path.endsWith('/session')) return route.fulfill({ json: {
      user: { id: 'admin', role: 'administrator' }, mode: 'normal', installationState: 'active',
      permissions: ['user.list', 'group.list', 'group.manage'], csrfToken: 'fixture',
    } });
    if (path.endsWith('/admin/users')) return route.fulfill({ json: ['alice', 'bob'].map(id => ({
      id, primaryEmail: id + '@example.test', membershipState: 'active', credentialMode: 'local', role: 'member',
    })) });
    if (path.endsWith('/admin/groups') && request.method() === 'GET') return route.fulfill({ json: { items: saved ? [saved] : [] } });
    expect(request.headers()['x-csrf-token']).toBe('fixture');
    if (saved) expect(request.headers()['if-match']).toBe('"' + saved.version + '"');
    if (request.method() === 'DELETE') saved = undefined;
    else saved = { id: 'team', version: (saved?.version ?? 0) + 1, ...request.postDataJSON() };
    return route.fulfill({ status: 204 });
  });
  await page.goto('/users/');
  await page.getByRole('link', { name: 'Groups' }).click();
  await expect(page.getByRole('link', { name: 'Groups' })).toHaveAttribute('aria-current', 'page');
  await page.getByRole('button', { name: 'New group' }).click();
  const create = page.getByRole('dialog', { name: 'New group' });
  await create.getByLabel('Group name').fill('Engineering');
  await expect(create.getByRole('button', { name: 'Create group' })).toBeDisabled();
  await create.getByRole('combobox', { name: /Members/ }).click();
  await create.getByRole('option', { name: 'alice@example.test' }).click();
  await create.getByRole('combobox', { name: /Members/ }).press('Escape');
  await create.getByRole('button', { name: 'Create group' }).click();
  await expect(create).toBeHidden();
  await page.reload();
  await expect(page.getByRole('row', { name: /Engineering/ })).toContainText('alice@example.test');
  await page.getByRole('button', { name: 'Edit Engineering' }).click();
  const edit = page.getByRole('dialog', { name: 'Edit group' });
  await edit.getByLabel('Group name').fill('Platform');
  await edit.getByRole('button', { name: 'Remove alice@example.test' }).click();
  await edit.getByRole('combobox', { name: /Members/ }).click();
  await edit.getByRole('option', { name: 'bob@example.test' }).click();
  await edit.getByRole('combobox', { name: /Members/ }).press('Escape');
  await edit.getByRole('button', { name: 'Save changes' }).click();
  await expect(edit).toBeHidden();
  await page.reload();
  const row = page.getByRole('row', { name: /Platform/ });
  await expect(row).toContainText('bob@example.test');
  await expect(row).not.toContainText('alice@example.test');
  await row.getByRole('button', { name: 'Delete Platform' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Delete group' }).click();
  await expect(page.getByRole('dialog')).toBeHidden();
  await page.reload();
  await expect(page.getByText('No groups yet.')).toBeVisible();
});

// A project owner uses human-readable options and can save several users and
// groups together. Reopening after reload restores the server's selection.
test('persists mixed project launch grants and removes individual recipients', async ({ page }) => {
  const users = ['Alice', 'Bob'].map(label => ({ value: label.toLowerCase(), label }));
  const groups = ['Design', 'Engineering'].map(label => ({ value: label.toLowerCase(), label }));
  let selected = { userIds: [] as string[], groupIds: [] as string[], version: '1' };
  await page.route('**/api/v1/**', route => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    if (path.endsWith('/session')) return route.fulfill({ json: {
      user: { id: 'owner', role: 'member' }, mode: 'normal', installationState: 'active',
      csrfToken: 'fixture', permissions: ['template.create'],
    } });
    if (path.endsWith('/templates')) return route.fulfill({ json: { items: [{
      id: 'project', ownerId: 'owner', name: 'Sample', state: 'active', currentRevision: 1, version: 1,
      resourceProfileName: 'Small', platformImageName: 'Ubuntu', repositoryUrl: 'https://github.com/example/sample',
    }] } });
    if (path.endsWith('/grants') && req.method() === 'GET') return route.fulfill({ json: { users, groups, ...selected } });
    if (path.endsWith('/grants') && req.method() === 'PUT') {
      const data = req.postDataJSON();
      expect(req.headers()['x-csrf-token']).toBe('fixture');
      expect(data.version).toBe(selected.version);
      const added = data.userIds.some((id: string) => !selected.userIds.includes(id)) ||
        data.groupIds.some((id: string) => !selected.groupIds.includes(id));
      expect(data.acknowledgeProjectSecretExposure).toBe(added);
      selected = { userIds: data.userIds, groupIds: data.groupIds, version: String(Number(selected.version) + 1) };
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ status: 404, json: {} });
  });
  const dialog = page.getByRole('dialog', { name: 'Share launch access' });
  const openDialog = async () => {
    await page.getByRole('button', { name: 'Actions for Sample' }).click();
    await page.getByRole('menuitem', { name: 'Share launch access' }).click();
    await expect(dialog.getByRole('combobox', { name: 'Users' })).toBeVisible();
  };
  await page.goto('/templates/');
  await openDialog();
  for (const [field, options] of [['Users', users], ['Groups', groups]] as const) {
    const input = dialog.getByRole('combobox', { name: field });
    await input.click();
    for (const { label } of options) await dialog.getByRole('option', { name: label }).click();
    await input.press('Escape');
  }
  const save = dialog.getByRole('button', { name: 'Save changes' });
  await expect(save).toBeDisabled();
  await dialog.getByRole('checkbox', { name: 'I acknowledge project secret access' }).check();
  await save.click();
  await expect(dialog).toBeHidden();
  await page.reload();
  await openDialog();
  for (const { label } of [...users, ...groups]) await expect(dialog.getByRole('button', { name: 'Remove ' + label })).toBeVisible();
  await dialog.getByRole('button', { name: 'Remove Bob' }).click();
  await dialog.getByRole('button', { name: 'Remove Design' }).click();
  await save.click();
  await expect(dialog).toBeHidden();
  await page.reload();
  await openDialog();
  await expect(dialog.getByRole('button', { name: 'Remove Alice' })).toBeVisible();
  await expect(dialog.getByRole('button', { name: 'Remove Engineering' })).toBeVisible();
  await expect(dialog.getByRole('button', { name: 'Remove Bob' })).toHaveCount(0);
  await expect(dialog.getByRole('button', { name: 'Remove Design' })).toHaveCount(0);
});
