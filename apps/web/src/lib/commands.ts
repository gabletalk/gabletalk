import type { Api, CommandInfo, CommandResult } from '@app/client-sdk';

/** "/name" at the very start of the composer, while the name is still being typed. */
export function commandQuery(textBeforeCaret: string): string | null {
  const m = /^\/([a-z0-9_-]{0,32})$/i.exec(textBeforeCaret);
  return m ? m[1].toLowerCase() : null;
}

/**
 * Splits a message written as "/name args". plain is the first block's text, markdown the whole
 * message as it would be sent: the arguments keep their markdown, so mentions reach /invite.
 */
export function parseCommand(plain: string, markdown: string): { name: string; text: string } | null {
  const m = /^\/([a-z0-9_-]{1,32})(?=\s|$)/i.exec(plain);
  if (!m) return null;
  // the serializer may escape _ and - in the name
  const head = /^\/(?:[a-z0-9]|\\?[_-])+/i.exec(markdown);
  return { name: m[1].toLowerCase(), text: head ? markdown.slice(head[0].length).trim() : '' };
}

const cache = new WeakMap<object, Promise<CommandInfo[]>>();

/** The commands the composer offers, loaded once per session; a failed load is tried again next time. */
export function loadCommands(api: Api): Promise<CommandInfo[]> {
  let p = cache.get(api);
  if (!p) {
    p = api.commands.list().then((r) => r.items, (e) => { cache.delete(api); throw e; });
    cache.set(api, p);
  }
  return p;
}

type T = (key: string, vars?: Record<string, string | number>) => string;

/** The notices to show the caller after a command ran; an in_channel answer shows up as a message instead. */
export function resultNotices(tt: T, name: string, r: CommandResult): string[] {
  const b = r.builtin;
  if (b) {
    switch (b.command) {
      case 'invite': return [b.added?.length ? tt('cmd.invited', { count: b.added.length }) : tt('cmd.invitedNone')];
      case 'topic': return [tt('cmd.topicSet')];
      case 'mute': case 'unmute': return [tt(b.muted ? 'cmd.muted' : 'cmd.unmuted')];
      default: return [tt('cmd.done', { name })];
    }
  }
  const out: string[] = [];
  if (r.text) out.push(r.text);
  if (r.notice) out.push(tt(`cmd.notice.${r.notice}`));
  if (!out.length && r.response_type !== 'in_channel') out.push(tt('cmd.done', { name }));
  return out;
}
