import { useT } from '../i18n';

/** The marker shown next to a name everywhere: "Guest" for a guest account (PRD 3.1, M14-01),
 *  "Bot" for a bot account (PRD 3.8, M13-01). */
export function GuestTag({ role, kind }: { role?: string | null; kind?: string | null }) {
  const tt = useT();
  if (kind === 'bot') return <span className="tag tag-bot" title={tt('user.botHint')}>{tt('user.bot')}</span>;
  if (role !== 'guest') return null;
  return <span className="tag tag-guest" title={tt('user.guestHint')}>{tt('user.guest')}</span>;
}
