// Shape checks for realtime frames. JavaScript does not fail on a missing or mistyped field: it carries
// `undefined` into the store. A frame that does not have the fields the client reads is rejected here instead.
import type { ServerFrame } from './types.js';

/** A frame whose fields do not have the expected types (a server bug or a newer protocol). */
export class MalformedFrame extends Error {
  constructor(readonly type: string) {
    super(`malformed ${type} frame`);
    this.name = 'MalformedFrame';
  }
}

type D = Record<string, unknown>;
const isObj = (v: unknown): v is D => typeof v === 'object' && v !== null && !Array.isArray(v);
const strs = (d: D, ...k: string[]) => k.every((x) => typeof d[x] === 'string');
const nums = (d: D, ...k: string[]) => k.every((x) => typeof d[x] === 'number');
const message = (m: unknown) => isObj(m) && strs(m, 'id', 'conversation_id', 'stream_id') && nums(m, 'seq');

const SHAPES: Record<string, (d: D) => boolean> = {
  // ordered business events
  'message.created': (d) => message(d.message),
  'message.updated': (d) => message(d.message) && nums(d, 'event_version'),
  'message.deleted': (d) => strs(d, 'stream_id', 'conversation_id', 'message_id') && nums(d, 'event_version'),
  'reaction.changed': (d) => strs(d, 'stream_id', 'conversation_id', 'message_id', 'emoji') && nums(d, 'event_version', 'count'),
  'thread.updated': (d) => strs(d, 'conversation_id', 'root_message_id') && nums(d, 'event_version', 'reply_count'),
  'conversation.updated': (d) => isObj(d.conversation) && strs(d.conversation, 'id') && nums(d.conversation, 'change_seq'),
  'membership.changed': (d) => strs(d, 'conversation_id', 'change') && (d.membership == null || isObj(d.membership)),
  'read.updated': (d) => nums(d, 'last_read_seq', 'unread_count') && (typeof d.thread_root_id === 'string' || strs(d, 'conversation_id')),
  // order-free frames
  presence: (d) => strs(d, 'user_id', 'status'),
  'emoji.changed': (d) => strs(d, 'name', 'op'),
  'sidebar.updated': (d) => Array.isArray(d.sections),
  'draft.updated': (d) => strs(d, 'stream_id', 'conversation_id', 'body'),
  'saved.updated': (d) => strs(d, 'message_id'),
  notify: (d) => strs(d, 'conversation_id', 'stream_id', 'message_id'),
  typing: (d) => strs(d, 'conversation_id', 'user_id'),
};

/** False when a frame type the client reads lacks the fields it reads; unknown types pass (they are ignored). */
export function wellFormed(f: ServerFrame): boolean {
  const check = SHAPES[f.type];
  return !check || (isObj(f.data) && check(f.data));
}
