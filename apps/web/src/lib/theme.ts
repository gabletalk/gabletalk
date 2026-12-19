import type { UiPrefs, Workspace } from '@app/client-sdk';
import { brand } from '../brand.generated';

export type Mode = 'light' | 'dark';
export type Density = 'comfortable' | 'compact';
export interface Appearance { theme: string; mode: Mode; density: Density }

const themeIds = (): string[] => brand.themes.map((t) => t.id);
const prefersDark = () => typeof matchMedia === 'function' && matchMedia('(prefers-color-scheme: dark)').matches;

/** Priority: user choice > workspace default > build-time brand default. A theme the buyer disabled falls back. */
export function resolveAppearance(ui: UiPrefs | undefined, ws: Pick<Workspace, 'default_theme' | 'default_density'> | undefined): Appearance {
  const ids = themeIds();
  const theme = [ui?.theme, ws?.default_theme, brand.defaultTheme].find((x): x is string => !!x && ids.includes(x)) ?? brand.defaultTheme;
  const def = brand.themes.find((x) => x.id === theme)!.defaults;
  const m = ui?.mode;
  // No explicit choice: a dark OS wins, otherwise the theme's own default.
  const mode: Mode = m === 'light' || m === 'dark' ? m : m === 'system' ? (prefersDark() ? 'dark' : 'light') : prefersDark() ? 'dark' : def.mode;
  const density: Density = ui?.density ?? ws?.default_density ?? def.density;
  return { theme, mode, density };
}

export function applyAppearance(a: Appearance, root: HTMLElement = document.documentElement) {
  root.dataset.themeId = a.theme;
  root.dataset.mode = a.mode;
  root.dataset.density = a.density;
  try { localStorage.setItem('appearance', JSON.stringify(a)); } catch { /* ignore */ }
}

/** Apply the last used appearance before the first paint so there is no flash. */
export function applyCachedAppearance() {
  try {
    const a = JSON.parse(localStorage.getItem('appearance') ?? 'null') as Appearance | null;
    if (a && themeIds().includes(a.theme)) return applyAppearance(a);
  } catch { /* ignore */ }
  applyAppearance(resolveAppearance(undefined, undefined));
}
