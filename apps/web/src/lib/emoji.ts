// A small, hand-written emoji set (system glyphs, no third-party data) for the picker and ":" completion.
// Work-chat defaults: done, looking at it, agree; then the rest
export const QUICK_REACTIONS = ['✅', '👀', '👍', '🙌', '❤️', '😂', '🎉', '🙏'];

const RECENT_KEY = 'recent-reactions';

/** The quick reactions on the message toolbar: my most recent ones first, topped up with the defaults. */
export function quickReactions(recent: string[], n = 3): string[] {
  return [...new Set([...recent, ...QUICK_REACTIONS])].slice(0, n);
}
export function recentReactions(): string[] {
  try { const v = JSON.parse(localStorage.getItem(RECENT_KEY) ?? '[]'); return Array.isArray(v) ? v.filter((x) => typeof x === 'string') : []; } catch { return []; }
}
/** Remember a reaction I used (kept on this device only, at most 12). */
export function noteReaction(emoji: string) {
  try { localStorage.setItem(RECENT_KEY, JSON.stringify([emoji, ...recentReactions().filter((x) => x !== emoji)].slice(0, 12))); } catch { /* storage off */ }
}

export const EMOJI: Array<[string, string]> = [
  ['smile', '😄'], ['grin', '😁'], ['joy', '😂'], ['smiley', '😃'], ['wink', '😉'], ['blush', '😊'], ['heart_eyes', '😍'], ['thinking', '🤔'],
  ['sunglasses', '😎'], ['sweat_smile', '😅'], ['slightly_smiling_face', '🙂'], ['upside_down_face', '🙃'], ['neutral_face', '😐'], ['confused', '😕'],
  ['cry', '😢'], ['sob', '😭'], ['angry', '😠'], ['scream', '😱'], ['sleeping', '😴'], ['relieved', '😌'], ['pensive', '😔'], ['tired_face', '😫'],
  ['thumbsup', '👍'], ['+1', '👍'], ['thumbsdown', '👎'], ['-1', '👎'], ['clap', '👏'], ['wave', '👋'], ['pray', '🙏'], ['muscle', '💪'],
  ['ok_hand', '👌'], ['raised_hands', '🙌'], ['point_up', '☝️'], ['point_right', '👉'], ['handshake', '🤝'], ['eyes', '👀'], ['brain', '🧠'],
  ['heart', '❤️'], ['blue_heart', '💙'], ['green_heart', '💚'], ['broken_heart', '💔'], ['sparkles', '✨'], ['star', '⭐'], ['fire', '🔥'],
  ['tada', '🎉'], ['party', '🥳'], ['rocket', '🚀'], ['100', '💯'], ['check', '✅'], ['white_check_mark', '✅'], ['x', '❌'], ['warning', '⚠️'],
  ['question', '❓'], ['exclamation', '❗'], ['bulb', '💡'], ['memo', '📝'], ['book', '📖'], ['calendar', '📅'], ['clock', '🕒'], ['hourglass', '⏳'],
  ['coffee', '☕'], ['pizza', '🍕'], ['beer', '🍺'], ['cake', '🍰'], ['apple', '🍎'], ['sun', '☀️'], ['moon', '🌙'], ['cloud', '☁️'], ['rainbow', '🌈'],
  ['bug', '🐛'], ['wrench', '🔧'], ['hammer', '🔨'], ['gear', '⚙️'], ['lock', '🔒'], ['key', '🔑'], ['bell', '🔔'], ['mag', '🔍'], ['link', '🔗'],
  ['package', '📦'], ['computer', '💻'], ['phone', '📱'], ['email', '📧'], ['chart', '📈'], ['trophy', '🏆'], ['gift', '🎁'], ['balloon', '🎈'],
  ['dog', '🐶'], ['cat', '🐱'], ['bear', '🐻'], ['panda', '🐼'], ['unicorn', '🦄'], ['turtle', '🐢'], ['rabbit', '🐰'], ['tree', '🌳'],
];

/** ":name:" of a custom emoji (M14-02), or null. */
export function customEmojiName(e: string): string | null {
  const m = /^:([a-z0-9_-]{1,32}):$/.exec(e);
  return m ? m[1] : null;
}

/** ":" completion: [name, what to insert]. Custom emoji insert ":name:" and come first among equal matches. */
export function searchEmoji(q: string, limit = 8, custom: Record<string, string> = {}): Array<[string, string]> {
  const s = q.toLowerCase();
  const all: Array<[string, string]> = [...Object.keys(custom).sort().map((n): [string, string] => [n, `:${n}:`]), ...EMOJI];
  const starts = all.filter(([n]) => n.startsWith(s));
  const has = all.filter(([n]) => !n.startsWith(s) && n.includes(s));
  return [...starts, ...has].slice(0, limit);
}

export function isEmojiOnly(text: string, custom: Record<string, string> = {}): boolean {
  // custom emoji count as one emoji each
  let n = 0;
  const t = text.replace(/:([a-z0-9_-]{1,32}):/g, (m, name: string) => (custom[name] ? (n++, ' ') : m)).trim();
  if (!t) return n > 0 && n <= 3;
  if (!t || t.length > 40) return false;
  const parts = [...new Intl.Segmenter(undefined, { granularity: 'grapheme' }).segment(t)].map((g) => g.segment).filter((g) => g.trim());
  return parts.length > 0 && parts.length + n <= 3 && parts.every((g) => /\p{Extended_Pictographic}|\p{Regional_Indicator}/u.test(g));
}
