import type { Page } from '@playwright/test';
import { readFileSync } from 'node:fs';
import { STATE_FILE } from '../global-setup';

export const OWNER = { email: 'owner@example.com', password: 'Owner-e2e-Pass-2026' };

export interface E2EState { ownerPassword: string; bin: string; serverEnv: Record<string, string> }
export const state = (): E2EState => JSON.parse(readFileSync(STATE_FILE, 'utf8')) as E2EState;

/** Sign in as the owner. core.spec changes the one-time password; other files also run on their own. */
export async function signInOwner(p: Page) {
  const { ownerPassword } = state();
  await p.goto('/');
  for (const pw of [OWNER.password, ownerPassword]) {
    await p.getByLabel('Email').fill(OWNER.email);
    await p.getByLabel('Password', { exact: true }).fill(pw);
    await p.getByRole('button', { name: 'Sign in' }).click();
    const r = await Promise.race([
      p.waitForURL(/\/(c\/|change-password)/, { timeout: 5000 }).then(() => 'ok'),
      p.getByRole('alert').first().waitFor({ timeout: 5000 }).then(() => 'bad'),
    ]).catch(() => 'bad');
    if (r !== 'ok') continue;
    if (/change-password/.test(p.url())) {
      const f = p.locator('input[type=password]');
      await f.nth(0).fill(pw); await f.nth(1).fill(OWNER.password); await f.nth(2).fill(OWNER.password);
      await p.locator('button[type=submit]').click();
      await p.waitForURL(/\/c\//);
    }
    return;
  }
  throw new Error('could not sign in as the owner');
}
