import { type CustomStatus, Store, activeStatus } from '@app/client-sdk';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { UserStatus } from '../src/components/StatusEmoji';
import { statusExpiry } from '../src/lib/status';
import { StatusDialog } from '../src/pages/app/StatusDialog';
import { Wrap, ctx } from './helpers';

const users = (profiles: Record<string, { custom_status?: CustomStatus | null }>) =>
  ({ get: (id: string) => profiles[id], ensure: () => {}, subscribe: () => () => {}, getVersion: () => 0 });

function setup(api: Record<string, unknown> = {}, profiles: Record<string, { custom_status?: CustomStatus | null }> = {}) {
  const store = new Store();
  const value = ctx('member', { me: api });
  (value as { client: unknown }).client = { store };
  (value as { users: unknown }).users = users(profiles);
  const setMe = vi.fn();
  value.setMe = setMe;
  return { store, value, setMe };
}

afterEach(() => vi.useRealTimers());

describe('custom status', () => {
  it('shows the status from the profile, then the live one from presence, and hides it when it expires', () => {
    vi.useFakeTimers({ now: new Date('2026-12-13T10:00:00Z') });
    const { store, value } = setup({}, { u1: { custom_status: { emoji: '🌴', text: 'On vacation', expires_at: null } } });
    render(<Wrap value={value}><p data-testid="name">Ana<UserStatus userId="u1" /></p></Wrap>);
    expect(screen.getByRole('img', { name: 'On vacation' })).toHaveTextContent('🌴');
    act(() => store.setPresence('u1', { status: 'online', dnd_active: false, custom_status: { emoji: '📅', text: 'In a meeting', expires_at: '2026-12-13T11:00:00Z' } }));
    expect(screen.getByRole('img', { name: 'In a meeting' })).toHaveAttribute('title', 'In a meeting');
    act(() => { vi.advanceTimersByTime(60 * 60_000 + 100); });
    expect(screen.queryByRole('img')).toBeNull();
    // presence saying "none" wins over a stale profile
    act(() => store.setPresence('u1', { status: 'online', dnd_active: false, custom_status: null }));
    expect(screen.queryByRole('img')).toBeNull();
  });

  it('sets a status from a suggestion, with its usual expiry', async () => {
    vi.useFakeTimers({ now: new Date(2026, 11, 13, 10, 0), shouldAdvanceTime: true });
    const setStatus = vi.fn(async (b: { emoji?: string; text?: string; expires_at?: string | null }) => ({ custom_status: { emoji: b.emoji!, text: b.text!, expires_at: b.expires_at ?? null } }));
    const { store, value, setMe } = setup({ setStatus });
    const onClose = vi.fn();
    render(<Wrap value={value}><StatusDialog current={null} onClose={onClose} /></Wrap>);
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
    fireEvent.click(screen.getByRole('button', { name: /In a meeting/ }));
    expect(screen.getByLabelText('Status')).toHaveValue('In a meeting');
    expect(screen.getByLabelText('Clear after')).toHaveValue('1h');
    // a suggestion is gone once there is text
    expect(screen.queryByRole('group', { name: 'Suggestions' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    await vi.waitFor(() => expect(onClose).toHaveBeenCalled());
    expect(setStatus).toHaveBeenCalledWith({ emoji: '📅', text: 'In a meeting', expires_at: new Date(2026, 11, 13, 11, 0).toISOString() });
    expect(store.getState().presence['u-me']?.custom_status?.text).toBe('In a meeting');
    expect(setMe).toHaveBeenCalledWith(expect.objectContaining({ custom_status: expect.objectContaining({ emoji: '📅' }) }));
  });

  it('edits a status keeping its end time, or clears it', async () => {
    const current = { emoji: '🤒', text: 'Out sick', expires_at: '2030-01-01T00:00:00Z' };
    const setStatus = vi.fn(async () => ({ custom_status: { ...current, text: 'Still sick' } }));
    const clearStatus = vi.fn(async () => undefined);
    const { store, value } = setup({ setStatus, clearStatus });
    const onClose = vi.fn();
    const { unmount } = render(<Wrap value={value}><StatusDialog current={current} onClose={onClose} /></Wrap>);
    expect(screen.getByRole('heading', { name: 'Edit status' })).toBeInTheDocument();
    expect(screen.getByLabelText('Clear after')).toHaveValue('keep');
    fireEvent.change(screen.getByLabelText('Status'), { target: { value: 'Still sick' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    await vi.waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
    expect(setStatus).toHaveBeenCalledWith({ emoji: '🤒', text: 'Still sick', expires_at: '2030-01-01T00:00:00Z' });
    unmount();

    render(<Wrap value={value}><StatusDialog current={current} onClose={onClose} /></Wrap>);
    fireEvent.click(screen.getByRole('button', { name: 'Clear status' }));
    await vi.waitFor(() => expect(onClose).toHaveBeenCalledTimes(2));
    expect(clearStatus).toHaveBeenCalled();
    expect(store.getState().presence['u-me']?.custom_status).toBeNull();
  });

  it('computes expiry times in local time', () => {
    const now = new Date(2026, 11, 16, 15, 30); // a Wednesday
    expect(statusExpiry('never', now)).toBeNull();
    expect(statusExpiry('30m', now)).toBe(new Date(2026, 11, 16, 16, 0).toISOString());
    expect(statusExpiry('today', now)).toBe(new Date(2026, 11, 17, 0, 0).toISOString());
    expect(statusExpiry('week', now)).toBe(new Date(2026, 11, 21, 0, 0).toISOString());
    expect(statusExpiry('week', new Date(2026, 11, 21, 9, 0))).toBe(new Date(2026, 11, 28, 0, 0).toISOString());
    expect(activeStatus({ emoji: '', text: '', expires_at: null })).toBeNull();
    expect(activeStatus({ emoji: '🌴', text: '', expires_at: '2000-01-01T00:00:00Z' })).toBeNull();
  });
});
