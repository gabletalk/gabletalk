import type { Message } from '@app/client-sdk';
import { useUserVersion } from '../../lib/users';
import { Icon } from '../../components/Icon';
import { PanelResizer } from '../../components/PanelResizer';
import { useEffect, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { dmTitle, isChannel } from '../../lib/conversations';
import type { ConvEntry } from '@app/client-sdk';
import { Skeleton, ErrorBox, Button } from '../../components/ui';
import { errorText, useT } from '../../i18n';
import { useApp, useStore } from '../../lib/app';
import { Composer } from './Composer';
import { MessageItem, MessageList } from './MessageList';
import { useMessageActions } from './useActions';

/** A thread. Beside a conversation it is a side panel; on the threads page (pane) it fills the right column and names its conversation. */
function convName(e: ConvEntry, selfId: string, lookup: Parameters<typeof dmTitle>[2], tt: Parameters<typeof dmTitle>[3]) {
  return isChannel(e) ? `#${e.conversation.name}` : dmTitle(e, selfId, lookup, tt);
}

export function ThreadPanel({ rootId, conversationId, onClose, pane = false }: { rootId: string; conversationId: string; onClose: () => void; pane?: boolean }) {
  const tt = useT();
  const { api, client, me, users } = useApp();
  useUserVersion(users); // re-render when names arrive
  const entry = useStore(client, (s) => s.conversations[conversationId]);
  const stream = useStore(client, (s) => s.streams[rootId]);
  const pending = useStore(client, (s) => s.pending[rootId]) ?? [];
  const tm = useStore(client, (s) => s.myThreads[rootId]);
  const [root, setRoot] = useState<Message | null>(null);
  const [following, setFollowing] = useState<boolean | null>(null);
  const [error, setError] = useState<unknown>(null);
  const { actions, dialog } = useMessageActions(entry);
  const panel = useRef<HTMLElement>(null);

  const load = () => {
    setError(null);
    api.messages.get(rootId).then((r) => setRoot('message' in r ? r.message : r), setError);
    api.threads.get(rootId).then((t) => setFollowing(t.membership.following), () => setFollowing(false));
    client.subscribe({ thread_ids: [rootId] });
    client.loadLatest(rootId, conversationId).catch(setError);
  };
  useEffect(() => {
    setRoot(null); setFollowing(null);
    load();
    return () => client.unsubscribe({ thread_ids: [rootId] });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [rootId]);
  // keep the root's reply summary and reactions in step with the conversation stream
  const live = useStore(client, (s) => s.streams[conversationId]?.messages.find((m) => m.id === rootId));
  const shownRoot = live ?? root;
  const lastSeq = stream?.messages.at(-1)?.seq ?? 0;
  useEffect(() => { if (lastSeq) void client.markThreadRead(rootId); }, [lastSeq, rootId, client]);

  // Up in an empty reply box edits my last reply in this thread (same as the channel composer)
  const editLast = () => {
    const mine = [...(stream?.messages ?? [])].reverse().find((x) => x.sender_id === me.id && !x.deleted_at && actions.canEdit?.(x));
    if (mine) panel.current?.querySelector<HTMLElement>(`#m-${CSS.escape(mine.id)} [aria-label="${tt('msg.edit')}"]`)?.click();
  };

  return (
    <aside ref={panel} className={pane ? 'panel pane' : 'panel'} aria-label={tt('thread.title')}>
      {!pane && <PanelResizer />}
      <div className="chead">
        {pane && <button className="icon-btn back-btn" aria-label={tt('common.back')} onClick={onClose}><Icon name="arrow-left" size={18} /></button>}
        <h2>{tt('thread.title')}{pane && entry && <> <Link className="thread-in" to={`/c/${conversationId}`}>{convName(entry, me.id, (x) => users.get(x), tt)}</Link></>}</h2>
        <Button variant="ghost" onClick={() => { const next = !following; api.threads.follow(rootId, next).then(() => setFollowing(next), () => {}); }} disabled={following === null}>{following ? tt('thread.unfollow') : tt('thread.follow')}</Button>
        {!pane && <button className="icon-btn" aria-label={tt('common.close')} onClick={onClose}><Icon name="close" size={16} /></button>}
      </div>
      {error ? <ErrorBox text={errorText(tt, error)} onRetry={load} /> : !shownRoot ? <Skeleton rows={6} /> : (
        <>
          <div style={{ borderBlockEnd: '1px solid var(--border)', paddingBlock: 6 }}>
            <MessageItem m={shownRoot} grouped={false} selfId={me.id} actions={entry ? { ...actions, openThread: undefined } : null} highlight={false} flash={false} inThread />
          </div>
          <MessageList scrollKey={rootId} messages={stream?.messages ?? []} pending={pending} selfId={me.id} tz={me.timezone}
            lastReadSeq={tm?.membership.last_read_seq ?? null} reachedStart={stream?.reachedStart ?? false} live={stream?.live ?? true} loading={!stream}
            actions={actions} inThread onLoadOlder={() => client.loadOlder(rootId, conversationId)} onLoadNewer={() => client.loadNewer(rootId, conversationId)} onJumpLatest={() => void client.loadLatest(rootId, conversationId)}
            intro={<div className="feed-top">{tt('thread.replies', { count: shownRoot.thread?.reply_count ?? 0 })}</div>} />
          {entry?.membership && !entry.conversation.archived_at ? (
            <Composer draftKey={`thread:${rootId}`} placeholder={tt('thread.reply')} alsoToChannelOption allowMentionAll={false} autoFocus onEditLast={editLast} commands={{ conversationId, threadRootId: rootId }}
              onTyping={() => client.sendTyping(conversationId, rootId)}
              onSend={(text, files, o) => { setFollowing(true); /* replying follows the thread server-side */ return client.sendMessage({ conversationId, threadRootId: rootId, body: text, files, alsoToChannel: o.alsoToChannel }); }} />
          ) : <div className="notice">{tt('chan.cannotPost')}</div>}
        </>
      )}
      {dialog}
    </aside>
  );
}
