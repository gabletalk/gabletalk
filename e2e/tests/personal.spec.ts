import { type Page, expect, test } from '@playwright/test';
import { signInOwner } from './helpers';

// Personal productivity (M14-07): a draft typed on one device appears on another and goes away
// everywhere once sent; a custom status shows next to my name and can be cleared.
test.describe.configure({ mode: 'serial' });

let p: Page;
let p2: Page;
const run = Date.now().toString(36);
const CH = `drafts-${run}`;
const DRAFT = `half written ${run}`;
let chId = '';

const composer = (pg: Page) => pg.locator('.center .comp:not(.editing) [contenteditable=true]');

test.beforeAll(async ({ browser }) => {
  p = await (await browser.newContext()).newPage();
  p2 = await (await browser.newContext()).newPage();
  await signInOwner(p);
  await signInOwner(p2);
  chId = await p.evaluate(async (n) => {
    const csrf = decodeURIComponent(document.cookie.match(/(?:^|; )csrf_token=([^;]+)/)?.[1] ?? '');
    const r = await fetch('/api/v1/conversations', {
      method: 'POST', credentials: 'include',
      headers: { 'content-type': 'application/json', 'X-CSRF-Token': csrf },
      body: JSON.stringify({ type: 'public_channel', name: n }),
    });
    if (!r.ok) throw new Error(`create ${n}: ${r.status}`);
    return ((await r.json()) as { conversation: { id: string } }).conversation.id;
  }, CH);
});

test('a draft follows me to my other device, and sending clears it there', async () => {
  await p.goto(`/c/${chId}`);
  await composer(p).click();
  await p.keyboard.type(DRAFT);
  // the second device is somewhere else: the channel gets a draft mark in its sidebar
  await p2.goto('/threads');
  await expect(p2.getByTestId(`conv-${chId}`).getByRole('img', { name: 'Draft' })).toBeVisible();
  await p2.getByTestId(`conv-${chId}`).click();
  await expect(composer(p2)).toHaveText(DRAFT);

  // sending on the first device empties the composer on the second, which is open on that channel
  await composer(p).click();
  await p.keyboard.press('Enter');
  await expect(p.locator('.center .msg').filter({ hasText: DRAFT })).toBeVisible();
  await expect(composer(p2)).toHaveText('');
  await p2.goto('/threads');
  await expect(p2.getByTestId(`conv-${chId}`).getByRole('img', { name: 'Draft' })).toHaveCount(0);
});

test('set a custom status from the account menu, see it by my name, clear it', async () => {
  await p.goto(`/c/${chId}`);
  await p.getByRole('button', { name: 'Account' }).click();
  await p.getByRole('menuitem', { name: 'Set a status' }).click();
  await p.getByRole('button', { name: /In a meeting/ }).click();
  await p.getByRole('button', { name: 'Save' }).click();
  await expect(p.locator('.me-who').getByRole('img', { name: 'In a meeting' })).toBeVisible();
  await expect(p.locator('.center .msg').filter({ hasText: DRAFT }).getByRole('img', { name: 'In a meeting' })).toBeVisible();
  // my other device hears about it
  await expect(p2.locator('.me-who').getByRole('img', { name: 'In a meeting' })).toBeVisible();

  await p.getByRole('button', { name: 'Account' }).click();
  await p.getByRole('menuitem', { name: 'Clear status' }).click();
  await expect(p.locator('.me-who').getByRole('img')).toHaveCount(0);
  await expect(p2.locator('.me-who').getByRole('img')).toHaveCount(0);
});

test('file a channel under my own sidebar section; my other device follows', async () => {
  const NAME = `Focus ${run}`;
  const inSection = (pg: Page) => pg.locator('[data-section^="sec:"]').filter({ has: pg.locator('.side-head', { hasText: NAME }) });
  await p.goto(`/c/${chId}`);
  await p.getByTestId(`conv-${chId}`).click({ button: 'right' });
  await p.getByRole('menuitem', { name: 'Move to section' }).click();
  await p.getByRole('menuitem', { name: 'New section…' }).click();
  await p.getByLabel('Section name').fill(NAME);
  await p.getByRole('button', { name: 'Save' }).click();
  await expect(inSection(p).getByTestId(`conv-${chId}`)).toBeVisible();
  await expect(inSection(p2).getByTestId(`conv-${chId}`)).toBeVisible();

  // deleting the section puts the channel back under Channels, on both devices
  await inSection(p).getByRole('button', { name: `${NAME} options` }).click();
  await p.getByRole('menuitem', { name: 'Delete section' }).click();
  await p.getByRole('dialog').getByRole('button', { name: 'Delete section' }).click();
  await expect(inSection(p)).toHaveCount(0);
  await expect(inSection(p2)).toHaveCount(0);
  await expect(p2.locator('[data-section="channels"]').getByTestId(`conv-${chId}`)).toBeVisible();
});
