import { type DOMOutputSpec, Schema } from 'prosemirror-model';
import { emojiSrc } from './emoji';

// The composer's document model: exactly the Markdown subset messages render
// (lib/markdown.ts), plus mentions as atoms. Every line the user types is its
// own paragraph, so block input rules ("- ", "> ") work after Shift+Enter.

const SAFE_HREF = /^(https?:|mailto:)/i;

export const schema = new Schema({
  nodes: {
    doc: { content: 'block+' },
    paragraph: { content: 'inline*', group: 'block', parseDOM: [{ tag: 'p' }], toDOM: (): DOMOutputSpec => ['p', 0] },
    blockquote: { content: 'block+', group: 'block', defining: true, parseDOM: [{ tag: 'blockquote' }], toDOM: (): DOMOutputSpec => ['blockquote', 0] },
    code_block: {
      content: 'text*', group: 'block', marks: '', code: true, defining: true,
      attrs: { params: { default: '' } },
      parseDOM: [{ tag: 'pre', preserveWhitespace: 'full' }],
      toDOM: (): DOMOutputSpec => ['pre', ['code', 0]],
    },
    bullet_list: {
      content: 'list_item+', group: 'block', attrs: { tight: { default: true } },
      parseDOM: [{ tag: 'ul' }], toDOM: (): DOMOutputSpec => ['ul', 0],
    },
    ordered_list: {
      content: 'list_item+', group: 'block', attrs: { order: { default: 1 }, tight: { default: true } },
      parseDOM: [{ tag: 'ol', getAttrs: (d) => ({ order: Number((d as HTMLElement).getAttribute('start') ?? 1) || 1 }) }],
      toDOM: (n): DOMOutputSpec => (n.attrs.order === 1 ? ['ol', 0] : ['ol', { start: n.attrs.order }, 0]),
    },
    list_item: { content: 'paragraph block*', defining: true, parseDOM: [{ tag: 'li' }], toDOM: (): DOMOutputSpec => ['li', 0] },
    text: { group: 'inline' },
    hard_break: { inline: true, group: 'inline', selectable: false, parseDOM: [{ tag: 'br' }], toDOM: (): DOMOutputSpec => ['br'] },
    mention: {
      inline: true, group: 'inline', atom: true, selectable: false,
      attrs: { kind: { default: 'user' }, id: { default: '' }, name: { default: '' } },
      // Pasting a rendered message keeps its mentions (MessageBody renders span[data-mention]).
      parseDOM: [{
        tag: 'span[data-mention]',
        getAttrs: (d) => {
          const el = d as HTMLElement;
          const kind = el.dataset.mention ?? '';
          if (!['user', 'channel', 'here'].includes(kind) || (kind === 'user' && !el.dataset.userId)) return false;
          return { kind, id: el.dataset.userId ?? '', name: (el.textContent ?? '').replace(/^@/, '') };
        },
      }],
      toDOM: (n): DOMOutputSpec => ['span', { class: 'mention', 'data-mention': n.attrs.kind, contenteditable: 'false' }, `@${n.attrs.name}`],
      leafText: (n) => `@${n.attrs.name}`,
    },
    // A custom emoji (M14-02), stored as ":name:". Shown as its image while the emoji exists.
    emoji: {
      inline: true, group: 'inline', atom: true,
      attrs: { name: { default: '' } },
      // Pasting a rendered message keeps its custom emoji (MessageBody renders img.cemoji with alt ":name:").
      parseDOM: [{
        tag: 'img.cemoji',
        getAttrs: (d) => {
          const m = /^:([a-z0-9_-]{1,32}):$/.exec((d as HTMLElement).getAttribute('alt') ?? '');
          return m && emojiSrc(m[1]) ? { name: m[1] } : false;
        },
      }],
      toDOM: (n): DOMOutputSpec => {
        const src = emojiSrc(n.attrs.name);
        const label = `:${n.attrs.name}:`;
        return src ? ['img', { class: 'cemoji', src, alt: label, title: label, draggable: 'false' }] : ['span', { class: 'cemoji-text' }, label];
      },
      leafText: (n) => `:${n.attrs.name}:`,
    },
  },
  marks: {
    link: {
      attrs: { href: {} }, inclusive: false,
      parseDOM: [{ tag: 'a[href]', getAttrs: (d) => { const h = (d as HTMLElement).getAttribute('href') ?? ''; return SAFE_HREF.test(h) ? { href: h } : false; } }],
      toDOM: (m): DOMOutputSpec => ['a', { href: m.attrs.href, rel: 'noopener noreferrer nofollow', target: '_blank' }, 0],
    },
    em: { parseDOM: [{ tag: 'i' }, { tag: 'em' }, { style: 'font-style=italic' }], toDOM: (): DOMOutputSpec => ['em', 0] },
    strong: {
      parseDOM: [{ tag: 'strong' }, { tag: 'b', getAttrs: (d) => (d as HTMLElement).style.fontWeight !== 'normal' && null }, { style: 'font-weight', getAttrs: (v) => /^(bold(er)?|[6-9]\d{2,})$/.test(v as string) && null }],
      toDOM: (): DOMOutputSpec => ['strong', 0],
    },
    strike: { parseDOM: [{ tag: 's' }, { tag: 'del' }, { tag: 'strike' }, { style: 'text-decoration=line-through' }], toDOM: (): DOMOutputSpec => ['s', 0] },
    code: { excludes: '_', parseDOM: [{ tag: 'code' }], toDOM: (): DOMOutputSpec => ['code', 0] },
  },
});

export const isSafeHref = (h: string) => SAFE_HREF.test(h.trim());
