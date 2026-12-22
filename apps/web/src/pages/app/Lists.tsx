import type { Conversation, SavedItem, SearchHit, ThreadListItem } from '@app/client-sdk';
import { useUserVersion } from '../../lib/users';
import { Illustration } from '../../components/Illustration';
import { Icon } from '../../components/Icon';
import { type ReactNode, useEffect, useMemo, useRef, useState } from 'react';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom';
import { useToast } from '../../components/Toast';
import { Avatar, Button, EmptyState, ErrorBox, Menu, Skeleton, useAsync } from '../../components/ui';
import { errorText, useT } from '../../i18n';
import { useApp, useStore, useUser } from '../../lib/app';
import { badge, dmTitle } from '../../lib/conversations';
import { plainText } from '../../lib/markdown';
import { groupByDay, shortWhen, timeOf, whenLabel } from '../../lib/time';
import { ChannelView } from './ChannelView';
import { UserPicker } from './Dialogs';
import { SplitLayout } from './Split';
import { ThreadPanel } from './ThreadPanel';
import { ReminderDialog, reminderMenu, reminderText } from './reminders';

/** A search term is long enough at 2 characters, or 1 Chinese, Japanese or Korean character (the server's rule). */
export function searchable(q: string): boolean {
  const cs = [...q.trim()];
  return cs.length >= 2 || (cs.length === 1 && /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}]/u.test(cs[0]));
}

export function PageFrame({ title, children, actions }: { title: string; children: ReactNode; actions?: ReactNode }) {
  return (
    <div className="center">
      <header className="chead"><h1>{title}</h1><span className="grow" />{actions}</header>
      <div className="page"><div className="page-inner">{children}</div></div>
    </div>
  );
}

/** A day heading inside a list page (Today / Yesterday / date). */
export function DayHead({ label }: { label: string | null }) {
  const tt = useT();
  return <h2 className="day-head">{label ?? tt('dms.noMessages')}</h2>;
}

function Sender({ id, name }: { id: string | null; name?: string }) {
  const u = useUser(id);
  return <>{name ?? u?.display_name ?? ''}</>;
}

function SenderAvatar({ id, fallback, name, size = 32 }: { id: string | null; fallback: string; name?: string; size?: number }) {
  const u = useUser(id);
  return <Avatar id={id ?? fallback} name={name ?? u?.display_name ?? '?'} size={size} />;
}

function convLabel(c: { id: string; type: string; name: string | null }, tt: ReturnType<typeof useT>) {
  return c.type === 'public_channel' || c.type === 'private_channel' ? `#${c.name}` : tt('chan.conversation');
}

// ---- my threads ----------------------------------------------------------

function ThreadRow({ t, selected }: { t: ThreadListItem; selected: boolean }) {
  const tt = useT();
  const { client, me, users } = useApp();
  useUserVersion(users); // re-render when names arrive
  const entry = useStore(client, (s) => s.conversations[t.conversation_id]);
  const unread = t.membership.unread_count;
  const r = t.root_message;
  return (
    <div className={`srow ${unread ? 'unread' : ''} ${selected ? 'sel' : ''}`} data-testid={`thread-${r.id}`}>
      <Link to={`/threads/${r.id}`} className="srow-main" aria-current={selected ? 'page' : undefined}>
        <span className="dm-faces"><SenderAvatar id={r.sender_id} fallback={r.id} name={r.integration?.display_name} size={36} /></span>
        <span className="grow">
          <span className="srow-top"><b className="srow-name">{entry ? (entry.conversation.name ? `#${entry.conversation.name}` : dmTitle(entry, me.id, (x) => users.get(x), tt)) : tt('chan.conversation')}</b>{t.thread.last_reply_at && <span className="srow-time">{timeOf(t.thread.last_reply_at, me.timezone)}</span>}</span>
          <span className="srow-prev"><Sender id={r.sender_id} name={r.integration?.display_name} />{tt('threads.colon')}{plainText(r.body) || tt('msg.deleted')}</span>
          <span className="srow-sub">{tt('msg.replies', { count: t.thread.reply_count })}</span>
        </span>
        {unread > 0 && <span className="pill" aria-label={tt('threads.newReplies', { count: unread })}>{badge(unread)}</span>}
      </Link>
    </div>
  );
}

/** Which threads the list shows: unread ones when filtered, but the open thread always stays. */
export function filterThreads(all: ThreadListItem[], unreadOnly: boolean, openId?: string): ThreadListItem[] {
  return all.filter((t) => t.root_message.id === openId || !unreadOnly || t.membership.unread_count > 0);
}

export function ThreadsView() {
  const tt = useT();
  const nav = useNavigate();
  const { id } = useParams();
  const { api, client, me } = useApp();
  const [unreadOnly, setUnreadOnly] = useState(false);
  const mine = useStore(client, (s) => s.myThreads);
  // load everything and filter here, so the open thread can stay listed after it is read
  const list = useAsync(() => api.me.threads({ limit: 50 }), [Object.keys(mine).length]);
  const merged: ThreadListItem[] = useMemo(() => {
    const byId = new Map<string, ThreadListItem>();
    for (const t of list.data?.items ?? []) byId.set(t.root_message.id, mine[t.root_message.id] ?? t);
    return [...byId.values()].sort((a, b) => (b.thread.last_reply_at ?? '').localeCompare(a.thread.last_reply_at ?? ''));
  }, [list.data, mine]);
  const shown = filterThreads(merged, unreadOnly, id);
  // a deep link to a thread that is not in my list (not followed, or past the first page)
  const known = id ? merged.find((t) => t.root_message.id === id)?.conversation_id : undefined;
  const lookup = useAsync(async () => (id && !known && list.data ? (await api.threads.get(id)).root_message.conversation_id : null), [id, !!known, !!list.data]);
  const convId = known ?? lookup.data ?? null;
  return (
    <SplitLayout label={tt('side.threads')} title={tt('side.threads')}
      actions={<div className="seg" role="group"><button aria-pressed={!unreadOnly} onClick={() => setUnreadOnly(false)}>{tt('common.all')}</button><button aria-pressed={unreadOnly} onClick={() => setUnreadOnly(true)}>{tt('threads.unread')}</button></div>}
      open={id ? (convId ? <ThreadPanel key={id} rootId={id} conversationId={convId} pane onClose={() => nav('/threads')} />
        : lookup.error ? <div className="center split-empty"><ErrorBox text={errorText(tt, lookup.error)} onRetry={lookup.reload} /></div>
        : <div className="center"><div className="chead" /><Skeleton rows={6} /></div>) : null}
      empty={{ icon: <Icon name="chat-thread" size={36} />, title: tt('threads.pickTitle'), text: tt('threads.pickHint') }}>
      {list.error ? <ErrorBox text={errorText(tt, list.error)} onRetry={list.reload} /> : list.loading && !list.data ? <Skeleton rows={6} h={48} /> : shown.length === 0 ? (
        <EmptyState icon={<Illustration name={unreadOnly ? 'done' : 'empty'} />} title={unreadOnly ? tt('threads.noneUnread') : tt('threads.none')} text={tt('threads.noneHint')} />
      ) : groupByDay(shown, (t) => t.thread.last_reply_at, tt, me.timezone).map((g) => (
        <section key={g.key} className="day-group"><DayHead label={g.label} />
          {g.items.map((t) => <ThreadRow key={t.root_message.id} t={t} selected={t.root_message.id === id} />)}
        </section>
      ))}
    </SplitLayout>
  );
}

// ---- mentions -------------------------------------------------------------

/** Where a mention opens beside the list: the thread for a reply, otherwise the message in its conversation. */
export function mentionPath(h: SearchHit): string {
  return h.root_message_id ? `/mentions/${h.conversation.id}?thread=${h.root_message_id}` : `/mentions/${h.conversation.id}?seq=${h.message.seq}`;
}

/** A message hit (mention or search result) in a list pane; opens beside the list. */
function HitRow({ h, to, selected, terms = [] }: { h: SearchHit; to: string; selected: boolean; terms?: string[] }) {
  const tt = useT();
  const { me } = useApp();
  return (
    <div className={`srow ${selected ? 'sel' : ''}`}>
      <Link to={to} className="srow-main" aria-current={selected ? 'page' : undefined}>
        <span className="dm-faces"><SenderAvatar id={h.message.sender_id} fallback={h.message.id} name={h.message.integration?.display_name} size={36} /></span>
        <span className="grow">
          <span className="srow-top"><b className="srow-name"><Sender id={h.message.sender_id} name={h.message.integration?.display_name} /></b><span className="srow-time">{shortWhen(h.message.created_at, me.timezone)}</span></span>
          <span className="srow-sub">{convLabel(h.conversation, tt)}{h.root_message_id ? ` · ${tt('mentions.inThread')}` : ''}</span>
          <span className="srow-prev">{h.message.deleted_at ? tt('msg.deleted') : <Highlight text={plainText(h.message.body)} terms={terms} />}</span>
        </span>
      </Link>
    </div>
  );
}

/** Whether a hit is the one open on the right (same conversation, and the same message or thread). */
export function hitOpen(h: SearchHit, id: string | undefined, sp: URLSearchParams): boolean {
  return h.conversation.id === id && (h.root_message_id ? sp.get('thread') === h.root_message_id : sp.get('seq') === String(h.message.seq));
}

export function MentionsView() {
  const tt = useT();
  const nav = useNavigate();
  const { id } = useParams();
  const [sp] = useSearchParams();
  const { api, client, me, users } = useApp();
  useUserVersion(users); // re-render when names arrive
  const convs = useStore(client, (s) => s.conversations);
  const withMentions = Object.values(convs).filter((e) => (e.membership?.mention_count ?? 0) > 0);
  const hits = useAsync(async () => (await api.me.mentions({ limit: 50 })).items, [me.id]);
  return (
    <SplitLayout label={tt('side.mentions')} title={tt('side.mentions')}
      open={id ? <ChannelView key={id} onBack={() => nav('/mentions')} /> : null}
      empty={{ icon: <Icon name="at" size={36} />, title: tt('mentions.pickTitle'), text: tt('mentions.pickHint') }}>
      {withMentions.length > 0 && (
        <section className="day-group"><DayHead label={tt('mentions.unread')} />
          {withMentions.map((e) => (
            <div key={e.conversation.id} className={`srow unread ${e.conversation.id === id && !sp.get('seq') && !sp.get('thread') ? 'sel' : ''}`}>
              <Link to={`/mentions/${e.conversation.id}`} className="srow-main">
                <span className="dm-faces srow-ic"><Icon name="at" size={18} /></span>
                <span className="grow"><span className="srow-top"><b className="srow-name">{dmTitle(e, me.id, (x) => users.get(x), tt)}</b></span></span>
                <span className="pill">{badge(e.membership!.mention_count)}</span>
              </Link>
            </div>
          ))}
        </section>
      )}
      {hits.error ? <ErrorBox text={errorText(tt, hits.error)} onRetry={hits.reload} /> : hits.loading ? <Skeleton rows={4} h={48} /> : !hits.data?.length && !withMentions.length ? (
        <EmptyState icon={<Illustration name="done" />} title={tt('mentions.none')} text={tt('mentions.noneHint')} />
      ) : groupByDay(hits.data ?? [], (h) => h.message.created_at, tt, me.timezone).map((g) => (
        <section key={g.key} className="day-group"><DayHead label={g.label} />
          {g.items.map((h) => <HitRow key={h.message.id} h={h} to={mentionPath(h)} selected={hitOpen(h, id, sp)} />)}
        </section>
      ))}
    </SplitLayout>
  );
}

// ---- saved ----------------------------------------------------------------

/** Where a saved message opens beside the list; null for a placeholder (deleted, or no longer readable). */
export function savedPath(it: SavedItem): string | null {
  if (!it.message || !it.conversation) return null;
  return it.root_message_id ? `/saved/${it.conversation.id}?thread=${it.root_message_id}` : `/saved/${it.conversation.id}?seq=${it.message.seq}`;
}

function SavedRow({ it, selected }: { it: SavedItem; selected: boolean }) {
  const tt = useT();
  const toast = useToast();
  const { client, me } = useApp();
  const to = savedPath(it);
  const m = it.message;
  const [custom, setCustom] = useState(false);
  const run = (p: Promise<unknown>, done: string) => p.then(() => { toast.push(done); }, (e) => { toast.push(errorText(tt, e), { kind: 'error' }); throw e; });
  const remind = (at: string | null) => run(client.setReminder(it.message_id, at), at ? tt('remind.setToast', { when: whenLabel(at, tt, me.timezone) }) : tt('remind.cancelToast'));
  const reminder = !it.done_at && it.remind_at ? { remind_at: it.remind_at, reminded_at: it.reminded_at } : null;
  const remindLine = reminder && <span className={`srow-remind${reminder.reminded_at ? ' due' : ''}`}><Icon name="alarm" size={13} />{reminderText(reminder, tt, me.timezone)}</span>;
  const inner = m ? (
    <>
      <span className="dm-faces"><SenderAvatar id={m.sender_id} fallback={m.id} name={m.integration?.display_name} size={36} /></span>
      <span className="grow">
        <span className="srow-top"><b className="srow-name"><Sender id={m.sender_id} name={m.integration?.display_name} /></b><span className="srow-time">{shortWhen(m.created_at, me.timezone)}</span></span>
        {it.conversation && <span className="srow-sub">{convLabel(it.conversation, tt)}{it.root_message_id ? ` · ${tt('mentions.inThread')}` : ''}</span>}
        <span className="srow-prev">{plainText(m.body) || tt('msg.deleted')}</span>
        {remindLine}
      </span>
    </>
  ) : (
    <>
      <span className="dm-faces srow-ic"><Icon name="bookmark" size={18} /></span>
      <span className="grow">
        {it.conversation && <span className="srow-sub">{convLabel(it.conversation, tt)}</span>}
        <span className="srow-prev">{it.unavailable === 'deleted' ? tt('msg.deleted') : tt('saved.noAccess')}</span>
      </span>
    </>
  );
  return (
    <div className={`srow has-acts ${selected ? 'sel' : ''} ${m ? '' : 'gone'}`} data-testid={`saved-${it.message_id}`}>
      {to ? <Link to={to} className="srow-main" aria-current={selected ? 'page' : undefined}>{inner}</Link> : <div className="srow-main">{inner}</div>}
      <div className="srow-acts">
        {!it.done_at && m && <Menu label={tt('remind.title')} trigger={<Icon name="alarm" size={16} />}
          items={reminderMenu(tt, me.timezone, reminder, (at) => { if (at === 'custom') setCustom(true); else remind(at).catch(() => {}); }).children!} />}
        {it.done_at
          ? <button className="icon-btn" aria-label={tt('saved.markOpen')} data-tip={tt('saved.markOpen')} onClick={() => run(client.setSavedDone(it.message_id, false), tt('saved.openToast')).catch(() => {})}><Icon name="history" size={16} /></button>
          : <button className="icon-btn" aria-label={tt('saved.markDone')} data-tip={tt('saved.markDone')} onClick={() => run(client.setSavedDone(it.message_id, true), tt('saved.doneToast')).catch(() => {})}><Icon name="check" size={16} /></button>}
        <button className="icon-btn" aria-label={tt('saved.remove')} data-tip={tt('saved.remove')} onClick={() => run(client.setSaved(it.message_id, false), tt('msg.unsavedToast')).catch(() => {})}><Icon name="close" size={16} /></button>
      </div>
      {custom && <ReminderDialog tt={tt} tz={me.timezone} initial={it.remind_at} onClose={() => setCustom(false)} onSubmit={(at) => remind(at).then(() => {})} />}
    </div>
  );
}

/** Whether a saved item is the one open on the right. */
export function savedOpen(it: SavedItem, id: string | undefined, sp: URLSearchParams): boolean {
  return !!it.message && !!it.conversation && hitOpen({ message: it.message, conversation: it.conversation, root_message_id: it.root_message_id }, id, sp);
}

/** "Saved" (PRD 3.2): my own list of messages to come back to, in progress or done. */
export function SavedView() {
  const tt = useT();
  const nav = useNavigate();
  const { id } = useParams();
  const [sp] = useSearchParams();
  const { api, client, me, users } = useApp();
  useUserVersion(users); // re-render when names arrive
  const [state, setState] = useState<'open' | 'done'>('open');
  // any change, here or on another device, bumps the version: reload the first page
  const version = useStore(client, (s) => s.saved.version);
  const first = useAsync(() => api.me.saved({ state, limit: 50 }), [state, version]);
  const [more, setMore] = useState<{ items: SavedItem[]; cursor: string | null; busy: boolean }>({ items: [], cursor: null, busy: false });
  useEffect(() => setMore({ items: [], cursor: first.data?.has_more ? first.data.next_cursor : null, busy: false }), [first.data]);
  const loadMore = () => {
    if (!more.cursor || more.busy) return;
    setMore((x) => ({ ...x, busy: true }));
    api.me.saved({ state, cursor: more.cursor, limit: 50 }).then(
      (r) => setMore((x) => ({ items: [...x.items, ...r.items], cursor: r.has_more ? r.next_cursor : null, busy: false })),
      () => setMore((x) => ({ ...x, busy: false })),
    );
  };
  const items = [...(first.data?.items ?? []), ...more.items];
  const done = state === 'done';
  return (
    <SplitLayout label={tt('side.saved')} title={tt('side.saved')}
      actions={<div className="seg" role="group"><button aria-pressed={!done} onClick={() => setState('open')}>{tt('saved.inProgress')}</button><button aria-pressed={done} onClick={() => setState('done')}>{tt('saved.done')}</button></div>}
      open={id ? <ChannelView key={id} onBack={() => nav('/saved')} /> : null}
      empty={{ icon: <Icon name="bookmark" size={36} />, title: tt('saved.pickTitle'), text: tt('saved.pickHint') }}>
      {first.error && !first.data ? <ErrorBox text={errorText(tt, first.error)} onRetry={first.reload} /> : !first.data ? <Skeleton rows={4} h={48} /> : items.length === 0 ? (
        <EmptyState icon={<Illustration name={done ? 'done' : 'empty'} />} title={done ? tt('saved.noneDone') : tt('saved.none')} text={done ? tt('saved.noneDoneHint') : tt('saved.noneHint')} />
      ) : (
        <>
          {groupByDay(items, (it) => (done ? it.done_at : it.saved_at), tt, me.timezone).map((g) => (
            <section key={g.key} className="day-group"><DayHead label={g.label} />
              {g.items.map((it) => <SavedRow key={it.message_id} it={it} selected={savedOpen(it, id, sp)} />)}
            </section>
          ))}
          {more.cursor && <div className="load-more"><Button busy={more.busy} onClick={loadMore}>{tt('common.loadMore')}</Button></div>}
        </>
      )}
    </SplitLayout>
  );
}

// ---- browse ---------------------------------------------------------------

export function BrowseView() {
  const tt = useT();
  const nav = useNavigate();
  const toast = useToast();
  const { api, client, canCreateChannels } = useApp();
  const [q, setQ] = useState('');
  const [sort, setSort] = useState<'members' | 'recent'>('members');
  const [joined, setJoined] = useState<'all' | 'not_joined'>('all');
  const [dq, setDq] = useState('');
  useEffect(() => { const h = setTimeout(() => setDq(q), 250); return () => clearTimeout(h); }, [q]);
  const list = useAsync(() => api.conversations.browse({ q: dq, sort, joined, limit: 50 }), [dq, sort, joined]);
  const join = async (c: Conversation) => {
    try { const r = await api.conversations.join(c.id); client.store.setConv({ conversation: r.conversation, membership: r.membership, last_message: null }); nav(`/c/${c.id}`); } catch (e) { toast.push(errorText(tt, e), { kind: 'error' }); }
  };
  return (
    <PageFrame title={tt('browse.title')}>
      <div className="toolbar">
        <input type="search" placeholder={tt('browse.search')} aria-label={tt('browse.search')} value={q} onChange={(e) => setQ(e.target.value)} autoFocus />
        <select aria-label={tt('browse.sort')} value={sort} onChange={(e) => setSort(e.target.value as 'members' | 'recent')}><option value="members">{tt('browse.sortMembers')}</option><option value="recent">{tt('browse.sortRecent')}</option></select>
        <select aria-label={tt('browse.filter')} value={joined} onChange={(e) => setJoined(e.target.value as 'all' | 'not_joined')}><option value="all">{tt('browse.all')}</option><option value="not_joined">{tt('browse.notJoined')}</option></select>
        {canCreateChannels && <Link className="btn" to="/browse" onClick={(e) => { e.preventDefault(); window.dispatchEvent(new CustomEvent('app:new-channel')); }}>{tt('side.createChannel')}</Link>}
      </div>
      {list.error ? <ErrorBox text={errorText(tt, list.error)} onRetry={list.reload} /> : list.loading && !list.data ? <Skeleton rows={6} h={36} /> : !list.data?.items.length ? (
        <EmptyState icon={<Illustration name="empty" />} title={tt('browse.none')} text={tt('browse.noneHint')} />
      ) : list.data.items.map(({ conversation: c, is_member }) => (
        <div key={c.id} className="list-row">
          <Icon name="hashtag" size={16} />
          <Link to={`/c/${c.id}`} className="grow" style={{ color: 'inherit', textDecoration: 'none' }}>
            <b>{c.name}</b>{c.archived_at && <span className="badge" style={{ marginInlineStart: 8 }}>{tt('browse.archived')}</span>}
            <div className="sub">{tt('browse.members', { count: c.member_count })}{c.topic ? ` · ${c.topic}` : ''}</div>
          </Link>
          {is_member ? <span className="badge ok">{tt('browse.joined')}</span> : <Button onClick={() => join(c)}>{tt('chan.join')}</Button>}
        </div>
      ))}
    </PageFrame>
  );
}

// ---- search ---------------------------------------------------------------

export function Highlight({ text, terms }: { text: string; terms: string[] }) {
  const parts = useMemo(() => {
    const ts = terms.filter((t) => t.length > 1).map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'));
    if (!ts.length) return [text];
    return text.split(new RegExp(`(${ts.join('|')})`, 'ig'));
  }, [text, terms]);
  return <>{parts.map((p, i) => (i % 2 === 1 ? <mark key={i} className="hit">{p}</mark> : <span key={i}>{p}</span>))}</>;
}

/** Where a search result opens beside the results: the query and filters stay in the address. */
export function searchPath(h: SearchHit, sp: URLSearchParams): string {
  const p = new URLSearchParams(sp);
  for (const k of ['seq', 'thread', 'panel']) p.delete(k);
  if (h.root_message_id) p.set('thread', h.root_message_id); else p.set('seq', String(h.message.seq));
  return `/search/${h.conversation.id}?${p.toString()}`;
}

export function SearchView() {
  const tt = useT();
  const nav = useNavigate();
  const { id } = useParams();
  const { api, client } = useApp();
  const [sp, setSp] = useSearchParams();
  const q = sp.get('q') ?? '';
  const inConv = sp.get('in') ?? '';
  const from = sp.get('from') ?? '';
  const hasFile = sp.get('file') === '1';
  const after = sp.get('after') ?? '';
  const before = sp.get('before') ?? '';
  const [text, setText] = useState(q);
  const [offline, setOffline] = useState(typeof navigator !== 'undefined' && !navigator.onLine);
  const [filters, setFilters] = useState(false);
  const convs = useStore(client, (s) => s.conversations);
  const [hits, setHits] = useState<SearchHit[]>([]);
  const [more, setMore] = useState<string | null>(null);
  const [state, setState] = useState<{ loading: boolean; error: unknown }>({ loading: false, error: null });
  const [fromUser, setFromUser] = useState<import('@app/client-sdk').User[]>([]);

  useEffect(() => { const on = () => setOffline(false), off = () => setOffline(true); addEventListener('online', on); addEventListener('offline', off); return () => { removeEventListener('online', on); removeEventListener('offline', off); }; }, []);
  // debounce typing, 300ms (DESIGN_SYSTEM section 8)
  useEffect(() => {
    if (text === q) return;
    const h = setTimeout(() => setSp((p) => { text ? p.set('q', text) : p.delete('q'); return p; }, { replace: true }), 300);
    return () => clearTimeout(h);
  }, [text]); // eslint-disable-line react-hooks/exhaustive-deps
  // only the latest request may write: an older query, or a "load more" for old filters, can answer later
  const reqId = useRef(0);
  const run = (cursor?: string) => {
    const my = ++reqId.current;
    if (!searchable(q)) { setHits([]); setMore(null); setState({ loading: false, error: null }); return; }
    setState({ loading: true, error: null });
    api.search.messages({ q: q.trim(), in: inConv ? [inConv] : undefined, from: from || undefined, has_file: hasFile || undefined, created_after: after ? new Date(after).toISOString() : undefined, created_before: before ? new Date(before).toISOString() : undefined, cursor, limit: 25 })
      .then((r) => { if (my !== reqId.current) return; setHits((h) => (cursor ? [...h, ...r.items] : r.items)); setMore(r.has_more ? r.next_cursor : null); setState({ loading: false, error: null }); },
        (error) => { if (my === reqId.current) setState({ loading: false, error }); });
  };
  useEffect(() => run(), [q, inConv, from, hasFile, after, before]); // eslint-disable-line react-hooks/exhaustive-deps
  const set = (k: string, v: string) => setSp((p) => { v ? p.set(k, v) : p.delete(k); return p; }, { replace: true });
  const terms = q.split(/\s+/).filter(Boolean);
  const activeFilters = [inConv, from, hasFile ? '1' : '', after, before].filter(Boolean).length;
  const back = () => { const p = new URLSearchParams(sp); for (const k of ['seq', 'thread', 'panel']) p.delete(k); nav(`/search?${p.toString()}`); };
  return (
    <SplitLayout wide label={tt('search.title')} title={tt('search.title')}
      actions={<Button className="sm" onClick={() => setFilters((f) => !f)} aria-expanded={filters}>{tt('search.filters')}{activeFilters > 0 && <span className="pill quiet">{activeFilters}</span>}</Button>}
      toolbar={<input type="search" autoFocus placeholder={tt('search.placeholder')} aria-label={tt('search.placeholder')} value={text} onChange={(e) => setText(e.target.value)} />}
      open={id ? <ChannelView key={id} onBack={back} /> : null}
      empty={{ icon: <Icon name="search" size={36} />, title: tt('search.pickTitle'), text: tt('search.pickHint') }}>
      {filters && (
        <div className="split-filters">
          <div className="field"><label htmlFor="s-in">{tt('search.in')}</label>
            <select id="s-in" value={inConv} onChange={(e) => set('in', e.target.value)}><option value="">{tt('common.all')}</option>
              {Object.values(convs).filter((e) => e.conversation.name).map((e) => <option key={e.conversation.id} value={e.conversation.id}>#{e.conversation.name}</option>)}</select></div>
          <div className="field"><label>{tt('search.from')}</label>
            <UserPicker selected={fromUser} max={1} onChange={(u) => { setFromUser(u); set('from', u[0]?.id ?? ''); }} /></div>
          <div className="fpair">
            <div className="field"><label htmlFor="s-a">{tt('search.after')}</label><input id="s-a" type="date" value={after} onChange={(e) => set('after', e.target.value)} /></div>
            <div className="field"><label htmlFor="s-b">{tt('search.before')}</label><input id="s-b" type="date" value={before} onChange={(e) => set('before', e.target.value)} /></div>
          </div>
          <div className="check-row"><input id="s-f" type="checkbox" checked={hasFile} onChange={(e) => set('file', e.target.checked ? '1' : '')} /><label htmlFor="s-f">{tt('search.hasFile')}</label></div>
        </div>
      )}
      {offline ? <EmptyState icon={<Illustration name="offline" />} title={tt('search.offline')} /> : !searchable(q) ? (
        <EmptyState icon={<Illustration name="search" />} title={tt('search.start')} text={tt('search.tips')} />
      ) : state.error ? <ErrorBox text={errorText(tt, state.error)} onRetry={() => run()} /> : state.loading && !hits.length ? <Skeleton rows={6} h={48} /> : !hits.length ? (
        <EmptyState icon={<Illustration name="search" />} title={tt('search.none')} text={tt('search.tips')} />
      ) : <>
        {hits.map((h) => <HitRow key={h.message.id} h={h} to={searchPath(h, sp)} selected={hitOpen(h, id, sp)} terms={terms} />)}
        {more && <div className="pager"><Button busy={state.loading} onClick={() => run(more)}>{tt('common.loadMore')}</Button></div>}
      </>}
    </SplitLayout>
  );
}
