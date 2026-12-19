import { expect, test } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { PG_CONTAINER, STATE_DIR } from '../global-setup';
import { OWNER, signInOwner as signIn } from './helpers';

// M4-09: a channel with 10,000 messages. Only a window of rows may be in the DOM, the row on screen must
// not jump while older pages are loaded, and scrolling is measured (numbers are recorded, not asserted).
const N = 10_000;
/** WIN_MAX in MessageList.tsx */
const WIN_MAX = 240;

test.describe.configure({ mode: 'serial' });
test.setTimeout(240_000);
let channelId = '';

const psql = (sql: string) => execFileSync('docker', ['exec', '-i', PG_CONTAINER, 'psql', '-U', 'postgres', '-d', 'app', '-v', 'ON_ERROR_STOP=1', '-qAt'], { input: sql, encoding: 'utf8' });

test('a channel with 10,000 messages: bounded DOM, stable position, measured scrolling', async ({ browser }) => {
  const page = await (await browser.newContext({ viewport: { width: 1360, height: 860 } })).newPage();
  await signIn(page);
  const id = await page.evaluate(async () => {
    const csrf = decodeURIComponent(document.cookie.match(/csrf_token=([^;]+)/)?.[1] ?? '');
    const r = await fetch('/api/v1/conversations', { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf }, body: JSON.stringify({ type: 'public_channel', name: `load-${Date.now()}` }) });
    const j = await r.json();
    return (j.conversation?.id ?? j.id) as string;
  });
  expect(id).toMatch(/^[0-9a-f-]{36}$/);
  channelId = id;
  // Bulk insert straight into the database (the API rate-limits senders). Every 7th message has a second paragraph,
  // every 50th a code block, so rows have different heights.
  psql(`
    INSERT INTO messages (id, conversation_id, stream_id, seq, sender_id, sender_kind, kind, body, created_at)
    SELECT gen_random_uuid(), c.id, c.id, c.last_seq + g, u.id, 'user', 'text',
           'Load test message ' || g || CASE WHEN g % 7 = 0 THEN E'\\n\\nSecond paragraph with **bold** text and \`code\`.' ELSE '' END
             || CASE WHEN g % 50 = 0 THEN E'\\n\`\`\`go\\nfunc main() {\\n\\tprintln("hi")\\n}\\n\`\`\`' ELSE '' END,
           now() - interval '1 minute' * (${N} - g)
    FROM conversations c, users u, generate_series(1, ${N}) g
    WHERE c.id = '${id}' AND u.email = '${OWNER.email}';
    UPDATE conversations SET last_seq = last_seq + ${N}, change_seq = nextval('change_seq_global'), last_message_at = now() WHERE id = '${id}';
  `);

  await page.goto(`/c/${id}`);
  await expect(page.getByText(`Load test message ${N}`, { exact: true })).toBeVisible();
  const feed = page.locator('.feed');

  // Phase 1: scroll to the top again and again until the first message is loaded.
  // Each step either reveals older rows already in memory or loads an older page from the server.
  const stats = { steps: 0, maxRows: 0, maxJump: 0 };
  const t0 = Date.now();
  for (; stats.steps < 2000; stats.steps++) {
    const done = await page.evaluate(() => !!document.querySelector('.feed')?.textContent?.includes('Load test message 1\n') || [...document.querySelectorAll('.feed .md')].some((e) => e.textContent?.trim() === 'Load test message 1'));
    if (done) break;
    // the row at the top of the screen, and where it is
    const before = await feed.evaluate((el) => {
      el.scrollTop = 0;
      const top = el.getBoundingClientRect().top;
      const row = [...el.querySelectorAll<HTMLElement>('[data-id]')].find((r) => r.getBoundingClientRect().bottom > top)!;
      return { id: row.dataset.id!, top: row.getBoundingClientRect().top - top };
    });
    await page.waitForFunction(() => !document.querySelector('.feed [role=status]'), undefined, { timeout: 15_000 });
    await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
    const after = await feed.evaluate((el, rowId) => {
      const r = el.querySelector<HTMLElement>(`[data-id="${rowId}"]`);
      return { top: r ? r.getBoundingClientRect().top - el.getBoundingClientRect().top : null, rows: el.querySelectorAll('[data-id]').length };
    }, before.id);
    expect(after.top, `row ${before.id} left the DOM after step ${stats.steps}`).not.toBeNull();
    stats.maxJump = Math.max(stats.maxJump, Math.abs(after.top! - before.top));
    stats.maxRows = Math.max(stats.maxRows, after.rows);
  }
  const loadAllMs = Date.now() - t0;
  await expect(page.getByText('Load test message 1', { exact: true })).toBeVisible();
  expect(stats.maxRows).toBeLessThanOrEqual(WIN_MAX + 1);
  expect(stats.maxJump).toBeLessThanOrEqual(2);

  // Phase 2: scroll from the oldest message down to the newest, 600 px per frame, and time every frame.
  const perf = await feed.evaluate(async (el) => {
    const frames: number[] = [];
    let maxRows = 0;
    let last = performance.now();
    const start = last;
    for (let i = 0; i < 20000; i++) {
      el.scrollTop += 600;
      await new Promise((r) => requestAnimationFrame(r));
      const now = performance.now();
      frames.push(now - last);
      last = now;
      maxRows = Math.max(maxRows, el.querySelectorAll('[data-id]').length);
      const atEnd = el.scrollHeight - el.scrollTop - el.clientHeight < 2 && !document.querySelector('.jump-bottom');
      if (atEnd) break;
    }
    frames.sort((a, b) => a - b);
    const q = (p: number) => Math.round(frames[Math.min(frames.length - 1, Math.floor(frames.length * p))] * 10) / 10;
    return { frames: frames.length, totalMs: Math.round(performance.now() - start), p50: q(0.5), p95: q(0.95), p99: q(0.99), max: q(1), over50ms: frames.filter((f) => f > 50).length, maxRows };
  });
  await expect(page.getByText(`Load test message ${N}`, { exact: true })).toBeVisible();
  expect(perf.maxRows).toBeLessThanOrEqual(WIN_MAX + 1);

  const result = { messages: N, phase1: { ...stats, loadAllMs }, phase2: perf, userAgent: await page.evaluate(() => navigator.userAgent) };
  console.log(`MESSAGE_LIST_PERF ${JSON.stringify(result)}`);
  mkdirSync(STATE_DIR, { recursive: true });
  writeFileSync(join(STATE_DIR, 'message-list-perf.json'), JSON.stringify(result, null, 2));
});

test('jumping to an old message shows it in a small window; scrolling down loads newer pages', async ({ browser }) => {
  test.skip(!channelId, 'needs the channel from the previous test');
  const page = await (await browser.newContext({ viewport: { width: 1360, height: 860 } })).newPage();
  await signIn(page);
  const seq = Number(psql(`SELECT seq FROM messages WHERE stream_id = '${channelId}' AND body = 'Load test message 5001'`).trim());
  await page.goto(`/c/${channelId}?seq=${seq}`);
  const target = page.locator(`[data-seq="${seq}"]`);
  await expect(target).toBeVisible();
  await expect(target).toBeInViewport();
  await expect(page.getByRole('button', { name: 'Jump to latest' })).toBeVisible();
  const feed = page.locator('.feed');
  for (let i = 0; i < 40; i++) {
    if (await page.getByText('Load test message 5301', { exact: true }).count()) break;
    await feed.evaluate((el) => { el.scrollTop = el.scrollHeight; });
    await page.waitForFunction(() => !document.querySelector('.feed [role=status]'), undefined, { timeout: 15_000 });
  }
  await expect(page.getByText('Load test message 5301', { exact: true })).toBeAttached();
  expect(await feed.evaluate((el) => el.querySelectorAll('[data-id]').length)).toBeLessThanOrEqual(WIN_MAX + 1);
  await page.getByRole('button', { name: 'Jump to latest' }).click();
  await expect(page.getByText(`Load test message ${N}`, { exact: true })).toBeVisible();
});
