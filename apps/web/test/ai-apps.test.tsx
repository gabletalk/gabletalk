import { sentViaOf, type Workspace } from '@app/client-sdk';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AIAppsPage } from '../src/pages/admin/AIApps';
import { AIAppsSettings, ConnectPage, MCPNoticeBanner, MCPPrivacyNote } from '../src/pages/app/AIApps';
import { SettingsPage } from '../src/pages/app/Settings';
import { Route, Routes } from 'react-router-dom';
import { Wrap, ctx, workspace } from './helpers';

// AI apps over MCP: consent page, settings tab, notice and the admin page.

const on = (over: Partial<NonNullable<Workspace['mcp']>> = {}): Workspace =>
  ({ ...workspace, mcp: { access: 'read', conversation_scope: 'all', personal_tokens: false, enabled_at: '2026-12-21T00:00:00Z', url: 'https://chat.acme.com/mcp', ...over } }) as Workspace;

const request = {
  id: 'r1', client: { id: 'c1', client_id: 'https://app.example/client.json', kind: 'metadata', name: 'Notes AI', host: 'app.example' },
  redirect_host: '127.0.0.1:4000', localhost_only: true, scopes_requested: ['mcp:read', 'mcp:write'], scopes_granted: ['mcp:read'], conversation_scope: 'public_only',
};

afterEach(() => { localStorage.clear(); vi.restoreAllMocks(); });

describe('consent page', () => {
  it('shows who asks for what, and sends the browser back after approving', async () => {
    const approve = vi.fn(async () => ({ redirect_to: 'http://127.0.0.1:4000/cb?code=x' }));
    const assign = vi.fn();
    vi.spyOn(window, 'location', 'get').mockReturnValue({ ...window.location, assign } as Location);
    const value = ctx('member', { oauth: { request: vi.fn(async () => ({ request })), approve, deny: vi.fn() } });
    value.workspace = on();
    render(<Wrap value={value} path="/connect/authorize?request=r1"><Routes><Route path="/connect/authorize" element={<ConnectPage />} /></Routes></Wrap>);
    expect(await screen.findByText(/Notes AI wants to access Acme as you/)).toBeInTheDocument();
    // only what the owner allows: read, public channels
    expect(screen.getByText(/never direct messages or private channels/)).toBeInTheDocument();
    expect(screen.getByText(/It can only read/)).toBeInTheDocument();
    expect(screen.getByText(/runs on this computer/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Allow' }));
    await waitFor(() => expect(assign).toHaveBeenCalledWith('http://127.0.0.1:4000/cb?code=x'));
    expect(approve).toHaveBeenCalledWith('r1');
  });

  it('explains a rejected client without redirecting', () => {
    const value = ctx('member', { oauth: { request: vi.fn() } });
    value.workspace = on();
    render(<Wrap value={value} path="/connect/authorize?error=client_not_allowed"><Routes><Route path="/connect/authorize" element={<ConnectPage />} /></Routes></Wrap>);
    expect(screen.getByText(/has not allowed this AI app/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Allow' })).toBeNull();
  });
});

describe('settings tab', () => {
  it('is hidden while AI apps are off and for guests', () => {
    const { unmount } = render(<Wrap value={ctx('member')} path="/settings/profile"><Routes><Route path="/settings/:tab?" element={<SettingsPage />} /></Routes></Wrap>);
    expect(screen.queryByRole('link', { name: 'AI apps' })).toBeNull();
    unmount();
    const guest = ctx('guest');
    guest.workspace = on();
    render(<Wrap value={guest} path="/settings/profile"><Routes><Route path="/settings/:tab?" element={<SettingsPage />} /></Routes></Wrap>);
    expect(screen.queryByRole('link', { name: 'AI apps' })).toBeNull();
  });

  it('lists connected apps and disconnects one', async () => {
    const disconnect = vi.fn(async () => undefined);
    const app = { id: 'g1', client: request.client, scopes: ['mcp:read'], created_at: '2026-12-21T00:00:00Z', last_used_at: null, blocked: false };
    const value = ctx('member', { aiApps: { list: vi.fn(async () => ({ apps: [app], personal_tokens: [] })), disconnect, calls: vi.fn(async () => ({ items: [], next_cursor: null, has_more: false })) } });
    value.workspace = on();
    render(<Wrap value={value}><AIAppsSettings /></Wrap>);
    expect(screen.getByText('https://chat.acme.com/mcp')).toBeInTheDocument();
    expect(await screen.findByText('Notes AI')).toBeInTheDocument();
    expect(screen.queryByText('Personal tokens')).toBeNull(); // off unless the owner allows them
    fireEvent.click(screen.getByRole('button', { name: 'Disconnect' }));
    const dialog = await screen.findByRole('dialog');
    fireEvent.click(within(dialog).getByRole('button', { name: 'Disconnect' }));
    await waitFor(() => expect(disconnect).toHaveBeenCalledWith('g1'));
  });
});

describe('notice', () => {
  it('appears once per enablement and on the privacy page', () => {
    const value = ctx('member');
    value.workspace = on({ conversation_scope: 'public_only' });
    const { unmount } = render(<Wrap value={value}><MCPNoticeBanner /><MCPPrivacyNote /></Wrap>);
    expect(screen.getByText(/turned on AI apps/)).toBeInTheDocument();
    expect(screen.getByText(/not your conversations/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
    expect(screen.queryByText(/turned on AI apps/)).toBeNull();
    unmount();
    render(<Wrap value={value}><MCPNoticeBanner /></Wrap>);
    expect(screen.queryByText(/turned on AI apps/)).toBeNull();
  });

  it('is absent while off', () => {
    render(<Wrap value={ctx('member')}><MCPNoticeBanner /><MCPPrivacyNote /></Wrap>);
    expect(screen.queryByText(/AI apps/)).toBeNull();
  });
});

describe('sent via label', () => {
  it('reads meta.via of AI apps only', () => {
    expect(sentViaOf({ meta: { via: { kind: 'ai_app', name: 'Notes AI' } } })).toBe('Notes AI');
    expect(sentViaOf({ meta: { via: { kind: 'other', name: 'x' } } })).toBeNull();
    expect(sentViaOf({ meta: null })).toBeNull();
  });
});

describe('admin page', () => {
  const settings = { mcp_access: 'off', mcp_conversation_scope: 'all', mcp_client_registration: 'open', mcp_personal_tokens: false };
  const admin = (extra = {}) => ({
    settings: vi.fn(async () => settings), updateSettings: vi.fn(async () => settings),
    aiApps: vi.fn(async () => ({ items: [] })), aiCalls: vi.fn(async () => ({ items: [], next_cursor: null, has_more: false })), ...extra,
  });

  it('asks the owner to confirm turning AI apps on', async () => {
    const a = admin();
    render(<Wrap value={ctx('owner', { admin: a })}><AIAppsPage /></Wrap>);
    const sel = await screen.findByLabelText(/^AI apps/);
    fireEvent.change(sel, { target: { value: 'read' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Turn on' }));
    await waitFor(() => expect(a.updateSettings).toHaveBeenCalledWith({ mcp_access: 'read' }));
  });

  it('is read-only for admins', async () => {
    render(<Wrap value={ctx('admin', { admin: admin() })}><AIAppsPage /></Wrap>);
    expect(await screen.findByLabelText(/^AI apps/)).toBeDisabled();
    expect(screen.queryByRole('button', { name: 'Add app' })).toBeNull();
  });
});
