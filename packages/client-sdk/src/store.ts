import type { Conversation, CustomEmoji, CustomStatus, FileRef, SidebarSection, Membership, Message, SavedReminder, ThreadListItem } from './types.js';

export type ConnectionStatus = 'idle' | 'connecting' | 'syncing' | 'ready' | 'disconnected' | 'stopped';

export interface ConvEntry {
  conversation: Conversation;
  /** null while previewing a public channel the user has not joined */
  membership: Membership | null;
  last_message: Message | null;
}

/** One ordered message stream: a conversation's top-level messages or one thread's replies. */
export interface Stream {
  /** contiguous run of messages, ascending by seq */
  messages: Message[];
  /** highest event_version applied; null until the first fetch */
  eventVersion: number | null;
  /** oldest message of the stream is in `messages` */
  reachedStart: boolean;
  /** run reaches the newest message, so realtime messages can be appended */
  live: boolean;
  thread: boolean;
}

export interface PendingMessage {
  client_msg_no: string;
  conversation_id: string;
  stream_id: string;
  body: string;
  file_ids: string[];
  files: FileRef[];
  also_to_channel: boolean;
  confirm_mention_all: boolean;
  /**
   * queued: waiting in the outbox (offline, behind an earlier message, or after a retryable failure);
   * sending: request in flight; failed: rejected by the server, needs user action.
   */
  status: 'queued' | 'sending' | 'failed';
  /** last error code (API code or "NETWORK"); a queued message with an error has not been sent yet */
  error: string | null;
  retryable: boolean;
  created_at: string;
}

export interface State {
  status: ConnectionStatus;
  /** true once the first full sync finished */
  synced: boolean;
  conversations: Record<string, ConvEntry>;
  streams: Record<string, Stream>;
  pending: Record<string, PendingMessage[]>;
  myThreads: Record<string, ThreadListItem>;
  /** My saved messages that are not done (ids only; the list itself is fetched by the page), and their
   *  reminders. `version` changes whenever any saved item changes, here or on another device. */
  saved: { ids: Record<string, true>; reminders: Record<string, SavedReminder>; version: number };
  /** my own sidebar sections, in order (M14-07) */
  sections: SidebarSection[];
  /** the workspace's custom emoji, name -> image URL (M14-02) */
  customEmoji: Record<string, string>;
  cursors: { conversations: string | number; threads: string | number };
  /** custom_status: undefined = not known from presence yet (fall back to the user profile) */
  presence: Record<string, { status: 'online' | 'away' | 'offline'; dnd_active: boolean; custom_status?: CustomStatus | null }>;
}

const EMPTY_STREAM = (thread: boolean): Stream => ({ messages: [], eventVersion: null, reachedStart: false, live: false, thread });

/** Smallest possible observable store: immutable state, subscribe(), getState(). */
export class Store {
  private state: State = {
    status: 'idle', synced: false, conversations: {}, streams: {}, pending: {}, myThreads: {}, saved: { ids: {}, reminders: {}, version: 0 }, sections: [], customEmoji: {},
    cursors: { conversations: 0, threads: 0 }, presence: {},
  };
  private listeners = new Set<() => void>();

  getState = (): State => this.state;
  subscribe = (fn: () => void): (() => void) => {
    this.listeners.add(fn);
    return () => this.listeners.delete(fn);
  };
  private set(patch: Partial<State>) {
    this.state = { ...this.state, ...patch };
    for (const l of [...this.listeners]) l();
  }

  setStatus(status: ConnectionStatus) { if (status !== this.state.status) this.set({ status }); }
  setSynced(synced: boolean) { this.set({ synced }); }
  setCustomEmoji(items: CustomEmoji[]) { this.set({ customEmoji: Object.fromEntries(items.map((e) => [e.name, e.url])) }); }
  /** One emoji added (url) or deleted (null). */
  patchCustomEmoji(name: string, url: string | null) {
    const customEmoji = { ...this.state.customEmoji };
    if (url) customEmoji[name] = url; else delete customEmoji[name];
    this.set({ customEmoji });
  }
  setSections(sections: SidebarSection[]) { this.set({ sections: [...sections].sort((a, b) => a.position - b.position) }); }
  setSavedIds(ids: string[], reminders: Array<{ message_id: string } & SavedReminder> = []) {
    this.set({ saved: {
      ids: Object.fromEntries(ids.map((id) => [id, true as const])),
      reminders: Object.fromEntries(reminders.map((r) => [r.message_id, { remind_at: r.remind_at, reminded_at: r.reminded_at }])),
      version: this.state.saved.version + 1,
    } });
  }
  /** One item changed: `open` = saved and not done; `reminder` = its reminder, if any. */
  setSaved(messageId: string, open: boolean, reminder: SavedReminder | null = null) {
    const ids = { ...this.state.saved.ids };
    const reminders = { ...this.state.saved.reminders };
    if (open) ids[messageId] = true; else delete ids[messageId];
    if (open && reminder) reminders[messageId] = reminder; else delete reminders[messageId];
    this.set({ saved: { ids, reminders, version: this.state.saved.version + 1 } });
  }
  setCursors(p: Partial<State['cursors']>) { this.set({ cursors: { ...this.state.cursors, ...p } }); }

  // conversations
  conv(id: string): ConvEntry | undefined { return this.state.conversations[id]; }
  setConv(entry: ConvEntry) {
    const floor = entry.conversation.retention_through_seq ?? 0;
    if (floor && entry.last_message && entry.last_message.seq <= floor) entry = { ...entry, last_message: null };
    this.set({ conversations: { ...this.state.conversations, [entry.conversation.id]: entry } });
    this.applyFloor(entry.conversation.id, floor);
  }
  patchConv(id: string, fn: (e: ConvEntry) => ConvEntry) {
    const e = this.state.conversations[id];
    if (e) this.set({ conversations: { ...this.state.conversations, [id]: fn(e) } });
  }
  removeConv(id: string) {
    const { [id]: _c, ...conversations } = this.state.conversations;
    const { [id]: _s, ...streams } = this.state.streams;
    const { [id]: _p, ...pending } = this.state.pending;
    // also drop thread streams and my-threads that belong to the conversation
    const threadIds = Object.entries(this.state.myThreads).filter(([, t]) => t.conversation_id === id).map(([k]) => k);
    const myThreads = { ...this.state.myThreads };
    for (const t of threadIds) { delete myThreads[t]; delete streams[t]; delete pending[t]; }
    this.set({ conversations, streams, pending, myThreads });
  }

  // streams
  stream(id: string): Stream | undefined { return this.state.streams[id]; }
  patchStream(id: string, patch: Partial<Stream>, thread = false) {
    const cur = this.state.streams[id] ?? EMPTY_STREAM(thread);
    this.set({ streams: { ...this.state.streams, [id]: { ...cur, ...patch } } });
  }
  /**
   * Drop cached messages at or below a stream's retention floor (M15-01): the server deleted them for good.
   * The run is contiguous, so whatever remains starts right after the floor (the start of the stream now);
   * an older-context run that loses everything is dropped and fetched again when opened.
   */
  applyFloor(id: string, floor: number | undefined) {
    const s = this.state.streams[id];
    if (!floor || !s || !s.messages.length || s.messages[0].seq > floor) return;
    const messages = s.messages.filter((m) => m.seq > floor);
    if (!messages.length && !s.live) return this.dropStream(id);
    this.set({ streams: { ...this.state.streams, [id]: { ...s, messages, reachedStart: true } } });
  }
  dropStream(id: string) {
    const { [id]: _s, ...streams } = this.state.streams;
    this.set({ streams });
  }
  /**
   * Merge messages: incoming wins on equal seq, unless it is older than the copy held.
   * A page fetched before a delete or edit event can arrive after it; the event already moved
   * eventVersion on, so nothing would correct the stale copy later.
   */
  mergeMessages(id: string, incoming: Message[], thread = false) {
    if (!incoming.length) return;
    const cur = this.state.streams[id] ?? EMPTY_STREAM(thread);
    const bySeq = new Map<number, Message>();
    for (const m of cur.messages) bySeq.set(m.seq, m);
    for (const m of incoming) { const old = bySeq.get(m.seq); if (!old || !isStale(m, old)) bySeq.set(m.seq, m); }
    const messages = [...bySeq.values()].sort((a, b) => a.seq - b.seq);
    this.set({ streams: { ...this.state.streams, [id]: { ...cur, messages } } });
  }
  /** Replace the cached run; a held copy newer than the page's (see mergeMessages) is kept. */
  replaceRun(id: string, messages: Message[], thread = false) {
    const cur = this.state.streams[id] ?? EMPTY_STREAM(thread);
    const held = new Map(cur.messages.map((m) => [m.seq, m] as const));
    const next = messages.map((m) => { const h = held.get(m.seq); return h && isStale(m, h) ? h : m; });
    this.set({ streams: { ...this.state.streams, [id]: { ...cur, messages: next.sort((a, b) => a.seq - b.seq) } } });
  }
  patchMessage(streamId: string, messageId: string, fn: (m: Message) => Message) {
    const s = this.state.streams[streamId];
    if (!s) return;
    const i = s.messages.findIndex((m) => m.id === messageId);
    if (i < 0) return;
    const messages = s.messages.slice();
    messages[i] = fn(messages[i]);
    this.set({ streams: { ...this.state.streams, [streamId]: { ...s, messages } } });
  }
  findMessage(streamId: string, messageId: string): Message | undefined {
    return this.state.streams[streamId]?.messages.find((m) => m.id === messageId);
  }

  // pending (optimistic) messages
  setAllPending(pending: State['pending']) { this.set({ pending }); }
  addPending(p: PendingMessage) {
    this.set({ pending: { ...this.state.pending, [p.stream_id]: [...(this.state.pending[p.stream_id] ?? []), p] } });
  }
  patchPending(streamId: string, no: string, patch: Partial<PendingMessage>) {
    const list = this.state.pending[streamId];
    if (!list) return;
    this.set({ pending: { ...this.state.pending, [streamId]: list.map((p) => (p.client_msg_no === no ? { ...p, ...patch } : p)) } });
  }
  removePending(streamId: string, no: string) {
    const list = this.state.pending[streamId];
    if (!list || !list.some((p) => p.client_msg_no === no)) return;
    this.set({ pending: { ...this.state.pending, [streamId]: list.filter((p) => p.client_msg_no !== no) } });
  }

  // my threads
  setThread(item: ThreadListItem) {
    this.set({ myThreads: { ...this.state.myThreads, [item.root_message.id]: item } });
    this.applyFloor(item.root_message.id, item.thread.retention_through_seq);
  }
  patchThread(rootId: string, fn: (t: ThreadListItem) => ThreadListItem) {
    const t = this.state.myThreads[rootId];
    if (t) this.set({ myThreads: { ...this.state.myThreads, [rootId]: fn(t) } });
  }
  removeThread(rootId: string) {
    const { [rootId]: _t, ...myThreads } = this.state.myThreads;
    this.set({ myThreads });
  }

  setPresence(userId: string, v: State['presence'][string]) { this.set({ presence: { ...this.state.presence, [userId]: v } }); }
}

export const maxSeq = (s: Stream | undefined): number => (s && s.messages.length ? s.messages[s.messages.length - 1].seq : 0);
export const minSeq = (s: Stream | undefined): number => (s && s.messages.length ? s.messages[0].seq : 0);

/** True when `m` is an older copy of `held`: a delete is final, and a later edit beats an earlier one. */
export function isStale(m: Message, held: Message): boolean {
  if (m.id !== held.id) return false;
  if (held.deleted_at && !m.deleted_at) return true;
  if (held.edited_at && (!m.edited_at || m.edited_at < held.edited_at)) return true;
  return false;
}
