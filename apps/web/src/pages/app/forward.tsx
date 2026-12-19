import { type ConvEntry, type FileRef, type ForwardSnapshot, type Message, type User, forwardOf } from '@app/client-sdk';
import { useEffect, useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { Icon } from '../../components/Icon';
import { useToast } from '../../components/Toast';
import { Avatar, Button, Dialog } from '../../components/ui';
import { errorText, useT } from '../../i18n';
import { useApp, useStore, useUser } from '../../lib/app';
import { dmTitle } from '../../lib/conversations';
import { plainText } from '../../lib/markdown';
import { fullStamp, shortWhen } from '../../lib/time';
import { useUserVersion } from '../../lib/users';
import { Attachments } from './files';
import { MessageBody } from './MessageList';

/** Where a snapshot links to: only when the viewer can open the original's conversation. */
export function forwardPath(f: ForwardSnapshot, convs: Record<string, ConvEntry>): string | null {
  if (f.deleted || !f.conversation_id) return null;
  const member = !!convs[f.conversation_id]?.membership;
  if (!member && f.conversation_type !== 'public_channel') return null;
  const thread = f.stream_id && f.stream_id !== f.conversation_id;
  return thread ? `/c/${f.conversation_id}?thread=${f.stream_id}` : `/c/${f.conversation_id}?seq=${f.seq}`;
}

/** Content from a private channel, a DM or a group DM (also when it reached me through a forward). */
export function isPrivateSource(m: Message, convs: Record<string, ConvEntry>): boolean {
  const own = convs[m.conversation_id]?.conversation.type;
  const f = forwardOf(m);
  return own !== 'public_channel' || (!!f && f.conversation_type !== 'public_channel');
}

/** The forwarded message inside a forward (PRD 3.3): who wrote it, when and where, its text and files. */
export function ForwardCard({ f, files, selfId, tz }: { f: ForwardSnapshot; files: FileRef[]; selfId: string; tz?: string | null }) {
  const tt = useT();
  const { client } = useApp();
  const convs = useStore(client, (s) => s.conversations);
  const u = useUser(f.sender_kind === 'user' ? f.sender_id : null);
  if (f.deleted) {
    return <div className="fwd gone"><Icon name="share-forward" size={14} />{tt('msg.forwardDeleted')}</div>;
  }
  const name = f.sender_kind === 'integration' ? (f.sender_name ?? tt('msg.integration')) : (u?.display_name ?? tt('user.unknown'));
  const path = forwardPath(f, convs);
  const place = convs[f.conversation_id ?? '']?.conversation.name ?? f.conversation_name;
  return (
    <div className="fwd">
      <div className="fwd-label"><Icon name="share-forward" size={13} />{tt('msg.forwarded')}</div>
      <div className="fwd-head">
        <Avatar id={f.sender_id ?? f.message_id} name={name} size={20} />
        <b>{name}</b>
        {place && <span className="fwd-place">#{place}</span>}
        {f.created_at && <time dateTime={f.created_at} data-tip={fullStamp(f.created_at, tz)}>{shortWhen(f.created_at, tz)}</time>}
        {path && <Link className="fwd-open" to={path}>{tt('msg.forwardOpen')}</Link>}
      </div>
      {f.body && <MessageBody m={{ body: f.body } as Message} selfId={selfId} />}
      <Attachments files={files} />
    </div>
  );
}

type Target = { key: string; label: string; sub?: string; conv?: ConvEntry; user?: User; self?: boolean; avatar?: { id: string; name: string } };

/** Pick a conversation I can post in, add an optional comment, and forward (PRD 3.3). */
export function ForwardDialog({ m, onClose }: { m: Message; onClose: () => void }) {
  const tt = useT();
  const toast = useToast();
  const { api, client, me, users } = useApp();
  useUserVersion(users);
  const convs = useStore(client, (s) => s.conversations);
  const [q, setQ] = useState('');
  const [remote, setRemote] = useState<User[]>([]);
  const [target, setTarget] = useState<Target | null>(null);
  const [comment, setComment] = useState('');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);

  useEffect(() => {
    if (!q.trim()) return setRemote([]);
    const h = setTimeout(() => { api.search.quick(q.trim()).then((r) => setRemote(r.users), () => {}); }, 200);
    return () => clearTimeout(h);
  }, [q, api]);

  const items: Target[] = useMemo(() => {
    const needle = q.trim().toLowerCase();
    const out: Target[] = [];
    const dmWith = new Set<string>();
    let selfDm = false;
    const myLabel = `${me.display_name} (${tt('common.you')})`;
    const writable = Object.values(convs).filter((e) => e.membership && !e.conversation.archived_at)
      .sort((a, b) => (b.conversation.last_message_at ?? '').localeCompare(a.conversation.last_message_at ?? ''));
    for (const e of writable) {
      const c = e.conversation;
      const others = (c.participant_ids ?? []).filter((id) => id !== me.id);
      const self = c.type === 'dm' && others.length === 0;
      if (c.type === 'dm') others.forEach((id) => dmWith.add(id));
      selfDm ||= self;
      const label = self ? myLabel : dmTitle(e, me.id, (id) => users.get(id), tt);
      if (needle && !label.toLowerCase().includes(needle)) continue;
      const channel = c.type === 'public_channel' || c.type === 'private_channel';
      out.push({ key: c.id, label: channel ? `#${label}` : label, sub: c.type === 'private_channel' ? tt('qs.private') : undefined, conv: e, self,
        avatar: channel ? undefined : { id: c.id, name: label } });
    }
    // myself, even before I have a DM with myself (it is created on forward)
    if (!selfDm && (!needle || myLabel.toLowerCase().includes(needle))) {
      out.push({ key: 'u-self', label: myLabel, user: me as unknown as User, self: true, avatar: { id: me.id, name: me.display_name } });
    }
    for (const u of remote) {
      if (u.id === me.id || dmWith.has(u.id)) continue;
      out.push({ key: `u-${u.id}`, label: u.display_name, sub: tt('qs.person'), user: u, avatar: { id: u.id, name: u.display_name } });
    }
    return out.slice(0, 40);
  }, [q, convs, remote, me.id, users, tt]);

  const src = m.conversation_id;
  // nobody else sees a DM with myself: nothing to warn about
  const warn = target && !target.self && isPrivateSource(m, convs) && target.conv?.conversation.id !== src;
  const f = forwardOf(m);
  const preview = plainText(f && !m.body ? f.body ?? '' : m.body) || tt('msg.forwarded');

  const submit = async () => {
    if (!target) { setErr(tt('fwd.pick')); return; }
    setBusy(true); setErr(null);
    try {
      const convId = target.conv?.conversation.id ?? (await api.conversations.create({ type: 'dm', user_id: target.user!.id })).conversation.id;
      // the confirmation is the warning shown above the button
      await client.forward(m.id, convId, { comment: comment.trim(), confirmPrivate: isPrivateSource(m, convs) });
      toast.push(tt('fwd.done', { target: target.label }));
      onClose();
    } catch (e) {
      setErr(errorText(tt, e));
      setBusy(false);
    }
  };

  return (
    <Dialog title={tt('fwd.title')} onClose={onClose} footer={<>
      <Button onClick={onClose}>{tt('common.cancel')}</Button>
      <Button variant="primary" busy={busy} disabled={!target} onClick={() => void submit()}>{tt('fwd.send')}</Button>
    </>}>
      <div className="fwd-quote">{preview}</div>
      <div className="field">
        <label htmlFor="fwd-q">{tt('fwd.to')}</label>
        {target ? (
          <div className="fwd-target">
            {target.avatar ? <Avatar id={target.avatar.id} name={target.avatar.name} size={20} /> : <Icon name="hashtag" size={14} />}
            <span className="grow">{target.label}</span>
            <button type="button" className="icon-btn" aria-label={tt('common.remove')} onClick={() => setTarget(null)}><Icon name="close" size={14} /></button>
          </div>
        ) : (
          <>
            <input id="fwd-q" type="search" autoFocus placeholder={tt('fwd.search')} value={q} onChange={(e) => setQ(e.target.value)} />
            <div className="fwd-list" role="listbox" aria-label={tt('fwd.to')}>
              {items.map((i) => (
                <button key={i.key} type="button" role="option" aria-selected={false} className="qs-item" onClick={() => { setTarget(i); setErr(null); }}>
                  {i.avatar ? <Avatar id={i.avatar.id} name={i.avatar.name} size={20} /> : <Icon name="hashtag" size={14} />}
                  <span className="grow">{i.label}</span>{i.sub && <span className="sub">{i.sub}</span>}
                </button>
              ))}
              {!items.length && <div className="empty">{tt('fwd.none')}</div>}
            </div>
          </>
        )}
      </div>
      <div className="field">
        <label htmlFor="fwd-c">{tt('fwd.comment')}</label>
        <textarea id="fwd-c" rows={3} value={comment} maxLength={20000} onChange={(e) => setComment(e.target.value)} />
      </div>
      {warn && <p className="fwd-warn" role="status"><Icon name="lock-2" size={13} /> {tt('fwd.privateWarn', { target: target!.label })}</p>}
      {err && <div className="field-error" role="alert">{err}</div>}
    </Dialog>
  );
}
