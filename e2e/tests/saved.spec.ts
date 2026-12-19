import { type Page, expect, test } from '@playwright/test';
import { signInOwner } from './helpers';

// Saved messages (PRD 3.2, M14-04): save from the toolbar, find it under Saved, mark it done,
// and see the change on a second device without reloading.
test.describe.configure({ mode: 'serial' });

let p: Page;
let p2: Page;
const run = Date.now().toString(36);
const CH = `saved-${run}`;
const TEXT = `ship the invoice ${run}`;

test.beforeAll(async ({ browser }) => {
  p = await (await browser.newContext()).newPage();
  p2 = await (await browser.newContext()).newPage();
  await signInOwner(p);
  await signInOwner(p2);
  const id = await p.evaluate(async (n) => {
    const csrf = decodeURIComponent(document.cookie.match(/(?:^|; )csrf_token=([^;]+)/)?.[1] ?? '');
    const r = await fetch('/api/v1/conversations', {
      method: 'POST', credentials: 'include',
      headers: { 'content-type': 'application/json', 'X-CSRF-Token': csrf },
      body: JSON.stringify({ type: 'public_channel', name: n }),
    });
    if (!r.ok) throw new Error(`create ${n}: ${r.status}`);
    return ((await r.json()) as { conversation: { id: string } }).conversation.id;
  }, CH);
  await p.goto(`/c/${id}`);
  await p.locator('.center .comp:not(.editing) [contenteditable=true]').click();
  await p.keyboard.type(TEXT);
  await p.keyboard.press('Enter');
  await expect(p.locator('.center .msg').filter({ hasText: TEXT })).toBeVisible();
  await p2.goto('/saved');
  await expect(p2.getByRole('heading', { name: 'Saved', exact: true })).toBeVisible();
});

test('save from the toolbar marks the message and lists it under Saved', async () => {
  const msg = p.locator('.center .msg').filter({ hasText: TEXT });
  await msg.hover();
  await msg.getByRole('button', { name: 'Save for later' }).click();
  await expect(msg.getByText('Saved for later')).toBeVisible();
  // the other device's open Saved page picks it up without a reload
  await expect(p2.getByRole('link', { name: new RegExp(TEXT) })).toBeVisible();

  await p.getByRole('link', { name: 'Saved', exact: true }).click();
  const row = p.getByRole('link', { name: new RegExp(TEXT) });
  await expect(row).toBeVisible();
  await row.click();
  // opens beside the list, at the message
  await expect(p.locator('.split-open .msg').filter({ hasText: TEXT })).toBeVisible();
});

test('mark done moves it to the Done tab; saving again brings it back', async () => {
  const row = p.locator('.srow').filter({ hasText: TEXT });
  await row.hover();
  await row.getByRole('button', { name: 'Mark done' }).click();
  await expect(p.getByText('Marked done.')).toBeVisible();
  await expect(p.locator('.split-list .srow').filter({ hasText: TEXT })).toHaveCount(0);
  await expect(p2.locator('.srow').filter({ hasText: TEXT })).toHaveCount(0);
  await p.getByRole('button', { name: 'Done', exact: true }).click();
  await expect(p.locator('.split-list .srow').filter({ hasText: TEXT })).toBeVisible();

  // done is no longer "saved" in the message: the toolbar offers to save again
  const msg = p.locator('.split-open .msg').filter({ hasText: TEXT });
  await msg.hover();
  await msg.getByRole('button', { name: 'Save for later' }).click();
  await expect(p.locator('.split-list .srow').filter({ hasText: TEXT })).toHaveCount(0);
  await p.getByRole('button', { name: 'In progress' }).click();
  await expect(p.locator('.split-list .srow').filter({ hasText: TEXT })).toBeVisible();
});

test('remove from saved', async () => {
  const row = p.locator('.split-list .srow').filter({ hasText: TEXT });
  await row.hover();
  await row.getByRole('button', { name: 'Remove from saved' }).click();
  await expect(row).toHaveCount(0);
  await expect(p.locator('.split-open .msg').filter({ hasText: TEXT }).getByText('Saved for later')).toHaveCount(0);
});
