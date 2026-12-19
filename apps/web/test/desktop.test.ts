import { afterEach, describe, expect, it, vi } from 'vitest';
import { badgeText, desktopNotify, hasDesktopNotify, isInAppPath, onDesktopNavigate, setDesktopBadge, toHex } from '../src/lib/desktop';

describe('toHex (title bar colours sent to the desktop shell)', () => {
  it.each([
    ['#004e48', '#004E48'],
    [' #fff ', '#FFFFFF'],
    ['#FFFFFFC7', '#FFFFFF'],
    ['rgb(0, 78, 72)', '#004E48'],
    ['rgba(31 35 41 / 1)', '#1F2329'],
  ])('%j → %j', (v, out) => expect(toHex(v)).toBe(out));
  it('rejects anything else', () => expect(toHex('var(--x)')).toBeNull());
});

describe('desktop shell bridge', () => {
  const w = window as unknown as { desktop?: unknown };
  afterEach(() => { delete w.desktop; });

  it('in-app paths only', () => {
    expect(isInAppPath('/c/1?seq=3')).toBe(true);
    for (const p of ['//evil.com/x', '/\\evil.com', 'https://evil.com', '', 1, null]) expect(isInAppPath(p)).toBe(false);
  });

  it('badge text caps at 99+', () => {
    expect(badgeText(7)).toBe('7');
    expect(badgeText(100)).toBe('99+');
  });

  it('without the shell nothing happens', () => {
    expect(hasDesktopNotify()).toBe(false);
    expect(desktopNotify('t', 'b', '/c/1')).toBe(false);
    expect(onDesktopNavigate(() => {})).toBeTypeOf('function');
  });

  it('notifications, badge and navigation go through the shell', () => {
    const notify = vi.fn(), setBadge = vi.fn(), off = vi.fn();
    let cb: (p: string) => void = () => {};
    w.desktop = { platform: 'darwin', notify, setBadge, onDeepLink: (f: (p: string) => void) => { cb = f; return off; } };
    expect(desktopNotify('Ann', 'hi', '/c/1?seq=2')).toBe(true);
    expect(notify).toHaveBeenCalledWith('Ann', 'hi', '/c/1?seq=2', false);
    setDesktopBadge(4); setDesktopBadge(4);
    expect(setBadge).toHaveBeenCalledTimes(1);
    expect(setBadge).toHaveBeenCalledWith(4, undefined);
    const go = vi.fn();
    const unsubscribe = onDesktopNavigate(go);
    cb('/c/9'); cb('//evil.com');
    expect(go).toHaveBeenCalledExactlyOnceWith('/c/9');
    unsubscribe();
    expect(off).toHaveBeenCalled();
  });
});
