import type { SavedReminder } from '@app/client-sdk';
import { useState } from 'react';
import { Button, Dialog, Field, type MenuItem } from '../../components/ui';
import type { TFn } from '../../i18n';
import { fromLocalInput, reminderPresets, timeOf, toLocalInput, whenLabel, type ReminderPreset } from '../../lib/time';

/** What the user picked: a time (ISO), "custom" to open the dialog, or null to cancel. */
export type ReminderPick = string | 'custom' | null;

const YEAR_MS = 366 * 86400000;

/** The "Remind me" item with its submenu. Preset times are worked out when one is picked, not when the menu is built. */
export function reminderMenu(tt: TFn, tz: string | null | undefined, current: SavedReminder | null, onPick: (at: ReminderPick) => void, o: { hidden?: boolean; sep?: boolean } = {}): MenuItem {
  const now = Date.now();
  const at = (k: ReminderPreset) => new Date(reminderPresets(Date.now(), tz).find((p) => p.key === k)!.at).toISOString();
  const hint = (k: ReminderPreset, ms: number) =>
    k === 'tomorrow' ? timeOf(new Date(ms).toISOString(), tz) : k === 'nextMonday' ? whenLabel(new Date(ms).toISOString(), tt, tz) : undefined;
  return {
    label: tt('remind.title'),
    hidden: o.hidden,
    sep: o.sep,
    children: [
      ...reminderPresets(now, tz).map((p) => ({ label: tt(`remind.${p.key}`), hint: hint(p.key, p.at), onSelect: () => onPick(at(p.key)) })),
      { label: tt('remind.custom'), sep: true, onSelect: () => onPick('custom') },
      { label: tt('remind.cancel'), sep: true, hidden: !current, onSelect: () => onPick(null) },
    ],
  };
}

/** "Reminder: Today at 15:00", or "Reminder due" once it has fired. */
export function reminderText(r: SavedReminder, tt: TFn, tz?: string | null): string {
  return r.reminded_at ? tt('remind.due') : tt('remind.note', { when: whenLabel(r.remind_at, tt, tz) });
}

/** Pick a date and time for a reminder, read on the clock of the user's time zone. */
export function ReminderDialog({ tt, tz, initial, onSubmit, onClose }: { tt: TFn; tz?: string | null; initial?: string | null; onSubmit: (at: string) => Promise<void>; onClose: () => void }) {
  const start = initial ? new Date(initial).getTime() : Date.now() + 3600000;
  const [v, setV] = useState(toLocalInput(start - (start % 60000), tz));
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const zone = tz || Intl.DateTimeFormat().resolvedOptions().timeZone;
  const submit = async () => {
    const ms = fromLocalInput(v, tz);
    if (Number.isNaN(ms) || ms <= Date.now()) { setErr(tt('remind.errPast')); return; }
    if (ms > Date.now() + YEAR_MS) { setErr(tt('remind.errFar')); return; }
    setBusy(true); setErr(null);
    try { await onSubmit(new Date(ms).toISOString()); onClose(); } catch { setBusy(false); }
  };
  return (
    <Dialog title={tt('remind.customTitle')} onClose={onClose} footer={<>
      <Button onClick={onClose}>{tt('common.cancel')}</Button>
      <Button variant="primary" busy={busy} onClick={() => void submit()}>{tt('remind.set')}</Button>
    </>}>
      <form onSubmit={(e) => { e.preventDefault(); void submit(); }}>
        <Field label={tt('remind.customLabel')} hint={tt('remind.customHint', { tz: zone })} error={err}>
          {(id) => <input id={id} type="datetime-local" value={v} onChange={(e) => { setV(e.target.value); setErr(null); }} required />}
        </Field>
      </form>
    </Dialog>
  );
}
