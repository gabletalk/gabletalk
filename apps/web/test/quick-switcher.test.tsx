import { type Conversation, type Membership, type RealtimeClient, Store } from '@app/client-sdk';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { Route, Routes, useLocation } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { QuickSwitcher } from '../src/pages/app/Dialogs';
import { Wrap, ctx } from './helpers';

const mem = { role: 'member', joined_at: 'x', left_at: null, last_read_seq: 0, notify_level: 'default', muted: false, starred: false, hidden: false, unread_count: 0, mention_count: 0 } as Membership;
const conv = (id: string, name: string): Conversation =>
  ({ id, type: 'public_channel', name, topic: null, description: null, archived_at: null, member_count: 3, last_seq: 1, event_version: 0, change_seq: 1, last_message_at: null }) as Conversation;

function Where() {
  return <span data-testid="where">{useLocation().pathname}</span>;
}

describe('quick switcher', () => {
  it('uses the server results ({ conversation, is_member }) without blank or duplicate rows', async () => {
    const store = new Store();
    store.setConv({ conversation: conv('c-design', 'design'), membership: mem, last_message: null });
    // GET /search/quick returns BrowseItem objects (openapi.yaml), not bare conversations
    const quick = vi.fn().mockResolvedValue({
      conversations: [
        { conversation: conv('c-design', 'design'), is_member: true },
        { conversation: conv('c-deploys', 'deploys'), is_member: false },
      ],
      users: [],
    });
    const value = ctx('member', { search: { quick } });
    (value as { client: unknown }).client = { store } as unknown as RealtimeClient;
    (value as { users: unknown }).users = { get: () => undefined, request: () => {}, subscribe: () => () => {}, getVersion: () => 0 };
    render(
      <Wrap value={value}>
        <QuickSwitcher onClose={() => {}} />
        <Routes><Route path="*" element={<Where />} /></Routes>
      </Wrap>,
    );
    fireEvent.change(screen.getByRole('combobox'), { target: { value: 'de' } });
    await waitFor(() => expect(quick).toHaveBeenCalled());
    await screen.findByRole('option', { name: /deploys/ });
    const labels = screen.getAllByRole('option').map((o) => o.textContent);
    expect(labels).toEqual(['design', 'deploysChannel']);
    fireEvent.click(screen.getByRole('option', { name: /deploys/ }));
    expect(screen.getByTestId('where').textContent).toBe('/c/c-deploys');
  });
});
