import { type Color, fromOklch, toOklch, parseHex } from './color.js';

export const LEVELS = [50, 100, 200, 300, 400, 500, 600, 700, 800, 900, 950] as const;
export type Level = (typeof LEVELS)[number];
export type Scale = Record<Level, Color>;

// Target OKLCH lightness per level and the share of the seed chroma kept at that level.
const LADDER_L = [0.975, 0.94, 0.89, 0.82, 0.73, 0.64, 0.55, 0.46, 0.38, 0.3, 0.22];
const LADDER_C = [0.1, 0.22, 0.42, 0.65, 0.88, 1, 1, 0.94, 0.82, 0.68, 0.52];

export interface BrandScale {
  scale: Scale;
  /** Level whose lightness is closest to the seed, limited to 500..700. */
  anchor: Level;
}

/** 11-step OKLCH scale generated from one seed colour. Hue is kept; chroma follows a fixed curve. */
export function generateScale(seedHex: string): BrandScale {
  const seed = toOklch(parseHex(seedHex));
  // Near-neutral seeds keep their (small) chroma; saturated seeds are capped to stay in a pleasant range.
  const baseC = Math.min(Math.max(seed.C, 0), 0.2);
  const scale = {} as Scale;
  LEVELS.forEach((lv, i) => {
    scale[lv] = fromOklch({ L: LADDER_L[i], C: baseC * LADDER_C[i], h: seed.h });
  });
  let best = 6;
  LADDER_L.forEach((l, i) => {
    if (Math.abs(l - seed.L) < Math.abs(LADDER_L[best] - seed.L)) best = i;
  });
  const anchorIdx = Math.min(8, Math.max(5, best)); // 500..700 -> indexes 5..7 ; allow 800 as darker fallback
  const anchor = LEVELS[Math.min(7, anchorIdx)];
  // If the seed is close to a ladder step, use the exact seed there so the buyer's colour appears as-is.
  if (Math.abs(LADDER_L[LEVELS.indexOf(anchor)] - seed.L) < 0.07) scale[anchor] = parseHex(seedHex);
  return { scale, anchor };
}

/** Neutral scale with a slight cool tint, matching the content-area greys. */
export function generateGray(): Scale {
  const scale = {} as Scale;
  LEVELS.forEach((lv, i) => {
    scale[lv] = fromOklch({ L: LADDER_L[i], C: 0.012 * (i < 10 ? 1 : 0.7), h: 260 });
  });
  return scale;
}
