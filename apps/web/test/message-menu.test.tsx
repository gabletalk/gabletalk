import type { Message } from '@app/client-sdk';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { Menu } from '../src/components/ui';
import { copyText } from '../src/lib/markdown';
import { MessageItem, type MessageActions } from '../src/pages/app/MessageList';
import { ReminderDialog } from '../src/pages/app/reminders';
import { tFor } from '../src/i18n';
import { Wrap, ctx } from './helpers';

const msg = (over: Partial<Message> = {}) => ({
  id: 'm1', conversation_id: 'c1', stream_id: 'c1', seq: 1, created_at: '2026-12-12T09:00:00Z', sender_id: 'u-me', sender_kind: 'user', kind: 'text',
  body: 'hello **there**', mentions: { user_ids: [], channel: false, here: false }, files: [], reactions: [], thread: null, edited_at: null, deleted_at: null,
  ...over,
} as unknown as Message);

function actions(over: Partial<MessageActions> = {}): MessageActions {
  return {
    react: () => {}, retry: () => {}, discard: () => {}, canReact: true, canPin: true,
    openThread: vi.fn(), pin: vi.fn(), copyLink: vi.fn(), copyText: vi.fn(), follow: vi.fn(), markUnread: vi.fn(), remove: vi.fn(),
    save: vi.fn(), isSaved: () => false,
    canEdit: () => true, canDelete: () => true,
    ...over,
  };
}

function setup(m: Message, a: MessageActions, inThread = false) {
  const value = ctx('member');
  (value as { users: unknown }).users = { get: () => undefined, request: () => {}, subscribe: () => () => {}, getVersion: () => 0 };
  const r = render(<Wrap value={value}><MessageItem m={m} grouped={false} selfId="u-me" tz="UTC" actions={a} highlight={false} flash={false} inThread={inThread} /></Wrap>);
  return r.container.querySelector('.msg') as HTMLElement;
}

const labels = (menu: HTMLElement) => [...menu.children].map((el) => (el.getAttribute('role') === 'separator' ? '---' : el.textContent));

describe('menu groups', () => {
  it('draws a divider at the first visible item of each group, never at the top', () => {
    render(<Menu label="More" trigger="⋯" items={[
      { label: 'A', sep: true, onSelect: () => {} },
      { label: 'B', sep: true, hidden: true, onSelect: () => {} },
      { label: 'C', onSelect: () => {} },
      { label: 'D', sep: true, hidden: true, onSelect: () => {} },
    ]} />);
    fireEvent.click(screen.getByRole('button', { name: 'More' }));
    expect(labels(screen.getByRole('menu'))).toEqual(['A', '---', 'C']);
  });

  it('closes when its trigger is clicked again', () => {
    render(<Menu label="More" trigger="⋯" items={[{ label: 'A', onSelect: () => {} }]} />);
    const btn = screen.getByRole('button', { name: 'More' });
    fireEvent.click(btn);
    fireEvent.mouseDown(btn);
    fireEvent.click(btn);
    expect(screen.queryByRole('menu')).toBeNull();
  });
});

describe('message right-click menu', () => {
  it('opens with every action, grouped, and runs the one picked', () => {
    const a = actions();
    const el = setup(msg(), a);
    fireEvent.contextMenu(el.querySelector('.bd')!, { clientX: 40, clientY: 50 });
    const menu = screen.getByRole('menu', { name: 'Message actions' });
    expect(labels(menu)).toEqual([
      'Reply in thread', 'Edit message', '---',
      'Save for later', 'Get notified of new replies', 'Mark unread', 'Pin to channel', '---',
      'Copy link', 'Copy message', '---',
      'Delete message',
    ]);
    fireEvent.click(within(menu).getByRole('menuitem', { name: 'Get notified of new replies' }));
    expect(a.follow).toHaveBeenCalledWith(expect.objectContaining({ id: 'm1' }), true);
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('offers to stop notifications for a followed thread', () => {
    const a = actions();
    setup(msg({ thread: { reply_count: 2, last_reply_at: null, participant_ids: [], following: true } }), a);
    fireEvent.click(screen.getByRole('button', { name: 'More actions' }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Stop notifications for replies' }));
    expect(a.follow).toHaveBeenCalledWith(expect.anything(), false);
  });

  it('shows only what applies inside a thread', () => {
    const el = setup(msg({ stream_id: 'root' }), actions({ canEdit: () => false }), true);
    fireEvent.contextMenu(el.querySelector('.bd')!);
    expect(labels(screen.getByRole('menu'))).toEqual(['Save for later', 'Pin to channel', '---', 'Copy link', 'Copy message', '---', 'Delete message']);
  });

  it("leaves the browser's menu alone on links and with Shift", () => {
    const el = setup(msg({ body: '[site](https://example.com)' }), actions());
    fireEvent.contextMenu(screen.getByRole('link', { name: 'site' }));
    expect(screen.queryByRole('menu')).toBeNull();
    fireEvent.contextMenu(el, { shiftKey: true });
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('is not offered on a deleted message', () => {
    const el = setup(msg({ deleted_at: '2026-12-12T10:00:00Z' }), actions());
    const ev = fireEvent.contextMenu(el);
    expect(ev).toBe(true); // not prevented
    expect(screen.queryByRole('menu')).toBeNull();
  });
});

describe('save for later', () => {
  it('toggles from the toolbar and the right-click menu, and marks the message', () => {
    const a = actions();
    const { rerender } = renderSaved(msg(), a);
    fireEvent.click(screen.getByRole('button', { name: 'Save for later' }));
    expect(a.save).toHaveBeenCalledWith(expect.objectContaining({ id: 'm1' }), true);
    expect(screen.queryByText('Saved for later')).toBeNull();

    const b = actions({ isSaved: () => true });
    rerender(b);
    expect(screen.getByText('Saved for later')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Remove from saved' })).toHaveAttribute('aria-pressed', 'true');
    fireEvent.contextMenu(document.querySelector('.msg .bd')!);
    fireEvent.click(screen.getByRole('menuitem', { name: 'Remove from saved' }));
    expect(b.save).toHaveBeenCalledWith(expect.anything(), false);
  });
});

describe('remind me', () => {
  const menus = () => screen.getAllByRole('menu');

  it('opens a submenu of times by click, picks one, and closes everything', () => {
    const a = actions({ remind: vi.fn(), reminder: () => null, isSaved: () => true });
    const el = setup(msg(), a);
    fireEvent.contextMenu(el.querySelector('.bd')!);
    const root = screen.getByRole('menu', { name: 'Message actions' });
    expect(labels(root).slice(0, 6)).toEqual(['Reply in thread', 'Edit message', '---', 'Remove from saved', 'Remind me', 'Get notified of new replies']);
    fireEvent.click(within(root).getByRole('menuitem', { name: 'Remind me' }));
    const sub = screen.getByRole('menu', { name: 'Remind me' });
    expect(within(sub).getAllByRole('menuitem').map((x) => x.querySelector('span')!.textContent))
      .toEqual(['In 20 minutes', 'In 1 hour', 'In 3 hours', 'Tomorrow', 'Next Monday', 'Custom…']); // no "Cancel" without a reminder
    const before = Date.now();
    fireEvent.click(within(sub).getByRole('menuitem', { name: 'In 1 hour' }));
    expect(a.remind).toHaveBeenCalledTimes(1);
    const at = new Date((a.remind as ReturnType<typeof vi.fn>).mock.calls[0][1]).getTime();
    expect(at - before).toBeGreaterThanOrEqual(3600000 - 1000);
    expect(at - before).toBeLessThan(3600000 + 5000);
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('opens on hover and from the keyboard; ← and Escape go back one level', () => {
    const a = actions({ remind: vi.fn(), reminder: () => null });
    setup(msg(), a);
    fireEvent.click(screen.getByRole('button', { name: 'More actions' }));
    const item = screen.getByRole('menuitem', { name: 'Remind me' });
    fireEvent.mouseEnter(item);
    expect(item).toHaveAttribute('aria-expanded', 'true');
    // hovering a plain item closes it
    fireEvent.mouseEnter(screen.getByRole('menuitem', { name: 'Mark unread' }));
    expect(menus()).toHaveLength(1);

    item.focus();
    fireEvent.keyDown(item, { key: 'ArrowRight' });
    const sub = screen.getByRole('menu', { name: 'Remind me' });
    expect(document.activeElement).toBe(within(sub).getAllByRole('menuitem')[0]);
    fireEvent.keyDown(document.activeElement!, { key: 'ArrowDown' });
    expect(document.activeElement).toBe(within(sub).getByRole('menuitem', { name: 'In 1 hour' }));
    fireEvent.keyDown(document.activeElement!, { key: 'ArrowLeft' });
    expect(menus()).toHaveLength(1);
    expect(document.activeElement).toBe(item);

    fireEvent.keyDown(item, { key: 'Enter' });
    expect(menus()).toHaveLength(2);
    fireEvent.keyDown(document.activeElement!, { key: 'Escape' });
    expect(menus()).toHaveLength(1); // only the submenu closed
    fireEvent.keyDown(document.activeElement!, { key: 'Escape' });
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('shows the reminder on the message and offers to cancel it', () => {
    const at = new Date(Date.now() + 2 * 3600000).toISOString();
    const a = actions({ remind: vi.fn(), isSaved: () => true, reminder: () => ({ remind_at: at, reminded_at: null }) });
    const { rerender } = renderSaved(msg(), a);
    expect(document.querySelector('.remind-note')!.textContent).toMatch(/^Reminder: /);
    fireEvent.contextMenu(document.querySelector('.msg .bd')!);
    fireEvent.click(screen.getByRole('menuitem', { name: 'Remind me' }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Cancel reminder' }));
    expect(a.remind).toHaveBeenCalledWith(expect.anything(), null);

    rerender(actions({ remind: vi.fn(), isSaved: () => true, reminder: () => ({ remind_at: at, reminded_at: at }) }));
    expect(document.querySelector('.remind-note.due')!.textContent).toBe('Reminder due');
  });

  it('"Custom…" asks for the action to open the dialog', () => {
    const a = actions({ remind: vi.fn(), reminder: () => null });
    setup(msg(), a);
    fireEvent.click(screen.getByRole('button', { name: 'More actions' }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Remind me' }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Custom…' }));
    expect(a.remind).toHaveBeenCalledWith(expect.anything(), 'custom');
  });
});

describe('custom reminder dialog', () => {
  const tt = tFor('en');

  it('reads the time on the clock of the time zone and refuses past or far times', async () => {
    const onSubmit = vi.fn(async () => {});
    const onClose = vi.fn();
    render(<ReminderDialog tt={tt} tz="Asia/Shanghai" onSubmit={onSubmit} onClose={onClose} />);
    expect(screen.getByText('Time zone: Asia/Shanghai')).toBeInTheDocument();
    const input = screen.getByLabelText('Date and time');
    fireEvent.change(input, { target: { value: '2020-01-01T09:00' } });
    fireEvent.click(screen.getByRole('button', { name: 'Set reminder' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Pick a time in the future.');
    fireEvent.change(input, { target: { value: `${new Date().getUTCFullYear() + 3}-01-01T09:00` } });
    fireEvent.click(screen.getByRole('button', { name: 'Set reminder' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Pick a time within a year.');
    expect(onSubmit).not.toHaveBeenCalled();

    // two days ahead, to the minute; Shanghai is UTC+8 all year
    const ms = Math.floor((Date.now() + 2 * 86400000) / 60000) * 60000;
    const local = new Date(ms + 8 * 3600000).toISOString().slice(0, 16);
    fireEvent.change(input, { target: { value: local } });
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Set reminder' })); });
    expect(onSubmit).toHaveBeenCalledWith(new Date(ms).toISOString());
    await waitFor(() => expect(onClose).toHaveBeenCalled());
  });
});

function renderSaved(m: Message, a: MessageActions) {
  const value = ctx('member');
  (value as { users: unknown }).users = { get: () => undefined, request: () => {}, subscribe: () => () => {}, getVersion: () => 0 };
  const el = (x: MessageActions) => <Wrap value={value}><MessageItem m={m} grouped={false} selfId="u-me" tz="UTC" actions={x} highlight={false} flash={false} /></Wrap>;
  const r = render(el(a));
  return { rerender: (x: MessageActions) => r.rerender(el(x)) };
}

describe('copyText', () => {
  it('shows mentions as names and drops the composer escapes', () => {
    expect(copyText('hi [@Bob](mention:user:u1), 2 \\* 3\nnext')).toBe('hi @Bob, 2 * 3\nnext');
  });
  it('leaves code as written', () => {
    expect(copyText('a `x \\* y` b\n```\nc \\_ d\n```')).toBe('a `x \\* y` b\n```\nc \\_ d\n```');
  });
});
