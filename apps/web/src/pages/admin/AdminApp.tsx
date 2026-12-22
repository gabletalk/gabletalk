import { NavLink, Navigate, Route, Routes } from 'react-router-dom';
import { brand } from '../../brand.generated';
import { Icon, type IconName } from '../../components/Icon';
import { EmptyState } from '../../components/ui';
import { useT } from '../../i18n';
import { useApp } from '../../lib/app';
import { AIAppsPage } from './AIApps';
import { Audit } from './Audit';
import { BotsPage } from './Bots';
import { Channels } from './Channels';
import { Dashboard } from './Dashboard';
import { CustomEmojiPage } from './Emoji';
import { Members } from './Members';
import { RetentionPage } from './Retention';
import { Services } from './Services';
import { WorkspaceSettings } from './Settings';
import { Webhooks } from './Webhooks';
import { PageBoundary } from '../../components/ErrorBoundary';
import { moduleAdminPages } from '../../ext';
import { UpdateBanner } from '../app/Shell';
import '../../styles/admin.css';

export default function AdminApp() {
  const tt = useT();
  const { isAdmin, isOwner, workspace } = useApp();
  if (!isAdmin) {
    return <div className="admin-forbidden"><EmptyState title={tt('admin.forbiddenTitle')} text={tt('admin.forbiddenText')} action={<a className="btn" href="/">{tt('admin.backToApp')}</a>} /></div>;
  }
  const modulePages = moduleAdminPages.filter((m) => isOwner || !m.ownerOnly);
  const nav: Array<[string, string, IconName]> = [
    ['dashboard', 'admin.dashboard', 'dashboard-3'], ['members', 'admin.members', 'team'], ['channels', 'admin.channels', 'hashtag'],
    ['settings', 'admin.workspaceSettings', 'settings-4'],
    // Third-party service credentials are owner-only; admins do not see the page.
    ...(isOwner ? [['services', 'svc.title', 'hard-drive-3'] as [string, string, IconName]] : []),
    // Message retention deletes content for good: owner only, like the API.
    ...(isOwner ? [['retention', 'retention.title', 'history'] as [string, string, IconName]] : []),
    ['emoji', 'emoji.title', 'emoji-sticker'], ['webhooks', 'admin.webhooks', 'plug'], ['bots', 'bots.title', 'robot-2'], ['ai-apps', 'mcp.adminTitle', 'link'],
    // pages of optional modules
    ...modulePages.map((m) => [m.path, m.title, m.icon] as [string, string, IconName]),
    ['audit', 'admin.audit', 'file-list-3'],
  ];
  return (
    <div className="admin" data-density="compact">
      <nav className="side admin-nav" aria-label={tt('admin.navLabel')}>
        <div className="side-top">
          <span className="ws-logo"><img src={brand.logoUrl} alt="" /></span>
          <span className="ws-name">{workspace.name}</span>
          <span className="tag-admin">{tt('admin.tag')}</span>
        </div>
        <div className="admin-links">
          {nav.map(([to, key, icon]) => <NavLink key={to} to={`/admin/${to}`} title={tt(key)} aria-label={tt(key)} className={({ isActive }) => `row ${isActive ? 'sel' : ''}`}>{({ isActive }) => <><Icon name={icon} size={16} fill={isActive} /><span className="nm">{tt(key)}</span></>}</NavLink>)}
        </div>
        <div className="grow" />
        <div className="side-foot">
          <NavLink to="/" className="row" title={tt('admin.backToApp')} aria-label={tt('admin.backToApp')}><Icon name="arrow-left" size={16} /><span className="nm">{tt('admin.backToApp')}</span></NavLink>
        </div>
      </nav>
      <main className="admin-main"><UpdateBanner /><div className="admin-inner"><PageBoundary>
        <Routes>
          <Route index element={<Navigate to="/admin/dashboard" replace />} />
          <Route path="dashboard" element={<Dashboard />} />
          <Route path="members" element={<Members />} />
          <Route path="channels" element={<Channels />} />
          <Route path="settings" element={<WorkspaceSettings />} />
          {isOwner && <Route path="services" element={<Services />} />}
          {isOwner && <Route path="retention" element={<RetentionPage />} />}
          <Route path="emoji" element={<CustomEmojiPage />} />
          <Route path="webhooks" element={<Webhooks />} />
          <Route path="bots" element={<BotsPage />} />
          <Route path="ai-apps" element={<AIAppsPage />} />
          <Route path="audit" element={<Audit />} />
          {modulePages.map((m) => <Route key={m.path} path={m.path} element={<m.component />} />)}
          <Route path="*" element={<Navigate to="/admin/dashboard" replace />} />
        </Routes>
      </PageBoundary></div></main>
    </div>
  );
}
