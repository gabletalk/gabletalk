import type { Message } from '@app/client-sdk';
import { describe, expect, it } from 'vitest';
import { tFor } from '../src/i18n';
import { buildRows } from '../src/pages/app/MessageList';

const tt = tFor('en');
const base = Date.parse('2026-12-12T09:00:00Z');
function m(seq: number, sender: string, minutes: number, over: Partial<Message> = {}): Message {
  return {
    id: `m${seq}`, conversation_id: 'c', stream_id: 'c', seq, kind: 'text', sender_id: sender, sender_kind: 'user', body: `b${seq}`, files: [],
    mentions: { user_ids: [], channel: false, here: false }, reactions: [], thread: null, edited_at: null, deleted_at: null,
    created_at: new Date(base + minutes * 60_000).toISOString(), ...over,
  } as Message;
}
const opts = { selfId: 'me', lastReadSeq: null, tz: 'UTC', tt, now: new Date(base + 3600_000) };
const kinds = (rows: ReturnType<typeof buildRows>) => rows.map((r) => (r.kind === 'msg' ? (r.grouped ? 'g' : 'm') : r.kind));

describe('message grouping', () => {
  it('groups consecutive messages from one sender within 5 minutes', () => {
    expect(kinds(buildRows([m(1, 'a', 0), m(2, 'a', 2), m(3, 'a', 4)], [], opts))).toEqual(['day', 'm', 'g', 'g']);
  });
  it('starts a new group after 5 minutes or on a sender change', () => {
    expect(kinds(buildRows([m(1, 'a', 0), m(2, 'a', 6), m(3, 'b', 7)], [], opts))).toEqual(['day', 'm', 'm', 'm']);
  });
  it('never groups system messages and breaks groups at day boundaries', () => {
    const rows = buildRows([m(1, 'a', 0), m(2, 'a', 1, { kind: 'system' }), m(3, 'a', 24 * 60)], [], opts);
    expect(kinds(rows)).toEqual(['day', 'm', 'm', 'day', 'm']);
  });
  it('puts the New divider before the first unread message from someone else', () => {
    const rows = buildRows([m(1, 'a', 0), m(2, 'me', 1), m(3, 'a', 2), m(4, 'a', 3)], [], { ...opts, lastReadSeq: 1 });
    expect(kinds(rows)).toEqual(['day', 'm', 'm', 'new', 'm', 'g']);
  });
  it('shows no New divider when everything is read', () => {
    expect(kinds(buildRows([m(1, 'a', 0)], [], { ...opts, lastReadSeq: 1 }))).not.toContain('new');
  });
});
