import { expect, test } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { signInOwner, state } from './helpers';

// M10-05: `app demo seed` on this workspace, then browse what it made as the owner.
test.setTimeout(120_000);

test('demo data: seeded twice without duplicates, every feature can be browsed', async ({ browser }) => {
  const { bin, serverEnv } = state();
  const run = () => execFileSync(bin, ['demo', 'seed'], { env: { ...process.env, ...serverEnv }, encoding: 'utf8' });
  expect(run()).toMatch(/Demo data ready: 8 new members, 9 conversations, \d+ new messages/);
  expect(run()).toContain('0 new members, 9 conversations, 0 new messages');

  const page = await (await browser.newContext({ viewport: { width: 1360, height: 860 } })).newPage();
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(e.message));
  await signInOwner(page);
  const side = page.getByRole('navigation', { name: 'Sidebar' });
  for (const name of ['engineering', 'design', '客户支持', 'random', 'leadership']) await expect(side.getByRole('link', { name: new RegExp(`^${name}`) })).toBeVisible();
  await expect(side.getByRole('link', { name: /Maya Ortiz/ })).toBeVisible();

  // a channel with code, a pinned message, a thread, an image and an edited and a deleted message
  await side.getByRole('link', { name: /^engineering/ }).click();
  await expect(page.locator('.code-block').first()).toBeVisible();
  await expect(page.getByText(/3 replies/i)).toBeVisible();
  await expect(page.getByText('(edited)')).toBeVisible();
  await expect(page.getByText('This message was deleted')).toBeVisible();
  const img = page.locator('.attach-img img').first();
  await expect(img).toBeVisible();
  await expect.poll(() => img.evaluate((i: HTMLImageElement) => i.naturalWidth)).toBeGreaterThan(0);
  await page.getByText(/3 replies/i).click();
  await expect(page.getByText('Fixed, thanks!')).toBeVisible();

  // Chinese channel and search
  await side.getByRole('link', { name: /^客户支持/ }).click();
  await expect(page.getByText('本周共收到 37 个工单', { exact: false })).toBeVisible();
  const search = await page.request.get('/api/v1/search/messages?q=' + encodeURIComponent('工单'));
  expect(JSON.stringify(await search.json())).toContain('工单');

  // a DM from a demo member
  await side.getByRole('link', { name: /Maya Ortiz/ }).click();
  await expect(page.getByText(/Direct messages like this one are private/)).toBeVisible();
  expect(errors).toEqual([]);
});

test('names arrive in lists opened directly, with no user cached yet', async ({ browser }) => {
  const page = await (await browser.newContext({ viewport: { width: 1360, height: 860 } })).newPage();
  await signInOwner(page);
  for (const path of ['/dms', '/mentions', '/threads']) {
    await page.goto(path);
    await page.locator('.main-col').first().waitFor();
    if (path === '/dms') await expect(page.locator('.srow-name').filter({ hasText: 'Maya Ortiz' })).toBeVisible();
    await expect(page.locator('.srow-name, .main-col h2').filter({ hasText: /Unknown user|未知用户/ })).toHaveCount(0);
  }
});
