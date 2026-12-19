import { useState } from 'react';
import { Icon } from '../../components/Icon';
import { Button, ConfirmDialog, EmptyState } from '../../components/ui';
import { useT } from '../../i18n';
import { useApp } from '../../lib/app';
import { dateTime } from '../../lib/time';
import { ListState, LoadMore, PageHead, useCursorList, useRun } from './kit';

export function Channels() {
  const tt = useT();
  const { api } = useApp();
  const run = useRun();
  const [q, setQ] = useState('');
  const [type, setType] = useState<'' | 'public_channel' | 'private_channel'>('');
  const [archived, setArchived] = useState(false);
  const [confirm, setConfirm] = useState<null | { id: string; name: string }>(null);
  const list = useCursorList((c) => api.admin.conversations({ q: q || undefined, type: type || undefined, archived, cursor: c, limit: 50 }), [q, type, archived]);
  const patch = (id: string, p: Record<string, unknown>) => list.setItems((x) => x.map((m) => (m.id === id ? { ...m, ...p } : m)));
  return (
    <>
      <PageHead title={tt('admin.channels')} />
      <p className="note">{tt('admin.privacyNote')}</p>
      <div className="filters">
        <input type="search" aria-label={tt('admin.searchChannels')} placeholder={tt('admin.searchChannels')} value={q} onChange={(e) => setQ(e.target.value)} />
        <select aria-label={tt('admin.type')} value={type} onChange={(e) => setType(e.target.value as typeof type)}>
          <option value="">{tt('admin.allTypes')}</option><option value="public_channel">{tt('admin.public')}</option><option value="private_channel">{tt('admin.private')}</option>
        </select>
        <label className="check"><input type="checkbox" checked={archived} onChange={(e) => setArchived(e.target.checked)} />{tt('admin.showArchived')}</label>
      </div>
      <ListState loading={list.loading} error={list.error} reload={list.retry} count={list.items.length} empty={null}>
        {list.items.length === 0 ? (list.loading ? null : <EmptyState title={tt('admin.noChannels')} />) : (
          <div className="tbl-wrap"><table className="tbl">
            <thead><tr><th>{tt('admin.channel')}</th><th>{tt('admin.type')}</th><th>{tt('admin.members')}</th><th>{tt('admin.created')}</th><th>{tt('admin.actions')}</th></tr></thead>
            <tbody>{list.items.map((c) => {
              const priv = c.type === 'private_channel';
              const isArchived = !!c.archived_at;
              return (
                <tr key={c.id}>
                  <td><span className="who">{priv ? <Icon name="lock-2" size={14} /> : <Icon name="hashtag" size={14} />}{c.name}</span> {isArchived && <span className="badge">{tt('admin.archived')}</span>} {c.is_default && <span className="badge ok">{tt('admin.default')}</span>}</td>
                  <td>{tt(priv ? 'admin.private' : 'admin.public')}</td>
                  <td>{c.member_count ?? '—'}</td>
                  <td>{c.created_at ? dateTime(c.created_at) : '—'}</td>
                  <td><div className="btn-row">
                    <Button onClick={() => void run(async () => { await (isArchived ? api.admin.unarchive(c.id) : api.admin.archive(c.id)); patch(c.id, { archived_at: isArchived ? null : new Date().toISOString() }); })}>{tt(isArchived ? 'admin.unarchive' : 'admin.archive')}</Button>
                    {!priv && <Button onClick={() => setConfirm({ id: c.id, name: c.name ?? '' })}>{tt('admin.makePrivate')}</Button>}
                    {!priv && <Button onClick={() => void run(async () => { await api.admin.setDefault(c.id, !c.is_default); patch(c.id, { is_default: !c.is_default }); })}>{tt(c.is_default ? 'admin.unsetDefault' : 'admin.setDefault')}</Button>}
                  </div></td>
                </tr>
              );
            })}</tbody></table></div>
        )}
      </ListState>
      <LoadMore more={list.more} loading={list.loading} onClick={list.loadMore} />
      {confirm && <ConfirmDialog title={tt('admin.makePrivateTitle', { name: confirm.name })} body={tt('admin.makePrivateBody')} confirmLabel={tt('admin.makePrivate')} danger onClose={() => setConfirm(null)}
        onConfirm={async () => { if (await run(async () => { await api.admin.makePrivate(confirm.id); patch(confirm.id, { type: 'private_channel' }); })) setConfirm(null); }} />}
    </>
  );
}
