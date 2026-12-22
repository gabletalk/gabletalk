import { type AIAppGrant, type MCPCallEntry, type MCPScope, type PersonalToken, type Workspace } from '@app/client-sdk';
import { type ReactNode, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { Icon } from '../../components/Icon';
import { Button, ConfirmDialog, Dialog, ErrorBox, Field, Skeleton, useAsync } from '../../components/ui';
import { errorText, useT } from '../../i18n';
import { useApp } from '../../lib/app';
import { dateTime } from '../../lib/time';
import { LoadMore, SecretDialog, useCursorList, useRun } from '../admin/kit';

// AI apps over MCP: the employee's settings tab, the consent page an AI app sends
// the browser to, and the one-time notice when the owner turns the service on.

type T = ReturnType<typeof useT>;

/** Whether this person may connect AI apps at all. */
export function mcpAvailable(workspace: Workspace, isGuest: boolean): boolean {
  return !isGuest && !!workspace.mcp && workspace.mcp.access !== 'off';
}

/** What an AI app the employee connects can do, as one sentence per rule. */
function reachLines(tt: T, ws: Workspace): string[] {
  const m = ws.mcp!;
  return [
    tt('mcp.reachAsYou'),
    m.conversation_scope === 'public_only' ? tt('mcp.reachPublicOnly') : tt('mcp.reachAll'),
    m.access === 'read_write' ? tt('mcp.reachWrite') : tt('mcp.reachReadOnly'),
    tt('mcp.reachLogged'),
  ];
}

function Section({ title, desc, children }: { title: string; desc?: string; children: ReactNode }) {
  return <section className="fcard"><h2>{title}</h2>{desc && <p className="fdesc">{desc}</p>}{children}</section>;
}

function CopyField({ value, label }: { value: string; label: string }) {
  const tt = useT();
  const [copied, setCopied] = useState(false);
  return (
    <div className="secret">
      <code aria-label={label} tabIndex={0}>{value}</code>
      <Button onClick={() => { void navigator.clipboard?.writeText(value).then(() => setCopied(true)); }}>
        {copied ? <Icon name="check" size={14} /> : <Icon name="file-copy" size={14} />}{copied ? tt('common.copied') : tt('common.copy')}
      </Button>
    </div>
  );
}

const scopeLabel = (tt: T, scopes: string[]) => (scopes.includes('mcp:write') ? tt('mcp.scopeReadWrite') : tt('mcp.scopeRead'));

/** Settings → AI apps. */
export function AIAppsSettings() {
  const tt = useT();
  const { workspace, isGuest } = useApp();
  if (!mcpAvailable(workspace, isGuest)) return <Section title={tt('mcp.title')}><p>{tt('mcp.offForYou')}</p></Section>;
  const m = workspace.mcp!;
  return (
    <>
      <Section title={tt('mcp.connectTitle')} desc={tt('mcp.connectDesc')}>
        <CopyField value={m.url} label={tt('mcp.serverUrl')} />
        <ul className="mcp-reach">{reachLines(tt, workspace).map((l) => <li key={l}>{l}</li>)}</ul>
      </Section>
      <Connected />
      {m.personal_tokens && <Tokens canWrite={m.access === 'read_write'} />}
      <Activity />
    </>
  );
}

function Connected() {
  const tt = useT();
  const { api } = useApp();
  const run = useRun();
  const list = useAsync(() => api.aiApps.list(), []);
  const [revoke, setRevoke] = useState<AIAppGrant | null>(null);
  return (
    <Section title={tt('mcp.connected')} desc={tt('mcp.connectedDesc')}>
      {list.error ? <ErrorBox text={errorText(tt, list.error)} onRetry={list.reload} /> : list.loading && !list.data ? <Skeleton rows={2} /> : (
        list.data!.apps.length === 0 ? <p className="sub">{tt('mcp.noneConnected')}</p> : list.data!.apps.map((a) => (
          <div key={a.id} className="list-row">
            <div className="grow">
              <div>{a.client.name} {a.blocked && <span className="badge">{tt('mcp.blocked')}</span>}</div>
              <div className="sub">{[a.client.host, scopeLabel(tt, a.scopes), tt('mcp.connectedAt', { time: dateTime(a.created_at) }),
                a.last_used_at ? tt('mcp.lastUsed', { time: dateTime(a.last_used_at) }) : null].filter(Boolean).join(' · ')}</div>
            </div>
            <Button onClick={() => setRevoke(a)}>{tt('mcp.disconnect')}</Button>
          </div>
        ))
      )}
      {revoke && <ConfirmDialog title={tt('mcp.disconnectTitle', { name: revoke.client.name })} body={tt('mcp.disconnectBody')} confirmLabel={tt('mcp.disconnect')} danger onClose={() => setRevoke(null)}
        onConfirm={async () => { if (await run(async () => { await api.aiApps.disconnect(revoke.id); list.reload(); })) setRevoke(null); }} />}
    </Section>
  );
}

function Tokens({ canWrite }: { canWrite: boolean }) {
  const tt = useT();
  const { api } = useApp();
  const run = useRun();
  const list = useAsync(() => api.aiApps.list(), []);
  const [creating, setCreating] = useState(false);
  const [secret, setSecret] = useState<string | null>(null);
  const [revoke, setRevoke] = useState<PersonalToken | null>(null);
  const tokens = list.data?.personal_tokens ?? [];
  return (
    <Section title={tt('mcp.tokens')} desc={tt('mcp.tokensDesc')}>
      {list.error ? <ErrorBox text={errorText(tt, list.error)} onRetry={list.reload} /> : list.loading && !list.data ? <Skeleton rows={2} /> : (
        <>
          {tokens.length === 0 ? <p className="sub">{tt('mcp.noTokens')}</p> : tokens.map((p) => (
            <div key={p.id} className="list-row">
              <div className="grow">
                <div>{p.name}</div>
                <div className="sub">{[scopeLabel(tt, p.scopes), tt('mcp.expires', { time: dateTime(p.expires_at) }),
                  p.last_used_at ? tt('mcp.lastUsed', { time: dateTime(p.last_used_at) }) : tt('mcp.neverUsed')].join(' · ')}</div>
              </div>
              <Button onClick={() => setRevoke(p)}>{tt('admin.revoke')}</Button>
            </div>
          ))}
          <div className="fact"><Button disabled={tokens.length >= 5} onClick={() => setCreating(true)}><Icon name="add" size={14} />{tt('mcp.newToken')}</Button></div>
        </>
      )}
      {creating && <NewTokenDialog canWrite={canWrite} onClose={() => setCreating(false)} onCreated={(s) => { setCreating(false); setSecret(s); list.reload(); }} />}
      {secret && <SecretDialog title={tt('mcp.tokenSecret')} hint={tt('mcp.tokenShownOnce')} url={secret} onClose={() => setSecret(null)} />}
      {revoke && <ConfirmDialog title={tt('mcp.revokeTokenTitle', { name: revoke.name })} body={tt('mcp.revokeTokenBody')} confirmLabel={tt('admin.revoke')} danger onClose={() => setRevoke(null)}
        onConfirm={async () => { if (await run(async () => { await api.aiApps.revokeToken(revoke.id); list.reload(); })) setRevoke(null); }} />}
    </Section>
  );
}

function NewTokenDialog({ canWrite, onClose, onCreated }: { canWrite: boolean; onClose: () => void; onCreated: (secret: string) => void }) {
  const tt = useT();
  const { api } = useApp();
  const run = useRun();
  const [name, setName] = useState('');
  const [write, setWrite] = useState(false);
  const [days, setDays] = useState(30);
  const [busy, setBusy] = useState(false);
  return (
    <Dialog title={tt('mcp.newToken')} onClose={onClose} footer={<><Button onClick={onClose}>{tt('common.cancel')}</Button>
      <Button variant="primary" busy={busy} disabled={!name.trim()} onClick={async () => {
        setBusy(true); let s = '';
        const scopes: MCPScope[] = write ? ['mcp:read', 'mcp:write'] : ['mcp:read'];
        const ok = await run(async () => { s = (await api.aiApps.createToken({ name: name.trim(), scopes, expires_in_days: days })).secret; }, tt('common.created'));
        setBusy(false); if (ok) onCreated(s);
      }}>{tt('common.create')}</Button></>}>
      <p className="note warn">{tt('mcp.tokenWarning')}</p>
      <Field label={tt('mcp.tokenName')} hint={tt('mcp.tokenNameHint')}>{(id) => <input id={id} value={name} maxLength={80} onChange={(e) => setName(e.target.value)} />}</Field>
      <Field label={tt('mcp.tokenExpiry')}>{(id) => (
        <select id={id} value={days} onChange={(e) => setDays(Number(e.target.value))}>{[7, 30, 90].map((d) => <option key={d} value={d}>{tt('mcp.days', { count: d })}</option>)}</select>
      )}</Field>
      {canWrite && <label className="check"><input type="checkbox" checked={write} onChange={(e) => setWrite(e.target.checked)} />{tt('mcp.tokenWrite')}</label>}
    </Dialog>
  );
}

function Activity() {
  const tt = useT();
  const { api } = useApp();
  const list = useCursorList<MCPCallEntry>((cursor) => api.aiApps.calls({ cursor, limit: 30 }), []);
  return (
    <Section title={tt('mcp.activity')} desc={tt('mcp.activityDesc')}>
      {list.error !== null && <ErrorBox text={errorText(tt, list.error)} onRetry={list.retry} />}
      {list.loading && list.items.length === 0 ? <Skeleton rows={3} /> : list.items.length === 0 ? <p className="sub">{tt('mcp.callsEmpty')}</p> : (
        <div className="tbl-wrap"><table className="tbl">
          <thead><tr><th>{tt('mcp.when')}</th><th>{tt('mcp.appName')}</th><th>{tt('mcp.tool')}</th><th>{tt('mcp.conversation')}</th><th>{tt('mcp.items')}</th></tr></thead>
          <tbody>{list.items.map((c, i) => (
            <tr key={i}>
              <td>{dateTime(c.at)}</td>
              <td>{c.app}</td>
              <td><code>{c.tool}</code>{c.error_code && <span className="badge"> {c.error_code}</span>}</td>
              <td>{c.conversation ? <Link to={`/c/${c.conversation.id}`}>{c.conversation.name}</Link> : '—'}</td>
              <td>{c.result_count}</td>
            </tr>
          ))}</tbody></table></div>
      )}
      <LoadMore more={list.more} loading={list.loading} onClick={() => void list.loadMore()} />
    </Section>
  );
}

/** /connect/authorize: an AI app asks to act as the signed-in employee. */
export function ConnectPage() {
  const tt = useT();
  const { api, workspace, me } = useApp();
  const [params] = useSearchParams();
  const requestId = params.get('request');
  const problem = params.get('error');
  const req = useAsync(() => (requestId && !problem ? api.oauth.request(requestId) : Promise.resolve(null)), [requestId, problem]);
  const [busy, setBusy] = useState<'approve' | 'deny' | null>(null);
  const [failed, setFailed] = useState<unknown>(null);
  const act = async (kind: 'approve' | 'deny') => {
    if (!requestId) return;
    setBusy(kind); setFailed(null);
    try {
      const r = kind === 'approve' ? await api.oauth.approve(requestId) : await api.oauth.deny(requestId);
      window.location.assign(r.redirect_to);
    } catch (e) { setFailed(e); setBusy(null); }
  };
  let body: ReactNode;
  if (problem || !requestId) {
    const key = ({ invalid_client: 'mcp.errInvalidClient', invalid_redirect_uri: 'mcp.errInvalidRedirect', client_not_allowed: 'mcp.errNotAllowed', rate_limited: 'mcp.errRateLimited' } as Record<string, string>)[problem ?? ''] ?? 'mcp.errGeneric';
    body = <><h1>{tt('mcp.connectFailed')}</h1><p>{tt(key)}</p></>;
  } else if (req.error) {
    body = <><h1>{tt('mcp.connectFailed')}</h1><ErrorBox text={errorText(tt, req.error)} /></>;
  } else if (!req.data) {
    body = <Skeleton rows={5} />;
  } else {
    const r = req.data.request;
    const write = r.scopes_granted.includes('mcp:write');
    body = (
      <>
        <h1>{tt('mcp.consentTitle', { app: r.client.name, workspace: workspace.name })}</h1>
        <p className="sub">{tt('mcp.consentSignedIn', { name: me.display_name })}</p>
        <div className="note">
          {r.client.host ? tt('mcp.consentFrom', { host: r.client.host }) : tt('mcp.consentUnverified')}
          {r.localhost_only ? ` ${tt('mcp.consentLocal')}` : ` ${tt('mcp.consentRedirect', { host: r.redirect_host })}`}
        </div>
        <ul className="mcp-reach">
          <li>{tt('mcp.reachAsYou')}</li>
          <li>{r.conversation_scope === 'public_only' ? tt('mcp.reachPublicOnly') : tt('mcp.reachAll')}</li>
          <li>{write ? tt('mcp.reachWrite') : tt('mcp.reachReadOnly')}</li>
          <li>{tt('mcp.reachRevoke')}</li>
        </ul>
        {failed !== null && <ErrorBox text={errorText(tt, failed)} />}
        <div className="fact">
          <Button busy={busy === 'deny'} disabled={busy !== null} onClick={() => void act('deny')}>{tt('mcp.deny')}</Button>
          <Button variant="primary" busy={busy === 'approve'} disabled={busy !== null} onClick={() => void act('approve')}>{tt('mcp.approve')}</Button>
        </div>
      </>
    );
  }
  return <div className="auth-page"><div className="auth-card mcp-consent">{body}</div></div>;
}

const ackKey = (uid: string) => `mcp-notice:${uid}`;

/** Told once after the owner turns AI apps on (or on again), on this device. */
export function MCPNoticeBanner() {
  const tt = useT();
  const { workspace, me, isGuest } = useApp();
  const at = workspace.mcp?.enabled_at ?? null;
  const [acked, setAcked] = useState(() => { try { return localStorage.getItem(ackKey(me.id)); } catch { return null; } });
  if (!mcpAvailable(workspace, isGuest) || !at || acked === at) return null;
  const close = () => { try { localStorage.setItem(ackKey(me.id), at); } catch { /* private mode */ } setAcked(at); };
  return (
    <div className="banner" role="status">
      {workspace.mcp!.access === 'read_write' ? tt('mcp.bannerWrite') : tt('mcp.bannerRead')}{' '}
      <Link className="banner-action" to="/settings/ai-apps" onClick={close}>{tt('mcp.bannerMore')}</Link>{' '}
      <button type="button" className="banner-action" onClick={close}>{tt('common.dismiss')}</button>
    </div>
  );
}

/** Privacy page paragraph; null while AI apps are off. */
export function MCPPrivacyNote() {
  const tt = useT();
  const { workspace, isGuest } = useApp();
  if (!mcpAvailable(workspace, isGuest)) return null;
  return <p>{tt('legal.privacyMcp', { scope: workspace.mcp!.conversation_scope === 'public_only' ? tt('mcp.reachPublicOnly') : tt('mcp.reachAll') })}</p>;
}
