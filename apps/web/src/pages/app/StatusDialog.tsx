import type { CustomStatus } from '@app/client-sdk';
import { useRef, useState } from 'react';
import { Button, Dialog, Field } from '../../components/ui';
import { errorText, useT } from '../../i18n';
import { useApp } from '../../lib/app';
import { STATUS_EXPIRIES, STATUS_PRESETS, type StatusExpiry, statusExpiry } from '../../lib/status';
import { EmojiPicker } from './MessageList';

const MAX_TEXT = 100;

/** Set, change or clear my custom status (PRD 3.7). */
export function StatusDialog({ current, onClose }: { current: CustomStatus | null; onClose: () => void }) {
  const tt = useT();
  const { api, client, me, setMe } = useApp();
  const [emoji, setEmoji] = useState(current?.emoji ?? '');
  const [text, setText] = useState(current?.text ?? '');
  const [expiry, setExpiry] = useState<StatusExpiry>(current ? 'never' : 'today');
  // an existing status keeps its own end time unless another one is picked
  const [keepEnd, setKeepEnd] = useState(!!current?.expires_at);
  const [pick, setPick] = useState(false);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const pickRef = useRef<HTMLButtonElement>(null);

  const apply = (cs: CustomStatus | null) => {
    client.store.setPresence(me.id, { ...(client.store.getState().presence[me.id] ?? { status: 'online', dnd_active: !!me.dnd_active }), custom_status: cs });
    setMe({ ...me, custom_status: cs });
  };
  const run = async (fn: () => Promise<void>) => {
    setBusy(true); setErr(null);
    try { await fn(); onClose(); } catch (e) { setErr(errorText(tt, e)); } finally { setBusy(false); }
  };
  const save = () => run(async () => {
    const r = await api.me.setStatus({ emoji, text: text.trim(), expires_at: keepEnd ? current?.expires_at ?? null : statusExpiry(expiry) });
    apply(r.custom_status);
  });
  const clear = () => run(async () => { await api.me.clearStatus(); apply(null); });
  const empty = !emoji && !text.trim();

  return (
    <Dialog title={current ? tt('status.edit') : tt('status.set')} onClose={onClose} footer={<>
      {current && <Button variant="ghost" onClick={() => void clear()} disabled={busy}>{tt('status.clear')}</Button>}
      <span className="grow" />
      <Button onClick={onClose}>{tt('common.cancel')}</Button>
      <Button variant="primary" busy={busy} disabled={empty} onClick={() => void save()}>{tt('common.save')}</Button>
    </>}>
      <div className="status-input">
        <button ref={pickRef} type="button" className="icon-btn status-emoji" aria-label={tt('status.pickEmoji')} aria-expanded={pick} onClick={() => setPick((v) => !v)}>
          {emoji || '🙂'}
        </button>
        <input data-autofocus value={text} maxLength={MAX_TEXT} placeholder={tt('status.placeholder')} aria-label={tt('status.text')}
          onChange={(e) => setText(e.target.value)} onKeyDown={(e) => { if (e.key === 'Enter' && !empty && !busy) void save(); }} />
        {(emoji || text) && <button type="button" className="icon-btn" aria-label={tt('status.reset')} onClick={() => { setEmoji(''); setText(''); }}>×</button>}
      </div>
      {pick && <EmojiPicker anchor={pickRef} custom={false} onPick={setEmoji} onClose={() => setPick(false)} />}
      {empty && (
        <div className="status-presets" role="group" aria-label={tt('status.suggestions')}>
          {STATUS_PRESETS.map((p) => (
            <button key={p.key} type="button" className="list-row" onClick={() => { setEmoji(p.emoji); setText(tt(p.key)); setExpiry(p.expiry); setKeepEnd(false); }}>
              <span className="status-emoji">{p.emoji}</span><span className="grow">{tt(p.key)}</span><span className="sub">{tt(`status.until.${p.expiry}`)}</span>
            </button>
          ))}
        </div>
      )}
      <Field label={tt('status.clearAfter')}>{(id) => (
        <select id={id} value={keepEnd ? 'keep' : expiry} onChange={(e) => { if (e.target.value === 'keep') { setKeepEnd(true); } else { setKeepEnd(false); setExpiry(e.target.value as StatusExpiry); } }}>
          {keepEnd && current?.expires_at && <option value="keep">{tt('status.keepUntil', { time: new Date(current.expires_at).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' }) })}</option>}
          {STATUS_EXPIRIES.map((k) => <option key={k} value={k}>{tt(`status.after.${k}`)}</option>)}
        </select>
      )}</Field>
      {err && <div className="auth-error" role="alert">{err}</div>}
    </Dialog>
  );
}
