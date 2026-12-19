import type { ConvEntry, NotifyLevel, User } from '@app/client-sdk';
import { useUserVersion } from '../../lib/users';
import { useEffect, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useToast } from '../../components/Toast';
import { Avatar, Button, ConfirmDialog, Dialog, ErrorBox, Field, Menu, Skeleton, Switch, useAsync } from '../../components/ui';
import { errorText, useT } from '../../i18n';
import { useApp, useStore, useUser } from '../../lib/app';
import { isChannel } from '../../lib/conversations';
import { NewConversationDialog, UserPicker } from './Dialogs';
import { GuestTag } from '../../components/GuestTag';
import { dateTime } from '../../lib/time';

type Tab = 'about' | 'members' | 'notifications' | 'manage';

function MemberRow({ userId, role, canManage, isSelf, onRemove, onRole }: { userId: string; role: string; canManage: boolean; isSelf: boolean; onRemove: () => void; onRole: () => void }) {
  const tt = useT();
  const u = useUser(userId);
  return (
    <div className="list-row">
      <Avatar id={userId} name={u?.display_name ?? '?'} size={30} />
      <div className="grow"><div>{u?.display_name ?? tt('user.unknown')} <GuestTag role={u?.role} kind={u?.kind} /> {isSelf && <span className="sub">({tt('common.you')})</span>}</div>{u?.title && <div className="sub">{u.title}</div>}</div>
      {role === 'manager' && <span className="badge">{tt('common.manager')}</span>}
      {canManage && !isSelf && (
        <Menu label={tt('common.more')} trigger="⋯" items={[
          { label: role === 'manager' ? tt('chan.demote') : tt('chan.promote'), hidden: u?.role === 'guest' && role !== 'manager', onSelect: onRole },
          { label: tt('chan.removeMember'), danger: true, onSelect: onRemove },
        ]} />
      )}
    </div>
  );
}

/** How long this conversation keeps messages (PRD 4, M15-01). Every member is told; nothing is shown while messages are kept forever. */
export function RetentionNote({ conversationId }: { conversationId: string }) {
  const tt = useT();
  const { api } = useApp();
  const r = useAsync(() => api.conversations.get(conversationId), [api, conversationId]);
  const ret = r.data?.retention;
  if (!ret) return null;
  const lines: string[] = [];
  if (ret.keep_days !== null) lines.push(tt('retention.noteDays', { count: ret.keep_days }));
  if (ret.upcoming) lines.push(tt('retention.noteUpcoming', { count: ret.upcoming.keep_days, date: dateTime(ret.upcoming.effective_at) }));
  if (!lines.length) return null;
  return <p className="note" role="note">{lines.join(' ')}</p>;
}

export function ChannelSettings({ entry, initialTab = 'about', onClose }: { entry: ConvEntry; initialTab?: Tab; onClose: () => void }) {
  const tt = useT();
  const nav = useNavigate();
  const toast = useToast();
  const { api, client, me, users, workspace, isGuest } = useApp();
  useUserVersion(users); // re-render when names arrive
  const c = entry.conversation;
  const m = entry.membership;
  const channel = isChannel(entry);
  const group = c.type === 'group_dm';
  const isManager = m?.role === 'manager';
  const [tab, setTab] = useState<Tab>(initialTab);
  const [name, setName] = useState(c.name ?? '');
  const [nameError, setNameError] = useState<string | null>(null);
  const [topic, setTopic] = useState(c.topic ?? '');
  const [desc, setDesc] = useState(c.description ?? '');
  const [busy, setBusy] = useState(false);
  const [adding, setAdding] = useState<User[]>([]);
  const [confirm, setConfirm] = useState<null | 'leave' | 'archive' | 'convert'>(null);
  const [newGroup, setNewGroup] = useState(false);
  const [convertName, setConvertName] = useState('');
  const members = useAsync(() => api.conversations.members(c.id, { limit: 100 }), [c.id, c.member_count]);
  const canEditName = channel && isManager;
  const inviteScope = (workspace.policies as unknown as { channel_invite_scope?: string }).channel_invite_scope;
  // guests only talk: no topic, no members (M14-01)
  const canInvite = !isGuest && channel && !!m && !c.archived_at && (c.type === 'private_channel' ? (inviteScope === 'managers' ? isManager : true) : isManager);
  const fail = (e: unknown) => toast.push(errorText(tt, e), { kind: 'error' });
  useEffect(() => { users.ensure((members.data?.items ?? []).map((x) => x.user_id)); }, [members.data, users]);

  const save = async () => {
    setBusy(true);
    try {
      const upd = await api.conversations.update(c.id, { ...(canEditName ? { name, description: desc } : {}), topic });
      client.store.patchConv(c.id, (e) => ({ ...e, conversation: { ...e.conversation, ...upd } }));
      toast.push(tt('common.saved'));
    } catch (e) {
      const err = e as { code?: string; details?: { field?: unknown } | null };
      if (err.code === 'CHANNEL_NAME_TAKEN') setNameError(tt('err.CHANNEL_NAME_TAKEN'));
      else if (err.code === 'VALIDATION_FAILED' && err.details?.field === 'name') setNameError(tt('new.nameInvalid'));
      else fail(e);
    } finally { setBusy(false); }
  };
  const setLevel = async (b: Partial<{ notify_level: NotifyLevel; muted: boolean; starred: boolean; hidden: boolean }>) => {
    try {
      const next = await api.conversations.updateMembership(c.id, b);
      client.store.patchConv(c.id, (e) => ({ ...e, membership: { ...(e.membership ?? next), ...next } }));
    } catch (e) { fail(e); }
  };
  const sections = useStore(client, (s) => s.sections);
  const tabs: Array<[Tab, string]> = [['about', tt('chan.about')], ['members', tt('chan.members', { count: c.member_count })], ...(m ? [['notifications', tt('chan.notifications')] as [Tab, string]] : []), ...(m ? [['manage', tt('chan.manage')] as [Tab, string]] : [])];
  const title = channel ? `${c.type === 'private_channel' ? '🔒 ' : '# '}${c.name}` : tt('chan.conversation');

  return (
    <Dialog title={title} wide onClose={onClose}>
      <div className="tabs" role="tablist">{tabs.map(([k, l]) => <button key={k} role="tab" aria-selected={tab === k} className={tab === k ? 'on' : ''} onClick={() => setTab(k)}>{l}</button>)}</div>

      {tab === 'about' && (
        <div>
          {canEditName && <Field label={tt('new.name')} hint={tt('new.nameHint')} error={nameError}>{(id) => <input id={id} value={name} maxLength={80} aria-invalid={!!nameError} onChange={(e) => { setName(e.target.value); setNameError(null); }} />}</Field>}
          <Field label={tt('new.topic')}>{(id) => <input id={id} value={topic} onChange={(e) => setTopic(e.target.value)} maxLength={250} disabled={!m || isGuest} />}</Field>
          {channel && <Field label={tt('chan.description')}>{(id) => <textarea id={id} rows={3} value={desc} onChange={(e) => setDesc(e.target.value)} disabled={!canEditName} />}</Field>}
          {m && !isGuest && <Button variant="primary" busy={busy} onClick={save}>{tt('common.save')}</Button>}
          <RetentionNote conversationId={c.id} />
        </div>
      )}

      {tab === 'members' && (
        <div>
          {group && <div className="note">{tt('chan.groupFixed')} <button className="link-btn" onClick={() => setNewGroup(true)}>{tt('chan.newGroupFromThese')}</button></div>}
          {canInvite && (
            <div className="sec">
              <UserPicker selected={adding} onChange={setAdding} exclude={(members.data?.items ?? []).map((x) => x.user_id)} />
              {adding.length > 0 && <Button variant="primary" style={{ marginBlockStart: 8 }} onClick={async () => { try { await api.conversations.addMembers(c.id, adding.map((u) => u.id)); setAdding([]); members.reload(); } catch (e) { fail(e); } }}>{tt('chan.addPeople', { count: adding.length })}</Button>}
            </div>
          )}
          {members.error ? <ErrorBox text={errorText(tt, members.error)} onRetry={members.reload} /> : members.loading ? <Skeleton rows={4} /> : (members.data?.items ?? []).map((x) => (
            <MemberRow key={x.user_id} userId={x.user_id} role={x.role} isSelf={x.user_id === me.id} canManage={channel && !!isManager}
              onRemove={() => api.conversations.removeMember(c.id, x.user_id).then(members.reload, fail)}
              onRole={() => api.conversations.setMemberRole(c.id, x.user_id, x.role === 'manager' ? 'member' : 'manager').then(members.reload, fail)} />
          ))}
        </div>
      )}

      {tab === 'notifications' && m && (
        <div>
          <Field label={tt('chan.notifyLevel')}>
            {(id) => (
              <select id={id} value={m.notify_level} onChange={(e) => void setLevel({ notify_level: e.target.value as NotifyLevel })}>
                <option value="default">{tt('notify.default')}</option><option value="all">{tt('notify.all')}</option><option value="mentions">{tt('notify.mentions')}</option><option value="none">{tt('notify.none')}</option>
              </select>
            )}
          </Field>
          {sections.length > 0 && <Field label={tt('section.field')}>
            {(id) => (
              <select id={id} value={m.section_id && sections.some((x) => x.id === m.section_id) ? m.section_id : ''} onChange={(e) => { client.moveToSection(c.id, e.target.value || null).catch(fail); }}>
                <option value="">{tt('section.none')}</option>
                {sections.map((x) => <option key={x.id} value={x.id}>{x.name}</option>)}
              </select>
            )}
          </Field>}
          <div className="switch-row"><span>{tt('chan.mute')}</span><Switch checked={m.muted} onChange={(v) => void setLevel({ muted: v })} label={tt('chan.mute')} /></div>
          <div className="switch-row"><span>{tt('chan.star')}</span><Switch checked={m.starred} onChange={(v) => void setLevel({ starred: v })} label={tt('chan.star')} /></div>
          {!channel && <div className="switch-row"><span>{tt('chan.hide')}</span><Switch checked={m.hidden} onChange={(v) => void setLevel({ hidden: v })} label={tt('chan.hide')} /></div>}
        </div>
      )}

      {tab === 'manage' && m && (
        <div>
          {channel && isManager && (
            <div className="sec"><h2>{c.archived_at ? tt('chan.unarchive') : tt('chan.archive')}</h2><p className="sub">{c.archived_at ? tt('chan.unarchiveHint') : tt('chan.archiveHint')}</p>
              <Button onClick={() => c.archived_at ? api.conversations.unarchive(c.id).then((u) => client.store.patchConv(c.id, (e) => ({ ...e, conversation: { ...e.conversation, ...u } })), fail) : setConfirm('archive')}>{c.archived_at ? tt('chan.unarchive') : tt('chan.archive')}</Button></div>
          )}
          {group && (
            <div className="sec"><h2>{tt('chan.convert')}</h2><p className="sub">{tt('chan.convertHint')}</p>
              <Field label={tt('new.name')}>{(id) => <input id={id} value={convertName} onChange={(e) => setConvertName(e.target.value)} />}</Field>
              <Button disabled={!convertName.trim()} onClick={() => setConfirm('convert')}>{tt('chan.convert')}</Button></div>
          )}
          {c.type !== 'dm' && <div className="sec"><h2>{tt('chan.leave')}</h2><p className="sub">{tt('chan.leaveHint')}</p><Button variant="danger" onClick={() => setConfirm('leave')}>{tt('chan.leave')}</Button></div>}
        </div>
      )}

      {confirm === 'leave' && <ConfirmDialog danger title={tt('chan.leaveTitle')} body={tt('chan.leaveBody')} confirmLabel={tt('chan.leave')} onClose={() => setConfirm(null)} onConfirm={async () => { await api.conversations.leave(c.id); client.store.removeConv(c.id); onClose(); nav('/'); }} />}
      {confirm === 'archive' && <ConfirmDialog title={tt('chan.archiveTitle')} body={tt('chan.archiveBody')} confirmLabel={tt('chan.archive')} onClose={() => setConfirm(null)} onConfirm={async () => { const u = await api.conversations.archive(c.id); client.store.patchConv(c.id, (e) => ({ ...e, conversation: { ...e.conversation, ...u } })); }} />}
      {confirm === 'convert' && <ConfirmDialog title={tt('chan.convertTitle')} body={tt('chan.convertBody')} confirmLabel={tt('chan.convert')} onClose={() => setConfirm(null)} onConfirm={async () => { const u = await api.conversations.convert(c.id, convertName.trim().toLowerCase()); client.store.patchConv(c.id, (e) => ({ ...e, conversation: { ...e.conversation, ...u } })); onClose(); }} />}
      {newGroup && <NewConversationDialog kind="dm" initialUsers={(c.participant_ids ?? []).filter((x) => x !== me.id).map((x) => users.get(x)).filter((u): u is User => !!u)} onClose={() => setNewGroup(false)} />}
    </Dialog>
  );
}
