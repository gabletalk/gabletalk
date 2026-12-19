import { type Message, type RealtimeClient, type SavedItem, Store } from '@app/client-sdk';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { Route, Routes } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { SavedView, savedPath } from '../src/pages/app/Lists';
import { Wrap, ctx } from './helpers';

const m = (id: string, body: string, over: Partial<Message> = {}) => ({
  id, conversation_id: 'c1', stream_id: 'c1', seq: 7, created_at: '2026-12-12T09:00:00Z', sender_id: 'u1', sender_kind: 'user', kind: 'text', body,
  mentions: { user_ids: [], channel: false, here: false }, files: [], reactions: [], thread: null, edited_at: null, deleted_at: null, ...over,
} as unknown as Message);
const conv = { id: 'c1', type: 'public_channel' as const, name: 'general' };
const item = (over: Partial<SavedItem>): SavedItem => ({
  message_id: 'm1', saved_at: '2026-12-13T09:00:00Z', done_at: null, remind_at: null, reminded_at: null, message: m('m1', 'call the supplier'), conversation: conv, root_message_id: null, unavailable: null, ...over,
});

function setup(pages: Record<'open' | 'done', SavedItem[]>) {
  const store = new Store();
  const client = { store, setSaved: vi.fn().mockResolvedValue(undefined), setSavedDone: vi.fn().mockResolvedValue(undefined), setReminder: vi.fn().mockResolvedValue(undefined) };
  const saved = vi.fn(async (q: { state?: 'open' | 'done' }) => ({ items: pages[q.state ?? 'open'], next_cursor: null, has_more: false }));
  const value = ctx('member', { me: { saved } });
  (value as { client: unknown }).client = client as unknown as RealtimeClient;
  (value as { users: unknown }).users = { get: () => undefined, request: () => {}, subscribe: () => () => {}, getVersion: () => 0 };
  render(<Wrap value={value} path="/saved"><Routes><Route path="/saved" element={<SavedView />} /><Route path="/saved/:id" element={<SavedView />} /></Routes></Wrap>);
  return { store, client, saved };
}

describe('saved messages page', () => {
  it('lists in-progress items, with placeholders for messages that are gone, and acts on them', async () => {
    const { client } = setup({
      open: [
        item({}),
        item({ message_id: 'm2', message: null, unavailable: 'deleted' }),
        item({ message_id: 'm3', message: null, conversation: null, unavailable: 'no_access' }),
      ],
      done: [],
    });
    expect(await screen.findByText('call the supplier')).toBeInTheDocument();
    expect(screen.getByText('This message was deleted')).toBeInTheDocument();
    expect(screen.getByText('You can no longer see this message.')).toBeInTheDocument();
    // a readable item opens in its conversation; placeholders do not link anywhere
    expect(screen.getByRole('link', { name: /call the supplier/ })).toHaveAttribute('href', '/saved/c1?seq=7');
    expect(within(screen.getByTestId('saved-m3')).queryByRole('link')).toBeNull();

    fireEvent.click(within(screen.getByTestId('saved-m1')).getByRole('button', { name: 'Mark done' }));
    expect(client.setSavedDone).toHaveBeenCalledWith('m1', true);
    expect(await screen.findByText('Marked done.')).toBeInTheDocument();
    fireEvent.click(within(screen.getByTestId('saved-m3')).getByRole('button', { name: 'Remove from saved' }));
    expect(client.setSaved).toHaveBeenCalledWith('m3', false);
    expect(await screen.findByText('Removed from saved.')).toBeInTheDocument();
  });

  it('shows the done tab, where an item can move back', async () => {
    const { client, saved } = setup({ open: [], done: [item({ done_at: '2026-12-13T10:00:00Z' })] });
    expect(await screen.findByText('Nothing saved')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Done' }));
    expect(await screen.findByText('call the supplier')).toBeInTheDocument();
    expect(saved).toHaveBeenLastCalledWith({ state: 'done', limit: 50 });
    fireEvent.click(screen.getByRole('button', { name: 'Move back to in progress' }));
    expect(client.setSavedDone).toHaveBeenCalledWith('m1', false);
    expect(await screen.findByText('Moved back to in progress.')).toBeInTheDocument();
  });

  it('reloads when a saved item changes, here or on another device', async () => {
    const { store, saved } = setup({ open: [item({})], done: [] });
    await screen.findByText('call the supplier');
    const n = saved.mock.calls.length;
    act(() => store.setSaved('m9', true));
    await vi.waitFor(() => expect(saved.mock.calls.length).toBe(n + 1));
    expect(await screen.findByText('call the supplier')).toBeInTheDocument();
  });

  it('opens thread replies in their thread', () => {
    expect(savedPath(item({ root_message_id: 'r1' }))).toBe('/saved/c1?thread=r1');
    expect(savedPath(item({ message: null, unavailable: 'deleted' }))).toBeNull();
  });

  it('shows reminders on in-progress items and sets or cancels them from the row', async () => {
    const at = new Date(Date.now() + 3 * 3600000).toISOString();
    const { client } = setup({
      open: [
        item({ remind_at: at }),
        item({ message_id: 'm2', message: m('m2', 'send the invoice'), remind_at: at, reminded_at: at }),
        item({ message_id: 'm3', message: m('m3', 'no reminder') }),
      ],
      done: [],
    });
    await screen.findByText('call the supplier');
    expect(within(screen.getByTestId('saved-m1')).getByText(/^Reminder: /)).toBeInTheDocument();
    expect(within(screen.getByTestId('saved-m2')).getByText('Reminder due')).toBeInTheDocument();
    expect(screen.getByTestId('saved-m3').querySelector('.srow-remind')).toBeNull();

    // no reminder yet: no "Cancel"
    fireEvent.click(within(screen.getByTestId('saved-m3')).getByRole('button', { name: 'Remind me' }));
    expect(screen.queryByRole('menuitem', { name: 'Cancel reminder' })).toBeNull();
    fireEvent.click(screen.getByRole('menuitem', { name: 'In 3 hours' }));
    expect(client.setReminder).toHaveBeenCalledWith('m3', expect.stringMatching(/Z$/));
    expect(await screen.findByText(/^Reminder set: /)).toBeInTheDocument();

    fireEvent.click(within(screen.getByTestId('saved-m1')).getByRole('button', { name: 'Remind me' }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Cancel reminder' }));
    expect(client.setReminder).toHaveBeenLastCalledWith('m1', null);
    expect(await screen.findByText('Reminder cancelled.')).toBeInTheDocument();

    fireEvent.click(within(screen.getByTestId('saved-m1')).getByRole('button', { name: 'Remind me' }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Custom…' }));
    expect(screen.getByRole('dialog', { name: 'Set a reminder' })).toBeInTheDocument();
  });
});
