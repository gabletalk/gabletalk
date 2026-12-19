import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { RealtimeClient } from '../src/client.js';
import { forwardOf } from '../src/types.js';
import { localStorageOutbox } from '../src/outbox.js';
import { type PendingMessage, maxSeq } from '../src/store.js';
import { FakeServer, FakeTransport, ME, msg } from './fake.js';

let server: FakeServer;
let transports: FakeTransport[];
let client: RealtimeClient;

const mk = (over: Partial<ConstructorParameters<typeof RealtimeClient>[0]> = {}) => {
  transports = [];
  client = new RealtimeClient({
    api: server.api(), selfUserId: ME, pageSize: 10, random: () => 0.5, backoff: { baseMs: 1000, maxMs: 30000 },
    createTransport: () => { const t = new FakeTransport(); transports.push(t); return t; }, ...over,
  });
  return client;
};
const tick = () => vi.advanceTimersByTimeAsync(0);
async function connect() {
  client.start();
  await tick();
  transports.at(-1)!.hello();
  await vi.advanceTimersByTimeAsync(10);
}
const st = () => client.store.getState();

beforeEach(() => { vi.useFakeTimers(); server = new FakeServer(); });
afterEach(() => { client?.stop(); vi.useRealTimers(); });

describe('state machine', () => {
  it('reports the server version from every hello (a change after a reconnect means an upgrade)', async () => {
    mk();
    const seen: string[] = [];
    client.events.on('serverVersion', (v) => seen.push(v));
    client.start();
    await tick();
    transports[0].push('hello', { connection_id: 'c', user_id: ME, server_time: 'x', ping_interval_s: 25, protocol_version: 1, server_version: '1.0.0' });
    transports[0].push('hello', { connection_id: 'c', user_id: ME, server_time: 'x', ping_interval_s: 25, protocol_version: 1, server_version: '9.9.9' }); // duplicate hello on one connection: ignored
    expect(seen).toEqual(['1.0.0']);
  });
  it('goes connecting -> syncing -> ready and only then reports ready', async () => {
    server.addConv('c1', 3);
    mk();
    const seen: string[] = [];
    client.store.subscribe(() => { const s = st().status; if (seen.at(-1) !== s) seen.push(s); });
    client.start();
    expect(st().status).toBe('connecting');
    await tick();
    transports[0].hello();
    expect(st().status).toBe('syncing');
    await vi.advanceTimersByTimeAsync(10);
    expect(st().status).toBe('ready');
    expect(seen).toEqual(['connecting', 'syncing', 'ready']);
    expect(st().conversations.c1.conversation.last_seq).toBe(3);
  });

  it('ends conversation sync only on done=true, even across empty pages', async () => {
    server.addConv('a', 1); server.addConv('b', 1); server.addConv('c', 1);
    server.emptyPagesFirst = 3;
    mk();
    await connect();
    expect(Object.keys(st().conversations).sort()).toEqual(['a', 'b', 'c']);
    const syncCalls = server.calls.filter((c) => c.path === '/api/v1/sync/conversations');
    expect(syncCalls.length).toBeGreaterThanOrEqual(3 + 2); // 3 empty pages + >=2 real pages
    expect(st().status).toBe('ready');
  });

  it('first sync starts at cursor 0 and later syncs resume from the saved cursor', async () => {
    server.addConv('a', 1);
    mk();
    await connect();
    expect(server.calls.find((c) => c.path === '/api/v1/sync/conversations')!.query.cursor).toBe('0');
    const saved = st().cursors.conversations;
    expect(Number(saved)).toBeGreaterThan(0);
    server.calls.length = 0;
    transports[0].serverClose();
    await vi.advanceTimersByTimeAsync(2000);
    transports[1].hello();
    await vi.advanceTimersByTimeAsync(10);
    expect(server.calls.find((c) => c.path === '/api/v1/sync/conversations')!.query.cursor).toBe(String(saved));
  });

  it('a hung sync times out and reconnects instead of sticking in "syncing" (no stuck listener)', async () => {
    server.addConv('a', 1);
    server.hang = '/sync/conversations';
    mk({ syncTimeoutMs: 5000 });
    const errors: unknown[] = [];
    client.events.on('error', (e) => errors.push(e));
    client.start();
    await tick();
    transports[0].hello();
    await vi.advanceTimersByTimeAsync(5001);
    expect(String(errors[0])).toContain('SYNC_TIMEOUT');
    expect(transports[0].closed).toBe(true);
    expect(st().status).toBe('disconnected');
    server.hang = null;
    await vi.advanceTimersByTimeAsync(2000);
    transports[1].hello();
    await vi.advanceTimersByTimeAsync(10);
    expect(st().status).toBe('ready');
  });

  it('any number of listeners can subscribe; a throwing one does not block the others', async () => {
    mk();
    const got: string[] = [];
    const thrown: unknown[] = [];
    const spy = vi.spyOn(globalThis, 'queueMicrotask').mockImplementation((fn) => { try { fn(); } catch (e) { thrown.push(e); } });
    client.events.on('notify', () => { throw new Error('boom'); });
    client.events.on('notify', () => got.push('a'));
    client.events.on('notify', () => got.push('b'));
    await connect();
    transports[0].push('notify', { reason: 'dm', conversation_id: 'x', stream_id: 'x', message_id: 'm', seq: 1, sender_id: 's', preview: 'hi' });
    spy.mockRestore();
    expect(got).toEqual(['a', 'b']);
    expect(String(thrown[0])).toContain('boom'); // surfaced asynchronously, not swallowed
  });

  it('reconnects with exponential backoff and jitter, and resets after ready', async () => {
    mk({ random: () => 1 }); // jitter factor 1.0
    client.start();
    await tick();
    transports[0].serverClose();
    await vi.advanceTimersByTimeAsync(999);
    expect(transports).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(2);
    expect(transports).toHaveLength(2);
    transports[1].serverClose();
    await vi.advanceTimersByTimeAsync(1999);
    expect(transports).toHaveLength(2);
    await vi.advanceTimersByTimeAsync(2);
    expect(transports).toHaveLength(3);
    transports[2].hello();
    await vi.advanceTimersByTimeAsync(10);
    transports[2].serverClose();
    await vi.advanceTimersByTimeAsync(1001);
    expect(transports).toHaveLength(4);
  });

  it('close code 4401 ends the session and does not reconnect', async () => {
    mk();
    const expired = vi.fn();
    client.events.on('sessionExpired', expired);
    client.start();
    await tick();
    transports[0].serverClose(4401);
    await vi.advanceTimersByTimeAsync(60000);
    expect(expired).toHaveBeenCalledOnce();
    expect(transports).toHaveLength(1);
    expect(st().status).toBe('stopped');
  });

  it('pings on the server interval and reconnects when pong never comes', async () => {
    mk({ pongTimeoutMs: 5000 });
    client.start();
    await tick();
    transports[0].hello(10);
    await vi.advanceTimersByTimeAsync(10);
    await vi.advanceTimersByTimeAsync(10000);
    expect(transports[0].sent.some((f) => f.type === 'ping')).toBe(true);
    await vi.advanceTimersByTimeAsync(5001);
    expect(st().status).toBe('disconnected');
  });
});

describe('buffering, dedupe and gaps', () => {
  it('buffers realtime events during sync and replays them after, de-duplicated by seq', async () => {
    server.addConv('c1', 5);
    mk();
    await connect();
    await client.loadLatest('c1');
    transports[0].serverClose();
    await vi.advanceTimersByTimeAsync(2000);
    // new connection: message 6 is posted before sync and also pushed as a realtime event during sync
    const m6 = server.post('c1');
    server.hang = null;
    transports[1].hello();
    transports[1].push('message.created', { message: m6 });          // arrives while syncing
    transports[1].push('message.created', { message: m6 });          // duplicate
    await vi.advanceTimersByTimeAsync(10);
    expect(st().status).toBe('ready');
    const seqs = st().streams.c1.messages.map((m) => m.seq);
    expect(seqs).toEqual([1, 2, 3, 4, 5, 6]);
  });

  it('realtime messages are not applied before ready', async () => {
    server.addConv('c1', 2);
    mk();
    await connect();
    await client.loadLatest('c1');
    server.hang = '/sync/conversations';
    transports[0].serverClose();
    await vi.advanceTimersByTimeAsync(2000);
    transports[1].hello();
    await vi.advanceTimersByTimeAsync(10);
    const m3 = server.post('c1');
    transports[1].push('message.created', { message: m3 });
    await vi.advanceTimersByTimeAsync(10);
    expect(maxSeq(st().streams.c1)).toBe(2); // still buffered
  });

  it('ignores a duplicate message.created (same stream and seq)', async () => {
    server.addConv('c1', 2);
    mk();
    await connect();
    await client.loadLatest('c1');
    const m3 = server.post('c1');
    transports[0].push('message.created', { message: m3 });
    transports[0].push('message.created', { message: m3 });
    await vi.advanceTimersByTimeAsync(10);
    expect(st().streams.c1.messages.filter((m) => m.seq === 3)).toHaveLength(1);
    expect(st().conversations.c1.membership!.unread_count).toBe(3); // 2 initial + one, not two
  });

  it('detects a seq gap and fetches only the missing range', async () => {
    server.addConv('c1', 3);
    mk();
    await connect();
    await client.loadLatest('c1');
    server.post('c1'); server.post('c1'); const m6 = server.post('c1'); // 4,5,6 exist; only 6 is pushed
    server.calls.length = 0;
    transports[0].push('message.created', { message: m6 });
    await vi.advanceTimersByTimeAsync(10);
    expect(st().streams.c1.messages.map((m) => m.seq)).toEqual([1, 2, 3, 4, 5, 6]);
    const fetches = server.calls.filter((c) => c.path.endsWith('/messages'));
    expect(fetches).toHaveLength(1);
    expect(fetches[0].query).toMatchObject({ after_seq: '3', before_seq: '6' });
  });

  it('applies updates by event_version: stale ignored, gap triggers an events pull', async () => {
    server.addConv('c1', 3);
    mk();
    await connect();
    await client.loadLatest('c1');
    const e1 = server.edit('c1', 1, 'one');
    transports[0].push('message.updated', { message: e1, stream_id: 'c1', event_version: 1 });
    await vi.advanceTimersByTimeAsync(10);
    expect(st().streams.c1.messages[0].body).toBe('one');
    // stale replay
    transports[0].push('message.updated', { message: { ...e1, body: 'STALE' }, stream_id: 'c1', event_version: 1 });
    await vi.advanceTimersByTimeAsync(10);
    expect(st().streams.c1.messages[0].body).toBe('one');
    // version 2 is missed, version 3 arrives -> pull events
    server.edit('c1', 2, 'two');
    const e3 = server.edit('c1', 3, 'three');
    server.calls.length = 0;
    transports[0].push('message.updated', { message: e3, stream_id: 'c1', event_version: 3 });
    await vi.advanceTimersByTimeAsync(10);
    expect(server.calls.some((c) => c.path.endsWith('/events') && c.query.after_version === '1')).toBe(true);
    expect(st().streams.c1.messages.map((m) => m.body)).toEqual(['one', 'two', 'three']);
    expect(st().streams.c1.eventVersion).toBe(3);
  });

  it('reaction.changed sets the count from the server and only flips "me" for my own action', async () => {
    server.addConv('c1', 1);
    mk();
    await connect();
    await client.loadLatest('c1');
    const base = server.convs.get('c1')!.messages[0];
    const send = (v: number, user: string, op: string, count: number) =>
      transports[0].push('reaction.changed', { message_id: base.id, conversation_id: 'c1', stream_id: 'c1', event_version: v, emoji: '👍', user_id: user, op, count });
    send(1, 'u-x', 'add', 1);
    send(2, ME, 'add', 2);
    send(3, 'u-x', 'remove', 1);
    await vi.advanceTimersByTimeAsync(10);
    expect(st().streams.c1.messages[0].reactions).toEqual([{ emoji: '👍', count: 1, me: true }]);
  });
});

describe('catch-up after reconnect', () => {
  it('fetches newer messages after the local max seq and pulls events', async () => {
    server.addConv('c1', 5);
    mk();
    await connect();
    await client.loadLatest('c1');
    transports[0].serverClose();
    server.post('c1'); server.post('c1'); server.edit('c1', 2, 'edited-offline');
    server.calls.length = 0;
    await vi.advanceTimersByTimeAsync(2000);
    transports[1].hello();
    await vi.advanceTimersByTimeAsync(10);
    expect(st().streams.c1.messages.map((m) => m.seq)).toEqual([1, 2, 3, 4, 5, 6, 7]);
    expect(st().streams.c1.messages[1].body).toBe('edited-offline');
    const q = server.calls.find((c) => c.path.endsWith('/messages'))!.query;
    expect(q.after_seq).toBe('5');
  });

  it('never fetches a conversation the user has not opened (no cache => no catch-up)', async () => {
    server.addConv('c1', 500);
    mk();
    await connect();
    expect(server.calls.some((c) => c.path.endsWith('/messages'))).toBe(false);
    expect(st().conversations.c1.conversation.last_seq).toBe(500);
  });
});

describe('retention floor (M15-01)', () => {
  it('drops cached messages at or below the floor after a reconnect, and the conversation preview', async () => {
    server.addConv('c1', 12);
    mk();
    await connect();
    await client.loadLatest('c1');
    expect(st().streams.c1.messages.map((m) => m.seq)).toEqual([3, 4, 5, 6, 7, 8, 9, 10, 11, 12]);
    transports[0].serverClose();
    server.retain('c1', 5);
    await vi.advanceTimersByTimeAsync(2000);
    transports[1].hello();
    await vi.advanceTimersByTimeAsync(10);
    expect(st().streams.c1.messages.map((m) => m.seq)).toEqual([6, 7, 8, 9, 10, 11, 12]);
    expect(st().streams.c1.reachedStart).toBe(true); // nothing older exists any more
    // everything expired: the preview goes too
    server.retain('c1', 12);
    transports[1].push('conversation.updated', { conversation: server.convs.get('c1')!.conv });
    await tick();
    expect(st().streams.c1.messages).toEqual([]);
    expect(st().conversations.c1.last_message).toBeNull();
  });

  it('applies a floor that arrives in realtime (conversation.updated)', async () => {
    server.addConv('c1', 8);
    mk();
    await connect();
    await client.loadLatest('c1');
    server.retain('c1', 3);
    transports[0].push('conversation.updated', { conversation: server.convs.get('c1')!.conv });
    await tick();
    expect(st().streams.c1.messages.map((m) => m.seq)).toEqual([4, 5, 6, 7, 8]);
    expect(st().conversations.c1.conversation.retention_through_seq).toBe(3);
  });

  it('drops an older-context run that is entirely below the floor, so it is fetched again', async () => {
    server.addConv('c1', 60);
    mk();
    await connect();
    await client.loadAround('c1', 'c1', 10);
    expect(st().streams.c1.live).toBe(false);
    server.retain('c1', 30);
    transports[0].push('conversation.updated', { conversation: server.convs.get('c1')!.conv });
    await tick();
    expect(st().streams.c1).toBeUndefined();
  });

  it('a page from the server carries the floor and trims what the cache still holds', async () => {
    server.addConv('c1', 15);
    mk();
    await connect();
    await client.loadLatest('c1');
    server.retain('c1', 7); // no realtime event reached us
    await client.loadLatest('c1');
    expect(st().streams.c1.messages.map((m) => m.seq)).toEqual([8, 9, 10, 11, 12, 13, 14, 15]);
  });

  it('forgets a followed thread whose root was removed with its last reply', async () => {
    server.addConv('c1', 6);
    mk();
    await connect();
    const root = msg('c1', 2);
    client.store.setThread({ root_message: root, conversation_id: 'c1', thread: { reply_count: 1, last_reply_at: null, last_seq: 1, event_version: 0 },
      membership: { following: true, participated: true, last_read_seq: 0, unread_count: 0 } });
    server.retain('c1', 4);
    transports[0].push('conversation.updated', { conversation: server.convs.get('c1')!.conv });
    await vi.advanceTimersByTimeAsync(10);
    expect(server.calls.some((c) => c.path === `/api/v1/threads/${root.id}`)).toBe(true);
    expect(st().myThreads[root.id]).toBeUndefined();
  });
});

describe('threads that are not in myThreads yet', () => {
  const thread = (root: ReturnType<typeof msg>, lastSeq: number, unread: number) => ({ root_message: root, thread: { reply_count: lastSeq, last_reply_at: null, last_seq: lastSeq, event_version: 0 },
    membership: { following: true, participated: false, last_read_seq: 0, unread_count: unread } });

  it('the first reply to my message adds the thread with its unread count', async () => {
    server.addConv('c1', 3);
    mk();
    await connect();
    const root = msg('c1', 3);
    server.threads.set(root.id, thread(root, 1, 1));
    transports[0].push('message.created', { message: { ...msg('c1', 1), id: 'r1', stream_id: root.id, sender_id: 'other' } });
    await vi.advanceTimersByTimeAsync(10);
    expect(st().myThreads[root.id]?.membership.unread_count).toBe(1);
    expect(server.calls.filter((c) => c.path === `/api/v1/threads/${root.id}`)).toHaveLength(1);
  });

  it('a reply that arrives while the thread is being fetched triggers exactly one more fetch', async () => {
    server.addConv('c1', 3);
    mk();
    await connect();
    const root = msg('c1', 3);
    server.threads.set(root.id, thread(root, 1, 1));
    transports[0].push('message.created', { message: { ...msg('c1', 1), id: 'r1', stream_id: root.id, sender_id: 'other' } });
    transports[0].push('message.created', { message: { ...msg('c1', 2), id: 'r2', stream_id: root.id, sender_id: 'other' } });
    await vi.advanceTimersByTimeAsync(10); // the server still answers with one reply: the second is fetched once more
    expect(server.calls.filter((c) => c.path === `/api/v1/threads/${root.id}`)).toHaveLength(2);
    expect(st().myThreads[root.id]?.membership.unread_count).toBe(1);
  });
});

describe('local-empty boundary (never request seq -1)', () => {
  it('never sends a negative or -1 seq: empty local loads the newest page without after_seq', async () => {
    server.addConv('c1', 30);
    mk();
    await connect();
    await client.loadLatest('c1');
    const q = server.calls.filter((c) => c.path.endsWith('/messages')).map((c) => c.query);
    expect(q).toHaveLength(1);
    expect(q[0].after_seq).toBeUndefined();
    expect(st().streams.c1.messages.map((m) => m.seq)[0]).toBe(21);
    expect(st().streams.c1.reachedStart).toBe(false);
  });

  it('clamps an explicit after_seq of -1 to 0', async () => {
    server.addConv('c1', 3);
    mk();
    await connect();
    await client.fetchAfter('c1', 'c1', -1);
    const q = server.calls.filter((c) => c.path.endsWith('/messages')).map((c) => c.query);
    expect(q[0].after_seq).toBe('0');
    expect(st().streams.c1.messages).toHaveLength(3);
  });

  it('a brand-new empty conversation loads fine', async () => {
    server.addConv('c1', 0);
    mk();
    await connect();
    await client.loadLatest('c1');
    expect(st().streams.c1.messages).toEqual([]);
    expect(st().streams.c1.reachedStart).toBe(true);
  });

  it('loads older pages with before_seq until the start', async () => {
    server.addConv('c1', 25);
    mk();
    await connect();
    await client.loadLatest('c1');
    await client.loadOlder('c1');
    await client.loadOlder('c1');
    expect(st().streams.c1.messages).toHaveLength(25);
    expect(st().streams.c1.reachedStart).toBe(true);
    await client.loadOlder('c1');
    expect(server.calls.filter((c) => c.query.before_seq).length).toBe(2);
  });

  it('loadAround replaces a run it does not connect to and marks the stream as not live', async () => {
    server.addConv('c1', 100);
    mk();
    await connect();
    await client.loadLatest('c1');
    await client.loadAround('c1', 'c1', 20);
    const s = st().streams.c1;
    expect(s.messages[0].seq).toBeLessThan(20);
    expect(s.messages.at(-1)!.seq).toBeLessThan(100);
    expect(s.live).toBe(false);
    // new realtime message is not appended to an old-context run
    const m = server.post('c1');
    transports[0].push('message.created', { message: m });
    await vi.advanceTimersByTimeAsync(10);
    expect(maxSeq(st().streams.c1)).toBeLessThan(100);
    expect(st().conversations.c1.conversation.last_seq).toBe(101);
  });

  it('loadNewer fetches one page at a time after a jump and becomes live at the newest message', async () => {
    server.addConv('c1', 40);
    mk();
    await connect();
    await client.loadAround('c1', 'c1', 5);
    expect(st().streams.c1.live).toBe(false);
    const before = maxSeq(st().streams.c1);
    await client.loadNewer('c1');
    expect(maxSeq(st().streams.c1)).toBe(before + 10); // pageSize 10
    expect(st().streams.c1.live).toBe(false);
    for (let i = 0; i < 5 && !st().streams.c1.live; i++) await client.loadNewer('c1');
    expect(st().streams.c1.live).toBe(true);
    expect(maxSeq(st().streams.c1)).toBe(40);
    const calls = server.calls.filter((c) => c.query.after_seq !== undefined).length;
    await client.loadNewer('c1'); // live: nothing to do
    expect(server.calls.filter((c) => c.query.after_seq !== undefined).length).toBe(calls);
  });
});

describe('notifications', () => {
  it('emits notify only for server notify frames, never for messages fetched by catch-up', async () => {
    server.addConv('c1', 5);
    mk();
    const notes: unknown[] = [];
    client.events.on('notify', (n) => notes.push(n));
    await connect();
    await client.loadLatest('c1');
    transports[0].serverClose();
    server.post('c1'); server.post('c1', { body: 'hey @me', mentions: { user_ids: [ME], channel: false, here: false } });
    await vi.advanceTimersByTimeAsync(2000);
    transports[1].hello();
    await vi.advanceTimersByTimeAsync(10);
    expect(st().streams.c1.messages).toHaveLength(7);
    expect(notes).toEqual([]);
    transports[1].push('notify', { reason: 'mention', conversation_id: 'c1', stream_id: 'c1', message_id: 'x', seq: 8, sender_id: 'u', preview: 'p' });
    expect(notes).toHaveLength(1);
  });

  it('does not emit notify for realtime message.created itself (only notify frames do)', async () => {
    server.addConv('c1', 1);
    mk();
    const notes: unknown[] = [];
    client.events.on('notify', (n) => notes.push(n));
    await connect();
    await client.loadLatest('c1');
    transports[0].push('message.created', { message: server.post('c1') });
    await vi.advanceTimersByTimeAsync(10);
    expect(notes).toEqual([]);
  });
});

describe('unread counters', () => {
  it('bumps unread and mentions for new messages from others, not for my own', async () => {
    server.addConv('c1', 0);
    mk();
    await connect();
    await client.loadLatest('c1');
    transports[0].push('message.created', { message: server.post('c1') });
    transports[0].push('message.created', { message: server.post('c1', { mentions: { user_ids: [ME], channel: false, here: false } }) });
    transports[0].push('message.created', { message: server.post('c1', { sender_id: ME }) });
    await vi.advanceTimersByTimeAsync(10);
    const m = st().conversations.c1.membership!;
    expect(m.unread_count).toBe(2);
    expect(m.mention_count).toBe(1);
  });

  it('read.updated overwrites the local read state (mark-as-unread can lower it)', async () => {
    server.addConv('c1', 4);
    mk();
    await connect();
    transports[0].push('read.updated', { conversation_id: 'c1', last_read_seq: 1, unread_count: 3, mention_count: 0 });
    await vi.advanceTimersByTimeAsync(1);
    expect(st().conversations.c1.membership!.unread_count).toBe(3);
  });

  it('membership.changed with left removes the conversation and its cache', async () => {
    server.addConv('c1', 2);
    mk();
    await connect();
    await client.loadLatest('c1');
    transports[0].push('membership.changed', { conversation_id: 'c1', change: 'left', membership: null, change_seq: 9999 });
    await vi.advanceTimersByTimeAsync(10);
    expect(st().conversations.c1).toBeUndefined();
    expect(st().streams.c1).toBeUndefined();
  });
});

describe('sending', () => {
  it('shows the message optimistically, then replaces it when the server answers (no duplicate)', async () => {
    server.addConv('c1', 1);
    mk();
    await connect();
    await client.loadLatest('c1');
    const p = client.sendMessage({ conversationId: 'c1', body: 'hello' });
    expect(st().pending.c1).toHaveLength(1);
    expect(st().pending.c1[0].client_msg_no).toBe(p.client_msg_no);
    await vi.advanceTimersByTimeAsync(10);
    expect(st().pending.c1).toHaveLength(0);
    expect(st().streams.c1.messages.map((m) => m.body)).toEqual(['msg 1', 'hello']);
    // the realtime echo of the same message must not duplicate it
    transports[0].push('message.created', { message: server.convs.get('c1')!.messages.at(-1) });
    await vi.advanceTimersByTimeAsync(10);
    expect(st().streams.c1.messages).toHaveLength(2);
  });

  it('keeps a failed send and retries with the same client_msg_no; the server de-duplicates', async () => {
    server.addConv('c1', 1);
    server.failSend = ['network'];
    mk();
    await connect();
    await client.loadLatest('c1');
    const p = client.sendMessage({ conversationId: 'c1', body: 'later' });
    await vi.advanceTimersByTimeAsync(10);
    expect(st().pending.c1[0]).toMatchObject({ status: 'queued', error: 'NETWORK', retryable: true });
    await client.retry('c1', p.client_msg_no);
    await vi.advanceTimersByTimeAsync(10);
    expect(st().pending.c1).toHaveLength(0);
    const sends = server.calls.filter((c) => c.method === 'POST');
    expect(new Set(sends.map((c) => c.body.client_msg_no)).size).toBe(1);
    expect(sends.length).toBe(2);
    expect(server.convs.get('c1')!.messages).toHaveLength(2);
  });

  it('a non-retryable error (archived) stays failed and is not auto-resent after reconnect', async () => {
    server.addConv('c1', 1);
    server.failSend = [{ status: 409, code: 'CONVERSATION_ARCHIVED' }];
    mk();
    await connect();
    await client.loadLatest('c1');
    client.sendMessage({ conversationId: 'c1', body: 'x' });
    await vi.advanceTimersByTimeAsync(10);
    expect(st().pending.c1[0]).toMatchObject({ status: 'failed', error: 'CONVERSATION_ARCHIVED', retryable: false });
    transports[0].serverClose();
    await vi.advanceTimersByTimeAsync(2000);
    transports[1].hello();
    await vi.advanceTimersByTimeAsync(10);
    expect(server.calls.filter((c) => c.method === 'POST')).toHaveLength(1);
  });

  it('re-sends network failures automatically after the next sync reaches ready', async () => {
    server.addConv('c1', 1);
    server.failSend = ['network'];
    mk();
    await connect();
    await client.loadLatest('c1');
    client.sendMessage({ conversationId: 'c1', body: 'offline msg' });
    await vi.advanceTimersByTimeAsync(10);
    transports[0].serverClose();
    await vi.advanceTimersByTimeAsync(2000);
    transports[1].hello();
    await vi.advanceTimersByTimeAsync(50);
    expect(st().pending.c1).toHaveLength(0);
    expect(server.convs.get('c1')!.messages.map((m) => m.body)).toContain('offline msg');
  });
});

describe('outbox (offline queue)', () => {
  const posts = () => server.calls.filter((c) => c.method === 'POST');
  const memStorage = () => { const m = new Map<string, string>(); return { m, getItem: (k: string) => m.get(k) ?? null, setItem: (k: string, v: string) => void m.set(k, v), removeItem: (k: string) => void m.delete(k) }; };

  it('offline: queues every message as unsent, sends nothing more until back, then sends them in order', async () => {
    server.addConv('c1', 1);
    server.failSend = ['network'];
    mk({ outboxBackoff: { baseMs: 60000, maxMs: 60000 } });
    await connect();
    await client.loadLatest('c1');
    client.sendMessage({ conversationId: 'c1', body: 'one' });
    await vi.advanceTimersByTimeAsync(10);
    client.sendMessage({ conversationId: 'c1', body: 'two' });
    client.sendMessage({ conversationId: 'c1', body: 'three' });
    await vi.advanceTimersByTimeAsync(10);
    expect(st().pending.c1.map((p) => [p.body, p.status, p.error])).toEqual([['one', 'queued', 'NETWORK'], ['two', 'queued', null], ['three', 'queued', null]]);
    expect(posts()).toHaveLength(1); // paused after the first failure: no request storm
    transports[0].serverClose();
    await vi.advanceTimersByTimeAsync(2000);
    transports[1].hello();
    await vi.advanceTimersByTimeAsync(50);
    expect(st().pending.c1).toHaveLength(0);
    expect(server.convs.get('c1')!.messages.map((m) => m.body)).toEqual(['msg 1', 'one', 'two', 'three']);
  });

  it('weak network: a lost response is re-sent with the same client_msg_no and the server keeps one copy', async () => {
    server.addConv('c1', 1);
    server.failSend = ['lost'];
    mk({ outboxBackoff: { baseMs: 1000, maxMs: 1000 } });
    await connect();
    await client.loadLatest('c1');
    client.sendMessage({ conversationId: 'c1', body: 'once' });
    await vi.advanceTimersByTimeAsync(10);
    expect(st().pending.c1[0]).toMatchObject({ status: 'queued', error: 'NETWORK' });
    await vi.advanceTimersByTimeAsync(1100); // backoff retry, no reconnect needed
    expect(st().pending.c1).toHaveLength(0);
    expect(posts()).toHaveLength(2);
    expect(new Set(posts().map((c) => c.body.client_msg_no)).size).toBe(1);
    expect(server.convs.get('c1')!.messages.map((m) => m.body)).toEqual(['msg 1', 'once']);
    expect(st().streams.c1.messages.map((m) => m.body)).toEqual(['msg 1', 'once']);
  });

  it('retries 503 with backoff while connected; honours retry_after_s', async () => {
    server.addConv('c1', 1);
    server.failSend = [{ status: 503, code: 'UNAVAILABLE' }, { status: 503, code: 'UNAVAILABLE' }];
    mk({ outboxBackoff: { baseMs: 1000, maxMs: 30000 } });
    await connect();
    await client.loadLatest('c1');
    client.sendMessage({ conversationId: 'c1', body: 'x' });
    await vi.advanceTimersByTimeAsync(10);
    expect(posts()).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(800); // 1000 * (0.5 + 0.5/2) = 750ms
    expect(posts()).toHaveLength(2);
    await vi.advanceTimersByTimeAsync(1600); // second attempt doubles
    expect(posts()).toHaveLength(3);
    expect(st().pending.c1).toHaveLength(0);

    server.failSend = [{ status: 429, code: 'RATE_LIMITED', details: { retry_after_s: 5 } }];
    client.sendMessage({ conversationId: 'c1', body: 'y' });
    await vi.advanceTimersByTimeAsync(4900);
    expect(posts()).toHaveLength(4);
    await vi.advanceTimersByTimeAsync(200);
    expect(posts()).toHaveLength(5);
    expect(st().pending.c1).toHaveLength(0);
  });

  it('a rejected message does not block the ones after it', async () => {
    server.addConv('c1', 1);
    server.failSend = [{ status: 403, code: 'FORBIDDEN' }];
    mk();
    await connect();
    await client.loadLatest('c1');
    client.sendMessage({ conversationId: 'c1', body: 'bad' });
    client.sendMessage({ conversationId: 'c1', body: 'good' });
    await vi.advanceTimersByTimeAsync(20);
    expect(st().pending.c1.map((p) => [p.body, p.status])).toEqual([['bad', 'failed']]);
    expect(server.convs.get('c1')!.messages.map((m) => m.body)).toEqual(['msg 1', 'good']);
  });

  it('double retry clicks send one request at a time and never duplicate', async () => {
    server.addConv('c1', 1);
    server.failSend = ['network'];
    mk({ outboxBackoff: { baseMs: 60000, maxMs: 60000 } });
    await connect();
    await client.loadLatest('c1');
    const p = client.sendMessage({ conversationId: 'c1', body: 'x' });
    await vi.advanceTimersByTimeAsync(10);
    void client.retry('c1', p.client_msg_no);
    void client.retry('c1', p.client_msg_no);
    await vi.advanceTimersByTimeAsync(10);
    expect(posts()).toHaveLength(2);
    expect(server.convs.get('c1')!.messages).toHaveLength(2);
  });

  it('survives a page reload: the queue is restored, in-flight ones are re-sent, all in order, storage emptied', async () => {
    server.addConv('c1', 1);
    server.failSend = ['network'];
    const storage = memStorage();
    mk({ outbox: localStorageOutbox(ME, storage), outboxBackoff: { baseMs: 60000, maxMs: 60000 } });
    await connect();
    await client.loadLatest('c1');
    client.sendMessage({ conversationId: 'c1', body: 'a' });
    await vi.advanceTimersByTimeAsync(10);
    client.sendMessage({ conversationId: 'c1', body: 'b' });
    const saved = JSON.parse(storage.m.get(`outbox:${ME}`)!) as PendingMessage[];
    expect(saved.map((p) => p.body)).toEqual(['a', 'b']);
    client.stop();

    // "reload": a fresh client over the same storage; pretend 'b' was mid-flight
    storage.m.set(`outbox:${ME}`, JSON.stringify(saved.map((p) => (p.body === 'b' ? { ...p, status: 'sending' } : p))));
    mk({ outbox: localStorageOutbox(ME, storage) });
    expect(st().pending.c1.map((p) => [p.body, p.status])).toEqual([['a', 'queued'], ['b', 'queued']]);
    await connect();
    await vi.advanceTimersByTimeAsync(50);
    expect(server.convs.get('c1')!.messages.map((m) => m.body)).toEqual(['msg 1', 'a', 'b']);
    expect(storage.m.has(`outbox:${ME}`)).toBe(false);
  });

  it('ignores corrupt or foreign outbox data', () => {
    const storage = memStorage();
    storage.m.set(`outbox:${ME}`, '{not json');
    mk({ outbox: localStorageOutbox(ME, storage) });
    expect(st().pending).toEqual({});
    storage.m.set(`outbox:${ME}`, JSON.stringify([{ body: 'no ids' }, null, 3]));
    mk({ outbox: localStorageOutbox(ME, storage) });
    expect(st().pending).toEqual({});
  });

  it('sends nothing while stopped (signed out) and clear() wipes the stored queue', async () => {
    server.addConv('c1', 1);
    const storage = memStorage();
    const box = localStorageOutbox(ME, storage);
    mk({ outbox: box });
    client.sendMessage({ conversationId: 'c1', body: 'x' });
    await vi.advanceTimersByTimeAsync(10);
    expect(posts()).toHaveLength(0);
    expect(storage.m.has(`outbox:${ME}`)).toBe(true);
    box.clear();
    expect(storage.m.has(`outbox:${ME}`)).toBe(false);
  });
});

describe('saved messages', () => {
  it('loads the saved ids on every sync and follows saved.updated from my other devices', async () => {
    server.saved = new Set(['m-a', 'm-b']);
    mk();
    await connect();
    expect(Object.keys(st().saved.ids).sort()).toEqual(['m-a', 'm-b']);
    const v = st().saved.version;
    transports[0].push('saved.updated', { message_id: 'm-c', saved: true, done: false });
    transports[0].push('saved.updated', { message_id: 'm-a', saved: true, done: true }); // done: no longer "saved" for the label
    transports[0].push('saved.updated', { message_id: 'm-b', saved: false, done: false });
    expect(Object.keys(st().saved.ids)).toEqual(['m-c']);
    expect(st().saved.version).toBe(v + 3);
    // a reconnect replaces the set with the server's, so events missed while offline do not matter
    server.saved = new Set(['m-z']);
    transports[0].serverClose();
    await vi.advanceTimersByTimeAsync(60000);
    transports.at(-1)!.hello();
    await vi.advanceTimersByTimeAsync(10);
    expect(Object.keys(st().saved.ids)).toEqual(['m-z']);
  });

  it('keeps the reminders of saved items, from the sync and from events', async () => {
    server.saved = new Set(['m-a']);
    server.reminders = [{ message_id: 'm-a', remind_at: '2026-12-14T09:00:00Z', reminded_at: null }];
    mk();
    await connect();
    expect(st().saved.reminders).toEqual({ 'm-a': { remind_at: '2026-12-14T09:00:00Z', reminded_at: null } });
    transports[0].push('saved.updated', { message_id: 'm-a', saved: true, done: false, remind_at: '2026-12-14T09:00:00Z', reminded_at: '2026-12-14T09:00:05Z' });
    expect(st().saved.reminders['m-a'].reminded_at).toBe('2026-12-14T09:00:05Z');
    transports[0].push('saved.updated', { message_id: 'm-a', saved: true, done: true, remind_at: null, reminded_at: null });
    expect(st().saved.reminders).toEqual({});
  });

  it('a failing saved-ids request does not stop the sync', async () => {
    server.savedFails = true;
    mk();
    const errors: unknown[] = [];
    client.events.on('error', (e) => errors.push(e));
    await connect();
    expect(st().status).toBe('ready');
    expect(errors).toHaveLength(1);
  });
});

describe('forwarding', () => {
  it('reads the snapshot from meta.forward', () => {
    expect(forwardOf({ meta: null })).toBeNull();
    expect(forwardOf({ meta: { thread_root_id: 'x' } })).toBeNull();
    expect(forwardOf({ meta: { forward: { message_id: 'm1', deleted: true } } })).toEqual({ message_id: 'm1', deleted: true });
  });

  it('forwards and merges the new message into an open target stream', async () => {
    server.addConv('src', 2);
    server.addConv('dst', 1);
    mk();
    await connect();
    await client.loadLatest('dst');
    const m = await client.forward('m-src-2', 'dst', { comment: 'fyi', confirmPrivate: true });
    const call = server.calls.find((c) => c.path === '/api/v1/messages/m-src-2/forward')!;
    expect(call.body).toEqual({ conversation_id: 'dst', client_msg_no: expect.any(String), comment: 'fyi', confirm_private: true });
    expect(forwardOf(m)?.body).toBe('msg 2');
    expect(st().streams.dst.messages.map((x) => x.id)).toContain(m.id);
    expect(st().conversations.dst.conversation.last_seq).toBe(2);
  });
});

describe('drafts', () => {
  it('hands the app the server drafts after every sync, and each draft.updated frame', async () => {
    const d = { stream_id: 'c1', conversation_id: 'c1', root_message_id: null, body: 'half', updated_at: '2026-12-13T09:00:00.000Z' };
    server.drafts = [d];
    mk();
    const lists: unknown[] = [];
    const one: unknown[] = [];
    client.events.on('drafts', (x) => lists.push(x));
    client.events.on('draft', (x) => one.push(x));
    await connect();
    expect(lists).toEqual([[d]]);
    transports[0].push('draft.updated', { ...d, body: '' });
    expect(one).toEqual([{ ...d, body: '' }]);
    server.drafts = [];
    transports[0].serverClose();
    await vi.advanceTimersByTimeAsync(60000);
    transports.at(-1)!.hello();
    await vi.advanceTimersByTimeAsync(10);
    expect(lists).toEqual([[d], []]);
  });
});

describe('presence subscriptions', () => {
  it('asked for before the connection is up, they are sent once it is, and again after a reconnect', async () => {
    mk();
    client.subscribePresence(['u-a', 'u-b']);
    await connect();
    const subs = (i: number) => transports[i].sent.filter((f) => f.type === 'subscribe').map((f) => (f.data as { presence_user_ids?: string[] }).presence_user_ids ?? []);
    expect(subs(0).flat().sort()).toEqual(['u-a', 'u-b']);
    client.subscribePresence(['u-b', 'u-c']); // only the new one goes out
    expect(subs(0).at(-1)).toEqual(['u-c']);
    transports[0].serverClose();
    await vi.advanceTimersByTimeAsync(60000);
    transports.at(-1)!.hello();
    await vi.advanceTimersByTimeAsync(10);
    expect(subs(transports.length - 1).flat().sort()).toEqual(['u-a', 'u-b', 'u-c']);
  });
  it('unsubscribePresence releases a user only when every subscriber has', async () => {
    mk();
    await connect();
    const unsubs = () => transports[0].sent.filter((f) => f.type === 'unsubscribe').map((f) => (f.data as { presence_user_ids?: string[] }).presence_user_ids);
    client.subscribePresence(['u-a', 'u-b']);
    client.subscribePresence(['u-a']); // a second watcher of u-a
    client.unsubscribePresence(['u-a', 'u-b']);
    expect(unsubs()).toEqual([['u-b']]);
    client.unsubscribePresence(['u-a']);
    client.unsubscribePresence(['u-a']); // one too many: nothing to send
    expect(unsubs()).toEqual([['u-b'], ['u-a']]);
  });
});

describe('sidebar sections', () => {
  it('loads my sections in order on every sync and follows sidebar.updated', async () => {
    server.sections = [{ id: 's2', name: 'Later', position: 1 }, { id: 's1', name: 'Projects', position: 0 }];
    mk();
    await connect();
    expect(st().sections.map((s) => s.name)).toEqual(['Projects', 'Later']);
    transports[0].push('sidebar.updated', { sections: [{ id: 's1', name: 'Projects', position: 0 }] });
    expect(st().sections.map((s) => s.id)).toEqual(['s1']);
  });
});

describe('custom emoji', () => {
  it('loads the list on every sync and follows emoji.changed', async () => {
    server.emoji = [{ name: 'shipit', url: '/api/v1/emoji/shipit/image?v=a' }];
    mk();
    await connect();
    expect(st().customEmoji).toEqual({ shipit: '/api/v1/emoji/shipit/image?v=a' });
    transports[0].push('emoji.changed', { op: 'add', name: 'party', url: '/api/v1/emoji/party/image?v=b' });
    transports[0].push('emoji.changed', { op: 'remove', name: 'shipit', url: null });
    expect(st().customEmoji).toEqual({ party: '/api/v1/emoji/party/image?v=b' });
  });
});

describe('module frames', () => {
  it('hands frames of unknown types to the app at once and keeps them out of the ordered pipeline', async () => {
    mk();
    const got: unknown[] = [];
    client.events.on('frame', (x) => got.push(x));
    await connect();
    transports[0].push('call.updated', { call: { id: 'k1' } });
    expect(got).toEqual([{ type: 'call.updated', data: { call: { id: 'k1' } } }]);
    // known frames are not handed out
    transports[0].push('typing', { conversation_id: 'c1', user_id: 'u2', expires_in_ms: 5000 });
    expect(got).toHaveLength(1);
    expect(st().status).toBe('ready');
  });
});
