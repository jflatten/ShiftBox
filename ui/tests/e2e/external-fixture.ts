import { createHmac } from 'node:crypto';
import type { Page } from '@playwright/test';

// Generate the native connector's current code from the disposable enrollment.
function totp(seed: string) {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';
  const bits = [...seed.toUpperCase().replace(/[=\s]/g, '')]
    .map((c) => {
      const n = alphabet.indexOf(c);
      if (n < 0) throw new Error('Invalid fixture authenticator seed.');
      return n.toString(2).padStart(5, '0');
    })
    .join('');
  const key = Buffer.from((bits.match(/.{8}/g) ?? []).map((b) => Number.parseInt(b, 2)));
  const clock = Buffer.alloc(8);
  clock.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30000)));
  const mac = createHmac('sha1', key).update(clock).digest();
  return ((mac.readUInt32BE(mac[mac.length - 1] & 15) & 0x7fffffff) % 1000000).toString().padStart(6, '0');
}

export async function enterLocalCredentials(page: Page, email: string, password: string, seed?: string) {
  await page.getByLabel('Email', { exact: true }).fill(email);
  await page.getByLabel('Password', { exact: true }).fill(password);
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  if (seed) {
    await page.getByLabel('6-digit code').fill(totp(seed));
    await page.getByRole('button', { name: 'Verify code' }).click();
  }
}
