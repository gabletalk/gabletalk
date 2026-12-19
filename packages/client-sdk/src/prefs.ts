import type { Prefs } from './types.js';

// The server keeps appearance and sidebar preferences as flat fields of /me/prefs
// (theme, mode, density, sidebar, notification_preview). Clients work with a `ui`
// object; these helpers translate in both directions. Keys the server does not store
// (e.g. send_on_enter) stay on this device.

const SERVER_UI_KEYS = ['theme', 'mode', 'density', 'sidebar'] as const;
const LOCAL_KEY = 'prefs.ui.local';

function readLocal(): Record<string, unknown> {
  try { return JSON.parse(globalThis.localStorage?.getItem(LOCAL_KEY) ?? '{}') as Record<string, unknown>; } catch { return {}; }
}
function writeLocal(v: Record<string, unknown>) {
  try { globalThis.localStorage?.setItem(LOCAL_KEY, JSON.stringify(v)); } catch { /* storage unavailable */ }
}

/** Server shape → client shape (adds `ui`). */
export function fromServerPrefs(raw: Record<string, unknown>): Prefs {
  const ui: Record<string, unknown> = { ...readLocal() };
  for (const k of SERVER_UI_KEYS) if (raw[k] !== undefined && raw[k] !== null) ui[k] = raw[k];
  return { ...(raw as object), ui } as Prefs;
}

/** Client patch → server patch: `ui` is flattened; device-only keys are saved locally. */
export function toServerPatch(patch: Record<string, unknown>): Record<string, unknown> {
  const { ui, ...rest } = patch;
  if (!ui || typeof ui !== 'object') return rest;
  const local = readLocal();
  for (const [k, v] of Object.entries(ui as Record<string, unknown>)) {
    if ((SERVER_UI_KEYS as readonly string[]).includes(k)) rest[k] = v;
    else local[k] = v;
  }
  writeLocal(local);
  return rest;
}
