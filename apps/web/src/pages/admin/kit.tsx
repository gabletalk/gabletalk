import { type ReactNode, useCallback, useEffect, useRef, useState } from 'react';
import { Icon } from '../../components/Icon';
import { useToast } from '../../components/Toast';
import { Button, Dialog, ErrorBox, Skeleton } from '../../components/ui';
import { errorText, useT } from '../../i18n';

/** SERVICE_TEST_FAILED carries the provider's reason; show it under the translated summary. */
export function testError(tt: ReturnType<typeof useT>, e: unknown): string {
  const err = e as { code?: string; message?: string };
  if (err?.code === 'SERVICE_TEST_FAILED' && err.message) return `${tt('err.SERVICE_TEST_FAILED')} ${err.message}`;
  return errorText(tt, e);
}

/** Cursor-paged list with "load more". */
export function useCursorList<T>(fetchPage: (cursor: string | null) => Promise<{ items: T[]; next_cursor: string | null; has_more: boolean }>, deps: unknown[]) {
  const [items, setItems] = useState<T[]>([]);
  const [cursor, setCursor] = useState<string | null>(null);
  const [more, setMore] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<unknown>(null);
  const fetchRef = useRef(fetchPage);
  fetchRef.current = fetchPage;
  const gen = useRef(0);
  const last = useRef<string | null>(null);
  const load = useCallback(async (from: string | null) => {
    const g = ++gen.current;
    last.current = from;
    setLoading(true); setError(null);
    try {
      const p = await fetchRef.current(from);
      if (g !== gen.current) return;
      setItems((x) => (from ? [...x, ...p.items] : p.items));
      setCursor(p.next_cursor); setMore(p.has_more);
    } catch (e) { if (g === gen.current) setError(e); } finally { if (g === gen.current) setLoading(false); }
  }, []);
  useEffect(() => { void load(null); }, [load, ...deps]); // eslint-disable-line react-hooks/exhaustive-deps
  // retry repeats the request that failed: the first page, or the page "load more" asked for
  return { items, loading, error, more, loadMore: () => load(cursor), reload: () => load(null), retry: () => load(last.current), setItems };
}

/** Loading, error and empty states of an admin table (DESIGN_SYSTEM §8). An error with rows already
 *  shown is a bar above them, so a failed "load more" or refresh keeps what is on screen. */
export function ListState({ loading, error, empty, reload, count = 0, children, rows = 6 }: { loading: boolean; error: unknown; empty: ReactNode; reload: () => void; count?: number; children: ReactNode; rows?: number }) {
  const tt = useT();
  if (error && count > 0) return <><ErrorBox text={errorText(tt, error)} onRetry={reload} />{children}</>;
  if (error) return <ErrorBox text={errorText(tt, error)} onRetry={reload} />;
  if (loading && !children) return <Skeleton rows={rows} h={22} />;
  return <>{children ?? empty}</>;
}

export function LoadMore({ more, loading, onClick }: { more: boolean; loading: boolean; onClick: () => void }) {
  const tt = useT();
  if (!more) return null;
  return <div className="pager"><Button busy={loading} onClick={onClick}>{tt('common.loadMore')}</Button></div>;
}

/** Runs an action, toasting the result. */
export function useRun() {
  const tt = useT();
  const toast = useToast();
  return useCallback(async (fn: () => Promise<unknown>, ok?: string): Promise<boolean> => {
    try { await fn(); toast.push(ok ?? tt('common.saved')); return true; } catch (e) { toast.push(errorText(tt, e), { kind: 'error' }); return false; }
  }, [toast, tt]);
}

/** Shows a secret URL exactly once (API: url is returned only on create/rotate). */
export function SecretDialog({ title, hint, url, onClose }: { title: string; hint: string; url: string; onClose: () => void }) {
  const tt = useT();
  const [copied, setCopied] = useState(false);
  return (
    <Dialog title={title} onClose={onClose} footer={<Button variant="primary" onClick={onClose}>{tt('common.done')}</Button>}>
      <p className="note warn">{hint}</p>
      <div className="secret">
        <code data-autofocus tabIndex={0}>{url}</code>
        <Button onClick={() => { void navigator.clipboard?.writeText(url).then(() => setCopied(true)); }}>
          {copied ? <Icon name="check" size={14} /> : <Icon name="file-copy" size={14} />}{copied ? tt('common.copied') : tt('common.copy')}
        </Button>
      </div>
    </Dialog>
  );
}

export function PageHead({ title, sub, actions }: { title: string; sub?: ReactNode; actions?: ReactNode }) {
  return <div className="page-head"><div className="ttl"><h1>{title}</h1>{sub && <p>{sub}</p>}</div>{actions}</div>;
}
