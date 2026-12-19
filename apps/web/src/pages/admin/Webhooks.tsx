import type { WebhookRec } from '@app/client-sdk';
import { Icon } from '../../components/Icon';
import { useState } from 'react';
import { Button, ConfirmDialog, Dialog, EmptyState, Field, Menu } from '../../components/ui';
import { useT } from '../../i18n';
import { useApp } from '../../lib/app';
import { dateTime } from '../../lib/time';
import { ListState, LoadMore, PageHead, SecretDialog, useCursorList, useRun } from './kit';

export function Webhooks() {
  const tt = useT();
  const { api } = useApp();
  const run = useRun();
  const [state, setState] = useState<'active' | 'revoked'>('active');
  const [create, setCreate] = useState(false);
  const [secret, setSecret] = useState<{ title: string; hint: string; url: string } | null>(null);
  const [calls, setCalls] = useState<WebhookRec | null>(null);
  const [revoke, setRevoke] = useState<WebhookRec | null>(null);
  const list = useCursorList((c) => api.admin.webhooks({ state, cursor: c, limit: 50 }), [state]);
  return (
    <>
      <PageHead title={tt('admin.webhooks')} actions={<Button variant="primary" onClick={() => setCreate(true)}><Icon name="add" size={14} />{tt('admin.newWebhook')}</Button>} />
      <div className="filters">
        <select aria-label={tt('admin.status')} value={state} onChange={(e) => setState(e.target.value as typeof state)}><option value="active">{tt('admin.inv_active')}</option><option value="revoked">{tt('admin.inv_revoked')}</option></select>
      </div>
      <ListState loading={list.loading} error={list.error} reload={list.retry} count={list.items.length} empty={null}>
        {list.items.length === 0 ? (list.loading ? null : <EmptyState title={tt('admin.noWebhooks')} text={tt('admin.noWebhooksHint')} action={state === 'active' ? <Button variant="primary" onClick={() => setCreate(true)}><Icon name="add" size={14} />{tt('admin.newWebhook')}</Button> : undefined} />) : (
          <div className="tbl-wrap"><table className="tbl">
            <thead><tr><th>{tt('admin.name')}</th><th>{tt('admin.displayName')}</th><th>{tt('admin.created')}</th><th>{tt('admin.lastUsed')}</th><th /></tr></thead>
            <tbody>{list.items.map((w) => (
              <tr key={w.id}><td>{w.name}</td><td>{w.display_name}</td><td>{dateTime(w.created_at)}</td><td>{w.last_used_at ? dateTime(w.last_used_at) : tt('admin.never')}</td>
                <td><Menu label={tt('admin.actionsFor', { name: w.name })} trigger={<span>{tt('admin.actions')}</span>} items={[
                  { label: tt('admin.calls'), onSelect: () => setCalls(w) },
                  { label: tt('admin.rotate'), onSelect: () => void run(async () => { const r = await api.webhooks.rotate(w.id); setSecret({ title: tt('admin.webhookUrl'), hint: tt('admin.shownOnce'), url: r.url }); list.reload(); }, tt('admin.rotated')) },
                  { label: tt('admin.revoke'), danger: true, hidden: !!w.revoked_at, onSelect: () => setRevoke(w) },
                ]} /></td></tr>
            ))}</tbody></table></div>
        )}
      </ListState>
      <LoadMore more={list.more} loading={list.loading} onClick={list.loadMore} />
      {create && <CreateDialog onClose={() => setCreate(false)} onCreated={(url) => { setCreate(false); setSecret({ title: tt('admin.webhookUrl'), hint: tt('admin.shownOnce'), url }); list.reload(); }} />}
      {secret && <SecretDialog {...secret} onClose={() => setSecret(null)} />}
      {calls && <Calls hook={calls} onClose={() => setCalls(null)} />}
      {revoke && <ConfirmDialog title={tt('admin.revokeWebhookTitle', { name: revoke.name })} body={tt('admin.revokeWebhookBody')} confirmLabel={tt('admin.revoke')} danger onClose={() => setRevoke(null)}
        onConfirm={async () => { if (await run(async () => { await api.admin.revokeWebhook(revoke.id); list.reload(); })) setRevoke(null); }} />}
    </>
  );
}

function CreateDialog({ onClose, onCreated }: { onClose: () => void; onCreated: (url: string) => void }) {
  const tt = useT();
  const { api } = useApp();
  const run = useRun();
  const channels = useCursorList((c) => api.admin.conversations({ type: 'public_channel', archived: false, cursor: c, limit: 100 }), []);
  const [conv, setConv] = useState('');
  const [name, setName] = useState('');
  const [display, setDisplay] = useState('');
  const [busy, setBusy] = useState(false);
  return (
    <Dialog title={tt('admin.newWebhook')} onClose={onClose} footer={<><Button onClick={onClose}>{tt('common.cancel')}</Button>
      <Button variant="primary" busy={busy} disabled={!conv || !name.trim() || !display.trim()} onClick={async () => { setBusy(true); let url = ''; const ok = await run(async () => { url = (await api.webhooks.create({ conversation_id: conv, name: name.trim(), display_name: display.trim() })).url; }, tt('common.created')); setBusy(false); if (ok) onCreated(url); }}>{tt('common.create')}</Button></>}>
      <Field label={tt('admin.channel')}>{(id) => <select id={id} value={conv} onChange={(e) => setConv(e.target.value)}><option value="">{tt('admin.chooseChannel')}</option>{channels.items.map((c) => <option key={c.id} value={c.id}>#{c.name}</option>)}</select>}</Field>
      <Field label={tt('admin.name')} hint={tt('admin.webhookNameHint')}>{(id) => <input id={id} value={name} onChange={(e) => setName(e.target.value)} />}</Field>
      <Field label={tt('admin.displayName')} hint={tt('admin.displayNameHint')}>{(id) => <input id={id} value={display} onChange={(e) => setDisplay(e.target.value)} />}</Field>
    </Dialog>
  );
}

function Calls({ hook, onClose }: { hook: WebhookRec; onClose: () => void }) {
  const tt = useT();
  const { api } = useApp();
  const list = useCursorList((c) => api.admin.webhookCalls(hook.id, { cursor: c, limit: 50 }), [hook.id]);
  return (
    <Dialog title={tt('admin.callsTitle', { name: hook.name })} onClose={onClose} wide footer={<Button onClick={onClose}>{tt('common.close')}</Button>}>
      <ListState loading={list.loading} error={list.error} reload={list.retry} count={list.items.length} empty={null} rows={4}>
        {list.items.length === 0 ? (list.loading ? null : <p className="sub">{tt('admin.noCalls')}</p>) : (
          <div className="tbl-wrap"><table className="tbl">
            <thead><tr><th>{tt('admin.time')}</th><th>{tt('admin.statusCode')}</th><th>{tt('admin.error')}</th><th>IP</th></tr></thead>
            <tbody>{list.items.map((c, i) => <tr key={i}><td>{dateTime(c.at)}</td><td><span className={`badge ${c.status_code < 300 ? 'ok' : 'danger'}`}>{c.status_code}</span></td><td>{c.error_code ?? '—'}</td><td>{c.ip_masked ?? '—'}</td></tr>)}</tbody></table></div>
        )}
      </ListState>
      <LoadMore more={list.more} loading={list.loading} onClick={list.loadMore} />
    </Dialog>
  );
}
