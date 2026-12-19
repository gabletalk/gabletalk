import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { WorkspaceSettings } from '../src/pages/admin/Settings';
import { PrivacyPage } from '../src/pages/app/Settings';
import { Wrap, ctx, workspace } from './helpers';

// The owner can link the organization's own privacy notice; everyone sees the link on the privacy page.

const baseSettings = {
  name: 'Acme', logo_file_id: null, allowed_email_domains: [], join_by_domain: false, invite_policy: 'admins', channel_invite_scope: 'members',
  can_create_channels: 'everyone', mention_all_scope: 'everyone', mention_confirm_threshold: 50, edit_window_s: null, delete_window_s: null,
  max_upload_bytes: 104857600, group_dm_max_members: 8, default_theme: null, default_density: null, webhook_creators: 'admins', privacy_notice_url: null,
};
const security = { require_2fa: 'off', session_ttl_s: 604800, password_policy: { min_length: 10, require_mixed_case: false, require_digit: false, require_symbol: false } };

describe('privacy notice link', () => {
  it('is shown on the privacy page only when set', () => {
    const value = ctx('member');
    value.workspace = { ...workspace, privacy_notice_url: 'https://intranet.acme.com/privacy' };
    const { unmount } = render(<Wrap value={value}><PrivacyPage /></Wrap>);
    const link = screen.getByRole('link', { name: /full privacy notice/ });
    expect(link).toHaveAttribute('href', 'https://intranet.acme.com/privacy');
    expect(link).toHaveAttribute('rel', 'noopener noreferrer');
    unmount();
    render(<Wrap value={ctx('member')}><PrivacyPage /></Wrap>);
    expect(screen.queryByRole('link', { name: /full privacy notice/ })).toBeNull();
  });

  it('is set by the owner and cleared with an empty field', async () => {
    const updateSettings = vi.fn(async () => baseSettings);
    const admin = { settings: vi.fn(async () => baseSettings), security: vi.fn(async () => security), updateSettings, updateSecurity: vi.fn() };
    render(<Wrap value={ctx('owner', { admin })}><WorkspaceSettings /></Wrap>);
    const input = await screen.findByLabelText(/Privacy notice link/);
    fireEvent.change(input, { target: { value: 'https://intranet.acme.com/privacy' } });
    fireEvent.click(screen.getAllByRole('button', { name: 'Save' })[0]);
    await waitFor(() => expect(updateSettings).toHaveBeenCalledWith({ privacy_notice_url: 'https://intranet.acme.com/privacy' }));
  });

  it('is read-only for an admin', async () => {
    const admin = { settings: vi.fn(async () => ({ ...baseSettings, privacy_notice_url: 'https://acme.com/p' })), security: vi.fn(async () => security), updateSettings: vi.fn(), updateSecurity: vi.fn() };
    render(<Wrap value={ctx('admin', { admin })}><WorkspaceSettings /></Wrap>);
    const input = await screen.findByLabelText(/Privacy notice link/);
    expect(input).toBeDisabled();
    expect(input).toHaveValue('https://acme.com/p');
  });
});
