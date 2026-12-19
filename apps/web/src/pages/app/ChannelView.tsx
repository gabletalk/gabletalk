import type { ConvEntry, Message } from '@app/client-sdk';
import { useUserVersion } from '../../lib/users';
import { Illustration } from '../../components/Illustration';
import { Icon } from '../../components/Icon';
import { PanelResizer } from '../../components/PanelResizer';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate, useParams, useSearchParams } from 'react-router-dom';
import { useToast } from '../../components/Toast';
import { Avatar, Button, EmptyState, ErrorBox, Skeleton } from '../../components/ui';
import { errorText, getLocale, useT } from '../../i18n';
import { useApp, useStore, useUser } from '../../lib/app';
import { dmTitle, isChannel, isMuted } from '../../lib/conversations';
import { ChannelSettings } from './ChannelSettings';
import { Composer } from './Composer';
import { FilesPanel } from './FilesPanel';
import { MessageItem, MessageList } from './MessageList';
import { ThreadPanel } from './ThreadPanel';
import { ModuleConversationHeader } from '../../ext';
import { useMessageActions } from './useActions';

function PinsPanel({ conversationId, onClose, onJump }: { conversationId: string; onClose: () => void; onJump: (m: Message) => void }) {
  const tt = useT();
  const { api, me } = useApp();
  const [items, setItems] = useState<Message[] | null>(null);
  const [err, setErr] = useState<unknown>(null);
  const load = () => { setErr(null); api.conversations.pins(conversationId).then((r) => setItems(r.items), setErr); };
  useEffect(load, [conversationId]); // eslint-disable-line react-hooks/exhaustive-deps
  return (
    <aside className="panel" aria-label={tt('pins.title')}>
      <PanelResizer />
      <div className="chead"><h2>{tt('pins.title')}</h2><button className="icon-btn" aria-label={tt('common.close')} onClick={onClose}><Icon name="close" size={16} /></button></div>
      <div className="page">
        {err ? <ErrorBox text={errorText(tt, err)} onRetry={load} /> : !items ? <Skeleton rows={5} /> : items.length === 0 ? <EmptyState icon={<Icon name="pushpin" size={28} />} title={tt('pins.empty')} text={tt('pins.emptyHint')} /> :
          items.map((m) => <div key={m.id} onClick={() => onJump(m)} style={{ cursor: 'pointer' }}><MessageItem m={m} grouped={false} selfId={me.id} actions={null} highlight={false} flash={false} inThread /></div>)}
      </div>
    </aside>
  );
}

function IntroFace({ id }: { id: string }) {
  const u = useUser(id);
  return <span title={u?.display_name}><Avatar id={id} name={u?.display_name ?? '?'} size={56} /></span>;
}

/** Names as a localized list: "Ana, Bo and Cy" / "Ana、Bo和Cy". */
export function nameList(names: string[], locale: string = getLocale()): string {
  try { return new Intl.ListFormat(locale, { type: 'conjunction' }).format(names); } catch { return names.join(', '); }
}

/** Start of a DM or group DM: who is in it, and how it notifies me. */
function DmIntro({ entry, onNotify }: { entry: ConvEntry; onNotify?: () => void }) {
  const tt = useT();
  const { me, users } = useApp();
  useUserVersion(users); // re-render when names arrive
  const others = (entry.conversation.participant_ids ?? []).filter((x) => x !== me.id);
  const faces = others.length ? others.slice(0, 6) : [me.id];
  const m = entry.membership;
  const names = nameList(others.map((x) => users.get(x)?.display_name ?? tt('user.unknown')));
  const level = m ? (m.muted ? tt('dm.introMuted') : tt('dm.introNotify', { level: tt(`notify.${m.notify_level}`) })) : null;
  return (
    <div className="intro dm-intro">
      <div className="dm-intro-faces">{faces.map((x) => <IntroFace key={x} id={x} />)}{others.length > 6 && <span className="more">+{others.length - 6}</span>}</div>
      <p className="lead">{others.length ? tt(entry.conversation.type === 'group_dm' ? 'dm.introGroup' : 'dm.intro', { names }) : tt('dm.introSelf')}</p>
      {level && <p>{level}{onNotify && <> <button className="link-btn" onClick={onNotify}>{tt('dm.introChange')}</button></>}</p>}
    </div>
  );
}

export function ChannelView({ onBack }: { onBack?: () => void } = {}) {
  const tt = useT();
  const { id = '' } = useParams();
  const nav = useNavigate();
  const [sp, setSp] = useSearchParams();
  const toast = useToast();
  const { api, client, me, users } = useApp();
  const usersVersion = useUserVersion(users); // re-render when names arrive
  const entry = useStore(client, (s) => s.conversations[id]);
  const stream = useStore(client, (s) => s.streams[id]);
  const pending = useStore(client, (s) => s.pending[id]) ?? [];
  const status = useStore(client, (s) => s.status);
  const synced = useStore(client, (s) => s.synced);
  const presence = useStore(client, (s) => s.presence);
  const [error, setError] = useState<unknown>(null);
  const [settings, setSettings] = useState<null | 'about' | 'members' | 'notifications'>(null);
  const [typing, setTyping] = useState<Record<string, number>>({});
  const threadRoot = sp.get('thread');
  const panel = sp.get('panel');
  const seqParam = sp.get('seq') ? Number(sp.get('seq')) : null;
  const readMarker = useRef<{ id: string; seq: number | null }>({ id: '', seq: null });

  const openThread = useCallback((m: Message) => setSp((p) => { p.set('thread', m.id); p.delete('panel'); return p; }), [setSp]);
  const { actions, dialog } = useMessageActions(entry, { openThread });

  // The view is reused across /c/:id: a load still running for the previous conversation must
  // not report its error here, nor subscribe after the cleanup has unsubscribed.
  const loadGen = useRef(0);
  const load = useCallback(async () => {
    const gen = ++loadGen.current;
    setError(null);
    try {
      const e = await client.ensureConversation(id);
      if (!e || gen !== loadGen.current) return;
      client.subscribe({ conversation_ids: e.membership ? [] : [id] });
      if (seqParam) await client.loadAround(id, id, seqParam);
      else await client.loadLatest(id);
    } catch (err) { if (gen === loadGen.current) setError(err); }
  }, [id, client, seqParam]);
  useEffect(() => {
    void load();
    return () => {
      loadGen.current++;
      if (!client.store.conv(id)?.membership) client.unsubscribe({ conversation_ids: [id] });
    };
  }, [load, id, client]);
  // re-load after a reconnect when the first load failed offline
  useEffect(() => { if (error && status === 'ready') void load(); }, [status]); // eslint-disable-line react-hooks/exhaustive-deps

  // remember what was read when the conversation was opened, to place the "New" divider
  if (entry?.membership && readMarker.current.id !== id) readMarker.current = { id, seq: entry.membership.last_read_seq };
  const lastSeq = entry?.conversation.last_seq ?? 0;
  const unread = entry?.membership?.unread_count ?? 0;
  // read only while the person is looking: messages that arrive while the window is hidden or
  // in the background stay unread (and notify), and are marked read when the window comes back
  const active = useWindowActive();
  useEffect(() => {
    if (!active || !entry?.membership || !stream?.live || (!unread && !entry.membership.mention_count)) return;
    const h = setTimeout(() => void client.markRead(id), 400);
    return () => clearTimeout(h);
  }, [active, id, lastSeq, unread, stream?.live, entry?.membership, client]);

  useEffect(() => client.events.on('typing', (t) => {
    if (t.conversation_id !== id || t.thread_root_id || t.user_id === me.id) return;
    setTyping((x) => ({ ...x, [t.user_id]: Date.now() + t.expires_in_ms }));
    users.ensure([t.user_id]);
  }), [client, id, me.id, users]);
  useEffect(() => {
    const h = setInterval(() => setTyping((x) => (Object.values(x).some((v) => v < Date.now()) ? Object.fromEntries(Object.entries(x).filter(([, v]) => v >= Date.now())) : x)), 1000);
    return () => clearInterval(h);
  }, []);
  const typers = Object.keys(typing).filter((u) => typing[u] > Date.now()).map((u) => users.get(u)?.display_name ?? tt('user.unknown'));

  const title = useMemo(() => (entry ? dmTitle(entry, me.id, (u) => users.get(u), tt) : ''), [entry, me.id, users, usersVersion, tt]); // eslint-disable-line react-hooks/exhaustive-deps
  const pinned = useMemo(() => (stream?.messages ?? []).filter((m) => m.pinned && !m.deleted_at).length, [stream?.messages]);

  if (error && !entry) {
    const nf = (error as { code?: string }).code === 'NOT_FOUND';
    return <div className="center"><EmptyState icon={<Illustration name={nf ? 'empty' : 'offline'} />} title={nf ? tt('chan.notFound') : tt('chan.loadFailed')} text={nf ? tt('chan.notFoundHint') : errorText(tt, error)} action={nf ? <Button onClick={() => nav('/browse')}>{tt('side.browse')}</Button> : <Button onClick={load}>{tt('common.retry')}</Button>} /></div>;
  }
  if (!entry) return <div className="center"><div className="chead" /><Skeleton rows={9} h={16} /></div>;

  const c = entry.conversation;
  const m = entry.membership;
  const channel = isChannel(entry);
  const other = (c.participant_ids ?? []).find((x) => x !== me.id);
  const editLast = () => {
    const mine = [...(stream?.messages ?? [])].reverse().find((x) => x.sender_id === me.id && !x.deleted_at && actions.canEdit?.(x));
    // the pencil button on the message's toolbar (rendered even while hidden)
    if (mine) document.querySelector<HTMLElement>(`#m-${CSS.escape(mine.id)} [aria-label="${tt('msg.edit')}"]`)?.click();
  };
  const jump = (mm: Message) => setSp((p) => { p.set('seq', String(mm.seq)); p.delete('panel'); return p; });
  const intro = channel ? (
    <div className="intro">
      <h2>{`${c.type === 'private_channel' ? '🔒' : '#'} ${c.name}`}</h2>
      <p>{c.description || tt('chan.introChannel', { name: c.name ?? '' })}</p>
    </div>
  ) : <DmIntro entry={entry} onNotify={m ? () => setSettings('notifications') : undefined} />;

  return (
    <div className="main">
      <div className="center">
        <header className="chead">
          {onBack && <button className="icon-btn back-btn" aria-label={tt('common.back')} onClick={onBack}><Icon name="arrow-left" size={18} /></button>}
          <span className={channel ? 'ch-ic' : 'ch-ic dm'} aria-hidden>
            {channel ? <Icon name={c.type === 'private_channel' ? 'lock-2' : 'hashtag'} size={16} />
              : c.type === 'dm' ? <Avatar id={other ?? c.id} name={title} size={30} online={other ? presence[other]?.status : undefined} />
                : <Icon name="group" size={16} />}
          </span>
          <div className="ch-t">
            <h1>{channel ? c.name : title}</h1>
            <button className="topic" onClick={() => setSettings('about')} title={c.topic ?? undefined}>{c.topic || (m ? tt('chan.addTopic') : '')}</button>
          </div>
          <div className="ch-acts">
            <ModuleConversationHeader conversation={c} member={!!m} />
            <button className="hb" aria-label={tt('chan.members', { count: c.member_count })} onClick={() => setSettings('members')}><Icon name="group" size={15} /><span>{c.member_count}</span></button>
            <button className="icon-btn" aria-label={tt('files.title')} aria-pressed={panel === 'files'} onClick={() => setSp((p) => { p.set('panel', 'files'); p.delete('thread'); return p; })}><Icon name="attachment-2" size={17} /></button>
            <button className="icon-btn" aria-label={tt('pins.title')} onClick={() => setSp((p) => { p.set('panel', 'pins'); p.delete('thread'); return p; })}><Icon name="pushpin" size={17} />{pinned > 0 && <span className="cnt">{pinned}</span>}</button>
            {m && <button className="icon-btn" aria-label={isMuted(entry) ? tt('chan.unmute') : tt('chan.notifications')} onClick={() => setSettings('notifications')}><Icon name={isMuted(entry) ? 'notification-off' : 'notification-3'} size={17} /></button>}
            <button className="icon-btn" aria-label={tt('chan.details')} onClick={() => setSettings('about')}><Icon name="information" size={17} /></button>
          </div>
        </header>
        {!!error && <ErrorBox text={errorText(tt, error)} onRetry={load} />}
        <MessageList scrollKey={id} messages={stream?.messages ?? []} pending={pending} selfId={me.id} tz={me.timezone}
          lastReadSeq={readMarker.current.id === id ? readMarker.current.seq : null} reachedStart={stream?.reachedStart ?? false} live={stream?.live ?? true}
          loading={!stream || (!synced && !stream.messages.length)} actions={actions} intro={intro} highlightSeq={seqParam}
          onLoadOlder={() => client.loadOlder(id)} onLoadNewer={() => client.loadNewer(id)} onJumpLatest={() => { setSp((p) => { p.delete('seq'); return p; }); void client.loadLatest(id); }}
          emptyText={tt('chan.sayHello')} />
        <div className="typing" aria-live="polite">{typers.length > 0 && <span>{typers.length === 1 ? tt('chan.typing1', { a: typers[0] }) : tt('chan.typing2', { a: typers[0], b: typers[1] })}</span>}</div>
        {c.archived_at ? <div className="notice">{tt('chan.archived')}</div>
          : !m ? (
            <div className="notice"><span>{tt('chan.preview')}</span>
              <Button variant="primary" onClick={async () => { try { const r = await api.conversations.join(id); client.store.setConv({ conversation: r.conversation, membership: r.membership, last_message: entry.last_message }); client.unsubscribe({ conversation_ids: [id] }); } catch (e) { toast.push(errorText(tt, e), { kind: 'error' }); } }}>{tt('chan.join')}</Button></div>
          ) : (
            <Composer draftKey={`conv:${id}`} placeholder={channel ? tt('comp.placeholderChannel', { name: c.name ?? '' }) : tt('comp.placeholderDm', { name: title })}
              allowMentionAll={channel} onEditLast={editLast} onTyping={() => client.sendTyping(id)} commands={{ conversationId: id }}
              onSend={(text, files) => client.sendMessage({ conversationId: id, body: text, files })} autoFocus />
          )}
      </div>
      {threadRoot && <ThreadPanel key={threadRoot} rootId={threadRoot} conversationId={id} onClose={() => setSp((p) => { p.delete('thread'); return p; })} />}
      {!threadRoot && panel === 'files' && <FilesPanel conversationId={id} onClose={() => setSp((p) => { p.delete('panel'); return p; })}
        onJump={(mm) => (mm.stream_id !== id ? setSp((p) => { p.set('thread', mm.stream_id); p.delete('panel'); return p; }) : jump(mm))} />}
      {!threadRoot && panel === 'pins' && <PinsPanel conversationId={id} onClose={() => setSp((p) => { p.delete('panel'); return p; })} onJump={jump} />}
      {settings && <ChannelSettings entry={entry} initialTab={settings} onClose={() => setSettings(null)} />}
      {dialog}
    </div>
  );
}

function windowActive(): boolean { return document.visibilityState === 'visible' && document.hasFocus(); }
function useWindowActive(): boolean {
  const [active, setActive] = useState(windowActive);
  useEffect(() => {
    const update = () => setActive(windowActive());
    window.addEventListener('focus', update);
    window.addEventListener('blur', update);
    document.addEventListener('visibilitychange', update);
    return () => {
      window.removeEventListener('focus', update);
      window.removeEventListener('blur', update);
      document.removeEventListener('visibilitychange', update);
    };
  }, []);
  return active;
}
