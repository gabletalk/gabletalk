import type { OutboxStorage } from './client.js';
import type { PendingMessage } from './store.js';

/**
 * Outbox kept in localStorage under one key per user, so unsent messages survive a page reload.
 * Call `clear()` on sign-out so the next person on a shared computer does not inherit them.
 */
export function localStorageOutbox(userId: string, storage: Pick<Storage, 'getItem' | 'setItem' | 'removeItem'> | undefined = globalThis.localStorage): OutboxStorage & { clear(): void } {
  const key = `outbox:${userId}`;
  return {
    load() {
      try {
        const v: unknown = JSON.parse(storage?.getItem(key) ?? '[]');
        return Array.isArray(v) ? (v as PendingMessage[]) : [];
      } catch { return []; }
    },
    save(items) {
      try { items.length ? storage?.setItem(key, JSON.stringify(items)) : storage?.removeItem(key); } catch { /* full or disabled */ }
    },
    clear() { try { storage?.removeItem(key); } catch { /* ignore */ } },
  };
}
