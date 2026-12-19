import type { NotifyData, Prefs, Workspace } from '@app/client-sdk';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { tFor } from '../src/i18n';
import { closeReadNotifications, isReadIn, notifyFromEvent } from '../src/lib/notifications';
import type { UserDirectory } from '../src/lib/users';

const tt = tFor('en');
const users = { get: (id: string) => (id === 'u-ann' ? { display_name: 'Ann' } : undefined) } as unknown as UserDirectory;
const ctx = (over: { prefs?: Partial<Prefs>; workspace?: Record<string, unknown> } = {}) => ({
  users, tt, selfId: 'me', prefs: { notification_preview: true, ...over.prefs } as Prefs, workspace: { ...over.workspace } as unknown as Workspace,
});
const n = (over: Partial<NotifyData> = {}): NotifyData => ({ reason: 'mention', conversation_id: 'c1', stream_id: 'c1', message_id: 'm1', seq: 5, sender_id: 'u-ann', preview: 'see the plan', ...over } as NotifyData);

let shownList: Array<{ title: string; opts: NotificationOptions; closed: boolean }>;
const deps = (over: Record<string, unknown> = {}) => ({
  show: (title: string, opts: NotificationOptions) => { const x = { title, opts, closed: false }; shownList.push(x); return { close: () => { x.closed = true; } }; },
  visible: () => false, activeConversation: () => null, playSound: () => false, ...over,
});

beforeEach(() => { shownList = []; vi.stubGlobal('Notification', { permission: 'granted' }); });
afterEach(() => { closeReadNotifications(() => true); vi.unstubAllGlobals(); });

describe('notifyFromEvent', () => {
  it('names the sender in the title for channel messages', () => {
    notifyFromEvent(n({ reason: 'all' }), ctx(), deps());
    expect(shownList[0].title).toBe('New message from Ann');
  });

  it('says when a keyword matched', () => {
    notifyFromEvent(n({ reason: 'keyword' }), ctx(), deps());
    expect(shownList[0].title).toBe('Ann mentioned one of your keywords');
  });

  it('always shows a reminder, even for a read message in the open conversation, and keeps it when the stream is read', () => {
    const d = deps({ visible: () => true, activeConversation: () => 'c1', isRead: () => true });
    expect(notifyFromEvent(n({ reason: 'reminder' }), ctx(), d)).toBe(true);
    expect(shownList[0].title).toBe('Reminder: message from Ann');
    expect(shownList[0].opts.tag).toBe('reminder:m1');
    closeReadNotifications(() => true);
    expect(shownList[0].closed).toBe(false);
  });

  it('shows sender, reason and preview, and links to the message', () => {
    expect(notifyFromEvent(n(), ctx(), deps())).toBe(true);
    expect(shownList[0].title).toBe('Ann mentioned you');
    expect(shownList[0].opts.body).toBe('see the plan');
    expect(shownList[0].opts.tag).toBe('c1');
  });

  it('plays the sound and silences the system notification, unless the user turned the sound off', () => {
    const playSound = vi.fn(() => true);
    notifyFromEvent(n(), ctx(), deps({ playSound }));
    expect(playSound).toHaveBeenCalledTimes(1);
    expect(shownList[0].opts.silent).toBe(true);
    notifyFromEvent(n({ stream_id: 's2' }), ctx({ prefs: { ui: { sound: false } } }), deps({ playSound }));
    expect(playSound).toHaveBeenCalledTimes(1);
    expect(shownList[1].opts.silent).toBe(false);
    // no sound file in this build (or it could not play): the system sound is left on
    notifyFromEvent(n({ stream_id: 's3' }), ctx(), deps({ playSound: () => false }));
    expect(shownList[2].opts.silent).toBe(false);
  });

  it('does not play a sound when it does not notify', () => {
    const playSound = vi.fn(() => true);
    notifyFromEvent(n(), ctx(), deps({ playSound, visible: () => true, activeConversation: () => 'c1' }));
    notifyFromEvent(n(), ctx(), deps({ playSound, isRead: () => true }));
    expect(playSound).not.toHaveBeenCalled();
  });

  it('does not notify for a conversation you are looking at', () => {
    expect(notifyFromEvent(n(), ctx(), deps({ visible: () => true, activeConversation: () => 'c1' }))).toBe(false);
    expect(notifyFromEvent(n(), ctx(), deps({ visible: () => false, activeConversation: () => 'c1' }))).toBe(true); // window in the background
  });

  it('does not notify for a message already read on another device', () => {
    expect(notifyFromEvent(n({ seq: 5 }), ctx(), deps({ isRead: () => true }))).toBe(false);
    expect(shownList).toHaveLength(0);
  });

  it('hides the message text when the user or the workspace turned previews off', () => {
    notifyFromEvent(n(), ctx({ prefs: { notification_preview: false } }), deps());
    notifyFromEvent(n({ stream_id: 's2' }), ctx({ workspace: { notification_preview: 'hidden' } }), deps());
    notifyFromEvent(n({ stream_id: 's3', preview: '' }), ctx(), deps());
    expect(shownList.map((x) => x.opts.body)).toEqual([tt('notify.newMessage'), tt('notify.newMessage'), tt('notify.newMessage')]);
  });

  it('does nothing without notification permission', () => {
    vi.stubGlobal('Notification', { permission: 'denied' });
    expect(notifyFromEvent(n(), ctx(), { visible: () => false, activeConversation: () => null })).toBe(false);
  });

  it('closes a shown notification once its message is read, and only that one', () => {
    notifyFromEvent(n({ stream_id: 'c1', conversation_id: 'c1', seq: 5 }), ctx(), deps());
    notifyFromEvent(n({ stream_id: 'c2', conversation_id: 'c2', seq: 9 }), ctx(), deps());
    const state = { conversations: { c1: { membership: { last_read_seq: 5 } }, c2: { membership: { last_read_seq: 8 } } }, myThreads: {} } as never;
    closeReadNotifications((t) => isReadIn(state, t));
    expect(shownList.map((x) => x.closed)).toEqual([true, false]);
  });
});

describe('isReadIn', () => {
  const state = {
    conversations: { c1: { membership: { last_read_seq: 10 } }, p: { membership: null } },
    myThreads: { r1: { membership: { last_read_seq: 3 } } },
  } as never;
  it('uses the conversation read position for top-level messages', () => {
    expect(isReadIn(state, { conversation_id: 'c1', stream_id: 'c1', seq: 10 })).toBe(true);
    expect(isReadIn(state, { conversation_id: 'c1', stream_id: 'c1', seq: 11 })).toBe(false);
    expect(isReadIn(state, { conversation_id: 'p', stream_id: 'p', seq: 1 })).toBe(false);
    expect(isReadIn(state, { conversation_id: 'zz', stream_id: 'zz', seq: 1 })).toBe(false);
  });
  it('uses the thread read position for replies', () => {
    expect(isReadIn(state, { conversation_id: 'c1', stream_id: 'r1', seq: 3 })).toBe(true);
    expect(isReadIn(state, { conversation_id: 'c1', stream_id: 'r1', seq: 4 })).toBe(false); // conversation read does not cover the thread
  });
});

describe('playNotifySound', () => {
  it('plays at most once every 2 seconds', async () => {
    const { playNotifySound } = await import('../src/lib/sound');
    const { brand } = await import('../src/brand.generated');
    if (!brand.soundUrl) return; // a build without branding/notify.wav plays nothing
    const play = vi.fn(() => Promise.resolve());
    vi.stubGlobal('Audio', class { currentTime = 0; play = play; });
    expect(playNotifySound(10_000)).toBe(true);
    expect(playNotifySound(11_000)).toBe(false);
    expect(playNotifySound(12_500)).toBe(true);
    expect(play).toHaveBeenCalledTimes(2);
  });
});
