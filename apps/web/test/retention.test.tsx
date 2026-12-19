import { ApiError, type RetentionPolicy, type RetentionSettings } from '@app/client-sdk';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import AdminApp from '../src/pages/admin/AdminApp';
import { RetentionPage } from '../src/pages/admin/Retention';
import { RetentionNote } from '../src/pages/app/ChannelSettings';
import { PrivacyPage } from '../src/pages/app/Settings';
import { AppContextProvider } from '../src/lib/app';
import { ToastProvider } from '../src/components/Toast';
import { Wrap, ctx, workspace } from './helpers';

// M15-01: message retention. Only the owner changes it; a change that deletes messages is confirmed by typing a word;
// members are told how long their conversations keep messages.

const policy = (over: Partial<RetentionPolicy> = {}): RetentionPolicy => ({
  keep_days: null, effective_at: null, pending: false, previous: null, updated_by: null, updated_at: null, ...over,
});
const settings = (over: Partial<RetentionSettings> = {}): RetentionSettings => ({ workspace: policy(), conversations: [], grace_s: 86400, max_days: 36500, ...over });
const confirmErr = new ApiError(409, 'RETENTION_CONFIRM_REQUIRED', 'confirm', { messages: 1234, files: 56, keep_days: 30, effective_at: '2026-12-15T10:00:00Z' });

describe('retention admin page', () => {
  it('asks for a typed confirmation when the server says the change deletes messages', async () => {
    const setRetention = vi.fn().mockRejectedValueOnce(confirmErr).mockResolvedValueOnce({ policy: policy({ keep_days: 30, pending: true }) });
    const retention = vi.fn().mockResolvedValue(settings());
    render(<Wrap value={ctx('owner', { admin: { retention, setRetention } })}><RetentionPage /></Wrap>);
    expect(await screen.findByText('Keep forever')).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole('button', { name: 'Change' })[0]);
    let dialog = screen.getByRole('dialog');
    fireEvent.click(within(dialog).getByLabelText('For a number of days'));
    const days = within(dialog).getByLabelText('Days') as HTMLInputElement;
    fireEvent.change(days, { target: { value: '0' } });
    expect(within(dialog).getByText('Enter a whole number from 1 to 36500.')).toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: 'Save' })).toBeDisabled();
    fireEvent.change(days, { target: { value: '30' } });
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(setRetention).toHaveBeenCalledWith(30, false));

    dialog = await screen.findByRole('dialog', { name: 'Delete messages permanently?' });
    expect(dialog.textContent).toContain('1,234');
    expect(dialog.textContent).toContain('56 files');
    const go = within(dialog).getByRole('button', { name: 'Delete permanently' });
    expect(go).toBeDisabled();
    fireEvent.change(within(dialog).getByLabelText('Type DELETE to confirm'), { target: { value: 'delete' } });
    expect(go).toBeDisabled();
    fireEvent.change(within(dialog).getByLabelText('Type DELETE to confirm'), { target: { value: 'DELETE' } });
    fireEvent.click(go);
    await waitFor(() => expect(setRetention).toHaveBeenLastCalledWith(30, true));
    await waitFor(() => expect(retention).toHaveBeenCalledTimes(2)); // reloaded
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('shows a pending change, channels with their own policy, and puts a channel back on the workspace policy', async () => {
    const retention = vi.fn().mockResolvedValue(settings({
      workspace: policy({ keep_days: 30, pending: true, effective_at: '2026-12-15T10:00:00Z', previous: { keep_days: null } }),
      conversations: [{ conversation: { id: 'c-legal', type: 'private_channel', name: 'legal' }, policy: policy({ keep_days: null, inherit: false }) }],
    }));
    const clearChannelRetention = vi.fn().mockResolvedValue({ policy: policy({ inherit: true }) });
    render(<Wrap value={ctx('owner', { admin: { retention, clearChannelRetention } })}><RetentionPage /></Wrap>);
    expect(await screen.findByText(/Changes to “Delete after 30 days” on .*Until then: “Keep forever”/)).toBeInTheDocument();
    const row = screen.getByText('🔒 legal').closest('tr')!;
    expect(within(row).getByText('Keep forever')).toBeInTheDocument();
    fireEvent.click(within(row).getByRole('button', { name: 'Use workspace policy' }));
    await waitFor(() => expect(clearChannelRetention).toHaveBeenCalledWith('c-legal', false));
    await waitFor(() => expect(retention).toHaveBeenCalledTimes(2));
  });

  it('is only in the owner’s admin navigation', async () => {
    const Loc = () => <output data-testid="loc">{useLocation().pathname}</output>;
    const api = { admin: { dashboard: vi.fn(() => new Promise(() => {})), retention: vi.fn(() => new Promise(() => {})) } };
    const mount = (role: 'admin' | 'owner') => render(
      <MemoryRouter initialEntries={['/admin/retention']}>
        <AppContextProvider value={ctx(role, api)}><ToastProvider>
          <Routes><Route path="admin/*" element={<AdminApp />} /></Routes><Loc />
        </ToastProvider></AppContextProvider>
      </MemoryRouter>,
    );
    const admin = mount('admin');
    expect(screen.queryByRole('link', { name: 'Message retention' })).toBeNull();
    await waitFor(() => expect(screen.getByTestId('loc').textContent).toBe('/admin/dashboard'));
    admin.unmount();
    mount('owner');
    expect(screen.getByRole('link', { name: 'Message retention' })).toBeInTheDocument();
    expect(screen.getByTestId('loc').textContent).toBe('/admin/retention');
  });
});

describe('what members are told', () => {
  const note = (retention: unknown) => {
    const get = vi.fn().mockResolvedValue({ conversation: {}, membership: null, retention });
    return render(<Wrap value={ctx('member', { conversations: { get } })}><RetentionNote conversationId="c1" /></Wrap>);
  };
  it('says how long a conversation keeps messages, and what is about to change', async () => {
    note({ keep_days: 30, source: 'workspace', upcoming: null });
    expect(await screen.findByText('Messages here are deleted permanently 30 days after they are sent.')).toBeInTheDocument();
  });
  it('announces a shorter period before it applies', async () => {
    note({ keep_days: null, source: 'workspace', upcoming: { keep_days: 7, effective_at: '2026-12-15T10:00:00Z' } });
    expect(await screen.findByText(/^From .*, messages here will be deleted permanently 7 days after they are sent\.$/)).toBeInTheDocument();
  });
  it('shows nothing while messages are kept forever', async () => {
    const { container } = note({ keep_days: null, source: 'workspace', upcoming: null });
    await waitFor(() => expect(container.textContent).toBe(''));
  });
  it('the privacy page states the workspace policy', () => {
    const value = ctx('member');
    value.workspace = { ...workspace, policies: { ...workspace.policies, retention_days: 90 } };
    render(<Wrap value={value}><PrivacyPage /></Wrap>);
    expect(screen.getByText(/Messages are deleted permanently 90 days after they are sent/)).toBeInTheDocument();
  });
});
