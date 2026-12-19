import type { Api, User } from '@app/client-sdk';
import { useSyncExternalStore } from 'react';

/** Cache of user profiles, filled in batches from GET /users?ids=. */
export class UserDirectory {
  private users = new Map<string, User>();
  private inflight = new Set<string>();
  private queue = new Set<string>();
  private scheduled = false;
  private listeners = new Set<() => void>();
  private version = 0;
  constructor(private api: Pick<Api, 'users'>) {}

  subscribe = (fn: () => void) => { this.listeners.add(fn); return () => this.listeners.delete(fn); };
  getVersion = () => this.version;
  private bump() { this.version++; this.listeners.forEach((l) => l()); }

  get(id: string | null | undefined): User | undefined {
    if (!id) return undefined;
    const u = this.users.get(id);
    if (!u) this.ensure([id]);
    return u;
  }
  put(...us: User[]) { us.forEach((u) => this.users.set(u.id, u)); if (us.length) this.bump(); }
  ensure(ids: string[]) {
    for (const id of ids) if (!this.users.has(id) && !this.inflight.has(id)) this.queue.add(id);
    if (this.queue.size && !this.scheduled) {
      this.scheduled = true;
      queueMicrotask(() => void this.flush());
    }
  }
  private async flush() {
    this.scheduled = false;
    const ids = [...this.queue].slice(0, 100);
    ids.forEach((i) => { this.queue.delete(i); this.inflight.add(i); });
    if (!ids.length) return;
    try {
      const r = await this.api.users.list({ ids, include_deactivated: true });
      this.put(...r.items);
    } catch { /* leave unresolved; the UI shows a placeholder */ }
    ids.forEach((i) => this.inflight.delete(i));
    if (this.queue.size) this.ensure([]);
  }
}

export function useUserVersion(dir: UserDirectory) {
  return useSyncExternalStore(dir.subscribe, dir.getVersion, dir.getVersion);
}
