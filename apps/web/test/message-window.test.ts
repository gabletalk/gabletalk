import type { Message } from '@app/client-sdk';
import { describe, expect, it } from 'vitest';
import { tFor } from '../src/i18n';
import { type Row, TAIL, WIN_INITIAL, WIN_MAX, WIN_STEP, buildRows, revealDown, revealUp, windowAround, windowRange, windowRows } from '../src/pages/app/MessageList';

const tt = tFor('en');
// 1000 messages over 10 days (100 per day)
const msgs: Message[] = Array.from({ length: 1000 }, (_, i) => ({
  id: `m${i + 1}`, seq: i + 1, created_at: new Date(Date.UTC(2026, 11, 1 + Math.floor(i / 100), 8, i % 100)).toISOString(),
  sender_id: i % 2 ? 'u1' : 'u2', kind: 'text', body: 'x', mentions: { user_ids: [], channel: false, here: false },
} as unknown as Message));
const rows: Row[] = buildRows(msgs, [], { selfId: 'me', lastReadSeq: null, tz: 'UTC', tt });

describe('message list window', () => {
  it('starts with the newest WIN_INITIAL rows and follows new rows', () => {
    const r = windowRange(rows, TAIL);
    expect(r.e).toBe(rows.length);
    expect(r.e - r.s).toBe(WIN_INITIAL);
    const more = buildRows([...msgs, { ...msgs[999], id: 'm1001', seq: 1001 }], [], { selfId: 'me', lastReadSeq: null, tz: 'UTC', tt });
    expect(windowRange(more, TAIL).e).toBe(more.length);
  });

  it('a window that starts mid-day gets that day divider in front', () => {
    const shown = windowRows(rows, TAIL);
    expect(shown[0].kind).toBe('day');
    expect(shown.length).toBeLessThanOrEqual(WIN_INITIAL + 1);
  });

  it('scrolling up reveals WIN_STEP older rows and trims the newest side beyond WIN_MAX', () => {
    let w = TAIL;
    w = revealUp(rows, w);
    expect(windowRange(rows, w).e - windowRange(rows, w).s).toBe(WIN_INITIAL + WIN_STEP);
    for (let i = 0; i < 10; i++) w = revealUp(rows, w);
    const r = windowRange(rows, w);
    expect(r.e - r.s).toBe(WIN_MAX);
    expect(w.end).not.toBeNull(); // no longer following the newest row
  });

  it('scrolling back down returns to following the newest row', () => {
    let w = TAIL;
    for (let i = 0; i < 10; i++) w = revealUp(rows, w);
    for (let i = 0; i < 30 && w.end !== null; i++) w = revealDown(rows, w);
    expect(w.end).toBeNull();
    expect(windowRange(rows, w).e).toBe(rows.length);
    expect(windowRange(rows, w).e - windowRange(rows, w).s).toBeLessThanOrEqual(WIN_MAX);
  });

  it('the window is kept by key, so prepending older messages does not move it', () => {
    const w = revealUp(rows, TAIL);
    const firstKey = windowRows(rows, w).find((r) => r.kind === 'msg')!.key;
    const older = Array.from({ length: 50 }, (_, i) => ({ ...msgs[0], id: `o${i}`, seq: -100 + i, created_at: '2026-11-30T08:00:00Z' }));
    const grown = buildRows([...older, ...msgs], [], { selfId: 'me', lastReadSeq: null, tz: 'UTC', tt });
    expect(windowRows(grown, w).find((r) => r.kind === 'msg')!.key).toBe(firstKey);
  });

  it('a window that follows the newest row never exceeds WIN_MAX, however many rows arrive', () => {
    const w = { start: rows[0].key, end: null };
    const r = windowRange(rows, w);
    expect(r.e).toBe(rows.length);
    expect(r.e - r.s).toBe(WIN_MAX);
  });

  it('jumping to a message centres the window on it', () => {
    const w = windowAround(rows, 'm300');
    const keys = windowRows(rows, w).map((r) => r.key);
    expect(keys).toContain('m300');
    expect(keys.length).toBeLessThanOrEqual(WIN_INITIAL + 1);
    expect(windowAround(rows, 'm999').end).toBeNull(); // near the end: follow the newest row
    expect(windowAround(rows, 'missing')).toEqual(TAIL);
  });

  it('a missing key (message deleted from the cache) falls back instead of rendering nothing', () => {
    expect(windowRows(rows, { start: 'gone', end: 'gone-too' }).length).toBeGreaterThan(0);
  });
});
