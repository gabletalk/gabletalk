import MarkdownIt from 'markdown-it';
import { MarkdownParser, MarkdownSerializer, MarkdownSerializerState, defaultMarkdownSerializer } from 'prosemirror-markdown';
import { Node } from 'prosemirror-model';
import { schema } from './schema';
import { emojiSrc } from './emoji';

// Messages are stored as Markdown (the server, search and the mobile app read
// it as-is). These convert between that Markdown and the composer's document.

// Escape only what would otherwise turn into formatting, so plain text such as
// "snake_case", "[WIP]" or "~5 min" is stored unchanged. Applied to every
// serializer state; this module is the only user of prosemirror-markdown.
MarkdownSerializerState.prototype.esc = function esc(str: string, startOfLine = false) {
  let s = str
    .replace(/\\(?=[!-/:-@[-`{-~])/g, '\\\\')
    .replace(/[`*]/g, '\\$&')
    .replace(/~~/g, '\\~\\~')
    .replace(/_/g, (m, i: number) => (/[\p{L}\p{N}]/u.test(str[i - 1] ?? '') && /[\p{L}\p{N}]/u.test(str[i + 1] ?? '') ? m : '\\_'))
    .replace(/\[(?=[^\]]*\]\()/g, '\\[');
  if (startOfLine) {
    s = s.replace(/^(\s*)([-+](?=\s|$)|>|```|~~~)/, '$1\\$2').replace(/^(\s*\d+)([.)])(?=\s|$)/, '$1\\$2');
  }
  return s;
};

const tokenizer = new MarkdownIt('commonmark', { html: false, breaks: true });
tokenizer.enable('strikethrough');
tokenizer.disable(['heading', 'lheading', 'image', 'html_block', 'html_inline', 'reference']);

const parser = new MarkdownParser(schema, tokenizer, {
  blockquote: { block: 'blockquote' },
  paragraph: { block: 'paragraph' },
  list_item: { block: 'list_item' },
  bullet_list: { block: 'bullet_list' },
  ordered_list: { block: 'ordered_list', getAttrs: (t) => ({ order: Number(t.attrGet('start')) || 1 }) },
  code_block: { block: 'code_block', noCloseToken: true },
  fence: { block: 'code_block', getAttrs: (t) => ({ params: t.info || '' }), noCloseToken: true },
  hr: { ignore: true, noCloseToken: true },
  hardbreak: { node: 'hard_break' },
  softbreak: { node: 'hard_break' },
  em: { mark: 'em' },
  strong: { mark: 'strong' },
  s: { mark: 'strike' },
  link: { mark: 'link', getAttrs: (t) => ({ href: t.attrGet('href') ?? '' }) },
  code_inline: { mark: 'code', noCloseToken: true },
});

type J = { type: string; text?: string; attrs?: Record<string, unknown>; marks?: Array<{ type: string; attrs?: Record<string, unknown> }>; content?: J[] };

// mention:user:<id> | mention:channel | mention:here
const MENTION = /^mention:(user:([^:]+)|channel|here)$/;

/** ":name:" of existing custom emoji in a text node -> emoji nodes (never inside code). */
function emojiSplit(n: J): J[] {
  if (n.type !== 'text' || !n.text?.includes(':') || n.marks?.some((m) => m.type === 'code')) return [n];
  const out: J[] = [];
  const re = /:([a-z0-9_-]{1,32}):/g;
  let last = 0;
  let m: RegExpExecArray | null;
  while ((m = re.exec(n.text))) {
    if (!emojiSrc(m[1])) { re.lastIndex = m.index + 1; continue; }
    if (m.index > last) out.push({ ...n, text: n.text.slice(last, m.index) });
    out.push({ type: 'emoji', attrs: { name: m[1] }, ...(n.marks ? { marks: n.marks } : {}) });
    last = re.lastIndex;
  }
  if (!out.length) return [n];
  if (last < n.text.length) out.push({ ...n, text: n.text.slice(last) });
  return out;
}

function inline(content: J[] = []): J[] {
  return content.flatMap((n) => {
    const link = n.marks?.find((m) => m.type === 'link');
    const m = link && MENTION.exec(String(link.attrs?.href ?? ''));
    if (n.type !== 'text' || !m) return emojiSplit(n);
    const kind = m[2] ? 'user' : m[1];
    return [{ type: 'mention', attrs: { kind, id: m[2] ?? '', name: (n.text ?? '').replace(/^@/, '') } }];
  });
}

/** One paragraph per typed line; a blank line between paragraphs becomes an empty paragraph. */
function blocks(content: J[] = []): J[] {
  const out: J[] = [];
  let prevPara = false;
  for (const n of content) {
    if (n.type !== 'paragraph') {
      out.push(n.type === 'code_block' ? n : { ...n, content: n.content && (['bullet_list', 'ordered_list'].includes(n.type) ? n.content.map((li) => ({ ...li, content: blocks(li.content) })) : blocks(n.content)) });
      prevPara = false;
      continue;
    }
    if (prevPara) out.push({ type: 'paragraph' });
    let line: J[] = [];
    for (const c of inline(n.content)) {
      if (c.type === 'hard_break') { out.push({ type: 'paragraph', content: line }); line = []; } else line.push(c);
    }
    out.push({ type: 'paragraph', content: line });
    prevPara = true;
  }
  return out.map((p) => (p.type === 'paragraph' && !p.content?.length ? { type: 'paragraph' } : p));
}

/** Markdown (a stored draft or message) → editor document. Never throws: unparsable input becomes plain lines. */
export function fromMarkdown(src: string): Node {
  try {
    const json = parser.parse(src).toJSON() as J;
    const doc = Node.fromJSON(schema, { ...json, content: blocks(json.content) });
    doc.check();
    return doc;
  } catch {
    return schema.node('doc', null, src.split('\n').map((l) => schema.node('paragraph', null, l ? [schema.text(l)] : [])));
  }
}

const base = defaultMarkdownSerializer.nodes;
const serializer = new MarkdownSerializer({
  blockquote: base.blockquote,
  code_block: base.code_block,
  bullet_list: (state, node) => state.renderList(node, '  ', () => '- '),
  ordered_list: base.ordered_list,
  list_item: base.list_item,
  text: base.text,
  hard_break: base.hard_break,
  // Consecutive lines stay one Markdown paragraph joined by "\n" (a line break
  // with breaks: true), as the plain textarea used to send them.
  paragraph(state, node, parent, index) {
    // An empty line only separates: the paragraph before it already closed its block.
    if (node.content.size === 0) return;
    state.renderInline(node);
    const next = index + 1 < parent.childCount ? parent.child(index + 1) : null;
    if (node.content.size > 0 && next?.type.name === 'paragraph' && next.content.size > 0) state.ensureNewLine();
    else state.closeBlock(node);
  },
  mention(state, node) {
    const target = node.attrs.kind === 'user' ? `user:${node.attrs.id}` : node.attrs.kind;
    // Through text(), not write(): inline text is buffered, and write() would jump ahead of it.
    state.text(`[@${String(node.attrs.name).replace(/[[\]\\]/g, '\\$&')}](mention:${target})`, false);
  },
  emoji(state, node) {
    state.text(`:${node.attrs.name}:`, false);
  },
}, {
  em: { open: '*', close: '*', mixable: true, expelEnclosingWhitespace: true },
  strong: { open: '**', close: '**', mixable: true, expelEnclosingWhitespace: true },
  strike: { open: '~~', close: '~~', mixable: true, expelEnclosingWhitespace: true },
  link: defaultMarkdownSerializer.marks.link,
  code: defaultMarkdownSerializer.marks.code,
});

/** Editor document → the Markdown that is sent and stored. */
export function toMarkdown(doc: Node): string {
  return serializer.serialize(doc, { tightLists: true }).replace(/\s+$/, '');
}

/** True when the document holds nothing worth sending. */
export function isEmptyDoc(doc: Node): boolean {
  let empty = true;
  doc.descendants((n) => { if ((n.isText && n.text!.trim()) || n.type.name === 'mention' || n.type.name === 'emoji') empty = false; return empty; });
  return empty;
}
