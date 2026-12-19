import { type Page, expect, test } from '@playwright/test';
import { signInOwner } from './helpers';

// The message menus (PRD §3.3, M17-23): right-click opens every action, grouped; follow and copy work end to end.
test.describe.configure({ mode: 'serial' });

let p: Page;
const run = Date.now().toString(36);
const CH = `menu-${run}`;
const composer = () => p.locator('.center .comp:not(.editing) [contenteditable=true]');

test.beforeAll(async ({ browser }) => {
  const ctx = await browser.newContext({ permissions: ['clipboard-read', 'clipboard-write'] });
  p = await ctx.newPage();
  await signInOwner(p);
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
  await composer().click();
  await p.keyboard.type('menu **check**');
  await p.keyboard.press('Enter');
  await expect(p.locator('.center .msg').filter({ hasText: 'menu check' })).toBeVisible();
});

test('right-click opens the grouped menu at the pointer', async () => {
  const msg = p.locator('.center .msg').filter({ hasText: 'menu check' });
  const box = (await msg.locator('.bd').boundingBox())!;
  await p.mouse.click(box.x + 200, box.y + box.height / 2, { button: 'right' });
  const menu = p.getByRole('menu', { name: 'Message actions' });
  await expect(menu).toBeVisible();
  await expect(menu.getByRole('menuitem')).toHaveText([
    'Reply in thread', 'Edit message', 'Forward…', 'Save for later', 'Remind me', 'Get notified of new replies', 'Mark unread', 'Pin to channel', 'Copy link', 'Copy message', 'Delete message',
  ]);
  await expect(menu.getByRole('separator')).toHaveCount(3);
  const m = (await menu.boundingBox())!;
  expect(Math.abs(m.x - (box.x + 200))).toBeLessThan(12); // opened where the pointer was
  await p.keyboard.press('Escape');
  await expect(menu).toBeHidden();
});

test('follow from the menu, then the menu offers to stop', async () => {
  const msg = p.locator('.center .msg').filter({ hasText: 'menu check' });
  await msg.click({ button: 'right', position: { x: 200, y: 10 } });
  await p.getByRole('menuitem', { name: 'Get notified of new replies' }).click();
  await expect(p.getByText("You'll be notified of new replies to this message.")).toBeVisible();
  await msg.hover();
  await msg.getByRole('button', { name: 'More actions' }).click();
  await expect(p.getByRole('menuitem', { name: 'Stop notifications for replies' })).toBeVisible();
  await p.keyboard.press('Escape');
});

test('copy message puts the text on the clipboard', async () => {
  const msg = p.locator('.center .msg').filter({ hasText: 'menu check' });
  await msg.click({ button: 'right', position: { x: 200, y: 10 } });
  await p.getByRole('menuitem', { name: 'Copy message' }).click();
  await expect.poll(() => p.evaluate(() => navigator.clipboard.readText())).toBe('menu **check**');
});
