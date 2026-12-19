import type { RetentionPolicy } from '@app/client-sdk';
import { useEffect, useState } from 'react';
import { Icon } from '../../components/Icon';
import { Button, Dialog, EmptyState, Field, useAsync } from '../../components/ui';
import { errorText, getLocale, useT } from '../../i18n';
import { useToast } from '../../components/Toast';
import { useApp } from '../../lib/app';
import { dateTime } from '../../lib/time';
import { ListState, PageHead } from './kit';

type TFn = ReturnType<typeof useT>;
type Keep = number | null;

export const keepLabel = (tt: TFn, k: Keep) => (k === null ? tt('retention.forever') : tt('retention.days', { count: k }));

/** "Delete after 30 days", plus the change waiting for its grace period, if any. */
function PolicyText({ policy, workspaceKeep }: { policy: RetentionPolicy; workspaceKeep?: Keep }) {
  const tt = useT();
  const label = (k: Keep, inherit?: boolean) => (inherit ? `${tt('retention.followsWorkspace')} (${keepLabel(tt, workspaceKeep ?? null)})` : keepLabel(tt, k));
  return (
    <>
      <span>{label(policy.keep_days, policy.inherit)}</span>
      {policy.pending && policy.previous && policy.effective_at && (
        <span className="sub ret-pending" role="note">{tt('retention.pending', { next: label(policy.keep_days, policy.inherit), date: dateTime(policy.effective_at), current: label(policy.previous.keep_days, policy.previous.inherit) })}</span>
      )}
    </>
  );
}

/**
 * Message retention (M15-01, owner only). Saving a value that keeps less than what applies now is refused by
 * the server with RETENTION_CONFIRM_REQUIRED and the counts; the owner then types a word to confirm.
 */
export function RetentionPage() {
  const tt = useT();
  const { api } = useApp();
  const data = useAsync(() => api.admin.retention(), [api]);
  const [edit, setEdit] = useState<null | { kind: 'workspace' } | { kind: 'channel'; id: string | null; name: string | null; keep: Keep }>(null);
  const [inherit, setInherit] = useState<{ id: string; name: string | null } | null>(null);
  const d = data.data;
  const wsKeep = d?.workspace.keep_days ?? null;
  const channels = d?.conversations ?? [];
  const chanName = (c: { type: string; name: string | null }) => `${c.type === 'private_channel' ? '🔒 ' : '#'}${c.name ?? ''}`;
  return (
    <>
      <PageHead title={tt('retention.title')} />
      <p className="sub">{tt('retention.pageHint')}</p>
      <ListState loading={data.loading} error={data.error} reload={data.reload} count={d ? 1 : 0} empty={null}>
        {d && (
          <>
            <section className="sec">
              <div className="sec-head">
                <h2>{tt('retention.workspace')}</h2>
                <Button onClick={() => setEdit({ kind: 'workspace' })}>{tt('retention.change')}</Button>
              </div>
              <p><PolicyText policy={d.workspace} /></p>
            </section>
            <section className="sec">
              <div className="sec-head">
                <h2>{tt('retention.channels')}</h2>
                <Button onClick={() => setEdit({ kind: 'channel', id: null, name: null, keep: wsKeep })}><Icon name="add" size={14} />{tt('retention.addChannel')}</Button>
              </div>
              {channels.length === 0 ? <EmptyState title={tt('retention.noChannels')} /> : (
                <div className="tbl-wrap"><table className="tbl">
                  <thead><tr><th>{tt('retention.channel')}</th><th>{tt('retention.policy')}</th><th><span className="sr-only">{tt('admin.actions')}</span></th></tr></thead>
                  <tbody>{channels.map(({ conversation: c, policy }) => (
                    <tr key={c.id}>
                      <td>{chanName(c)}</td>
                      <td><PolicyText policy={policy} workspaceKeep={wsKeep} /></td>
                      <td><div className="btn-row">
                        <Button onClick={() => setEdit({ kind: 'channel', id: c.id, name: chanName(c), keep: policy.inherit ? wsKeep : policy.keep_days })}>{tt('retention.change')}</Button>
                        {!policy.inherit && <Button variant="ghost" onClick={() => setInherit({ id: c.id, name: chanName(c) })}>{tt('retention.useWorkspace')}</Button>}
                      </div></td>
                    </tr>
                  ))}</tbody></table></div>
              )}
            </section>
          </>
        )}
      </ListState>
      {edit?.kind === 'workspace' && d && (
        <PolicyDialog title={tt('retention.editWorkspace')} initial={wsKeep} max={d.max_days} onClose={() => setEdit(null)}
          onDone={() => { setEdit(null); data.reload(); }} save={(k, confirm) => api.admin.setRetention(k, confirm)} />
      )}
      {edit?.kind === 'channel' && d && (
        <PolicyDialog title={edit.name ? tt('retention.editChannel', { name: edit.name }) : tt('retention.newChannel')} initial={edit.keep} max={d.max_days} pickChannel={!edit.id}
          onClose={() => setEdit(null)} onDone={() => { setEdit(null); data.reload(); }}
          save={(k, confirm, picked) => api.admin.setChannelRetention((edit.id ?? picked)!, k, confirm)} />
      )}
      {inherit && (
        <ConfirmFlow onClose={() => setInherit(null)} onDone={() => { setInherit(null); data.reload(); }}
          save={(confirm) => api.admin.clearChannelRetention(inherit.id, confirm)} />
      )}
    </>
  );
}

interface Preview { messages: number; files: number; keep_days: number; effective_at: string }

const needsConfirm = (e: unknown): Preview | null => {
  const err = e as { code?: string; details?: Preview | null };
  return err?.code === 'RETENTION_CONFIRM_REQUIRED' && err.details ? err.details : null;
};

/** The typed confirmation shown when the server says a change deletes messages. */
function ConfirmDialog({ preview, onCancel, onConfirm }: { preview: Preview; onCancel: () => void; onConfirm: () => Promise<void> }) {
  const tt = useT();
  const word = tt('retention.confirmWord');
  const [typed, setTyped] = useState('');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const date = dateTime(preview.effective_at);
  const num = new Intl.NumberFormat(getLocale());
  const go = async () => {
    setBusy(true); setErr(null);
    try { await onConfirm(); } catch (e) { setErr(errorText(tt, e)); setBusy(false); }
  };
  return (
    <Dialog title={tt('retention.confirmTitle')} onClose={onCancel} footer={<>
      <Button onClick={onCancel}>{tt('common.cancel')}</Button>
      <Button variant="danger" busy={busy} disabled={typed.trim() !== word} onClick={() => void go()}>{tt('retention.confirmAction')}</Button>
    </>}>
      <p className="note warn">{tt('retention.confirmBody', { count: preview.keep_days, date, messages: num.format(preview.messages), files: num.format(preview.files) })}</p>
      <p>{tt('retention.confirmGrace', { date })}</p>
      <Field label={tt('retention.confirmType', { word })}>{(id) => <input id={id} value={typed} autoComplete="off" spellCheck={false} onChange={(e) => setTyped(e.target.value)} />}</Field>
      {err && <p className="field-error" role="alert">{err}</p>}
    </Dialog>
  );
}

/** "Use workspace policy": saves at once, or asks for the typed confirmation when that keeps less. */
function ConfirmFlow({ save, onClose, onDone }: { save: (confirm: boolean) => Promise<unknown>; onClose: () => void; onDone: () => void }) {
  const tt = useT();
  const toast = useToast();
  const [preview, setPreview] = useState<Preview | null>(null);
  useEffect(() => {
    let live = true;
    save(false).then(() => { if (live) { toast.push(tt('retention.saved')); onDone(); } }, (e) => {
      if (!live) return;
      const p = needsConfirm(e);
      if (p) setPreview(p); else { toast.push(errorText(tt, e), { kind: 'error' }); onClose(); }
    });
    return () => { live = false; };
  }, []); // eslint-disable-line react-hooks/exhaustive-deps
  if (!preview) return null;
  return <ConfirmDialog preview={preview} onCancel={onClose} onConfirm={async () => { await save(true); toast.push(tt('retention.saved')); onDone(); }} />;
}

function PolicyDialog({ title, initial, max, pickChannel, save, onClose, onDone }: {
  title: string; initial: Keep; max: number; pickChannel?: boolean;
  save: (k: Keep, confirm: boolean, channelId?: string) => Promise<unknown>; onClose: () => void; onDone: () => void;
}) {
  const tt = useT();
  const toast = useToast();
  const [forever, setForever] = useState(initial === null);
  const [days, setDays] = useState(initial === null ? '90' : String(initial));
  const [channel, setChannel] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [preview, setPreview] = useState<Preview | null>(null);
  const n = Number(days);
  const daysError = forever || /^\d+$/.test(days.trim()) && n >= 1 && n <= max ? null : tt('retention.daysRule', { max });
  const keep: Keep = forever ? null : n;
  const ready = !daysError && (!pickChannel || !!channel);
  const submit = async () => {
    setBusy(true); setErr(null);
    try {
      await save(keep, false, channel ?? undefined);
      toast.push(tt('retention.saved'));
      onDone();
    } catch (e) {
      const p = needsConfirm(e);
      if (p) setPreview(p); else setErr(errorText(tt, e));
    } finally { setBusy(false); }
  };
  if (preview) {
    return <ConfirmDialog preview={preview} onCancel={() => setPreview(null)}
      onConfirm={async () => { await save(keep, true, channel ?? undefined); toast.push(tt('retention.saved')); onDone(); }} />;
  }
  return (
    <Dialog title={title} onClose={onClose} footer={<><Button onClick={onClose}>{tt('common.cancel')}</Button><Button variant="primary" busy={busy} disabled={!ready} onClick={() => void submit()}>{tt('common.save')}</Button></>}>
      {pickChannel && <ChannelPicker value={channel} onChange={setChannel} />}
      <fieldset className="radios">
        <legend>{tt('retention.keep')}</legend>
        <label className="check"><input type="radio" name="keep" checked={forever} onChange={() => setForever(true)} />{tt('retention.optForever')}</label>
        <label className="check"><input type="radio" name="keep" checked={!forever} onChange={() => setForever(false)} />{tt('retention.optDays')}</label>
      </fieldset>
      {!forever && <Field label={tt('retention.daysLabel')} error={daysError}>{(id) => (
        <input id={id} inputMode="numeric" value={days} aria-invalid={!!daysError} onChange={(e) => setDays(e.target.value)} />
      )}</Field>}
      {err && <p className="field-error" role="alert">{err}</p>}
    </Dialog>
  );
}

/** Channel search for a new per-channel policy (admins see private channels as metadata only). */
function ChannelPicker({ value, onChange }: { value: string | null; onChange: (id: string) => void }) {
  const tt = useT();
  const { api } = useApp();
  const [q, setQ] = useState('');
  const res = useAsync(() => api.admin.conversations({ q: q || undefined, archived: false, limit: 20 }), [api, q]);
  const items = res.data?.items ?? [];
  return (
    <fieldset className="radios">
      <legend>{tt('retention.channel')}</legend>
      <input type="search" aria-label={tt('retention.searchChannels')} placeholder={tt('retention.searchChannels')} value={q} onChange={(e) => setQ(e.target.value)} />
      <div className="pick-list">
        {items.map((c) => (
          <label key={c.id} className="check">
            <input type="radio" name="channel" checked={value === c.id} onChange={() => onChange(c.id)} />
            {c.type === 'private_channel' ? <Icon name="lock-2" size={14} /> : <Icon name="hashtag" size={14} />}{c.name}
          </label>
        ))}
        {!res.loading && items.length === 0 && <p className="sub">{tt('retention.noMatches')}</p>}
      </div>
    </fieldset>
  );
}
