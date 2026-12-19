import { type Page, expect, test } from '@playwright/test';
import { signInOwner } from './helpers';

// Keyboard shortcuts from DESIGN_SYSTEM §9, driven through the real app.
test.describe.configure({ mode: 'serial' });

let p: Page;
const run = Date.now().toString(36);
const A = `keys-a-${run}`, B = `keys-b-${run}`;
const composer = () => p.locator('.center .comp:not(.editing) [contenteditable=true]');
const sidebar = () => p.getByRole('navigation', { name: 'Sidebar' });

async function mkChannel(name: string): Promise<string> {
  return p.evaluate(async (n) => {
    const csrf = decodeURIComponent(document.cookie.match(/(?:^|; )csrf_token=([^;]+)/)?.[1] ?? '');
    const r = await fetch('/api/v1/conversations', {
      method: 'POST', credentials: 'include',
      headers: { 'content-type': 'application/json', 'X-CSRF-Token': csrf },
      body: JSON.stringify({ type: 'public_channel', name: n }),
    });
    if (!r.ok) throw new Error(`create ${n}: ${r.status} ${await r.text()}`);
    return ((await r.json()) as { conversation: { id: string } }).conversation.id;
  }, name);
}

test.beforeAll(async ({ browser }) => {
  p = await (await browser.newContext()).newPage();
  await signInOwner(p);
  const a = await mkChannel(A);
  await mkChannel(B);
  await p.goto(`/c/${a}`);
  await expect(sidebar().getByRole('link', { name: new RegExp(`^${A}\\b`) })).toBeVisible();
});

test('Mod+/ lists the shortcuts, following the send-key setting', async () => {
  await p.keyboard.press('ControlOrMeta+/');
  const d = p.getByRole('dialog', { name: 'Keyboard shortcuts' });
  await expect(d).toBeVisible();
  await expect(d.getByRole('row', { name: /Send \/ new line/ })).toContainText('Enter / Shift+Enter');
  await expect(d.getByRole('row', { name: /Jump to a conversation/ })).toContainText(/(⌘|Ctrl)\+K/);
  await p.keyboard.press('Escape');
  await expect(d).toBeHidden();
});

test('Mod+K jumps to a conversation by name', async () => {
  await p.keyboard.press('ControlOrMeta+k');
  const d = p.getByRole('dialog');
  await expect(d).toBeVisible();
  await p.keyboard.type(B);
  await expect(d.getByText(B).first()).toBeVisible();
  await p.keyboard.press('Enter');
  await expect(p.locator('.chead h2, .chead')).toContainText(B);
});

test('Alt+Up / Alt+Down move between conversations', async () => {
  const before = p.url();
  await p.keyboard.press('Alt+ArrowDown');
  await expect.poll(() => p.url()).not.toBe(before);
  await p.keyboard.press('Alt+ArrowUp');
  await expect.poll(() => p.url()).toBe(before);
});

test('Mod+B bolds in the composer, Up edits my last message', async () => {
  await p.getByRole('link', { name: new RegExp(`^${A}\\b`) }).first().click();
  await composer().click();
  await p.keyboard.type('plain ');
  await p.keyboard.press('ControlOrMeta+b');
  await p.keyboard.type('strong');
  await p.keyboard.press('Enter');
  const msg = p.locator('.center .msg').filter({ hasText: 'plain strong' }).last();
  await expect(msg.locator('strong')).toHaveText('strong');

  await composer().click();
  await p.keyboard.press('ArrowUp');
  const editor = msg.locator('.comp.editing [contenteditable=true]');
  await expect(editor).toBeFocused();
  await expect(editor).toContainText('plain strong');
  await p.keyboard.press('Escape');
  await expect(msg.locator('.comp.editing')).toHaveCount(0);
});

test('Up in an empty thread reply box edits my last reply', async () => {
  const root = p.locator('.center .msg').filter({ hasText: 'plain strong' }).last();
  await root.hover();
  await root.getByRole('button', { name: 'Reply in thread' }).click();
  const panel = p.getByRole('complementary', { name: 'Thread' });
  const box = panel.locator('.comp:not(.editing) [contenteditable=true]');
  await box.click();
  await p.keyboard.type('a reply to edit');
  await p.keyboard.press('Enter');
  const reply = panel.locator('.msg').filter({ hasText: 'a reply to edit' });
  await expect(reply).toBeVisible();
  await box.click();
  await p.keyboard.press('ArrowUp');
  await expect(reply.locator('.comp.editing [contenteditable=true]')).toBeFocused();
  await p.keyboard.press('Escape');
});

test('Mod+F opens search', async () => {
  await p.locator('.center .chead').click();
  await p.keyboard.press('ControlOrMeta+f');
  await expect(p).toHaveURL(/\/search/);
});
