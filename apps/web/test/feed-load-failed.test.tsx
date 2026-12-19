import type { Message } from '@app/client-sdk';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { MessageList } from '../src/pages/app/MessageList';
import { Wrap, ctx } from './helpers';

const msg = (seq: number): Message => ({
  id: `m${seq}`, seq, created_at: '2026-12-12T09:00:00Z', sender_id: 'u1', sender_kind: 'user', kind: 'text', body: `message ${seq}`,
  mentions: { user_ids: [], channel: false, here: false }, files: [], reactions: [],
} as unknown as Message);

// DESIGN_SYSTEM §8: a page of the feed that fails to load shows a row with Retry, and
// scrolling does not keep asking the server until the user retries.
describe('feed page load failure', () => {
  it('shows Retry for a failed older page and does not reload on every scroll', async () => {
    const value = ctx('member');
    (value as { users: unknown }).users = { get: () => undefined, request: () => {}, subscribe: () => () => {}, getVersion: () => 0 };
    const onLoadOlder = vi.fn().mockRejectedValueOnce(new Error('boom')).mockResolvedValue(undefined);
    render(
      <Wrap value={value}>
        <MessageList scrollKey="c1" messages={[msg(1), msg(2), msg(3)]} pending={[]} selfId="u-me" tz="UTC" lastReadSeq={null}
          reachedStart={false} live loading={false} actions={null} onLoadOlder={onLoadOlder} />
      </Wrap>,
    );
    const feed = screen.getByRole('log');
    fireEvent.scroll(feed);
    expect(await screen.findByRole('alert')).toHaveTextContent("Couldn't load these messages.");
    expect(onLoadOlder).toHaveBeenCalledTimes(1);

    fireEvent.scroll(feed);
    fireEvent.scroll(feed);
    expect(onLoadOlder).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(onLoadOlder).toHaveBeenCalledTimes(2);
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
  });
});

describe('admin table states', () => {
  it('keeps loaded rows under an error bar, and shows only the error when nothing loaded', async () => {
    const { ListState } = await import('../src/pages/admin/kit');
    const retry = vi.fn();
    const { rerender } = render(<Wrap><ListState loading={false} error={new Error('x')} reload={retry} count={2} empty={null}><p>row one</p></ListState></Wrap>);
    expect(screen.getByRole('alert')).toBeInTheDocument();
    expect(screen.getByText('row one')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(retry).toHaveBeenCalledTimes(1);
    rerender(<Wrap><ListState loading={false} error={new Error('x')} reload={retry} count={0} empty={null}><p>nothing</p></ListState></Wrap>);
    expect(screen.getByRole('alert')).toBeInTheDocument();
    expect(screen.queryByText('nothing')).toBeNull();
  });
});
