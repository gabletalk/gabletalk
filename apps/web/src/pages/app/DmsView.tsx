import type { ConvEntry } from '@app/client-sdk';
import { GuestTag } from '../../components/GuestTag';
import { useUserVersion } from '../../lib/users';
import { Illustration } from '../../components/Illustration';
import { useMemo, useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { Icon } from '../../components/Icon';
import { Avatar, Button, EmptyState, Skeleton } from '../../components/ui';
import { type TFn, useT } from '../../i18n';
import { useApp, useStore, useUser } from '../../lib/app';
import { badge, dmTitle } from '../../lib/conversations';
import { plainText } from '../../lib/markdown';
import { groupByDay, timeOf } from '../../lib/time';
import { ChannelView } from './ChannelView';
import { DayHead } from './Lists';
import { SplitLayout } from './Split';

/** Every DM and group DM I'm in (hidden ones too), newest activity first; empty conversations last. */
export function dmEntries(convs: Record<string, ConvEntry>): ConvEntry[] {
  return Object.values(convs)
    .filter((e) => (e.conversation.type === 'dm' || e.conversation.type === 'group_dm') && e.membership && !e.membership.left_at)
    .sort((a, b) => (b.conversation.last_message_at ?? '').localeCompare(a.conversation.last_message_at ?? ''));
}

/** Attachments without text: "Photo" / "3 photos" for images only, "File: name" for one file, else a count. */
export function filesPreview(files: { name: string; mime: string }[], tt: TFn): string {
  if (files.every((f) => f.mime?.startsWith('image/'))) return files.length === 1 ? tt('dms.photo') : tt('dms.photos', { count: files.length });
  return files.length === 1 ? tt('dms.file', { name: files[0]!.name }) : tt('dms.files', { count: files.length });
}

/** One-line description of the last message: "You: …" for my own, a file count when there is no text. */
export function dmPreview(e: ConvEntry, selfId: string, tt: TFn): string {
  const m = e.last_message;
  if (!m) return '';
  let text = m.deleted_at ? tt('msg.deleted') : plainText(m.body);
  if (!text && m.files?.length) text = filesPreview(m.files, tt);
  return m.sender_id === selfId && m.kind !== 'system' && !m.deleted_at ? tt('dms.youPrefix', { text }) : text;
}

function Faces({ e, selfId, name }: { e: ConvEntry; selfId: string; name: string }) {
  const { client } = useApp();
  const others = (e.conversation.participant_ids ?? []).filter((id) => id !== selfId);
  const first = useUser(others[0] ?? selfId);
  const second = useUser(others[1]);
  const presence = useStore(client, (s) => s.presence[others[0] ?? selfId]?.status);
  if (e.conversation.type === 'group_dm' && others.length > 1) {
    return (
      <span className="dm-faces pair" aria-hidden>
        <Avatar id={others[0]} name={first?.display_name ?? '?'} size={26} />
        <Avatar id={others[1]} name={second?.display_name ?? '?'} size={26} />
      </span>
    );
  }
  return <span className="dm-faces" aria-hidden><Avatar id={others[0] ?? selfId} name={first?.display_name ?? name} size={36} online={presence ?? 'offline'} /></span>;
}

function DmRow({ e, selected }: { e: ConvEntry; selected: boolean }) {
  const tt = useT();
  const { client, me, users } = useApp();
  useUserVersion(users); // re-render when names arrive
  const name = dmTitle(e, me.id, (id) => users.get(id), tt);
  const unread = (e.membership?.unread_count ?? 0) > 0;
  const preview = dmPreview(e, me.id, tt);
  return (
    <div className={`srow ${unread ? 'unread' : ''} ${selected ? 'sel' : ''}`} data-testid={`dm-${e.conversation.id}`}>
      <Link to={`/dms/${e.conversation.id}`} className="srow-main" aria-current={selected ? 'page' : undefined}>
        <Faces e={e} selfId={me.id} name={name} />
        <span className="grow">
          <span className="srow-top"><b className="srow-name">{name}</b>{e.conversation.type === 'dm' && (() => { const o = users.get((e.conversation.participant_ids ?? []).find((id) => id !== me.id) ?? ''); return <GuestTag role={o?.role} kind={o?.kind} />; })()}{e.conversation.last_message_at && <span className="srow-time">{timeOf(e.conversation.last_message_at, me.timezone)}</span>}</span>
          <span className="srow-prev">{preview || <i>{tt('dms.noMessages')}</i>}</span>
        </span>
        {unread && <span className="pill" aria-label={tt('dms.unreadCount', { count: e.membership!.unread_count })}>{badge(e.membership!.unread_count)}</span>}
      </Link>
      {unread && <button className="icon-btn srow-act" aria-label={tt('dms.markRead', { name })} title={tt('dms.markReadShort')} onClick={() => void client.markRead(e.conversation.id)}><Icon name="check" size={16} /></button>}
    </div>
  );
}

/** My own DM is listed even before it exists, so there is always a way to message myself; opening it creates it. */
function SelfRow({ label }: { label: string }) {
  const tt = useT();
  const nav = useNavigate();
  const { api, client, me } = useApp();
  const [busy, setBusy] = useState(false);
  async function open() {
    if (busy) return;
    setBusy(true);
    try {
      const r = await api.conversations.create({ type: 'dm', user_id: me.id });
      await client.ensureConversation(r.conversation.id);
      client.store.setConv({ conversation: r.conversation, membership: r.membership as never, last_message: null });
      nav(`/dms/${r.conversation.id}`);
    } finally { setBusy(false); }
  }
  return (
    <div className="srow" data-testid="dm-self">
      <button className="srow-main" onClick={() => void open()} disabled={busy}>
        <span className="dm-faces" aria-hidden><Avatar id={me.id} name={me.display_name} size={36} /></span>
        <span className="grow">
          <span className="srow-top"><b className="srow-name">{label}</b></span>
          <span className="srow-prev">{tt('dms.selfHint')}</span>
        </span>
      </button>
    </div>
  );
}

/** Whether to list the placeholder for my own DM: only while it does not exist yet, and when the filters would keep it. */
export function showSelfRow(all: ConvEntry[], selfId: string, o: { unreadOnly: boolean; needle: string; label: string }): boolean {
  if (o.unreadOnly) return false;
  if (all.some((e) => e.conversation.type === 'dm' && !(e.conversation.participant_ids ?? []).some((x) => x !== selfId))) return false;
  const needle = o.needle.trim().toLowerCase();
  return !needle || o.label.toLowerCase().includes(needle);
}

/** Which DMs the list shows: the filters, but the open conversation always stays so it does not vanish once read. */
export function filterDms(all: ConvEntry[], o: { unreadOnly: boolean; needle: string; openId?: string; name: (e: ConvEntry) => string }): ConvEntry[] {
  const needle = o.needle.trim().toLowerCase();
  return all.filter((e) => e.conversation.id === o.openId
    || ((!o.unreadOnly || (e.membership?.unread_count ?? 0) > 0) && (!needle || o.name(e).toLowerCase().includes(needle))));
}

/** /dms and /dms/:id: the DM list beside the open conversation; on narrow screens one or the other. */
export function DmsView() {
  const tt = useT();
  const nav = useNavigate();
  const { id } = useParams();
  const { client, me, users } = useApp();
  useUserVersion(users); // re-render when names arrive
  const convs = useStore(client, (s) => s.conversations);
  const synced = useStore(client, (s) => s.synced);
  const [unreadOnly, setUnreadOnly] = useState(false);
  const [q, setQ] = useState('');
  const all = useMemo(() => dmEntries(convs), [convs]);
  const name = (e: ConvEntry) => dmTitle(e, me.id, (x) => users.get(x), tt);
  const shown = filterDms(all, { unreadOnly, needle: q, openId: id, name });
  const selfLabel = `${me.display_name} (${tt('common.you')})`;
  const self = synced && showSelfRow(all, me.id, { unreadOnly, needle: q, label: selfLabel });
  const newDm = () => window.dispatchEvent(new CustomEvent('app:new-dm'));
  return (
    <SplitLayout label={tt('side.dms')} title={tt('side.dms')}
      actions={<>
        <div className="seg" role="group"><button aria-pressed={!unreadOnly} onClick={() => setUnreadOnly(false)}>{tt('common.all')}</button><button aria-pressed={unreadOnly} onClick={() => setUnreadOnly(true)}>{tt('threads.unread')}</button></div>
        <button className="icon-btn" aria-label={tt('side.newMessage')} title={tt('side.newMessage')} onClick={newDm}><Icon name="edit-box" size={17} /></button>
      </>}
      toolbar={<input type="search" placeholder={tt('dms.find')} aria-label={tt('dms.find')} value={q} onChange={(e) => setQ(e.target.value)} />}
      open={id ? <ChannelView key={id} onBack={() => nav('/dms')} /> : null}
      empty={{ icon: <Icon name="message-2" size={36} />, title: tt('dms.pickTitle'), text: tt('dms.pickHint'), action: <Button variant="primary" onClick={newDm}><Icon name="edit-box" size={15} />{tt('side.newMessage')}</Button> }}>
      {self && <SelfRow label={selfLabel} />}
      {!synced && !all.length ? <Skeleton rows={6} h={48} /> : !shown.length ? (self ? null :
        <EmptyState icon={<Illustration name={q.trim() ? 'search' : unreadOnly ? 'done' : 'empty'} />} title={q.trim() ? tt('dms.noMatch') : unreadOnly ? tt('dms.noneUnread') : tt('dms.none')} text={q.trim() || unreadOnly ? undefined : tt('dms.noneHint')} />
      ) : groupByDay(shown, (e) => e.conversation.last_message_at, tt, me.timezone).map((g) => (
        <section key={g.key} className="day-group"><DayHead label={g.label} />
          {g.items.map((e) => <DmRow key={e.conversation.id} e={e} selected={e.conversation.id === id} />)}
        </section>
      ))}
    </SplitLayout>
  );
}
