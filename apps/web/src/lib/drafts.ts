import { type Api, type Draft, type RealtimeClient, isApiError } from '@app/client-sdk';

/**
 * Composer drafts (PRD 3.3; synced across devices since M14-07).
 *
 * This device keeps every draft in localStorage (`draft:<key>`, key = `conv:<id>` or `thread:<rootId>`;
 * `edit:<id>` drafts are local only). A change made here is marked dirty (`draftDirty:<key>`) and pushed
 * to the server a moment later; the server's copy wins only over drafts that are not dirty. After every
 * (re)connect the client hands over the server's list and the two are reconciled: dirty drafts are pushed,
 * others take the server's text, and a clean local draft the server no longer has (sent or cleared on
 * another device) is removed. Clocks are never compared, so device clocks may be wrong.
 */

const TEXT = 'draft:';
const DIRTY = 'draftDirty:';
const OWNER = 'drafts.owner';
const PUSH_DELAY_MS = 1000;

type Storage = Pick<globalThis.Storage, 'getItem' | 'setItem' | 'removeItem' | 'key' | 'length'>;
type DraftApi = Pick<Api['me'], 'putDraft' | 'deleteDraft'>;

/** The local key of a server draft. */
export const draftKey = (d: Pick<Draft, 'conversation_id' | 'root_message_id'>) => (d.root_message_id ? `thread:${d.root_message_id}` : `conv:${d.conversation_id}`);
/** The server stream id of a synced key; null for local-only keys. */
const streamOf = (key: string) => /^(?:conv|thread):(.+)$/.exec(key)?.[1] ?? null;

export class DraftStore {
  private api: DraftApi | null = null;
  private timers = new Map<string, ReturnType<typeof setTimeout>>();
  private chains = new Map<string, Promise<void>>();
  private remote = new Set<(key: string, md: string) => void>();
  private listeners = new Set<() => void>();
  private version = 0;
  constructor(private storage: () => Storage | null = () => (typeof localStorage === 'undefined' ? null : localStorage)) {}

  // ---- local copy ---------------------------------------------------------

  read(key: string): string {
    try { return this.storage()?.getItem(TEXT + key) ?? ''; } catch { return ''; }
  }
  has(key: string) { return this.read(key) !== ''; }
  private setLocal(key: string, md: string) {
    try { const s = this.storage(); if (md) s?.setItem(TEXT + key, md); else s?.removeItem(TEXT + key); } catch { /* storage full or disabled */ }
    this.bump();
  }
  private isDirty(key: string) { try { return this.storage()?.getItem(DIRTY + key) === '1'; } catch { return false; } }
  private setDirty(key: string, on: boolean) {
    try { const s = this.storage(); if (on) s?.setItem(DIRTY + key, '1'); else s?.removeItem(DIRTY + key); } catch { /* ignore */ }
  }
  /** Synced keys that have text or an unsent change on this device. */
  private localKeys(): string[] {
    const s = this.storage();
    const out = new Set<string>();
    if (!s) return [];
    for (let i = 0; i < s.length; i++) {
      const k = s.key(i) ?? '';
      const key = k.startsWith(TEXT) ? k.slice(TEXT.length) : k.startsWith(DIRTY) ? k.slice(DIRTY.length) : null;
      if (key && streamOf(key)) out.add(key);
    }
    return [...out];
  }

  /** The composer saves here (already debounced). `now` pushes at once, e.g. clearing after a send. */
  write(key: string, md: string, now = false) {
    this.setLocal(key, md);
    if (!streamOf(key)) return;
    this.setDirty(key, true);
    this.schedule(key, now ? 0 : PUSH_DELAY_MS);
  }

  // ---- change listeners ---------------------------------------------------

  /** Called when another device changed a draft and this device took it over. */
  onRemote(fn: (key: string, md: string) => void) { this.remote.add(fn); return () => { this.remote.delete(fn); }; }
  /** For lists that mark conversations with a draft. */
  subscribe = (fn: () => void) => { this.listeners.add(fn); return () => { this.listeners.delete(fn); }; };
  getVersion = () => this.version;
  private bump() { this.version++; this.listeners.forEach((l) => l()); }

  // ---- server ---------------------------------------------------------------

  /** Starts syncing for a signed-in user. Returns the function that stops it. */
  attach(api: DraftApi, client: Pick<RealtimeClient, 'events'>, userId: string): () => void {
    let owner: string | null = null;
    try { owner = this.storage()?.getItem(OWNER) ?? null; } catch { /* ignore */ }
    if (owner !== userId) {
      // Drafts on this device from before syncing existed belong to whoever uses it now: send them up.
      // Someone else's (another account signed in here before) are not ours to send: drop them.
      for (const key of this.localKeys()) {
        if (owner === null && this.has(key)) this.setDirty(key, true);
        else { this.setLocal(key, ''); this.setDirty(key, false); }
      }
      try { this.storage()?.setItem(OWNER, userId); } catch { /* ignore */ }
    }
    this.api = api;
    const off = [
      client.events.on('drafts', (list) => this.reconcile(list)),
      client.events.on('draft', (d) => this.applyRemote(d)),
    ];
    return () => { off.forEach((f) => f()); this.api = null; this.timers.forEach(clearTimeout); this.timers.clear(); };
  }

  /** Signing out on purpose: drafts must not stay on a shared computer. */
  clearAll() {
    for (const key of this.localKeys()) { this.setLocal(key, ''); this.setDirty(key, false); }
    try { this.storage()?.removeItem(OWNER); } catch { /* ignore */ }
  }

  private schedule(key: string, delay: number) {
    clearTimeout(this.timers.get(key));
    if (!this.api) return; // pushed by the next reconcile
    this.timers.set(key, setTimeout(() => { this.timers.delete(key); this.push(key); }, delay));
  }

  /** One request per key at a time, always with the latest text. */
  private push(key: string) {
    const prev = this.chains.get(key) ?? Promise.resolve();
    const next = prev.then(async () => {
      const api = this.api;
      const stream = streamOf(key);
      if (!api || !stream || !this.isDirty(key)) return;
      const md = this.read(key);
      try {
        if (md) await api.putDraft(stream, md);
        else await api.deleteDraft(stream);
        if (this.read(key) === md) this.setDirty(key, false);
      } catch (e) {
        // the server will never take this one (no access any more, too long, too many): keep it here only
        if (isApiError(e) && [404, 409, 413].includes(e.status)) this.setDirty(key, false);
        // otherwise it stays dirty and goes up after the next reconnect
      }
    });
    this.chains.set(key, next);
    void next.finally(() => { if (this.chains.get(key) === next) this.chains.delete(key); });
  }

  private busy(key: string) { return this.isDirty(key) || this.timers.has(key); }

  private take(key: string, md: string) {
    if (this.read(key) === md) return;
    this.setLocal(key, md);
    this.remote.forEach((f) => f(key, md));
  }

  /** draft.updated from any of my devices; my own echo is a no-op. */
  applyRemote(d: Draft) {
    const key = draftKey(d);
    if (!this.busy(key)) this.take(key, d.body);
  }

  /** The server's full list after a (re)connect. */
  reconcile(list: Draft[]) {
    const server = new Map(list.map((d) => [draftKey(d), d.body]));
    for (const [key, body] of server) {
      if (this.busy(key)) this.schedule(key, 0);
      else this.take(key, body);
    }
    for (const key of this.localKeys()) {
      if (server.has(key)) continue;
      if (this.busy(key)) this.schedule(key, 0);
      else this.take(key, ''); // sent or cleared on another device
    }
  }
}

export const drafts = new DraftStore();
