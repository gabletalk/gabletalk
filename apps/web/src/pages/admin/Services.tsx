import type { S3BackendConfig, SMTPInput, SMTPSettings, StorageBackend, StorageBackendInput } from '@app/client-sdk';
import { useEffect, useState } from 'react';
import { Icon } from '../../components/Icon';
import { useToast } from '../../components/Toast';
import { Button, ConfirmDialog, Dialog, ErrorBox, Field, Menu, Skeleton, useAsync } from '../../components/ui';
import { errorText, useT } from '../../i18n';
import { useApp } from '../../lib/app';
import { dateTime } from '../../lib/time';
import { webModules } from '../../ext';
import { PageHead, testError, useRun } from './kit';


function fmtBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  const u = ['KB', 'MB', 'GB', 'TB'];
  let v = n / 1024, i = 0;
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return `${v.toFixed(v < 10 ? 1 : 0)} ${u[i]}`;
}

/** Owner-only page: file storage, outgoing email, and the sections of optional modules. */
export function Services() {
  const tt = useT();
  return (
    <>
      <PageHead title={tt('svc.title')} sub={tt('svc.sub')} />
      <StorageSection />
      <SMTPSection />
      {webModules.flatMap((m) => m.adminServices ?? []).map((Section, i) => <Section key={i} />)}
    </>
  );
}

// ---------------------------------------------------------------- storage

function StorageSection() {
  const tt = useT();
  const { api } = useApp();
  const run = useRun();
  const toast = useToast();
  const remote = useAsync(() => api.admin.storageBackends(), []);
  const [edit, setEdit] = useState<StorageBackend | 'new' | null>(null);
  const [activate, setActivate] = useState<StorageBackend | null>(null);
  const [remove, setRemove] = useState<StorageBackend | null>(null);
  if (remote.error) return <ErrorBox text={errorText(tt, remote.error)} onRetry={remote.reload} />;
  const data = remote.data;
  return (
    <section className="sec">
      <div className="sec-head">
        <h2>{tt('svc.storage')}</h2>
        {data?.editable && <Button onClick={() => setEdit('new')}><Icon name="add" size={14} />{tt('svc.addStorage')}</Button>}
      </div>
      <p className="note">{tt('svc.storageHint')}</p>
      {data && !data.editable && <p className="note warn" role="status"><Icon name="lock-2" size={13} /> {tt('svc.storageEnv')}</p>}
      {!data ? <Skeleton rows={2} h={28} /> : (
        <div className="tbl-wrap"><table className="tbl">
          <thead><tr><th>{tt('admin.name')}</th><th>{tt('svc.type')}</th><th>{tt('svc.files')}</th><th>{tt('admin.status')}</th><th /></tr></thead>
          <tbody>{data.items.map((b) => (
            <tr key={b.id}>
              <td>{b.source === 'builtin' ? tt('svc.builtinName') : b.name}{b.config && <div className="sub">{b.config.bucket}{b.config.prefix ? `/${b.config.prefix}` : ''}</div>}</td>
              <td>{b.driver === 'local' ? tt('svc.local') : tt('svc.s3')}{b.source === 'env' && <> <span className="badge">{tt('svc.fromEnv')}</span></>}</td>
              <td>{tt('svc.fileCount', { count: b.files.count })} · {fmtBytes(b.files.bytes)}</td>
              <td>
                {b.error ? <span className="badge danger" title={b.error}><Icon name="error-warning" size={12} />{tt('svc.unavailable')}</span>
                  : b.active ? <span className="badge ok"><Icon name="check" size={12} />{tt('svc.active')}</span>
                    : <span className="badge">{b.files.count > 0 ? tt('svc.readOnly') : tt('svc.idle')}</span>}
              </td>
              <td><div className="btn-row" style={{ justifyContent: 'flex-end', marginBlockEnd: 0 }}>
                {data.editable && !b.active && !b.error && <Button onClick={() => setActivate(b)}>{tt('svc.makeActive')}</Button>}
                {data.editable && b.source === 'admin' && <Menu label={tt('admin.actionsFor', { name: b.name })} trigger={<span>{tt('admin.actions')}</span>} items={[
                { label: tt('common.edit'), hidden: b.source !== 'admin', onSelect: () => setEdit(b) },
                { label: tt('common.delete'), danger: true, hidden: b.source !== 'admin' || b.active || b.files.count > 0, onSelect: () => setRemove(b) },
              ]} />}
              </div></td>
            </tr>
          ))}</tbody>
        </table></div>
      )}
      {edit && <StorageDialog backend={edit === 'new' ? null : edit} onClose={() => setEdit(null)} onSaved={() => { setEdit(null); remote.reload(); }} />}
      {activate && <ConfirmDialog title={tt('svc.activateTitle', { name: activate.source === 'builtin' ? tt('svc.builtinName') : activate.name })} body={tt('svc.activateBody')} confirmLabel={tt('svc.makeActive')} onClose={() => setActivate(null)}
        onConfirm={async () => {
          try { await api.admin.activateStorageBackend(activate.id); toast.push(tt('svc.activated')); setActivate(null); remote.reload(); } catch (e) { toast.push(testError(tt, e), { kind: 'error' }); }
        }} />}
      {remove && <ConfirmDialog title={tt('svc.deleteTitle', { name: remove.name })} body={tt('svc.deleteBody')} confirmLabel={tt('common.delete')} danger onClose={() => setRemove(null)}
        onConfirm={async () => { if (await run(async () => { await api.admin.deleteStorageBackend(remove.id); remote.reload(); })) setRemove(null); }} />}
    </section>
  );
}

const emptyS3: S3BackendConfig = { endpoint: '', region: '', bucket: '', prefix: '', access_key_id: '', force_path_style: false, download_mode: 'redirect' };

function StorageDialog({ backend, onClose, onSaved }: { backend: StorageBackend | null; onClose: () => void; onSaved: () => void }) {
  const tt = useT();
  const { api } = useApp();
  const [name, setName] = useState(backend?.name ?? '');
  const [cfg, setCfg] = useState<S3BackendConfig>(backend?.config ?? emptyS3);
  const [secret, setSecret] = useState('');
  const [busy, setBusy] = useState<'test' | 'save' | null>(null);
  const [result, setResult] = useState<{ ok: boolean; text: string } | null>(null);
  const stored = backend?.secrets?.secret_access_key;
  const inUse = !!backend && (backend.active || backend.files.count > 0);
  const set = <K extends keyof S3BackendConfig>(k: K, v: S3BackendConfig[K]) => { setCfg((c) => ({ ...c, [k]: v })); setResult(null); };
  const body = (): StorageBackendInput => ({ name: name.trim(), ...cfg, ...(secret ? { secret_access_key: secret } : {}) });
  const act = async (kind: 'test' | 'save') => {
    setBusy(kind); setResult(null);
    try {
      if (kind === 'test') {
        await api.admin.testStorageBackend({ ...body(), ...(backend ? { id: backend.id } : {}), name: name.trim() || 'test' });
        setResult({ ok: true, text: tt('svc.testOk') });
      } else {
        if (backend) await api.admin.updateStorageBackend(backend.id, body()); else await api.admin.createStorageBackend(body());
        onSaved();
      }
    } catch (e) { setResult({ ok: false, text: testError(tt, e) }); } finally { setBusy(null); }
  };
  const canSave = name.trim() !== '' && cfg.region.trim() !== '' && cfg.bucket.trim() !== '' && cfg.access_key_id.trim() !== '' && (secret !== '' || !!stored?.set);
  return (
    <Dialog wide title={backend ? tt('svc.editStorage', { name: backend.name }) : tt('svc.addStorage')} onClose={onClose} footer={<>
      <Button onClick={onClose}>{tt('common.cancel')}</Button>
      <Button busy={busy === 'test'} disabled={!canSave || busy !== null} onClick={() => void act('test')}>{tt('svc.test')}</Button>
      <Button variant="primary" busy={busy === 'save'} disabled={!canSave || busy !== null} onClick={() => void act('save')}>{tt('svc.testAndSave')}</Button>
    </>}>
      <p className="note">{tt('svc.s3Intro')}</p>
      <div className="form-grid">
        <Field label={tt('admin.name')}>{(id) => <input id={id} value={name} maxLength={80} placeholder={tt('svc.namePh')} onChange={(e) => setName(e.target.value)} />}</Field>
        <Field label={tt('svc.endpoint')} hint={tt('svc.endpointHint')}>{(id) => <input id={id} value={cfg.endpoint} disabled={inUse} placeholder="https://" onChange={(e) => set('endpoint', e.target.value)} />}</Field>
        <Field label={tt('svc.region')}>{(id) => <input id={id} value={cfg.region} onChange={(e) => set('region', e.target.value)} />}</Field>
        <Field label={tt('svc.bucket')}>{(id) => <input id={id} value={cfg.bucket} disabled={inUse} onChange={(e) => set('bucket', e.target.value)} />}</Field>
        <Field label={tt('svc.prefix')} hint={tt('svc.prefixHint')}>{(id) => <input id={id} value={cfg.prefix} disabled={inUse} onChange={(e) => set('prefix', e.target.value)} />}</Field>
        <Field label={tt('svc.accessKey')}>{(id) => <input id={id} value={cfg.access_key_id} autoComplete="off" spellCheck={false} onChange={(e) => set('access_key_id', e.target.value)} />}</Field>
        <Field label={tt('svc.secretKey')} hint={stored?.set ? tt('svc.secretKeep', { hint: stored.hint ?? '••••' }) : tt('svc.secretWriteOnly')}>
          {(id) => <input id={id} type="password" value={secret} autoComplete="new-password" spellCheck={false} onChange={(e) => { setSecret(e.target.value); setResult(null); }} />}
        </Field>
        <Field label={tt('svc.downloadMode')} hint={tt('svc.downloadModeHint')}>{(id) => (
          <select id={id} value={cfg.download_mode} onChange={(e) => set('download_mode', e.target.value as S3BackendConfig['download_mode'])}>
            <option value="redirect">{tt('svc.modeRedirect')}</option><option value="proxy">{tt('svc.modeProxy')}</option>
          </select>
        )}</Field>
      </div>
      <div className="checks"><label className="check"><input type="checkbox" checked={cfg.force_path_style} onChange={(e) => set('force_path_style', e.target.checked)} />{tt('svc.pathStyle')}</label></div>
      {inUse && <p className="note"><Icon name="information" size={13} /> {tt('svc.locationLocked')}</p>}
      {result && <p className={`note ${result.ok ? 'ok' : 'warn'}`} role="status">{result.text}</p>}
    </Dialog>
  );
}

// ---------------------------------------------------------------- SMTP

const emptySMTP: SMTPInput = { host: '', port: 587, username: '', from: '', tls: 'starttls' };

function SMTPSection() {
  const tt = useT();
  const { api, me } = useApp();
  const run = useRun();
  const remote = useAsync(() => api.admin.smtp(), []);
  const [form, setForm] = useState<SMTPInput>(emptySMTP);
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState<'test' | 'save' | null>(null);
  const [result, setResult] = useState<{ ok: boolean; text: string } | null>(null);
  const [remove, setRemove] = useState(false);
  useEffect(() => { if (remote.data) { setForm(remote.data.config ? { ...remote.data.config } : emptySMTP); setPassword(''); } }, [remote.data]);
  if (remote.error) return <ErrorBox text={errorText(tt, remote.error)} onRetry={remote.reload} />;
  const s: SMTPSettings | undefined = remote.data ?? undefined;
  if (!s) return <section className="sec"><h2>{tt('svc.email')}</h2><Skeleton rows={4} h={28} /></section>;
  const ro = !s.editable;
  const set = <K extends keyof SMTPInput>(k: K, v: SMTPInput[K]) => { setForm((f) => ({ ...f, [k]: v })); setResult(null); };
  const body = (): SMTPInput => ({ ...form, host: form.host.trim(), from: form.from.trim(), username: form.username.trim(), ...(password ? { password } : {}) });
  const canSubmit = form.host.trim() !== '' && form.from.trim() !== '' && form.port > 0;
  const act = async (kind: 'test' | 'save') => {
    setBusy(kind); setResult(null);
    try {
      if (kind === 'test') { await api.admin.testSMTP(body()); setResult({ ok: true, text: tt('svc.testMailSent', { email: me.email }) }); }
      else { await api.admin.saveSMTP(body()); setResult({ ok: true, text: tt('svc.emailSaved', { email: me.email }) }); remote.reload(); }
    } catch (e) { setResult({ ok: false, text: testError(tt, e) }); } finally { setBusy(null); }
  };
  const status = s.source === 'none' ? <span className="badge">{tt('svc.notConfigured')}</span>
    : s.error ? <span className="badge danger">{tt('svc.unavailable')}</span>
      : <span className="badge ok"><Icon name="check" size={12} />{s.source === 'env' ? tt('svc.fromEnv') : tt('svc.configured')}</span>;
  return (
    <section className="sec">
      <div className="sec-head"><h2>{tt('svc.email')} {status}</h2></div>
      <p className="note">{tt('svc.emailHint')}</p>
      {ro && <p className="note warn" role="status"><Icon name="lock-2" size={13} /> {tt('svc.emailEnv')}</p>}
      {s.error && <p className="note warn" role="status">{tt('svc.undecryptable')}</p>}
      <form onSubmit={(e) => { e.preventDefault(); void act('save'); }}>
        <div className="form-grid">
          <Field label={tt('svc.smtpHost')}>{(id) => <input id={id} value={form.host} disabled={ro} placeholder="smtp.example.com" onChange={(e) => set('host', e.target.value)} />}</Field>
          <Field label={tt('svc.smtpPort')}>{(id) => <input id={id} type="number" min={1} max={65535} value={form.port} disabled={ro} onChange={(e) => set('port', Number(e.target.value))} />}</Field>
          <Field label={tt('svc.smtpTls')}>{(id) => (
            <select id={id} value={form.tls} disabled={ro} onChange={(e) => set('tls', e.target.value as SMTPInput['tls'])}>
              <option value="starttls">STARTTLS</option><option value="tls">TLS</option><option value="none">{tt('svc.tlsNone')}</option>
            </select>
          )}</Field>
          <Field label={tt('svc.smtpUser')}>{(id) => <input id={id} value={form.username} disabled={ro} autoComplete="off" onChange={(e) => set('username', e.target.value)} />}</Field>
          <Field label={tt('svc.smtpPassword')} hint={s.secrets.password.set ? tt('svc.secretKeep', { hint: s.secrets.password.hint ?? '••••' }) : tt('svc.secretWriteOnly')}>
            {(id) => <input id={id} type="password" value={password} disabled={ro} autoComplete="new-password" onChange={(e) => { setPassword(e.target.value); setResult(null); }} />}
          </Field>
          <Field label={tt('svc.smtpFrom')}>{(id) => <input id={id} type="email" value={form.from} disabled={ro} placeholder="no-reply@example.com" onChange={(e) => set('from', e.target.value)} />}</Field>
        </div>
        {result && <p className={`note ${result.ok ? 'ok' : 'warn'}`} role="status">{result.text}</p>}
        {s.updated_at && <p className="note">{tt('svc.updatedAt', { time: dateTime(s.updated_at) })}</p>}
        <div className="btn-row">
          <Button type="button" busy={busy === 'test'} disabled={!canSubmit || busy !== null} onClick={() => void act('test')}>{tt('svc.sendTest')}</Button>
          {!ro && <Button type="submit" variant="primary" busy={busy === 'save'} disabled={!canSubmit || busy !== null}>{tt('svc.testAndSave')}</Button>}
          {!ro && s.source === 'admin' && <Button type="button" variant="danger" onClick={() => setRemove(true)}>{tt('svc.removeEmail')}</Button>}
        </div>
      </form>
      {remove && <ConfirmDialog title={tt('svc.removeEmailTitle')} body={tt('svc.removeEmailBody')} confirmLabel={tt('svc.removeEmail')} danger onClose={() => setRemove(false)}
        onConfirm={async () => { if (await run(async () => { await api.admin.deleteSMTP(); remote.reload(); })) setRemove(false); }} />}
    </section>
  );
}
