import { randomUUID } from 'node:crypto';
import { expect, test } from '@playwright/test';
import { enterLocalCredentials } from './external-fixture';

const env = process.env;
const ready = env.SHIFTBOX_TEST_URL && env.SHIFTBOX_TEST_OIDC_ISSUER &&
  env.SHIFTBOX_TEST_ADMIN_EMAIL && env.SHIFTBOX_TEST_ADMIN_PASSWORD;
test.use({ channel: 'chrome', trace: 'off', screenshot: 'off', video: 'off', ignoreHTTPSErrors: true });
test.skip(!ready, 'Requires an activated disposable controller and fixture issuer.');
test.skip(({browserName}) => browserName !== 'chromium', 'Run once against each disposable fixture.');

// A real brokered sign-in creates a pending request. Approval, reauthorization
// and offboarding must apply to this guest without changing the local admin session.
test('admits a named external user and rechecks membership on return', async ({page, browser, baseURL, request}) => {
  const origin = new URL(baseURL!).origin;
  const issuer = new URL(env.SHIFTBOX_TEST_OIDC_ISSUER!);
  if (![new URL(origin).hostname, issuer.hostname].every(host => ['127.0.0.1','localhost'].includes(host))) {
    throw new Error('The admission fixture requires a disposable loopback controller and issuer.');
  }
  const subject = randomUUID();
  const name = 'Guest '+subject.slice(0,8);
  const email = env.SHIFTBOX_TEST_ADMISSION_EMAIL ?? (subject+'@example.test');
  // Generic OIDC uses verified email as the Dex display name. Entra guests can omit it.
  const label = email || name;
  const profile = new URL('/fixture/profile',issuer).href;
  expect((await request.put(profile,{data:{subject,name,email}})).ok()).toBe(true);
  const guest = await browser.newContext({baseURL,ignoreHTTPSErrors:true});
  try {
    await page.goto('/auth/login');
    await enterLocalCredentials(page,env.SHIFTBOX_TEST_ADMIN_EMAIL!,env.SHIFTBOX_TEST_ADMIN_PASSWORD!,env.SHIFTBOX_TEST_ADMIN_TOTP_SECRET);
    const signedAdmin = await (await page.request.get('/api/v1/session')).json();
    expect(signedAdmin.authMethod).toBe('local');
    const guestPage = await guest.newPage();
    for (let visit=0;visit<2;visit++) {
      await guestPage.goto('/auth/external');
      await expect(guestPage.locator('body')).toContainText('awaiting administrator approval');
      expect((await guest.request.get('/api/v1/session')).status()).toBe(401);
    }
    await page.goto('/users/');
    const row = page.getByRole('row').filter({hasText:label});
    await expect(row).toHaveCount(1);
    await expect(row).toContainText('Pending');
    await row.getByRole('button',{name:/Actions for/}).click();
    await page.getByRole('menuitem',{name:'Approve account'}).click();
    const dialog = page.getByRole('dialog',{name:'Approve account'});
    await dialog.getByRole('combobox',{name:/Role/}).selectOption('member');
    await dialog.getByRole('button',{name:'Approve',exact:true}).click();
    await expect(row).toContainText('Active');

    await guestPage.goto('/auth/external');
    await guestPage.goto('/account/');
    await expect(guestPage.getByRole('region',{name:'Your profile'})).toContainText(label);
    const before = await (await guest.request.get('/api/v1/session')).json();
    expect(before.authMethod).toBe('external');
    await expect(guestPage.getByRole('region', { name: 'Sign-in & security' })
      .getByRole('button', { name: 'Renew authorization' })).toHaveCount(0);
    expect(before.user.primaryEmail ?? '').toBe(email);
    // Provider configuration cannot shorten the management session.
    expect(before.externalAuthorizationDueAt).toBe(before.expiresAt);
    const people = await (await page.request.get('/api/v1/admin/users')).json() as {id:string;version:number}[];
    const version = people.find(person=>person.id===before.user.id)?.version;
    expect(version).toBeDefined();
    const disabled = await page.request.patch('/api/v1/admin/users/'+before.user.id,{
      headers:{Origin:origin,'X-CSRF-Token':signedAdmin.csrfToken,'If-Match':'"'+version+'"'},
      data:{membershipState:'disabled'},
    });
    expect(disabled.ok()).toBe(true);
    expect((await guest.request.get('/api/v1/session')).ok()).toBe(false);
    await guestPage.goto('/auth/external');
    await expect(guestPage.locator('body')).toContainText('sign-in could not be completed');
    expect((await page.request.get('/api/v1/session')).ok()).toBe(true);
  } finally {
    await guest.close();
    expect((await request.put(profile,{data:{subject:'upstream-user',name:'External Fixture',email:'upstream@example.test'}})).ok()).toBe(true);
  }
});
