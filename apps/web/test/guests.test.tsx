import { type Conversation, type Membership, type RealtimeClient, Store, canCreateChannels } from '@app/client-sdk';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { GuestTag } from '../src/components/GuestTag';
import { Members } from '../src/pages/admin/Members';
import { WorkspaceSettings } from '../src/pages/admin/Settings';
import { NewConversationDialog } from '../src/pages/app/Dialogs';
import { Wrap, ctx } from './helpers';

// M14-01: the web client only hides what the server already refuses; these tests
// keep the UI from offering guests (or admins inviting guests) dead-end actions.

describe('GuestTag', () => {
  it('marks guest accounts only', () => {
    const { rerender } = render(<Wrap><GuestTag role="guest" /></Wrap>);
    expect(screen.getByText('Guest')).toHaveAttribute('title', expect.stringMatching(/outside account/));
    rerender(<Wrap><GuestTag role="member" /></Wrap>);
    expect(screen.queryByText('Guest')).toBeNull();
    rerender(<Wrap><GuestTag /></Wrap>);
    expect(screen.queryByText('Guest')).toBeNull();
  });
});

describe('canCreateChannels', () => {
  it('reads the workspace policy, and never lets a guest create channels', () => {
    expect(canCreateChannels('everyone', 'member')).toBe(true);
    expect(canCreateChannels('admins', 'member')).toBe(false); // the string used to be treated as truthy
    expect(canCreateChannels('admins', 'admin')).toBe(true);
    expect(canCreateChannels(true, 'member')).toBe(true);
    expect(canCreateChannels(false, 'owner')).toBe(false);
    for (const p of ['everyone', 'admins', true, undefined] as const) expect(canCreateChannels(p, 'guest')).toBe(false);
  });
});

const baseSettings = {
  name: 'Acme', logo_file_id: null, allowed_email_domains: [], join_by_domain: false, invite_policy: 'admins', channel_invite_scope: 'members',
  can_create_channels: 'everyone', mention_all_scope: 'everyone', mention_confirm_threshold: 50, edit_window_s: null, delete_window_s: null,
  max_upload_bytes: 104857600, group_dm_max_members: 8, default_theme: null, default_density: null, webhook_creators: 'admins', guest_accounts: false,
};
const security = { require_2fa: 'off', session_ttl_s: 604800, password_policy: { min_length: 10, require_mixed_case: false, require_digit: false, require_symbol: false } };

describe('guest accounts setting', () => {
  it('is owner-only', async () => {
    const api = () => ({ admin: { settings: vi.fn(async () => baseSettings), security: vi.fn(async () => security), updateSettings: vi.fn(), updateSecurity: vi.fn() } });
    const { unmount } = render(<Wrap value={ctx('owner', api())}><WorkspaceSettings /></Wrap>);
    expect(await screen.findByLabelText(/Allow guest accounts/)).toBeEnabled();
    unmount();
    render(<Wrap value={ctx('admin', api())}><WorkspaceSettings /></Wrap>);
    expect(await screen.findByLabelText(/Allow guest accounts/)).toBeDisabled();
  });
});

const mem = { role: 'member', joined_at: 'x', left_at: null, last_read_seq: 0, notify_level: 'default', muted: false, starred: false, hidden: false, unread_count: 0, mention_count: 0 } as Membership;
const conv = (id: string, type: Conversation['type'], name: string | null) =>
  ({ id, type, name, topic: null, description: null, archived_at: null, member_count: 3, last_seq: 1, event_version: 0, change_seq: 1, last_message_at: null }) as Conversation;

function inviteSetup(guestsOn: boolean, as: 'admin' | 'owner' = 'admin') {
  const store = new Store();
  store.setConv({ conversation: conv('c-pub', 'public_channel', 'general'), membership: mem, last_message: null });
  store.setConv({ conversation: conv('c-priv', 'private_channel', 'deal-room'), membership: mem, last_message: null });
  store.setConv({ conversation: conv('c-dm', 'dm', null), membership: mem, last_message: null });
  store.setConv({ conversation: conv('c-out', 'private_channel', 'not-mine'), membership: null, last_message: null });
  const admin = {
    members: vi.fn(async () => ({ items: [], next_cursor: null, has_more: false })),
    invites: vi.fn(async () => ({ items: [], next_cursor: null, has_more: false })),
    dashboard: vi.fn(async () => ({ email: { configured: false } })),
    settings: vi.fn(async () => ({ ...baseSettings, guest_accounts: guestsOn })),
    createInvite: vi.fn(async () => ({ url: 'https://x.test/invite/abc' })),
    inviteByEmail: vi.fn(async () => ({})),
  };
  const value = ctx(as, { admin });
  (value as { client: unknown }).client = { store } as unknown as RealtimeClient;
  render(<Wrap value={value}><Members /></Wrap>);
  fireEvent.click(screen.getByRole('button', { name: /Invite/ }));
  return admin;
}

describe('invite dialog', () => {
  it('does not offer the guest role while guest accounts are off', async () => {
    const admin = inviteSetup(false);
    await waitFor(() => expect(admin.settings).toHaveBeenCalled());
    const role = within(screen.getByRole('dialog')).getByRole('combobox', { name: 'Role' });
    expect([...(role as HTMLSelectElement).options].map((o) => o.value)).toEqual(['member']);
  });

  it('never offers the owner role (the server refuses it)', async () => {
    inviteSetup(true, 'owner');
    const role = within(screen.getByRole('dialog')).getByRole('combobox', { name: 'Role' });
    await waitFor(() => expect([...(role as HTMLSelectElement).options].map((o) => o.value)).toEqual(['member', 'admin', 'guest']));
  });

  it('lists only channels the admin belongs to, and a guest link needs an email and a channel', async () => {
    const admin = inviteSetup(true);
    const role = within(screen.getByRole('dialog')).getByRole('combobox', { name: 'Role' });
    await waitFor(() => expect([...(role as HTMLSelectElement).options].map((o) => o.value)).toContain('guest'));
    // link mode (no SMTP configured)
    await waitFor(() => expect(screen.getByRole('tab', { name: /link/i })).toHaveAttribute('aria-selected', 'true'));
    expect(screen.getByLabelText(/general/)).toBeInTheDocument();
    expect(screen.getByLabelText(/deal-room/)).toBeInTheDocument();
    expect(screen.queryByLabelText(/not-mine/)).toBeNull();
    expect(screen.getAllByRole('checkbox')).toHaveLength(2); // no DM, no channel the admin isn't in

    fireEvent.change(role, { target: { value: 'guest' } });
    const create = screen.getByRole('button', { name: /Create link/ });
    expect(screen.queryByLabelText(/Max uses/)).toBeNull();
    expect(create).toBeDisabled();
    fireEvent.change(screen.getByLabelText(/Guest's email/), { target: { value: 'pat@client.test' } });
    expect(create).toBeDisabled(); // still needs a channel
    fireEvent.click(screen.getByLabelText(/deal-room/));
    expect(create).toBeEnabled();
    fireEvent.click(create);
    await waitFor(() => expect(admin.createInvite).toHaveBeenCalledWith(expect.objectContaining({ role: 'guest', max_uses: 1, email: 'pat@client.test', channel_ids: ['c-priv'] })));
  });
});

describe('new message dialog', () => {
  const api = { users: { list: vi.fn(async () => ({ items: [], next_cursor: null, has_more: false })) } };
  it('tells a guest DMs are one-to-one', () => {
    render(<Wrap value={ctx('guest', api)}><NewConversationDialog kind="dm" onClose={() => {}} /></Wrap>);
    expect(screen.getByText(/message one person at a time/)).toBeInTheDocument();
  });
  it('counts only the people a member picks (the limit includes the member)', () => {
    render(<Wrap value={ctx('member', api)}><NewConversationDialog kind="dm" onClose={() => {}} /></Wrap>);
    expect(screen.getByText('Pick up to 7 people.')).toBeInTheDocument(); // group_dm_max_members = 8
  });
});
