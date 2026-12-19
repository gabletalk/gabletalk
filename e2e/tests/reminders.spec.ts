import { type Page, expect, test } from '@playwright/test';
import { signInOwner } from './helpers';

// Message reminders (PRD 3.2, M14-05): "Remind me" from the message menu saves the message with a time;
// when it comes, the server marks it due, the sidebar counts it and every device sees it.
test.describe.configure({ mode: 'serial' });

let p: Page;
let p2: Page;
let msgId = '';
const run = Date.now().toString(36);
const CH = `remind-${run}`;
const TEXT = `renew the certificate ${run}`;

async function call(page: Page, method: string, path: string, body?: unknown) {
  return page.evaluate(async ({ method, path, body }) => {
    const csrf = decodeURIComponent(document.cookie.match(/(?:^|; )csrf_token=([^;]+)/)?.[1] ?? '');
    const r = await fetch(`/api/v1${path}`, {
      method, credentials: 'include',
      headers: { 'content-type': 'application/json', 'X-CSRF-Token': csrf },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    if (!r.ok) throw new Error(`${method} ${path}: ${r.status}`);
    return r.status === 204 ? null : r.json();
  }, { method, path, body });
}

test.beforeAll(async ({ browser }) => {
  p = await (await browser.newContext()).newPage();
  p2 = await (await browser.newContext()).newPage();
  await signInOwner(p);
  await signInOwner(p2);
  const r = await call(p, 'POST', '/conversations', { type: 'public_channel', name: CH }) as { conversation: { id: string } };
  await p.goto(`/c/${r.conversation.id}`);
  await p.locator('.center .comp:not(.editing) [contenteditable=true]').click();
  await p.keyboard.type(TEXT);
  await p.keyboard.press('Enter');
  const msg = p.locator('.center .msg[data-id]').filter({ hasText: TEXT });
  await expect(p.locator('.center .msg.pending')).toHaveCount(0);
  await expect(msg).toBeVisible();
  msgId = (await msg.getAttribute('data-id'))!;
  await p2.goto('/saved');
  await expect(p2.getByRole('heading', { name: 'Saved', exact: true })).toBeVisible();
});

test('"Remind me" from the right-click menu saves the message with a reminder', async () => {
  const msg = p.locator('.center .msg').filter({ hasText: TEXT });
  await msg.locator('.bd').click({ button: 'right' });
  await p.getByRole('menuitem', { name: 'Remind me' }).hover();
  await p.getByRole('menu', { name: 'Remind me' }).getByRole('menuitem', { name: 'In 20 minutes' }).click();
  await expect(p.getByText(/^Reminder set: /)).toBeVisible();
  await expect(msg.getByText('Saved for later')).toBeVisible();
  await expect(msg.locator('.remind-note')).toHaveText(/^Reminder: /);
  // the other device's Saved page shows it with its time
  await expect(p2.locator('.srow').filter({ hasText: TEXT }).locator('.srow-remind')).toHaveText(/^Reminder: /);
});

test('when the time comes it is marked due, here and on the other device', async () => {
  // move the reminder to now (the server takes up to a minute in the past as "now")
  await call(p, 'PATCH', `/me/saved/${msgId}`, { remind_at: new Date().toISOString() });
  const msg = p.locator('.center .msg').filter({ hasText: TEXT });
  await expect(msg.locator('.remind-note.due')).toHaveText('Reminder due', { timeout: 30_000 });
  await expect(p.getByRole('link', { name: /Saved/ }).locator('.pill')).toHaveAttribute('aria-label', '1 reminder due');
  await expect(p2.locator('.srow').filter({ hasText: TEXT }).locator('.srow-remind.due')).toBeVisible();
});

test('marking it done clears the reminder and the count', async () => {
  const row = p2.locator('.srow').filter({ hasText: TEXT });
  await row.hover();
  await row.getByRole('button', { name: 'Mark done' }).click();
  await expect(p2.locator('.split-list .srow').filter({ hasText: TEXT })).toHaveCount(0);
  await expect(p.getByRole('link', { name: /Saved/ }).locator('.pill')).toHaveCount(0);
  await expect(p.locator('.center .msg').filter({ hasText: TEXT }).locator('.remind-note')).toHaveCount(0);
});
