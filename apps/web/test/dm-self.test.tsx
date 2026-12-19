import type { ConvEntry } from '@app/client-sdk';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { Route, Routes, useParams } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { UserDirectory } from '../src/lib/users';
import { DmsView, showSelfRow } from '../src/pages/app/DmsView';
import { Wrap, ctx } from './helpers';

const dm = (id: string, participants: string[]) => ({
  conversation: { id, type: 'dm', name: null, participant_ids: participants, last_message_at: '2026-12-13T09:00:00Z' },
  membership: { unread_count: 0, mention_count: 0, left_at: null },
  last_message: null,
}) as unknown as ConvEntry;

function Opened() {
  return <div data-testid="opened">{useParams().id}</div>;
}

function setup(convs: Record<string, ConvEntry>) {
  const create = vi.fn(async () => ({ conversation: { id: 'self-dm', type: 'dm', participant_ids: [] }, membership: {} }));
  const state = { conversations: convs, synced: true, presence: {} };
  const setConv = vi.fn();
  const client = { store: { getState: () => state, subscribe: () => () => {}, setConv }, ensureConversation: vi.fn(async () => {}) };
  const users = new UserDirectory({ users: { list: async () => ({ items: [] }) } } as never);
  const value = { ...ctx('member', { conversations: { create } }), users: users as never, client: client as never };
  (value.me as { timezone?: string }).timezone = 'UTC';
  render(<Wrap value={value} path="/dms"><Routes><Route path="/dms" element={<DmsView />} /><Route path="/dms/:id" element={<Opened />} /></Routes></Wrap>);
  return { create, setConv };
}

describe('messaging myself from the DM list', () => {
  it('lists me before my own DM exists, and opening it creates it', async () => {
    const { create, setConv } = setup({ d1: dm('d1', ['u-me', 'u-ann']) });
    const row = screen.getByTestId('dm-self');
    expect(row.textContent).toContain('Me (you)');
    fireEvent.click(row.querySelector('button')!);
    await waitFor(() => expect(screen.getByTestId('opened').textContent).toBe('self-dm'));
    expect(create).toHaveBeenCalledWith({ type: 'dm', user_id: 'u-me' });
    expect(setConv).toHaveBeenCalled();
  });

  it('shows the placeholder instead of the empty state when I have no DMs', () => {
    setup({});
    expect(screen.getByTestId('dm-self')).toBeTruthy();
    expect(screen.queryByText('No direct messages')).toBeNull();
  });

  it('drops the placeholder once my own DM exists, or when the filters would hide it', () => {
    const others = [dm('d1', ['u-me', 'u-ann'])];
    const mine = [...others, dm('d2', ['u-me'])];
    const o = { unreadOnly: false, needle: '', label: 'Me (you)' };
    expect(showSelfRow(others, 'u-me', o)).toBe(true);
    expect(showSelfRow(mine, 'u-me', o)).toBe(false);
    expect(showSelfRow(others, 'u-me', { ...o, unreadOnly: true })).toBe(false);
    expect(showSelfRow(others, 'u-me', { ...o, needle: ' me ' })).toBe(true);
    expect(showSelfRow(others, 'u-me', { ...o, needle: 'ann' })).toBe(false);
  });
});
