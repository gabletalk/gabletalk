// Integration with the desktop shell (apps/desktop/src/preload.ts). Absent in a normal browser.

interface DesktopBridge {
  platform?: string;
  titleBar?: { height: number; platform: string } | null;
  setTitleBarColors?(background: string, symbols: string): void;
  notify?(title: string, body: string, path?: string, silent?: boolean): void;
  setBadge?(count: number, image?: string): void;
  onDeepLink?(callback: (path: string) => void): (() => void) | void;
  getOpenAtLogin?(): Promise<boolean | null>;
  setOpenAtLogin?(on: boolean): Promise<boolean | null>;
}

const bridge = (): DesktopBridge | undefined => (window as unknown as { desktop?: DesktopBridge }).desktop;

/** True inside the desktop shell, which shows system notifications itself (no browser permission needed). */
export const hasDesktopNotify = () => typeof window !== 'undefined' && !!bridge()?.notify;

/** Show a system notification through the desktop shell. False in a browser (use the Web Notification API). */
export function desktopNotify(title: string, body: string, path: string, silent = false): boolean {
  const d = bridge();
  if (!d?.notify) return false;
  d.notify(title, body, path, silent);
  return true;
}

/** In-app paths only: a deep link or notification may never send the page to another origin. */
export function isInAppPath(path: unknown): path is string {
  return typeof path === 'string' && path.startsWith('/') && !path.startsWith('//') && !path.startsWith('/\\');
}

/** Deep links and notification clicks from the shell arrive here. Returns an unsubscribe function. */
export function onDesktopNavigate(go: (path: string) => void): () => void {
  const off = bridge()?.onDeepLink?.((p) => { if (isInAppPath(p)) go(p); });
  return typeof off === 'function' ? off : () => {};
}

/** Text drawn on the Windows taskbar overlay badge. */
export const badgeText = (n: number) => (n > 99 ? '99+' : String(n));

let lastBadge = -1;
/**
 * Unread count for the dock (macOS), the launcher (Linux) and the taskbar (Windows).
 * Windows has no numeric badge, only an overlay icon, so the page draws one in the theme's badge colour.
 */
export function setDesktopBadge(count: number): void {
  const d = bridge();
  if (!d?.setBadge || count === lastBadge) return;
  lastBadge = count;
  d.setBadge(count, count > 0 && d.platform === 'win32' ? drawBadge(count) : undefined);
}

function drawBadge(count: number): string | undefined {
  const c = document.createElement('canvas');
  c.width = c.height = 32;
  const g = c.getContext('2d');
  if (!g) return undefined;
  const css = getComputedStyle(document.documentElement);
  g.fillStyle = toHex(css.getPropertyValue('--badge')) ?? '#D92D20';
  g.beginPath(); g.arc(16, 16, 16, 0, Math.PI * 2); g.fill();
  const t = badgeText(count);
  g.fillStyle = toHex(css.getPropertyValue('--on-badge')) ?? '#FFFFFF';
  g.font = `bold ${t.length > 2 ? 13 : t.length > 1 ? 17 : 20}px system-ui, sans-serif`;
  g.textAlign = 'center'; g.textBaseline = 'middle';
  g.fillText(t, 16, 17);
  return c.toDataURL('image/png');
}

/** #RRGGBB from a CSS colour value (#RGB, #RRGGBB, #RRGGBBAA or rgb()); null when unreadable. */
export function toHex(v: string): string | null {
  const s = v.trim();
  let m = /^#([0-9a-f]{3})$/i.exec(s);
  if (m) return `#${[...m[1]].map((c) => c + c).join('')}`.toUpperCase();
  m = /^#([0-9a-f]{6})(?:[0-9a-f]{2})?$/i.exec(s);
  if (m) return `#${m[1]}`.toUpperCase();
  m = /^rgba?\(\s*(\d+)[\s,]+(\d+)[\s,]+(\d+)/i.exec(s);
  if (m) return `#${m.slice(1, 4).map((n) => Number(n).toString(16).padStart(2, '0')).join('')}`.toUpperCase();
  return null;
}

/**
 * When the desktop app hides the system title bar, draw our own: a draggable strip
 * in the sidebar colour across the top. On Windows / Linux the window buttons sit on
 * a strip the shell paints, so its colours follow the theme too.
 */
export function installTitleBar() {
  const d = bridge();
  const tb = d?.titleBar;
  if (!tb || !(tb.height > 0)) return;
  const root = document.documentElement;
  root.classList.add('has-titlebar', `titlebar-${tb.platform === 'darwin' ? 'mac' : 'other'}`);
  root.style.setProperty('--titlebar-h', `${tb.height}px`);
  const bar = document.createElement('div');
  bar.className = 'titlebar';
  bar.setAttribute('aria-hidden', 'true');
  document.body.prepend(bar);

  let last = '';
  const sync = () => {
    const css = getComputedStyle(root);
    const bg = toHex(css.getPropertyValue('--side-bg'));
    const fg = toHex(css.getPropertyValue('--side-strong'));
    if (!bg || !fg || `${bg}${fg}` === last) return;
    last = `${bg}${fg}`;
    d.setTitleBarColors?.(bg, fg);
  };
  sync();
  // theme, mode and the system light/dark setting all change the sidebar colour
  new MutationObserver(sync).observe(root, { attributes: true, attributeFilter: ['data-theme-id', 'data-mode', 'class', 'style'] });
  window.matchMedia?.('(prefers-color-scheme: dark)').addEventListener?.('change', sync);
}

/** Open-at-login setting of the desktop app; null in a browser or where the shell does not support it. */
export async function getOpenAtLogin(): Promise<boolean | null> {
  try { return (await bridge()?.getOpenAtLogin?.()) ?? null; } catch { return null; }
}
export async function setOpenAtLogin(on: boolean): Promise<boolean | null> {
  return (await bridge()?.setOpenAtLogin?.(on)) ?? null;
}
