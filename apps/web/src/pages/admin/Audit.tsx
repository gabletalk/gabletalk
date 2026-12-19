import type { AuditEntry } from '@app/client-sdk';
import { Icon } from '../../components/Icon';
import { Fragment, useState } from 'react';
import { Button, EmptyState, Field } from '../../components/ui';
import { useT } from '../../i18n';
import { useApp, useUser } from '../../lib/app';
import { dateTime } from '../../lib/time';
import { ListState, LoadMore, PageHead, useCursorList, useRun } from './kit';

/** Server values: ok | denied | error (server/internal/audit). */
export function resultLabel(tt: (k: string) => string, r: string): string {
  return r === 'ok' ? tt('admin.success') : r === 'denied' ? tt('admin.denied') : r === 'error' ? tt('admin.failure') : r;
}

const day = (d: Date) => d.toISOString().slice(0, 10);

export function Audit() {
  const tt = useT();
  const { api } = useApp();
  const run = useRun();
  const [action, setAction] = useState('');
  const [result, setResult] = useState('');
  const [from, setFrom] = useState(day(new Date(Date.now() - 30 * 864e5)));
  const [to, setTo] = useState(day(new Date()));
  const [open, setOpen] = useState<string | null>(null);
  const range = { from: new Date(`${from}T00:00:00`).toISOString(), to: new Date(`${to}T23:59:59`).toISOString() };
  const list = useCursorList((c) => api.admin.audit({ action: action || undefined, result: result || undefined, ...range, cursor: c, limit: 50 }), [action, result, from, to]);
  const exportCsv = () => run(async () => {
    const text = await api.admin.auditExport({ ...range, action: action || undefined, result: result || undefined });
    const url = URL.createObjectURL(new Blob([text], { type: 'text/csv' }));
    const a = document.createElement('a'); a.href = url; a.download = `audit-${from}_${to}.csv`; a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }, tt('admin.exported'));
  return (
    <>
      <PageHead title={tt('admin.audit')} actions={<Button onClick={() => void exportCsv()}><Icon name="download-2" size={14} />{tt('admin.exportCsv')}</Button>} />
      <p className="note">{tt('admin.auditNote')}</p>
      <div className="filters">
        <Field label={tt('admin.actionPrefix')}>{(id) => <input id={id} type="search" placeholder="user." value={action} onChange={(e) => setAction(e.target.value)} />}</Field>
        <Field label={tt('admin.result')}>{(id) => <select id={id} value={result} onChange={(e) => setResult(e.target.value)}><option value="">{tt('common.all')}</option><option value="ok">{tt('admin.success')}</option><option value="denied">{tt('admin.denied')}</option><option value="error">{tt('admin.failure')}</option></select>}</Field>
        <Field label={tt('admin.from')}>{(id) => <input id={id} type="date" value={from} max={to} onChange={(e) => setFrom(e.target.value)} />}</Field>
        <Field label={tt('admin.to')}>{(id) => <input id={id} type="date" value={to} min={from} onChange={(e) => setTo(e.target.value)} />}</Field>
      </div>
      <ListState loading={list.loading} error={list.error} reload={list.retry} count={list.items.length} empty={null}>
        {list.items.length === 0 ? (list.loading ? null : <EmptyState title={tt('admin.noAudit')} />) : (
          <div className="tbl-wrap"><table className="tbl">
            <thead><tr><th>{tt('admin.time')}</th><th>{tt('admin.actor')}</th><th>{tt('admin.action')}</th><th>{tt('admin.target')}</th><th>{tt('admin.result')}</th><th>IP</th></tr></thead>
            <tbody>{list.items.map((e: AuditEntry) => (
              <Fragment key={e.id}>
                <tr onClick={() => setOpen(open === e.id ? null : e.id)} style={{ cursor: 'pointer' }}>
                  <td>{dateTime(e.at)}</td><td><Actor e={e} /></td><td><code>{e.action}</code></td>
                  <td>{e.target_type ? `${e.target_type}${e.target_id ? ` ${e.target_id.slice(0, 8)}` : ''}` : '—'}</td>
                  <td><span className={`badge ${e.result === 'ok' ? 'ok' : 'danger'}`}>{resultLabel(tt, e.result)}</span></td><td>{e.ip_masked ?? '—'}</td>
                </tr>
                {open === e.id && <tr><td colSpan={6}><pre className="json">{JSON.stringify(e.details ?? {}, null, 2)}</pre></td></tr>}
              </Fragment>
            ))}</tbody></table></div>
        )}
      </ListState>
      <LoadMore more={list.more} loading={list.loading} onClick={list.loadMore} />
    </>
  );
}

function Actor({ e }: { e: AuditEntry }) {
  const tt = useT();
  const u = useUser(e.actor_kind === 'user' ? e.actor_id : null);
  if (e.actor_kind !== 'user') return <>{e.actor_kind}</>;
  return <span title={e.actor_id ?? undefined}>{u?.display_name ?? tt('user.unknown')}</span>;
}
