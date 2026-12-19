import { useState } from 'react';
import { useT } from '../i18n';

/** Saved width of the right-hand panel (thread, files, pins), shared by all panels. */
const KEY = 'panel-width';
export const PANEL_MIN = 300;
const PANEL_MAX = 900;
/** Space the conversation column keeps next to the panel. */
const MAIN_MIN = 640;
const STEP = 16;

/** Largest panel width for a window of the given width (never below the minimum). */
export function panelMax(viewport: number): number {
  return Math.max(PANEL_MIN, Math.min(PANEL_MAX, viewport - MAIN_MIN));
}

export function clampPanelWidth(w: number, viewport: number): number {
  return Math.round(Math.min(panelMax(viewport), Math.max(PANEL_MIN, w)));
}

function setVar(w: number | null) {
  const s = document.documentElement.style;
  if (w == null) s.removeProperty('--panel-w');
  else s.setProperty('--panel-w', `${w}px`);
}

/** Applies the saved width on start; without one the stylesheet default applies. */
export function applySavedPanelWidth() {
  try {
    const w = Number(localStorage.getItem(KEY));
    if (Number.isFinite(w) && w > 0) setVar(clampPanelWidth(w, window.innerWidth));
  } catch { /* storage unavailable */ }
}

function save(w: number | null) {
  try {
    if (w == null) localStorage.removeItem(KEY);
    else localStorage.setItem(KEY, String(w));
  } catch { /* storage unavailable */ }
}

/**
 * Drag handle on the panel's inner edge. Drag or use the arrow keys to resize;
 * double-click resets to the default width. Place it as the first child of `.panel`.
 */
export function PanelResizer() {
  const tt = useT();
  const [now, setNow] = useState<number | null>(null);

  const panelOf = (el: HTMLElement) => el.closest<HTMLElement>('.panel');
  // The panel sits at the inline end, so moving toward the inline start widens it.
  const sign = (el: HTMLElement) => (getComputedStyle(el).direction === 'rtl' ? -1 : 1);
  const apply = (w: number) => { const c = clampPanelWidth(w, window.innerWidth); setVar(c); setNow(c); return c; };

  const onPointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    const handle = e.currentTarget;
    const panel = panelOf(handle);
    if (!panel) return;
    e.preventDefault();
    const startX = e.clientX;
    const startW = panel.getBoundingClientRect().width;
    const dir = sign(handle);
    let last = startW;
    handle.setPointerCapture(e.pointerId);
    document.body.classList.add('panel-resizing');
    const move = (ev: PointerEvent) => { last = apply(startW + (startX - ev.clientX) * dir); };
    const up = () => {
      handle.removeEventListener('pointermove', move);
      handle.removeEventListener('pointerup', up);
      handle.removeEventListener('pointercancel', up);
      document.body.classList.remove('panel-resizing');
      save(last);
    };
    handle.addEventListener('pointermove', move);
    handle.addEventListener('pointerup', up);
    handle.addEventListener('pointercancel', up);
  };

  const onKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    const panel = panelOf(e.currentTarget);
    if (!panel) return;
    const cur = panel.getBoundingClientRect().width;
    const dir = sign(e.currentTarget);
    let w: number | null = null;
    if (e.key === 'ArrowLeft') w = cur + STEP * dir;
    else if (e.key === 'ArrowRight') w = cur - STEP * dir;
    else if (e.key === 'Home') w = PANEL_MIN;
    else if (e.key === 'End') w = panelMax(window.innerWidth);
    if (w == null) return;
    e.preventDefault();
    save(apply(w));
  };

  const reset = () => { setVar(null); save(null); setNow(null); };

  return (
    <div
      className="panel-resizer"
      role="separator"
      aria-orientation="vertical"
      aria-label={tt('panel.resize')}
      aria-valuemin={PANEL_MIN}
      aria-valuemax={panelMax(window.innerWidth)}
      aria-valuenow={now ?? undefined}
      tabIndex={0}
      title={tt('panel.resizeHint')}
      onPointerDown={onPointerDown}
      onKeyDown={onKeyDown}
      onDoubleClick={reset}
    />
  );
}
