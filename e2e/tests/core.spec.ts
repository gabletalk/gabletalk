import { type Browser, type BrowserContext, type Page, expect, test } from '@playwright/test';
import { readFileSync } from 'node:fs';
import { S3_PORT, STATE_FILE } from '../global-setup';

// 300×200: big enough that an image box without a reserved size would push the latest message out of view.
const PNG_IMAGE = 'iVBORw0KGgoAAAANSUhEUgAAASwAAADICAIAAADdvUsCAAABsUlEQVR42u3TQQ0AAAjEsJODRCQiCxk8aFIFS5bqAQ5FAjAhmBAwIZgQMCGYEDAhmBAwIZgQMCGYEDAhmBAwIZgQMCGYEDAhmBAwIZgQMCGYEDAhmBAwIZgQMCGYEDAhmBAwIZgQMCGYEDAhmBAwIZgQMCGYEDAhmBAwIZgQMCGYEDAhmBAwIZgQMCGYEDAhmBAwIZgQMCGYEDAhmBAwIZgQTKgCmBBMCJgQTAiYEEwImBBMCJgQTAiYEEwImBBMCJgQTAiYEEwImBBMCJgQTAiYEEwImBBMCJgQTAiYEEwImBBMCJgQTAiYEEwImBBMCJgQTAiYEEwImBBMCJgQTAiYEEwImBBMCJgQTAiYEEwImBBMCJgQTAiYEEwImBBMCJgQTAgmVAFMCCYETAgmBEwIJgRMCCYETAgmBEwIJgRMCCYETAgmBEwIJgRMCCYETAgmBEwIJgRMCCYETAgmBEwIJgRMCCYETAgmBEwIJgRMCCYETAgmBEwIJgRMCCYETAgmBEwIJgRMCCYETAgmBEwIJgRMCCYETAgmBEwIJgRMCCYETAgmBBMCJgQTAiaEnxaYbapIqGAqKAAAAABJRU5ErkJggg==';

// One workspace, three people, the main flows in order. Each step depends on the previous ones.
test.describe.configure({ mode: 'serial' });

const OWNER = { email: 'owner@example.com', password: 'Owner-e2e-Pass-2026' };
const BOB = { email: 'bob@example.com', name: 'Bob Chen', password: 'Bob-e2e-Pass-2026' };
const CAROL = { email: 'carol@example.com', name: '王小明', password: 'Carol-e2e-Pass-2026' };

let owner: Page, bob: Page, carol: Page;
let dmUrl = '';
const problems: string[] = [];

async function open(browser: Browser, opts: Parameters<Browser['newContext']>[0] = {}): Promise<Page> {
  const ctx: BrowserContext = await browser.newContext(opts);
  const p = await ctx.newPage();
  p.on('pageerror', (e) => problems.push(`pageerror: ${e.message}`));
  p.on('console', (m) => { if (m.type() === 'error' && /Content Security Policy|Refused/.test(m.text())) problems.push(m.text()); });
  p.on('response', (r) => { if (r.status() >= 500) problems.push(`${r.status()} ${r.url()}`); });
  return p;
}
const composer = (p: Page) => p.getByRole('textbox').last();
async function send(p: Page, text: string) { await composer(p).click(); await p.keyboard.type(text); await p.keyboard.press('Enter'); }

async function createInviteLink(): Promise<string> {
  await owner.goto('/admin/members');
  await owner.getByRole('button', { name: 'Invite people' }).click();
  await owner.getByRole('button', { name: /create link/i }).click();
  const dialog = owner.getByRole('dialog');
  await expect(dialog.getByText(/\/invite\//)).toBeVisible();
  const text = await dialog.innerText();
  const url = text.match(/https?:\/\/[^\s"<]+\/invite\/[A-Za-z0-9_-]+/)?.[0];
  expect(url, 'invite link').toBeTruthy();
  await owner.getByRole('button', { name: 'Done' }).click();
  return url!;
}

async function register(p: Page, url: string, who: { email: string; name: string; password: string }) {
  await p.goto(url);
  // The form renders after the invite is loaded; count its fields only then.
  await p.locator('form input[type=password]').first().waitFor();
  const email = p.locator('input[type=email]');
  if (await email.count()) await email.fill(who.email);
  await p.locator('input:not([type=password]):not([type=email])').first().fill(who.name);
  const pws = p.locator('input[type=password]');
  for (let i = 0; i < (await pws.count()); i++) await pws.nth(i).fill(who.password);
  await p.locator('button[type=submit]').click();
  await p.waitForURL(/\/c\//);
}

test('owner signs in with the one-time password and must change it', async ({ browser }) => {
  const { ownerPassword } = JSON.parse(readFileSync(STATE_FILE, 'utf8')) as { ownerPassword: string };
  owner = await open(browser);
  await owner.goto('/');
  await owner.getByLabel('Email').fill(OWNER.email);
  await owner.getByLabel('Password', { exact: true }).fill(ownerPassword);
  await owner.getByRole('button', { name: 'Sign in' }).click();
  await owner.waitForURL(/change-password/);
  const pw = owner.locator('input[type=password]');
  await pw.nth(0).fill(ownerPassword); await pw.nth(1).fill(OWNER.password); await pw.nth(2).fill(OWNER.password);
  await owner.locator('button[type=submit]').click();
  await owner.waitForURL(/\/c\//);
  await expect(owner.getByRole('heading', { name: 'general', exact: true })).toBeVisible();
});

test('invite links let new members join (English and Chinese browsers)', async ({ browser }) => {
  bob = await open(browser);
  await register(bob, await createInviteLink(), BOB);
  carol = await open(browser, { locale: 'zh-CN', colorScheme: 'dark', timezoneId: 'Asia/Shanghai' });
  await register(carol, await createInviteLink(), CAROL);
  // Carol never picked a language or theme: the UI follows her browser.
  await expect(carol.getByText('频道', { exact: true })).toBeVisible();
  await expect(carol.locator('html')).toHaveAttribute('data-mode', 'dark');
});

test('messages arrive in real time; mentions, reactions and threads work', async () => {
  await owner.goto('/'); await bob.goto('/');
  await send(owner, 'Release on **Friday** 部署 checklist');
  await expect(bob.getByText('Release on')).toBeVisible();

  // Mention via the suggestion list, then keep typing quickly.
  await composer(owner).click();
  await owner.keyboard.type('Please review @Bo');
  await owner.getByRole('listbox').getByText(BOB.name).first().click();
  await owner.keyboard.type('thanks!');
  await owner.keyboard.press('Enter');
  await expect(bob.getByText(/Please review @Bob Chen\s*thanks!/)).toBeVisible();

  // Reaction from Bob shows up for the owner.
  const msg = bob.getByText('Release on').first();
  await msg.hover();
  await bob.getByRole('button', { name: /^React with/ }).first().click();
  await expect(owner.locator('.reacts button').first()).toBeVisible();

  // Thread reply from Bob; the owner sees the reply count.
  await msg.hover();
  await bob.getByRole('button', { name: 'Reply in thread' }).first().click();
  const reply = bob.getByRole('textbox', { name: /^Reply/ });
  await reply.click(); await bob.keyboard.type('Which region goes first?'); await bob.keyboard.press('Enter');
  await expect(owner.getByText(/1 repl/i).first()).toBeVisible();
});

test('unsent messages wait in the outbox, survive a reload, and are sent once and in order', async () => {
  await owner.goto('/'); await bob.goto('/');
  const block = (r: import('@playwright/test').Route) => (r.request().method() === 'POST' ? r.abort('internetdisconnected') : r.fallback());
  await bob.route('**/api/v1/conversations/*/messages', block);
  await send(bob, 'outbox first');
  await send(bob, 'outbox second');
  await expect(bob.getByText('Not sent yet').first()).toBeVisible();

  await bob.reload();
  await expect(bob.getByText('outbox first')).toBeVisible();
  await expect(bob.getByText('outbox second')).toBeVisible();

  await bob.unroute('**/api/v1/conversations/*/messages', block);
  await bob.context().setOffline(true);
  await bob.context().setOffline(false); // the browser "online" event resumes the outbox at once
  await expect(owner.getByText('outbox second')).toBeVisible();
  await expect(bob.getByText('Not sent yet')).toHaveCount(0);
  const texts = await owner.locator('.msg .md').allTextContents();
  const mine = texts.map((t) => t.trim()).filter((t) => t.startsWith('outbox '));
  expect(mine).toEqual(['outbox first', 'outbox second']);
});

test('mentions list and search (CJK substring)', async () => {
  await bob.goto('/mentions');
  await expect(bob.getByText('Please review').first()).toBeVisible();
  await owner.goto('/search?q=' + encodeURIComponent('部署'));
  await expect(owner.getByText('Release on').first()).toBeVisible();
});

test('direct messages stay private, even from the workspace owner', async () => {
  await bob.goto('/');
  await bob.getByRole('button', { name: 'New message' }).first().click();
  await bob.getByRole('dialog').locator('input').first().fill('王');
  await bob.getByRole('dialog').getByText(CAROL.name).first().click();
  const before = bob.url();
  await bob.getByRole('dialog').getByRole('button', { name: /start|open|go|create/i }).last().click();
  await bob.waitForURL((u) => u.href !== before && u.pathname.startsWith('/c/'));
  dmUrl = bob.url();
  await send(bob, 'secret plan for carol');
  // Carol gets the DM in her sidebar and can read it.
  await carol.getByRole('link', { name: /Bob Chen/ }).first().click();
  await expect(carol.getByText('secret plan for carol')).toBeVisible();

  const convId = dmUrl.split('/c/')[1].split(/[?#]/)[0];
  const asOwner = await owner.request.get(`/api/v1/conversations/${convId}/messages?limit=10`);
  expect([403, 404]).toContain(asOwner.status());
  const search = await owner.request.get('/api/v1/search/messages?q=' + encodeURIComponent('secret plan'));
  expect(search.ok()).toBeTruthy();
  expect(JSON.stringify(await search.json())).not.toContain('secret plan');
});

test('drafts are kept per conversation, even when switching or reloading right after typing', async () => {
  await bob.goto(dmUrl);
  await composer(bob).click();
  await bob.keyboard.type('half-typed draft');
  // switch away at once (before the 250 ms save delay) and come back
  await bob.getByRole('navigation', { name: 'Sidebar' }).getByRole('link', { name: /^general\b/ }).click();
  await expect(composer(bob)).not.toContainText('half-typed');
  await bob.getByRole('navigation', { name: 'Sidebar' }).getByRole('link', { name: new RegExp(CAROL.name) }).first().click();
  await expect(composer(bob)).toContainText('half-typed draft');
  // type more and reload at once
  await composer(bob).click();
  await bob.keyboard.press('End');
  await bob.keyboard.type(' more');
  await bob.reload();
  await expect(composer(bob)).toContainText('half-typed draft more');
  // leave the composer empty for the next tests
  await composer(bob).click();
  await bob.keyboard.press('ControlOrMeta+a');
  await bob.keyboard.press('Backspace');
  await expect(composer(bob)).toHaveText('');
  await bob.waitForTimeout(400);
});

test('appearance changes are saved to the account', async () => {
  await owner.goto('/settings/appearance');
  const saved = owner.waitForResponse((r) => r.url().includes('/api/v1/me/prefs') && r.request().method() === 'PATCH');
  await owner.getByRole('button', { name: 'Dark', exact: true }).click();
  expect((await saved).status()).toBe(200);
  await owner.reload();
  await expect(owner.locator('html')).toHaveAttribute('data-mode', 'dark');
  await owner.getByRole('button', { name: 'Light', exact: true }).click();
});

test('admin console pages load', async () => {
  for (const path of ['/admin', '/admin/members', '/admin/channels', '/admin/settings', '/admin/webhooks', '/admin/audit']) {
    await owner.goto(path);
    await expect(owner.locator('main, .admin-main, [role=main]').first()).toBeVisible();
  }
});

test('owner adds S3-compatible storage, switches uploads to it, and images still load', async () => {
  const ep = `http://127.0.0.1:${S3_PORT}`;
  const bucket = `e2e-${Date.now()}`;
  expect((await fetch(`${ep}/${bucket}`, { method: 'PUT' })).ok).toBeTruthy();
  await owner.goto('/admin/services');
  await expect(owner.getByRole('heading', { name: 'Third-party services' })).toBeVisible();
  await expect(owner.getByRole('row', { name: /Server disk/ }).getByText('Receiving uploads')).toBeVisible();

  await owner.getByRole('button', { name: 'Add S3-compatible storage' }).click();
  const dlg = owner.getByRole('dialog');
  await dlg.getByLabel('Name').fill('E2E bucket');
  await dlg.getByLabel('Endpoint').fill(ep);
  await dlg.getByLabel('Region').fill('us-east-1');
  await dlg.getByLabel('Bucket').fill(bucket);
  await dlg.getByLabel('Access key ID').fill('e2e');
  await dlg.getByLabel('Secret access key').fill('e2e-secret-access-key');
  await dlg.getByLabel(/path-style/).check();
  await dlg.getByRole('button', { name: 'Test connection' }).click();
  await expect(dlg.getByText(/Connection works/)).toBeVisible();
  await dlg.getByRole('button', { name: 'Test and save' }).click();
  await expect(dlg).toBeHidden();

  const row = owner.getByRole('row', { name: /E2E bucket/ });
  await row.getByRole('button', { name: 'Send new uploads here' }).click();
  await owner.getByRole('dialog').getByRole('button', { name: 'Send new uploads here' }).click();
  await expect(row.getByText('Receiving uploads')).toBeVisible();

  // An image uploaded now lives in the bucket and is shown through a redirect to it.
  await owner.goto('/');
  // A short window and some history, so Bob's list really scrolls.
  await bob.setViewportSize({ width: 1360, height: 480 });
  await bob.goto('/');
  await expect(bob.getByRole('log')).toBeVisible();
  for (let i = 1; i <= 10; i++) await send(owner, `filler ${i}`);
  await expect(bob.getByText('filler 10')).toBeVisible();
  await owner.locator('input[type=file]').first().setInputFiles({ name: 'dot.png', mimeType: 'image/png', buffer: Buffer.from(PNG_IMAGE, 'base64') });
  await composer(owner).click();
  await owner.keyboard.press('Enter');
  const img = owner.locator('img[alt="dot.png"], img[src*="/files/"]').last();
  await expect(img).toBeVisible();
  await expect.poll(() => img.evaluate((el: HTMLImageElement) => el.complete && el.naturalWidth)).toBeGreaterThan(0);
  // The receiver sees it live and the list stays scrolled to the very bottom after the image loads.
  const bobImg = bob.locator('.attach-img img').last();
  await expect.poll(() => bobImg.evaluate((el: HTMLImageElement) => el.complete && el.naturalWidth)).toBeGreaterThan(0);
  await expect.poll(() => bob.getByRole('log').evaluate((el) => el.scrollHeight > el.clientHeight + 100)).toBe(true);
  await expect.poll(() => bob.getByRole('log').evaluate((el) => el.scrollHeight - el.scrollTop - el.clientHeight)).toBeLessThan(2);
  await bob.setViewportSize({ width: 1360, height: 860 });

  // Back to the server disk so later runs start from the default.
  await owner.goto('/admin/services');
  const disk = owner.getByRole('row', { name: /Server disk/ });
  await disk.getByRole('button', { name: 'Send new uploads here' }).click();
  await owner.getByRole('dialog').getByRole('button', { name: 'Send new uploads here' }).click();
  await expect(disk.getByText('Receiving uploads')).toBeVisible();
});

test('no server errors, page errors or CSP violations during the run', () => {
  expect(problems).toEqual([]);
});
