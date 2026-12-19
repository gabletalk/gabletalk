import { Icon } from './Icon';
import { type ButtonHTMLAttributes, Fragment, type ReactNode, useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { POP_MARGIN, placePopover } from '../lib/popover';
import { useT } from '../i18n';

export function Button({ variant = 'default', busy, children, ...p }: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: 'default' | 'primary' | 'danger' | 'ghost'; busy?: boolean }) {
  return (
    <button {...p} type={p.type ?? 'button'} className={`btn ${variant} ${p.className ?? ''}`} disabled={p.disabled || busy} aria-busy={busy || undefined}>
      {busy && <Icon name="loader-4" className="spin" size={14} />}
      {children}
    </button>
  );
}

export function Field({ label, hint, error, children }: { label: ReactNode; hint?: string; error?: string | null; children: (id: string) => ReactNode }) {
  const id = useId();
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      {children(id)}
      {hint && !error && <div className="hint">{hint}</div>}
      {error && <div className="field-error" role="alert">{error}</div>}
    </div>
  );
}

export function Avatar({ id, name, size = 36, online, src }: { id: string; name: string; size?: number; online?: 'online' | 'away' | 'offline'; src?: string }) {
  let h = 7;
  for (const c of id) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  const initial = [...(name.trim() || '?')][0].toUpperCase();
  return (
    <span className="avatar" data-c={h % 8} style={{ width: size, height: size, fontSize: Math.round(size * 0.42) }} aria-hidden>
      {src ? <img src={src} alt="" /> : initial}
      {online && <i className={`presence ${online}`} />}
    </span>
  );
}

export function Dialog({ title, onClose, children, footer, wide }: { title: string; onClose: () => void; children: ReactNode; footer?: ReactNode; wide?: boolean }) {
  const tt = useT();
  const ref = useRef<HTMLDivElement>(null);
  const titleId = useId();
  useEffect(() => {
    const prev = document.activeElement as HTMLElement | null;
    const el = ref.current!;
    (el.querySelector<HTMLElement>('[data-autofocus],input,textarea,select') ?? el).focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') { e.stopPropagation(); onClose(); }
      if (e.key === 'Tab') {
        const f = [...el.querySelectorAll<HTMLElement>('button,[href],input,select,textarea,[tabindex]:not([tabindex="-1"])')].filter((x) => !x.hasAttribute('disabled'));
        if (!f.length) return;
        const first = f[0], last = f[f.length - 1];
        if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
        else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
      }
    };
    document.addEventListener('keydown', onKey, true);
    return () => { document.removeEventListener('keydown', onKey, true); prev?.focus?.(); };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  return (
    <div className="overlay" onMouseDown={(e) => { if (e.target === e.currentTarget) onClose(); }}>
      <div className={`dialog ${wide ? 'wide' : ''}`} role="dialog" aria-modal="true" aria-labelledby={titleId} ref={ref} tabIndex={-1}>
        <header className="dialog-head">
          <h2 id={titleId}>{title}</h2>
          <button className="icon-btn" aria-label={tt('common.close')} onClick={onClose}>×</button>
        </header>
        <div className="dialog-body">{children}</div>
        {footer && <footer className="dialog-foot">{footer}</footer>}
      </div>
    </div>
  );
}

export function ConfirmDialog({ title, body, confirmLabel, danger, onConfirm, onClose }: { title: string; body: ReactNode; confirmLabel: string; danger?: boolean; onConfirm: () => Promise<void> | void; onClose: () => void }) {
  const tt = useT();
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  return (
    <Dialog title={title} onClose={onClose} footer={<>
      <Button onClick={onClose}>{tt('common.cancel')}</Button>
      <Button variant={danger ? 'danger' : 'primary'} busy={busy} data-autofocus onClick={async () => {
        setBusy(true); setErr(null);
        try { await onConfirm(); onClose(); } catch (e) { setErr((e as { code?: string })?.code ?? tt('err.generic')); setBusy(false); }
      }}>{confirmLabel}</Button>
    </>}>
      <div>{body}</div>
      {err && <div className="field-error" role="alert">{err}</div>}
    </Dialog>
  );
}

/** `sep` starts a new group: a divider is drawn above the group's first visible item, unless nothing is above it.
 *  `children` makes the item open a submenu beside it (click, hover or →; ← or Escape goes back). */
export interface MenuItem { label: string; onSelect?: () => void; danger?: boolean; icon?: ReactNode; hidden?: boolean; checked?: boolean; sep?: boolean; hint?: string; children?: MenuItem[] }
type Anchor = { top: number; bottom: number; left: number; right: number };

/** Place a submenu beside the item it belongs to: to the right, or to the left when there is no room. */
function placeBeside(a: Anchor, w: number, h: number, vw: number, vh: number) {
  let left = a.right + 2;
  if (left + w > vw - POP_MARGIN) left = Math.max(POP_MARGIN, a.left - w - 2);
  const top = Math.max(POP_MARGIN, Math.min(a.top - 5, vh - POP_MARGIN - h));
  return { top, left };
}

let menuRoots = 0;

/** The open menu list, rendered in <body> so no scrolling container (the sidebar list) can clip it.
 *  A submenu is another MenuPopup with `root` set: the top one keeps the document listeners for both. */
function MenuPopup({ items, anchor, align, onClose, label, root, beside, onBack }: {
  items: MenuItem[]; anchor: () => Anchor | null; align: 'start' | 'end'; onClose: (refocus: boolean) => void; label?: string;
  /** set on a submenu: the id of the top menu */
  root?: string; beside?: boolean; onBack?: () => void;
}) {
  const pop = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState<{ top: number; left: number } | null>(null);
  const [rootId] = useState(() => root ?? `m${++menuRoots}`);
  const [sub, setSub] = useState<number | null>(null);
  const subBtn = useRef<HTMLButtonElement | null>(null);
  const close = useRef(onClose);
  close.current = onClose;
  useEffect(() => {
    if (root) return; // a submenu: the top menu listens
    const inside = (t: EventTarget | null) => !!(t as Element | null)?.closest?.(`[data-menu-root="${rootId}"]`);
    const click = (e: MouseEvent) => { if (!inside(e.target)) close.current(false); };
    const key = (e: KeyboardEvent) => { if (e.key === 'Escape') close.current(true); };
    // the menu is fixed to the screen: close it when what it points at moves
    const moved = (e: Event) => { if (!inside(e.target)) close.current(false); };
    document.addEventListener('mousedown', click);
    document.addEventListener('keydown', key);
    window.addEventListener('scroll', moved, true);
    window.addEventListener('resize', moved);
    return () => {
      document.removeEventListener('mousedown', click); document.removeEventListener('keydown', key);
      window.removeEventListener('scroll', moved, true); window.removeEventListener('resize', moved);
    };
  }, [root, rootId]);
  useLayoutEffect(() => {
    const a = anchor(); const m = pop.current;
    if (!a || !m) return;
    const vw = window.innerWidth, vh = window.innerHeight;
    setPos(beside ? placeBeside(a, m.offsetWidth, m.offsetHeight, vw, vh) : placePopover(a, m.offsetWidth, m.offsetHeight, vw, vh, align === 'end'));
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [align, beside]);
  // a divider marks the start of a group, so it moves to the group's first visible item
  let pending = false;
  const shown = items.flatMap((i) => {
    pending ||= !!i.sep;
    if (i.hidden) return [];
    const sep = pending; pending = false;
    return [{ ...i, sep }];
  });
  const openSub = (n: number, el: HTMLButtonElement) => { subBtn.current = el; setSub(n); };
  const subItem = sub !== null ? shown[sub] : null;
  return createPortal(
    <div ref={pop} className="menu" role="menu" aria-label={label} data-menu-root={rootId} style={pos ? { top: pos.top, left: pos.left } : { opacity: 0, top: 0, left: 0 }}
      onContextMenu={(e) => e.preventDefault()}
      onKeyDown={(e) => {
        // a submenu's keys stay in the submenu (React events bubble through portals to the parent menu)
        if (e.target instanceof Node && !e.currentTarget.contains(e.target)) return;
        const els = [...e.currentTarget.querySelectorAll<HTMLElement>(':scope > [role=menuitem]')];
        const i = els.indexOf(document.activeElement as HTMLElement);
        if (e.key === 'ArrowDown') { e.preventDefault(); els[(i + 1) % els.length]?.focus(); }
        if (e.key === 'ArrowUp') { e.preventDefault(); els[(i - 1 + els.length) % els.length]?.focus(); }
        if (root && (e.key === 'ArrowLeft' || e.key === 'Escape')) { e.preventDefault(); e.stopPropagation(); onBack?.(); }
      }}>
      {shown.map((i, n) => (
        <Fragment key={n}>
          {i.sep && n > 0 && <div className="menu-sep" role="separator" />}
          {i.children ? (
            <button role="menuitem" className="menu-item" aria-haspopup="menu" aria-expanded={sub === n} autoFocus={n === 0}
              onClick={(e) => openSub(n, e.currentTarget)} onMouseEnter={(e) => openSub(n, e.currentTarget)}
              onKeyDown={(e) => { if (e.key === 'ArrowRight' || e.key === 'Enter' || e.key === ' ') { e.preventDefault(); openSub(n, e.currentTarget); } }}>
              {i.icon}<span>{i.label}</span><span className="sub-arrow"><Icon name="arrow-right-s" size={16} /></span>
            </button>
          ) : (
            <button role="menuitem" className={`menu-item ${i.danger ? 'danger' : ''}`} autoFocus={n === 0} onMouseEnter={() => setSub(null)}
              onClick={() => { onClose(false); i.onSelect?.(); }}>
              {i.icon}<span>{i.label}</span>{i.hint && <span className="hint">{i.hint}</span>}{i.checked && <span className="check">✓</span>}
            </button>
          )}
        </Fragment>
      ))}
      {subItem?.children && (
        <MenuPopup key={sub} items={subItem.children} label={subItem.label} align="start" root={rootId} beside
          anchor={() => subBtn.current?.getBoundingClientRect() ?? null}
          onClose={(refocus) => onClose(refocus)}
          onBack={() => { setSub(null); subBtn.current?.focus(); }} />
      )}
    </div>,
    document.body,
  );
}

export function Menu({ trigger, items, label, align = 'end', up = false, triggerClass = 'icon-btn' }: { trigger: ReactNode; items: MenuItem[]; label: string; align?: 'start' | 'end'; up?: boolean; triggerClass?: string }) {
  const [open, setOpen] = useState(false);
  const btn = useRef<HTMLButtonElement>(null);
  const anchor = () => {
    const a = btn.current?.getBoundingClientRect();
    if (!a) return null;
    // `up` menus (the account menu at the bottom) prefer opening above
    return up ? { top: a.top, bottom: window.innerHeight, left: a.left, right: a.right } : a;
  };
  return (
    <div className="menu-wrap">
      {/* mousedown on the open trigger would close the menu and the click reopen it: stop it reaching the outside-click check */}
      <button ref={btn} className={triggerClass} aria-label={label} aria-haspopup="menu" aria-expanded={open}
        onMouseDown={(e) => { if (open) e.nativeEvent.stopImmediatePropagation(); }} onClick={() => setOpen((o) => !o)}>{trigger}</button>
      {open && <MenuPopup items={items} anchor={anchor} align={align} onClose={(refocus) => { setOpen(false); if (refocus) btn.current?.focus(); }} />}
    </div>
  );
}

/** A menu opened at the pointer (right-click). Escape or a click elsewhere closes it. */
export function ContextMenu({ at, items, label, onClose }: { at: { x: number; y: number }; items: MenuItem[]; label: string; onClose: () => void }) {
  return <MenuPopup items={items} label={label} align="start" anchor={() => ({ top: at.y, bottom: at.y, left: at.x, right: at.x })} onClose={onClose} />;
}

export function Skeleton({ rows = 6, h = 14 }: { rows?: number; h?: number }) {
  return <div className="skeleton" aria-hidden>{Array.from({ length: rows }, (_, i) => <div key={i} className="sk-row" style={{ height: h, width: `${90 - ((i * 17) % 40)}%` }} />)}</div>;
}

export function EmptyState({ icon, title, text, action }: { icon?: ReactNode; title: string; text?: string; action?: ReactNode }) {
  return <div className="empty">{icon}<h3>{title}</h3>{text && <p>{text}</p>}{action}</div>;
}

export function ErrorBox({ text, onRetry }: { text: string; onRetry?: () => void }) {
  const tt = useT();
  return (
    <div className="error-box" role="alert">
      <Icon name="error-warning" size={16} /><span>{text}</span>
      {onRetry && <Button onClick={onRetry}>{tt('common.retry')}</Button>}
    </div>
  );
}

export function Switch({ checked, onChange, label, disabled }: { checked: boolean; onChange: (v: boolean) => void; label: string; disabled?: boolean }) {
  return <button type="button" role="switch" aria-checked={checked} aria-label={label} disabled={disabled} className={`switch ${checked ? 'on' : ''}`} onClick={() => onChange(!checked)}><i /></button>;
}

export function useAsync<T>(fn: () => Promise<T>, deps: unknown[]) {
  const [state, setState] = useState<{ loading: boolean; error: unknown; data?: T }>({ loading: true, error: null });
  const [n, setN] = useState(0);
  useEffect(() => {
    let live = true;
    setState((s) => ({ ...s, loading: true, error: null }));
    fn().then((data) => live && setState({ loading: false, error: null, data }), (error) => live && setState((s) => ({ ...s, loading: false, error })));
    return () => { live = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, n]);
  return { ...state, reload: () => setN((x) => x + 1) };
}
