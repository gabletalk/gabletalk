import { type Page, expect, test } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { signInOwner, state } from './helpers';

// DESIGN_SYSTEM §12 page checklist (M4-16): screenshots of the main pages across themes, modes,
// densities, languages, 1.3x zoom and three window widths, plus automatic checks for horizontal
// overflow, untranslated i18n keys and page errors. Opt-in: E2E_MATRIX=1. Output in e2e/matrix-out/.
test.skip(!process.env.E2E_MATRIX, 'set E2E_MATRIX=1 to run the page matrix');
test.setTimeout(30 * 60_000);

const here = dirname(fileURLToPath(import.meta.url));
const OUT = join(here, '../matrix-out');
const KEYS = new Set(Object.keys(JSON.parse(readFileSync(join(here, '../../packages/i18n/locales/en.json'), 'utf8')) as Record<string, string>));

interface Combo { id: string; theme: string; mode: 'light' | 'dark'; density: 'comfortable' | 'compact'; locale: 'en' | 'zh-Hans'; zoom: number }
const COMBOS: Combo[] = [
  { id: 'brand-light-comfortable-en', theme: 'brand', mode: 'light', density: 'comfortable', locale: 'en', zoom: 1 },
  { id: 'brand-dark-comfortable-zh', theme: 'brand', mode: 'dark', density: 'comfortable', locale: 'zh-Hans', zoom: 1 },
  { id: 'compact-dark-compact-en', theme: 'compact', mode: 'dark', density: 'compact', locale: 'en', zoom: 1 },
  { id: 'graphite-light-compact-zh-zoom130', theme: 'graphite', mode: 'light', density: 'compact', locale: 'zh-Hans', zoom: 1.3 },
  { id: 'paper-dark-comfortable-en-zoom130', theme: 'paper', mode: 'dark', density: 'comfortable', locale: 'en', zoom: 1.3 },
];
const WIDTHS = [1440, 1024, 768];

interface Result { combo: string; width: number; page: string; overflowPx: number; spill: string[]; rawKeys: string[]; errors: string[] }

test('page matrix', async ({ browser }) => {
  const { bin, serverEnv } = state();
  execFileSync(bin, ['demo', 'seed'], { env: { ...process.env, ...serverEnv }, encoding: 'utf8' });

  // find the demo channel, a thread in it, and set up the page list
  const setup = await (await browser.newContext()).newPage();
  await signInOwner(setup);
  await setup.getByRole('navigation', { name: 'Sidebar' }).getByRole('link', { name: /^engineering/ }).click();
  await expect(setup.getByText(/3 replies/i)).toBeVisible();
  const channel = new URL(setup.url()).pathname;
  await setup.getByText(/3 replies/i).click();
  await expect(setup.getByText('Fixed, thanks!')).toBeVisible();
  const thread = new URL(setup.url()).pathname + new URL(setup.url()).search;
  const cookies = await setup.context().cookies();
  await setup.context().close();

  const pages: Array<{ name: string; path: string; ready?: (p: Page) => Promise<unknown>; after?: (p: Page) => Promise<unknown> }> = [
    { name: 'channel', path: channel, ready: (p) => p.locator('.msg').first().waitFor() },
    { name: 'channel-thread', path: thread, ready: (p) => p.getByRole('complementary').locator('.msg').first().waitFor() },
    { name: 'quick-switcher', path: channel, ready: (p) => p.locator('.msg').first().waitFor(), after: async (p) => { await p.keyboard.press('ControlOrMeta+k'); await p.getByRole('dialog').waitFor(); } },
    { name: 'dms', path: '/dms' },
    { name: 'threads', path: '/threads' },
    { name: 'mentions', path: '/mentions' },
    { name: 'browse', path: '/browse' },
    { name: 'search-start', path: '/search' },
    { name: 'search-results', path: '/search?q=the' },
    { name: 'search-none', path: '/search?q=zzqqxxnothing' },
    { name: 'not-found', path: '/no/such/page' },
    ...['profile', 'security', 'appearance', 'notifications', 'shortcuts', 'about'].map((t) => ({ name: `settings-${t}`, path: `/settings/${t}` })),
    ...['dashboard', 'members', 'channels', 'settings', 'services', 'webhooks', 'audit'].map((t) => ({ name: `admin-${t}`, path: `/admin/${t}` })),
  ];

  const results: Result[] = [];
  for (const c of COMBOS) {
    for (const width of WIDTHS) {
      // the account has no language set, so the app follows the browser's
      const ctx = await browser.newContext({ viewport: { width, height: 900 }, locale: c.locale === 'zh-Hans' ? 'zh-CN' : 'en-US' });
      await ctx.addCookies(cookies);
      await ctx.addInitScript(({ zoom }) => {
        if (zoom !== 1) document.addEventListener('DOMContentLoaded', () => { document.documentElement.style.zoom = String(zoom); });
      }, { zoom: c.zoom });
      const p = await ctx.newPage();
      const errors: string[] = [];
      p.on('pageerror', (e) => errors.push(e.message));
      // appearance through the real preference API, as the settings page does
      await p.goto('/');
      await p.waitForURL(/\/c\//);
      const ok = await p.evaluate(async (a) => {
        const csrf = decodeURIComponent(document.cookie.match(/(?:^|; )csrf_token=([^;]+)/)?.[1] ?? '');
        const r = await fetch('/api/v1/me/prefs', { method: 'PATCH', credentials: 'include', headers: { 'content-type': 'application/json', 'X-CSRF-Token': csrf }, body: JSON.stringify(a) });
        return r.ok;
      }, { theme: c.theme, mode: c.mode, density: c.density });
      expect(ok).toBe(true);

      for (const pg of pages) {
        errors.length = 0;
        await p.goto(pg.path);
        await (pg.ready ?? ((x: Page) => x.locator('.main-col, .admin, main').first().waitFor()))(p);
        await expect.poll(() => p.evaluate(() => document.documentElement.dataset.themeId)).toBe(c.theme);
        await p.waitForLoadState('networkidle').catch(() => {});
        await p.waitForTimeout(150); // let skeletons resolve and fonts settle
        if (pg.after) await pg.after(p);
        // finish entrance animations (dialogs pop in), skipping endless ones such as spinners
        await p.evaluate(() => Promise.all(document.getAnimations().filter((a) => Number.isFinite(a.effect?.getComputedTiming().endTime ?? Infinity)).map((a) => a.finished.catch(() => {}))));
        const info = await p.evaluate(() => ({
          overflowPx: document.documentElement.scrollWidth - document.documentElement.clientWidth,
          // a child sticking out of the composer, a dialog, a side panel or a header (they do not scroll sideways)
          spill: [...document.querySelectorAll<HTMLElement>('.comp, .dialog, .panel, .chead')].flatMap((box) => {
            const b = box.getBoundingClientRect();
            return [...box.querySelectorAll<HTMLElement>('button, a, input, .icon-btn')].filter((el) => {
              const r = el.getBoundingClientRect();
              return r.width > 0 && (r.right > b.right + 1 || r.left < b.left - 1);
            }).map((el) => `${box.className.split(' ')[0]} > ${el.getAttribute('aria-label') ?? el.textContent?.trim().slice(0, 20) ?? el.tagName}`);
          }),
          text: document.body.innerText,
        }));
        const rawKeys = [...new Set(info.text.match(/\b[a-z]+\.[a-zA-Z_]+\b/g) ?? [])].filter((k) => KEYS.has(k));
        const dir = join(OUT, c.id, String(width));
        mkdirSync(dir, { recursive: true });
        await p.screenshot({ path: join(dir, `${pg.name}.png`) });
        results.push({ combo: c.id, width, page: pg.name, overflowPx: Math.max(0, info.overflowPx), spill: [...new Set(info.spill)], rawKeys, errors: [...errors] });
      }
      await ctx.close();
    }
  }
  mkdirSync(OUT, { recursive: true });
  writeFileSync(join(OUT, 'results.json'), JSON.stringify(results, null, 2));
  const bad = results.filter((r) => r.overflowPx > 0 || r.spill.length || r.rawKeys.length || r.errors.length);
  console.log(`${results.length} screenshots in ${OUT}; ${bad.length} with problems`);
  for (const r of bad) console.log(`  ${r.combo} ${r.width} ${r.page}: overflow ${r.overflowPx}px spill [${r.spill}] keys [${r.rawKeys}] errors [${r.errors}]`);
  expect(bad).toEqual([]);
});
