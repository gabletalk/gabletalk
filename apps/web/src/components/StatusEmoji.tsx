import type { CustomStatus } from '@app/client-sdk';
import { useCustomStatus } from '../lib/status';

/** The emoji of a custom status, next to a name; the text is in the tooltip and for screen readers. */
export function StatusEmoji({ cs }: { cs: CustomStatus | null }) {
  if (!cs) return null;
  return <span className="cstatus" title={cs.text || undefined} aria-label={cs.text || cs.emoji} role="img">{cs.emoji || '💬'}</span>;
}

/** StatusEmoji for a user id. */
export function UserStatus({ userId }: { userId: string | null | undefined }) {
  return <StatusEmoji cs={useCustomStatus(userId)} />;
}
