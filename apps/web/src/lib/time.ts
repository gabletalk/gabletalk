import type { TFn } from '../i18n';
import { getLocale } from '../i18n';

const loc = () => getLocale();
const tzOpt = (tz?: string | null) => { try { if (tz) { new Intl.DateTimeFormat('en', { timeZone: tz }); return { timeZone: tz }; } } catch { /* bad tz */ } return {}; };

export function timeOf(iso: string, tz?: string | null): string {
  return new Intl.DateTimeFormat(loc(), { hour: '2-digit', minute: '2-digit', ...tzOpt(tz) }).format(new Date(iso));
}
export function dayKey(iso: string, tz?: string | null): string {
  return new Intl.DateTimeFormat('en-CA', { year: 'numeric', month: '2-digit', day: '2-digit', ...tzOpt(tz) }).format(new Date(iso));
}
export function dayLabel(iso: string, tt: TFn, tz?: string | null, now: Date = new Date()): string {
  const k = dayKey(iso, tz);
  if (k === dayKey(now.toISOString(), tz)) return tt('time.today');
  if (k === dayKey(new Date(now.getTime() - 86400000).toISOString(), tz)) return tt('time.yesterday');
  return new Intl.DateTimeFormat(loc(), { weekday: 'long', month: 'long', day: 'numeric', ...(new Date(iso).getFullYear() !== now.getFullYear() ? { year: 'numeric' } : {}), ...tzOpt(tz) }).format(new Date(iso));
}
/** Compact time for list rows: the time today, the month and day this year, otherwise the full date. */
export function shortWhen(iso: string, tz?: string | null, now: Date = new Date()): string {
  const d = new Date(iso);
  if (dayKey(iso, tz) === dayKey(now.toISOString(), tz)) return timeOf(iso, tz);
  const sameYear = dayKey(iso, tz).slice(0, 4) === dayKey(now.toISOString(), tz).slice(0, 4);
  return new Intl.DateTimeFormat(loc(), { ...(sameYear ? {} : { year: 'numeric' }), month: sameYear ? 'short' : 'numeric', day: 'numeric', ...tzOpt(tz) }).format(d);
}
/** Full date and time to the second, for the tooltip on a message's time. */
export function fullStamp(iso: string, tz?: string | null): string {
  return new Intl.DateTimeFormat(loc(), { dateStyle: 'full', timeStyle: 'medium', ...tzOpt(tz) }).format(new Date(iso));
}
export function dateTime(iso: string, tz?: string | null): string {
  return new Intl.DateTimeFormat(loc(), { dateStyle: 'medium', timeStyle: 'short', ...tzOpt(tz) }).format(new Date(iso));
}
export function relative(iso: string, tt: TFn, now: Date = new Date()): string {
  const s = Math.max(0, (now.getTime() - new Date(iso).getTime()) / 1000);
  if (s < 60) return tt('time.justNow');
  if (s < 3600) return tt('time.minutesAgo', { count: Math.floor(s / 60) });
  if (s < 86400) return tt('time.hoursAgo', { count: Math.floor(s / 3600) });
  return tt('time.daysAgo', { count: Math.floor(s / 86400) });
}
export function bytes(n: number): string {
  if (n < 1024) return `${n} B`;
  const u = ['KB', 'MB', 'GB', 'TB'];
  let i = -1;
  do { n /= 1024; i++; } while (n >= 1024 && i < u.length - 1);
  return `${n < 10 ? n.toFixed(1) : Math.round(n)} ${u[i]}`;
}
export const GROUP_MS = 5 * 60 * 1000;

/** Group items into days (newest first as given), labelled Today / Yesterday / a date. Items without a time go last, unlabelled. */
export function groupByDay<T>(items: T[], at: (t: T) => string | null | undefined, tt: TFn, tz?: string | null, now: Date = new Date()): { key: string; label: string | null; items: T[] }[] {
  const out: { key: string; label: string | null; items: T[] }[] = [];
  const idx = new Map<string, number>();
  for (const it of items) {
    const iso = at(it);
    const key = iso ? dayKey(iso, tz) : '';
    let i = idx.get(key);
    if (i === undefined) { i = out.length; idx.set(key, i); out.push({ key: key || 'none', label: iso ? dayLabel(iso, tt, tz, now) : null, items: [] }); }
    out[i].items.push(it);
  }
  return out.sort((a, b) => (a.label === null ? 1 : b.label === null ? -1 : 0));
}

// ---- wall-clock times in a time zone (reminders, M14-05) ----------------------

/** The wall-clock fields of an instant in a time zone. */
export function zonedParts(ms: number, tz?: string | null): { y: number; mo: number; d: number; h: number; mi: number; wd: number } {
  const f = new Intl.DateTimeFormat('en-US', { hourCycle: 'h23', year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: 'numeric', weekday: 'short', ...tzOpt(tz) });
  const p: Record<string, string> = {};
  for (const x of f.formatToParts(new Date(ms))) p[x.type] = x.value;
  const wd = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'].indexOf(p.weekday);
  return { y: +p.year, mo: +p.month, d: +p.day, h: +p.hour % 24, mi: +p.minute, wd };
}

/** The instant at which the clock in `tz` shows y-mo-d h:mi. Day overflow (d = 32) rolls over.
 *  In a spring-forward gap the time does not exist: the result is the first valid instant after it.
 *  In a fall-back overlap the earlier of the two instants is chosen. */
export function zonedTime(y: number, mo: number, d: number, h: number, mi: number, tz?: string | null): number {
  const want = Date.UTC(y, mo - 1, d, h, mi);
  const offsetAt = (ms: number) => { const p = zonedParts(ms, tz); return Date.UTC(p.y, p.mo - 1, p.d, p.h, p.mi) - Math.floor(ms / 60000) * 60000; };
  // two candidates from the offsets around the wanted time; prefer the earlier one that shows the wanted wall time
  const c = [want - offsetAt(want - 864e5), want - offsetAt(want + 864e5)].sort((a, b) => a - b);
  for (const ms of c) if (ms + offsetAt(ms) === want) return ms;
  return Math.max(...c); // in a gap: the later candidate lands just after it
}

export type ReminderPreset = 'in20m' | 'in1h' | 'in3h' | 'tomorrow' | 'nextMonday';

/** When each reminder preset goes off, from `now`, on the clock of time zone `tz`. */
export function reminderPresets(now: number, tz?: string | null): Array<{ key: ReminderPreset; at: number }> {
  const p = zonedParts(now, tz);
  const ahead = ((8 - p.wd) % 7) || 7; // days to the next Monday (a whole week on a Monday)
  return [
    { key: 'in20m', at: now + 20 * 60000 },
    { key: 'in1h', at: now + 3600000 },
    { key: 'in3h', at: now + 3 * 3600000 },
    { key: 'tomorrow', at: zonedTime(p.y, p.mo, p.d + 1, 9, 0, tz) },
    { key: 'nextMonday', at: zonedTime(p.y, p.mo, p.d + ahead, 9, 0, tz) },
  ];
}

/** "2026-12-14T09:30" (an <input type="datetime-local"> value) read on the clock of `tz`; NaN when invalid. */
export function fromLocalInput(v: string, tz?: string | null): number {
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/.exec(v);
  return m ? zonedTime(+m[1], +m[2], +m[3], +m[4], +m[5], tz) : NaN;
}

/** The value for an <input type="datetime-local"> showing instant `ms` on the clock of `tz`. */
export function toLocalInput(ms: number, tz?: string | null): string {
  const p = zonedParts(ms, tz);
  const z = (n: number) => String(n).padStart(2, '0');
  return `${p.y}-${z(p.mo)}-${z(p.d)}T${z(p.h)}:${z(p.mi)}`;
}

/** "Today 15:00", "Tomorrow 09:00" or "Mon, Dec 21, 09:00", for a reminder time. */
export function whenLabel(iso: string, tt: TFn, tz?: string | null, now: Date = new Date()): string {
  const k = dayKey(iso, tz);
  const t = timeOf(iso, tz);
  if (k === dayKey(now.toISOString(), tz)) return tt('remind.todayAt', { time: t });
  if (k === dayKey(new Date(now.getTime() + 86400000).toISOString(), tz)) return tt('remind.tomorrowAt', { time: t });
  return new Intl.DateTimeFormat(loc(), { weekday: 'short', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', ...tzOpt(tz) }).format(new Date(iso));
}
