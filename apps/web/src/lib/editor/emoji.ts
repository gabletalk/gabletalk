// Custom emoji the composer may show as images (M14-02): name -> same-origin image URL. The composer
// sets it from the workspace list on every render; the schema, parser and input rule read it.
let sources: Record<string, string> = {};

export function setEmojiSources(m: Record<string, string>) { sources = m; }
export function emojiSrc(name: string): string | undefined {
  const u = sources[name];
  return u && u.startsWith('/') ? u : undefined;
}
