import type { FileRef, Message } from '@app/client-sdk';
import { useCallback, useEffect, useRef, useState } from 'react';
import { Icon } from '../../components/Icon';
import { PanelResizer } from '../../components/PanelResizer';
import { Button, EmptyState, ErrorBox, Skeleton } from '../../components/ui';
import { errorText, useT } from '../../i18n';
import { useApp } from '../../lib/app';
import { bytes } from '../../lib/time';
import { api } from '../../lib/api';
import { downloadFile } from './files';

type Item = FileRef & { message_id: string };

/** Files shared in a conversation (GET /conversations/{id}/files), newest first. */
export function FilesPanel({ conversationId, onClose, onJump }: { conversationId: string; onClose: () => void; onJump: (m: Message) => void }) {
  const tt = useT();
  const { api } = useApp();
  const [kind, setKind] = useState<'all' | 'image'>('all');
  const [items, setItems] = useState<Item[] | null>(null);
  const [cursor, setCursor] = useState<string | null>(null);
  const [more, setMore] = useState(false);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<unknown>(null);
  const gen = useRef(0);
  const load = useCallback(async (from: string | null) => {
    const g = ++gen.current;
    setBusy(true); setErr(null);
    try {
      const r = await api.conversations.files(conversationId, { cursor: from, limit: 30, mime_prefix: kind === 'image' ? 'image/' : undefined });
      if (g !== gen.current) return;
      setItems((x) => (from && x ? [...x, ...r.items] : r.items));
      setCursor(r.next_cursor); setMore(r.has_more);
    } catch (e) { if (g === gen.current) setErr(e); } finally { if (g === gen.current) setBusy(false); }
  }, [api, conversationId, kind]);
  useEffect(() => { setItems(null); void load(null); }, [load]);
  const jump = async (f: Item) => {
    const r = await api.messages.get(f.message_id);
    onJump('message' in r ? r.message : r);
  };
  return (
    <aside className="panel" aria-label={tt('files.title')}>
      <PanelResizer />
      <div className="chead"><h2>{tt('files.title')}</h2><button className="icon-btn" aria-label={tt('common.close')} onClick={onClose}><Icon name="close" size={16} /></button></div>
      <div className="files-filter">
        <div className="seg" role="group" aria-label={tt('files.filter')}>
          <button aria-pressed={kind === 'all'} onClick={() => setKind('all')}>{tt('common.all')}</button>
          <button aria-pressed={kind === 'image'} onClick={() => setKind('image')}>{tt('files.images')}</button>
        </div>
      </div>
      <div className="page">
        {err && !items ? <ErrorBox text={errorText(tt, err)} onRetry={() => void load(null)} />
          : !items ? <Skeleton rows={5} h={36} />
            : items.length === 0 ? <EmptyState icon={<Icon name="attachment-2" size={28} />} title={tt('files.empty')} text={tt('files.emptyHint')} />
              : (
                <ul className="file-list">
                  {items.map((f) => <FileRow key={f.id} f={f} onJump={() => void jump(f)} />)}
                </ul>
              )}
        {err && items ? <ErrorBox text={errorText(tt, err)} onRetry={() => void load(cursor)} /> : null}
        {more && <div className="pager"><Button busy={busy} onClick={() => void load(cursor)}>{tt('common.loadMore')}</Button></div>}
      </div>
    </aside>
  );
}

function FileRow({ f, onJump }: { f: Item; onJump: () => void }) {
  const tt = useT();
  const image = f.mime.startsWith('image/');
  const ext = (f.name.split('.').pop() ?? '').slice(0, 4).toUpperCase();
  const download = () => downloadFile(f);
  return (
    <li className="file-row">
      <span className="ficon">{image && f.has_thumb ? <img src={api.files.thumbUrl(f.id)} alt="" loading="lazy" /> : ext || <Icon name="file-text" size={16} />}</span>
      <span className="fmeta"><b title={f.name}>{f.name}</b><small>{bytes(f.size_bytes)}</small></span>
      <button className="icon-btn" aria-label={tt('files.jump', { name: f.name })} title={tt('files.jumpShort')} onClick={onJump}><Icon name="chat-3" size={16} /></button>
      <button className="icon-btn" aria-label={tt('file.download')} title={tt('file.download')} onClick={() => void download()}><Icon name="download-2" size={16} /></button>
    </li>
  );
}
