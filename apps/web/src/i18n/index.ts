import { useSyncExternalStore } from 'react';
import { brand } from '../brand.generated';

import { LOCALES as PACKS, format, type LocaleId } from '@app/i18n';

export type Locale = LocaleId;
export const LOCALES: Array<{ id: Locale; label: string }> = PACKS.map((l) => ({ id: l.id, label: l.label }));
type Dict = Record<string, string>;
export const dictionaries = Object.fromEntries(PACKS.map((l) => [l.id, l.messages])) as Record<Locale, Dict>;

/**
 * Adds an optional module's strings: modules carry their own packs and call this
 * when they are loaded, before anything renders. Core keys are never replaced.
 */
export function addMessages(packs: Partial<Record<Locale, Dict>>) {
  for (const [id, msgs] of Object.entries(packs) as Array<[Locale, Dict]>) {
    if (dictionaries[id]) dictionaries[id] = { ...msgs, ...dictionaries[id] };
  }
}

const KEY = 'locale';
function detect(): Locale {
  try {
    const saved = localStorage.getItem(KEY);
    if (saved && PACKS.some((l) => l.id === saved)) return saved as Locale;
  } catch { /* ignore */ }
  return browserLocale();
}

/** The best pack for the browser/OS language, ignoring any saved choice. */
export function browserLocale(): Locale {
  const nav = typeof navigator !== 'undefined' ? navigator.language : 'en';
  const lang = nav.toLowerCase();
  const hit = PACKS.find((l) => l.id.toLowerCase() === lang) ?? PACKS.find((l) => l.id.toLowerCase().split('-')[0] === lang.split('-')[0]);
  return hit ? hit.id : 'en';
}

/** Resolve an account's stored locale: "" (or an unknown id) follows the browser. */
export function resolveLocale(stored: string | null | undefined): Locale {
  return PACKS.some((l) => l.id === stored) ? (stored as Locale) : browserLocale();
}

let current: Locale = detect();
const listeners = new Set<() => void>();

export function getLocale(): Locale { return current; }
export function setLocale(l: Locale) {
  if (l === current) return;
  current = l;
  try { localStorage.setItem(KEY, l); } catch { /* ignore */ }
  if (typeof document !== 'undefined') document.documentElement.lang = l;
  listeners.forEach((f) => f());
}

export type TFn = (key: string, params?: Record<string, string | number>) => string;

/** Translate. ICU `{name}` / plural messages from @app/i18n; `{brand}` is always available. */
export function translate(locale: Locale, key: string, params: Record<string, string | number> = {}): string {
  const msg = dictionaries[locale][key] ?? dictionaries.en[key] ?? key;
  return format(msg, { brand: brand.name, ...params }, locale);
}

const tCache = new Map<Locale, TFn>();
export function tFor(locale: Locale): TFn {
  let f = tCache.get(locale);
  if (!f) tCache.set(locale, (f = (key, params) => translate(locale, key, params)));
  return f;
}

export const t: TFn = (key, params) => translate(current, key, params);

const subscribe = (fn: () => void) => { listeners.add(fn); return () => listeners.delete(fn); };
export function useT(): TFn {
  const l = useSyncExternalStore(subscribe, getLocale, getLocale);
  return tFor(l);
}
export function useLocale(): Locale { return useSyncExternalStore(subscribe, getLocale, getLocale); }

/** Localised error text from an API error code; falls back to a generic message. */
export function errorText(tt: TFn, e: unknown): string {
  const code = (e as { code?: string })?.code;
  if (code && `err.${code}` in dictionaries.en) return tt(`err.${code}`);
  if ((e as Error)?.name === 'NetworkError') return tt('err.NETWORK');
  return tt('err.generic');
}
