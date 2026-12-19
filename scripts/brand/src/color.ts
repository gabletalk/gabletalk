// Minimal colour maths: sRGB <-> OKLab/OKLCH, WCAG contrast. No third-party colour library.

export interface Color {
  /** sRGB, gamma-encoded, 0..1 */
  r: number;
  g: number;
  b: number;
  /** alpha 0..1 */
  a: number;
}

const clamp01 = (n: number) => Math.min(1, Math.max(0, n));

export function parseHex(input: string): Color {
  const m = /^#([0-9a-f]{3,4}|[0-9a-f]{6}|[0-9a-f]{8})$/i.exec(input.trim());
  if (!m) throw new Error(`Invalid colour "${input}" (expected #RGB, #RRGGBB or #RRGGBBAA)`);
  let h = m[1];
  if (h.length <= 4) h = [...h].map((c) => c + c).join('');
  const n = (i: number) => parseInt(h.slice(i, i + 2), 16) / 255;
  return { r: n(0), g: n(2), b: n(4), a: h.length === 8 ? n(6) : 1 };
}

export function toHex(c: Color): string {
  const h = (v: number) => Math.round(clamp01(v) * 255).toString(16).padStart(2, '0');
  const base = `#${h(c.r)}${h(c.g)}${h(c.b)}`.toUpperCase();
  return c.a < 0.999 ? base + h(c.a).toUpperCase() : base;
}

const toLinear = (v: number) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4);
const fromLinear = (v: number) => (v <= 0.0031308 ? v * 12.92 : 1.055 * v ** (1 / 2.4) - 0.055);

export interface Lab {
  L: number;
  a: number;
  b: number;
}

export function toOklab(c: Color): Lab {
  const r = toLinear(c.r), g = toLinear(c.g), b = toLinear(c.b);
  const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b);
  const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b);
  const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
  return {
    L: 0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s,
    a: 1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s,
    b: 0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s,
  };
}

/** Returns linear-light channels (may be out of gamut). */
function oklabToLinear(lab: Lab): [number, number, number] {
  const l_ = lab.L + 0.3963377774 * lab.a + 0.2158037573 * lab.b;
  const m_ = lab.L - 0.1055613458 * lab.a - 0.0638541728 * lab.b;
  const s_ = lab.L - 0.0894841775 * lab.a - 1.291485548 * lab.b;
  const l = l_ ** 3, m = m_ ** 3, s = s_ ** 3;
  return [
    4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
    -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
    -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s,
  ];
}

export function fromOklab(lab: Lab, alpha = 1): Color {
  const [r, g, b] = oklabToLinear(lab);
  return { r: fromLinear(clamp01(r)), g: fromLinear(clamp01(g)), b: fromLinear(clamp01(b)), a: alpha };
}

export interface Lch {
  L: number;
  C: number;
  h: number;
}

export function toOklch(c: Color): Lch {
  const { L, a, b } = toOklab(c);
  return { L, C: Math.hypot(a, b), h: ((Math.atan2(b, a) * 180) / Math.PI + 360) % 360 };
}

function inGamut(lab: Lab): boolean {
  const eps = 0.0005;
  return oklabToLinear(lab).every((v) => v >= -eps && v <= 1 + eps);
}

/** OKLCH -> sRGB; chroma is reduced until the colour is inside the sRGB gamut. */
export function fromOklch(lch: Lch, alpha = 1): Color {
  const rad = (lch.h * Math.PI) / 180;
  let C = lch.C;
  const mk = (c: number): Lab => ({ L: lch.L, a: c * Math.cos(rad), b: c * Math.sin(rad) });
  if (!inGamut(mk(C))) {
    let lo = 0, hi = C;
    for (let i = 0; i < 24; i++) {
      const mid = (lo + hi) / 2;
      if (inGamut(mk(mid))) lo = mid;
      else hi = mid;
    }
    C = lo;
  }
  return fromOklab(mk(C), alpha);
}

/** Weight `pct` (0..100) of colour a, the rest of b, mixed in OKLab. */
export function mix(a: Color, b: Color, pct: number): Color {
  const t = clamp01(pct / 100);
  const la = toOklab(a), lb = toOklab(b);
  return fromOklab(
    { L: la.L * t + lb.L * (1 - t), a: la.a * t + lb.a * (1 - t), b: la.b * t + lb.b * (1 - t) },
    a.a * t + b.a * (1 - t),
  );
}

/** Composite fg (with alpha) over an opaque bg, in gamma space like browsers do. */
export function over(fg: Color, bg: Color): Color {
  if (fg.a >= 0.999) return { ...fg, a: 1 };
  const k = fg.a;
  return { r: fg.r * k + bg.r * (1 - k), g: fg.g * k + bg.g * (1 - k), b: fg.b * k + bg.b * (1 - k), a: 1 };
}

export function luminance(c: Color): number {
  return 0.2126 * toLinear(c.r) + 0.7152 * toLinear(c.g) + 0.0722 * toLinear(c.b);
}

/** WCAG 2.x contrast ratio. `fg` may be translucent; it is composited over `bg`. */
export function contrast(fg: Color, bg: Color): number {
  const f = over(fg, bg);
  const l1 = luminance(f), l2 = luminance(bg);
  const [hi, lo] = l1 >= l2 ? [l1, l2] : [l2, l1];
  return (hi + 0.05) / (lo + 0.05);
}

/** Shift OKLCH lightness of `c` by `dL`. */
export function shiftL(c: Color, dL: number): Color {
  const k = toOklch(c);
  return fromOklch({ ...k, L: Math.min(1, Math.max(0, k.L + dL)) }, c.a);
}
