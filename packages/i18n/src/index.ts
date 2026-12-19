import en from '../locales/en.json';
import zhHans from '../locales/zh-Hans.json';

export { format, argNames, type Params } from './icu';

export type Messages = Record<string, string>;

/**
 * Language registry. To add a language: drop `locales/<id>.json` next to the others,
 * import it above and add one line here.
 */
export const LOCALES = [
  { id: 'en', label: 'English', messages: en as Messages },
  { id: 'zh-Hans', label: '简体中文', messages: zhHans as Messages },
] as const;

export type LocaleId = (typeof LOCALES)[number]['id'];
export const DEFAULT_LOCALE: LocaleId = 'en';
