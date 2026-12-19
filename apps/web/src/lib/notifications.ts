import type { NotifyData, Prefs, State, Workspace } from '@app/client-sdk';
import type { TFn } from '../i18n';
import type { UserDirectory } from './users';
import { desktopNotify, hasDesktopNotify } from './desktop';
import { playNotifySound } from './sound';
import { brand } from '../brand.generated';

export const notificationsSupported = () => typeof Notification !== 'undefined';

/** Where a notification points; used to tell whether it has been read since. */
export interface NotifyTarget { conversation_id: string; stream_id: string; seq: number }

// Browser notifications on screen, by stream (one per stream: same `tag`), so they can be closed once read.
const shown = new Map<string, { target: NotifyTarget; close(): void }>();

/** Read position from the client state: the conversation's for top-level messages, the thread's for replies. */
export function isReadIn(s: Pick<State, 'conversations' | 'myThreads'>, t: NotifyTarget): boolean {
  if (t.stream_id === t.conversation_id) return (s.conversations[t.conversation_id]?.membership?.last_read_seq ?? 0) >= t.seq;
  return (s.myThreads[t.stream_id]?.membership.last_read_seq ?? 0) >= t.seq;
}

/** Close notifications whose message has been read (here or on another device). */
export function closeReadNotifications(isRead: (t: NotifyTarget) => boolean) {
  if (!shown.size) return;
  for (const [k, v] of shown) {
    if (isRead(v.target)) { try { v.close(); } catch { /* already gone */ } shown.delete(k); }
  }
}

/** The only place that turns a server `notify` frame into a browser notification. */
export function notifyFromEvent(
  n: NotifyData,
  ctx: { users: UserDirectory; prefs: Prefs; workspace: Workspace; tt: TFn; selfId: string },
  deps: {
    show?: (title: string, opts: NotificationOptions, onClick: () => void) => { close(): void } | void;
    visible?: () => boolean;
    activeConversation?: () => string | null;
    /** true when the message was already read, e.g. on another device before this frame arrived */
    isRead?: (t: NotifyTarget) => boolean;
    /** plays the notification sound; returns false when there is none to play */
    playSound?: () => boolean;
  } = {},
): boolean {
  // A reminder is about a message you may already have read, and you asked for it: always show it.
  const reminder = n.reason === 'reminder';
  if (!reminder && deps.isRead?.(n)) return false;
  const desktop = !deps.show && hasDesktopNotify();
  if (!desktop && (!notificationsSupported() || Notification.permission !== 'granted')) return false;
  const visible = (deps.visible ?? (() => document.visibilityState === 'visible' && document.hasFocus()))();
  const active = (deps.activeConversation ?? (() => /^\/c\/([^/?]+)/.exec(location.pathname)?.[1] ?? null))();
  if (!reminder && visible && active === n.conversation_id) return false; // you are looking at it
  const sender = ctx.users.get(n.sender_id)?.display_name ?? ctx.tt('user.unknown');
  const wsHidden = (ctx.workspace as unknown as { notification_preview?: string }).notification_preview === 'hidden';
  const showBody = !wsHidden && ctx.prefs.notification_preview !== false && !!n.preview;
  const title = n.reason === 'dm' || n.reason === 'group_dm' ? sender
    : ctx.tt(reminder ? 'notify.reminder' : n.reason === 'mention' ? 'notify.mentionedBy' : n.reason === 'keyword' ? 'notify.keywordFrom' : 'notify.newMessageFrom', { name: sender });
  const body = showBody ? n.preview : ctx.tt('notify.newMessage');
  const q = n.stream_id !== n.conversation_id ? `?thread=${n.stream_id}` : `?seq=${n.seq}`;
  const path = `/c/${n.conversation_id}${q}`;
  // Our own sound (setting "Play a sound", on by default); the system notification is then silent
  // so there are not two sounds.
  const silent = ctx.prefs.ui?.sound !== false && (deps.playSound ?? playNotifySound)();
  // Desktop shell: a system notification; clicking it shows the window and comes back as a navigate event.
  if (desktop) return desktopNotify(title, body, path, silent);
  const open = () => {
    window.focus();
    history.pushState({}, '', path);
    dispatchEvent(new PopStateEvent('popstate'));
  };
  const show = deps.show ?? ((title, opts, onClick) => { const x = new Notification(title, opts); x.onclick = onClick; return x; });
  // Reminders get their own tag and are not closed when the stream is read.
  const tag = reminder ? `reminder:${n.message_id}` : n.stream_id;
  const x = show(title, { body, tag, icon: brand.logoUrl, silent }, open);
  if (x && !reminder) shown.set(n.stream_id, { target: { conversation_id: n.conversation_id, stream_id: n.stream_id, seq: n.seq }, close: () => x.close() });
  return true;
}
