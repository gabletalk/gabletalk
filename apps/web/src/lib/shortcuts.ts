import { useEffect } from 'react';

export const isMac = () => typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);
export const modKey = () => (isMac() ? '⌘' : 'Ctrl');
export const altKey = () => (isMac() ? '⌥' : 'Alt');

export interface ShortcutOpts { sendOnEnter: boolean }
export interface ShortcutDef { id: string; keys: (o: ShortcutOpts) => string; label: string }
export const SHORTCUTS: ShortcutDef[] = [
  { id: 'quick', keys: () => `${modKey()}+K`, label: 'shortcuts.quick' },
  { id: 'prev', keys: () => `${altKey()}+↑ / ${altKey()}+↓`, label: 'shortcuts.prevNext' },
  { id: 'unread', keys: () => `${altKey()}+Shift+↑ / ↓`, label: 'shortcuts.prevNextUnread' },
  { id: 'read', keys: () => 'Esc', label: 'shortcuts.markRead' },
  { id: 'edit', keys: () => '↑', label: 'shortcuts.editLast' },
  { id: 'search', keys: () => `${modKey()}+F`, label: 'shortcuts.search' },
  // follows the "Press Enter to send" setting: when it is off, Enter adds a line and Mod+Enter sends
  { id: 'send', keys: (o) => (o.sendOnEnter ? 'Enter / Shift+Enter' : `${modKey()}+Enter / Enter`), label: 'shortcuts.send' },
  { id: 'list', keys: () => `${modKey()}+/`, label: 'shortcuts.list' },
  { id: 'format', keys: () => (isMac() ? '⌘B / ⌘I / ⌘⇧X' : 'Ctrl+B / Ctrl+I / Ctrl+Shift+X'), label: 'shortcuts.format' },
  { id: 'formatLines', keys: () => (isMac() ? '⌘⇧7 / ⌘⇧8 / ⌘⇧9' : 'Ctrl+Shift+7 / 8 / 9'), label: 'shortcuts.formatLines' },
];

export interface ShortcutHandlers {
  quick(): void; list(): void; search(): void; step(dir: 1 | -1, unreadOnly: boolean): void; markRead(): void;
}

export function matchShortcut(e: Pick<KeyboardEvent, 'key' | 'ctrlKey' | 'metaKey' | 'altKey' | 'shiftKey'>, mac: boolean): keyof ShortcutHandlers | { step: 1 | -1; unread: boolean } | null {
  const mod = mac ? e.metaKey : e.ctrlKey;
  if (mod && !e.altKey && e.key.toLowerCase() === 'k') return 'quick';
  if (mod && !e.altKey && e.key === '/') return 'list';
  if (mod && !e.altKey && e.key.toLowerCase() === 'f') return 'search';
  if (e.altKey && !mod && (e.key === 'ArrowUp' || e.key === 'ArrowDown')) return { step: e.key === 'ArrowUp' ? -1 : 1, unread: e.shiftKey };
  if (e.key === 'Escape' && !mod && !e.altKey) return 'markRead';
  return null;
}

export function useGlobalShortcuts(h: ShortcutHandlers) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const m = matchShortcut(e, isMac());
      if (!m) return;
      if (m === 'markRead') {
        const t = e.target as HTMLElement | null;
        if (t && /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName)) return;
        if (document.querySelector('[role=dialog]')) return;
        return h.markRead();
      }
      e.preventDefault();
      if (typeof m === 'string') (h[m] as () => void)();
      else h.step(m.step, m.unread);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  });
}
