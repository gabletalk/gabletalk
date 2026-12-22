import type { MeResponse } from '@app/client-sdk';
import { Illustration } from './components/Illustration';
import { Suspense, lazy, useCallback, useEffect, useState } from 'react';
import { BrowserRouter, Navigate, Outlet, Route, Routes, useLocation, useNavigate, useOutletContext } from 'react-router-dom';
import { EmptyState, ErrorBox, Skeleton } from './components/ui';
import { errorText, useT } from './i18n';
import { api, setUnauthHandler } from './lib/api';
import { AppProvider, useApp, useStore } from './lib/app';
import { ChangePasswordPage, ForgotPage, ResetPage } from './pages/auth/Password';
import { InvitePage } from './pages/auth/Invite';
import { LoginPage } from './pages/auth/Login';
import { ChannelView } from './pages/app/ChannelView';
import { BrowseView, MentionsView, SavedView, SearchView, ThreadsView } from './pages/app/Lists';
import { DmsView } from './pages/app/DmsView';
import { ConnectPage } from './pages/app/AIApps';
import { LicensesPage, PrivacyPage, SettingsPage } from './pages/app/Settings';
import { Shell } from './pages/app/Shell';
import { groupConversations, orderedIds } from './lib/conversations';
import { loadAdmin, loadedAdmin } from './pages/admin/load';
import { modulePublicPages } from './ext';

const LazyAdmin = lazy(loadAdmin);
/** Renders the admin console directly when its chunk is already loaded (no Suspense fallback flash). */
function AdminRoute() {
  const Loaded = loadedAdmin();
  if (Loaded) return <Loaded />;
  return <Suspense fallback={<div className="auth-page"><Skeleton rows={5} /></div>}><LazyAdmin /></Suspense>;
}

/** Loads /me once; anonymous users go to the login page, remembering where they wanted to go. */
function AuthGate() {
  const tt = useT();
  const nav = useNavigate();
  const loc = useLocation();
  const [state, setState] = useState<{ me?: MeResponse; error?: unknown }>({});
  const load = useCallback(() => {
    setState({});
    api.me.get().then((me) => setState({ me }), (error) => {
      const code = (error as { code?: string }).code;
      if (code === 'UNAUTHENTICATED' || code === 'SESSION_EXPIRED') nav(`/login?next=${encodeURIComponent(loc.pathname + loc.search)}`, { replace: true });
      else setState({ error });
    });
  }, [nav, loc.pathname, loc.search]);
  useEffect(() => { setUnauthHandler(() => nav(`/login?next=${encodeURIComponent(location.pathname + location.search)}`, { replace: true })); }, [nav]);
  useEffect(load, []); // eslint-disable-line react-hooks/exhaustive-deps
  if (state.error) return <div className="auth-page"><div className="auth-card"><ErrorBox text={errorText(tt, state.error)} onRetry={load} /></div></div>;
  if (!state.me) return <div className="auth-page"><Skeleton rows={4} /></div>;
  if (state.me.user.must_change_password && loc.pathname !== '/change-password') return <Navigate to="/change-password" replace />;
  return <Outlet context={state.me} />;
}

function AppLayout() {
  const me = useOutletContext<MeResponse>();
  const nav = useNavigate();
  const onAuthLost = useCallback(() => nav('/login', { replace: true }), [nav]);
  return <AppProvider me={me} onAuthLost={onAuthLost}><Outlet /></AppProvider>;
}

function HomeRedirect() {
  const tt = useT();
  const { client, prefs } = useApp();
  const convs = useStore(client, (s) => s.conversations);
  const synced = useStore(client, (s) => s.synced);
  const g = groupConversations(convs, { unreadFirst: false, name: (e) => e.conversation.name ?? '' });
  const defaultChannel = Object.values(convs).find((e) => e.membership && e.conversation.is_default) ?? g.channels[0];
  void prefs;
  if (defaultChannel) return <Navigate to={`/c/${defaultChannel.conversation.id}`} replace />;
  const first = orderedIds(g)[0];
  if (first) return <Navigate to={`/c/${first}`} replace />;
  if (!synced) return <div className="center"><Skeleton rows={8} /></div>;
  return <div className="center"><EmptyState icon={<Illustration name="empty" />} title={tt('home.emptyTitle')} text={tt('home.emptyText')} /></div>;
}

function NotFound() {
  const tt = useT();
  const nav = useNavigate();
  return <div className="center"><EmptyState icon={<Illustration name="empty" />} title={tt('nf.title')} text={tt('nf.text')} action={<button className="btn" onClick={() => nav('/')}>{tt('nf.home')}</button>} /></div>;
}

export function AppRoutes() {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route path="/invite/:token" element={<InvitePage />} />
      <Route path="/forgot" element={<ForgotPage />} />
      <Route path="/reset" element={<ResetPage />} />
      <Route path="/reset-password/:token" element={<ResetPage />} />
      {modulePublicPages.map((p) => <Route key={p.path} path={p.path} element={<p.component />} />)}
      <Route element={<AuthGate />}>
        <Route path="/change-password" element={<ChangePasswordPage />} />
        <Route element={<AppLayout />}>
          <Route element={<Shell />}>
            <Route index element={<HomeRedirect />} />
            <Route path="c/:id" element={<ChannelView />} />
            <Route path="threads" element={<ThreadsView />} />
            <Route path="threads/:id" element={<ThreadsView />} />
            <Route path="dms" element={<DmsView />} />
            <Route path="dms/:id" element={<DmsView />} />
            <Route path="mentions" element={<MentionsView />} />
            <Route path="mentions/:id" element={<MentionsView />} />
            <Route path="saved" element={<SavedView />} />
            <Route path="saved/:id" element={<SavedView />} />
            <Route path="browse" element={<BrowseView />} />
            <Route path="search" element={<SearchView />} />
            <Route path="search/:id" element={<SearchView />} />
            <Route path="settings/:tab?" element={<SettingsPage />} />
            <Route path="legal/privacy" element={<PrivacyPage />} />
            <Route path="legal/licenses" element={<LicensesPage />} />
            <Route path="*" element={<NotFound />} />
          </Route>
          <Route path="admin/*" element={<AdminRoute />} />
          <Route path="connect/authorize" element={<ConnectPage />} />
        </Route>
      </Route>
    </Routes>
  );
}

export default function App() {
  return <BrowserRouter><AppRoutes /></BrowserRouter>;
}
