import type { AdminSecurity, AdminSettings } from '@app/client-sdk';
import { Icon } from '../../components/Icon';
import { type ReactNode, useEffect, useState } from 'react';
import { Button, ErrorBox, Field, Skeleton, useAsync } from '../../components/ui';
import { brand } from '../../brand.generated';
import { errorText, useLocale, useT } from '../../i18n';
import { useApp } from '../../lib/app';
import { PageHead, useRun } from './kit';

type S = AdminSettings & { notification_preview?: 'allow' | 'hidden' };

function OwnerOnly() {
  const tt = useT();
  return <span className="lock" title={tt('admin.ownerOnly')}><Icon name="lock-2" size={12} /> {tt('admin.ownerOnly')}</span>;
}

function Group({ title, children }: { title: string; children: ReactNode }) {
  return <section className="sec"><h2>{title}</h2><div className="form-grid">{children}</div></section>;
}

export function WorkspaceSettings() {
  const tt = useT();
  const locale = useLocale();
  const { api, isOwner, reloadWorkspace } = useApp();
  const run = useRun();
  const remote = useAsync(() => api.admin.settings(), []);
  const [form, setForm] = useState<S | null>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => { if (remote.data) setForm({ ...remote.data }); }, [remote.data]);
  if (remote.error) return <ErrorBox text={errorText(tt, remote.error)} onRetry={remote.reload} />;
  if (!form || !remote.data) return <Skeleton rows={8} h={32} />;
  const base = remote.data as S;
  const set = <K extends keyof S>(k: K, v: S[K]) => setForm((f) => (f ? { ...f, [k]: v } : f));
  const dirty = (Object.keys(form) as Array<keyof S>).filter((k) => JSON.stringify(form[k]) !== JSON.stringify(base[k]));
  const nullableNum = (v: string): number | null => (v === '' ? null : Math.max(0, Number(v)));
  const save = async () => {
    setBusy(true);
    const patch: Record<string, unknown> = {};
    for (const k of dirty) patch[k] = form[k];
    const ok = await run(async () => { const next = await api.admin.updateSettings(patch as Partial<AdminSettings>); remote.reload(); void reloadWorkspace(); return next; });
    setBusy(false);
    return ok;
  };
  const sel = (id: string, k: keyof S, opts: Array<[string, string]>, owner = false) => (
    <select id={id} value={String(form[k] ?? '')} disabled={owner && !isOwner} onChange={(e) => set(k, e.target.value as never)}>{opts.map(([v, l]) => <option key={v} value={v}>{l}</option>)}</select>
  );
  return (
    <>
    <form onSubmit={(e) => { e.preventDefault(); void save(); }}>
      <PageHead title={tt('admin.workspaceSettings')} actions={<Button type="submit" variant="primary" busy={busy} disabled={dirty.length === 0}>{tt('common.save')}</Button>} />
      {!isOwner && <p className="note" role="status"><Icon name="lock-2" size={13} /> {tt('admin.ownerOnlyNote')}</p>}
      <Group title={tt('admin.groupGeneral')}>
        <Field label={tt('admin.wsName')}>{(id) => <input id={id} value={form.name} maxLength={80} onChange={(e) => set('name', e.target.value)} />}</Field>
        <Field label={tt('admin.defaultTheme')}>{(id) => sel(id, 'default_theme', [['', tt('admin.brandDefault')], ...brand.themes.map((th): [string, string] => [th.id, th.name[locale] ?? th.name.en])])}</Field>
        <Field label={tt('admin.defaultDensity')}>{(id) => sel(id, 'default_density', [['', tt('admin.brandDefault')], ['comfortable', tt('set.density.comfortable')], ['compact', tt('set.density.compact')]])}</Field>
        <Field label={<>{tt('admin.privacyNoticeUrl')} {!isOwner && <OwnerOnly />}</>} hint={tt('admin.privacyNoticeUrlHint')}>
          {(id) => <input id={id} type="url" disabled={!isOwner} maxLength={2000} value={form.privacy_notice_url ?? ''} placeholder="https://" onChange={(e) => set('privacy_notice_url', e.target.value.trim() === '' ? null : e.target.value)} />}
        </Field>
      </Group>
      <Group title={tt('admin.groupAccess')}>
        <Field label={<>{tt('admin.allowedDomains')} {!isOwner && <OwnerOnly />}</> } hint={tt('admin.allowedDomainsHint')}>
          {(id) => <input id={id} disabled={!isOwner} value={form.allowed_email_domains.join(', ')} placeholder="example.com" onChange={(e) => set('allowed_email_domains', e.target.value.split(/[\s,]+/).filter(Boolean))} />}
        </Field>
        <Field label={<>{tt('admin.joinByDomain')} {!isOwner && <OwnerOnly />}</>}>{(id) => sel(id, 'join_by_domain', [['false', tt('common.no')], ['true', tt('common.yes')]], true)}</Field>
        <Field label={<>{tt('admin.guestAccounts')} {!isOwner && <OwnerOnly />}</>} hint={tt('admin.guestAccountsHint')}>{(id) => (
          <select id={id} disabled={!isOwner} value={form.guest_accounts ? 'true' : 'false'} onChange={(e) => set('guest_accounts', e.target.value === 'true')}><option value="false">{tt('common.no')}</option><option value="true">{tt('common.yes')}</option></select>
        )}</Field>
        <Field label={<>{tt('admin.invitePolicy')} {!isOwner && <OwnerOnly />}</>}>{(id) => sel(id, 'invite_policy', [['admins', tt('admin.onlyAdmins')], ['members', tt('admin.allMembers')]], true)}</Field>
        <Field label={tt('admin.channelInviteScope')}>{(id) => sel(id, 'channel_invite_scope', [['members', tt('admin.allMembers')], ['managers', tt('admin.onlyManagers')]])}</Field>
        <Field label={tt('admin.webhookCreators')}>{(id) => sel(id, 'webhook_creators', [['admins', tt('admin.onlyAdmins')], ['members', tt('admin.channelManagers')]])}</Field>
      </Group>
      <Group title={tt('admin.groupMessaging')}>
        <Field label={tt('admin.canCreateChannels')}>{(id) => sel(id, 'can_create_channels', [['everyone', tt('admin.everyone')], ['admins', tt('admin.onlyAdmins')]])}</Field>
        <Field label={tt('admin.mentionAll')}>{(id) => sel(id, 'mention_all_scope', [['everyone', tt('admin.everyone')], ['managers', tt('admin.onlyManagers')], ['admins', tt('admin.onlyAdmins')]])}</Field>
        <Field label={tt('admin.mentionThreshold')} hint={tt('admin.mentionThresholdHint')}>{(id) => <input id={id} type="number" min={1} value={form.mention_confirm_threshold} onChange={(e) => set('mention_confirm_threshold', Math.max(1, Number(e.target.value)))} />}</Field>
        <Field label={tt('admin.editWindow')} hint={tt('admin.windowHint')}>{(id) => <input id={id} type="number" min={0} value={form.edit_window_s ?? ''} onChange={(e) => set('edit_window_s', nullableNum(e.target.value))} />}</Field>
        <Field label={tt('admin.deleteWindow')} hint={tt('admin.windowHint')}>{(id) => <input id={id} type="number" min={0} value={form.delete_window_s ?? ''} onChange={(e) => set('delete_window_s', nullableNum(e.target.value))} />}</Field>
        <Field label={tt('admin.groupMax')}>{(id) => <input id={id} type="number" min={3} value={form.group_dm_max_members} onChange={(e) => set('group_dm_max_members', Math.max(3, Number(e.target.value)))} />}</Field>
        <Field label={tt('admin.maxUploadMb')} hint={tt('admin.maxUploadHint')}>{(id) => <input id={id} type="number" min={1} value={Math.round(form.max_upload_bytes / 1048576)} onChange={(e) => set('max_upload_bytes', Math.max(1, Number(e.target.value)) * 1048576)} />}</Field>
        <Field label={tt('admin.notifPreview')} hint={tt('admin.notifPreviewHint')}>{(id) => sel(id, 'notification_preview', [['allow', tt('admin.allow')], ['hidden', tt('admin.hidden')]])}</Field>
        <Field label={tt('admin.allowForwarding')} hint={tt('admin.allowForwardingHint')}>
          {(id) => <select id={id} value={form.allow_forwarding === false ? 'false' : 'true'} onChange={(e) => set('allow_forwarding', e.target.value === 'true')}><option value="true">{tt('common.yes')}</option><option value="false">{tt('common.no')}</option></select>}
        </Field>
        <Field label={tt('admin.linkPreviews')} hint={tt('admin.linkPreviewsHint')}>
          {(id) => <select id={id} value={form.link_previews === false ? 'false' : 'true'} onChange={(e) => set('link_previews', e.target.value === 'true')}><option value="true">{tt('common.yes')}</option><option value="false">{tt('common.no')}</option></select>}
        </Field>
      </Group>
    </form>
      <SecuritySection />
    </>
  );
}

function SecuritySection() {
  const tt = useT();
  const { api, isOwner } = useApp();
  const run = useRun();
  const remote = useAsync(() => (isOwner ? api.admin.security() : Promise.resolve(null)), [isOwner]);
  const [form, setForm] = useState<AdminSecurity | null>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => { if (remote.data) setForm(structuredClone(remote.data)); }, [remote.data]);
  if (!isOwner) return <section className="sec"><h2>{tt('admin.security')}</h2><p className="note" role="status"><Icon name="lock-2" size={13} /> {tt('admin.securityOwnerOnly')}</p></section>;
  if (remote.error) return <ErrorBox text={errorText(tt, remote.error)} onRetry={remote.reload} />;
  if (!form || !remote.data) return <Skeleton rows={4} h={32} />;
  const changed = JSON.stringify(form) !== JSON.stringify(remote.data);
  const pp = form.password_policy;
  const setPP = (p: Partial<AdminSecurity['password_policy']>) => setForm({ ...form, password_policy: { ...pp, ...p } });
  return (
    <section className="sec">
      <h2>{tt('admin.security')}</h2>
      <div className="form-grid">
        <Field label={tt('admin.require2fa')}>{(id) => <select id={id} value={form.require_2fa} onChange={(e) => setForm({ ...form, require_2fa: e.target.value as AdminSecurity['require_2fa'] })}><option value="off">{tt('admin.off')}</option><option value="admins">{tt('admin.onlyAdmins')}</option><option value="all">{tt('admin.everyone')}</option></select>}</Field>
        <Field label={tt('admin.sessionDays')} hint={tt('admin.sessionHint')}>{(id) => <input id={id} type="number" min={1} value={Math.round(form.session_ttl_s / 86400)} onChange={(e) => setForm({ ...form, session_ttl_s: Math.max(1, Number(e.target.value)) * 86400 })} />}</Field>
        <Field label={tt('admin.minLength')}>{(id) => <input id={id} type="number" min={8} value={pp.min_length} onChange={(e) => setPP({ min_length: Math.max(8, Number(e.target.value)) })} />}</Field>
      </div>
      <div className="checks">
        <label className="check"><input type="checkbox" checked={pp.require_mixed_case} onChange={(e) => setPP({ require_mixed_case: e.target.checked })} />{tt('admin.mixedCase')}</label>
        <label className="check"><input type="checkbox" checked={pp.require_digit} onChange={(e) => setPP({ require_digit: e.target.checked })} />{tt('admin.digit')}</label>
        <label className="check"><input type="checkbox" checked={pp.require_symbol} onChange={(e) => setPP({ require_symbol: e.target.checked })} />{tt('admin.symbol')}</label>
      </div>
      <Button busy={busy} disabled={!changed} onClick={async () => { setBusy(true); await run(async () => { await api.admin.updateSecurity(form); remote.reload(); }); setBusy(false); }}>{tt('admin.saveSecurity')}</Button>
    </section>
  );
}
