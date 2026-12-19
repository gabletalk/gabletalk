import { Api } from '../src/api.js';
import type { Transport } from '../src/transport.js';
import type { ClientFrame, Conversation, Membership, Message, ServerFrame } from '../src/types.js';

export const ME = 'u-me';

export function msg(conv: string, seq: number, over: Partial<Message> = {}): Message {
  return {
    id: `m-${conv}-${seq}`, conversation_id: conv, stream_id: conv, seq, kind: 'text', sender_id: 'u-other', sender_kind: 'user',
    body: `msg ${seq}`, files: [], mentions: { user_ids: [], channel: false, here: false }, reactions: [], thread: null,
    edited_at: null, deleted_at: null, created_at: `2026-12-12T08:${String(seq % 60).padStart(2, '0')}:00.000Z`, ...over,
  };
}

export class FakeTransport implements Transport {
  sent: ClientFrame[] = [];
  closed = false;
  private h!: { onOpen(): void; onFrame(f: ServerFrame): void; onClose(code: number): void };
  connect(h: { onOpen(): void; onFrame(f: ServerFrame): void; onClose(code: number): void }) { this.h = h; queueMicrotask(() => h.onOpen()); }
  send(f: ClientFrame) { this.sent.push(f); }
  close() { this.closed = true; }
  // test helpers
  push(type: string, data: unknown = {}) { this.h.onFrame({ type, data }); }
  hello(pingS = 25) { this.push('hello', { connection_id: 'c', user_id: ME, server_time: 'x', ping_interval_s: pingS, protocol_version: 1 }); }
  serverClose(code = 1006) { this.h.onClose(code); }
}

interface FakeConv {
  conv: Conversation;
  membership: Membership;
  messages: Message[];
  events: Array<{ version: number; message: Message }>;
}

type Out = 'network' | { status?: number; json?: unknown };
interface Call { method: string; path: string; query: Record<string, string>; body?: any }

/** An in-memory stand-in for the server's sync/message endpoints. Test-only. */
export class FakeServer {
  convs = new Map<string, FakeConv>();
  calls: Call[] = [];
  changeSeq = 0;
  syncPageSize = 2;
  /** make /sync/conversations return this many empty pages with done=false first */
  emptyPagesFirst = 0;
  hang: string | null = null;
  /** 'network': request never arrives; 'lost': the server stores the message but the response is lost */
  failSend: Array<{ status: number; code: string; details?: Record<string, unknown> } | 'network' | 'lost'> = [];
  sentNos = new Map<string, Message>();
  /** ids GET /me/saved/ids returns; savedFails makes it answer 500 */
  saved = new Set<string>();
  /** what GET /me/drafts returns */
  drafts: Array<Record<string, unknown>> = [];
  /** what GET /me/sidebar/sections returns */
  sections: Array<{ id: string; name: string; position: number }> = [];
  /** what GET /emoji returns */
  emoji: Array<{ name: string; url: string }> = [];
  reminders: Array<{ message_id: string; remind_at: string; reminded_at: string | null }> = [];
  savedFails = false;
  /** what GET /threads/{root} returns, by root message id */
  threads = new Map<string, Record<string, unknown>>();

  addConv(id: string, n: number, over: Partial<Conversation> = {}) {
    const messages = Array.from({ length: n }, (_, i) => msg(id, i + 1));
    const conv: Conversation = {
      id, type: 'public_channel', name: id, topic: null, description: null, archived_at: null, member_count: 3,
      last_seq: n, event_version: 0, change_seq: ++this.changeSeq, ...over,
    };
    const membership: Membership = { role: 'member', joined_at: 'x', left_at: null, last_read_seq: 0, notify_level: 'default', muted: false, starred: false, hidden: false, unread_count: n, mention_count: 0 };
    this.convs.set(id, { conv, membership, messages, events: [] });
    return this.convs.get(id)!;
  }

  post(id: string, over: Partial<Message> = {}) {
    const c = this.convs.get(id)!;
    const m = msg(id, c.conv.last_seq + 1, over);
    c.messages.push(m);
    c.conv = { ...c.conv, last_seq: m.seq, change_seq: ++this.changeSeq };
    return m;
  }

  edit(id: string, seq: number, body: string) {
    const c = this.convs.get(id)!;
    const i = c.messages.findIndex((m) => m.seq === seq);
    c.messages[i] = { ...c.messages[i], body, edited_at: 'now' };
    c.conv = { ...c.conv, event_version: c.conv.event_version + 1, change_seq: ++this.changeSeq };
    c.events.push({ version: c.conv.event_version, message: c.messages[i] });
    return c.messages[i];
  }

  /** The retention sweep: delete messages up to `through` and move the floor (M15-01). */
  retain(id: string, through: number) {
    const c = this.convs.get(id)!;
    c.messages = c.messages.filter((m) => m.seq > through);
    c.conv = { ...c.conv, retention_through_seq: through, change_seq: ++this.changeSeq };
  }

  api() {
    const fetchImpl = async (url: string, init: RequestInit = {}): Promise<Response> => {
      const u = new URL(url, 'http://x');
      const query = Object.fromEntries(u.searchParams);
      const method = init.method ?? 'GET';
      const body = init.body ? JSON.parse(init.body as string) : undefined;
      this.calls.push({ method, path: u.pathname, query, body });
      if (this.hang && u.pathname.includes(this.hang)) return new Promise<Response>(() => {});
      const out = this.route(method, u.pathname, query, body);
      if (out === 'network') throw new TypeError('fetch failed');
      return new Response(out.json === undefined ? null : JSON.stringify(out.json), { status: out.status ?? 200 });
    };
    return new Api({ fetch: fetchImpl as typeof fetch, getCookie: (n) => (n === 'csrf_token' ? 'csrf-123' : undefined) });
  }

  private route(method: string, path: string, q: Record<string, string>, body: any): Out {
    let m: RegExpExecArray | null;
    if (path === '/api/v1/sync/conversations') {
      if (this.emptyPagesFirst > 0) {
        this.emptyPagesFirst--;
        return { json: { items: [], next_cursor: q.cursor, done: false } };
      }
      const cursor = Number(q.cursor);
      const all = [...this.convs.values()].filter((c) => c.conv.change_seq > cursor).sort((a, b) => a.conv.change_seq - b.conv.change_seq);
      const page = all.slice(0, this.syncPageSize);
      const done = all.length <= this.syncPageSize;
      return {
        json: {
          items: page.map((c) => ({ conversation: c.conv, membership: c.membership, last_message: c.messages.at(-1) ?? null, change_seq: c.conv.change_seq })),
          next_cursor: page.length ? page.at(-1)!.conv.change_seq : cursor, done,
        },
      };
    }
    if ((m = /^\/api\/v1\/threads\/([^/]+)$/.exec(path)) && this.threads.has(m[1])) return { json: this.threads.get(m[1]) };
    if (path === '/api/v1/sync/threads') return { json: { items: [], next_cursor: 0, done: true } };
    if (path === '/api/v1/me/drafts') return { json: { items: this.drafts } };
    if (path === '/api/v1/me/sidebar/sections') return { json: { items: this.sections } };
    if (path === '/api/v1/emoji') return { json: { items: this.emoji } };
    if (path === '/api/v1/me/saved/ids') return this.savedFails ? { status: 500, json: { error: { code: 'INTERNAL', message: 'x' } } } : { json: { message_ids: [...this.saved], reminders: this.reminders } };
    if ((m = /^\/api\/v1\/conversations\/([^/]+)\/messages$/.exec(path))) {
      const c = this.convs.get(m[1])!;
      const stream = { last_seq: c.conv.last_seq, event_version: c.conv.event_version, retention_through_seq: c.conv.retention_through_seq ?? 0 };
      if (method === 'POST') {
        const f = this.failSend.shift();
        if (f === 'network') return 'network';
        if (f && f !== 'lost') return { status: f.status, json: { error: { code: f.code, message: 'x', details: f.details ?? null } } };
        const dup = this.sentNos.get(body.client_msg_no);
        if (dup) return { json: { message: dup, stream } };
        const sent = this.post(m[1], { sender_id: ME, body: body.body, client_msg_no: body.client_msg_no });
        this.sentNos.set(body.client_msg_no, sent);
        if (f === 'lost') return 'network';
        return { status: 201, json: { message: sent, stream: { last_seq: c.conv.last_seq, event_version: c.conv.event_version } } };
      }
      const limit = Number(q.limit ?? 50);
      if (q.after_seq !== undefined && Number(q.after_seq) < 0) return { status: 400, json: { error: { code: 'INVALID_SEQ_RANGE', message: 'negative' } } };
      if (q.around_seq) {
        const s = Number(q.around_seq);
        const lo = Math.max(1, s - Math.floor(limit / 2));
        const items = c.messages.filter((x) => x.seq >= lo && x.seq < lo + limit);
        return { json: { items, has_more_before: lo > 1, has_more_after: items.length > 0 && items.at(-1)!.seq < c.conv.last_seq, stream } };
      }
      let items = c.messages;
      let has_more: boolean;
      if (q.after_seq !== undefined || q.before_seq !== undefined) {
        const after = q.after_seq !== undefined ? Number(q.after_seq) : -1;
        const before = q.before_seq !== undefined ? Number(q.before_seq) : Infinity;
        const r = items.filter((x) => x.seq > after && x.seq < before);
        has_more = r.length > limit;
        items = q.after_seq !== undefined ? r.slice(0, limit) : r.slice(-limit);
      } else {
        has_more = items.length > limit;
        items = items.slice(-limit);
      }
      return { json: { items, has_more, stream } };
    }
    if ((m = /^\/api\/v1\/messages\/([^/]+)\/forward$/.exec(path)) && method === 'POST') {
      const src = [...this.convs.values()].flatMap((c) => c.messages).find((x) => x.id === m![1]);
      if (!src) return { status: 404, json: { error: { code: 'NOT_FOUND', message: 'x' } } };
      const c = this.convs.get(body.conversation_id)!;
      const forward = { message_id: src.id, deleted: false, conversation_id: src.conversation_id, conversation_type: 'public_channel', body: src.body };
      const sent = this.post(body.conversation_id, { sender_id: ME, body: body.comment ?? '', meta: { forward } });
      return { status: 201, json: { message: sent, stream: { last_seq: c.conv.last_seq, event_version: c.conv.event_version } } };
    }
    if ((m = /^\/api\/v1\/conversations\/([^/]+)\/events$/.exec(path))) {
      const c = this.convs.get(m[1])!;
      const after = Number(q.after_version);
      const items = c.events.filter((e) => e.version > after).map((e) => ({ message_id: e.message.id, version: e.version, kinds: ['edited'], message: e.message }));
      return { json: { items, next_version: c.conv.event_version, done: true, stream: { last_seq: c.conv.last_seq, event_version: c.conv.event_version } } };
    }
    if ((m = /^\/api\/v1\/conversations\/([^/]+)$/.exec(path))) {
      const c = this.convs.get(m[1])!;
      return { json: { conversation: c.conv, membership: c.membership } };
    }
    return { status: 404, json: { error: { code: 'NOT_FOUND', message: path } } };
  }
}
