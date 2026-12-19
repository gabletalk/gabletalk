import type { AdminCustomEmoji } from '@app/client-sdk';
import { useEffect, useState } from 'react';
import { Icon } from '../../components/Icon';
import { Button, ConfirmDialog, Dialog, EmptyState, Field, useAsync } from '../../components/ui';
import { errorText, useT } from '../../i18n';
import { useToast } from '../../components/Toast';
import { useApp } from '../../lib/app';
import { dateTime } from '../../lib/time';
import { ListState, PageHead, useRun } from './kit';

const NAME_RE = /^[a-z0-9_-]{1,32}$/;
const ACCEPT = 'image/png,image/jpeg,image/gif,image/webp';
const MAX_BYTES = 1 << 20;

/** Custom emoji (M14-02): admins add and delete them; everyone uses them as :name:. */
export function CustomEmojiPage() {
  const tt = useT();
  const { api } = useApp();
  const run = useRun();
  const list = useAsync(() => api.admin.emoji(), [api]);
  const [adding, setAdding] = useState(false);
  const [del, setDel] = useState<AdminCustomEmoji | null>(null);
  const items = list.data?.items ?? [];
  const add = <Button variant="primary" onClick={() => setAdding(true)}><Icon name="add" size={14} />{tt('emoji.add')}</Button>;
  return (
    <>
      <PageHead title={tt('emoji.title')} sub={list.data ? tt('emoji.count', { count: items.length, limit: list.data.limit }) : undefined} actions={add} />
      <p className="sub">{tt('emoji.pageHint')}</p>
      <ListState loading={list.loading} error={list.error} reload={list.reload} count={items.length} empty={null}>
        {items.length === 0 ? (list.loading ? null : <EmptyState title={tt('emoji.none')} text={tt('emoji.noneHint')} action={add} />) : (
          <div className="tbl-wrap"><table className="tbl">
            <thead><tr><th>{tt('emoji.image')}</th><th>{tt('admin.name')}</th><th>{tt('emoji.addedBy')}</th><th>{tt('admin.created')}</th><th><span className="sr-only">{tt('admin.actions')}</span></th></tr></thead>
            <tbody>{items.map((e) => (
              <tr key={e.name}>
                <td><img className="cemoji-admin" src={e.url} alt={`:${e.name}:`} /></td>
                <td><code>:{e.name}:</code></td>
                <td>{e.created_by?.display_name ?? '—'}</td>
                <td>{dateTime(e.created_at)}</td>
                <td><Button variant="ghost" aria-label={tt('emoji.deleteNamed', { name: e.name })} onClick={() => setDel(e)}>{tt('common.delete')}</Button></td>
              </tr>
            ))}</tbody></table></div>
        )}
      </ListState>
      {adding && <AddDialog taken={new Set(items.map((e) => e.name))} onClose={() => setAdding(false)} onAdded={() => { setAdding(false); list.reload(); }} />}
      {del && <ConfirmDialog title={tt('emoji.deleteTitle', { name: del.name })} body={tt('emoji.deleteBody')} confirmLabel={tt('common.delete')} danger onClose={() => setDel(null)}
        onConfirm={async () => { if (await run(async () => { await api.admin.deleteEmoji(del.name); list.reload(); }, tt('emoji.deleted'))) setDel(null); }} />}
    </>
  );
}

/** A name from a file name: "Party Parrot.gif" -> "party-parrot". */
export function nameFromFile(file: string): string {
  return file.replace(/\.[^.]+$/, '').toLowerCase().replace(/[^a-z0-9_-]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 32);
}

function AddDialog({ taken, onClose, onAdded }: { taken: Set<string>; onClose: () => void; onAdded: () => void }) {
  const tt = useT();
  const { api } = useApp();
  const toast = useToast();
  const [name, setName] = useState('');
  const [file, setFile] = useState<File | null>(null);
  const [preview, setPreview] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [serverError, setServerError] = useState<string | null>(null);
  useEffect(() => {
    if (!file) { setPreview(null); return; }
    const u = URL.createObjectURL(file);
    setPreview(u);
    return () => URL.revokeObjectURL(u);
  }, [file]);
  const n = name.trim().replace(/^:|:$/g, '');
  const nameError = !n ? null : !NAME_RE.test(n) ? tt('emoji.nameRule') : taken.has(n) ? tt('err.EMOJI_NAME_TAKEN') : null;
  const fileError = file && file.size > MAX_BYTES ? tt('emoji.fileTooBig') : null;
  const ready = !!n && !nameError && !!file && !fileError;
  const submit = async () => {
    if (!file) return;
    setBusy(true);
    setServerError(null);
    try {
      await api.admin.addEmoji(n, file);
      toast.push(tt('emoji.added', { name: n }));
      onAdded();
    } catch (e) {
      const reason = (e as { details?: { reason?: string } })?.details?.reason;
      setServerError(reason && ['format', 'pixels', 'frames', 'too_large', 'unreadable'].includes(reason) ? tt(`emoji.reason_${reason}`) : errorText(tt, e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog title={tt('emoji.add')} onClose={onClose} footer={<><Button onClick={onClose}>{tt('common.cancel')}</Button><Button variant="primary" busy={busy} disabled={!ready} onClick={() => void submit()}>{tt('emoji.add')}</Button></>}>
      <Field label={tt('emoji.file')} hint={tt('emoji.fileHint')} error={fileError}>{(id) => (
        <input id={id} type="file" accept={ACCEPT} onChange={(e) => { const f = e.target.files?.[0] ?? null; setFile(f); setServerError(null); if (f && !name) setName(nameFromFile(f.name)); }} />
      )}</Field>
      {preview && <div className="emoji-preview" aria-hidden><img src={preview} alt="" /><img src={preview} alt="" className="small" /></div>}
      <Field label={tt('admin.name')} hint={tt('emoji.nameHint')} error={nameError}>{(id) => (
        <input id={id} value={name} maxLength={34} autoComplete="off" spellCheck={false} onChange={(e) => { setName(e.target.value.toLowerCase()); setServerError(null); }} />
      )}</Field>
      {serverError && <p className="field-error" role="alert">{serverError}</p>}
    </Dialog>
  );
}
