import type { AdminAIApp, AdminSettings, MCPCallEntry } from '@app/client-sdk';
import { useCallback, useEffect, useState } from 'react';
import { Icon } from '../../components/Icon';
import { Button, ConfirmDialog, Dialog, EmptyState, ErrorBox, Field, Menu, Skeleton, useAsync } from '../../components/ui';
import { errorText, useT } from '../../i18n';
import { useApp } from '../../lib/app';
import { dateTime } from '../../lib/time';
import { ListState, LoadMore, PageHead, useCursorList, useRun } from './kit';

type McpSettings = Pick<AdminSettings, 'mcp_access' | 'mcp_conversation_scope' | 'mcp_client_registration' | 'mcp_personal_tokens'>;

/** AI apps that connect over MCP: the owner's switches, the apps, and the call log.
 *  Admins see everything here but change nothing; no conversation appears on this page. */
export function AIAppsPage() {
  const tt = useT();
  const { isOwner } = useApp();
  return (
    <>
      <PageHead title={tt('mcp.adminTitle')} sub={tt('mcp.adminIntro')} />
      {!isOwner && <p className="note" role="status"><Icon name="lock-2" size={13} /> {tt('mcp.adminOwnerOnly')}</p>}
      <SettingsSection />
      <AppsSection />
      <CallsSection />
    </>
  );
}

function SettingsSection() {
  const tt = useT();
  const { api, isOwner, reloadWorkspace } = useApp();
  const run = useRun();
  const remote = useAsync(() => api.admin.settings(), []);
  const [form, setForm] = useState<McpSettings | null>(null);
  const [busy, setBusy] = useState(false);
  const [confirm, setConfirm] = useState(false);
  useEffect(() => {
    const d = remote.data;
    if (d) setForm({ mcp_access: d.mcp_access ?? 'off', mcp_conversation_scope: d.mcp_conversation_scope ?? 'all', mcp_client_registration: d.mcp_client_registration ?? 'open', mcp_personal_tokens: d.mcp_personal_tokens ?? false });
  }, [remote.data]);
  if (remote.error) return <ErrorBox text={errorText(tt, remote.error)} onRetry={remote.reload} />;
  if (!form || !remote.data) return <Skeleton rows={4} h={32} />;
  const base = remote.data;
  const dirty = (Object.keys(form) as Array<keyof McpSettings>).filter((k) => form[k] !== (base[k] ?? (k === 'mcp_personal_tokens' ? false : undefined)));
  const set = <K extends keyof McpSettings>(k: K, v: McpSettings[K]) => setForm({ ...form, [k]: v });
  const turningOn = (base.mcp_access ?? 'off') === 'off' && form.mcp_access !== 'off';
  const save = async () => {
    setBusy(true);
    const patch: Record<string, unknown> = {};
    for (const k of dirty) patch[k] = form[k];
    await run(async () => { await api.admin.updateSettings(patch as Partial<AdminSettings>); remote.reload(); void reloadWorkspace(); });
    setBusy(false);
  };
  const off = form.mcp_access === 'off';
  return (
    <section className="sec">
      <h2>{tt('mcp.settings')}</h2>
      <div className="form-grid">
        <Field label={tt('mcp.access')} hint={tt('mcp.accessHint')}>{(id) => (
          <select id={id} disabled={!isOwner} value={form.mcp_access} onChange={(e) => set('mcp_access', e.target.value as McpSettings['mcp_access'])}>
            <option value="off">{tt('mcp.accessOff')}</option><option value="read">{tt('mcp.accessRead')}</option><option value="read_write">{tt('mcp.accessReadWrite')}</option>
          </select>
        )}</Field>
        <Field label={tt('mcp.scope')} hint={tt('mcp.scopeHint')}>{(id) => (
          <select id={id} disabled={!isOwner || off} value={form.mcp_conversation_scope} onChange={(e) => set('mcp_conversation_scope', e.target.value as McpSettings['mcp_conversation_scope'])}>
            <option value="all">{tt('mcp.scopeAll')}</option><option value="public_only">{tt('mcp.scopePublic')}</option>
          </select>
        )}</Field>
        <Field label={tt('mcp.registration')} hint={tt('mcp.registrationHint')}>{(id) => (
          <select id={id} disabled={!isOwner || off} value={form.mcp_client_registration} onChange={(e) => set('mcp_client_registration', e.target.value as McpSettings['mcp_client_registration'])}>
            <option value="open">{tt('mcp.registrationOpen')}</option><option value="allowlist">{tt('mcp.registrationAllowlist')}</option>
          </select>
        )}</Field>
        <Field label={tt('mcp.personalTokens')} hint={tt('mcp.personalTokensHint')}>{(id) => (
          <select id={id} disabled={!isOwner || off} value={form.mcp_personal_tokens ? 'true' : 'false'} onChange={(e) => set('mcp_personal_tokens', e.target.value === 'true')}>
            <option value="false">{tt('common.no')}</option><option value="true">{tt('common.yes')}</option>
          </select>
        )}</Field>
      </div>
      {!off && <p className="note">{tt('mcp.noticeShown')}</p>}
      {isOwner && <Button variant="primary" busy={busy} disabled={dirty.length === 0} onClick={() => (turningOn ? setConfirm(true) : void save())}>{tt('common.save')}</Button>}
      {confirm && <ConfirmDialog title={tt('mcp.enableTitle')} body={tt('mcp.enableBody')} confirmLabel={tt('mcp.enable')} onClose={() => setConfirm(false)}
        onConfirm={async () => { setConfirm(false); await save(); }} />}
    </section>
  );
}

function AppsSection() {
  const tt = useT();
  const { api, isOwner } = useApp();
  const run = useRun();
  const [items, setItems] = useState<AdminAIApp[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<unknown>(null);
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<AdminAIApp | null>(null);
  const [blocking, setBlocking] = useState<AdminAIApp | null>(null);
  const load = useCallback(async () => {
    setLoading(true); setError(null);
    try { setItems((await api.admin.aiApps()).items); } catch (e) { setError(e); } finally { setLoading(false); }
  }, [api]);
  useEffect(() => { void load(); }, [load]);
  const kind = (a: AdminAIApp) => (a.kind === 'metadata' ? a.host ?? '' : tt(a.kind === 'registered' ? 'mcp.kindRegistered' : 'mcp.kindDynamic'));
  const status = (a: AdminAIApp) => (a.blocked_at ? <span className="badge">{tt('mcp.blocked')}</span>
    : a.allowed ? <span className="badge ok">{tt('mcp.allowed')}</span> : <span className="badge">{tt('mcp.notAllowed')}</span>);
  return (
    <section className="sec">
      <div className="sec-head"><h2>{tt('mcp.apps')}</h2>{isOwner && <Button onClick={() => setAdding(true)}><Icon name="add" size={14} />{tt('mcp.addApp')}</Button>}</div>
      <p className="sub">{tt('mcp.appsIntro')}</p>
      <ListState loading={loading} error={error} reload={() => void load()} count={items.length} empty={null}>
        {items.length === 0 ? (loading ? null : <EmptyState title={tt('mcp.appsEmpty')} />) : (
          <div className="tbl-wrap"><table className="tbl">
            <thead><tr><th>{tt('mcp.appName')}</th><th>{tt('mcp.source')}</th><th>{tt('admin.status')}</th><th>{tt('mcp.users')}</th><th>{tt('admin.lastUsed')}</th><th /></tr></thead>
            <tbody>{items.map((a) => (
              <tr key={a.id}>
                <td><b>{a.name}</b></td>
                <td className="sub">{kind(a)}</td>
                <td>{status(a)}</td>
                <td>{a.users}</td>
                <td>{a.last_used_at ? dateTime(a.last_used_at) : tt('admin.never')}</td>
                <td>{isOwner && <Menu label={tt('admin.actionsFor', { name: a.name })} trigger={<span>{tt('admin.actions')}</span>} items={[
                  { label: tt('mcp.allow'), hidden: a.allowed || !!a.blocked_at, onSelect: () => void run(async () => { await api.admin.updateAIApp(a.id, { allowed: true }); await load(); }) },
                  { label: tt('mcp.disallow'), hidden: !a.allowed || a.kind === 'registered' || !!a.blocked_at, onSelect: () => void run(async () => { await api.admin.updateAIApp(a.id, { allowed: false }); await load(); }) },
                  { label: tt('mcp.unblock'), hidden: !a.blocked_at, onSelect: () => void run(async () => { await api.admin.updateAIApp(a.id, { blocked: false }); await load(); }) },
                  { label: tt('mcp.block'), danger: true, hidden: !!a.blocked_at, onSelect: () => setBlocking(a) },
                  { label: tt('mcp.remove'), danger: true, sep: true, onSelect: () => setRemoving(a) },
                ]} />}</td>
              </tr>
            ))}</tbody></table></div>
        )}
      </ListState>
      {adding && <AddAppDialog onClose={() => setAdding(false)} onAdded={() => { setAdding(false); void load(); }} />}
      {blocking && <ConfirmDialog title={tt('mcp.blockTitle', { name: blocking.name })} body={tt('mcp.blockBody')} confirmLabel={tt('mcp.block')} danger onClose={() => setBlocking(null)}
        onConfirm={async () => { if (await run(async () => { await api.admin.updateAIApp(blocking.id, { blocked: true }); await load(); })) setBlocking(null); }} />}
      {removing && <ConfirmDialog title={tt('mcp.removeTitle', { name: removing.name })} body={tt('mcp.removeBody')} confirmLabel={tt('mcp.remove')} danger onClose={() => setRemoving(null)}
        onConfirm={async () => { if (await run(async () => { await api.admin.deleteAIApp(removing.id); await load(); })) setRemoving(null); }} />}
    </section>
  );
}

function AddAppDialog({ onClose, onAdded }: { onClose: () => void; onAdded: () => void }) {
  const tt = useT();
  const { api } = useApp();
  const run = useRun();
  const [name, setName] = useState('');
  const [uris, setUris] = useState('');
  const [busy, setBusy] = useState(false);
  const [clientId, setClientId] = useState<string | null>(null);
  const list = uris.split(/\s+/).filter(Boolean);
  if (clientId) {
    return (
      <Dialog title={tt('mcp.addedTitle')} onClose={onAdded} footer={<Button variant="primary" onClick={onAdded}>{tt('common.done')}</Button>}>
        <p>{tt('mcp.addedBody')}</p>
        <div className="secret"><code tabIndex={0}>{clientId}</code></div>
      </Dialog>
    );
  }
  return (
    <Dialog title={tt('mcp.addApp')} onClose={onClose} footer={<><Button onClick={onClose}>{tt('common.cancel')}</Button>
      <Button variant="primary" busy={busy} disabled={!name.trim() || list.length === 0} onClick={async () => {
        setBusy(true); let id = '';
        const ok = await run(async () => { id = (await api.admin.addAIApp({ name: name.trim(), redirect_uris: list })).client.client_id; }, tt('common.created'));
        setBusy(false); if (ok) setClientId(id);
      }}>{tt('common.create')}</Button></>}>
      <p className="note">{tt('mcp.addAppIntro')}</p>
      <Field label={tt('mcp.appName')}>{(id) => <input id={id} value={name} maxLength={100} onChange={(e) => setName(e.target.value)} />}</Field>
      <Field label={tt('mcp.redirectUris')} hint={tt('mcp.redirectUrisHint')}>{(id) => <textarea id={id} rows={3} value={uris} placeholder="https://" onChange={(e) => setUris(e.target.value)} />}</Field>
    </Dialog>
  );
}

function CallsSection() {
  const tt = useT();
  const { api } = useApp();
  const list = useCursorList<MCPCallEntry>((cursor) => api.admin.aiCalls({ cursor, limit: 50 }), []);
  return (
    <section className="sec">
      <h2>{tt('mcp.calls')}</h2>
      <p className="sub">{tt('mcp.callsAdminIntro')}</p>
      <ListState loading={list.loading} error={list.error} reload={list.retry} count={list.items.length} empty={null}>
        {list.items.length === 0 ? (list.loading ? null : <EmptyState title={tt('mcp.callsEmpty')} />) : (
          <div className="tbl-wrap"><table className="tbl">
            <thead><tr><th>{tt('mcp.when')}</th><th>{tt('mcp.person')}</th><th>{tt('mcp.appName')}</th><th>{tt('mcp.tool')}</th><th>{tt('mcp.items')}</th><th>{tt('admin.status')}</th></tr></thead>
            <tbody>{list.items.map((c, i) => (
              <tr key={i}>
                <td>{dateTime(c.at)}</td>
                <td>{c.user?.display_name ?? '—'}</td>
                <td>{c.app}{c.personal_token && <span className="sub"> · {tt('mcp.personalToken')}</span>}</td>
                <td><code>{c.tool}</code></td>
                <td>{c.result_count}</td>
                <td>{c.error_code ? <span className="badge">{c.error_code}</span> : <span className="badge ok">{tt('mcp.ok')}</span>}</td>
              </tr>
            ))}</tbody></table></div>
        )}
      </ListState>
      <LoadMore more={list.more} loading={list.loading} onClick={() => void list.loadMore()} />
    </section>
  );
}
