import { ApiError, type Draft, Emitter } from '@app/client-sdk';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { DraftStore } from '../src/lib/drafts';

function memStorage() {
  const m = new Map<string, string>();
  return {
    m,
    getItem: (k: string) => m.get(k) ?? null,
    setItem: (k: string, v: string) => void m.set(k, v),
    removeItem: (k: string) => void m.delete(k),
    key: (i: number) => [...m.keys()][i] ?? null,
    get length() { return m.size; },
  };
}
const d = (conv: string, body: string, root: string | null = null): Draft => ({ stream_id: root ?? conv, conversation_id: conv, root_message_id: root, body, updated_at: '2026-12-13T09:00:00.000Z' });

let storage: ReturnType<typeof memStorage>;
let store: DraftStore;
let events: Emitter<{ drafts: Draft[]; draft: Draft }>;
let api: { putDraft: ReturnType<typeof vi.fn>; deleteDraft: ReturnType<typeof vi.fn> };
const attach = (user = 'u1') => store.attach(api as never, { events } as never, user);

beforeEach(() => {
  vi.useFakeTimers();
  storage = memStorage();
  store = new DraftStore(() => storage);
  events = new Emitter();
  api = { putDraft: vi.fn(async () => ({})), deleteDraft: vi.fn(async () => undefined) };
});
afterEach(() => vi.useRealTimers());

describe('draft sync', () => {
  it('pushes local changes a moment after typing, the latest text only, and clears at once after a send', async () => {
    attach();
    store.write('conv:c1', 'he');
    store.write('conv:c1', 'hello');
    expect(api.putDraft).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1000);
    expect(api.putDraft).toHaveBeenCalledTimes(1);
    expect(api.putDraft).toHaveBeenCalledWith('c1', 'hello');
    expect(storage.m.has('draftDirty:conv:c1')).toBe(false);
    store.write('thread:m9', 'in a thread');
    store.write('conv:c1', '', true);
    await vi.advanceTimersByTimeAsync(0);
    expect(api.deleteDraft).toHaveBeenCalledWith('c1');
    expect(store.read('conv:c1')).toBe('');
    await vi.advanceTimersByTimeAsync(1000);
    expect(api.putDraft).toHaveBeenLastCalledWith('m9', 'in a thread');
    // editing a message keeps its draft on this device only
    store.write('edit:m1', 'fix typo');
    await vi.advanceTimersByTimeAsync(2000);
    expect(api.putDraft).toHaveBeenCalledTimes(2);
  });

  it('takes drafts from my other devices, unless this device has a change not yet sent', async () => {
    attach();
    const seen: Array<[string, string]> = [];
    store.onRemote((k, md) => seen.push([k, md]));
    events.emit('draft', d('c1', 'from the phone'));
    expect(store.read('conv:c1')).toBe('from the phone');
    expect(seen).toEqual([['conv:c1', 'from the phone']]);
    // my own echo changes nothing
    events.emit('draft', d('c1', 'from the phone'));
    expect(seen).toHaveLength(1);
    store.write('conv:c1', 'typing here');
    events.emit('draft', d('c1', 'older text from the phone'));
    expect(store.read('conv:c1')).toBe('typing here');
    await vi.advanceTimersByTimeAsync(1000);
    expect(api.putDraft).toHaveBeenLastCalledWith('c1', 'typing here');
    // sent on the phone: removed here too
    events.emit('draft', d('c1', ''));
    expect(store.read('conv:c1')).toBe('');
  });

  it('reconciles with the server list after a reconnect', async () => {
    attach();
    storage.setItem('draft:conv:gone', 'sent elsewhere');
    storage.setItem('draft:conv:offline', 'typed offline');
    storage.setItem('draftDirty:conv:offline', '1');
    storage.setItem('draft:thread:r1', 'old');
    events.emit('drafts', [d('c2', 'started on the laptop'), d('c1', 'new', 'r1')]);
    expect(store.read('conv:gone')).toBe('');
    expect(store.read('conv:c2')).toBe('started on the laptop');
    expect(store.read('thread:r1')).toBe('new');
    expect(store.read('conv:offline')).toBe('typed offline');
    await vi.advanceTimersByTimeAsync(0);
    expect(api.putDraft).toHaveBeenCalledWith('offline', 'typed offline');
    expect(storage.m.has('draftDirty:conv:offline')).toBe(false);
  });

  it('keeps a draft dirty after a network error and pushes it on the next reconcile; gives up on 404', async () => {
    attach();
    api.putDraft.mockRejectedValueOnce(new TypeError('offline'));
    store.write('conv:c1', 'x');
    await vi.advanceTimersByTimeAsync(1000);
    expect(storage.m.get('draftDirty:conv:c1')).toBe('1');
    events.emit('drafts', []);
    await vi.advanceTimersByTimeAsync(0);
    expect(api.putDraft).toHaveBeenCalledTimes(2);
    expect(store.read('conv:c1')).toBe('x');
    api.putDraft.mockRejectedValueOnce(new ApiError(404, 'NOT_FOUND', 'x', null, null));
    store.write('conv:c9', 'left that channel');
    await vi.advanceTimersByTimeAsync(1000);
    expect(storage.m.has('draftDirty:conv:c9')).toBe(false);
    expect(store.read('conv:c9')).toBe('left that channel');
  });

  it('sends drafts written before syncing existed, drops another account\'s, and clears on sign-out', async () => {
    storage.setItem('draft:conv:c1', 'from before');
    attach('u1');
    events.emit('drafts', []);
    await vi.advanceTimersByTimeAsync(0);
    expect(api.putDraft).toHaveBeenCalledWith('c1', 'from before');
    store.clearAll();
    expect(store.read('conv:c1')).toBe('');
    // someone else signs in on this computer
    storage.setItem('drafts.owner', 'u1');
    storage.setItem('draft:conv:c2', 'u1 private words');
    attach('u2');
    events.emit('drafts', []);
    await vi.advanceTimersByTimeAsync(2000);
    expect(api.putDraft).toHaveBeenCalledTimes(1);
    expect(store.read('conv:c2')).toBe('');
  });
});
