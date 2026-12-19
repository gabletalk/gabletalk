import type { AuditEntry } from '@app/client-sdk';
import { useState } from 'react';
import { Link } from 'react-router-dom';
import { Icon, type IconName } from '../../components/Icon';
import { Button, ErrorBox, Skeleton, useAsync } from '../../components/ui';
import { errorText, useT } from '../../i18n';
import { useApp, useUser } from '../../lib/app';
import { bytes, dateTime, relative } from '../../lib/time';
import { resultLabel } from './Audit';
import { DailyChart } from './DailyChart';
import { PageHead, useCursorList, useRun } from './kit';

export function Dashboard() {
  const tt = useT();
  const { api } = useApp();
  const [range, setRange] = useState<'7d' | '30d'>('7d');
  const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
  const d = useAsync(() => api.admin.dashboard(range, tz), [range]);
  const run = useRun();
  const exportCsv = () => run(async () => {
    const text = await api.admin.dashboardExport(range, tz);
    const url = URL.createObjectURL(new Blob([text], { type: 'text/csv' }));
    const a = document.createElement('a'); a.href = url; a.download = `activity-${range}.csv`; a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }, tt('admin.exported'));
  const nf = new Intl.NumberFormat();
  const data = d.data;
  return (
    <>
      <PageHead title={tt('admin.dashboard')} sub={tt('admin.dashboardSub')} actions={<>
        <div className="seg" role="group" aria-label={tt('admin.range')}>
          <button aria-pressed={range === '7d'} onClick={() => setRange('7d')}>{tt('admin.last7')}</button>
          <button aria-pressed={range === '30d'} onClick={() => setRange('30d')}>{tt('admin.last30')}</button>
        </div>
        <Button onClick={() => void exportCsv()} disabled={!data}><Icon name="download-2" size={15} />{tt('admin.exportCsv')}</Button>
      </>} />
      {d.error ? <ErrorBox text={errorText(tt, d.error)} onRetry={d.reload} /> : d.loading && !data ? <Skeleton rows={4} h={40} /> : data && (
        <>
          {!data.email.configured && (
            <div className="callout warn" role="status">
              <span className="ci"><Icon name="error-warning" size={18} fill /></span>
              <div className="tx"><b>{tt('admin.emailNotConfiguredTitle')}</b><span>{tt('admin.emailNotConfigured')}</span></div>
            </div>
          )}
          <div className="stats">
            <Stat icon="group" tone="c1" label={tt('admin.members')} value={nf.format(data.members.total)}
              delta={(data.members.new_in_range ?? 0) > 0 ? { text: `+${nf.format(data.members.new_in_range)}`, up: true, title: tt('admin.newInRange', { n: nf.format(data.members.new_in_range) }) } : undefined}
              sub={`${tt('admin.activeInRange', { n: nf.format(data.members.active_in_range) })} · ${tt('admin.deactivatedN', { n: nf.format(data.members.deactivated) })}`} />
            <Stat icon="message-2" tone="c2" label={tt('admin.messages')} value={nf.format(data.messages.total)} sub={tt('admin.inRange', { n: nf.format(data.messages.in_range) })}
              delta={pctDelta(data.messages.in_range, data.messages.previous_range ?? 0, tt)} />
            <Stat icon="hard-drive-3" tone="c3" label={tt('admin.storage')} value={bytes(data.storage.files_bytes)} sub={tt('admin.driver', { d: data.storage.driver })} />
            <div className="stat">
              <div className="tp"><span className="chip c4"><Icon name="pulse" size={17} /></span>{tt('admin.health')}</div>
              <Health label={tt('admin.database')} value={data.health.database} />
              <Health label={tt('admin.storage')} value={data.health.storage} />
              <div className="s"><span>{tt('admin.version', { v: data.health.version })}</span><span>{tt('admin.jobsQueued', { n: data.health.jobs.queued })}</span></div>
            </div>
          </div>
          {/* a server older than M17-06 sends no series: leave the charts out */}
          {Array.isArray(data.series) && data.series.length > 0 && <section className="panel-card charts">
            <div className="pc-head"><h2>{tt('admin.activity')}</h2><span className="sub">{tt('admin.activityTz', { tz: data.tz })}</span></div>
            <div className="chart-grid">
              <DailyChart title={tt('admin.dailyMessages')} points={data.series.map((x) => ({ date: x.date, value: x.messages }))} />
              <DailyChart title={tt('admin.dailySenders')} points={data.series.map((x) => ({ date: x.date, value: x.active_senders }))} />
            </div>
          </section>}
          <RecentActions />
          <DeadJobs dead={data.health.jobs.dead} onChanged={d.reload} />
        </>
      )}
    </>
  );
}

type Delta = { text: string; up: boolean; title: string };

/** Change against the previous period of the same length; none when there is no base to compare with. */
export function pctDelta(cur: number, prev: number, tt: (k: string, v?: Record<string, string | number>) => string): Delta | undefined {
  if (prev <= 0) return undefined;
  const pct = Math.round(((cur - prev) / prev) * 100);
  return { text: `${pct > 0 ? '+' : pct < 0 ? '−' : '±'}${Math.abs(pct)}%`, up: pct >= 0, title: tt('admin.vsPrevious', { n: prev }) };
}

function Stat({ icon, tone, label, value, sub, delta }: { icon: IconName; tone: string; label: string; value: string; sub: string; delta?: Delta }) {
  return (
    <div className="stat">
      <div className="tp"><span className={`chip ${tone}`}><Icon name={icon} size={17} fill /></span>{label}</div>
      <div className="v">{value}{delta && <span className="delta" title={delta.title}><Icon name={delta.up ? 'arrow-up' : 'arrow-down'} size={12} />{delta.text}<span className="sr-only">{delta.title}</span></span>}</div>
      <div className="s">{sub}</div>
    </div>
  );
}

function Health({ label, value }: { label: string; value: string }) {
  const tt = useT();
  const ok = value === 'ok';
  return (
    <div className="hrow">
      <span className={`dot ${ok ? 'ok' : 'bad'}`} aria-hidden /><span className="g">{label}</span>
      <span className={`badge ${ok ? 'ok' : 'danger'}`}>{ok ? tt('admin.healthOk') : value}</span>
    </div>
  );
}

function RecentActions() {
  const tt = useT();
  const { api } = useApp();
  const list = useAsync(() => api.admin.audit({ limit: 5 }), []);
  return (
    <section className="panel-card">
      <div className="pc-head"><h2>{tt('admin.recentActions')}</h2><Link to="/admin/audit" className="link-more">{tt('admin.audit')}<Icon name="arrow-right-s" size={16} /></Link></div>
      {list.error ? <ErrorBox text={errorText(tt, list.error)} onRetry={list.reload} />
        : list.loading && !list.data ? <Skeleton rows={3} h={18} />
          : !list.data?.items.length ? <p className="sub pc-empty">{tt('admin.noRecentActions')}</p>
            : <ul className="act-list">{list.data.items.map((e) => <ActionItem key={e.id} e={e} />)}</ul>}
    </section>
  );
}

function ActionItem({ e }: { e: AuditEntry }) {
  const tt = useT();
  const actor = useUser(e.actor_kind === 'user' ? e.actor_id : null);
  const who = e.actor_kind === 'user' ? (actor?.display_name ?? tt('user.unknown')) : e.actor_kind;
  return (
    <li>
      <span className="ii"><Icon name="history" size={16} /></span>
      <div className="g"><b>{who}</b> <code>{e.action}</code>{e.result !== 'ok' && <span className="badge danger">{resultLabel(tt, e.result)}</span>}</div>
      <time dateTime={e.at} title={dateTime(e.at)}>{relative(e.at, tt)}</time>
    </li>
  );
}

function DeadJobs({ dead, onChanged }: { dead: number; onChanged: () => void }) {
  const tt = useT();
  const { api } = useApp();
  const run = useRun();
  const list = useCursorList((c) => api.admin.jobs({ state: 'dead', cursor: c, limit: 20 }), []);
  return (
    <section className="panel-card">
      <div className="pc-head"><h2>{tt('admin.deadJobs')} <span className={`badge ${dead ? 'danger' : 'ok'}`}>{dead}</span></h2>
        {list.items.length > 0 && <Button className="sm" onClick={() => void run(async () => { await api.admin.retryAllJobs(); list.reload(); onChanged(); }, tt('admin.jobsRetriedAll'))}><Icon name="refresh" size={14} />{tt('admin.retryAll')}</Button>}
      </div>
      {list.error ? <ErrorBox text={errorText(tt, list.error)} onRetry={list.reload} /> : list.items.length === 0 ? <p className="sub pc-empty">{list.loading ? tt('common.loading') : tt('admin.noDeadJobs')}</p> : (
        <div className="tbl-scroll"><table className="tbl">
          <thead><tr><th>{tt('admin.jobKind')}</th><th>{tt('admin.attempts')}</th><th>{tt('admin.lastError')}</th><th>{tt('admin.runAt')}</th><th /></tr></thead>
          <tbody>{list.items.map((j) => (
            <tr key={j.id}><td><code>{j.kind}</code></td><td className="num">{j.attempts}</td><td><span className="err">{j.last_error}</span></td><td className="num">{dateTime(j.run_at)}</td>
              <td className="end"><Button className="sm" onClick={() => void run(async () => { await api.admin.retryJob(j.id); list.reload(); onChanged(); }, tt('admin.jobRetried'))}><Icon name="refresh" size={14} />{tt('common.retry')}</Button></td></tr>
          ))}</tbody></table></div>
      )}
    </section>
  );
}
