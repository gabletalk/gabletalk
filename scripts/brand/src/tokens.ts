import { type Color, contrast, fromOklch, mix, over, parseHex, shiftL, toHex, toOklch } from './color.js';
import { type BrandScale, LEVELS, type Level, generateGray } from './scale.js';

/** Density tokens and their defaults (DESIGN_SYSTEM section 4); a theme may override these and nothing else. */
export const DENSITY: Record<'comfortable' | 'compact', Record<string, string>> = {
  comfortable: { 'fs-body': '15px', 'fs-small': '12px', 'row-h': '30px', 'msg-gap': '10px', 'avatar-msg': '36px', 'pad-x': '18px' },
  compact: { 'fs-body': '14px', 'fs-small': '12px', 'row-h': '28px', 'msg-gap': '6px', 'avatar-msg': '28px', 'pad-x': '14px' },
};

export const TOKEN_NAMES = [
  'bg', 'surface', 'surface-2', 'text', 'text-mute', 'border', 'border-strong',
  'brand', 'on-brand', 'brand-soft', 'brand-text', 'link', 'mention-bg', 'mention-text',
  'highlight', 'badge', 'on-badge', 'ok', 'warn', 'danger', 'code-bg', 'code-text',
  'rail-bg', 'side-bg', 'side-border', 'side-surface', 'side-text', 'side-mute', 'side-strong', 'side-selected',
  'canvas', 'side-hover', 'side-accent', 'mention-bar',
] as const;
export type TokenName = (typeof TOKEN_NAMES)[number];
export type Mode = 'light' | 'dark';
export type TokenMap = Partial<Record<TokenName, string>>;

export interface ThemeDef {
  id: string;
  name: Record<string, string>;
  radius: { sm: number; lg: number };
  avatar: 'rounded' | 'circle';
  defaults: { density: 'comfortable' | 'compact'; mode: 'light' | 'dark' };
  light?: TokenMap;
  dark?: TokenMap;
  density?: Partial<Record<'comfortable' | 'compact', Record<string, string>>>;
}

export interface Check {
  fg: TokenName;
  bg: TokenName;
  min: number;
  ratio: number;
  ok: boolean;
}
export interface ResolvedTheme {
  tokens: Record<TokenName, Color>;
  checks: Check[];
  warnings: string[];
}

/** Shared content-area values (DESIGN_SYSTEM section 3.1) plus neutral sidebar fallbacks. */
export function commonDefaults(mode: Mode, brandIndex: Level): Record<TokenName, string> {
  const light = mode === 'light';
  return {
    bg: light ? '#FFFFFF' : '#1A1C20',
    surface: light ? '#F7F8F9' : '#22252A',
    'surface-2': light ? '#ECEEF1' : '#2C3036',
    text: light ? '#1A1C20' : '#E8EAED',
    'text-mute': light ? '#666B73' : '#9AA0A8',
    border: light ? '#E5E6E8' : '#2C2F35',
    'border-strong': light ? '#CFD2D6' : '#3A3E45',
    brand: `brand(${brandIndex})`,
    'on-brand': '#FFFFFF',
    'brand-soft': light ? 'brand(100)' : 'brand(900)',
    'brand-text': light ? 'brand(700)' : 'brand(300)',
    link: light ? 'brand(700)' : 'brand(300)',
    'mention-bg': light ? 'brand(100)' : 'brand(900)',
    'mention-text': light ? 'brand(700)' : 'brand(300)',
    highlight: light ? '#FFF8E6' : '#2A2618',
    badge: light ? '#D93A3A' : '#F05252',
    'on-badge': '#FFFFFF',
    ok: light ? '#2F9E5B' : '#3FB96F',
    warn: light ? '#B45309' : '#E0A030',
    danger: light ? '#C93232' : '#F26B6B',
    'code-bg': light ? '#F6F7F8' : '#141619',
    // inline code text: a warm brick red that sets code apart from prose
    'code-text': light ? '#B3363F' : '#F2939A',
    'rail-bg': light ? '#E9EAEC' : '#0C0E11',
    'side-bg': light ? '#F3F4F6' : '#111215',
    'side-border': light ? '#DFE2E6' : '#202227',
    'side-surface': light ? '#E6E8EC' : '#1B1D21',
    'side-text': light ? '#454A52' : '#A3A8B0',
    'side-mute': light ? '#737882' : '#757A83',
    'side-strong': light ? '#111317' : '#EEF0F3',
    'side-selected': light ? 'mix(brand, side-bg, 16)' : 'mix(brand, side-bg, 32)',
    // M17-02: the backdrop around the main card, sidebar hover, the selected-item accent and the mention bar.
    canvas: light ? 'mix(brand, #EEF1F2, 5)' : '#101215',
    'side-hover': 'mix(side-strong, side-bg, 9)',
    'side-accent': 'brand',
    'mention-bar': light ? '#D99A0B' : '#E0A030',
  };
}

// ---- expression resolver -------------------------------------------------

type Lookup = (name: TokenName) => Color;

function splitArgs(s: string): string[] {
  const out: string[] = [];
  let depth = 0, cur = '';
  for (const ch of s) {
    if (ch === '(') depth++;
    if (ch === ')') depth--;
    if (ch === ',' && depth === 0) { out.push(cur.trim()); cur = ''; } else cur += ch;
  }
  out.push(cur.trim());
  return out;
}

export function evalExpr(expr: string, bs: BrandScale, gray: ReturnType<typeof generateGray>, lookup: Lookup): Color {
  const e = expr.trim();
  if (e.startsWith('#')) return parseHex(e);
  const fn = /^(brand|gray|mix)\((.*)\)$/.exec(e);
  if (fn) {
    const [name, inner] = [fn[1], fn[2]];
    if (name === 'mix') {
      const a = splitArgs(inner);
      if (a.length !== 3 || Number.isNaN(Number(a[2]))) throw new Error(`Invalid mix() expression "${e}" (use mix(a, b, percent))`);
      return mix(evalExpr(a[0], bs, gray, lookup), evalExpr(a[1], bs, gray, lookup), Number(a[2]));
    }
    const n = Number(inner) as Level;
    if (!LEVELS.includes(n)) throw new Error(`Invalid level in "${e}" (expected one of ${LEVELS.join(', ')})`);
    return (name === 'brand' ? bs.scale : gray)[n];
  }
  if ((TOKEN_NAMES as readonly string[]).includes(e)) return lookup(e as TokenName);
  throw new Error(`Cannot parse colour expression "${expr}"`);
}

const AA = 4.5;
const STEP = 0.01;

/** Move fg lightness away from bg until the ratio is met. Returns undefined if impossible. */
function adjustFg(fg: Color, bg: Color, min: number): Color | undefined {
  const lighter = toOklch(fg).L > toOklch(bg).L;
  let c = fg;
  for (let i = 0; i < 100; i++) {
    if (contrast(c, bg) >= min) return c;
    c = shiftL(c, lighter ? STEP : -STEP);
  }
  return contrast(c, bg) >= min ? c : undefined;
}

/** Move bg lightness away from fg (fg is lighter => darken bg). */
function adjustBg(bg: Color, fgs: Color[], mins: number[]): Color | undefined {
  const lighterFg = fgs.reduce((s, f) => s + (toOklch(over(f, bg)).L > toOklch(bg).L ? 1 : -1), 0) > 0;
  let c = bg;
  for (let i = 0; i < 100; i++) {
    if (fgs.every((f, k) => contrast(f, c) >= mins[k])) return c;
    c = shiftL(c, lighterFg ? -STEP : STEP);
  }
  return fgs.every((f, k) => contrast(f, c) >= mins[k]) ? c : undefined;
}

export class BuildError extends Error {}

export function resolveTheme(theme: ThemeDef, mode: Mode, bs: BrandScale): ResolvedTheme {
  const gray = generateGray();
  const own = theme[mode] ?? {};
  const derived: TokenMap = {};
  // A theme that only sets some sidebar tokens gets sensible companions for the rest.
  if (own['side-bg']) {
    derived['rail-bg'] = 'mix(side-bg, #000000, 85)';
    derived['side-border'] = 'mix(side-bg, #000000, 85)';
    derived['side-surface'] = 'mix(side-bg, #000000, 88)';
    derived['side-selected'] = '#FFFFFF26';
  }
  if (own['side-text']) {
    derived['side-strong'] = own['side-text'].startsWith('#') ? own['side-text'].slice(0, 7) : own['side-text'];
    derived['side-mute'] = 'mix(side-text, side-bg, 80)';
  }
  const exprs: Record<TokenName, string> = { ...commonDefaults(mode, bs.anchor), ...derived, ...own } as Record<TokenName, string>;
  const cache = new Map<TokenName, Color>();
  const warnings: string[] = [];
  const where = `theme "${theme.id}" (${mode})`;
  const stack: TokenName[] = [];
  const get: Lookup = (name) => {
    const hit = cache.get(name);
    if (hit) return hit;
    if (stack.includes(name)) throw new BuildError(`${where}: circular reference at token "${name}"`);
    stack.push(name);
    try {
      const v = evalExpr(exprs[name], bs, gray, get);
      cache.set(name, v);
      return v;
    } catch (err) {
      throw new BuildError(`${where}: token "${name}": ${(err as Error).message}`);
    } finally {
      stack.pop();
    }
  };

  // 1. brand vs on-brand: move brand towards a darker level until AA.
  let brand = get('brand');
  const onBrand = get('on-brand');
  if (contrast(onBrand, brand) < AA) {
    const fixed = adjustFg(brand, onBrand, AA);
    if (!fixed) throw new BuildError(`${where}: cannot make "brand" reach ${AA}:1 against "on-brand"`);
    warnings.push(`${where}: darkened "brand" to reach ${AA}:1 with "on-brand"`);
    brand = fixed;
    cache.set('brand', brand);
  }

  // 2. side-bg vs side-text / side-strong (4.5) and side-mute (3).
  const sideFg: TokenName[] = ['side-text', 'side-strong', 'side-mute'];
  const sideMin = [AA, AA, 3];
  const margin = (m: number[]) => m.map((x) => x + 0.1);
  let sideBg = get('side-bg');
  const sideFgs = sideFg.map((n) => get(n));
  if (!sideFgs.every((f, i) => contrast(f, sideBg) >= sideMin[i])) {
    const fixed = adjustBg(sideBg, sideFgs, margin(sideMin));
    if (!fixed) throw new BuildError(`${where}: cannot make sidebar text readable on "side-bg"`);
    warnings.push(`${where}: adjusted "side-bg" so sidebar text reaches AA`);
    sideBg = fixed;
    cache.set('side-bg', sideBg);
  }

  // 3. everything else
  for (const n of TOKEN_NAMES) get(n);

  // 4. foreground adjustments
  const pairs: [TokenName, TokenName, number][] = [
    ['mention-text', 'mention-bg', AA], ['brand-text', 'brand-soft', AA], ['link', 'bg', AA],
    ['badge', 'bg', AA], ['side-accent', 'side-bg', 3],
    // status fills carry text in the "bg" colour (danger buttons, error toasts, the offline banner)
    ['warn', 'bg', AA], ['danger', 'bg', AA],
  ];
  for (const [fg, bg, min] of pairs) {
    const cur = cache.get(fg)!;
    const b = over(cache.get(bg)!, cache.get('bg')!);
    if (contrast(cur, b) < min) {
      const fixed = adjustFg(cur, b, min);
      if (!fixed) throw new BuildError(`${where}: cannot make "${fg}" reach ${min}:1 on "${bg}"`);
      warnings.push(`${where}: adjusted "${fg}" to reach ${min}:1 on "${bg}"`);
      cache.set(fg, fixed);
    }
  }
  // on-badge: pick white or near-black, whichever reads better.
  {
    const badge = cache.get('badge')!;
    const cur = cache.get('on-badge')!;
    if (contrast(cur, badge) < AA) {
      const alt = parseHex('#1A1C20');
      cache.set('on-badge', contrast(alt, badge) > contrast(parseHex('#FFFFFF'), badge) ? alt : parseHex('#FFFFFF'));
    }
  }
  // selected row: strong text must stay readable on it. Fade it towards the sidebar colour if not.
  {
    const strong = cache.get('side-strong')!;
    let sel = cache.get('side-selected')!;
    let tries = 0;
    const eff = () => over(sel, cache.get('side-bg')!);
    while (contrast(strong, eff()) < AA && tries++ < 20) {
      sel = sel.a < 0.999 ? { ...sel, a: sel.a * 0.85 } : mix(sel, cache.get('side-bg')!, 85);
    }
    if (tries) {
      warnings.push(`${where}: faded "side-selected" so "side-strong" stays readable on it`);
      cache.set('side-selected', sel);
    }
  }

  const t = (n: TokenName) => cache.get(n)!;
  const bgOf = (n: TokenName) => over(t(n), t('bg'));
  const rules: [TokenName, TokenName, number, boolean][] = [
    ['text', 'bg', AA, true], ['text', 'surface', AA, true], ['text', 'surface-2', AA, true],
    ['text-mute', 'bg', AA, true], ['text', 'highlight', AA, true], ['text', 'code-bg', AA, true], ['code-text', 'code-bg', AA, true],
    ['on-brand', 'brand', AA, true], ['mention-text', 'mention-bg', AA, true],
    ['brand-text', 'brand-soft', AA, true], ['link', 'bg', AA, true], ['on-badge', 'badge', AA, true],
    ['badge', 'bg', AA, true], ['warn', 'bg', AA, true], ['danger', 'bg', AA, true],
    ['side-text', 'side-bg', AA, true], ['side-strong', 'side-bg', AA, true], ['side-mute', 'side-bg', 3, true],
    ['side-strong', 'side-selected', AA, true], ['side-accent', 'side-bg', 3, true],
  ];
  const checks: Check[] = [];
  for (const [fg, bg, min] of rules) {
    const bgc = bg === 'side-selected' ? over(t(bg), t('side-bg')) : bgOf(bg);
    const ratio = contrast(t(fg), bgc);
    checks.push({ fg, bg, min, ratio, ok: ratio >= min });
  }
  const hard = checks.filter((c) => !c.ok);
  if (hard.length) {
    const c = hard[0];
    throw new BuildError(`${where}: "${c.fg}" on "${c.bg}" has contrast ${c.ratio.toFixed(2)}:1, needs ${c.min}:1`);
  }
  return { tokens: Object.fromEntries(TOKEN_NAMES.map((n) => [n, t(n)])) as Record<TokenName, Color>, checks, warnings };
}

export const hex = toHex;
export { fromOklch };
