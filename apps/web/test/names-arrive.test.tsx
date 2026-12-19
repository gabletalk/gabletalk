import type { ConvEntry } from '@app/client-sdk';
import { act, render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { UserDirectory } from '../src/lib/users';
import { DmsView } from '../src/pages/app/DmsView';
import { Wrap, ctx } from './helpers';

// A list rendered before the user directory has the names must show them once they arrive
// (it used to keep "Unknown user" until something else re-rendered the row).
describe('names that arrive after the first render', () => {
  it('replace "Unknown user" in the DM list', async () => {
    let resolve!: (v: { items: unknown[] }) => void;
    const users = new UserDirectory({ users: { list: () => new Promise((r) => { resolve = r; }) } } as never);
    const dm = {
      conversation: { id: 'd1', type: 'dm', name: null, participant_ids: ['u-me', 'u-ann'], last_message_at: '2026-12-13T09:00:00Z' },
      membership: { unread_count: 0, mention_count: 0, left_at: null },
      last_message: null,
    } as unknown as ConvEntry;
    const state = { conversations: { d1: dm }, synced: true, presence: {} };
    const client = { store: { getState: () => state, subscribe: () => () => {} } };
    const value = { ...ctx('member'), users, client: client as never };
    (value.me as { timezone?: string }).timezone = 'UTC';
    render(<Wrap value={value} path="/dms"><DmsView /></Wrap>);
    expect(screen.getAllByText('Unknown user').length).toBeGreaterThan(0);
    await act(async () => { await Promise.resolve(); }); // the batch request starts on a microtask
    await act(async () => { resolve({ items: [{ id: 'u-ann', display_name: 'Ann Lee' }] }); });
    expect(screen.getAllByText('Ann Lee').length).toBeGreaterThan(0);
    expect(screen.queryByText('Unknown user')).toBeNull();
  });
});
