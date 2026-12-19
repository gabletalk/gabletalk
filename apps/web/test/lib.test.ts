import { describe, expect, it, beforeEach } from 'vitest';
import { setLocale, tFor, translate, errorText } from '../src/i18n';
import { SHORTCUTS, matchShortcut } from '../src/lib/shortcuts';
import { applyAppearance, resolveAppearance } from '../src/lib/theme';
import { brand } from '../src/brand.generated';

describe('i18n runtime', () => {
  it('translates with ICU plurals per locale', () => {
    expect(translate('en', 'msg.replies', { count: 1 })).toBe('1 reply');
    expect(translate('en', 'msg.replies', { count: 3 })).toBe('3 replies');
    expect(translate('zh-Hans', 'msg.replies', { count: 3 })).toBe('3 条回复');
  });
  it('falls back to the key when missing and injects the brand name', () => {
    expect(tFor('en')('no.such.key')).toBe('no.such.key');
    expect(translate('en', 'auth.signInTitle', { workspace: 'Acme' })).toContain('Acme');
  });
  it('maps API error codes to localised text', () => {
    expect(errorText(tFor('en'), { code: 'GROUP_TOO_LARGE' })).toBe("That group is too large.");
    expect(errorText(tFor('en'), { code: 'UNKNOWN_X' })).toBe('Something went wrong. Please try again.');
  });
  it('switching locale persists and sets <html lang>', () => {
    setLocale('zh-Hans');
    expect(document.documentElement.lang).toBe('zh-Hans');
    expect(localStorage.getItem('locale')).toBe('zh-Hans');
    setLocale('en');
  });
});

describe('shortcuts', () => {
  const e = (o: Partial<KeyboardEvent>) => ({ key: '', ctrlKey: false, metaKey: false, altKey: false, shiftKey: false, ...o });
  it('uses Cmd on macOS and Ctrl elsewhere', () => {
    expect(matchShortcut(e({ key: 'k', metaKey: true }), true)).toBe('quick');
    expect(matchShortcut(e({ key: 'k', ctrlKey: true }), true)).toBeNull();
    expect(matchShortcut(e({ key: 'k', ctrlKey: true }), false)).toBe('quick');
  });
  it('maps Alt+arrows to channel stepping, Shift for unread only', () => {
    expect(matchShortcut(e({ key: 'ArrowDown', altKey: true }), false)).toEqual({ step: 1, unread: false });
    expect(matchShortcut(e({ key: 'ArrowUp', altKey: true, shiftKey: true }), false)).toEqual({ step: -1, unread: true });
  });
  it('maps Mod+/ to the list and Mod+F to search, Esc to mark read', () => {
    expect(matchShortcut(e({ key: '/', ctrlKey: true }), false)).toBe('list');
    expect(matchShortcut(e({ key: 'F', metaKey: true, shiftKey: true }), true)).toBe('search');
    expect(matchShortcut(e({ key: 'Escape' }), false)).toBe('markRead');
    expect(matchShortcut(e({ key: 'k', ctrlKey: true, altKey: true }), false)).toBeNull();
  });
  it('lists the send keys the user has chosen', () => {
    const send = SHORTCUTS.find((s) => s.id === 'send')!;
    expect(send.keys({ sendOnEnter: true })).toBe('Enter / Shift+Enter');
    expect(send.keys({ sendOnEnter: false })).toMatch(/^(⌘|Ctrl)\+Enter \/ Enter$/);
  });
});

describe('theme resolution', () => {
  beforeEach(() => localStorage.clear());
  it('prefers user over workspace over brand default', () => {
    const other = brand.themes.find((t) => t.id !== brand.defaultTheme)!.id;
    expect(resolveAppearance(undefined, undefined).theme).toBe(brand.defaultTheme);
    expect(resolveAppearance(undefined, { default_theme: other, default_density: 'compact' } as never)).toMatchObject({ theme: other, density: 'compact' });
    expect(resolveAppearance({ theme: brand.defaultTheme, density: 'comfortable' } as never, { default_theme: other, default_density: 'compact' } as never)).toMatchObject({ theme: brand.defaultTheme, density: 'comfortable' });
  });
  it('ignores unknown theme ids', () => {
    expect(resolveAppearance({ theme: 'nope' } as never, undefined).theme).toBe(brand.defaultTheme);
  });
  it('writes data attributes', () => {
    applyAppearance({ theme: brand.defaultTheme, mode: 'dark', density: 'compact' });
    expect(document.documentElement.dataset.mode).toBe('dark');
    expect(document.documentElement.dataset.density).toBe('compact');
  });
});
