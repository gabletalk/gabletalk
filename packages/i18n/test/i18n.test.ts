import { describe, expect, it } from 'vitest';
import { readFileSync, readdirSync, statSync, mkdtempSync, existsSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { LOCALES, argNames, format } from '../src';
import { arbKey, convertDir, expandPound, moduleOverlays, toArb } from '../scripts/to-arb';

const en = LOCALES[0].messages;

describe('language packs', () => {
  it('registry matches the files in locales/', () => {
    const files = readdirSync(resolve(__dirname, '../locales')).map((f) => f.replace('.json', '')).sort();
    expect(LOCALES.map((l) => l.id).sort()).toEqual(files);
  });

  for (const l of LOCALES) {
    it(`${l.id} has exactly the same keys as en`, () => {
      const a = Object.keys(en).sort(), b = Object.keys(l.messages).sort();
      expect(b.filter((k) => !a.includes(k)), 'extra keys').toEqual([]);
      expect(a.filter((k) => !b.includes(k)), 'missing keys').toEqual([]);
    });
    it(`${l.id} uses the same placeholders as en`, () => {
      for (const k of Object.keys(en)) {
        if (!(k in l.messages)) continue;
        expect(argNames(l.messages[k]!), k).toEqual(argNames(en[k]!));
      }
    });
    it(`${l.id} has no empty values and no legacy {{ }} placeholders`, () => {
      for (const [k, v] of Object.entries(l.messages)) {
        expect(v.trim(), k).not.toBe('');
        expect(v, k).not.toContain('{{');
      }
    });
  }

  it('every literal t("key") used in the core of apps/web/src exists in the packs', () => {
    const root = resolve(__dirname, '../../../apps/web/src');
    const used = new Map<string, string>();
    const walk = (d: string) => {
      for (const f of readdirSync(d)) {
        const p = join(d, f);
        if (statSync(p).isDirectory()) { if (f !== 'commercial') walk(p); } // module code brings its own strings
        else if (/\.(tsx?|ts)$/.test(f) && !f.endsWith('.generated.ts')) {
          for (const m of readFileSync(p, 'utf8').matchAll(/\b(?:t|tt)\(\s*['"`]([a-zA-Z0-9_.]+)['"`]/g)) used.set(m[1]!, p);
        }
      }
    };
    if (!existsSync(root)) return;
    walk(root);
    const missing = [...used].filter(([k]) => !(k in en)).map(([k, p]) => `${k} (${p})`);
    expect(missing).toEqual([]);
  });
});

describe('ICU runtime', () => {
  it('interpolates', () => expect(format('Hello {name}!', { name: 'Ada' })).toBe('Hello Ada!'));
  it('plural en', () => {
    const m = '{count, plural, one {# reply} other {# replies}}';
    expect(format(m, { count: 1 }, 'en')).toBe('1 reply');
    expect(format(m, { count: 1200 }, 'en')).toBe('1,200 replies');
  });
  it('exact match and nested args', () => {
    const m = '{count, plural, =0 {No items in {where}} other {# items}}';
    expect(format(m, { count: 0, where: 'inbox' })).toBe('No items in inbox');
  });
  it('plural zh uses other', () => expect(format('{count, plural, other {# 条}}', { count: 3 }, 'zh-Hans')).toBe('3 条'));
  it('lists argument names', () => expect(argNames('{a} {count, plural, one {# {b}} other {#}}')).toEqual(['a', 'b', 'count']));
});

describe('to-arb', () => {
  it('builds camelCase keys', () => {
    expect(arbKey('channel.create.title')).toBe('channelCreateTitle');
    expect(arbKey('err.NETWORK')).toBe('errNETWORK');
  });
  it('emits locale, messages and placeholder metadata', () => {
    const arb = toArb({ 'a.b': 'Hi {name}', 'x.c': '{count, plural, one {# a} other {# b}}', 'plain': 'ok' }, 'zh-Hans');
    expect(arb['@@locale']).toBe('zh_Hans');
    expect(arb.aB).toBe('Hi {name}');
    expect(arb['@aB']).toEqual({ placeholders: { name: { type: 'String' } } });
    expect(arb['@xC']).toEqual({ placeholders: { count: { type: 'num' } } });
    expect(arb['@plain']).toBeUndefined();
  });
  it('rejects colliding keys', () => expect(() => toArb({ 'a.b': '1', 'a_b': '2' }, 'en')).toThrow(/collision/));
  it('converts every real pack', () => {
    const out = mkdtempSync(join(tmpdir(), 'arb-'));
    const files = convertDir(resolve(__dirname, '../locales'), out);
    expect(files.map((f) => f.split('/').pop()).sort()).toEqual([...LOCALES.map((l) => `app_${l.id.replace('-', '_')}.arb`), 'app_zh.arb'].sort());
    for (const f of files) expect(Object.keys(JSON.parse(readFileSync(f, 'utf8'))).length).toBeGreaterThan(100);
    expect(JSON.parse(readFileSync(join(out, 'app_zh.arb'), 'utf8'))['@@locale']).toBe('zh');
  });
  it('rewrites plural # for gen-l10n, leaving other text alone', () => {
    expect(expandPound('{count, plural, one {# reply} other {# replies}}')).toBe('{count, plural, one {{count} reply} other {{count} replies}}');
    expect(expandPound('Hi {name}, #1')).toBe('Hi {name}, #1');
    expect(expandPound('{n, plural, one {Add # in {room}} other {Add # in {room}}}')).toBe('{n, plural, one {Add {n} in {room}} other {Add {n} in {room}}}');
    expect(expandPound('{g, select, a {{count, plural, other {# x}}} other {y}}')).toBe('{g, select, a {{count, plural, other {{count} x}}} other {y}}');
  });

  // When this checkout has no export/ directory (an exported edition), the ARB files may carry entries for
  // parts that are not included, so every generated entry must match; in the main repository the files
  // must be exactly what the generator writes.
  it('the mobile app ARB files are up to date (run `pnpm --filter @app/i18n to-arb`)', () => {
    const mobile = resolve(__dirname, '../../../apps/mobile/lib/l10n');
    if (!existsSync(mobile)) return;
    const exact = existsSync(resolve(__dirname, '../../../export'));
    const out = mkdtempSync(join(tmpdir(), 'arb-'));
    const overlays = moduleOverlays(resolve(__dirname, '../commercial'));
    for (const f of convertDir(resolve(__dirname, '../locales'), out, overlays)) {
      const name = f.split('/').pop()!;
      const committed = readFileSync(join(mobile, name), 'utf8');
      if (exact) expect(committed, name).toBe(readFileSync(f, 'utf8'));
      else expect(JSON.parse(committed), name).toMatchObject(JSON.parse(readFileSync(f, 'utf8')) as Record<string, unknown>);
    }
  });
});
