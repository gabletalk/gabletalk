import { render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { Members } from '../src/pages/admin/Members';
import { WorkspaceSettings } from '../src/pages/admin/Settings';
import AdminApp from '../src/pages/admin/AdminApp';
import { Wrap, ctx } from './helpers';

const settings = {
  name: 'Acme', logo_file_id: null, allowed_email_domains: ['acme.test'], join_by_domain: false, invite_policy: 'admins', channel_invite_scope: 'members',
  can_create_channels: 'everyone', mention_all_scope: 'everyone', mention_confirm_threshold: 50, edit_window_s: null, delete_window_s: null,
  max_upload_bytes: 104857600, group_dm_max_members: 8, default_theme: null, default_density: null, webhook_creators: 'admins',
};
const security = { require_2fa: 'off', session_ttl_s: 604800, password_policy: { min_length: 10, require_mixed_case: false, require_digit: false, require_symbol: false } };
const api = () => ({ admin: { settings: vi.fn(async () => settings), security: vi.fn(async () => security), updateSettings: vi.fn(), updateSecurity: vi.fn() } });

describe('admin permissions', () => {
  it('owner can edit owner-only settings and sees security', async () => {
    const a = api();
    render(<Wrap value={ctx('owner', a)}><WorkspaceSettings /></Wrap>);
    const domains = await screen.findByLabelText(/Allowed email domains/);
    expect(domains).toBeEnabled();
    expect(screen.getByLabelText(/Who can invite people/)).toBeEnabled();
    expect(await screen.findByLabelText('Require two-factor')).toBeEnabled();
  });
  it('admin sees owner-only settings read-only and never loads security', async () => {
    const a = api();
    render(<Wrap value={ctx('admin', a)}><WorkspaceSettings /></Wrap>);
    expect(await screen.findByLabelText(/Allowed email domains/)).toBeDisabled();
    expect(screen.getByLabelText(/Who can invite people/)).toBeDisabled();
    expect(screen.getByLabelText(/Join by email domain/)).toBeDisabled();
    // non-owner-only keys stay editable
    expect(screen.getByLabelText('Workspace name')).toBeEnabled();
    expect(screen.getByLabelText(/Who can create channels/)).toBeEnabled();
    expect(screen.getByText(/can only be viewed and changed by an owner/)).toBeInTheDocument();
    expect(a.admin.security).not.toHaveBeenCalled();
  });
  it('only owners get role selectors in the member list', async () => {
    const members = { items: [{ id: 'u2', display_name: 'Bea', email: 'bea@acme.test', role: 'member', status: 'active', created_at: '2026-01-01T00:00:00Z' }], next_cursor: null, has_more: false };
    const mk = () => ({ admin: { members: vi.fn(async () => members), invites: vi.fn(async () => ({ items: [], next_cursor: null, has_more: false })) } });
    const { unmount } = render(<Wrap value={ctx('admin', mk())}><Members /></Wrap>);
    await screen.findByText('Bea');
    expect(screen.queryByLabelText('Role of Bea')).toBeNull();
    unmount();
    render(<Wrap value={ctx('owner', mk())}><Members /></Wrap>);
    expect(await screen.findByLabelText('Role of Bea')).toBeEnabled();
  });
  it('blocks plain members from the admin area', async () => {
    render(<Wrap value={ctx('member')} path="/admin"><AdminApp /></Wrap>);
    await waitFor(() => expect(screen.getByText('Admins only')).toBeInTheDocument());
  });
});
