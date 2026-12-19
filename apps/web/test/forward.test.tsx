import { type Conversation, type ForwardSnapshot, type Membership, type Message, type RealtimeClient, Store } from '@app/client-sdk';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ForwardCard, ForwardDialog, forwardPath } from '../src/pages/app/forward';
import { MessageItem, type MessageActions } from '../src/pages/app/MessageList';
import { Wrap, ctx } from './helpers';

const mem = { role: 'member', joined_at: 'x', left_at: null, last_read_seq: 0, notify_level: 'default', muted: false, starred: false, hidden: false, unread_count: 0, mention_count: 0 } as Membership;
const conv = (id: string, type: Conversation['type'], name: string | null, over: Partial<Conversation> = {}) =>
  ({ id, type, name, topic: null, description: null, archived_at: null, member_count: 3, last_seq: 1, event_version: 0, change_seq: 1, last_message_at: '2026-12-13T09:00:00Z', ...over }) as Conversation;
const msg = (over: Partial<Message> = {}) => ({
  id: 'm1', conversation_id: 'c-priv', stream_id: 'c-priv', seq: 4, created_at: '2026-12-13T09:00:00Z', sender_id: 'u-ann', sender_kind: 'user', kind: 'text',
  body: 'the launch plan', mentions: { user_ids: [], channel: false, here: false }, files: [], reactions: [], thread: null, edited_at: null, deleted_at: null,
  ...over,
} as unknown as Message);
const snap = (over: Partial<ForwardSnapshot> = {}): ForwardSnapshot => ({
  message_id: 'm1', deleted: false, conversation_id: 'c-priv', conversation_type: 'private_channel', conversation_name: null, stream_id: 'c-priv', seq: 4,
  sender_id: 'u-ann', sender_kind: 'user', sender_name: null, body: 'the **launch** plan', created_at: '2026-12-13T09:00:00Z', ...over,
});

function setup(convs: Array<[Conversation, Membership | null]>, api: Record<string, unknown> = {}) {
  const store = new Store();
  for (const [c, m] of convs) store.setConv({ conversation: c, membership: m, last_message: null });
  const client = { store, forward: vi.fn().mockResolvedValue({}) };
  const value = ctx('member', api);
  (value as { client: unknown }).client = client as unknown as RealtimeClient;
  (value as { users: unknown }).users = { get: (id: string) => (id === 'u-ann' ? { id, display_name: 'Ann' } : undefined), request: () => {}, subscribe: () => () => {}, getVersion: () => 0 };
  return { value, client, store };
}

describe('forward snapshot', () => {
  it('links to the original only where the viewer can open it', () => {
    const { store } = setup([[conv('c-priv', 'private_channel', 'hush'), mem]]);
    const convs = store.getState().conversations;
    expect(forwardPath(snap(), convs)).toBe('/c/c-priv?seq=4');
    expect(forwardPath(snap({ conversation_id: 'c-other' }), convs)).toBeNull(); // private, not a member
    expect(forwardPath(snap({ conversation_id: 'c-pub', conversation_type: 'public_channel', stream_id: 'm-root' }), convs)).toBe('/c/c-pub?thread=m-root');
    expect(forwardPath(snap({ deleted: true }), convs)).toBeNull();
  });

  it('shows who wrote it, where, its text and files; or that the original is gone', () => {
    const { value } = setup([]);
    const files = [{ id: 'f1', name: 'plan.pdf', mime: 'application/pdf', size_bytes: 10, width: null, height: null, has_thumb: false }] as unknown as Message['files'];
    const { rerender } = render(<Wrap value={value}><ForwardCard f={snap({ conversation_type: 'public_channel', conversation_name: 'general', conversation_id: 'c-pub', stream_id: 'c-pub' })} files={files} selfId="u-me" tz="UTC" /></Wrap>);
    const card = document.querySelector('.fwd') as HTMLElement;
    expect(within(card).getByText('Forwarded message')).toBeInTheDocument();
    expect(within(card).getByText('Ann')).toBeInTheDocument();
    expect(within(card).getByText('#general')).toBeInTheDocument();
    expect(card.querySelector('.md strong')?.textContent).toBe('launch');
    expect(within(card).getByText('plan.pdf')).toBeInTheDocument();
    expect(within(card).getByRole('link', { name: 'Open original' })).toHaveAttribute('href', '/c/c-pub?seq=4');
    // a private source the viewer is not in: no link, no name
    rerender(<Wrap value={value}><ForwardCard f={snap()} files={[]} selfId="u-me" tz="UTC" /></Wrap>);
    expect(screen.queryByRole('link', { name: 'Open original' })).toBeNull();
    rerender(<Wrap value={value}><ForwardCard f={{ message_id: 'm1', deleted: true }} files={[]} selfId="u-me" tz="UTC" /></Wrap>);
    expect(screen.getByText('The original message was deleted.')).toBeInTheDocument();
    expect(screen.queryByText('Ann')).toBeNull();
  });

  it('renders inside a message under the comment, and the menu offers Forward', () => {
    const { value } = setup([]);
    const forward = vi.fn();
    const a = { react: () => {}, retry: () => {}, discard: () => {}, canReact: true, forward } as MessageActions;
    const m = msg({ id: 'm9', conversation_id: 'c-pub', stream_id: 'c-pub', sender_id: 'u-me', body: 'fyi', meta: { forward: snap() } });
    render(<Wrap value={value}><MessageItem m={m} grouped={false} selfId="u-me" tz="UTC" actions={a} highlight={false} flash={false} /></Wrap>);
    expect(screen.getByText('fyi')).toBeInTheDocument();
    expect(document.querySelector('.fwd .md')?.textContent).toContain('launch');
    fireEvent.contextMenu(document.querySelector('.msg .bd')!);
    fireEvent.click(screen.getByRole('menuitem', { name: 'Forward…' }));
    expect(forward).toHaveBeenCalledWith(m);
  });
});

describe('forward dialog', () => {
  it('lists conversations I can post in, warns about private content, and forwards with a comment', async () => {
    const { value, client } = setup([
      [conv('c-priv', 'private_channel', 'hush'), mem],
      [conv('c-pub', 'public_channel', 'general'), mem],
      [conv('c-arch', 'public_channel', 'old', { archived_at: '2026-01-01T00:00:00Z' }), mem],
      [conv('c-out', 'public_channel', 'not-mine'), null],
    ], { search: { quick: vi.fn().mockResolvedValue({ conversations: [], users: [] }) } });
    const onClose = vi.fn();
    render(<Wrap value={value}><ForwardDialog m={msg()} onClose={onClose} /></Wrap>);
    expect(screen.getByText('the launch plan')).toBeInTheDocument();
    const list = screen.getByRole('listbox', { name: 'Forward to' });
    expect(within(list).getAllByRole('option').map((o) => o.querySelector('.grow')!.textContent)).toEqual(['#hush', '#general', 'Me (you)']);
    expect(screen.getByRole('button', { name: 'Forward' })).toBeDisabled();

    // the same conversation: no warning
    fireEvent.click(within(list).getByRole('option', { name: /#hush/ }));
    expect(document.querySelector('.fwd-warn')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Remove' }));
    fireEvent.change(screen.getByPlaceholderText('Search channels and people'), { target: { value: 'gen' } });
    fireEvent.click(screen.getByRole('option', { name: /#general/ }));
    expect(document.querySelector('.fwd-warn')).toHaveTextContent('Everyone in #general will be able to see it.');

    fireEvent.change(screen.getByLabelText('Add a message (optional)'), { target: { value: '  have a look  ' } });
    fireEvent.click(screen.getByRole('button', { name: 'Forward' }));
    await waitFor(() => expect(onClose).toHaveBeenCalled());
    expect(client.forward).toHaveBeenCalledWith('m1', 'c-pub', { comment: 'have a look', confirmPrivate: true });
    expect(await screen.findByText('Forwarded to #general.')).toBeInTheDocument();
  });

  it('forwards to a person by opening a DM, and shows server errors', async () => {
    const create = vi.fn().mockResolvedValue({ conversation: { id: 'c-dm' } });
    const { value, client } = setup([[conv('c-pub', 'public_channel', 'general'), mem]], {
      search: { quick: vi.fn().mockResolvedValue({ conversations: [], users: [{ id: 'u-bo', display_name: 'Bo' }] }) },
      conversations: { create },
    });
    client.forward.mockRejectedValueOnce(Object.assign(new Error('x'), { code: 'FORWARDING_DISABLED' }));
    render(<Wrap value={value}><ForwardDialog m={msg({ conversation_id: 'c-pub', stream_id: 'c-pub' })} onClose={() => {}} /></Wrap>);
    fireEvent.change(screen.getByPlaceholderText('Search channels and people'), { target: { value: 'bo' } });
    fireEvent.click(await screen.findByRole('option', { name: /Bo/ }));
    expect(document.querySelector('.fwd-warn')).toBeNull(); // public source: nothing to confirm
    fireEvent.click(screen.getByRole('button', { name: 'Forward' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Forwarding is turned off in this workspace.');
    expect(create).toHaveBeenCalledWith({ type: 'dm', user_id: 'u-bo' });
    expect(client.forward).toHaveBeenCalledWith('m1', 'c-dm', { comment: '', confirmPrivate: false });
  });

  it('forwards to myself through a DM with myself, without the private warning', async () => {
    const create = vi.fn().mockResolvedValue({ conversation: { id: 'c-self' } });
    const { value, client } = setup([[conv('c-priv', 'private_channel', 'hush'), mem]], {
      search: { quick: vi.fn().mockResolvedValue({ conversations: [], users: [] }) }, conversations: { create },
    });
    render(<Wrap value={value}><ForwardDialog m={msg()} onClose={() => {}} /></Wrap>);
    fireEvent.change(screen.getByPlaceholderText('Search channels and people'), { target: { value: 'me' } });
    fireEvent.click(screen.getByRole('option', { name: /Me \(you\)/ }));
    expect(document.querySelector('.fwd-warn')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Forward' }));
    await waitFor(() => expect(client.forward).toHaveBeenCalledWith('m1', 'c-self', { comment: '', confirmPrivate: true }));
    expect(create).toHaveBeenCalledWith({ type: 'dm', user_id: 'u-me' });
  });

  it('lists an existing DM with myself once, by my name', () => {
    const { value } = setup([[conv('c-self', 'dm', null, { participant_ids: ['u-me'] } as Partial<Conversation>), mem]], {
      search: { quick: vi.fn().mockResolvedValue({ conversations: [], users: [] }) },
    });
    render(<Wrap value={value}><ForwardDialog m={msg()} onClose={() => {}} /></Wrap>);
    expect(screen.getAllByRole('option').map((o) => o.querySelector('.grow')!.textContent)).toEqual(['Me (you)']);
  });
});
