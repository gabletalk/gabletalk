import { MalformedFrame, wellFormed } from './frames.js';
import type { Api } from './api.js';
import { Emitter } from './emitter.js';
import { ApiError, NetworkError, isApiError, isRetryable } from './errors.js';
import { randomId } from './http.js';
import { type ConvEntry, type PendingMessage, Store, isStale, maxSeq, minSeq } from './store.js';
import type { Transport } from './transport.js';
import type { ClientFrame, Draft, FileRef, Membership, Message, NotifyData, SidebarSection, SavedItem, ServerFrame, SyncConversationItem, ThreadListItem } from './types.js';

export interface ClientOptions {
  api: Api;
  createTransport: () => Transport;
  selfUserId: string;
  store?: Store;
  /** messages per page for history and gap fetches (default 50) */
  pageSize?: number;
  /** abort a hung sync and reconnect (default 60s) */
  syncTimeoutMs?: number;
  backoff?: { baseMs: number; maxMs: number };
  /** no pong within this time after a ping => reconnect (default 10s) */
  pongTimeoutMs?: number;
  random?: () => number;
  /** Keeps unsent messages across page reloads. Without it the outbox lives in memory only. */
  outbox?: OutboxStorage;
  /** backoff for re-sending after a network error, 429 or 5xx (default 2s..30s) */
  outboxBackoff?: { baseMs: number; maxMs: number };
}

/** Persistence for the outbox (unsent messages). Implementations must not throw. */
export interface OutboxStorage {
  load(): PendingMessage[];
  save(items: PendingMessage[]): void;
}

export interface ClientEvents {
  /** Fired ONLY for server `notify` frames. Messages fetched by sync never produce this. */
  notify: NotifyData;
  typing: { conversation_id: string; thread_root_id?: string | null; user_id: string; expires_in_ms: number };
  sessionExpired: undefined;
  /** Build version from every `hello` (each connect and reconnect). A change means the server was upgraded. */
  serverVersion: string;
  /** All my drafts, fetched after every (re)connect so the app can reconcile its local copies. */
  drafts: Draft[];
  /** One draft changed on any of my devices (this one included); body "" = removed. */
  draft: Draft;
  /** A frame of a type this SDK does not handle, e.g. one an optional module adds.
   *  Delivered at once, unordered; the module refreshes its own state after every (re)connect. */
  frame: { type: string; data: unknown };
  error: unknown;
}

class Stale extends Error {}
/** Business events applied in order (see apply). */
const ORDERED = new Set(['message.created', 'message.updated', 'message.deleted', 'reaction.changed', 'thread.updated', 'conversation.updated', 'membership.changed', 'read.updated']);
const MAX_PAGES = 10000;

interface Conn {
  transport: Transport;
  hello: boolean;
}

const validPending = (p: unknown): p is PendingMessage => {
  const x = p as PendingMessage | null;
  return !!x && typeof x.client_msg_no === 'string' && typeof x.conversation_id === 'string' && typeof x.stream_id === 'string'
    && typeof x.body === 'string' && Array.isArray(x.file_ids) && Array.isArray(x.files) && typeof x.created_at === 'string';
};

const unwrap = (r: Message | { message: Message }): Message => ('message' in r && r.message ? r.message : (r as Message));
export const entrySeq = (e: ConvEntry) => Math.max(e.conversation.change_seq, e.membership?.change_seq ?? 0);

/**
 * Connection + sync engine. Status machine: connecting -> syncing -> ready.
 *  - realtime frames received before `ready` are buffered and replayed after the sync finished;
 *  - messages are de-duplicated by (stream, seq), updates by (stream, event_version);
 *  - a gap in seq triggers a range fetch; a sync step only ends when the server says done=true.
 */
export class RealtimeClient {
  readonly store: Store;
  readonly events = new Emitter<ClientEvents>();
  private api: Api;
  private conn: Conn | null = null;
  private buffer: ServerFrame[] = [];
  private chain: Promise<void> = Promise.resolve();
  private subs = { conversation_ids: new Set<string>(), thread_ids: new Set<string>(), presence_user_ids: new Set<string>() };
  private presenceRefs = new Map<string, number>();
  private attempt = 0;
  private timers: { reconnect?: ReturnType<typeof setTimeout>; ping?: ReturnType<typeof setTimeout>; pong?: ReturnType<typeof setTimeout>; outbox?: ReturnType<typeof setTimeout> } = {};
  /** outbox: one request at a time, oldest first; paused after a retryable failure until backoff, reconnect or a manual retry */
  private pumping: Promise<void> | null = null;
  private outboxPaused = false;
  private unpersist?: () => void;
  private outboxAttempt = 0;
  private stopped = true;
  private lastTyping = new Map<string, number>();
  /** Threads being fetched because a reply arrived before the thread was in myThreads: root -> highest reply seq seen. */
  private adopting = new Map<string, number>();
  private page: number;

  constructor(private o: ClientOptions) {
    this.api = o.api;
    this.store = o.store ?? new Store();
    this.page = o.pageSize ?? 50;
    if (o.outbox) this.restoreOutbox(o.outbox);
  }

  private restoreOutbox(box: OutboxStorage) {
    let items: PendingMessage[] = [];
    try { items = box.load().filter(validPending); } catch { /* corrupt storage: start empty */ }
    const pending: Record<string, PendingMessage[]> = {};
    for (const p of items) {
      // a request that was in flight when the page closed may or may not have arrived: re-send it, client_msg_no de-duplicates
      (pending[p.stream_id] ??= []).push(p.status === 'failed' ? p : { ...p, status: 'queued' });
    }
    if (items.length) this.store.setAllPending(pending);
    let last = this.store.getState().pending;
    this.unpersist = this.store.subscribe(() => {
      const cur = this.store.getState().pending;
      if (cur === last) return;
      last = cur;
      try { box.save(Object.values(cur).flat()); } catch { /* storage full or disabled */ }
    });
  }

  // ---- lifecycle --------------------------------------------------------

  start() {
    if (!this.stopped) return;
    this.stopped = false;
    this.attempt = 0;
    this.open();
  }

  stop() {
    this.stopped = true;
    clearTimeout(this.timers.reconnect);
    clearTimeout(this.timers.outbox);
    this.teardown();
    this.store.setStatus('stopped');
  }

  /**
   * Signing out on purpose: stop, forget unsent messages and stop persisting them, so an answer
   * still in flight cannot write them back to storage on a shared computer. Clear the storage after.
   */
  discardOutbox() {
    this.stop();
    this.unpersist?.();
    this.unpersist = undefined;
    this.store.setAllPending({});
  }

  /** e.g. on the browser `online` event: skip the backoff wait. */
  reconnectNow() {
    if (this.stopped) return;
    this.resumeOutbox();
    if (this.conn) return;
    clearTimeout(this.timers.reconnect);
    this.open();
  }

  private teardown() {
    clearTimeout(this.timers.ping);
    clearTimeout(this.timers.pong);
    const c = this.conn;
    this.conn = null;
    this.buffer = [];
    try { c?.transport.close(); } catch { /* ignore */ }
  }

  private open() {
    this.store.setStatus('connecting');
    const transport = this.o.createTransport();
    const c: Conn = { transport, hello: false };
    this.conn = c;
    transport.connect({
      onOpen: () => {},
      onFrame: (f) => { if (this.conn === c) this.onFrame(c, f); },
      onClose: (code) => this.onClose(c, code),
    });
  }

  private onClose(c: Conn, code: number) {
    if (this.conn !== c) return;
    this.teardown();
    if (code === 4401) {
      this.stopped = true;
      this.store.setStatus('stopped');
      this.events.emit('sessionExpired', undefined);
      return;
    }
    this.store.setStatus('disconnected');
    if (this.stopped) return;
    const { baseMs, maxMs } = this.o.backoff ?? { baseMs: 1000, maxMs: 30000 };
    const rnd = (this.o.random ?? Math.random)();
    const delay = Math.min(maxMs, baseMs * 2 ** this.attempt) * (0.5 + rnd / 2);
    this.attempt++;
    this.timers.reconnect = setTimeout(() => !this.stopped && !this.conn && this.open(), delay);
  }

  /** Force a reconnect (and therefore a fresh sync). */
  private drop(c: Conn, code = 4000) {
    if (this.conn !== c) return;
    this.onClose(c, code);
  }

  // ---- frames -----------------------------------------------------------

  private send(frame: Omit<ClientFrame, 'id'>) {
    if (this.conn?.hello) this.conn.transport.send({ ...frame, id: randomId() } as ClientFrame);
  }

  private onFrame(c: Conn, f: ServerFrame) {
    if (!wellFormed(f) && !ORDERED.has(f.type)) {
      // order-free and refreshed whole on every sync: losing one costs little, so skip it
      this.events.emit('error', new MalformedFrame(f.type));
      return;
    }
    switch (f.type) {
      case 'hello': {
        if (c.hello) return;
        c.hello = true;
        if (typeof f.data?.server_version === 'string' && f.data.server_version) this.events.emit('serverVersion', f.data.server_version);
        this.store.setStatus('syncing');
        this.startPing(c, (f.data?.ping_interval_s ?? 25) * 1000);
        this.resubscribe();
        void this.runSync(c);
        return;
      }
      case 'pong':
        clearTimeout(this.timers.pong);
        return;
      case 'error':
        if (f.data?.code === 'SESSION_EXPIRED') {
          // server closes with 4401 right after; treat as session end either way
          this.onClose(c, 4401);
        }
        return;
      case 'ack':
        return;
      case 'notify':
        this.events.emit('notify', f.data as NotifyData);
        return;
      case 'typing':
        this.events.emit('typing', f.data);
        return;
      case 'presence':
        this.store.setPresence(f.data.user_id, { status: f.data.status, dnd_active: !!f.data.dnd_active,
          ...(f.data.custom_status !== undefined ? { custom_status: f.data.custom_status } : {}) });
        return;
      case 'emoji.changed':
        // workspace-wide and order-free; the whole list is reloaded on every sync anyway
        this.store.patchCustomEmoji(f.data.name, f.data.op === 'add' ? f.data.url : null);
        return;
      case 'sidebar.updated':
        this.store.setSections((f.data as { sections: SidebarSection[] }).sections);
        return;
      case 'draft.updated':
        this.events.emit('draft', f.data as Draft);
        return;
      case 'saved.updated':
        // personal and order-free: apply at once (a full refresh follows every sync anyway)
        this.store.setSaved(f.data.message_id, !!f.data.saved && !f.data.done,
          f.data.remind_at ? { remind_at: f.data.remind_at, reminded_at: f.data.reminded_at ?? null } : null);
        return;
    }
    if (!ORDERED.has(f.type)) {
      this.events.emit('frame', { type: f.type, data: (f as { data?: unknown }).data });
      return;
    }
    if (this.store.getState().status !== 'ready') this.buffer.push(f);
    else this.enqueue(c, f);
  }

  /** Business events are applied one at a time so gap fetches cannot race each other. */
  private enqueue(c: Conn, f: ServerFrame) {
    this.chain = this.chain.then(() => this.apply(c, f)).catch(async (err) => {
      if (err instanceof Stale) return;
      this.events.emit('error', err);
      if (err instanceof MalformedFrame && this.conn === c) {
        // the connection is fine; only this event is lost: sync on it (later frames wait in the buffer)
        this.store.setStatus('syncing');
        await this.runSync(c);
        return;
      }
      this.drop(c); // cannot trust local state any more: reconnect and re-sync
    });
  }

  private startPing(c: Conn, intervalMs: number) {
    const tick = () => {
      if (this.conn !== c) return;
      this.send({ type: 'ping', data: { active: true } });
      clearTimeout(this.timers.pong);
      this.timers.pong = setTimeout(() => this.drop(c), this.o.pongTimeoutMs ?? 10000);
      this.timers.ping = setTimeout(tick, intervalMs);
    };
    this.timers.ping = setTimeout(tick, intervalMs);
  }

  // ---- sync -------------------------------------------------------------

  private chk(c: Conn) {
    if (this.conn !== c) throw new Stale();
  }

  private async runSync(c: Conn) {
    let timer: ReturnType<typeof setTimeout> | undefined;
    try {
      await Promise.race([
        this.doSync(c),
        new Promise<never>((_, rej) => { timer = setTimeout(() => rej(new Error('SYNC_TIMEOUT')), this.o.syncTimeoutMs ?? 60000); }),
      ]);
    } catch (err) {
      if (err instanceof Stale || this.conn !== c) return;
      this.events.emit('error', err);
      this.drop(c);
    } finally {
      clearTimeout(timer);
    }
  }

  private async doSync(c: Conn) {
    await this.syncConversations(c);
    await this.syncThreads(c);
    await this.syncSaved(c);
    await this.syncDrafts(c);
    await this.syncSections(c);
    await this.syncEmoji(c);
    await this.catchUpAll(c);
    // replay what arrived meanwhile; stay `syncing` until the buffer is really empty
    while (this.buffer.length) {
      const f = this.buffer.shift()!;
      try {
        await this.apply(c, f);
      } catch (err) {
        if (!(err instanceof MalformedFrame)) throw err;
        // skip it and fetch again what it may have carried; each round uses up one bad frame,
        // and the sync timeout bounds a server that sends nothing else
        this.events.emit('error', err);
        this.chk(c);
        await this.syncConversations(c);
        await this.syncThreads(c);
        await this.catchUpAll(c);
      }
      this.chk(c);
    }
    this.chk(c);
    this.attempt = 0;
    this.store.setSynced(true);
    this.store.setStatus('ready');
    this.resumeOutbox();
  }

  private async catchUpAll(c: Conn) {
    for (const id of Object.keys(this.store.getState().streams)) {
      this.chk(c);
      await this.catchUpStream(c, id);
    }
  }

  /** Saved ids are refreshed whole on every (re)connect, so events missed while offline do not matter.
   *  A failure here is not worth a reconnect: the save labels are only a hint. */
  private async syncSaved(c: Conn) {
    try {
      const r = await this.api.me.savedIds();
      this.chk(c);
      this.store.setSavedIds(r.message_ids, r.reminders ?? []);
    } catch (err) {
      if (err instanceof Stale) throw err;
      this.events.emit('error', err);
    }
  }

  /** Sections are refreshed whole on every (re)connect, like the saved ids; a failure leaves the old list. */
  private async syncSections(c: Conn) {
    try {
      const r = await this.api.me.sections();
      this.chk(c);
      this.store.setSections(r.items);
    } catch (err) {
      if (err instanceof Stale) throw err;
      this.events.emit('error', err);
    }
  }

  /** Custom emoji are reloaded whole on every (re)connect; a failure leaves the old list. */
  private async syncEmoji(c: Conn) {
    try {
      const r = await this.api.emoji.list();
      this.chk(c);
      this.store.setCustomEmoji(r.items);
    } catch (err) {
      if (err instanceof Stale) throw err;
      this.events.emit('error', err);
    }
  }

  /** Put a conversation in one of my sidebar sections, or back in its built-in group (null). */
  async moveToSection(conversationId: string, sectionId: string | null) {
    const r = await this.api.conversations.updateMembership(conversationId, { section_id: sectionId }) as unknown as { membership: Membership };
    this.store.patchConv(conversationId, (e) => (e.membership ? { ...e, membership: { ...e.membership, section_id: r.membership.section_id ?? null } } : e));
  }

  /** Drafts are reconciled by the app, which keeps the local copies; a failure only delays that. */
  private async syncDrafts(c: Conn) {
    try {
      const r = await this.api.me.drafts();
      this.chk(c);
      this.events.emit('drafts', r.items);
    } catch (err) {
      if (err instanceof Stale) throw err;
      this.events.emit('error', err);
    }
  }

  private async syncConversations(c: Conn) {
    let cursor = this.store.getState().cursors.conversations;
    for (let pages = 0; pages < MAX_PAGES; pages++) {
      const res = await this.api.sync.conversations({ cursor, limit: 200 });
      this.chk(c);
      res.items.forEach((it) => this.applySyncItem(it));
      if (res.next_cursor !== null && res.next_cursor !== undefined) cursor = res.next_cursor;
      this.store.setCursors({ conversations: cursor });
      if (res.done) return; // an empty page is NOT the end
    }
    throw new Error('sync did not finish');
  }

  private async syncThreads(c: Conn) {
    let cursor = this.store.getState().cursors.threads;
    for (let pages = 0; pages < MAX_PAGES; pages++) {
      const res = await this.api.sync.threads({ cursor, limit: 200 });
      this.chk(c);
      res.items.forEach((t: ThreadListItem) => (t.membership.following ? this.store.setThread(t) : this.store.removeThread(t.root_message.id)));
      if (res.next_cursor !== null && res.next_cursor !== undefined) cursor = res.next_cursor;
      this.store.setCursors({ threads: cursor });
      if (res.done) return;
    }
    throw new Error('thread sync did not finish');
  }

  private applySyncItem(it: SyncConversationItem) {
    const id = it.conversation.id;
    if (it.membership.left_at) {
      this.store.removeConv(id);
      this.subs.conversation_ids.delete(id);
      return;
    }
    const cur = this.store.conv(id);
    if (cur && entrySeq(cur) > it.change_seq) return; // we already have something newer from a realtime event
    this.store.setConv({ conversation: it.conversation, membership: it.membership, last_message: it.last_message });
    this.floorMoved(id, cur?.conversation.retention_through_seq ?? 0, it.conversation.retention_through_seq ?? 0);
  }

  /**
   * The retention floor of a conversation moved. The store already dropped the cached messages;
   * threads I follow whose root is now below the floor were either emptied (newer replies remain) or
   * deleted with their last reply, so ask the server which.
   */
  private floorMoved(convId: string, before: number, after: number) {
    if (after <= before) return;
    const roots = Object.values(this.store.getState().myThreads)
      .filter((t) => t.conversation_id === convId && t.root_message.seq <= after).map((t) => t.root_message.id);
    for (const root of roots) {
      void this.api.threads.get(root).then(
        (r) => {
          this.store.patchThread(root, (t) => ({ ...t, root_message: r.root_message, thread: r.thread, membership: r.membership }));
          this.store.applyFloor(root, r.thread.retention_through_seq);
        },
        (e) => {
          if (isApiError(e, 'NOT_FOUND')) { this.store.removeThread(root); this.store.dropStream(root); } else this.events.emit('error', e);
        });
    }
  }

  /**
   * A reply arrived for a thread missing from myThreads: typically the first reply, which creates the
   * thread and makes the root author a follower. The server only pushes replies to followers, so fetch
   * the thread (its unread count already includes this reply) and add it. Replies that arrive while the
   * fetch is in flight are folded in by fetching once more.
   */
  private adoptThread(root: string, convId: string, seq: number, again = true) {
    const inFlight = this.adopting.has(root);
    this.adopting.set(root, Math.max(seq, this.adopting.get(root) ?? 0));
    if (inFlight) return;
    void this.api.threads.get(root).then(
      (r) => {
        const seen = this.adopting.get(root) ?? 0;
        this.adopting.delete(root);
        if (!r.membership.following) return;
        this.store.setThread({ root_message: r.root_message, conversation_id: convId, thread: r.thread, membership: r.membership });
        this.store.applyFloor(root, r.thread.retention_through_seq);
        if (again && seen > r.thread.last_seq) this.adoptThread(root, convId, seen, false);
      },
      (e) => { this.adopting.delete(root); if (!isApiError(e, 'NOT_FOUND')) this.events.emit('error', e); });
  }

  private async catchUpStream(c: Conn, id: string) {
    const st = this.store.stream(id);
    // an empty stream counts when it is live (an open thread with no replies yet): replies may have come
    if (!st || (!st.messages.length && !(st.live && st.eventVersion !== null))) return;
    let info: { last_seq: number; event_version: number };
    let convId = id;
    if (st.thread) {
      try {
        const t = await this.api.threads.get(id);
        this.chk(c);
        info = t.thread;
        this.store.applyFloor(id, t.thread.retention_through_seq);
        convId = t.root_message.conversation_id;
      } catch (e) {
        if (isApiError(e, 'NOT_FOUND')) return void this.store.dropStream(id);
        throw e;
      }
    } else {
      const e = this.store.conv(id);
      if (!e) return void this.store.dropStream(id);
      info = e.conversation;
    }
    await this.advance(id, convId, st.thread, info);
  }

  /** Bring a cached stream up to date: newer messages, then edits/reactions/deletes. */
  private async advance(streamId: string, convId: string, thread: boolean, info: { last_seq: number; event_version: number }) {
    const st = this.store.stream(streamId)!;
    const hi = maxSeq(st);
    if (st.live && info.last_seq > hi) {
      if (info.last_seq - hi > this.page * 4) await this.loadLatest(streamId, convId);
      else await this.fetchAfter(streamId, convId, hi);
    }
    const cur = this.store.stream(streamId);
    if (cur && cur.eventVersion !== null && info.event_version > cur.eventVersion) await this.syncEvents(streamId, convId, info.event_version);
  }

  private src(streamId: string, convId: string) {
    return streamId === convId
      ? { list: (q: Record<string, number>) => this.api.messages.list(convId, q), events: (q: { after_version: number; limit?: number }) => this.api.messages.events(convId, q) }
      : { list: (q: Record<string, number>) => this.api.threads.list(streamId, q), events: (q: { after_version: number; limit?: number }) => this.api.threads.events(streamId, q) };
  }

  /** Fetch messages with seq > afterSeq (clamped to >= 0, never -1) up to the stream tail. */
  async fetchAfter(streamId: string, convId: string, afterSeq: number, beforeSeq?: number) {
    const thread = streamId !== convId;
    let after = Math.max(0, Math.floor(afterSeq));
    for (let i = 0; i < MAX_PAGES; i++) {
      const q: Record<string, number> = { after_seq: after, limit: this.page };
      if (beforeSeq !== undefined) q.before_seq = beforeSeq;
      const res = await this.src(streamId, convId).list(q);
      this.store.mergeMessages(streamId, res.items, thread);
      this.store.applyFloor(streamId, res.stream?.retention_through_seq);
      const last = res.items.length ? res.items[res.items.length - 1].seq : after;
      const more = res.has_more === true;
      if (!more) {
        if (beforeSeq === undefined) this.store.patchStream(streamId, { live: true }, thread);
        return;
      }
      if (last <= after) return; // server made no progress; avoid spinning
      after = last;
    }
  }

  /** Apply the edits/reactions/deletes since the stream's local event_version. Ends only when done=true. */
  private async syncEvents(streamId: string, convId: string, target?: number) {
    for (let i = 0; i < MAX_PAGES; i++) {
      const st = this.store.stream(streamId);
      if (!st || st.eventVersion === null) return;
      const res = await this.src(streamId, convId).events({ after_version: st.eventVersion, limit: 100 });
      const have = new Set(st.messages.map((m) => m.seq));
      const present = res.items.map((it) => it.message).filter((m) => have.has(m.seq));
      this.store.mergeMessages(streamId, present, st.thread);
      let v = Math.max(st.eventVersion, res.next_version ?? 0);
      if (res.done) v = Math.max(v, res.stream?.event_version ?? 0, target ?? 0);
      this.store.patchStream(streamId, { eventVersion: v });
      if (res.done) return;
    }
  }

  // ---- loading for the UI ----------------------------------------------

  /** Load the newest page of a conversation or thread; merges into the cached run when it connects. */
  async loadLatest(streamId: string, convId: string = streamId) {
    const thread = streamId !== convId;
    let res;
    try {
      res = await this.src(streamId, convId).list({ limit: this.page });
    } catch (e) {
      // a thread exists only after its first reply: "not found" just means "no replies yet"
      if (thread && isApiError(e, 'NOT_FOUND')) {
        this.store.patchStream(streamId, { messages: [], eventVersion: 0, reachedStart: true, live: true, thread: true }, true);
        return undefined;
      }
      throw e;
    }
    this.installPage(streamId, thread, res.items, res.stream.event_version, { start: res.has_more === false, live: true });
    this.store.applyFloor(streamId, res.stream.retention_through_seq);
    return res;
  }

  /** Jump to the context around a seq (search results, permalinks). */
  async loadAround(streamId: string, convId: string, seq: number) {
    const thread = streamId !== convId;
    const res = await this.src(streamId, convId).list({ around_seq: seq, limit: this.page });
    this.installPage(streamId, thread, res.items, res.stream.event_version, { start: res.has_more_before === false, live: res.has_more_after === false });
    this.store.applyFloor(streamId, res.stream.retention_through_seq);
    return res;
  }

  async loadOlder(streamId: string, convId: string = streamId) {
    const st = this.store.stream(streamId);
    if (!st || st.reachedStart || !st.messages.length) return;
    const res = await this.src(streamId, convId).list({ before_seq: minSeq(st), limit: this.page });
    this.store.mergeMessages(streamId, res.items, st.thread);
    this.store.patchStream(streamId, { reachedStart: res.has_more === false });
    this.store.applyFloor(streamId, res.stream?.retention_through_seq);
  }

  /** One page newer than the loaded run (after jumping into older context); marks the stream live at the end. */
  async loadNewer(streamId: string, convId: string = streamId) {
    const st = this.store.stream(streamId);
    if (!st || st.live || !st.messages.length) return;
    const res = await this.src(streamId, convId).list({ after_seq: maxSeq(st), limit: this.page });
    this.store.mergeMessages(streamId, res.items, st.thread);
    this.store.applyFloor(streamId, res.stream?.retention_through_seq);
    if (res.has_more !== true) this.store.patchStream(streamId, { live: true }, st.thread);
  }

  private installPage(streamId: string, thread: boolean, items: Message[], eventVersion: number, f: { start: boolean; live: boolean }) {
    const st = this.store.stream(streamId);
    const connects = st && st.messages.length && items.length && items[0].seq <= maxSeq(st) + 1 && items[items.length - 1].seq >= minSeq(st) - 1;
    if (connects) {
      this.store.mergeMessages(streamId, items, thread);
      this.store.patchStream(streamId, { reachedStart: st!.reachedStart || f.start || minSeq(this.store.stream(streamId)) <= 1, live: st!.live || f.live });
      // older cached messages may have changed while we were away
      if (st!.eventVersion !== null && st!.eventVersion < eventVersion) void this.syncEvents(streamId, thread ? this.convOfThread(streamId) : streamId, eventVersion).catch((e) => this.events.emit('error', e));
    } else {
      const oldVersion = st?.eventVersion ?? null;
      this.store.replaceRun(streamId, items, thread);
      this.store.patchStream(streamId, { eventVersion, reachedStart: f.start || (items.length > 0 && items[0].seq <= 1), live: f.live || items.length === 0, thread });
      // events newer than this page were applied while it loaded: pull them again over the page
      if (oldVersion !== null && oldVersion > eventVersion) void this.syncEvents(streamId, thread ? this.convOfThread(streamId) : streamId, oldVersion).catch((e) => this.events.emit('error', e));
    }
  }

  private convOfThread(rootId: string): string {
    return this.store.getState().myThreads[rootId]?.conversation_id ?? this.store.stream(rootId)?.messages[0]?.conversation_id ?? rootId;
  }

  /** Make sure a conversation (possibly a public one we have not joined) is in the store. */
  async ensureConversation(id: string): Promise<ConvEntry | undefined> {
    const have = this.store.conv(id);
    if (have) return have;
    const r = await this.api.conversations.get(id);
    const entry = { conversation: r.conversation, membership: r.membership, last_message: null };
    this.store.setConv(entry);
    if (!r.membership) this.subscribe({ conversation_ids: [id] });
    return entry;
  }

  // ---- subscriptions ----------------------------------------------------

  subscribe(s: { conversation_ids?: string[]; thread_ids?: string[] }) {
    s.conversation_ids?.forEach((i) => this.subs.conversation_ids.add(i));
    s.thread_ids?.forEach((i) => this.subs.thread_ids.add(i));
    this.send({ type: 'subscribe', data: s });
  }
  unsubscribe(s: { conversation_ids?: string[]; thread_ids?: string[] }) {
    s.conversation_ids?.forEach((i) => this.subs.conversation_ids.delete(i));
    s.thread_ids?.forEach((i) => this.subs.thread_ids.delete(i));
    this.send({ type: 'unsubscribe', data: s });
  }
  /** Kept across reconnects like the other subscriptions; asking before the connection is up is fine.
   *  Counted per user: each call needs a matching unsubscribePresence. */
  subscribePresence(userIds: string[]) {
    const fresh: string[] = [];
    for (const i of new Set(userIds)) {
      this.presenceRefs.set(i, (this.presenceRefs.get(i) ?? 0) + 1);
      if (!this.subs.presence_user_ids.has(i)) { this.subs.presence_user_ids.add(i); fresh.push(i); }
    }
    if (fresh.length) this.send({ type: 'subscribe', data: { presence_user_ids: fresh } });
  }
  /** Releases one subscribePresence per user; the server stops sending a user's presence when none is left
   *  (it also caps how many subscriptions one connection may hold). */
  unsubscribePresence(userIds: string[]) {
    const gone: string[] = [];
    for (const i of new Set(userIds)) {
      const n = (this.presenceRefs.get(i) ?? 0) - 1;
      if (n > 0) { this.presenceRefs.set(i, n); continue; }
      this.presenceRefs.delete(i);
      if (this.subs.presence_user_ids.delete(i)) gone.push(i);
    }
    if (gone.length) this.send({ type: 'unsubscribe', data: { presence_user_ids: gone } });
  }
  private resubscribe() {
    const data: Record<string, string[]> = {};
    if (this.subs.conversation_ids.size) data.conversation_ids = [...this.subs.conversation_ids];
    if (this.subs.thread_ids.size) data.thread_ids = [...this.subs.thread_ids];
    if (this.subs.presence_user_ids.size) data.presence_user_ids = [...this.subs.presence_user_ids];
    if (Object.keys(data).length) this.send({ type: 'subscribe', data });
  }
  sendTyping(conversationId: string, threadRootId?: string) {
    const key = `${conversationId}:${threadRootId ?? ''}`;
    const now = Date.now();
    if (now - (this.lastTyping.get(key) ?? 0) < 3000) return;
    this.lastTyping.set(key, now);
    this.send({ type: 'typing', data: { conversation_id: conversationId, ...(threadRootId ? { thread_root_id: threadRootId } : {}) } });
  }

  // ---- applying realtime events ----------------------------------------

  private async apply(c: Conn, f: ServerFrame) {
    this.chk(c);
    if (!wellFormed(f)) throw new MalformedFrame(f.type);
    const d = f.data ?? {};
    switch (f.type) {
      case 'message.created':
        return this.onCreated(d.message as Message);
      case 'message.updated': {
        const m = d.message as Message;
        this.patchLast(m.conversation_id, m.id, (x) => (isStale(m, x) ? x : m));
        return this.versioned(m.stream_id, m.conversation_id, d.event_version, () => this.replaceLocal(m, true));
      }
      case 'message.deleted':
        this.patchLast(d.conversation_id, d.message_id, (x) => deletedCopy(x, d.deleted_at));
        return this.versioned(d.stream_id, d.conversation_id, d.event_version, () =>
          this.store.patchMessage(d.stream_id, d.message_id, (m) => deletedCopy(m, d.deleted_at)));
      case 'reaction.changed':
        return this.versioned(d.stream_id, d.conversation_id, d.event_version, () =>
          this.store.patchMessage(d.stream_id, d.message_id, (m) => {
            const rest = m.reactions.filter((r) => r.emoji !== d.emoji);
            const old = m.reactions.find((r) => r.emoji === d.emoji);
            const me = d.user_id === this.o.selfUserId ? d.op === 'add' : old?.me ?? false;
            return { ...m, reactions: d.count > 0 ? [...rest, { emoji: d.emoji, count: d.count, me }].sort((a, b) => m.reactions.findIndex((r) => r.emoji === a.emoji) - m.reactions.findIndex((r) => r.emoji === b.emoji)) : rest };
          }));
      case 'thread.updated':
        return this.versioned(d.conversation_id, d.conversation_id, d.event_version, () => {
          this.store.patchMessage(d.conversation_id, d.root_message_id, (m) => ({
            ...m, thread: { ...(m.thread ?? { following: false }), reply_count: d.reply_count, last_reply_at: d.last_reply_at, participant_ids: d.participant_ids },
          }));
          this.store.patchThread(d.root_message_id, (t) => ({ ...t, thread: { ...t.thread, reply_count: d.reply_count, last_reply_at: d.last_reply_at } }));
        });
      case 'conversation.updated': {
        const conv = d.conversation;
        const cur = this.store.conv(conv.id);
        if (!cur || conv.change_seq <= cur.conversation.change_seq) return;
        this.store.setConv({ ...cur, conversation: conv });
        this.floorMoved(conv.id, cur.conversation.retention_through_seq ?? 0, conv.retention_through_seq ?? 0);
        return;
      }
      case 'membership.changed':
        return this.onMembership(d);
      case 'read.updated': {
        if (d.thread_root_id) {
          this.store.patchThread(d.thread_root_id, (t) => ({ ...t, membership: { ...t.membership, last_read_seq: d.last_read_seq, unread_count: d.unread_count } }));
        } else {
          this.store.patchConv(d.conversation_id, (e) => e.membership ? { ...e, membership: { ...e.membership, last_read_seq: d.last_read_seq, unread_count: d.unread_count, mention_count: d.mention_count } } : e);
        }
        return;
      }
    }
  }

  private async versioned(streamId: string, convId: string, version: number, fn: () => void) {
    const st = this.store.stream(streamId);
    if (!st || st.eventVersion === null) return; // nothing cached for this stream; fetch will be fresh
    if (version <= st.eventVersion) return; // already applied
    if (version > st.eventVersion + 1) {
      await this.syncEvents(streamId, convId, version); // missed some: pull them all, the result already includes this one
      return;
    }
    fn();
    this.store.patchStream(streamId, { eventVersion: version });
  }

  /** Replace a cached message with a newer copy; keeps the viewer's own reaction flags for broadcast events. */
  private replaceLocal(m: Message, keepMe: boolean) {
    this.store.patchMessage(m.stream_id, m.id, (old) => ({
      ...m,
      reactions: keepMe ? m.reactions.map((r) => ({ ...r, me: old.reactions.find((x) => x.emoji === r.emoji)?.me ?? r.me })) : m.reactions,
    }));
    this.patchLast(m.conversation_id, m.id, () => m);
  }

  /** The sidebar preview must follow edits and deletes even when the stream is not cached. */
  private patchLast(convId: string, messageId: string, fn: (m: Message) => Message) {
    const e = this.store.conv(convId);
    if (e?.last_message?.id === messageId) this.store.patchConv(convId, (x) => (x.last_message ? { ...x, last_message: fn(x.last_message) } : x));
  }

  private mentionsMe(m: Message) {
    return m.mentions.user_ids.includes(this.o.selfUserId) || m.mentions.channel || m.mentions.here;
  }

  private async onCreated(m: Message) {
    const self = m.sender_id === this.o.selfUserId;
    const thread = m.stream_id !== m.conversation_id;
    if (m.client_msg_no) this.store.removePending(m.stream_id, m.client_msg_no);
    // counters: only when the message is newer than what the last sync already counted
    if (!thread) {
      this.store.patchConv(m.conversation_id, (e) => {
        if (m.seq <= e.conversation.last_seq) return e;
        const bump = !self && e.membership && m.seq > e.membership.last_read_seq;
        return {
          conversation: { ...e.conversation, last_seq: m.seq, last_message_at: m.created_at },
          last_message: m,
          membership: bump && e.membership ? {
            ...e.membership,
            unread_count: Math.min(100, e.membership.unread_count + 1),
            mention_count: Math.min(100, e.membership.mention_count + (this.mentionsMe(m) ? 1 : 0)),
          } : e.membership,
        };
      });
    } else if (!this.store.getState().myThreads[m.stream_id]) {
      this.adoptThread(m.stream_id, m.conversation_id, m.seq);
    } else {
      this.store.patchThread(m.stream_id, (t) => (m.seq <= t.thread.last_seq ? t : {
        ...t,
        thread: { ...t.thread, last_seq: m.seq },
        membership: self ? t.membership : { ...t.membership, unread_count: Math.min(100, t.membership.unread_count + 1) },
      }));
    }
    const st = this.store.stream(m.stream_id);
    if (!st || (!st.messages.length && st.eventVersion === null)) return; // not cached: it will be fetched when opened
    const hi = maxSeq(st);
    if (st.messages.some((x) => x.seq === m.seq)) return; // duplicate
    if (!st.live) return; // the user is looking at older context; loadNewer() will fetch
    if (m.seq === hi + 1) return this.store.mergeMessages(m.stream_id, [m], thread);
    if (m.seq <= hi) return;
    // gap: seq jumped ahead of what we hold
    if (m.seq - hi - 1 > this.page * 4) await this.loadLatest(m.stream_id, m.conversation_id);
    else {
      await this.fetchAfter(m.stream_id, m.conversation_id, hi, m.seq);
      this.store.mergeMessages(m.stream_id, [m], thread);
    }
  }

  private async onMembership(d: any) {
    const id = d.conversation_id as string;
    const cur = this.store.conv(id);
    if (cur && d.change_seq <= entrySeq(cur) && d.change !== 'joined') return;
    if (d.change === 'left' || d.change === 'removed') {
      this.store.removeConv(id);
      this.subs.conversation_ids.delete(id);
      return;
    }
    if (d.change === 'joined' || !cur) {
      const r = await this.api.conversations.get(id);
      this.store.setConv({ conversation: r.conversation, membership: d.membership ?? r.membership, last_message: cur?.last_message ?? null });
      return;
    }
    this.store.setConv({ ...cur, membership: d.membership });
  }

  // ---- sending ----------------------------------------------------------

  /**
   * Optimistic send: shows the message at once and puts it in the outbox. The outbox sends one message at a
   * time, oldest first, always with the same client_msg_no, so retries never create duplicates. Offline or
   * on 429/5xx the message stays queued and is re-sent with backoff and as soon as the connection is back.
   */
  sendMessage(a: { conversationId: string; body: string; threadRootId?: string; files?: FileRef[]; alsoToChannel?: boolean; confirmMentionAll?: boolean }): PendingMessage {
    const p: PendingMessage = {
      client_msg_no: randomId(), conversation_id: a.conversationId, stream_id: a.threadRootId ?? a.conversationId,
      body: a.body, file_ids: (a.files ?? []).map((f) => f.id), files: a.files ?? [], also_to_channel: !!a.alsoToChannel,
      confirm_mention_all: !!a.confirmMentionAll, status: 'queued', error: null, retryable: true, created_at: new Date().toISOString(),
    };
    this.store.addPending(p);
    void this.pump();
    return p;
  }

  /** Manual retry: re-queues a failed message (or one waiting for backoff) and sends now. */
  retry(streamId: string, clientMsgNo: string, opts: { confirmMentionAll?: boolean } = {}): Promise<void> {
    const p = this.store.getState().pending[streamId]?.find((x) => x.client_msg_no === clientMsgNo);
    if (!p || p.status === 'sending') return this.pumping ?? Promise.resolve();
    this.store.patchPending(streamId, clientMsgNo, { status: 'queued', confirm_mention_all: p.confirm_mention_all || !!opts.confirmMentionAll });
    return this.resumeOutbox();
  }

  discard(streamId: string, clientMsgNo: string) { this.store.removePending(streamId, clientMsgNo); }

  private resumeOutbox(): Promise<void> {
    this.outboxPaused = false;
    clearTimeout(this.timers.outbox);
    return this.pump();
  }

  private pump(): Promise<void> {
    if (this.pumping) return this.pumping;
    if (this.stopped || this.outboxPaused) return Promise.resolve();
    this.pumping = (async () => {
      await Promise.resolve(); // let `this.pumping` be assigned before the loop can finish
      try {
        for (;;) {
          if (this.stopped || this.outboxPaused) return;
          const next = Object.values(this.store.getState().pending).flat().filter((x) => x.status === 'queued')
            .sort((x, y) => x.created_at.localeCompare(y.created_at))[0];
          if (!next) return;
          await this.transmit(next);
        }
      } finally {
        this.pumping = null;
      }
    })();
    return this.pumping;
  }

  private async transmit(p: PendingMessage) {
    this.store.patchPending(p.stream_id, p.client_msg_no, { status: 'sending' });
    let sent: Message;
    try {
      const thread = p.stream_id !== p.conversation_id;
      const message = thread
        ? (await this.api.threads.reply(p.stream_id, { client_msg_no: p.client_msg_no, body: p.body, file_ids: p.file_ids, also_to_channel: p.also_to_channel, confirm_mention_all: p.confirm_mention_all })).message
        : (await this.api.messages.send(p.conversation_id, { client_msg_no: p.client_msg_no, body: p.body, file_ids: p.file_ids, confirm_mention_all: p.confirm_mention_all })).message;
      this.outboxAttempt = 0;
      sent = { ...message, client_msg_no: p.client_msg_no };
    } catch (e) {
      const code = e instanceof ApiError ? e.code : e instanceof NetworkError ? 'NETWORK' : 'UNKNOWN';
      if (!isRetryable(e)) {
        this.store.patchPending(p.stream_id, p.client_msg_no, { status: 'failed', error: code, retryable: false });
        return;
      }
      // keep it first in line and wait: later messages must not overtake it
      this.store.patchPending(p.stream_id, p.client_msg_no, { status: 'queued', error: code, retryable: true });
      this.outboxPaused = true;
      const { baseMs, maxMs } = this.o.outboxBackoff ?? { baseMs: 2000, maxMs: 30000 };
      const after = e instanceof ApiError ? e.retryAfterS : null;
      const delay = after !== null ? after * 1000 : Math.min(maxMs, baseMs * 2 ** this.outboxAttempt) * (0.5 + (this.o.random ?? Math.random)() / 2);
      this.outboxAttempt++;
      clearTimeout(this.timers.outbox);
      this.timers.outbox = setTimeout(() => { void this.resumeOutbox(); }, delay);
      return;
    }
    await this.settle(sent);
  }

  /**
   * Apply a message this client created (sent, forwarded). It exists on the server: if filling a
   * gap before it fails, it is not a send failure; reconnect so the sync brings the stream up to date.
   */
  private async settle(m: Message) {
    try {
      await this.onCreated(m);
    } catch {
      if (m.client_msg_no) this.store.removePending(m.stream_id, m.client_msg_no);
      if (this.conn) this.drop(this.conn); // with no connection, the coming reconnect syncs anyway
    }
  }

  // ---- message actions --------------------------------------------------

  /** Forward a message to a conversation; the new message is merged like a sent one. */
  async forward(messageId: string, conversationId: string, o: { comment?: string; confirmPrivate?: boolean; confirmMentionAll?: boolean } = {}) {
    const { message } = await this.api.messages.forward(messageId, {
      conversation_id: conversationId, client_msg_no: randomId(), comment: o.comment || undefined,
      confirm_private: o.confirmPrivate || undefined, confirm_mention_all: o.confirmMentionAll || undefined,
    });
    await this.settle(message);
    return message;
  }

  async editMessage(m: Message, body: string) {
    const next = unwrap(await this.api.messages.edit(m.id, body));
    this.store.patchMessage(m.stream_id, m.id, (old) => ({ ...old, ...next, reactions: old.reactions }));
    this.patchLast(m.conversation_id, m.id, (x) => ({ ...x, ...next, reactions: x.reactions }));
  }

  /** Save a message for later, or take it out of the list. */
  async setSaved(messageId: string, saved: boolean) {
    if (saved) return this.applyItem((await this.api.me.save(messageId)).item);
    try { await this.api.me.unsave(messageId); } catch (e) { if ((e as { status?: number }).status !== 404) throw e; } // already gone
    this.store.setSaved(messageId, false);
  }

  async setSavedDone(messageId: string, done: boolean) {
    this.applyItem((await this.api.me.updateSaved(messageId, { done })).item);
  }

  /** Remind me about a message at `at` (saving it if needed), or cancel with null. */
  async setReminder(messageId: string, at: string | null) {
    const r = at === null ? await this.api.me.updateSaved(messageId, { remind_at: null }) : await this.api.me.save(messageId, at);
    this.applyItem(r.item);
  }

  private applyItem(it: SavedItem) {
    this.store.setSaved(it.message_id, !it.done_at, it.remind_at ? { remind_at: it.remind_at, reminded_at: it.reminded_at } : null);
  }

  async deleteMessage(m: Message) {
    await this.api.messages.delete(m.id);
    const at = new Date().toISOString();
    this.store.patchMessage(m.stream_id, m.id, (old) => deletedCopy(old, at));
    this.patchLast(m.conversation_id, m.id, (x) => deletedCopy(x, at));
  }

  async toggleReaction(m: Message, emoji: string) {
    const mine = m.reactions.find((r) => r.emoji === emoji)?.me ?? false;
    const apply = (add: boolean) => this.store.patchMessage(m.stream_id, m.id, (x) => {
      const r = x.reactions.find((y) => y.emoji === emoji);
      if (!r) return add ? { ...x, reactions: [...x.reactions, { emoji, count: 1, me: true }] } : x;
      const count = r.count + (add ? 1 : -1);
      return { ...x, reactions: count > 0 ? x.reactions.map((y) => (y.emoji === emoji ? { ...y, count, me: add } : y)) : x.reactions.filter((y) => y.emoji !== emoji) };
    });
    apply(!mine);
    try {
      await (mine ? this.api.messages.unreact(m.id, emoji) : this.api.messages.react(m.id, emoji));
    } catch (e) {
      apply(mine);
      throw e;
    }
  }

  /** Report the read position; never moves backwards locally. */
  async markRead(conversationId: string) {
    const e = this.store.conv(conversationId);
    if (!e?.membership) return;
    const seq = e.conversation.last_seq;
    if (seq <= e.membership.last_read_seq && e.membership.unread_count === 0) return;
    const mine = Math.max(seq, e.membership.last_read_seq);
    this.store.patchConv(conversationId, (x) => x.membership ? { ...x, membership: { ...x.membership, last_read_seq: mine, unread_count: 0, mention_count: 0 } } : x);
    try {
      const r = await this.api.conversations.read(conversationId, seq);
      // Answers can arrive out of order: if the read position moved since (a later markRead,
      // "mark unread", a read.updated event), this answer is stale.
      this.store.patchConv(conversationId, (x) => x.membership && x.membership.last_read_seq === mine ? { ...x, membership: { ...x.membership, last_read_seq: r.last_read_seq, unread_count: r.unread_count, mention_count: r.mention_count } } : x);
    } catch (err) {
      this.events.emit('error', err);
    }
  }

  async markThreadRead(rootId: string) {
    const t = this.store.getState().myThreads[rootId];
    const st = this.store.stream(rootId);
    const seq = Math.max(t?.thread.last_seq ?? 0, maxSeq(st));
    if (!seq || (t && t.membership.unread_count === 0 && t.membership.last_read_seq >= seq)) return;
    this.store.patchThread(rootId, (x) => ({ ...x, membership: { ...x.membership, last_read_seq: seq, unread_count: 0 } }));
    try { await this.api.threads.read(rootId, seq); } catch (err) { this.events.emit('error', err); }
  }
}

function deletedCopy(m: Message, deletedAt: string): Message {
  return { ...m, body: '', files: [], reactions: [], deleted_at: deletedAt };
}
