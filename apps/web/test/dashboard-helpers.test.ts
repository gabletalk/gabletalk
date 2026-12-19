import { describe, expect, it } from 'vitest';
import { pctDelta } from '../src/pages/admin/Dashboard';
import { niceMax, parseDay } from '../src/pages/admin/DailyChart';

const tt = (k: string, v?: Record<string, string | number>) => `${k}:${v?.n ?? ''}`;

describe('pctDelta', () => {
  it('is undefined without a previous period to compare with', () => {
    expect(pctDelta(5, 0, tt)).toBeUndefined();
  });
  it('carries direction in the sign and arrow flag', () => {
    expect(pctDelta(150, 100, tt)).toMatchObject({ text: '+50%', up: true });
    expect(pctDelta(50, 100, tt)).toMatchObject({ text: '−50%', up: false });
    expect(pctDelta(100, 100, tt)).toMatchObject({ text: '±0%', up: true });
  });
});

describe('niceMax', () => {
  it('keeps a visible axis when everything is zero', () => expect(niceMax(0)).toBe(3));
  it('rounds up to three even steps', () => {
    expect(niceMax(7)).toBe(7.5);
    expect(niceMax(3890)).toBe(4500);
    expect(niceMax(100)).toBe(150);
  });
});

describe('parseDay', () => {
  it('reads a calendar day without shifting it by the local time zone', () => {
    const d = parseDay('2026-12-06');
    expect([d.getFullYear(), d.getMonth(), d.getDate()]).toEqual([2026, 11, 6]);
  });
});
