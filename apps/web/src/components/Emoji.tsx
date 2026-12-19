import { useCustomEmoji } from '../lib/app';
import { customEmojiName } from '../lib/emoji';

/** One emoji: a system glyph, or the image of a custom emoji written ":name:" (M14-02). A deleted custom
 *  emoji shows its ":name:" as text. */
export function Emoji({ e, size }: { e: string; size?: number }) {
  const custom = useCustomEmoji();
  const name = customEmojiName(e);
  const url = name ? custom[name] : undefined;
  if (!url) return <span className={name ? 'cemoji-text' : undefined}>{e}</span>;
  return <img className="cemoji" src={url} alt={e} title={e} draggable={false} style={size ? { inlineSize: size, blockSize: size } : undefined} />;
}
