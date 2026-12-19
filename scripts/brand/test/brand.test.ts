import { cpSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { BrandConfigError, parseBrandYaml } from '../src/config.js';
import { contrast, parseHex, toHex, toOklch, fromOklch } from '../src/color.js';
import { generate } from '../src/generate.js';
import { generateScale } from '../src/scale.js';
import { MAX_SOUND_BYTES, checkSound, notifySoundWav } from '../src/sound.js';

const repoRoot = resolve(__dirname, '../../..');

function workRoot(seed?: string, extra?: (root: string) => void): string {
  const dir = mkdtempSync(join(tmpdir(), 'brand-'));
  cpSync(join(repoRoot, 'branding'), join(dir, 'branding'), { recursive: true });
  if (seed) {
    const p = join(dir, 'branding/brand.yaml');
    writeFileSync(p, readFileSync(p, 'utf8').replace(/seed: ".*"/, `seed: "${seed}"`));
  }
  extra?.(dir);
  return dir;
}

describe('colour maths', () => {
  it('round-trips hex through OKLCH', () => {
    for (const h of ['#0E7C74', '#D9553B', '#FFFFFF', '#000000', '#7F7F7F']) {
      expect(toHex(fromOklch(toOklch(parseHex(h))))).toBe(h);
    }
  });
  it('matches known WCAG ratios', () => {
    expect(contrast(parseHex('#000000'), parseHex('#FFFFFF'))).toBeCloseTo(21, 1);
    expect(contrast(parseHex('#777777'), parseHex('#FFFFFF'))).toBeCloseTo(4.48, 1);
  });
  it('generates an 11-step scale that gets darker', () => {
    const { scale } = generateScale('#0E7C74');
    const Ls = Object.values(scale).map((c) => toOklch(c).L);
    expect(Ls).toHaveLength(11);
    for (let i = 1; i < Ls.length; i++) expect(Ls[i]).toBeLessThan(Ls[i - 1]);
  });
});

describe('theme generation', () => {
  it.each(['#0E7C74', '#F2C94C', '#1B1B3A', '#E5484D'])('emits the M17 surface tokens and keeps the sidebar accent visible for seed %s', (seed) => {
    const res = generate(workRoot(seed));
    for (const name of ['canvas', 'side-hover', 'side-accent', 'mention-bar']) {
      expect(String(res.files['apps/web/src/theme/tokens.generated.css']).match(new RegExp(`--${name}: #`, 'g'))?.length, name).toBe(2 * 4);
    }
    const accent = res.checks.filter((c) => c.fg === 'side-accent');
    expect(accent).toHaveLength(2 * 4);
    for (const c of accent) expect(c.ratio, `${c.theme}/${c.mode}`).toBeGreaterThanOrEqual(3);
  });
  it.each(['#0E7C74', '#F2C94C', '#1B1B3A', '#E5484D'])('all text pairs reach AA for seed %s', (seed) => {
    const res = generate(workRoot(seed));
    expect(res.checks.length).toBeGreaterThan(4 * 2 * 10);
    for (const c of res.checks) {
      expect(c.ok, `${c.theme}/${c.mode}: ${c.fg} on ${c.bg} = ${c.ratio.toFixed(2)}`).toBe(true);
      expect(c.ratio).toBeGreaterThanOrEqual(c.min);
    }
  });

  it('emits one block per theme, dark variants and density blocks', () => {
    const css = generate(workRoot()).files['apps/web/src/theme/tokens.generated.css'] as string;
    for (const id of ['brand', 'graphite', 'paper', 'compact']) {
      expect(css).toContain(`[data-theme-id="${id}"] {`);
      expect(css).toContain(`[data-theme-id="${id}"][data-mode="dark"] {`);
    }
    expect(css).toContain('[data-density="compact"]');
    expect(css).toContain('[data-theme-id="paper"][data-density="comfortable"]');
  });

  it('changes generated output when the brand name changes', () => {
    const a = generate(workRoot());
    const b = generate(workRoot(undefined, (r) => {
      const p = join(r, 'branding/brand.yaml');
      writeFileSync(p, readFileSync(p, 'utf8').replaceAll('Gabletalk', 'Acme Chat'));
    }));
    expect(a.files['apps/web/src/brand.generated.ts']).not.toEqual(b.files['apps/web/src/brand.generated.ts']);
    expect(b.files['branding/generated/brand.json'] as string).toContain('Acme Chat');
    expect(Object.keys(b.files).some((k) => k.startsWith('apps/mobile/')), 'no mobile output without the mobile target').toBe(false);
  });

  it('picks up a custom theme without code changes', () => {
    const res = generate(workRoot(undefined, (r) => {
      writeFileSync(join(r, 'branding/themes/harbor.json'), JSON.stringify({
        id: 'harbor', name: { en: 'Harbor' }, light: { 'side-bg': 'brand(700)', 'side-text': '#FFFFFFC7' },
      }));
      const p = join(r, 'branding/brand.yaml');
      writeFileSync(p, readFileSync(p, 'utf8').replace('compact]', 'compact, harbor]'));
    }));
    expect(res.files['apps/web/src/theme/tokens.generated.css']).toContain('[data-theme-id="harbor"]');
  });

  it('auto-adjusts a sidebar whose text is unreadable and warns', () => {
    const res = generate(workRoot(undefined, (r) => {
      writeFileSync(join(r, 'branding/themes/harbor.json'), JSON.stringify({
        id: 'harbor', name: { en: 'Harbor' }, light: { 'side-bg': '#DDDDDD', 'side-text': '#FFFFFF', 'side-strong': '#FFFFFF', 'side-mute': '#FFFFFF' },
      }));
      const p = join(r, 'branding/brand.yaml');
      writeFileSync(p, readFileSync(p, 'utf8').replace('compact]', 'compact, harbor]'));
    }));
    expect(res.warnings.some((w) => w.includes('harbor') && w.includes('side-bg'))).toBe(true);
    expect(res.checks.filter((c) => c.theme === 'harbor').every((c) => c.ok)).toBe(true);
  });

  it('adjusts a too-light warn / danger colour so text in the background colour stays readable on it', () => {
    const res = generate(workRoot(undefined, (r) => {
      writeFileSync(join(r, 'branding/themes/harbor.json'), JSON.stringify({
        id: 'harbor', name: { en: 'Harbor' }, light: { warn: '#FFD966', danger: '#FF9999' },
      }));
      const p = join(r, 'branding/brand.yaml');
      writeFileSync(p, readFileSync(p, 'utf8').replace('compact]', 'compact, harbor]'));
    }));
    expect(res.warnings.some((w) => w.includes('harbor') && w.includes('"warn"'))).toBe(true);
    const harbor = res.checks.filter((c) => c.theme === 'harbor' && (c.fg === 'warn' || c.fg === 'danger'));
    expect(harbor).toHaveLength(4);
    expect(harbor.every((c) => c.ok)).toBe(true);
  });

  it('fails the build when text/bg cannot reach AA', () => {
    expect(() => generate(workRoot(undefined, (r) => {
      writeFileSync(join(r, 'branding/themes/bad.json'), JSON.stringify({
        id: 'bad', name: { en: 'Bad' }, light: { text: '#FEFEFE' },
      }));
      const p = join(r, 'branding/brand.yaml');
      writeFileSync(p, readFileSync(p, 'utf8').replace('compact]', 'compact, bad]'));
    }))).toThrow(/"text" on "bg"/);
  });

  const withTheme = (theme: Record<string, unknown>) => () => generate(workRoot(undefined, (r) => {
    writeFileSync(join(r, 'branding/themes/harbor.json'), JSON.stringify({ id: 'harbor', name: { en: 'Harbor' }, ...theme }));
    const p = join(r, 'branding/brand.yaml');
    writeFileSync(p, readFileSync(p, 'utf8').replace('compact]', 'compact, harbor]'));
  }));

  it.each([
    ['a brand level that does not exist', { light: { 'side-bg': 'brand(1234)' } }, /harbor.*brand\(1234\)/s],
    ['a gray level that is not a number', { light: { 'side-bg': 'gray(x)' } }, /harbor.*gray\(x\)/s],
    ['an unknown token reference', { light: { 'side-bg': 'sidebar' } }, /harbor.*sidebar/s],
    ['a broken hex colour', { dark: { 'side-bg': '#GGG' } }, /harbor.*#GGG/s],
    ['a CSS colour name', { light: { text: 'red' } }, /harbor.*red/s],
    ['tokens that refer to each other in a loop', { light: { 'side-bg': 'side-text', 'side-text': 'side-bg' } }, /harbor.*(loop|refer)/s],
    ['a density value that is not a pixel size', { density: { comfortable: { 'row-h': '1px; } body { display: none' } } }, /harbor.*row-h/s],
    ['an unknown density token', { density: { compact: { 'font-family': '12px' } } }, /harbor.*font-family/s],
    ['text smaller than 12px', { density: { compact: { 'fs-small': '11px' } } }, /harbor.*fs-small.*12px/s],
  ])('reports %s with the file and the value', (_name, theme, msg) => {
    expect(withTheme(theme)).toThrow(msg);
  });

  it('accepts every value form the guide documents', () => {
    const res = withTheme({
      light: { 'side-bg': 'brand(700)', 'side-text': '#FFFFFFC7', 'side-selected': 'mix(brand, side-bg, 20)', 'side-border': 'gray(300)', 'side-mute': '#ccc' },
      dark: { 'side-bg': 'brand(900)' },
      density: { comfortable: { 'row-h': '31px', 'msg-gap': '12px' }, compact: { 'row-h': '27.5px' } },
    })();
    expect(res.files['apps/web/src/theme/tokens.generated.css']).toContain('[data-theme-id="harbor"][data-density="comfortable"]');
  });

  it('publishes the theme JSON Schema next to the themes for editors', () => {
    const res = generate(workRoot());
    const schema = JSON.parse(String(res.files['branding/theme.schema.json']));
    expect(schema.properties.id.pattern).toBeTruthy();
    expect(schema.properties.light.properties['side-bg']).toBeTruthy();
  });

  it('rejects a theme file that breaks the JSON schema', () => {
    expect(() => generate(workRoot(undefined, (r) => {
      writeFileSync(join(r, 'branding/themes/oops.json'), JSON.stringify({ id: 'Oops!', name: { en: 'x' }, light: { nope: '#fff' } }));
    }))).toThrow(BrandConfigError);
  });
});

describe('brand.yaml validation', () => {
  const ok = readFileSync(join(repoRoot, 'branding/brand.yaml'), 'utf8');
  it('accepts the shipped file', () => {
    expect(parseBrandYaml(ok).name).toBe('Gabletalk');
  });
  it('reports YAML syntax errors', () => {
    expect(() => parseBrandYaml('name: [unclosed')).toThrow(/YAML syntax error/);
  });
  it('says where the domain goes instead of accepting the old domain key', () => {
    expect(() => parseBrandYaml(ok + '\ndomain: chat.example.com\n')).toThrow(/"domain" is not used: the server's domain is APP_DOMAIN/);
  });
  it('generates the sender name for the server', () => {
    const out = generate(repoRoot).files['server/internal/brand/brand.generated.json'];
    expect(JSON.parse(String(out))).toEqual({ name: 'Gabletalk', email_from_name: 'Gabletalk' });
  });
  it('lists every problem with the field name', () => {
    try {
      parseBrandYaml('name: ""\nseed: red\nbogus: 1\ndesktop: {app_id: nodots}\nmobile: {}\nthemes: {default: x, enabled: [brand]}\n');
      throw new Error('should have thrown');
    } catch (e) {
      const msg = (e as Error).message;
      expect(msg).toContain('unknown key "bogus"');
      expect(msg).toContain('"name" must be a non-empty string');
      expect(msg).toContain('"seed" must be a #RRGGBB colour');
      expect(msg).toContain('"desktop.app_id"');
      expect(msg).toContain('"mobile.package_id" is required');
      expect(msg).toContain('"themes.default" ("x") must be listed');
    }
  });
  it('checks the optional desktop update source and link scheme', () => {
    const withDesktop = (extra: string) => ok.replace('  app_id: com.gabletalk.desktop', `  app_id: com.gabletalk.desktop\n${extra}`);
    const d = parseBrandYaml(withDesktop('  update_url: https://updates.example.com/desktop\n  protocol: acmechat')).desktop;
    expect(d).toMatchObject({ update_url: 'https://updates.example.com/desktop', protocol: 'acmechat' });
    expect(() => parseBrandYaml(withDesktop('  update_url: http://updates.example.com'))).toThrow(/"desktop.update_url" must be an https URL/);
    expect(() => parseBrandYaml(withDesktop('  protocol: https'))).toThrow(/"desktop.protocol"/);
    expect(() => parseBrandYaml(withDesktop('  protocol: Acme Chat'))).toThrow(/"desktop.protocol"/);
  });
  it('reads the Windows publisher name(s) for update signature checks', () => {
    const withDesktop = (extra: string) => ok.replace('  app_id: com.gabletalk.desktop', `  app_id: com.gabletalk.desktop\n${extra}`);
    expect(parseBrandYaml(withDesktop('  windows_publisher: Acme Ltd')).desktop.windows_publisher).toEqual(['Acme Ltd']);
    expect(parseBrandYaml(withDesktop('  windows_publisher: [Acme Ltd, Acme Limited]')).desktop.windows_publisher).toEqual(['Acme Ltd', 'Acme Limited']);
    expect(parseBrandYaml(ok).desktop.windows_publisher).toBeUndefined();
    expect(() => parseBrandYaml(withDesktop('  windows_publisher: []'))).toThrow(/"desktop.windows_publisher"/);
    expect(() => parseBrandYaml(withDesktop('  windows_publisher: [1]'))).toThrow(/"desktop.windows_publisher"/);
  });
  it('rejects a missing logo file', () => {
    expect(() => generate(workRoot(undefined, (r) => {
      const p = join(r, 'branding/brand.yaml');
      writeFileSync(p, readFileSync(p, 'utf8').replace(/^logo: \S+/m, 'logo: missing.svg'));
    }))).toThrow(/logo file "missing.svg" not found/);
  });
});

describe('notification sound', () => {
  it('synthesizes the same valid 16-bit mono WAV every time, and the committed file matches', () => {
    const a = notifySoundWav();
    expect(a.equals(notifySoundWav())).toBe(true);
    expect(checkSound(a)).toEqual([]);
    expect(a.readUInt16LE(22)).toBe(1); // mono
    expect(a.readUInt16LE(34)).toBe(16); // bits
    expect(a.equals(readFileSync(join(repoRoot, 'branding/notify.wav')))).toBe(true);
  });
  it('copies branding/notify.wav into the web app and exposes its URL', () => {
    const res = generate(workRoot());
    expect(res.files['apps/web/public/brand/notify.wav']).toBeInstanceOf(Buffer);
    expect(res.files['apps/web/src/brand.generated.ts']).toContain('soundUrl: "/brand/notify.wav"');
  });
  it('has no sound when the file is removed', () => {
    const res = generate(workRoot(undefined, (r) => rmSync(join(r, 'branding/notify.wav'))));
    expect(res.files['apps/web/public/brand/notify.wav']).toBeUndefined();
    expect(res.files['apps/web/src/brand.generated.ts']).toContain('soundUrl: null');
  });
  it('rejects a file that is not WAV or is too long', () => {
    expect(() => generate(workRoot(undefined, (r) => writeFileSync(join(r, 'branding/notify.wav'), 'ID3 not a wav file at all, mp3 perhaps............')))).toThrow(/not a WAV file/);
    expect(checkSound(Buffer.alloc(MAX_SOUND_BYTES + 1))).toEqual([expect.stringMatching(/keep it under/)]);
  });
});
