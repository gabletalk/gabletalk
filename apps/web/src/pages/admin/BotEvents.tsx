import { EVENT_TYPES, type Bot, type EventSubscription, type EventType } from '@app/client-sdk';
import { useCallback, useEffect, useState } from 'react';
import { Icon } from '../../components/Icon';
import { useToast } from '../../components/Toast';
import { Button, ConfirmDialog, Dialog, ErrorBox, Field, Menu, Skeleton } from '../../components/ui';
import { errorText, useT } from '../../i18n';
import { useApp } from '../../lib/app';
import { dateTime } from '../../lib/time';
import { ListState, LoadMore, SecretDialog, useCursorList, useRun } from './kit';

/** i18n key of an event type's label. */
export const eventKey = (t: string) => `events.type_${t.replace('.', '_')}`;

/** Outbound event subscriptions of one bot. */
export function BotEventsDialog({ bot, onClose }: { bot: Bot; onClose: () => void }) {
  const tt = useT();
  const { api } = useApp();
  const run = useRun();
  const toast = useToast();
  const [items, setItems] = useState<EventSubscription[] | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [form, setForm] = useState<EventSubscription | 'new' | null>(null);
  const [secret, setSecret] = useState<string | null>(null);
  const [deliveries, setDeliveries] = useState<EventSubscription | null>(null);
  const [remove, setRemove] = useState<EventSubscription | null>(null);
  const load = useCallback(async () => {
    setError(null);
    try { setItems((await api.admin.eventSubscriptions(bot.user.id)).items); } catch (e) { setError(e); }
  }, [api, bot.user.id]);
  useEffect(() => { void load(); }, [load]);
  const active = bot.user.status === 'active';

  if (secret) return <SecretDialog title={tt('events.secret')} hint={tt('events.secretHint')} url={secret} onClose={() => setSecret(null)} />;
  if (form) return <SubscriptionForm botId={bot.user.id} sub={form === 'new' ? null : form} onClose={() => setForm(null)} onSaved={(s) => { setForm(null); if (s) setSecret(s); void load(); }} />;
  if (deliveries) return <Deliveries sub={deliveries} onClose={() => setDeliveries(null)} />;

  const ping = async (s: EventSubscription) => {
    try {
      const r = await api.admin.pingEventSubscription(s.id);
      if (r.delivered) toast.push(tt('events.pingOk', { status: r.status_code ?? '' }));
      else toast.push(tt('events.pingFailed', { error: deliveryError(tt, r.error) }), { kind: 'error' });
      await load();
    } catch (e) { toast.push(errorText(tt, e), { kind: 'error' }); }
  };

  return (
    <Dialog title={tt('events.title', { name: bot.user.display_name })} wide onClose={onClose} footer={<>
      <Button onClick={onClose}>{tt('common.close')}</Button>
      {active && <Button variant="primary" onClick={() => setForm('new')}><Icon name="add" size={14} />{tt('events.new')}</Button>}</>}>
      <p className="note">{tt('events.intro')}</p>
      {error ? <ErrorBox text={errorText(tt, error)} onRetry={() => void load()} /> : items === null ? <Skeleton rows={2} h={22} /> : items.length === 0 ? <p className="sub">{tt('events.none')}</p> : (
        <div className="tbl-wrap"><table className="tbl">
          <thead><tr><th>{tt('events.url')}</th><th>{tt('events.types')}</th><th>{tt('admin.status')}</th><th>{tt('events.lastDelivery')}</th><th /></tr></thead>
          <tbody>{items.map((s) => (
            <tr key={s.id}>
              <td><code className="url">{s.url}</code></td>
              <td className="sub">{s.event_types.map((t) => tt(eventKey(t))).join(', ')}</td>
              <td><span className={`badge ${s.enabled ? 'ok' : ''}`}>{s.enabled ? tt('events.enabled') : tt('events.disabled')}</span>
                {s.failed_last_24h > 0 && <> <span className="badge danger">{tt('events.failures', { n: s.failed_last_24h })}</span></>}</td>
              <td>{s.last_delivery ? <><span className={`badge ${s.last_delivery.state === 'delivered' ? 'ok' : s.last_delivery.state === 'failed' ? 'danger' : 'warn'}`}>{tt(`events.state_${s.last_delivery.state}`)}</span> <span className="sub">{dateTime(s.last_delivery.at)}</span></> : tt('admin.never')}</td>
              <td><Menu label={tt('admin.actionsFor', { name: s.url })} trigger={<span>{tt('admin.actions')}</span>} items={[
                { label: tt('events.ping'), hidden: !s.enabled, onSelect: () => void ping(s) },
                { label: tt('events.deliveries'), onSelect: () => setDeliveries(s) },
                { label: tt('bots.edit'), onSelect: () => setForm(s) },
                { label: tt('events.rotate'), onSelect: () => void run(async () => { setSecret((await api.admin.rotateEventSecret(s.id)).secret); }, tt('bots.secretRotated')) },
                { label: s.enabled ? tt('events.disable') : tt('events.enable'), hidden: !s.enabled && !active,
                  onSelect: () => void run(async () => { await api.admin.updateEventSubscription(s.id, { enabled: !s.enabled }); await load(); }) },
                { label: tt('common.delete'), danger: true, onSelect: () => setRemove(s) },
              ]} /></td>
            </tr>
          ))}</tbody></table></div>
      )}
      {remove && <ConfirmDialog title={tt('events.deleteTitle')} body={tt('events.deleteBody', { url: remove.url })} confirmLabel={tt('common.delete')} danger onClose={() => setRemove(null)}
        onConfirm={async () => { if (await run(async () => { await api.admin.deleteEventSubscription(remove.id); await load(); }, tt('events.deleted'))) setRemove(null); }} />}
    </Dialog>
  );
}

const EVENT_ERRORS = ['TIMEOUT', 'CONNECTION_FAILED', 'INVALID_URL', 'NOT_A_MEMBER', 'MESSAGE_GONE', 'SUBSCRIPTION_DISABLED', 'SECRET_UNREADABLE'];

function deliveryError(tt: ReturnType<typeof useT>, code: string | null): string {
  if (!code) return '—';
  if (code.startsWith('HTTP_')) return tt('events.err_HTTP', { status: code.slice(5) });
  return EVENT_ERRORS.includes(code) ? tt(`events.err_${code}`) : code;
}

function SubscriptionForm({ botId, sub, onClose, onSaved }: { botId: string; sub: EventSubscription | null; onClose: () => void; onSaved: (secret: string | null) => void }) {
  const tt = useT();
  const { api } = useApp();
  const run = useRun();
  const [url, setUrl] = useState(sub?.url ?? 'https://');
  const [types, setTypes] = useState<EventType[]>(sub?.event_types ?? ['message.created', 'mention']);
  const [busy, setBusy] = useState(false);
  const valid = /^https?:\/\/[^/\s]+/.test(url.trim()) && types.length > 0;
  return (
    <Dialog title={sub ? tt('events.editTitle') : tt('events.new')} onClose={onClose} footer={<><Button onClick={onClose}>{tt('common.cancel')}</Button>
      <Button variant="primary" busy={busy} disabled={!valid} onClick={async () => {
        setBusy(true); let secret: string | null = null;
        const ok = await run(async () => {
          if (sub) await api.admin.updateEventSubscription(sub.id, { url: url.trim(), event_types: types });
          else secret = (await api.admin.createEventSubscription({ bot_id: botId, url: url.trim(), event_types: types })).secret;
        }, sub ? tt('common.saved') : tt('common.created'));
        setBusy(false); if (ok) onSaved(secret);
      }}>{sub ? tt('common.save') : tt('common.create')}</Button></>}>
      <Field label={tt('events.url')} hint={tt('events.urlHint')}>{(id) => <input id={id} type="url" value={url} maxLength={2000} onChange={(e) => setUrl(e.target.value)} />}</Field>
      <fieldset className="scopes">
        <legend>{tt('events.types')}</legend>
        {EVENT_TYPES.map((t) => (
          <label key={t} className="check"><input type="checkbox" checked={types.includes(t)} onChange={(e) => setTypes((x) => (e.target.checked ? [...x, t] : x.filter((y) => y !== t)))} />
            <span>{tt(eventKey(t))} <code className="sub">{t}</code></span></label>
        ))}
      </fieldset>
      <p className="note">{tt('events.privacy')}</p>
    </Dialog>
  );
}

function Deliveries({ sub, onClose }: { sub: EventSubscription; onClose: () => void }) {
  const tt = useT();
  const { api } = useApp();
  const list = useCursorList((c) => api.admin.eventDeliveries(sub.id, { cursor: c, limit: 50 }), [sub.id]);
  return (
    <Dialog title={tt('events.deliveriesTitle')} wide onClose={onClose} footer={<Button onClick={onClose}>{tt('common.close')}</Button>}>
      <p className="sub"><code className="url">{sub.url}</code></p>
      <ListState loading={list.loading} error={list.error} reload={list.retry} count={list.items.length} empty={null} rows={4}>
        {list.items.length === 0 ? (list.loading ? null : <p className="sub">{tt('events.noDeliveries')}</p>) : (
          <div className="tbl-wrap"><table className="tbl">
            <thead><tr><th>{tt('admin.time')}</th><th>{tt('events.event')}</th><th>{tt('admin.status')}</th><th>{tt('events.attempts')}</th><th>{tt('admin.error')}</th></tr></thead>
            <tbody>{list.items.map((d) => (
              <tr key={d.id}>
                <td>{dateTime(d.created_at)}</td>
                <td><code>{d.event_type}</code></td>
                <td><span className={`badge ${d.state === 'delivered' ? 'ok' : d.state === 'failed' ? 'danger' : 'warn'}`}>{tt(`events.state_${d.state}`)}</span></td>
                <td>{d.attempts}</td>
                <td>{deliveryError(tt, d.last_error)}</td>
              </tr>
            ))}</tbody></table></div>
        )}
      </ListState>
      <LoadMore more={list.more} loading={list.loading} onClick={list.loadMore} />
    </Dialog>
  );
}
