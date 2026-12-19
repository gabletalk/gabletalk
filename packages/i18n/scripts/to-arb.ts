import { existsSync, readFileSync, writeFileSync, mkdirSync, readdirSync } from 'node:fs';
import { basename, join, resolve } from 'node:path';
import { argNames } from '../src/icu';

/** `channel.create.title` -> `channelCreateTitle` (valid Dart identifier, as ARB requires). */
export function arbKey(key: string): string {
  const parts = key.split(/[^A-Za-z0-9]+/).filter(Boolean);
  const k = parts.map((p, i) => (i === 0 ? p.charAt(0).toLowerCase() + p.slice(1) : p.charAt(0).toUpperCase() + p.slice(1))).join('');
  return /^[0-9]/.test(k) ? `k${k}` : k;
}

/** Index of the `}` matching the `{` at `open`. */
function closeOf(s: string, open: number): number {
  let depth = 0;
  for (let i = open; i < s.length; i++) {
    if (s[i] === '{') depth++;
    else if (s[i] === '}' && --depth === 0) return i;
  }
  throw new Error(`Unbalanced braces in "${s}"`);
}

/**
 * Flutter's gen-l10n does not understand ICU's `#` inside plural branches, so
 * `{count, plural, one {# reply} other {# replies}}` becomes
 * `{count, plural, one {{count} reply} other {{count} replies}}`.
 */
export function expandPound(msg: string, pluralArg?: string): string {
  let out = '';
  for (let i = 0; i < msg.length; i++) {
    const c = msg[i]!;
    if (c === '#' && pluralArg) {
      out += `{${pluralArg}}`;
      continue;
    }
    if (c !== '{') {
      out += c;
      continue;
    }
    const end = closeOf(msg, i);
    const inner = msg.slice(i + 1, end);
    const m = /^\s*(\w+)\s*,\s*(plural|selectordinal|select)\s*,/.exec(inner);
    if (!m) {
      out += msg.slice(i, end + 1);
    } else {
      // Branches: `selector {body}` pairs; a plural sets the `#` argument for its bodies.
      const arg = m[2] === 'select' ? pluralArg : m[1];
      let rest = inner.slice(m[0].length);
      let branches = '';
      for (;;) {
        const b = rest.indexOf('{');
        if (b < 0) break;
        const e = closeOf(rest, b);
        branches += rest.slice(0, b) + '{' + expandPound(rest.slice(b + 1, e), arg) + '}';
        rest = rest.slice(e + 1);
      }
      out += '{' + m[0] + branches + rest + '}';
    }
    i = end;
  }
  return out;
}

/** Convert one locale pack to an ARB document. Messages are ICU; only plural `#` is rewritten (see expandPound). */
export function toArb(messages: Record<string, string>, locale: string): Record<string, unknown> {
  const out: Record<string, unknown> = { '@@locale': locale.replace('-', '_') };
  const seen = new Map<string, string>();
  for (const key of Object.keys(messages).sort()) {
    const k = arbKey(key);
    const prev = seen.get(k);
    if (prev) throw new Error(`ARB key collision: "${prev}" and "${key}" both become "${k}"`);
    seen.set(k, key);
    const msg = messages[key]!;
    out[k] = expandPound(msg);
    const names = argNames(msg);
    if (names.length) {
      const placeholders: Record<string, { type: string }> = {};
      for (const n of names) placeholders[n] = { type: n === 'count' || n === 'n' ? 'num' : 'String' };
      out[`@${k}`] = { placeholders };
    }
  }
  return out;
}

/** The module directories under `dir` (packages/i18n/commercial/<module>/), sorted; none when it is absent. */
export function moduleOverlays(dir: string): string[] {
  if (!existsSync(dir)) return [];
  return readdirSync(dir, { withFileTypes: true }).filter((e) => e.isDirectory()).map((e) => join(dir, e.name)).sort();
}

/**
 * Write one ARB per pack. Flutter needs a language-only fallback for a pack with a
 * script or region (`zh-Hans` needs `zh`), so one is written when no such pack exists.
 * Each overlay directory adds the keys of its `<id>.json` to the pack of the same id.
 */
export function convertDir(localesDir: string, outDir: string, overlays: string[] = []): string[] {
  mkdirSync(outDir, { recursive: true });
  const written: string[] = [];
  const ids = readdirSync(localesDir).filter((x) => x.endsWith('.json')).map((f) => basename(f, '.json')).sort();
  const write = (locale: string, messages: Record<string, string>) => {
    const target = join(outDir, `app_${locale.replace('-', '_')}.arb`);
    writeFileSync(target, JSON.stringify(toArb(messages, locale), null, 2) + '\n');
    written.push(target);
  };
  for (const id of ids) {
    const messages = JSON.parse(readFileSync(join(localesDir, `${id}.json`), 'utf8')) as Record<string, string>;
    for (const dir of overlays) {
      const f = join(dir, `${id}.json`);
      if (existsSync(f)) Object.assign(messages, JSON.parse(readFileSync(f, 'utf8')) as Record<string, string>);
    }
    write(id, messages);
    const lang = id.split('-')[0]!;
    if (lang !== id && !ids.includes(lang) && ids.filter((x) => x.startsWith(`${lang}-`))[0] === id) write(lang, messages);
  }
  return written;
}

if (process.argv[1] && resolve(process.argv[1]) === resolve(new URL(import.meta.url).pathname)) {
  const out = process.argv[2] ?? resolve(import.meta.dirname, '../../../apps/mobile/lib/l10n');
  // the commercial modules' strings (packages/i18n/commercial/<module>/), when this checkout has them
  const overlays = moduleOverlays(resolve(import.meta.dirname, '../commercial'));
  for (const f of convertDir(resolve(import.meta.dirname, '../locales'), resolve(out), overlays)) console.log(f);
}
