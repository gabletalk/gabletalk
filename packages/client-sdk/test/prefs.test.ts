import { describe, expect, it } from 'vitest';
import { fromServerPrefs, toServerPatch } from '../src/prefs.js';

describe('prefs adapter', () => {
  it('lifts flat server fields into ui', () => {
    const p = fromServerPrefs({ theme: 'paper', mode: 'dark', density: null, sidebar: { unread_first: true }, default_notify: 'all' });
    expect(p.ui).toMatchObject({ theme: 'paper', mode: 'dark', sidebar: { unread_first: true } });
    expect(p.ui.density).toBeUndefined();
    expect(p.default_notify).toBe('all');
  });
  it('flattens ui patches and never sends a ui key', () => {
    expect(toServerPatch({ ui: { mode: 'light', density: 'compact', send_on_enter: false }, default_notify: 'none' }))
      .toEqual({ mode: 'light', density: 'compact', default_notify: 'none' });
  });
});
