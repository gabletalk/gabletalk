import type { FileInfo, FileRef } from '@app/client-sdk';
import { Icon } from '../../components/Icon';
import { type CSSProperties, useCallback, useEffect, useRef, useState } from 'react';
import { Dialog } from '../../components/ui';
import { useT } from '../../i18n';
import { api } from '../../lib/api';
import { bytes } from '../../lib/time';

const cache = new Map<string, { info: Promise<FileInfo>; at: number }>();
/** Signed URLs are short-lived: refetch when older than 4 minutes or on demand. */
export function fileInfo(id: string, fresh = false): Promise<FileInfo> {
  const hit = cache.get(id);
  if (hit && !fresh && Date.now() - hit.at < 240_000) return hit.info;
  const info = api.files.info(id);
  cache.set(id, { info, at: Date.now() });
  info.catch(() => cache.delete(id));
  return info;
}

export function useFileInfo(id: string) {
  const [info, setInfo] = useState<FileInfo | null>(null);
  const [failed, setFailed] = useState(false);
  const load = useCallback((fresh: boolean) => { if (!id) return; setFailed(false); fileInfo(id, fresh).then(setInfo, () => setFailed(true)); }, [id]);
  useEffect(() => { load(false); }, [load]);
  return { info, failed, refresh: () => load(true) };
}

/** Reserve the final size before the image loads (max 360×240, like .attach-img), so a new
 *  message does not grow after the list has scrolled to the bottom. */
export function imageBox(f: Pick<FileRef, 'width' | 'height'>): CSSProperties {
  if (!f.width || !f.height) return { minBlockSize: 80, minInlineSize: 120 };
  const scale = Math.min(1, 360 / f.width, 240 / f.height);
  // content-box: the border is added outside the reserved size; tiny images still get a clickable box.
  return { boxSizing: 'content-box', inlineSize: Math.max(48, Math.round(f.width * scale)), aspectRatio: `${f.width} / ${f.height}`, maxInlineSize: 'calc(100% - 2px)' };
}

/** Waits before the automatic retries of an image that failed to load (a file that was just
 *  uploaded can fail for a moment); after the last one the box offers a manual retry. */
export const IMAGE_RETRY_MS = [1000, 3000, 8000];

/** Downloads with the file's own name: the signed URL carries the attachment disposition. */
export async function downloadFile(f: Pick<FileRef, 'id' | 'name'>) {
  const info = await fileInfo(f.id, true);
  const a = document.createElement('a');
  a.href = info.download_url; a.download = f.name; a.rel = 'noopener'; a.click();
}

/** The picture of an image file at a stable URL the browser caches: the thumbnail when
 *  there is one, else the image itself. */
export function imageSrc(f: Pick<FileRef, 'id' | 'has_thumb'>) {
  return f.has_thumb ? api.files.thumbUrl(f.id) : api.files.inlineUrl(f.id);
}

function ImageAttachment({ f }: { f: FileRef }) {
  const tt = useT();
  const [open, setOpen] = useState(false);
  // loading: placeholder until the image has loaded; error: retries used up, click to try again.
  const [state, setState] = useState<'loading' | 'loaded' | 'error'>('loading');
  const [tries, setTries] = useState(0); // remounts the <img>, so the same URL is fetched again
  const retries = useRef(0);
  const timer = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  const src = imageSrc(f);
  const reload = () => setTries((n) => n + 1);
  const onError = () => {
    const wait = IMAGE_RETRY_MS[retries.current];
    if (wait === undefined) { setState('error'); return; }
    retries.current += 1;
    timer.current = window.setTimeout(reload, wait);
  };
  const retry = () => { retries.current = 0; setState('loading'); reload(); };
  const broken = state === 'error';
  return (
    <>
      <button className="attach-img" data-state={state} onClick={() => (broken ? retry() : setOpen(true))}
        aria-label={broken ? tt('file.image_unavailable') : tt('file.open', { name: f.name })} style={imageBox(f)}>
        {src && !broken && <img key={tries} src={src} alt={f.name} loading="lazy" onLoad={() => setState('loaded')} onError={onError} />}
        {broken && <span className="attach-img-failed"><Icon name="image" size={20} /><span>{tt('file.image_unavailable')}</span></span>}
      </button>
      {open && (
        <Dialog title={f.name} wide onClose={() => setOpen(false)} footer={<button className="btn" onClick={() => void downloadFile(f)}><Icon name="download-2" size={14} />{tt('file.download')}</button>}>
          <img src={api.files.inlineUrl(f.id)} alt={f.name} style={{ maxInlineSize: '100%', display: 'block', margin: '0 auto' }} />
        </Dialog>
      )}
    </>
  );
}

function MediaAttachment({ f }: { f: FileRef }) {
  const { info } = useFileInfo(f.id);
  if (!info) return null;
  return f.mime.startsWith('video/') ? <video controls preload="metadata" src={info.download_url} style={{ maxInlineSize: 360, marginBlockStart: 6, borderRadius: 'var(--r-lg)' }} /> : <audio controls preload="metadata" src={info.download_url} style={{ marginBlockStart: 6 }} />;
}

function FileCard({ f }: { f: FileRef }) {
  const ext = (f.name.split('.').pop() ?? '').slice(0, 4).toUpperCase();
  return (
    <a className="attach-file" href="#" onClick={(e) => {
      e.preventDefault();
      void downloadFile(f);
    }}>
      <span className="ficon">{ext || <Icon name="file-text" size={16} />}</span>
      <span style={{ minInlineSize: 0 }}><b>{f.name}</b><small>{bytes(f.size_bytes)}</small></span>
    </a>
  );
}

export function Attachments({ files }: { files: FileRef[] }) {
  return (
    <>
      {files.map((f) => f.mime.startsWith('image/') ? <ImageAttachment key={f.id} f={f} />
        : f.mime.startsWith('video/') || f.mime.startsWith('audio/') ? <MediaAttachment key={f.id} f={f} />
        : <FileCard key={f.id} f={f} />)}
    </>
  );
}
