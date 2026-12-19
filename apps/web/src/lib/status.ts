import { activeStatus, type CustomStatus } from '@app/client-sdk';
import { useEffect, useState, useSyncExternalStore } from 'react';
import { useApp, useUser } from './app';

const noStore = () => () => {};

/**
 * A user's custom status (PRD 3.7), or null. Presence frames carry the live value; before the first one
 * arrives the profile from the user directory is used. Re-renders when the status expires.
 */
export function useCustomStatus(userId: string | null | undefined): CustomStatus | null {
  const { client, me } = useApp();
  // a plain subscription (not useStore): message lists are also rendered with a client that has no store
  const store = client?.store;
  const live = useSyncExternalStore(store?.subscribe ?? noStore, () => (userId && store ? store.getState().presence[userId]?.custom_status : undefined));
  const u = useUser(userId);
  const cs = live !== undefined ? live : userId === me.id ? me.custom_status : u?.custom_status;
  const [, tick] = useState(0);
  const exp = cs?.expires_at ? Date.parse(cs.expires_at) : NaN;
  useEffect(() => {
    if (Number.isNaN(exp)) return undefined;
    const ms = exp - Date.now();
    if (ms <= 0) return undefined;
    // setTimeout overflows past ~24.8 days; a status that far out is re-checked on the next render anyway
    const h = setTimeout(() => tick((n) => n + 1), Math.min(ms + 50, 2 ** 31 - 1));
    return () => clearTimeout(h);
  }, [exp]);
  return activeStatus(cs);
}

export type StatusExpiry = 'never' | '30m' | '1h' | '4h' | 'today' | 'week';
export const STATUS_EXPIRIES: StatusExpiry[] = ['never', '30m', '1h', '4h', 'today', 'week'];

/** When a status chosen now should clear itself, in the browser's time zone; null = never. */
export function statusExpiry(kind: StatusExpiry, now = new Date()): string | null {
  const d = new Date(now);
  switch (kind) {
    case 'never': return null;
    case '30m': return new Date(d.getTime() + 30 * 60_000).toISOString();
    case '1h': return new Date(d.getTime() + 60 * 60_000).toISOString();
    case '4h': return new Date(d.getTime() + 4 * 60 * 60_000).toISOString();
    case 'today': d.setHours(24, 0, 0, 0); return d.toISOString();
    case 'week': {
      // the coming Monday 00:00 (a week from now when today is Monday)
      const days = ((8 - d.getDay()) % 7) || 7;
      d.setDate(d.getDate() + days); d.setHours(0, 0, 0, 0);
      return d.toISOString();
    }
  }
}

/** Suggestions in the status dialog: emoji, i18n key of the text, and how long it usually lasts. */
export const STATUS_PRESETS: Array<{ emoji: string; key: string; expiry: StatusExpiry }> = [
  { emoji: '📅', key: 'status.presetMeeting', expiry: '1h' },
  { emoji: '🚌', key: 'status.presetCommuting', expiry: '30m' },
  { emoji: '🤒', key: 'status.presetSick', expiry: 'today' },
  { emoji: '🌴', key: 'status.presetVacation', expiry: 'never' },
  { emoji: '🏠', key: 'status.presetRemote', expiry: 'today' },
];
