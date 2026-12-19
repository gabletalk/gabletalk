import type { Conversation, User } from '@app/client-sdk';
import { useUserVersion } from '../../lib/users';
import { Icon } from '../../components/Icon';
import { useEffect, useMemo, useRef, useState } from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import { Avatar, Button, Dialog, Field, Switch } from '../../components/ui';
import { errorText, useT } from '../../i18n';
import { useApp, useStore } from '../../lib/app';
import { dmTitle } from '../../lib/conversations';
import { SHORTCUTS } from '../../lib/shortcuts';
import { useToast } from '../../components/Toast';

/** Debounced member search used by pickers. */
export function useUserSearch(q: string) {
  const { api } = useApp();
  const [res, setRes] = useState<User[]>([]);
  useEffect(() => {
    const h = setTimeout(() => { api.users.list({ q, limit: 20 }).then((r) => setRes(r.items), () => {}); }, 200);
    return () => clearTimeout(h);
  }, [q, api]);
  return res;
}

export function UserPicker({ selected, onChange, exclude = [], max }: { selected: User[]; onChange: (u: User[]) => void; exclude?: string[]; max?: number }) {
  const tt = useT();
  const { me } = useApp();
  const [q, setQ] = useState('');
  const results = useUserSearch(q).filter((u) => u.id !== me.id && !exclude.includes(u.id) && !selected.some((s) => s.id === u.id));
  return (
    <div>
      <div className="upload-list" style={{ paddingInline: 0 }}>
        {selected.map((u) => <span key={u.id} className="chip">{u.display_name}<button className="icon-btn" aria-label={tt('common.remove')} onClick={() => onChange(selected.filter((s) => s.id !== u.id))}>×</button></span>)}
      </div>
      <input type="search" placeholder={tt('picker.search')} aria-label={tt('picker.search')} value={q} onChange={(e) => setQ(e.target.value)} style={{ marginBlock: 8 }} disabled={max !== undefined && selected.length >= max} />
      <div style={{ maxBlockSize: 220, overflow: 'auto' }}>
        {results.map((u) => (
          <button key={u.id} className="list-row" onClick={() => { onChange([...selected, u]); setQ(''); }}>
            <Avatar id={u.id} name={u.display_name} size={28} /><span className="grow">{u.display_name}{u.title && <span className="sub"> {u.title}</span>}</span>
          </button>
        ))}
        {!results.length && q.trim() && <div className="sub" style={{ padding: 8 }}>{tt('picker.none')}</div>}
      </div>
    </div>
  );
}

export function NewConversationDialog({ kind, initialUsers = [], onClose }: { kind: 'channel' | 'dm'; initialUsers?: User[]; onClose: () => void }) {
  const tt = useT();
  const nav = useNavigate();
  const { api, client, workspace, me, isGuest, canCreateChannels } = useApp();
  const toast = useToast();
  const [mode, setMode] = useState(kind);
  const [name, setName] = useState('');
  const [topic, setTopic] = useState('');
  const [priv, setPriv] = useState(false);
  const [picked, setPicked] = useState<User[]>(initialUsers);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [nameError, setNameError] = useState<string | null>(null);
  // a guest only starts one-to-one DMs (M14-01)
  const max = isGuest ? 2 : workspace.policies.group_dm_max_members;
  const canChannel = canCreateChannels;
  // a DM started from the DM page opens beside the list
  const inDms = useLocation().pathname.startsWith('/dms');
  const dmPath = (cid: string) => (inDms ? `/dms/${cid}` : `/c/${cid}`);

  async function create() {
    setBusy(true); setError(null); setNameError(null);
    try {
      let r: { conversation: Conversation; membership: unknown };
      if (mode === 'channel') {
        r = await api.conversations.create({ type: priv ? 'private_channel' : 'public_channel', name: name.trim().toLowerCase(), topic: topic.trim() || undefined, user_ids: picked.map((u) => u.id) });
      } else if (picked.length === 1) r = await api.conversations.create({ type: 'dm', user_id: picked[0].id });
      else r = await api.conversations.create({ type: 'group_dm', user_ids: picked.map((u) => u.id) });
      await client.ensureConversation(r.conversation.id);
      client.store.setConv({ conversation: r.conversation, membership: r.membership as never, last_message: null });
      onClose();
      nav(mode === 'channel' ? `/c/${r.conversation.id}` : dmPath(r.conversation.id));
    } catch (e) {
      // problems with the name are shown under the name field, not as a generic error
      const err = e as { code?: string; details?: { field?: unknown } | null };
      if (mode === 'channel' && err.code === 'CHANNEL_NAME_TAKEN') setNameError(tt('err.CHANNEL_NAME_TAKEN'));
      else if (mode === 'channel' && err.code === 'VALIDATION_FAILED' && err.details?.field === 'name') setNameError(tt('new.nameInvalid'));
      else { setError(errorText(tt, e)); toast.push(errorText(tt, e), { kind: 'error' }); }
      setBusy(false);
    }
  }
  const ready = mode === 'channel' ? name.trim().length > 0 : picked.length > 0;
  return (
    <Dialog title={mode === 'channel' ? tt('new.channelTitle') : tt('new.dmTitle')} onClose={onClose} footer={<><Button onClick={onClose}>{tt('common.cancel')}</Button><Button variant="primary" busy={busy} disabled={!ready} onClick={create}>{mode === 'channel' ? tt('new.createChannel') : tt('new.start')}</Button></>}>
      {canChannel && <div className="seg" role="group" style={{ marginBlockEnd: 14 }}>
        <button aria-pressed={mode === 'dm'} onClick={() => setMode('dm')}>{tt('new.tabDm')}</button>
        <button aria-pressed={mode === 'channel'} onClick={() => setMode('channel')}>{tt('new.tabChannel')}</button>
      </div>}
      {error && <div className="auth-error" role="alert">{error}</div>}
      {mode === 'channel' ? (
        <>
          <Field label={tt('new.name')} hint={tt('new.nameHint')} error={nameError}>{(id) => <input id={id} data-autofocus value={name} onChange={(e) => { setName(e.target.value); setNameError(null); }} maxLength={80} placeholder={tt('new.namePh')} aria-invalid={!!nameError} />}</Field>
          <Field label={tt('new.topic')}>{(id) => <input id={id} value={topic} onChange={(e) => setTopic(e.target.value)} maxLength={250} />}</Field>
          <div className="switch-row"><div><b>{tt('new.private')}</b><div className="hint sub">{tt('new.privateHint')}</div></div><Switch checked={priv} onChange={setPriv} label={tt('new.private')} /></div>
          <Field label={tt('new.addPeople')}>{() => <UserPicker selected={picked} onChange={setPicked} />}</Field>
        </>
      ) : (
        <>
          {/* max counts me too; the picker takes the others */}
          <p className="sub" style={{ marginBlockStart: 0 }}>{isGuest ? tt('new.dmHintGuest') : tt('new.dmHint', { max: max - 1 })}</p>
          <UserPicker selected={picked} onChange={setPicked} max={max - 1} />
          {picked.length === 0 && me && <button className="link-btn" onClick={() => { void api.conversations.create({ type: 'dm', user_id: me.id }).then(async (r) => { await client.ensureConversation(r.conversation.id); client.store.setConv({ conversation: r.conversation, membership: r.membership as never, last_message: null }); onClose(); nav(dmPath(r.conversation.id)); }); }}>{tt('new.self')}</button>}
        </>
      )}
    </Dialog>
  );
}

export function QuickSwitcher({ onClose }: { onClose: () => void }) {
  const tt = useT();
  const nav = useNavigate();
  const { api, client, me, users } = useApp();
  useUserVersion(users); // re-render when names arrive
  const convs = useStore(client, (s) => s.conversations);
  const [q, setQ] = useState('');
  const [sel, setSel] = useState(0);
  const [remote, setRemote] = useState<{ conversations: Array<{ conversation: Conversation }>; users: User[] }>({ conversations: [], users: [] });
  const inputRef = useRef<HTMLInputElement>(null);
  const recents: string[] = useMemo(() => { try { return JSON.parse(localStorage.getItem('recents') ?? '[]'); } catch { return []; } }, []);

  useEffect(() => {
    if (!q.trim()) return setRemote({ conversations: [], users: [] });
    const h = setTimeout(() => { api.search.quick(q.trim()).then(setRemote, () => {}); }, 200);
    return () => clearTimeout(h);
  }, [q, api]);

  type Item = { key: string; label: string; sub?: string; go: () => void; avatar?: { id: string; name: string } };
  const items: Item[] = useMemo(() => {
    const out: Item[] = [];
    const seen = new Set<string>();
    const needle = q.trim().toLowerCase();
    const mine = Object.values(convs).filter((e) => e.membership);
    const ordered = [...mine].sort((a, b) => (recents.indexOf(a.conversation.id) + 1 || 999) - (recents.indexOf(b.conversation.id) + 1 || 999));
    for (const e of ordered) {
      const name = dmTitle(e, me.id, (id) => users.get(id), tt);
      if (needle && !name.toLowerCase().includes(needle)) continue;
      seen.add(e.conversation.id);
      out.push({ key: e.conversation.id, label: name, sub: e.conversation.type === 'private_channel' ? tt('qs.private') : undefined, go: () => nav(`/c/${e.conversation.id}`), avatar: e.conversation.type.endsWith('dm') ? { id: e.conversation.id, name } : undefined });
    }
    for (const { conversation: c } of remote.conversations) {
      if (seen.has(c.id)) continue;
      seen.add(c.id);
      out.push({ key: c.id, label: c.name ?? '', sub: c.type === 'private_channel' ? tt('qs.private') : tt('qs.channel'), go: () => nav(`/c/${c.id}`) });
    }
    for (const u of remote.users) if (u.id !== me.id) out.push({ key: `u-${u.id}`, label: u.display_name, sub: tt('qs.person'), avatar: { id: u.id, name: u.display_name }, go: () => { void api.conversations.create({ type: 'dm', user_id: u.id }).then((r) => nav(`/c/${r.conversation.id}`)); } });
    return out.slice(0, 30);
  }, [q, convs, remote, recents, me.id, users, nav, tt, api]);

  const choose = (i: Item | undefined) => { if (!i) return; onClose(); i.go(); };
  return (
    <div className="overlay" onMouseDown={(e) => { if (e.target === e.currentTarget) onClose(); }} style={{ alignItems: 'start' }}>
      <div className="qs" role="dialog" aria-modal="true" aria-label={tt('qs.title')}>
        <input ref={inputRef} autoFocus role="combobox" aria-expanded aria-controls="qs-list" aria-label={tt('qs.title')} placeholder={tt('qs.placeholder')} value={q}
          onChange={(e) => { setQ(e.target.value); setSel(0); }}
          onKeyDown={(e) => {
            if (e.key === 'Escape') onClose();
            if (e.key === 'ArrowDown') { e.preventDefault(); setSel((s) => Math.min(items.length - 1, s + 1)); }
            if (e.key === 'ArrowUp') { e.preventDefault(); setSel((s) => Math.max(0, s - 1)); }
            if (e.key === 'Enter') choose(items[sel]);
          }} />
        <div className="qs-list" id="qs-list" role="listbox">
          {items.map((i, n) => (
            <button key={i.key} role="option" aria-selected={n === sel} className={`qs-item ${n === sel ? 'on' : ''}`} onMouseEnter={() => setSel(n)} onClick={() => choose(i)}>
              {i.avatar ? <Avatar id={i.avatar.id} name={i.avatar.name} size={22} /> : <Icon name="search" size={14} />}
              <span style={{ flex: 1 }}>{i.label}</span>{i.sub && <span className="sub">{i.sub}</span>}
            </button>
          ))}
          {!items.length && <div className="empty" style={{ padding: 24 }}>{tt('qs.none')}</div>}
        </div>
      </div>
    </div>
  );
}

/** The shortcut table, shared by the Ctrl/Cmd+/ dialog and the settings page. */
export function ShortcutTable() {
  const tt = useT();
  const { prefs } = useApp();
  const o = { sendOnEnter: prefs.ui?.send_on_enter !== false };
  return <table className="tbl"><tbody>{SHORTCUTS.map((s) => <tr key={s.id}><td>{tt(s.label)}</td><td style={{ textAlign: 'end' }}><span className="kbd">{s.keys(o)}</span></td></tr>)}</tbody></table>;
}

export function ShortcutsDialog({ onClose }: { onClose: () => void }) {
  const tt = useT();
  return (
    <Dialog title={tt('shortcuts.title')} onClose={onClose}>
      <ShortcutTable />
    </Dialog>
  );
}
