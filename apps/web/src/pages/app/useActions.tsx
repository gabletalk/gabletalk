import type { ConvEntry, Message } from '@app/client-sdk';
import { useMemo, useState } from 'react';
import { useToast } from '../../components/Toast';
import { ConfirmDialog } from '../../components/ui';
import { errorText, useT } from '../../i18n';
import { useApp, useStore } from '../../lib/app';
import { isChannel } from '../../lib/conversations';
import { copyText, renderMarkdown } from '../../lib/markdown';
import { whenLabel } from '../../lib/time';
import type { MessageActions } from './MessageList';
import { ReminderDialog } from './reminders';
import { ForwardDialog } from './forward';

const within = (iso: string, windowS: number | null | undefined) => windowS == null || Date.now() - new Date(iso).getTime() < windowS * 1000;

/** Builds the per-message actions for a conversation or thread, with permissions taken from the data we have. */
export function useMessageActions(entry: ConvEntry | undefined, opts: { openThread?: (m: Message) => void } = {}) {
  const tt = useT();
  const toast = useToast();
  const { api, client, me, workspace, isAdmin, isGuest } = useApp();
  const [confirm, setConfirm] = useState<Message | null>(null);
  const writable = !!entry?.membership && !entry.conversation.archived_at;
  const conv = entry?.conversation;
  const fail = (e: unknown) => toast.push(errorText(tt, e), { kind: 'error' });
  const savedIds = useStore(client, (s) => s.saved.ids);
  const reminders = useStore(client, (s) => s.saved.reminders);
  const [custom, setCustom] = useState<Message | null>(null);
  const [forwarding, setForwarding] = useState<Message | null>(null);
  const canForward = workspace.policies.allow_forwarding !== false;
  const setReminder = (m: Message, at: string | null) => client.setReminder(m.id, at).then(
    () => toast.push(at ? tt('remind.setToast', { when: whenLabel(at, tt, me.timezone) }) : tt('remind.cancelToast')),
    (e) => { fail(e); throw e; });

  const actions: MessageActions = useMemo(() => ({
    canReact: writable,
    canPin: writable && !isGuest,
    openThread: writable ? opts.openThread : undefined,
    canEdit: (m) => m.sender_id === me.id && m.sender_kind === 'user' && within(m.created_at, workspace.policies.edit_window_s),
    canDelete: (m) => (m.sender_id === me.id && within(m.created_at, workspace.policies.delete_window_s)) || (isAdmin && !!conv && conv.type === 'public_channel' && m.sender_id !== me.id),
    react: (m, emoji) => { client.toggleReaction(m, emoji).catch(fail); },
    edit: async (m, body) => { try { await client.editMessage(m, body); } catch (e) { fail(e); throw e; } },
    remove: (m) => setConfirm(m),
    pin: (m, pinned) => {
      const p = pinned ? api.conversations.pin(m.conversation_id, m.id) : api.conversations.unpin(m.conversation_id, m.id);
      p.then(() => client.store.patchMessage(m.stream_id, m.id, (x) => ({ ...x, pinned })), fail);
    },
    copyLink: (m) => {
      const q = m.stream_id !== m.conversation_id ? `?thread=${m.stream_id}` : `?seq=${m.seq}`;
      void navigator.clipboard?.writeText(`${location.origin}/c/${m.conversation_id}${q}`).then(() => toast.push(tt('common.copied')));
    },
    copyText: (m) => {
      const text = copyText(m.body);
      const done = () => toast.push(tt('common.copied'));
      const clip = navigator.clipboard;
      if (!clip) return;
      // rich text too, so pasting into the composer or a document keeps the formatting
      if (typeof ClipboardItem !== 'undefined' && clip.write) {
        clip.write([new ClipboardItem({ 'text/plain': new Blob([text], { type: 'text/plain' }), 'text/html': new Blob([renderMarkdown(m.body)] /* no copyLabel: no button in the copy */, { type: 'text/html' }) })])
          .then(done, () => clip.writeText(text).then(done, () => {}));
      } else void clip.writeText(text).then(done, () => {});
    },
    isSaved: (m) => !!savedIds[m.id],
    save: (m, saved) => {
      client.setSaved(m.id, saved).then(() => toast.push(tt(saved ? 'msg.savedToast' : 'msg.unsavedToast')), fail);
    },
    forward: canForward ? (m) => setForwarding(m) : undefined,
    reminder: (m) => reminders[m.id] ?? null,
    remind: (m, at) => { if (at === 'custom') setCustom(m); else setReminder(m, at).catch(() => {}); },
    follow: (m, following) => {
      api.threads.follow(m.id, following).then(() => {
        client.store.patchMessage(m.stream_id, m.id, (x) => ({ ...x, thread: { ...(x.thread ?? { reply_count: 0, last_reply_at: null, participant_ids: [] }), following } }));
        toast.push(tt(following ? 'msg.followed' : 'msg.unfollowed'));
      }, fail);
    },
    markUnread: (m) => {
      api.conversations.unread(m.conversation_id, m.seq).then((r) => client.store.patchConv(m.conversation_id, (e) => e.membership ? { ...e, membership: { ...e.membership, ...r } } : e), fail);
    },
    retry: (p, o) => { void client.retry(p.stream_id, p.client_msg_no, o); },
    discard: (p) => client.discard(p.stream_id, p.client_msg_no),
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }), [savedIds, reminders, canForward, writable, conv?.id, conv?.type, me.id, isAdmin, isGuest, workspace.policies.edit_window_s, workspace.policies.delete_window_s, opts.openThread]);

  const dialog = <>
    {confirm && <ConfirmDialog title={tt('msg.deleteTitle')} body={tt('msg.deleteBody')} confirmLabel={tt('msg.delete')} danger onClose={() => setConfirm(null)} onConfirm={() => client.deleteMessage(confirm)} />}
    {forwarding && <ForwardDialog m={forwarding} onClose={() => setForwarding(null)} />}
    {custom && <ReminderDialog tt={tt} tz={me.timezone} initial={reminders[custom.id]?.remind_at} onClose={() => setCustom(null)} onSubmit={(at) => setReminder(custom, at)} />}
  </>;
  return { actions, dialog, writable, isChannel: entry ? isChannel(entry) : false };
}
