import { type ConvEntry } from '@app/client-sdk';
import { useUserVersion } from '../../lib/users';
import { Icon } from '../../components/Icon';
import { useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import { Link, NavLink, useNavigate, useParams } from 'react-router-dom';
import { brand } from '../../brand.generated';
import { Avatar, ContextMenu, Menu, Skeleton } from '../../components/ui';
import { useT } from '../../i18n';
import { useApp, useStore } from '../../lib/app';
import { badge, dmTitle, groupConversations, isChannel, isMuted } from '../../lib/conversations';
import { modKey } from '../../lib/shortcuts';
import { loadAdmin, preloadAdminWhenIdle } from '../admin/load';
import { StatusEmoji, UserStatus } from '../../components/StatusEmoji';
import { useCustomStatus } from '../../lib/status';
import { StatusDialog } from './StatusDialog';
import { drafts } from '../../lib/drafts';
import { useSections } from './sections';

/** Red badges summed over every conversation I am in: what the dock / taskbar badge shows. */
export function attentionTotal(convs: Record<string, ConvEntry>): number {
  return Object.values(convs).reduce((n, e) => {
    if (!e.membership || e.membership.left_at) return n;
    const b = rowBadge(e);
    return b.kind === 'mention' || b.kind === 'direct' ? n + b.n : n;
  }, 0);
}

/**
 * Which badge a sidebar row shows. Mentions are red. A DM or group DM is addressed to me, so any unread
 * message there is red too (unless muted). Other unread channel messages get a neutral count.
 */
export function rowBadge(e: ConvEntry): { kind: 'mention' | 'direct' | 'quiet' | 'muted' | null; n: number } {
  const m = e.membership!;
  const direct = !isChannel(e);
  if (m.mention_count > 0) return { kind: 'mention', n: direct ? Math.max(m.mention_count, m.unread_count) : m.mention_count };
  if (isMuted(e)) return { kind: 'muted', n: 0 };
  if (m.unread_count > 0) return direct ? { kind: 'direct', n: m.unread_count } : { kind: 'quiet', n: m.unread_count };
  return { kind: null, n: 0 };
}

export function ConvRow({ e, name, selected, presence, statusOf, draft, onContextMenu }: { e: ConvEntry; name: string; selected: boolean; presence?: 'online' | 'away' | 'offline'; /** DMs: whose custom status to show */ statusOf?: string; /** an unsent draft is waiting here */ draft?: boolean; onContextMenu?: (ev: React.MouseEvent) => void }) {
  const tt = useT();
  const m = e.membership!;
  const unread = m.unread_count > 0 || m.mention_count > 0;
  const b = rowBadge(e);
  const c = e.conversation;
  const other = c.type === 'dm' ? (c.participant_ids ?? []).find((x) => x) : undefined;
  return (
    <NavLink to={`/c/${c.id}`} className={`row ${unread ? 'unread' : ''} ${selected ? 'sel' : ''} ${isMuted(e) ? 'muted' : ''}`} aria-current={selected ? 'page' : undefined} data-testid={`conv-${c.id}`} onContextMenu={onContextMenu}>
      {isChannel(e) ? (c.type === 'private_channel' ? <Icon name="lock-2" size={15} fill={selected} /> : <Icon name="hashtag" size={15} />) : <Avatar id={other ?? c.id} name={name} size={20} online={c.type === 'dm' ? presence : undefined} />}
      <span className="nm">{name}</span>
      {statusOf && <UserStatus userId={statusOf} />}
      {draft && !selected && <span className="draft-mark" title={tt('side.draft')} aria-label={tt('side.draft')} role="img"><Icon name="pencil" size={13} /></span>}
      {b.kind === 'mention' ? <span className="pill" aria-label={`${b.n} mentions`}>{badge(b.n)}</span>
        : b.kind === 'direct' ? <span className="pill" aria-label={tt('dms.unreadCount', { count: b.n })}>{badge(b.n)}</span>
        : b.kind === 'muted' ? <Icon name="notification-off" size={14} className="muted-ic" />
        : b.kind === 'quiet' ? <span className="pill quiet">{badge(b.n)}</span> : null}
    </NavLink>
  );
}

export function Sidebar({ open, onNavigate, onSearch, onNew, onBrowse, onShortcuts }: { open: boolean; onNavigate: () => void; onSearch: () => void; onNew: (k: 'channel' | 'dm') => void; onBrowse: () => void; onShortcuts: () => void }) {
  const tt = useT();
  const nav = useNavigate();
  const { id: activeId } = useParams();
  const { api, client, me, setMe, users, workspace, prefs, isAdmin, isGuest, canCreateChannels, logout } = useApp();
  useUserVersion(users); // re-render when names arrive
  useEffect(() => { if (isAdmin) preloadAdminWhenIdle(); }, [isAdmin]);
  const convs = useStore(client, (s) => s.conversations);
  const presence = useStore(client, (s) => s.presence);
  const synced = useStore(client, (s) => s.synced);
  const threads = useStore(client, (s) => s.myThreads);
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>({});
  const myStatus = useCustomStatus(me.id);
  useSyncExternalStore(drafts.subscribe, drafts.getVersion); // re-render when a draft appears or goes
  const [statusOpen, setStatusOpen] = useState(false);
  const unreadFirst = !!(prefs.ui?.sidebar as { unread_first?: boolean } | undefined)?.unread_first;
  const nameOf = (e: ConvEntry) => dmTitle(e, me.id, (id) => users.get(id), tt);
  const sections = useStore(client, (s) => s.sections);
  const groups = useMemo(() => groupConversations(convs, { unreadFirst, name: nameOf, sections }), [convs, unreadFirst, sections, users.getVersion()]); // eslint-disable-line react-hooks/exhaustive-deps
  const sec = useSections(sections);
  const [rowMenu, setRowMenu] = useState<{ x: number; y: number; e: ConvEntry } | null>(null);
  const dmUsers = useMemo(() => [...new Set(Object.values(convs).flatMap((e) => (e.conversation.type === 'dm' ? e.conversation.participant_ids ?? [] : [])))].filter((x) => x !== me.id), [convs, me.id]);

  useEffect(() => {
    users.ensure(Object.values(convs).flatMap((e) => e.conversation.participant_ids ?? []));
  }, [convs, users]);
  const dmKey = dmUsers.join(',');
  useEffect(() => {
    // my own presence too: a status set on another device shows up here
    const ids = [me.id, ...dmUsers];
    client.subscribePresence(ids);
    api.presence(ids.slice(0, 100)).then((r) => r.items.forEach((p) => client.store.setPresence(p.user_id, { status: p.status, dnd_active: p.dnd_active, custom_status: p.custom_status ?? null })), () => {});
    return () => client.unsubscribePresence(ids);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [dmKey]);

  const threadUnread = Object.values(threads).filter((t) => t.membership.unread_count > 0).length;
  // red total of the DM badges below, so a direct message is visible even with the DM section collapsed
  const dmUnread = Object.values(convs).reduce((n, e) => { if (!e.membership || e.membership.left_at || isChannel(e)) return n; const b = rowBadge(e); return b.kind === 'mention' || b.kind === 'direct' ? n + b.n : n; }, 0);
  // reminders that have fired on saved messages still in progress (PRD 3.2)
  const remindersDue = useStore(client, (s) => Object.values(s.saved.reminders).filter((r) => r.reminded_at).length);
  const mentionTotal = Object.values(convs).reduce((n, e) => n + (e.membership?.mention_count ?? 0), 0);
  const section = (key: string, label: string, list: ConvEntry[], actions?: React.ReactNode, empty?: string) => (
    <div key={key} data-section={key}>
      <div className="side-head">
        <button className="collapse" aria-expanded={!collapsed[key]} onClick={() => setCollapsed((c) => ({ ...c, [key]: !c[key] }))}>
          {collapsed[key] ? <Icon name="arrow-right-s" size={14} /> : <Icon name="arrow-down-s" size={14} />}{label}
        </button>
        <span className="grow" />{actions}
      </div>
      {!collapsed[key] && (
        <div className="side-list">
          {!list.length && empty && <div className="side-empty">{empty}</div>}
          {list.map((e) => {
            const peer = e.conversation.type === 'dm' ? (e.conversation.participant_ids ?? []).find((x) => x !== me.id) ?? me.id : undefined;
            return <ConvRow key={e.conversation.id} e={e} name={nameOf(e)} selected={activeId === e.conversation.id}
              presence={peer ? presence[peer]?.status ?? 'offline' : undefined} statusOf={peer} draft={drafts.has(`conv:${e.conversation.id}`)}
              onContextMenu={(ev) => { if (ev.shiftKey) return; ev.preventDefault(); setRowMenu({ x: ev.clientX, y: ev.clientY, e }); }} />;
          })}
        </div>
      )}
    </div>
  );
  const empty = !groups.channels.length && !groups.starred.length && !groups.dms.length;

  return (
    <nav className={`side ${open ? 'open' : ''}`} aria-label={tt('side.label')} onClick={(e) => { if ((e.target as HTMLElement).closest('a')) onNavigate(); }}>
      <div className="side-top">
        <Link to="/" className="ws-logo" aria-label={workspace.name}><img src={brand.logoUrl} alt="" /></Link>
        <span className="ws-name">{workspace.name}</span>
        <button className="icon-btn side-new" aria-label={tt('side.newMessage')} onClick={() => onNew('dm')}><Icon name="edit-box" size={17} /></button>
      </div>
      <button className="side-search" onClick={onSearch}><Icon name="search" size={15} /><span className="ph">{tt('side.search', { workspace: workspace.name })}</span><span className="kbd">{modKey()}K</span></button>
      <div className="side-scroll">
        <div className="side-nav">
          <NavLink to="/threads" className={({ isActive }) => `row ${threadUnread ? 'unread' : ''} ${isActive ? 'sel' : ''}`}>{({ isActive }) => <><Icon name="chat-thread" size={15} fill={isActive} /><span className="nm">{tt('side.threads')}</span>{threadUnread > 0 && <span className="pill">{badge(threadUnread)}</span>}</>}</NavLink>
          <NavLink to="/dms" className={({ isActive }) => `row ${dmUnread ? 'unread' : ''} ${isActive ? 'sel' : ''}`}>{({ isActive }) => <><Icon name="message-2" size={15} fill={isActive} /><span className="nm">{tt('side.dms')}</span>{dmUnread > 0 && <span className="pill">{badge(dmUnread)}</span>}</>}</NavLink>
          <NavLink to="/mentions" className={({ isActive }) => `row ${isActive ? 'sel' : ''}`}>{({ isActive }) => <><Icon name="at" size={15} fill={isActive} /><span className="nm">{tt('side.mentions')}</span>{mentionTotal > 0 && <span className="pill">{badge(mentionTotal)}</span>}</>}</NavLink>
          <NavLink to="/saved" className={({ isActive }) => `row ${isActive ? 'sel' : ''}`}>{({ isActive }) => <><Icon name="bookmark" size={15} fill={isActive} /><span className="nm">{tt('side.saved')}</span>{remindersDue > 0 && <span className="pill" aria-label={tt('remind.dueCount', { count: remindersDue })} title={tt('remind.dueCount', { count: remindersDue })}>{badge(remindersDue)}</span>}</>}</NavLink>
          <NavLink to="/search" className={({ isActive }) => `row ${isActive ? 'sel' : ''}`}>{({ isActive }) => <><Icon name="search" size={15} fill={isActive} /><span className="nm">{tt('rail.search')}</span></>}</NavLink>
          {isAdmin && <NavLink to="/admin" className="row" onPointerEnter={() => void loadAdmin().catch(() => {})} onFocus={() => void loadAdmin().catch(() => {})}><Icon name="shield-user" size={15} /><span className="nm">{tt('rail.admin')}</span></NavLink>}
        </div>
        {!synced && empty ? <Skeleton rows={8} /> : (
          <>
            {groups.starred.length > 0 && section('starred', tt('side.starred'), groups.starred)}
            {groups.sections.map(({ section: s, list }, i) => section(`sec:${s.id}`, s.name, list,
              <Menu label={tt('section.menu', { name: s.name })} align="start" trigger={<Icon name="more" size={15} />} items={sec.headerItems(s, i)} />,
              tt('section.empty')))}
            {section('channels', tt('side.channels'), groups.channels,
              <Menu label={tt('side.channelsMenu')} align="start" trigger={<Icon name="add" size={15} />} items={[
                { label: tt('side.browse'), hidden: isGuest, onSelect: onBrowse }, ...(canCreateChannels ? [{ label: tt('side.createChannel'), onSelect: () => onNew('channel') }] : []),
                { label: tt('section.create'), sep: true, onSelect: sec.startCreate },
              ]} />)}
            {section('dms', tt('side.dms'), groups.dms, <button className="icon-btn" aria-label={tt('side.newMessage')} onClick={() => onNew('dm')}><Icon name="add" size={15} /></button>)}
            {empty && !isGuest && (
              <div style={{ padding: '12px 16px', color: 'var(--side-mute)', fontSize: 13 }}>
                {tt('side.empty')} <button className="link-btn" style={{ color: 'var(--side-strong)' }} onClick={() => { onBrowse(); nav('/browse'); }}>{tt('side.browse')}</button>
              </div>
            )}
          </>
        )}
      </div>
      <div className="side-foot">
        <Menu label={tt('rail.account')} align="start" up triggerClass="me-btn" trigger={<>
          <Avatar id={me.id} name={me.display_name} size={32} online={presence[me.id]?.status ?? 'online'} />
          <span className="me-who"><b>{me.display_name}</b><small>{myStatus ? <><StatusEmoji cs={myStatus} /> {myStatus.text}</> : me.title || me.email}</small></span>
        </>} items={[
          { label: me.display_name, onSelect: () => nav('/settings/profile'), icon: <Icon name="account-circle" size={15} /> },
          { label: myStatus ? tt('status.edit') : tt('status.set'), onSelect: () => setStatusOpen(true), icon: <Icon name="emotion-happy" size={15} /> },
          ...(myStatus ? [{ label: tt('status.clear'), onSelect: () => void api.me.clearStatus().then(() => { client.store.setPresence(me.id, { ...(client.store.getState().presence[me.id] ?? { status: 'online' as const, dnd_active: false }), custom_status: null }); setMe({ ...me, custom_status: null }); }, () => {}), icon: <Icon name="close" size={15} /> }] : []),
          { label: tt('rail.shortcuts'), onSelect: onShortcuts, icon: <Icon name="keyboard" size={15} /> },
          { label: tt('auth.signOut'), onSelect: () => void logout(), icon: <Icon name="logout-box-r" size={15} /> },
        ]} />
        <NavLink to="/settings/profile" className={({ isActive }) => `icon-btn ${isActive ? 'on' : ''}`} aria-label={tt('rail.settings')}>{({ isActive }) => <Icon name="settings-4" size={18} fill={isActive} />}</NavLink>
      </div>
      {statusOpen && <StatusDialog current={myStatus} onClose={() => setStatusOpen(false)} />}
      {rowMenu && <ContextMenu at={rowMenu} items={sec.rowItems(rowMenu.e)} label={tt('section.rowMenu', { name: nameOf(rowMenu.e) })} onClose={() => setRowMenu(null)} />}
      {sec.dialogs}
    </nav>
  );
}
