import { describe, expect, it } from 'vitest';
import { fromLocalInput, reminderPresets, toLocalInput, zonedParts, zonedTime } from '../src/lib/time';

const iso = (ms: number) => new Date(ms).toISOString();

describe('wall-clock times in a time zone', () => {
  it('converts a wall time to an instant', () => {
    expect(iso(zonedTime(2026, 12, 14, 9, 0, 'Asia/Shanghai'))).toBe('2026-12-14T01:00:00.000Z');
    expect(iso(zonedTime(2026, 12, 14, 9, 0, 'America/New_York'))).toBe('2026-12-14T14:00:00.000Z');
    expect(iso(zonedTime(2026, 7, 14, 9, 0, 'America/New_York'))).toBe('2026-07-14T13:00:00.000Z'); // summer time
    expect(iso(zonedTime(2026, 12, 32, 9, 0, 'UTC'))).toBe('2027-01-01T09:00:00.000Z'); // day overflow
  });
  it('handles the daylight saving changes', () => {
    // 2026-03-08 02:30 does not exist in New York (02:00 -> 03:00): the first valid time after the gap
    expect(iso(zonedTime(2026, 3, 8, 2, 30, 'America/New_York'))).toBe('2026-03-08T07:30:00.000Z'); // 03:30 EDT
    // 2026-11-01 01:30 happens twice: the earlier (EDT)
    expect(iso(zonedTime(2026, 11, 1, 1, 30, 'America/New_York'))).toBe('2026-11-01T05:30:00.000Z');
    // 09:00 the day after the change is still 09:00 on the clock
    expect(zonedParts(zonedTime(2026, 3, 9, 9, 0, 'America/New_York'), 'America/New_York').h).toBe(9);
  });
  it('round-trips the datetime-local value', () => {
    const ms = Date.UTC(2026, 11, 14, 1, 30);
    expect(toLocalInput(ms, 'Asia/Shanghai')).toBe('2026-12-14T09:30');
    expect(fromLocalInput('2026-12-14T09:30', 'Asia/Shanghai')).toBe(ms);
    expect(fromLocalInput('nope', 'UTC')).toBeNaN();
  });
});

describe('reminder presets', () => {
  const at = (now: string, tz: string) => Object.fromEntries(reminderPresets(Date.parse(now), tz).map((p) => [p.key, iso(p.at)]));
  it('counts minutes and hours from now, and days on the user\'s clock', () => {
    // Saturday 23:30 in Shanghai (15:30 UTC)
    const p = at('2026-12-12T15:30:00Z', 'Asia/Shanghai');
    expect(p.in20m).toBe('2026-12-12T15:50:00.000Z');
    expect(p.in3h).toBe('2026-12-12T18:30:00.000Z');
    expect(p.tomorrow).toBe('2026-12-13T01:00:00.000Z'); // Sunday 09:00 Shanghai
    expect(p.nextMonday).toBe('2026-12-14T01:00:00.000Z'); // Monday 09:00 Shanghai
  });
  it('on a Monday, next Monday is a week ahead; the user\'s zone decides which day it is', () => {
    // Monday 10:00 UTC; still Monday in New York, already Monday evening in Shanghai
    expect(at('2026-12-14T10:00:00Z', 'America/New_York').nextMonday).toBe('2026-12-21T14:00:00.000Z');
    // Sunday 20:00 UTC = Monday 04:00 in Shanghai: next Monday is a week later there
    expect(at('2026-12-13T20:00:00Z', 'Asia/Shanghai').nextMonday).toBe('2026-12-21T01:00:00.000Z');
    expect(at('2026-12-13T20:00:00Z', 'UTC').nextMonday).toBe('2026-12-14T09:00:00.000Z');
  });
});
