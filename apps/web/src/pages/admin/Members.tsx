import type { AdminInvite, AdminMember, Role } from '@app/client-sdk';
import { Icon } from '../../components/Icon';
import { useEffect, useState } from 'react';
import { Avatar, Button, ConfirmDialog, Dialog, EmptyState, Field, Menu } from '../../components/ui';
import { useT } from '../../i18n';
import { useApp, useStore } from '../../lib/app';
import { dateTime } from '../../lib/time';
import { ListState, LoadMore, PageHead, SecretDialog, useCursorList, useRun } from './kit';

const ROLES: Role[] = ['member', 'admin', 'owner'];
// a guest can be promoted, but nobody is turned into a guest (M14-01)
const rolesFor = (current: Role): Role[] => (current === 'guest' ? ['guest', ...ROLES] : ROLES);

export function Members() {
  const tt = useT();
  const { api, isOwner, me } = useApp();
  const run = useRun();
  const [q, setQ] = useState('');
  const [role, setRole] = useState('');
  const [status, setStatus] = useState('');
  const [invite, setInvite] = useState(false);
  const [secret, setSecret] = useState<{ title: string; hint: string; url: string } | null>(null);
  const [confirm, setConfirm] = useState<null | { kind: 'anonymize' | 'deactivate' | 'reset2fa'; m: AdminMember }>(null);
  const list = useCursorList((c) => api.admin.members({ q: q || undefined, role: role || undefined, status: status || undefined, cursor: c, limit: 50 }), [q, role, status]);
  const patch = (id: string, p: Partial<AdminMember>) => list.setItems((x) => x.map((m) => (m.id === id ? { ...m, ...p } : m)));

  return (
    <>
      <PageHead title={tt('admin.members')} actions={<Button variant="primary" onClick={() => setInvite(true)}><Icon name="user-add" size={14} />{tt('admin.invite')}</Button>} />
      <div className="filters">
        <input type="search" aria-label={tt('admin.searchMembers')} placeholder={tt('admin.searchMembers')} value={q} onChange={(e) => setQ(e.target.value)} />
        <select aria-label={tt('admin.role')} value={role} onChange={(e) => setRole(e.target.value)}>
          <option value="">{tt('admin.allRoles')}</option>{[...ROLES, 'guest' as Role].map((r) => <option key={r} value={r}>{tt(`common.${r}`)}</option>)}
        </select>
        <select aria-label={tt('admin.status')} value={status} onChange={(e) => setStatus(e.target.value)}>
          <option value="">{tt('admin.allStatuses')}</option><option value="active">{tt('admin.active')}</option><option value="deactivated">{tt('admin.deactivated')}</option>
        </select>
      </div>
      <ListState loading={list.loading} error={list.error} reload={list.retry} count={list.items.length} empty={null}>
        {list.items.length === 0 && !list.loading ? <EmptyState title={tt('admin.noMembers')} /> : list.items.length === 0 ? null : (
          <div className="tbl-wrap"><table className="tbl">
            <thead><tr><th>{tt('admin.member')}</th><th>{tt('admin.role')}</th><th>{tt('admin.status')}</th><th>{tt('admin.twofa')}</th><th>{tt('admin.lastActive')}</th><th><span className="sr-only">{tt('admin.actions')}</span></th></tr></thead>
            <tbody>{list.items.map((m) => (
              <tr key={m.id}>
                <td><div className="who"><Avatar id={m.id} name={m.display_name} size={28} /><div><div>{m.display_name}</div><div className="sub">{m.email}</div></div></div></td>
                <td>
                  {isOwner && m.id !== me.id ? (
                    <select aria-label={tt('admin.roleOf', { name: m.display_name })} value={m.role} onChange={(e) => { const r = e.target.value as Role; void run(async () => { await api.admin.setRole(m.id, r); patch(m.id, { role: r }); }); }}>
                      {rolesFor(m.role).map((r) => <option key={r} value={r} disabled={r === 'guest'}>{tt(`common.${r}`)}</option>)}
                    </select>
                  ) : <span title={isOwner ? undefined : tt('admin.ownerOnly')}>{tt(`common.${m.role}`)}</span>}
                </td>
                <td><span className={`badge ${m.status === 'active' ? 'ok' : 'warn'}`}>{tt(m.status === 'active' ? 'admin.active' : 'admin.deactivated')}</span></td>
                <td>{m.two_factor_enabled ? tt('common.yes') : tt('common.no')}</td>
                <td>{m.last_active_at ? dateTime(m.last_active_at) : '—'}</td>
                <td>
                  {/* no admin actions on one's own account: that goes through the personal settings (re-authentication) */}
                  {m.id !== me.id && <Menu label={tt('admin.actionsFor', { name: m.display_name })} trigger={<Icon name="more" size={16} />} items={[
                    { label: tt('admin.resetLink'), onSelect: () => void run(async () => { const r = await api.admin.resetLink(m.id); setSecret({ title: tt('admin.resetLinkTitle'), hint: tt('admin.resetLinkHint', { time: dateTime(r.expires_at) }), url: r.url }); }, tt('admin.linkCreated')) },
                    { label: tt('admin.sendReset'), onSelect: () => void run(() => api.admin.sendReset(m.id), tt('admin.resetSent')) },
                    { label: tt('admin.reset2fa'), hidden: !m.two_factor_enabled, onSelect: () => setConfirm({ kind: 'reset2fa', m }) },
                    { label: tt('admin.revokeSessions'), onSelect: () => void run(async () => { const r = await api.admin.revokeSessions(m.id); return r; }, tt('admin.sessionsRevoked')) },
                    { label: tt('admin.deactivate'), danger: true, hidden: m.status !== 'active', onSelect: () => setConfirm({ kind: 'deactivate', m }) },
                    { label: tt('admin.reactivate'), hidden: m.status === 'active', onSelect: () => void run(async () => { await api.admin.reactivate(m.id); patch(m.id, { status: 'active' }); }) },
                    { label: tt('admin.anonymize'), danger: true, onSelect: () => setConfirm({ kind: 'anonymize', m }) },
                  ]} />}
                </td>
              </tr>
            ))}</tbody></table></div>
        )}
      </ListState>
      <LoadMore more={list.more} loading={list.loading} onClick={list.loadMore} />
      <Invites />
      {invite && <InviteDialog onClose={() => setInvite(false)} onSecret={setSecret} />}
      {secret && <SecretDialog {...secret} onClose={() => setSecret(null)} />}
      {confirm && (
        <ConfirmDialog
          title={tt(`admin.confirm_${confirm.kind}_title`, { name: confirm.m.display_name })}
          body={tt(`admin.confirm_${confirm.kind}_body`)}
          confirmLabel={tt(`admin.confirm_${confirm.kind}_ok`)}
          danger={confirm.kind !== 'reset2fa'}
          onClose={() => setConfirm(null)}
          onConfirm={async () => {
            const { kind, m } = confirm;
            const ok = await run(async () => {
              if (kind === 'anonymize') { await api.admin.anonymize(m.id); list.reload(); }
              else if (kind === 'deactivate') { await api.admin.deactivate(m.id); patch(m.id, { status: 'deactivated' }); }
              else { await api.admin.reset2fa(m.id); patch(m.id, { two_factor_enabled: false }); }
            });
            if (ok) setConfirm(null);
          }} />
      )}
    </>
  );
}

function InviteDialog({ onClose, onSecret }: { onClose: () => void; onSecret: (s: { title: string; hint: string; url: string }) => void }) {
  const tt = useT();
  const { api, client, isOwner } = useApp();
  const run = useRun();
  const [mode, setMode] = useState<'email' | 'link'>('email');
  // Without SMTP an emailed invite can't arrive: open on the link tab instead.
  useEffect(() => { api.admin.dashboard('7d').then((d) => { if (!d.email.configured) setMode('link'); }, () => {}); }, [api]);
  // guest invites are offered only while the owner allows guest accounts (M14-01)
  const [guestsOn, setGuestsOn] = useState(false);
  useEffect(() => { api.admin.settings().then((s) => setGuestsOn(!!s.guest_accounts), () => {}); }, [api]);
  const [emails, setEmails] = useState('');
  const [linkEmail, setLinkEmail] = useState('');
  const [role, setRole] = useState<Role>('member');
  const [days, setDays] = useState(7);
  const [maxUses, setMaxUses] = useState(1);
  const [channels, setChannels] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const guest = role === 'guest';
  // invites can't create owners (the server refuses); admin invites are owner-only
  const roles: Role[] = [...(isOwner ? ['member', 'admin'] as Role[] : ['member' as Role]), ...(guestsOn ? ['guest' as Role] : [])];
  // channels the admin may put a new account into: the ones they belong to
  const convs = useStore(client, (s) => s.conversations);
  const myChannels = Object.values(convs).filter((e) => (e.conversation.type === 'public_channel' || e.conversation.type === 'private_channel')
    && e.membership && !e.membership.left_at && !e.conversation.archived_at).sort((a, b) => (a.conversation.name ?? '').localeCompare(b.conversation.name ?? ''));
  const ready = (mode === 'email' ? !!emails.trim() : !guest || !!linkEmail.trim()) && (!guest || channels.length > 0);
  const submit = async () => {
    setBusy(true);
    const channel_ids = channels.length ? channels : undefined;
    const ok = await run(async () => {
      if (mode === 'email') {
        const list = emails.split(/[\s,;]+/).filter(Boolean);
        await api.admin.inviteByEmail({ emails: list, role, expires_in_s: days * 86400, channel_ids });
      } else {
        const r = await api.admin.createInvite({ role, expires_in_s: days * 86400, max_uses: guest ? 1 : maxUses, email: guest ? linkEmail.trim() : undefined, channel_ids });
        onSecret({ title: tt('admin.inviteLinkTitle'), hint: tt('admin.shownOnce'), url: r.url });
      }
    }, tt('admin.inviteSent'));
    setBusy(false);
    if (ok) onClose();
  };
  return (
    <Dialog title={tt('admin.invite')} onClose={onClose} footer={<><Button onClick={onClose}>{tt('common.cancel')}</Button><Button variant="primary" busy={busy} disabled={!ready} onClick={() => void submit()}>{mode === 'email' ? tt('admin.sendInvites') : tt('admin.createLink')}</Button></>}>
      <div className="tabs" role="tablist">
        {(['email', 'link'] as const).map((k) => <button key={k} role="tab" aria-selected={mode === k} className={mode === k ? 'on' : ''} onClick={() => setMode(k)}>{tt(k === 'email' ? 'admin.byEmail' : 'admin.byLink')}</button>)}
      </div>
      {mode === 'email' && <Field label={tt('admin.emails')} hint={tt('admin.emailsHint')}>{(id) => <textarea id={id} rows={3} value={emails} onChange={(e) => setEmails(e.target.value)} />}</Field>}
      <div className="form-grid">
        <Field label={tt('admin.role')}>{(id) => <select id={id} value={role} onChange={(e) => setRole(e.target.value as Role)}>{roles.map((r) => <option key={r} value={r}>{tt(`common.${r}`)}</option>)}</select>}</Field>
        <Field label={tt('admin.expiresDays')}>{(id) => <input id={id} type="number" min={1} max={90} value={days} onChange={(e) => setDays(Math.max(1, Number(e.target.value)))} />}</Field>
        {mode === 'link' && !guest && <Field label={tt('admin.maxUses')}>{(id) => <input id={id} type="number" min={1} value={maxUses} onChange={(e) => setMaxUses(Math.max(1, Number(e.target.value)))} />}</Field>}
        {mode === 'link' && guest && <Field label={tt('admin.guestEmail')}>{(id) => <input id={id} type="email" value={linkEmail} onChange={(e) => setLinkEmail(e.target.value)} />}</Field>}
      </div>
      {guest && <p className="note" role="note">{tt('admin.guestInviteHint')}</p>}
      <fieldset className="pick-channels">
        <legend>{guest ? tt('admin.guestChannels') : tt('admin.inviteChannels')}</legend>
        {myChannels.length === 0 ? <p className="sub">{tt('admin.noChannelsToPick')}</p> : myChannels.map((e) => (
          <label key={e.conversation.id} className="check-row">
            <input type="checkbox" checked={channels.includes(e.conversation.id)} onChange={(ev) => setChannels((x) => ev.target.checked ? [...x, e.conversation.id] : x.filter((id) => id !== e.conversation.id))} />
            <span>{e.conversation.type === 'private_channel' ? '🔒 ' : '# '}{e.conversation.name}</span>
          </label>
        ))}
      </fieldset>
    </Dialog>
  );
}

function Invites() {
  const tt = useT();
  const { api } = useApp();
  const run = useRun();
  const [state, setState] = useState('active');
  const list = useCursorList((c) => api.admin.invites({ state, cursor: c, limit: 20 }), [state]);
  return (
    <section className="sec">
      <div className="page-head"><h2>{tt('admin.invites')}</h2><div className="grow" />
        <select aria-label={tt('admin.status')} value={state} onChange={(e) => setState(e.target.value)}>
          {['active', 'used', 'revoked', 'expired'].map((s) => <option key={s} value={s}>{tt(`admin.inv_${s}`)}</option>)}
        </select></div>
      <ListState loading={list.loading} error={list.error} reload={list.retry} count={list.items.length} empty={null} rows={3}>
        {list.items.length === 0 ? (list.loading ? null : <p className="sub">{tt('admin.noInvites')}</p>) : (
          <div className="tbl-wrap"><table className="tbl">
            <thead><tr><th>{tt('admin.inviteTo')}</th><th>{tt('admin.role')}</th><th>{tt('admin.uses')}</th><th>{tt('admin.expires')}</th><th /></tr></thead>
            <tbody>{list.items.map((i: AdminInvite) => (
              <tr key={i.id}><td>{i.email ?? tt('admin.anyoneWithLink')}</td><td>{tt(`common.${i.role}`)}</td><td>{i.use_count}{i.max_uses ? ` / ${i.max_uses}` : ''}</td><td>{dateTime(i.expires_at)}</td>
                <td>{!i.revoked_at && <Button onClick={() => void run(async () => { await api.admin.revokeInvite(i.id); list.reload(); }, tt('admin.inviteRevoked'))}>{tt('admin.revoke')}</Button>}</td></tr>
            ))}</tbody></table></div>
        )}
      </ListState>
      <LoadMore more={list.more} loading={list.loading} onClick={list.loadMore} />
    </section>
  );
}
