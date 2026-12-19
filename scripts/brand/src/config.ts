import { parse as parseYaml } from 'yaml';
import { DENSITY, TOKEN_NAMES, type ThemeDef } from './tokens.js';
import Ajv from 'ajv';

export class BrandConfigError extends Error {
  constructor(public readonly problems: string[]) {
    super(`Invalid brand configuration:\n${problems.map((p) => `  - ${p}`).join('\n')}`);
  }
}

export interface BrandConfig {
  name: string;
  seed: string;
  logo: string;
  email_from_name: string;
  desktop: { app_id: string; server_url?: string; update_url?: string; protocol?: string; windows_publisher?: string[] };
  mobile: { package_id: string };
  themes: { default: string; enabled: string[] };
}

const TOP_KEYS = ['name', 'seed', 'logo', 'email_from_name', 'desktop', 'mobile', 'themes'];
const REVERSE_DNS = /^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_-]*)+$/;

function isObj(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null && !Array.isArray(v);
}

export function parseBrandYaml(text: string, file = 'brand.yaml'): BrandConfig {
  let raw: unknown;
  try {
    raw = parseYaml(text);
  } catch (err) {
    throw new BrandConfigError([`${file}: YAML syntax error: ${(err as Error).message.split('\n')[0]}`]);
  }
  const p: string[] = [];
  if (!isObj(raw)) throw new BrandConfigError([`${file}: top level must be a mapping`]);
  for (const k of Object.keys(raw)) {
    if (k === 'domain') p.push(`${file}: "domain" is not used: the server's domain is APP_DOMAIN in .env; remove it here`);
    else if (!TOP_KEYS.includes(k)) p.push(`${file}: unknown key "${k}"`);
  }
  const str = (path: string, v: unknown, required = true): string | undefined => {
    if (v === undefined || v === null) {
      if (required) p.push(`${file}: "${path}" is required`);
      return undefined;
    }
    if (typeof v !== 'string' || !v.trim()) { p.push(`${file}: "${path}" must be a non-empty string`); return undefined; }
    return v.trim();
  };
  const name = str('name', raw.name);
  if (name && name.length > 40) p.push(`${file}: "name" must be at most 40 characters`);
  const seed = str('seed', raw.seed);
  if (seed && !/^#[0-9a-fA-F]{6}$/.test(seed)) p.push(`${file}: "seed" must be a #RRGGBB colour, got "${seed}"`);
  const logo = str('logo', raw.logo);
  const email = str('email_from_name', raw.email_from_name);
  let desktop: BrandConfig['desktop'] | undefined;
  if (!isObj(raw.desktop)) p.push(`${file}: "desktop" must be a mapping with "app_id"`);
  else {
    const app_id = str('desktop.app_id', raw.desktop.app_id);
    if (app_id && !REVERSE_DNS.test(app_id)) p.push(`${file}: "desktop.app_id" must look like com.example.app, got "${app_id}"`);
    const server_url = str('desktop.server_url', raw.desktop.server_url, false);
    if (server_url && !/^https?:\/\/[^\s/]+/.test(server_url)) p.push(`${file}: "desktop.server_url" must be an http(s) URL`);
    const update_url = str('desktop.update_url', raw.desktop.update_url, false);
    if (update_url && !/^https:\/\/[^\s/]+/.test(update_url)) p.push(`${file}: "desktop.update_url" must be an https URL`);
    const protocol = str('desktop.protocol', raw.desktop.protocol, false);
    if (protocol && (!/^[a-z][a-z0-9+.-]*$/.test(protocol) || ['http', 'https', 'file', 'mailto', 'javascript', 'data'].includes(protocol))) {
      p.push(`${file}: "desktop.protocol" must be a lowercase URL scheme of your own, such as "acmechat", got "${protocol}"`);
    }
    // The publisher name(s) of the Windows code-signing certificate, exactly as on the certificate:
    // updates whose installer is not signed by one of them are refused (electron-updater).
    let windows_publisher: string[] | undefined;
    const wp = raw.desktop.windows_publisher;
    if (wp !== undefined && wp !== null) {
      const list = Array.isArray(wp) ? wp : [wp];
      if (list.length === 0 || list.some((x) => typeof x !== 'string' || !x.trim() || x.length > 200 || /[\r\n]/.test(x))) {
        p.push(`${file}: "desktop.windows_publisher" must be the publisher name on your Windows code-signing certificate (or a list of names)`);
      } else windows_publisher = list.map((x: string) => x.trim());
    }
    if (app_id) desktop = { app_id, ...(server_url ? { server_url } : {}), ...(update_url ? { update_url } : {}), ...(protocol ? { protocol } : {}), ...(windows_publisher ? { windows_publisher } : {}) };
  }
  let mobile: BrandConfig['mobile'] | undefined;
  if (!isObj(raw.mobile)) p.push(`${file}: "mobile" must be a mapping with "package_id"`);
  else {
    const package_id = str('mobile.package_id', raw.mobile.package_id);
    if (package_id && !REVERSE_DNS.test(package_id)) p.push(`${file}: "mobile.package_id" must look like com.example.app, got "${package_id}"`);
    if (package_id) mobile = { package_id };
  }
  let themes: BrandConfig['themes'] | undefined;
  if (!isObj(raw.themes)) p.push(`${file}: "themes" must be a mapping with "default" and "enabled"`);
  else {
    const def = str('themes.default', raw.themes.default);
    const en = raw.themes.enabled;
    if (!Array.isArray(en) || en.length === 0 || en.some((x) => typeof x !== 'string')) p.push(`${file}: "themes.enabled" must be a non-empty list of theme ids`);
    else if (def) {
      if (!en.includes(def)) p.push(`${file}: "themes.default" ("${def}") must be listed in "themes.enabled"`);
      else themes = { default: def, enabled: en as string[] };
    }
  }
  if (p.length) throw new BrandConfigError(p);
  return { name: name!, seed: seed!.toUpperCase(), logo: logo!, email_from_name: email!, desktop: desktop!, mobile: mobile!, themes: themes! };
}

// ---- theme files (JSON Schema, DESIGN_SYSTEM section 3.3) ----------------

const tokenProps = Object.fromEntries(TOKEN_NAMES.map((n) => [n, { type: 'string', minLength: 1 }]));
// density overrides end up in CSS: only the known tokens, only pixel sizes
const densityProps = {
  type: 'object',
  propertyNames: { enum: Object.keys(DENSITY.comfortable) },
  additionalProperties: { type: 'string', pattern: '^[0-9]{1,3}(\\.[0-9]{1,2})?px$' },
};
export const themeSchema = {
  $id: 'theme.schema.json',
  type: 'object',
  required: ['id', 'name'],
  additionalProperties: false,
  properties: {
    $schema: { type: 'string' },
    id: { type: 'string', pattern: '^[a-z][a-z0-9-]{1,29}$' },
    name: { type: 'object', required: ['en'], additionalProperties: { type: 'string', minLength: 1 } },
    radius: { type: 'object', required: ['sm', 'lg'], additionalProperties: false, properties: { sm: { type: 'integer', minimum: 0, maximum: 24 }, lg: { type: 'integer', minimum: 0, maximum: 32 } } },
    avatar: { enum: ['rounded', 'circle'] },
    defaults: { type: 'object', additionalProperties: false, properties: { density: { enum: ['comfortable', 'compact'] }, mode: { enum: ['light', 'dark'] } } },
    light: { type: 'object', additionalProperties: false, properties: tokenProps },
    dark: { type: 'object', additionalProperties: false, properties: tokenProps },
    density: {
      type: 'object', additionalProperties: false,
      properties: {
        comfortable: densityProps,
        compact: densityProps,
      },
    },
  },
} as const;

const ajv = new Ajv({ allErrors: true, strict: false });
const validateTheme = ajv.compile(themeSchema);

export function parseThemeJson(text: string, file: string): ThemeDef {
  let raw: unknown;
  try {
    raw = JSON.parse(text);
  } catch (err) {
    throw new BrandConfigError([`${file}: invalid JSON: ${(err as Error).message}`]);
  }
  if (!validateTheme(raw)) {
    throw new BrandConfigError((validateTheme.errors ?? []).map((e) => {
      const p = e.params as Record<string, unknown> | undefined;
      const extra = p?.additionalProperty ?? p?.propertyName;
      return `${file}: ${e.instancePath || '/'} ${e.message}${extra !== undefined ? ` ("${String(extra)}")` : ''}`;
    }));
  }
  // DESIGN_SYSTEM section 4: text is never smaller than 12px, in any density
  const dens = (raw as { density?: Record<string, Record<string, string>> }).density ?? {};
  const small = Object.entries(dens).flatMap(([d, o]) => Object.entries(o).filter(([k, v]) => k.startsWith('fs-') && parseFloat(v) < 12).map(([k, v]) => `${file}: /density/${d}/${k} is ${v}; text must be at least 12px`));
  if (small.length) throw new BrandConfigError(small);
  const t = raw as Partial<ThemeDef> & { id: string; name: Record<string, string> };
  return {
    id: t.id,
    name: t.name,
    radius: t.radius ?? { sm: 6, lg: 8 },
    avatar: t.avatar ?? 'rounded',
    defaults: { density: t.defaults?.density ?? 'comfortable', mode: t.defaults?.mode ?? 'light' },
    light: t.light,
    dark: t.dark,
    density: t.density,
  };
}
