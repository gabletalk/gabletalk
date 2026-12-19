import type { ConvEntry, Message } from '@app/client-sdk';
import { describe, expect, it } from 'vitest';
import { tFor } from '../src/i18n';
import { groupByDay } from '../src/lib/time';
import { nameList } from '../src/pages/app/ChannelView';
import { dmEntries, dmPreview, filterDms } from '../src/pages/app/DmsView';
import { buildRows, daySections } from '../src/pages/app/MessageList';

const tt = tFor('en');
const now = new Date('2026-12-12T12:00:00Z');

describe('groupByDay', () => {
  it('labels today and yesterday, keeps order, and puts undated items last', () => {
    const items = [
      { id: 'a', at: '2026-12-12T10:00:00Z' },
      { id: 'b', at: null },
      { id: 'c', at: '2026-12-12T08:00:00Z' },
      { id: 'd', at: '2026-12-11T09:00:00Z' },
      { id: 'e', at: '2026-12-01T09:00:00Z' },
    ];
    const g = groupByDay(items, (x) => x.at, tt, 'UTC', now);
    expect(g.map((x) => x.label)).toEqual(['Today', 'Yesterday', expect.stringContaining('December'), null]);
    expect(g[0].items.map((x) => x.id)).toEqual(['a', 'c']);
    expect(g.at(-1)!.items.map((x) => x.id)).toEqual(['b']);
  });
});

const msg = (seq: number, at: string): Message => ({ id: `m${seq}`, seq, created_at: at, sender_id: 'u1', kind: 'text', body: 'x', mentions: { user_ids: [], channel: false, here: false } } as unknown as Message);

describe('daySections', () => {
  it('starts a section at each day divider and keeps the rows of that day inside it', () => {
    const rows = buildRows([msg(1, '2026-12-11T09:00:00Z'), msg(2, '2026-12-12T09:00:00Z'), msg(3, '2026-12-12T09:01:00Z')], [], { selfId: 'me', lastReadSeq: null, tz: 'UTC', tt, now });
    const secs = daySections(rows);
    expect(secs.map((s) => s.label)).toEqual(['Yesterday', 'Today']);
    expect(secs.map((s) => s.rows.length)).toEqual([1, 2]);
  });
});

const entry = (id: string, type: string, at: string | null, last: Partial<Message> | null, extra: Record<string, unknown> = {}): ConvEntry => ({
  conversation: { id, type, name: null, participant_ids: ['me', 'u1'], last_message_at: at },
  membership: { unread_count: 0, mention_count: 0, left_at: null, ...extra },
  last_message: last as Message | null,
} as unknown as ConvEntry);

describe('DM overview', () => {
  it('lists only DMs I am in, newest first, including hidden ones', () => {
    const convs = {
      a: entry('a', 'dm', '2026-12-10T00:00:00Z', null),
      b: entry('b', 'group_dm', '2026-12-12T00:00:00Z', null, { hidden: true }),
      c: entry('c', 'public_channel', '2026-12-12T01:00:00Z', null),
      d: entry('d', 'dm', null, null),
      e: entry('e', 'dm', '2026-12-11T00:00:00Z', null, { left_at: '2026-12-11T00:00:00Z' }),
    };
    expect(dmEntries(convs).map((x) => x.conversation.id)).toEqual(['b', 'a', 'd']);
  });
  it('prefixes my own messages and describes file-only messages', () => {
    expect(dmPreview(entry('a', 'dm', null, { sender_id: 'me', body: 'hi **there**', kind: 'text', files: [] }), 'me', tt)).toBe('You: hi there');
    expect(dmPreview(entry('a', 'dm', null, { sender_id: 'u1', body: '', kind: 'text', files: [{ name: 'a.pdf', mime: 'application/pdf' }, { name: 'b.png', mime: 'image/png' }] as never }), 'me', tt)).toBe('2 files');
    expect(dmPreview(entry('a', 'dm', null, { sender_id: 'u1', body: '', kind: 'text', files: [{ name: 'IMG_1.jpg', mime: 'image/jpeg' }] as never }), 'me', tt)).toBe('Photo');
    expect(dmPreview(entry('a', 'dm', null, { sender_id: 'u1', body: '', kind: 'text', files: [{ name: 'a.jpg', mime: 'image/jpeg' }, { name: 'b.png', mime: 'image/png' }] as never }), 'me', tt)).toBe('2 photos');
    expect(dmPreview(entry('a', 'dm', null, { sender_id: 'u1', body: '', kind: 'text', files: [{ name: 'report.pdf', mime: 'application/pdf' }] as never }), 'me', tt)).toBe('File: report.pdf');
    expect(dmPreview(entry('a', 'dm', null, { sender_id: 'me', body: 'x', kind: 'text', deleted_at: '2026-12-12T00:00:00Z' }), 'me', tt)).toBe(tt('msg.deleted'));
    expect(dmPreview(entry('a', 'dm', null, null), 'me', tt)).toBe('');
  });
});

describe('DM split view', () => {
  const a = entry('a', 'dm', null, null, { unread_count: 2 });
  const b = entry('b', 'dm', null, null);
  const name = (e: ConvEntry) => (e.conversation.id === 'a' ? 'Ana' : 'Bo');
  it('filters by unread and name but keeps the open conversation', () => {
    expect(filterDms([a, b], { unreadOnly: true, needle: '', name }).map((e) => e.conversation.id)).toEqual(['a']);
    expect(filterDms([a, b], { unreadOnly: true, needle: '', openId: 'b', name }).map((e) => e.conversation.id)).toEqual(['a', 'b']);
    expect(filterDms([a, b], { unreadOnly: false, needle: ' bo', name }).map((e) => e.conversation.id)).toEqual(['b']);
  });
  it('joins names as a localized list', () => {
    expect(nameList(['Ana', 'Bo', 'Cy'], 'en')).toBe('Ana, Bo, and Cy');
    expect(nameList(['Ana'], 'en')).toBe('Ana');
  });
});

describe('mention split view', () => {
  it('opens a thread reply in its thread and other mentions at the message', async () => {
    const { mentionPath } = await import('../src/pages/app/Lists');
    const hit = (root: string | null) => ({ conversation: { id: 'c1', type: 'public_channel', name: 'g' }, message: { id: 'm', seq: 42 }, root_message_id: root }) as never;
    expect(mentionPath(hit(null))).toBe('/mentions/c1?seq=42');
    expect(mentionPath(hit('r1'))).toBe('/mentions/c1?thread=r1');
  });
});

describe('threads split view', () => {
  it('filters to unread threads but keeps the open one', async () => {
    const { filterThreads } = await import('../src/pages/app/Lists');
    const t = (id: string, unread: number) => ({ root_message: { id }, membership: { unread_count: unread } }) as never;
    const all = [t('a', 1), t('b', 0)];
    expect(filterThreads(all, false).length).toBe(2);
    expect(filterThreads(all, true).map((x: { root_message: { id: string } }) => x.root_message.id)).toEqual(['a']);
    expect(filterThreads(all, true, 'b').length).toBe(2);
  });
});

describe('search split view', () => {
  it('keeps the query and filters when opening a result, and replaces the previous target', async () => {
    const { searchPath, hitOpen } = await import('../src/pages/app/Lists');
    const hit = (root: string | null) => ({ conversation: { id: 'c1' }, message: { id: 'm', seq: 7 }, root_message_id: root }) as never;
    const sp = new URLSearchParams('q=hello&from=u1&thread=old&panel=files');
    expect(searchPath(hit(null), sp)).toBe('/search/c1?q=hello&from=u1&seq=7');
    expect(searchPath(hit('r'), sp)).toBe('/search/c1?q=hello&from=u1&thread=r');
    expect(hitOpen(hit(null), 'c1', new URLSearchParams('q=x&seq=7'))).toBe(true);
    expect(hitOpen(hit(null), 'c2', new URLSearchParams('seq=7'))).toBe(false);
  });
  it('shows a compact time: the clock today, a date otherwise', async () => {
    const { shortWhen } = await import('../src/lib/time');
    const now = new Date('2026-12-12T12:00:00Z');
    expect(shortWhen('2026-12-12T09:05:00Z', 'UTC', now)).toMatch(/09:05|9:05/);
    expect(shortWhen('2026-11-03T09:05:00Z', 'UTC', now)).not.toMatch(/9:05/);
    expect(shortWhen('2025-11-03T09:05:00Z', 'UTC', now)).toMatch(/2025/);
  });
});

describe('message toolbar', () => {
  it('offers my recent reactions first, topped up with the defaults', async () => {
    const { quickReactions, noteReaction, recentReactions } = await import('../src/lib/emoji');
    expect(quickReactions([])).toEqual(['✅', '👀', '👍']);
    expect(quickReactions(['🚀', '👍'])).toEqual(['🚀', '👍', '✅']);
    noteReaction('✅'); noteReaction('🚀'); noteReaction('✅');
    expect(recentReactions()).toEqual(['✅', '🚀']);
  });
});
