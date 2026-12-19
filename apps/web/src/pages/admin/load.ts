import type { ComponentType } from 'react';

// The admin console is a separate chunk. Admins fetch it in the background so that
// opening it renders at once instead of flashing a placeholder while it downloads.

let loaded: ComponentType | null = null;
let pending: Promise<{ default: ComponentType }> | null = null;

export function loadAdmin(): Promise<{ default: ComponentType }> {
  pending ??= import('./AdminApp').then((m) => { loaded = m.default; return m; }, (e) => { pending = null; throw e; });
  return pending;
}

/** The admin component once its chunk has arrived, else null (render it lazily then). */
export const loadedAdmin = () => loaded;

/** Fetch the chunk when the browser is idle. */
export function preloadAdminWhenIdle() {
  const go = () => { void loadAdmin().catch(() => { /* retried on open */ }); };
  const w = window as Window & { requestIdleCallback?: (f: () => void, o?: { timeout: number }) => number };
  if (w.requestIdleCallback) w.requestIdleCallback(go, { timeout: 3000 }); else setTimeout(go, 1500);
}
