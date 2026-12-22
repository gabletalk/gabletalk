import { type Message, type PendingMessage, type SavedReminder, forwardOf, sentViaOf } from '@app/client-sdk';
import { LinkPreviews } from './LinkPreviews';
import { GuestTag } from '../../components/GuestTag';
import { useUserVersion } from '../../lib/users';
import { Icon } from '../../components/Icon';
import { UserStatus } from '../../components/StatusEmoji';
import { Fragment, type MouseEvent as ReactMouseEvent, type ReactNode, type RefObject, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Avatar, Button, ContextMenu, Menu, type MenuItem, Skeleton } from '../../components/ui';
import { errorText, useT } from '../../i18n';
import type { TFn } from '../../i18n';
import { useUser, useApp, useCustomEmoji } from '../../lib/app';
import { Emoji } from '../../components/Emoji';
import { EMOJI, customEmojiName, noteReaction, QUICK_REACTIONS, quickReactions, recentReactions, isEmojiOnly } from '../../lib/emoji';
import { appendInline, renderMarkdown } from '../../lib/markdown';
import { GROUP_MS, dayKey, dayLabel, fullStamp, timeOf } from '../../lib/time';
import { Attachments } from './files';
import { placePopover } from '../../lib/popover';
import { Composer } from './Composer';
import { moduleSystemMessage, useMessageSlots } from '../../ext';
import { reminderMenu, reminderText, type ReminderPick } from './reminders';
import { ForwardCard } from './forward';

// ---- row model (pure, unit-tested) ---------------------------------------

export type Row =
  | { kind: 'day'; key: string; label: string }
  | { kind: 'new'; key: string }
  | { kind: 'msg'; key: string; m: Message; grouped: boolean }
  | { kind: 'pending'; key: string; p: PendingMessage; grouped: boolean };

export function buildRows(messages: Message[], pending: PendingMessage[], o: { selfId: string; lastReadSeq: number | null; tz?: string | null; tt: TFn; now?: Date }): Row[] {
  const rows: Row[] = [];
  let prev: { sender: string | null; at: number; day: string; system: boolean } | null = null;
  let newShown = false;
  for (const m of messages) {
    const day = dayKey(m.created_at, o.tz);
    if (!prev || prev.day !== day) {
      rows.push({ kind: 'day', key: `d-${day}`, label: dayLabel(m.created_at, o.tt, o.tz, o.now) });
      prev = null;
    }
    if (!newShown && o.lastReadSeq && m.seq > o.lastReadSeq && m.sender_id !== o.selfId) {
      // "New" divider before the first unread message from someone else
      rows.push({ kind: 'new', key: 'new' });
      newShown = true;
      prev = null;
    }
    const system = m.kind === 'system';
    const at = new Date(m.created_at).getTime();
    const grouped = !!prev && !system && !prev.system && prev.sender !== null && prev.sender === m.sender_id && at - prev.at < GROUP_MS;
    rows.push({ kind: 'msg', key: m.id, m, grouped });
    prev = { sender: m.sender_id ?? m.integration?.id ?? null, at, day, system };
  }
  for (const p of pending) {
    const grouped = !!prev && !prev.system && prev.sender === o.selfId;
    rows.push({ kind: 'pending', key: `p-${p.client_msg_no}`, p, grouped });
    prev = { sender: o.selfId, at: Date.now(), day: prev?.day ?? '', system: false };
  }
  return rows;
}

/** Split rows at each day divider so the divider can stick to the top while its day is on screen. */
export function daySections(rows: Row[]): { key: string; label: string | null; rows: Row[] }[] {
  const out: { key: string; label: string | null; rows: Row[] }[] = [];
  for (const r of rows) {
    if (r.kind === 'day') out.push({ key: r.key, label: r.label, rows: [] });
    else {
      if (!out.length) out.push({ key: 'd-none', label: null, rows: [] });
      out[out.length - 1].rows.push(r);
    }
  }
  return out;
}

// ---- windowed rendering (pure, unit-tested) --------------------------------
// Only a window of rows is in the DOM, so a stream with thousands of loaded messages stays light.
// The window is kept by row keys (not indices) so prepending older messages does not move it.

/** rows rendered at first and after jumping to the bottom */
export const WIN_INITIAL = 120;
/** rows revealed per step when scrolling near an edge */
export const WIN_STEP = 60;
/** most rows in the DOM; the far side is trimmed beyond this */
export const WIN_MAX = 240;

/** start: first row key (null = the last WIN_INITIAL rows); end: last row key (null = follow the newest row) */
export interface Win { start: string | null; end: string | null }
export const TAIL: Win = { start: null, end: null };

export function windowRange(rows: Row[], w: Win): { s: number; e: number } {
  const len = rows.length;
  const at = (k: string | null) => (k === null ? -1 : rows.findIndex((r) => r.key === k));
  let e = w.end === null ? len : at(w.end) + 1;
  if (e <= 0) e = len;
  let s = w.start === null ? Math.max(0, e - WIN_INITIAL) : at(w.start);
  if (s < 0 || s >= e) s = Math.max(0, e - WIN_INITIAL);
  // following the newest row while pages arrive (or new messages) must not grow the DOM without bound
  if (e - s > WIN_MAX) s = e - WIN_MAX;
  return { s, e };
}

/** The rows to render; a window that starts mid-day gets that day's divider in front. */
export function windowRows(rows: Row[], w: Win): Row[] {
  const { s, e } = windowRange(rows, w);
  const out = rows.slice(s, e);
  if (out.length && out[0].kind !== 'day') {
    for (let i = s - 1; i >= 0; i--) if (rows[i].kind === 'day') { out.unshift(rows[i]); break; }
  }
  return out;
}

const keyAt = (rows: Row[], i: number) => rows[Math.max(0, Math.min(rows.length - 1, i))]?.key ?? null;

/** Reveal older rows; trims the newest side beyond WIN_MAX. */
export function revealUp(rows: Row[], w: Win): Win {
  const { s, e } = windowRange(rows, w);
  const ns = Math.max(0, s - WIN_STEP);
  const ne = Math.min(e, ns + WIN_MAX);
  return { start: keyAt(rows, ns), end: ne >= rows.length ? null : keyAt(rows, ne - 1) };
}

/** Reveal newer rows; trims the oldest side beyond WIN_MAX. Returns to following the newest row at the end. */
export function revealDown(rows: Row[], w: Win): Win {
  const { s, e } = windowRange(rows, w);
  const ne = Math.min(rows.length, e + WIN_STEP);
  const ns = Math.max(s, ne - WIN_MAX);
  return { start: keyAt(rows, ns), end: ne >= rows.length ? null : keyAt(rows, ne - 1) };
}

/** A window centred on one message (jump to a search result or permalink). */
export function windowAround(rows: Row[], key: string): Win {
  const i = rows.findIndex((r) => r.key === key);
  if (i < 0) return TAIL;
  const ns = Math.max(0, i - WIN_INITIAL / 2);
  const ne = Math.min(rows.length, ns + WIN_INITIAL);
  return { start: keyAt(rows, ns), end: ne >= rows.length ? null : keyAt(rows, ne - 1) };
}

export interface MessageActions {
  react(m: Message, emoji: string): void;
  openThread?(m: Message): void;
  edit?(m: Message, body: string): Promise<void>;
  remove?(m: Message): void;
  pin?(m: Message, pinned: boolean): void;
  copyLink?(m: Message): void;
  copyText?(m: Message): void;
  follow?(m: Message, following: boolean): void;
  /** saved for later and not done (PRD 3.2) */
  isSaved?(m: Message): boolean;
  save?(m: Message, saved: boolean): void;
  /** my reminder about the message, if any (PRD 3.2) */
  reminder?(m: Message): SavedReminder | null;
  remind?(m: Message, at: ReminderPick): void;
  /** opens the forward dialog; absent when the workspace turned forwarding off (PRD 3.3) */
  forward?(m: Message): void;
  markUnread?(m: Message): void;
  retry(p: PendingMessage, o?: { confirmMentionAll?: boolean }): void;
  discard(p: PendingMessage): void;
  canEdit?(m: Message): boolean;
  canDelete?(m: Message): boolean;
  canPin?: boolean;
  canReact: boolean;
}

// ---- emoji popover --------------------------------------------------------

export { placePopover } from '../../lib/popover';

/** `custom`: offer the workspace's custom emoji too (picked as ":name:"); off for the status emoji, which must be a system one. */
export function EmojiPicker({ anchor, onPick, onClose, alignEnd, custom = true }: { anchor: RefObject<HTMLElement | null>; onPick: (e: string) => void; onClose: () => void; alignEnd?: boolean; custom?: boolean }) {
  const tt = useT();
  const ref = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState<{ top: number; left: number } | null>(null);
  useLayoutEffect(() => {
    const place = () => {
      const a = anchor.current, el = ref.current;
      if (!a || !el) return;
      setPos(placePopover(a.getBoundingClientRect(), el.offsetWidth, el.offsetHeight, window.innerWidth, window.innerHeight, alignEnd));
    };
    place();
    window.addEventListener('resize', place); window.addEventListener('scroll', place, true);
    return () => { window.removeEventListener('resize', place); window.removeEventListener('scroll', place, true); };
  }, [anchor, alignEnd]);
  useEffect(() => {
    // clicks on the anchor are left to its own toggle handler
    const click = (e: MouseEvent) => { const t = e.target as Node; if (!ref.current?.contains(t) && !anchor.current?.contains(t)) onClose(); };
    const key = (e: KeyboardEvent) => { if (e.key === 'Escape') { e.stopPropagation(); onClose(); } };
    document.addEventListener('mousedown', click); document.addEventListener('keydown', key, true);
    return () => { document.removeEventListener('mousedown', click); document.removeEventListener('keydown', key, true); };
  }, [onClose, anchor]);
  // my recent ones first, then the defaults, then everything else
  const customMap = useCustomEmoji();
  const all = useMemo(() => [...new Set([...recentReactions(), ...QUICK_REACTIONS, ...EMOJI.map(([, e]) => e)])]
    .filter((e) => { const n = customEmojiName(e); return !n || (custom && !!customMap[n]); }), [custom, customMap]);
  const mine = custom ? Object.keys(customMap).sort().map((n) => `:${n}:`) : [];
  const pickBtn = (e: string) => <button key={e} aria-label={e} title={customEmojiName(e) ? e : undefined} onClick={() => { onPick(e); onClose(); }}><Emoji e={e} /></button>;
  return createPortal(
    <div className="emoji-pop" ref={ref} role="dialog" aria-label={tt('emoji.pick')} style={pos ? { top: pos.top, left: pos.left } : { visibility: 'hidden', top: 0, left: 0 }}>
      <div className="emoji-grid">
        {all.map(pickBtn)}
      </div>
      {mine.length > 0 && <>
        <div className="emoji-head">{tt('emoji.custom')}</div>
        <div className="emoji-grid">{mine.map(pickBtn)}</div>
      </>}
    </div>,
    document.body,
  );
}

// ---- one message ----------------------------------------------------------

export function MessageBody({ m, selfId, edited }: { m: Message; selfId: string; edited?: boolean }) {
  const tt = useT();
  const emoji = useCustomEmoji();
  const html = useMemo(() => {
    const out = renderMarkdown(m.body, { selfId, copyLabel: tt('common.copy'), emoji });
    // the label is i18n text (no markup); it sits on the last line of the message, not on a line of its own
    return edited ? appendInline(out, ` <span class="edited">${tt('msg.edited').replace(/[&<>"]/g, (c) => `&#${c.charCodeAt(0)};`)}</span>`) : out;
  }, [m.body, selfId, tt, edited, emoji]);
  return (
    <div className={isEmojiOnly(m.body, emoji) ? 'md jumbo' : 'md'} onClick={(e) => {
      const b = (e.target as HTMLElement).closest('[data-copy]');
      if (b) { void navigator.clipboard?.writeText(b.parentElement?.querySelector('code')?.textContent ?? ''); b.textContent = tt('common.copied'); setTimeout(() => (b.textContent = tt('common.copy')), 1200); }
    }} dangerouslySetInnerHTML={{ __html: html }} />
  );
}

function Name({ m }: { m: Message }) {
  const tt = useT();
  const u = useUser(m.sender_kind === 'user' ? m.sender_id : null);
  if (m.sender_kind === 'integration') return <><b>{m.integration?.display_name ?? tt('msg.integration')}</b><span className="tag">{tt('msg.webhook')}</span></>;
  return <><b>{u?.display_name ?? tt('user.unknown')}</b><GuestTag role={u?.role} kind={u?.kind} /><UserStatus userId={m.sender_id} /></>;
}

function ThreadSummary({ m, onOpen }: { m: Message; onOpen?: () => void }) {
  const tt = useT();
  const { users } = useApp();
  useUserVersion(users); // re-render when names arrive
  useUser(m.thread?.participant_ids?.[0]);
  if (!m.thread || m.thread.reply_count === 0) return null;
  const ids = (m.thread.participant_ids ?? []).slice(0, 3);
  return (
    <button className="thr" onClick={onOpen} aria-label={tt('msg.openThread')}>
      <span className="stack">{ids.map((id) => <Avatar key={id} id={id} name={users.get(id)?.display_name ?? '?'} size={20} />)}</span>
      <span className="cnt">{tt('msg.replies', { count: m.thread.reply_count })}</span>
      {m.thread.last_reply_at && <span className="last">{tt('msg.lastReply', { time: timeOf(m.thread.last_reply_at) })}</span>}
    </button>
  );
}

export function MessageItem({ m, grouped, selfId, tz, actions, highlight, flash, inThread }: { m: Message; grouped: boolean; selfId: string; tz?: string | null; actions: MessageActions | null; highlight: boolean; flash: boolean; inThread?: boolean }) {
  const tt = useT();
  const { api, users } = useApp();
  useUserVersion(users); // re-render when names arrive
  const [pick, setPick] = useState(false);
  const pickRef = useRef<HTMLButtonElement>(null);
  const closePick = useCallback(() => setPick(false), []);
  const [editing, setEditing] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [who, setWho] = useState<Record<string, string>>({});
  const u = useUser(m.sender_kind === 'user' ? m.sender_id : null);
  const name = m.sender_kind === 'integration' ? (m.integration?.display_name ?? '') : (u?.display_name ?? tt('user.unknown'));
  const deleted = !!m.deleted_at;
  const slots = useMessageSlots(m, selfId);
  const [ctx, setCtx] = useState<{ x: number; y: number } | null>(null);

  if (m.kind === 'system') {
    return <div className="sys" data-seq={m.seq} data-id={m.id}>{moduleSystemMessage(m) ?? m.body}</div>;
  }
  const loadWho = (emoji: string) => {
    if (who[emoji] !== undefined) return;
    setWho((w) => ({ ...w, [emoji]: '' }));
    api.messages.reactions(m.id).then((r) => {
      const next: Record<string, string> = {};
      for (const x of r.items) { x.users.forEach((x2) => users.get(x2.user_id)); next[x.emoji] = x.users.map((y) => users.get(y.user_id)?.display_name ?? tt('user.unknown')).join(', ') + (x.count > x.users.length ? ` +${x.count - x.users.length}` : ''); }
      setWho(next);
    }, () => {});
  };
  const edit = actions?.canEdit?.(m) && !deleted;
  const del = actions?.canDelete?.(m) && !deleted;
  const hasActions = actions && !deleted;
  const customMap = useCustomEmoji();
  // a deleted custom emoji drops out of my quick reactions
  const quick = quickReactions(recentReactions().filter((e) => { const n = customEmojiName(e); return !n || !!customMap[n]; }));
  const react = (e: string) => { noteReaction(e); actions?.react(m, e); };
  const threadable = !!actions?.openThread && !inThread && !m.broadcast_of;
  const following = !!m.thread?.following;
  const saved = !!actions?.isSaved?.(m);
  const reminder = actions?.reminder?.(m) ?? null;
  const fwd = deleted ? null : forwardOf(m);
  const items = {
    follow: { label: following ? tt('msg.unfollowThread') : tt('msg.followThread'), hidden: !threadable || !actions?.follow, onSelect: () => actions?.follow?.(m, !following) },
    unread: { label: tt('msg.markUnread'), hidden: !actions?.markUnread || !!inThread, onSelect: () => actions?.markUnread?.(m) },
    pin: { label: m.pinned ? tt('msg.unpin') : tt('msg.pin'), hidden: !actions?.canPin || !actions?.pin, onSelect: () => actions?.pin?.(m, !m.pinned) },
    copyText: { label: tt('msg.copyText'), hidden: !actions?.copyText || !m.body, onSelect: () => actions?.copyText?.(m) },
    del: { label: tt('msg.delete'), danger: true, sep: true, hidden: !del, onSelect: () => actions?.remove?.(m) },
  } satisfies Record<string, MenuItem>;
  const remind = reminderMenu(tt, tz, reminder, (at) => actions?.remind?.(m, at), { hidden: !actions?.remind });
  const forward: MenuItem = { label: tt('msg.forward'), hidden: !actions?.forward, onSelect: () => actions?.forward?.(m) };
  // the "more" menu: what the hover toolbar does not already show
  const more: MenuItem[] = [forward, remind, items.follow, items.unread, items.pin, { ...items.copyText, sep: true }, items.del];
  // the right-click menu: everything, grouped
  const all: MenuItem[] = [
    { label: tt('msg.replyInThread'), hidden: !threadable, onSelect: () => actions?.openThread?.(m) },
    { label: tt('msg.edit'), hidden: !edit, onSelect: () => setEditing(m.body) },
    forward,
    { label: saved ? tt('msg.unsave') : tt('msg.save'), sep: true, hidden: !actions?.save, onSelect: () => actions?.save?.(m, !saved) },
    remind,
    items.follow, items.unread, items.pin,
    { label: tt('msg.copyLink'), sep: true, hidden: !actions?.copyLink, onSelect: () => actions?.copyLink?.(m) },
    items.copyText,
    items.del,
  ];
  const onContextMenu = (e: ReactMouseEvent) => {
    // keep the browser's menu for links, media, selected text and the editor, and when Shift is held
    const t = e.target as HTMLElement;
    if (!hasActions || editing !== null || e.shiftKey || t.closest('a, img, video, audio, input, textarea, [contenteditable]') || !!window.getSelection()?.toString()) return;
    if (!all.some((x) => !x.hidden)) return;
    e.preventDefault();
    setCtx({ x: e.clientX, y: e.clientY });
  };
  return (
    <div className={`msg ${grouped ? 'grouped' : ''} ${highlight ? 'hl' : ''} ${flash ? 'flash' : ''}`} data-seq={m.seq} data-id={m.id} id={`m-${m.id}`} onContextMenu={onContextMenu}>
      {grouped ? <div className="gutter"><time className="t" dateTime={m.created_at} data-tip={fullStamp(m.created_at, tz)}>{timeOf(m.created_at, tz)}</time></div>
        : <Avatar id={m.sender_id ?? m.integration?.id ?? m.id} name={name} size={36} />}
      <div className="bd">
        {!grouped && <div className="mh"><Name m={m} /><time className="t" dateTime={m.created_at} data-tip={fullStamp(m.created_at, tz)}>{timeOf(m.created_at, tz)}</time></div>}
        {deleted ? <div className="deleted">{tt('msg.deleted')}</div> : editing !== null ? (
          <div className="edit-box">
            <Composer draftKey={`edit:${m.id}`} placeholder={tt('msg.editLabel')} autoFocus
              edit={{ initial: editing, busy, onCancel: () => setEditing(null) }}
              onSend={async (text) => {
                if (!text) return;
                setBusy(true);
                // a failed save is reported by the action; the editor stays open with the text
                try { await actions!.edit!(m, text); setEditing(null); } catch { /* keep editing */ } finally { setBusy(false); }
              }} />
          </div>
        ) : (
          <>
            {m.body && <MessageBody m={m} selfId={selfId} edited={!!m.edited_at} />}
            {sentViaOf(m) && <div className="sent-via">{tt('msg.sentVia', { name: sentViaOf(m)! })}</div>}
            {slots.map((x, i) => x.below ? <Fragment key={i}>{x.below}</Fragment> : null)}
            <LinkPreviews m={m} />
            {fwd ? <ForwardCard f={fwd} files={m.files} selfId={selfId} tz={tz} /> : <Attachments files={m.files} />}
          </>
        )}
        {!deleted && m.reactions.length > 0 && (
          <div className="reacts">
            {m.reactions.map((r) => (
              <button key={r.emoji} className={`rx ${r.me ? 'me' : ''}`} aria-pressed={r.me} title={who[r.emoji] || undefined}
                onMouseEnter={() => loadWho(r.emoji)} onFocus={() => loadWho(r.emoji)} disabled={!actions?.canReact} onClick={() => actions?.react(m, r.emoji)}>
                <Emoji e={r.emoji} /><span>{r.count}</span>
              </button>
            ))}
          </div>
        )}
        {!inThread && !deleted && <ThreadSummary m={m} onOpen={() => actions?.openThread?.(m)} />}
        {m.pinned && !deleted && <div className="pending-note">{tt('msg.pinned')}</div>}
        {saved && !deleted && (
          <div className="pending-note saved-note"><Icon name="bookmark" size={13} fill />{tt('msg.savedNote')}
            {reminder && <span className={`remind-note${reminder.reminded_at ? ' due' : ''}`}><Icon name="alarm" size={13} />{reminderText(reminder, tt, tz)}</span>}
          </div>
        )}
      </div>
      {hasActions && (
        <div className={`actions${pick ? ' open' : ''}`} role="toolbar" aria-label={tt('msg.actions')}>
          {actions.canReact && <>
            {quick.map((e) => <button key={e} className="icon-btn emo" aria-label={tt('msg.reactWith', { emoji: e })} data-tip={tt('msg.reactWith', { emoji: e })} onClick={() => react(e)}><Emoji e={e} /></button>)}
            <button ref={pickRef} className="icon-btn" aria-label={tt('msg.addReaction')} data-tip={tt('msg.addReaction')} aria-expanded={pick} onClick={() => setPick((v) => !v)}><Icon name="emoji-sticker" size={18} /></button>
            {pick && <EmojiPicker anchor={pickRef} alignEnd onPick={react} onClose={closePick} />}
            <span className="sep" aria-hidden />
          </>}
          {actions.openThread && !inThread && <button className="icon-btn" aria-label={tt('msg.replyInThread')} data-tip={tt('msg.replyInThread')} onClick={() => actions.openThread!(m)}><Icon name="chat-3" size={18} /></button>}
          {slots.map((x, i) => x.action ? <Fragment key={i}>{x.action}</Fragment> : null)}
          {edit && <button className="icon-btn" aria-label={tt('msg.edit')} data-tip={tt('msg.edit')} onClick={() => setEditing(m.body)}><Icon name="pencil" size={18} /></button>}
          {actions.save && <button className="icon-btn" aria-label={saved ? tt('msg.unsave') : tt('msg.save')} data-tip={saved ? tt('msg.unsave') : tt('msg.save')} aria-pressed={saved} onClick={() => actions.save!(m, !saved)}><Icon name="bookmark" size={18} fill={saved} /></button>}
          {actions.copyLink && <button className="icon-btn" aria-label={tt('msg.copyLink')} data-tip={tt('msg.copyLink')} onClick={() => actions.copyLink!(m)}><Icon name="link" size={18} /></button>}
          {more.some((x) => !x.hidden) && <Menu label={tt('msg.more')} trigger={<Icon name="more" size={18} />} items={more} />}
        </div>
      )}
      {slots.map((x, i) => x.overlay ? <Fragment key={i}>{x.overlay}</Fragment> : null)}
      {ctx && <ContextMenu at={ctx} items={all} label={tt('msg.actions')} onClose={() => setCtx(null)} />}
    </div>
  );
}

export function PendingItem({ p, grouped, selfId, actions }: { p: PendingMessage; grouped: boolean; selfId: string; actions: MessageActions | null }) {
  const tt = useT();
  const { me } = useApp();
  const emoji = useCustomEmoji();
  const failed = p.status === 'failed';
  // queued with an error = the last attempt failed for a temporary reason; it is re-sent automatically
  const unsent = p.status === 'queued' && p.error !== null;
  return (
    <div className={`msg pending ${failed || unsent ? 'failed' : ''} ${grouped ? 'grouped' : ''}`} data-pending={p.client_msg_no}>
      {grouped ? <div className="gutter" /> : <Avatar id={selfId} name={me.display_name} size={36} />}
      <div className="bd">
        {!grouped && <div className="mh"><b>{me.display_name}</b></div>}
        <div className="md" dangerouslySetInnerHTML={{ __html: renderMarkdown(p.body, { selfId, copyLabel: tt('common.copy'), emoji }) }} />
        {p.files.length > 0 && <div className="pending-note">{p.files.map((f) => f.name).join(', ')}</div>}
        {!failed && !unsent && <div className="pending-note">{tt('msg.sending')}</div>}
        {unsent && (
          <div className="pending-note failed" role="status">
            {tt('msg.queued')}{' '}
            <button className="link-btn" onClick={() => actions?.retry(p)}>{tt('common.retry')}</button>
            {' · '}<button className="link-btn" onClick={() => actions?.discard(p)}>{tt('msg.discard')}</button>
          </div>
        )}
        {failed && (
          <div className="pending-note failed" role="alert">
            {p.error === 'MENTION_CONFIRM_REQUIRED' ? tt('err.MENTION_CONFIRM_REQUIRED') : p.error === 'NETWORK' ? tt('msg.notSent') : errorText(tt, { code: p.error })}{' '}
            {p.error === 'MENTION_CONFIRM_REQUIRED'
              ? <button className="link-btn" onClick={() => actions?.retry(p, { confirmMentionAll: true })}>{tt('msg.sendToAll')}</button>
              : <button className="link-btn" onClick={() => actions?.retry(p)}>{tt('common.retry')}</button>}
            {' · '}<button className="link-btn" onClick={() => actions?.discard(p)}>{tt('msg.discard')}</button>
          </div>
        )}
      </div>
    </div>
  );
}

// ---- the list -------------------------------------------------------------

export interface MessageListProps {
  messages: Message[];
  pending: PendingMessage[];
  selfId: string;
  tz?: string | null;
  lastReadSeq: number | null;
  reachedStart: boolean;
  live: boolean;
  loading?: boolean;
  actions: MessageActions | null;
  intro?: ReactNode;
  highlightSeq?: number | null;
  inThread?: boolean;
  onLoadOlder?: () => Promise<void> | void;
  /** after jumping into older context: fetch the next newer page when scrolled to the bottom */
  onLoadNewer?: () => Promise<void> | void;
  onJumpLatest?: () => void;
  scrollKey: string;
  emptyText?: string;
}

const EDGE = 80;
const anchorKey = (el: HTMLElement) => el.dataset.id ?? (el.dataset.pending ? `p-${el.dataset.pending}` : '');

function LoadFailed({ onRetry }: { onRetry(): void }) {
  const tt = useT();
  return <div className="feed-top load-failed" role="alert">{tt('msg.loadFailed')} <button className="link-btn" onClick={onRetry}>{tt('common.retry')}</button></div>;
}

export function MessageList(p: MessageListProps) {
  const tt = useT();
  const ref = useRef<HTMLDivElement>(null);
  const [atBottom, setAtBottom] = useState(true);
  // Mirrors atBottom without re-rendering; read after layout and when media finish loading.
  const stick = useRef(true);
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [loadingNewer, setLoadingNewer] = useState(false);
  const [win, setWin] = useState<Win>(TAIL);
  /** reveal more older rows once the page requested from the server has arrived */
  const revealAfterLoad = useRef(false);
  /** first row on screen and its distance from the top of the list; restored after every render */
  const anchor = useRef<{ key: string; top: number } | null>(null);
  const prevLast = useRef<string | null>(null);
  const rows = useMemo(() => buildRows(p.messages, p.pending, { selfId: p.selfId, lastReadSeq: p.lastReadSeq, tz: p.tz, tt }), [p.messages, p.pending, p.selfId, p.lastReadSeq, p.tz, tt]);
  const shown = useMemo(() => windowRows(rows, win), [rows, win]);
  const range = windowRange(rows, win);
  const atNewestRow = range.e >= rows.length;

  const saveAnchor = useCallback(() => {
    const el = ref.current;
    if (!el) return;
    const top = el.getBoundingClientRect().top;
    for (const c of el.querySelectorAll<HTMLElement>('[data-id],[data-pending]')) {
      const r = c.getBoundingClientRect();
      if (r.bottom > top) { anchor.current = { key: anchorKey(c), top: r.top - top }; return; }
    }
    anchor.current = null;
  }, []);
  const restoreAnchor = useCallback(() => {
    const el = ref.current;
    const a = anchor.current;
    if (!el || !a) return;
    const c = [...el.querySelectorAll<HTMLElement>('[data-id],[data-pending]')].find((x) => anchorKey(x) === a.key);
    if (!c) return;
    const delta = c.getBoundingClientRect().top - el.getBoundingClientRect().top - a.top;
    if (delta) el.scrollTop += delta;
  }, []);
  const pin = useCallback(() => { const el = ref.current; if (el) el.scrollTop = el.scrollHeight; }, []);

  // After every render: stay at the bottom when we were there (or when I just sent something),
  // otherwise keep the row that was on top in the same place (older rows prepended, far side trimmed).
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const last = rows.at(-1)?.key ?? null;
    const mineJustSent = last !== prevLast.current && rows.at(-1)?.kind === 'pending';
    if (stick.current || prevLast.current === null || (mineJustSent && atNewestRow)) { stick.current = true; pin(); }
    else restoreAnchor();
    prevLast.current = last;
    saveAnchor();
  });
  useLayoutEffect(() => {
    prevLast.current = null; stick.current = true; anchor.current = null; revealAfterLoad.current = false;
    setAtBottom(true); setWin(TAIL);
  }, [p.scrollKey]);

  // older page arrived: show some of it
  useEffect(() => {
    if (!revealAfterLoad.current) return;
    revealAfterLoad.current = false;
    setWin((w) => revealUp(rows, w));
  }, [rows]); // eslint-disable-line react-hooks/exhaustive-deps

  // Images and videos grow the list after they load. load/loadedmetadata do not bubble: capture phase.
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const onLoad = () => { if (stick.current) pin(); else restoreAnchor(); saveAnchor(); };
    el.addEventListener('load', onLoad, true);
    el.addEventListener('loadedmetadata', onLoad, true);
    return () => { el.removeEventListener('load', onLoad, true); el.removeEventListener('loadedmetadata', onLoad, true); };
  }, [p.loading && !p.messages.length]); // eslint-disable-line react-hooks/exhaustive-deps

  // jump to a specific message (search result, permalink): put it inside the window, then centre it
  const target = p.highlightSeq == null ? null : p.messages.find((m) => m.seq === p.highlightSeq)?.id ?? null;
  useLayoutEffect(() => {
    if (!target) return;
    stick.current = false;
    setAtBottom(false);
    setWin(windowAround(rows, target));
  }, [target]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    if (!target) return;
    const el = ref.current?.querySelector(`[data-id="${CSS.escape(target)}"]`);
    if (el && 'scrollIntoView' in el) { (el as HTMLElement).scrollIntoView({ block: 'center' }); saveAnchor(); }
  }, [target, shown.some((r) => r.key === target)]); // eslint-disable-line react-hooks/exhaustive-deps

  // a failed page load shows a row with Retry; scrolling does not ask again until the user retries
  const [failed, setFailed] = useState<null | 'older' | 'newer'>(null);
  useEffect(() => { setFailed(null); }, [p.scrollKey]);
  const loadOlder = () => {
    if (!p.onLoadOlder) return;
    setFailed(null); setLoadingOlder(true);
    revealAfterLoad.current = true;
    Promise.resolve(p.onLoadOlder()).catch(() => { revealAfterLoad.current = false; setFailed('older'); }).finally(() => setLoadingOlder(false));
  };
  const loadNewer = () => {
    if (!p.onLoadNewer) return;
    setFailed(null); setLoadingNewer(true);
    Promise.resolve(p.onLoadNewer()).catch(() => setFailed('newer')).finally(() => setLoadingNewer(false));
  };

  const onScroll = useCallback(() => {
    const el = ref.current!;
    const nearBottom = el.scrollHeight - el.scrollTop - el.clientHeight < EDGE;
    stick.current = nearBottom && atNewestRow && p.live;
    setAtBottom(stick.current);
    saveAnchor();
    if (el.scrollTop < EDGE) {
      if (range.s > 0) setWin((w) => revealUp(rows, w));
      else if (!p.reachedStart && !loadingOlder && failed !== 'older' && p.onLoadOlder) loadOlder();
    } else if (nearBottom) {
      if (!atNewestRow) setWin((w) => revealDown(rows, w));
      else if (!p.live && !loadingNewer && failed !== 'newer' && p.onLoadNewer) loadNewer();
      else if (win.start !== null && stick.current) setWin(TAIL); // back at the bottom: shrink the window again
    }
  }, [rows, range.s, atNewestRow, win.start, p.live, p.reachedStart, p.onLoadOlder, p.onLoadNewer, loadingOlder, loadingNewer, failed, saveAnchor]); // eslint-disable-line react-hooks/exhaustive-deps

  const toBottom = () => {
    if (!p.live) { p.onJumpLatest?.(); return; }
    stick.current = true; setAtBottom(true); setWin(TAIL); pin();
  };

  if (p.loading && !p.messages.length) return <div className="feed" aria-busy="true"><Skeleton rows={9} h={16} /></div>;
  const showIntro = p.reachedStart && range.s === 0;
  return (
    <div className="feed-wrap">
      <div className="feed" ref={ref} onScroll={onScroll} role="log" aria-live="polite" aria-relevant="additions" aria-label={tt('msg.log')} tabIndex={0}>
        {loadingOlder && <div className="feed-top" role="status">{tt('common.loading')}</div>}
        {failed === 'older' && <LoadFailed onRetry={loadOlder} />}
        {showIntro && p.intro}
        {showIntro && !p.messages.length && !p.pending.length && p.emptyText && <div className="feed-top">{p.emptyText}</div>}
        {daySections(shown).map((sec) => (
          <div key={sec.key} className="day-sec">
            {sec.label && <div className="divider day" role="separator"><span>{sec.label}</span></div>}
            {sec.rows.map((r) => {
              if (r.kind === 'day') return null;
              if (r.kind === 'new') return <div key={r.key} className="divider new" role="separator"><span>{tt('msg.new')}</span></div>;
              if (r.kind === 'pending') return <PendingItem key={r.key} p={r.p} grouped={r.grouped} selfId={p.selfId} actions={p.actions} />;
              const m = r.m;
              const hl = m.sender_id !== p.selfId && (m.mentions.user_ids.includes(p.selfId) || m.mentions.channel || m.mentions.here);
              return <MessageItem key={r.key} m={m} grouped={r.grouped} selfId={p.selfId} tz={p.tz} actions={p.actions} highlight={hl && !m.deleted_at} flash={p.highlightSeq === m.seq} inThread={p.inThread} />;
            })}
          </div>
        ))}
        {loadingNewer && <div className="feed-top" role="status">{tt('common.loading')}</div>}
        {failed === 'newer' && <LoadFailed onRetry={loadNewer} />}
      </div>
      {(!atBottom || !p.live || !atNewestRow) && (
        <Button className="jump-bottom" variant="primary" onClick={toBottom}>
          <Icon name="arrow-down" size={14} />{p.live ? tt('msg.jumpBottom') : tt('msg.jumpLatest')}
        </Button>
      )}
    </div>
  );
}
