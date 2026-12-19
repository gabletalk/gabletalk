import type { Bot } from '@app/client-sdk';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { GuestTag } from '../src/components/GuestTag';
import { BotsPage } from '../src/pages/admin/Bots';
import { Wrap, ctx } from './helpers';

// M13-01: admins create bots, issue tokens (shown once) and revoke them.

const bot = (over: Partial<Bot> = {}): Bot => ({
  user: { id: 'b1', display_name: 'Deploy bot', kind: 'bot', status: 'active' } as Bot['user'],
  description: 'Posts deploy results', created_by: 'u-me', created_at: '2026-12-15T09:00:00Z',
  tokens: [{ id: 't1', name: 'CI', scopes: ['messages:write'], created_at: '2026-12-15T09:00:00Z', last_used_at: null, revoked_at: null }],
  ...over,
});

describe('bots admin page', () => {
  it('lists bots, issues a token with chosen scopes and shows the secret once', async () => {
    const createBotToken = vi.fn(async () => ({ token: bot().tokens[0], secret: 'bot_secret123' }));
    const api = { admin: { bots: vi.fn(async () => ({ items: [bot()] })), createBotToken } };
    render(<Wrap value={ctx('admin', api)}><BotsPage /></Wrap>);
    expect(await screen.findByText('Deploy bot')).toBeInTheDocument();
    expect(screen.getByText('Posts deploy results')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '1 active' }));
    let dialog = screen.getByRole('dialog');
    expect(within(dialog).getByText('CI')).toBeInTheDocument();
    expect(within(dialog).getByText('Send, edit and react to messages')).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole('button', { name: /Issue token/ }));
    dialog = screen.getByRole('dialog');
    const issue = within(dialog).getByRole('button', { name: 'Issue' });
    expect(issue).toBeDisabled(); // no name yet
    fireEvent.change(within(dialog).getByLabelText('Token name'), { target: { value: 'Jenkins' } });
    fireEvent.click(within(dialog).getByLabelText(/Upload files/));
    fireEvent.click(within(dialog).getByLabelText(/See its conversations/)); // on by default: turn off
    fireEvent.click(issue);
    await waitFor(() => expect(createBotToken).toHaveBeenCalledWith('b1', { name: 'Jenkins', scopes: ['messages:read', 'messages:write', 'files:write'] }));
    expect(await screen.findByText('bot_secret123')).toBeInTheDocument();
    expect(screen.getByText(/shown only once/)).toBeInTheDocument();
  });

  it('shows the empty state and creates a bot', async () => {
    const created = bot({ tokens: [] });
    const createBot = vi.fn(async () => ({ bot: created }));
    const bots = vi.fn().mockResolvedValueOnce({ items: [] }).mockResolvedValue({ items: [created] });
    render(<Wrap value={ctx('admin', { admin: { bots, createBot } })}><BotsPage /></Wrap>);
    expect(await screen.findByText('No bots yet')).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole('button', { name: /New bot/ })[0]);
    const dialog = screen.getByRole('dialog');
    fireEvent.change(within(dialog).getByLabelText('Name'), { target: { value: ' Deploy bot ' } });
    fireEvent.click(within(dialog).getByRole('button', { name: 'Create' }));
    await waitFor(() => expect(createBot).toHaveBeenCalledWith({ display_name: 'Deploy bot', description: '' }));
    // the new bot's tokens open so the admin can issue the first one
    expect(await screen.findByText('Tokens of Deploy bot')).toBeInTheDocument();
  });

  it('deactivates after confirmation and offers no new token for a deactivated bot', async () => {
    const deactivateBot = vi.fn(async () => {});
    const off = bot({ user: { ...bot().user, status: 'deactivated' } });
    const bots = vi.fn().mockResolvedValueOnce({ items: [bot()] }).mockResolvedValue({ items: [off] });
    render(<Wrap value={ctx('admin', { admin: { bots, deactivateBot } })}><BotsPage /></Wrap>);
    fireEvent.click(await screen.findByRole('button', { name: /Actions for Deploy bot/ }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Deactivate' }));
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Deactivate' }));
    await waitFor(() => expect(deactivateBot).toHaveBeenCalledWith('b1'));
    expect(await screen.findByText('Deactivated')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '1 active' }));
    expect(within(screen.getByRole('dialog')).queryByRole('button', { name: /Issue token/ })).toBeNull();
  });
});

describe('bot marker', () => {
  it('marks bot accounts, and guests as before', () => {
    render(<Wrap><GuestTag kind="bot" /><GuestTag role="guest" /><GuestTag role="member" kind="human" /></Wrap>);
    expect(screen.getByText('Bot')).toHaveClass('tag-bot');
    expect(screen.getByText('Guest')).toHaveClass('tag-guest');
  });
});

// M13-02: event subscriptions of a bot.
describe('bot event subscriptions', () => {
  const sub = { id: 's1', bot_id: 'b1', url: 'https://ci.internal/hook', event_types: ['message.created', 'mention'], enabled: true, created_by: 'u-me',
    created_at: '2026-12-15T09:00:00Z', updated_at: '2026-12-15T09:00:00Z', last_delivery: { state: 'failed', at: '2026-12-15T10:00:00Z', error: 'TIMEOUT' }, failed_last_24h: 2 };
  it('creates a subscription with chosen events, shows the secret once and reports a test event', async () => {
    const createEventSubscription = vi.fn(async () => ({ subscription: sub, secret: 'whsec_abc' }));
    const pingEventSubscription = vi.fn(async () => ({ delivered: false, status_code: 500, error: 'HTTP_500', event_id: 'e1' }));
    const eventSubscriptions = vi.fn().mockResolvedValueOnce({ items: [], event_types: [] }).mockResolvedValue({ items: [sub], event_types: [] });
    const api = { admin: { bots: vi.fn(async () => ({ items: [bot()] })), eventSubscriptions, createEventSubscription, pingEventSubscription } };
    render(<Wrap value={ctx('admin', api)}><BotsPage /></Wrap>);
    fireEvent.click(await screen.findByRole('button', { name: /Actions for Deploy bot/ }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Events' }));
    expect(await screen.findByText('No subscriptions yet.')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /New subscription/ }));
    let dialog = screen.getByRole('dialog');
    const create = within(dialog).getByRole('button', { name: 'Create' });
    expect(create).toBeDisabled(); // "https://" alone is not an address
    fireEvent.change(within(dialog).getByLabelText('Address'), { target: { value: 'https://ci.internal/hook' } });
    fireEvent.click(within(dialog).getByLabelText(/Reaction added/));
    fireEvent.click(create);
    await waitFor(() => expect(createEventSubscription).toHaveBeenCalledWith({ bot_id: 'b1', url: 'https://ci.internal/hook', event_types: ['message.created', 'mention', 'reaction.added'] }));
    expect(await screen.findByText('whsec_abc')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Done' }));
    dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByText('https://ci.internal/hook')).toBeInTheDocument();
    expect(within(dialog).getByText('2 failed in 24 h')).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole('button', { name: /Actions for https/ }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Send test event' }));
    expect(await screen.findByText('Test event not delivered: the system answered HTTP 500')).toBeInTheDocument();
  });
  it('lists deliveries with readable errors', async () => {
    const eventDeliveries = vi.fn(async () => ({ items: [
      { id: 'd1', event_id: 'e1', event_type: 'message.created', state: 'failed', attempts: 1, last_status_code: null, last_error: 'NOT_A_MEMBER', created_at: '2026-12-15T10:00:00Z', finished_at: null },
    ], next_cursor: null, has_more: false }));
    const api = { admin: { bots: vi.fn(async () => ({ items: [bot()] })), eventSubscriptions: vi.fn(async () => ({ items: [sub], event_types: [] })), eventDeliveries } };
    render(<Wrap value={ctx('admin', api)}><BotsPage /></Wrap>);
    fireEvent.click(await screen.findByRole('button', { name: /Actions for Deploy bot/ }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Events' }));
    fireEvent.click(await screen.findByRole('button', { name: /Actions for https/ }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Delivery log' }));
    expect(await screen.findByText('not sent: the bot had left the conversation')).toBeInTheDocument();
  });
});

describe('bot slash commands', () => {
  const cmd = { id: 'c1', bot_id: 'b1', name: 'deploy', description: 'Deploy a branch', usage_hint: '[branch]', url: 'https://ci.internal/cmd', enabled: true,
    created_by: 'u-me', created_at: '2026-12-15T09:00:00Z', updated_at: '2026-12-15T09:00:00Z' };
  it('creates a command, refuses built-in names and shows the secret once', async () => {
    const createSlashCommand = vi.fn(async () => ({ command: cmd, secret: 'whsec_cmd' }));
    const other = { ...cmd, id: 'c2', bot_id: 'b9', name: 'other' };
    const slashCommands = vi.fn().mockResolvedValueOnce({ items: [other], builtin: ['invite', 'topic', 'mute', 'unmute'] })
      .mockResolvedValue({ items: [other, cmd], builtin: ['invite', 'topic', 'mute', 'unmute'] });
    const api = { admin: { bots: vi.fn(async () => ({ items: [bot()] })), slashCommands, createSlashCommand } };
    render(<Wrap value={ctx('admin', api)}><BotsPage /></Wrap>);
    fireEvent.click(await screen.findByRole('button', { name: /Actions for Deploy bot/ }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Slash commands' }));
    expect(await screen.findByText('No commands yet.')).toBeInTheDocument(); // another bot's command is not listed here
    fireEvent.click(screen.getByRole('button', { name: /New command/ }));
    const dialog = screen.getByRole('dialog');
    const create = within(dialog).getByRole('button', { name: 'Create' });
    fireEvent.change(within(dialog).getByLabelText('Address'), { target: { value: 'https://ci.internal/cmd' } });
    fireEvent.change(within(dialog).getByLabelText('Command'), { target: { value: '/invite' } });
    expect(within(dialog).getByText('This command name is already in use.')).toBeInTheDocument();
    expect(create).toBeDisabled();
    fireEvent.change(within(dialog).getByLabelText('Command'), { target: { value: '/Deploy' } });
    fireEvent.change(within(dialog).getByLabelText('Description'), { target: { value: 'Deploy a branch' } });
    fireEvent.click(create);
    await waitFor(() => expect(createSlashCommand).toHaveBeenCalledWith({ bot_id: 'b1', name: 'deploy', url: 'https://ci.internal/cmd', description: 'Deploy a branch', usage_hint: '' }));
    expect(await screen.findByText('whsec_cmd')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Done' }));
    expect(await screen.findByText('/deploy')).toBeInTheDocument();
  });
});
