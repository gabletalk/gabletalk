import { type Page, expect, test } from '@playwright/test';
import { signInOwner } from './helpers';

// Forwarding (PRD 3.3, M14-06): forward from a private channel to a public one with a comment,
// confirm through the warning, see the snapshot in the target, open the original from it,
// and see the snapshot cleared when the original is deleted.
test.describe.configure({ mode: 'serial' });

let p: Page;
const run = Date.now().toString(36);
const SRC = `fwd-src-${run}`;
const DST = `fwd-dst-${run}`;
const TEXT = `quarterly numbers ${run}`;
let srcId = '';
let dstId = '';

async function create(page: Page, type: string, name: string) {
  return page.evaluate(async ({ type, name }) => {
    const csrf = decodeURIComponent(document.cookie.match(/(?:^|; )csrf_token=([^;]+)/)?.[1] ?? '');
    const r = await fetch('/api/v1/conversations', {
      method: 'POST', credentials: 'include', headers: { 'content-type': 'application/json', 'X-CSRF-Token': csrf },
      body: JSON.stringify({ type, name }),
    });
    if (!r.ok) throw new Error(`create ${name}: ${r.status}`);
    return ((await r.json()) as { conversation: { id: string } }).conversation.id;
  }, { type, name });
}

test.beforeAll(async ({ browser }) => {
  p = await (await browser.newContext()).newPage();
  await signInOwner(p);
  srcId = await create(p, 'private_channel', SRC);
  dstId = await create(p, 'public_channel', DST);
  await p.goto(`/c/${srcId}`);
  await p.locator('.center .comp:not(.editing) [contenteditable=true]').click();
  await p.keyboard.type(TEXT);
  await p.keyboard.press('Enter');
  await expect(p.locator('.center .msg.pending')).toHaveCount(0);
  await expect(p.locator('.center .msg[data-id]').filter({ hasText: TEXT })).toBeVisible();
});

test('forward from a private channel with a comment, after the warning', async () => {
  const msg = p.locator('.center .msg[data-id]').filter({ hasText: TEXT });
  await msg.locator('.bd').click({ button: 'right' });
  await p.getByRole('menuitem', { name: 'Forward…' }).click();
  const dlg = p.getByRole('dialog', { name: 'Forward message' });
  await expect(dlg.locator('.fwd-quote')).toHaveText(TEXT);
  await dlg.getByPlaceholder('Search channels and people').fill(DST);
  await dlg.getByRole('option', { name: new RegExp(DST) }).click();
  await expect(dlg.locator('.fwd-warn')).toContainText(`Everyone in #${DST} will be able to see it.`);
  await dlg.getByLabel('Add a message (optional)').fill('please review');
  await dlg.getByRole('button', { name: 'Forward', exact: true }).click();
  await expect(dlg).toBeHidden();
  await expect(p.getByText(`Forwarded to #${DST}.`)).toBeVisible();
});

test('the target shows the snapshot under the comment, and it opens the original', async () => {
  await p.goto(`/c/${dstId}`);
  const fwd = p.locator('.center .msg').filter({ hasText: 'please review' });
  await expect(fwd.locator('.fwd')).toContainText('Forwarded message');
  await expect(fwd.locator('.fwd .md')).toHaveText(TEXT);
  await fwd.getByRole('link', { name: 'Open original' }).click();
  await expect(p).toHaveURL(new RegExp(`/c/${srcId}`));
  await expect(p.locator('.center .msg[data-id]').filter({ hasText: TEXT })).toBeVisible();
});

test('deleting the original clears the snapshot', async () => {
  const msg = p.locator('.center .msg[data-id]').filter({ hasText: TEXT });
  await msg.locator('.bd').click({ button: 'right' });
  await p.getByRole('menuitem', { name: 'Delete message' }).click();
  await p.getByRole('dialog').getByRole('button', { name: 'Delete message' }).click();
  await expect(p.locator('.center .msg[data-id]').filter({ hasText: TEXT })).toHaveCount(0);
  await p.goto(`/c/${dstId}`);
  const fwd = p.locator('.center .msg').filter({ hasText: 'please review' });
  await expect(fwd.locator('.fwd.gone')).toHaveText('The original message was deleted.');
  await expect(fwd.getByText(TEXT)).toHaveCount(0);
});
