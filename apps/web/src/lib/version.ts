import { useSyncExternalStore } from 'react';

// "Hot update" for the web app (and the desktop app, which loads it from the server): the page
// remembers the server version it first connected to; when a reconnect reports another version,
// the server was upgraded while this page was open, so we offer a refresh to load the new code.

let first: string | null = null;
let changed = false;
const listeners = new Set<() => void>();

export function trackServerVersion(version: string): void {
  if (!version) return;
  if (first === null) { first = version; return; }
  if (version !== first && !changed) {
    changed = true;
    listeners.forEach((f) => f());
  }
}

export function useUpdateAvailable(): boolean {
  return useSyncExternalStore((f) => { listeners.add(f); return () => listeners.delete(f); }, () => changed, () => false);
}

/** Tests only. */
export function resetServerVersion(): void { first = null; changed = false; }
