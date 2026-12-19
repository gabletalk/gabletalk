// Regressions from the web-client review (batch 4): stale answers must not roll local state back.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Api } from '../src/api.js';
import { RealtimeClient } from '../src/client.js';
import { MalformedFrame } from '../src/frames.js';
import { localStorageOutbox } from '../src/outbox.js';
import { Store } from '../src/store.js';
import { FakeServer, FakeTransport, ME, msg } from './fake.js';

let server: FakeServer;
let api: Api;
let transports: FakeTransport[];
let client: RealtimeClient;

const mk = (over: Partial<ConstructorParameters<typeof RealtimeClient>[0]> = {}) => {
  transports = [];
  api = server.api();
  client = new RealtimeClient({
    api, selfUserId: ME, pageSize: 10, random: () => 0.5, backoff: { baseMs: 1000, maxMs: 30000 },
    createTransport: () => { const t = new FakeTransport(); transports.push(t); return t; }, ...over,
  });
  return client;
};
async function connect() {
  client.start();
  await vi.advanceTimersByTimeAsync(0);
  transports.at(-1)!.hello();
  await vi.advanceTimersByTimeAsync(10);
}
const st = () => client.store.getState();
function deferred<T>() {
  let resolve!: (v: T) => void, reject!: (e: unknown) => void;
  const promise = new Promise<T>((a, b) => { resolve = a; reject = b; });
  return { promise, resolve, reject };
}

beforeEach(() => { vi.useFakeTimers(); server = new FakeServer(); });
afterEach(() => { client?.stop(); vi.useRealTimers(); });

describe('mergeMessages', () => {
  it('keeps a delete or a later edit over an older copy that arrives after it', () => {
    const s = new Store();
    s.mergeMessages('c', [msg('c', 1), msg('c', 2, { body: 'v2', edited_at: '2026-12-15T10:00:00Z' })]);
    s.patchMessage('c', 'm-c-1', (m) => ({ ...m, body: '', deleted_at: '2026-12-15T10:00:00Z' }));
    // a page fetched before the delete and the edit
    s.mergeMessages('c', [msg('c', 1), msg('c', 2, { body: 'v1', edited_at: '2026-12-15T09:00:00Z' })]);
    expect(s.stream('c')!.messages.map((m) => [m.body, m.deleted_at])).toEqual([['', '2026-12-15T10:00:00Z'], ['v2', null]]);
    // a newer copy still wins
    s.mergeMessages('c', [msg('c', 2, { body: 'v3', edited_at: '2026-12-15T11:00:00Z' })]);
    expect(s.stream('c')!.messages[1].body).toBe('v3');
  });
});

describe('sidebar preview (last_message)', () => {
  it('follows a delete and an edit of the last message even when the stream is not cached', async () => {
    server.addConv('d1', 2, { type: 'dm' });
    mk();
    await connect();
    expect(st().streams.d1).toBeUndefined();
    transports[0].push('message.updated', { message: { ...msg('d1', 2), body: 'edited', edited_at: '2026-12-15T10:00:00Z' }, event_version: 1 });
    await vi.advanceTimersByTimeAsync(0);
    expect(st().conversations.d1.last_message!.body).toBe('edited');
    transports[0].push('message.deleted', { stream_id: 'd1', conversation_id: 'd1', message_id: 'm-d1-2', deleted_at: '2026-12-15T11:00:00Z', event_version: 2 });
    await vi.advanceTimersByTimeAsync(0);
    expect(st().conversations.d1.last_message).toMatchObject({ body: '', deleted_at: '2026-12-15T11:00:00Z' });
  });

  it('follows my own delete', async () => {
    server.addConv('d1', 2, { type: 'dm' });
    mk();
    await connect();
    vi.spyOn(api.messages, 'delete').mockResolvedValue(undefined as never);
    await client.deleteMessage(msg('d1', 2));
    expect(st().conversations.d1.last_message).toMatchObject({ body: '' });
    expect(st().conversations.d1.last_message!.deleted_at).toBeTruthy();
  });
});

describe('markRead', () => {
  it('ignores an answer that arrives after a later one', async () => {
    server.addConv('c1', 10);
    mk();
    await connect();
    const first = deferred<{ last_read_seq: number; unread_count: number; mention_count: number }>();
    const second = deferred<{ last_read_seq: number; unread_count: number; mention_count: number }>();
    vi.spyOn(api.conversations, 'read').mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    const a = client.markRead('c1');
    transports[0].push('message.created', { message: msg('c1', 11) });
    await vi.advanceTimersByTimeAsync(0);
    const b = client.markRead('c1');
    second.resolve({ last_read_seq: 11, unread_count: 0, mention_count: 0 });
    await b;
    first.resolve({ last_read_seq: 10, unread_count: 1, mention_count: 0 });
    await a;
    expect(st().conversations.c1.membership).toMatchObject({ last_read_seq: 11, unread_count: 0 });
  });
});

describe('sending', () => {
  it('a failed gap fill after a successful send does not lose the message: it reconnects and syncs', async () => {
    server.addConv('c1', 3);
    mk();
    await connect();
    await client.loadLatest('c1');
    server.post('c1', { body: 'other' }); // seq 4: its frame has not arrived yet
    vi.spyOn(client, 'fetchAfter').mockRejectedValueOnce(new TypeError('fetch failed'));
    client.sendMessage({ conversationId: 'c1', body: 'mine' }); // seq 5
    await vi.advanceTimersByTimeAsync(10);
    expect(st().pending.c1 ?? []).toHaveLength(0);
    expect(transports).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(2000);
    transports.at(-1)!.hello();
    await vi.advanceTimersByTimeAsync(50);
    expect(st().streams.c1.messages.map((m) => m.body)).toEqual(['msg 1', 'msg 2', 'msg 3', 'other', 'mine']);
  });
});

describe('malformed frames', () => {
  it('are skipped without a reconnect; a sync fetches what an ordered one carried', async () => {
    server.addConv('c1', 3);
    mk();
    await connect();
    await client.loadLatest('c1');
    const errors: unknown[] = [];
    client.events.on('error', (e) => errors.push(e));
    transports[0].push('presence', { user_id: 42, status: 'online' }); // order-free: just dropped
    server.post('c1', { body: 'new' }); // seq 4, announced by a broken frame
    transports[0].push('message.created', { message: 'not an object' });
    await vi.advanceTimersByTimeAsync(50);
    expect(transports).toHaveLength(1);
    expect(transports[0].closed).toBe(false);
    expect(errors.filter((e) => e instanceof MalformedFrame).map((e) => (e as MalformedFrame).type)).toEqual(['presence', 'message.created']);
    expect(st().presence['42' as string]).toBeUndefined();
    expect(st().status).toBe('ready');
    expect(st().streams.c1.messages.map((m) => m.body)).toEqual(['msg 1', 'msg 2', 'msg 3', 'new']);
  });

  it('one that arrives during a sync is skipped too: the sync finishes on the same connection', async () => {
    server.addConv('c1', 3);
    mk();
    await connect();
    await client.loadLatest('c1');
    transports[0].serverClose();
    await vi.advanceTimersByTimeAsync(2000);
    const t = transports.at(-1)!;
    server.post('c1', { body: 'new' });
    t.hello(); // the sync starts; frames now wait in the buffer
    t.push('message.created', { message: 'not an object' });
    await vi.advanceTimersByTimeAsync(50);
    expect(transports).toHaveLength(2);
    expect(t.closed).toBe(false);
    expect(st().status).toBe('ready');
    expect(st().streams.c1.messages.map((m) => m.body)).toEqual(['msg 1', 'msg 2', 'msg 3', 'new']);
  });
});

describe('sign-out', () => {
  it('a send answered after sign-out cannot write the outbox back to storage', async () => {
    server.addConv('c1', 1);
    const m = new Map<string, string>();
    const storage = { getItem: (k: string) => m.get(k) ?? null, setItem: (k: string, v: string) => void m.set(k, v), removeItem: (k: string) => void m.delete(k) };
    const box = localStorageOutbox(ME, storage);
    mk({ outbox: box });
    await connect();
    const answer = deferred<never>();
    vi.spyOn(api.messages, 'send').mockReturnValueOnce(answer.promise);
    client.sendMessage({ conversationId: 'c1', body: 'secret' });
    await vi.advanceTimersByTimeAsync(10);
    client.discardOutbox();
    box.clear();
    answer.reject(Object.assign(new Error('unauthorized'), { status: 401 }));
    await vi.advanceTimersByTimeAsync(10);
    expect(m.has(`outbox:${ME}`)).toBe(false);
    expect(st().pending).toEqual({});
  });
});

describe('catch-up', () => {
  it('replaceRun keeps a newer held copy', () => {
    const s = new Store();
    s.mergeMessages('c', [msg('c', 1, { body: '', deleted_at: '2026-12-15T10:00:00Z' })]);
    s.replaceRun('c', [msg('c', 1), msg('c', 2)]);
    expect(s.stream('c')!.messages.map((m) => m.body)).toEqual(['', 'msg 2']);
  });

  it('reconnect catches up an open stream that had no messages yet', async () => {
    server.addConv('c1', 3);
    mk();
    await connect();
    client.store.patchStream('c1', { messages: [], live: true, eventVersion: 0 });
    transports[0].serverClose();
    await vi.advanceTimersByTimeAsync(2000);
    transports.at(-1)!.hello();
    await vi.advanceTimersByTimeAsync(50);
    expect(st().streams.c1.messages.map((m) => m.seq)).toEqual([1, 2, 3]);
  });
});
