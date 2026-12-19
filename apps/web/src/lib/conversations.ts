import type { ConvEntry, SidebarSection, State, User } from '@app/client-sdk';
import type { TFn } from '../i18n';

export function dmTitle(e: ConvEntry, selfId: string, lookup: (id: string) => User | undefined, tt: TFn): string {
  const c = e.conversation;
  if (c.type === 'public_channel' || c.type === 'private_channel') return c.name ?? '';
  const others = (c.participant_ids ?? []).filter((id) => id !== selfId);
  if (!others.length) return `${lookup(selfId)?.display_name ?? tt('user.unknown')} (${tt('common.you')})`;
  return others.map((id) => lookup(id)?.display_name ?? tt('user.unknown')).join(', ');
}

export interface Groups { starred: ConvEntry[]; sections: Array<{ section: SidebarSection; list: ConvEntry[] }>; channels: ConvEntry[]; dms: ConvEntry[] }

export const isChannel = (e: ConvEntry) => e.conversation.type === 'public_channel' || e.conversation.type === 'private_channel';
export const isMuted = (e: ConvEntry) => !!e.membership && (e.membership.muted || e.membership.notify_level === 'none');

/**
 * Sidebar grouping: starred first, then my own sections (M14-07) in their order, then channels by name,
 * then DMs by recent activity. A conversation in one of my sections shows only there, starred or not;
 * a section_id that names no section (deleted on another device, not synced yet) is ignored.
 * Unread-first is optional.
 */
export function groupConversations(
  convs: State['conversations'],
  opts: { unreadFirst: boolean; name: (e: ConvEntry) => string; sections?: SidebarSection[] },
): Groups {
  const mine = Object.values(convs).filter((e) => e.membership && !e.membership.left_at);
  const unread = (e: ConvEntry) => (e.membership!.unread_count > 0 || e.membership!.mention_count > 0 ? 1 : 0);
  const byName = (a: ConvEntry, b: ConvEntry) => (opts.unreadFirst ? unread(b) - unread(a) : 0) || opts.name(a).localeCompare(opts.name(b));
  const byRecent = (a: ConvEntry, b: ConvEntry) =>
    (opts.unreadFirst ? unread(b) - unread(a) : 0) || (b.conversation.last_message_at ?? '').localeCompare(a.conversation.last_message_at ?? '');
  const visible = (e: ConvEntry) => !e.membership!.hidden || unread(e) === 1;
  const sections = opts.sections ?? [];
  const known = new Set(sections.map((s) => s.id));
  const inSection = (e: ConvEntry) => (e.membership!.section_id && known.has(e.membership!.section_id) ? e.membership!.section_id : null);
  const starred = mine.filter((e) => !inSection(e) && e.membership!.starred).sort(byName);
  const rest = mine.filter((e) => !inSection(e) && !e.membership!.starred && visible(e));
  return {
    starred,
    sections: sections.map((section) => ({ section, list: mine.filter((e) => inSection(e) === section.id && (e.membership!.starred || visible(e))).sort(byName) })),
    channels: rest.filter(isChannel).sort(byName),
    dms: rest.filter((e) => !isChannel(e)).sort(byRecent),
  };
}

export const orderedIds = (g: Groups) => [...g.starred, ...g.sections.flatMap((s) => s.list), ...g.channels, ...g.dms].map((e) => e.conversation.id);
export const badge = (n: number) => (n >= 100 ? '99+' : String(n));
