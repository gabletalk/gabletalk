import { PageBoundary } from '../../components/ErrorBoundary';
import { Icon } from '../../components/Icon';
import { useEffect, useRef, useState } from 'react';
import { Outlet, useLocation, useNavigate, useParams } from 'react-router-dom';
import { brand } from '../../brand.generated';
import { useT } from '../../i18n';
import { useApp, useStore } from '../../lib/app';
import { groupConversations, orderedIds } from '../../lib/conversations';
import { useGlobalShortcuts } from '../../lib/shortcuts';
import { NewConversationDialog, QuickSwitcher, ShortcutsDialog } from './Dialogs';
import { Sidebar, attentionTotal } from './Sidebar';
import { onDesktopNavigate, setDesktopBadge } from '../../lib/desktop';
import { useUpdateAvailable } from '../../lib/version';
import { ModuleOverlays } from '../../ext';
import { MCPNoticeBanner } from './AIApps';

/** Shown once the server was upgraded while this page was open: refreshing loads the new version. */
export function UpdateBanner() {
  const tt = useT();
  if (!useUpdateAvailable()) return null;
  return (
    <div className="banner update" role="status">
      {tt('banner.update')} <button type="button" className="banner-action" onClick={() => location.reload()}>{tt('banner.reload')}</button>
    </div>
  );
}

export function ConnectionBanner() {
  const tt = useT();
  const { client } = useApp();
  const status = useStore(client, (s) => s.status);
  const synced = useStore(client, (s) => s.synced);
  const [online, setOnline] = useState(typeof navigator === 'undefined' ? true : navigator.onLine);
  useEffect(() => {
    const on = () => setOnline(true), off = () => setOnline(false);
    window.addEventListener('online', on); window.addEventListener('offline', off);
    return () => { window.removeEventListener('online', on); window.removeEventListener('offline', off); };
  }, []);
  if (!online || status === 'disconnected') return <div className="banner offline" role="status">{tt('banner.offline')}</div>;
  if (status === 'connecting' || (status === 'syncing' && !synced)) return <div className="banner" role="status">{tt('banner.connecting')}</div>;
  if (status === 'syncing') return <div className="banner" role="status">{tt('banner.syncing')}</div>;
  return null;
}

export function Shell() {
  const tt = useT();
  const nav = useNavigate();
  const loc = useLocation();
  const { id: activeId } = useParams();
  const { client, prefs } = useApp();
  const convs = useStore(client, (s) => s.conversations);
  const [sideOpen, setSideOpen] = useState(false);
  const [dialog, setDialog] = useState<null | 'quick' | 'shortcuts' | { kind: 'channel' | 'dm' }>(null);
  useEffect(() => {
    const open = () => setDialog({ kind: 'channel' });
    const openDm = () => setDialog({ kind: 'dm' });
    window.addEventListener('app:new-channel', open);
    window.addEventListener('app:new-dm', openDm);
    return () => { window.removeEventListener('app:new-channel', open); window.removeEventListener('app:new-dm', openDm); };
  }, []);

  useEffect(() => { setSideOpen(false); }, [loc.pathname]);
  useEffect(() => { document.title = brand.name; }, []);
  // desktop shell: dock / taskbar badge, and deep links or notification clicks open in-app paths
  const attention = attentionTotal(convs);
  useEffect(() => { setDesktopBadge(attention); }, [attention]);
  useEffect(() => () => setDesktopBadge(0), []);
  useEffect(() => onDesktopNavigate((p) => nav(p)), [nav]);
  useEffect(() => {
    if (!activeId) return;
    try {
      const r: string[] = JSON.parse(localStorage.getItem('recents') ?? '[]');
      localStorage.setItem('recents', JSON.stringify([activeId, ...r.filter((x) => x !== activeId)].slice(0, 20)));
    } catch { /* ignore */ }
  }, [activeId]);

  const current = useRef(activeId);
  current.current = activeId;
  const unreadFirst = !!(prefs.ui?.sidebar as { unread_first?: boolean } | undefined)?.unread_first;
  const order = () => orderedIds(groupConversations(convs, { unreadFirst, name: (e) => e.conversation.name ?? '', sections: client.store.getState().sections }));
  useGlobalShortcuts({
    quick: () => setDialog('quick'),
    list: () => setDialog('shortcuts'),
    search: () => nav('/search'),
    step: (dir, unreadOnly) => {
      // `current` and not `activeId`: a second key press can arrive before the route change re-renders
      const cur = current.current;
      let ids = order();
      if (unreadOnly) ids = ids.filter((i) => i === cur || (convs[i]?.membership?.unread_count ?? 0) > 0);
      if (!ids.length) return;
      const idx = ids.indexOf(cur ?? '');
      const next = ids[(idx + dir + ids.length) % ids.length];
      if (next) { current.current = next; nav(`/c/${next}`); }
    },
    markRead: () => { if (activeId) void client.markRead(activeId); },
  });

  return (
    <div className="app">
      <Sidebar open={sideOpen} onNavigate={() => setSideOpen(false)} onSearch={() => setDialog('quick')} onNew={(kind) => setDialog({ kind })} onBrowse={() => nav('/browse')} onShortcuts={() => setDialog('shortcuts')} />
      <div className="main-col">
        <ConnectionBanner />
        <UpdateBanner />
        <MCPNoticeBanner />
        <button className="icon-btn menu-btn" aria-label={tt('side.open')} onClick={() => setSideOpen((o) => !o)}><Icon name="menu" size={18} /></button>
        <PageBoundary><Outlet /></PageBoundary>
      </div>
      <ModuleOverlays />
      {dialog === 'quick' && <QuickSwitcher onClose={() => setDialog(null)} />}
      {dialog === 'shortcuts' && <ShortcutsDialog onClose={() => setDialog(null)} />}
      {dialog && typeof dialog === 'object' && <NewConversationDialog kind={dialog.kind} onClose={() => setDialog(null)} />}
    </div>
  );
}
