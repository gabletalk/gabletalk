import { type ReactNode, createContext, useCallback, useContext, useMemo, useState } from 'react';
import { useT } from '../i18n';

interface ToastItem { id: number; text: string; kind: 'info' | 'error'; action?: { label: string; run: () => void } }
interface ToastApi { push: (text: string, o?: { kind?: 'info' | 'error'; action?: ToastItem['action']; long?: boolean }) => void }
const Ctx = createContext<ToastApi>({ push: () => {} });
export const useToast = () => useContext(Ctx);

export function ToastProvider({ children }: { children: ReactNode }) {
  const [items, setItems] = useState<ToastItem[]>([]);
  const tt = useT();
  const push = useCallback<ToastApi['push']>((text, o = {}) => {
    const id = Date.now() + Math.random();
    setItems((x) => [...x, { id, text, kind: o.kind ?? 'info', action: o.action }]);
    setTimeout(() => setItems((x) => x.filter((i) => i.id !== id)), o.action || o.long ? 8000 : 3000);
  }, []);
  const api = useMemo(() => ({ push }), [push]);
  return (
    <Ctx.Provider value={api}>
      {children}
      <div className="toasts" role="status" aria-live="polite">
        {items.map((i) => (
          <div key={i.id} className={`toast ${i.kind}`}>
            <span>{i.text}</span>
            {i.action && <button className="link-btn" onClick={() => { i.action!.run(); setItems((x) => x.filter((y) => y.id !== i.id)); }}>{i.action.label}</button>}
            <button className="icon-btn" aria-label={tt('common.dismiss')} onClick={() => setItems((x) => x.filter((y) => y.id !== i.id))}>×</button>
          </div>
        ))}
      </div>
    </Ctx.Provider>
  );
}
