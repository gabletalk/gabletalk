import { EditorState, TextSelection } from 'prosemirror-state';
import { EditorView } from 'prosemirror-view';
import { describe, expect, it } from 'vitest';
import { blockActive, editorPlugins, linkRange, setLink, toggleCodeBlock, toggleList, toggleQuote } from '../src/lib/editor/commands';
import { fromMarkdown, toMarkdown } from '../src/lib/editor/markdown';
import { schema } from '../src/lib/editor/schema';
import { setEmojiSources } from '../src/lib/editor/emoji';

const N = schema.nodes;
const plugins = editorPlugins({ sendOnEnter: () => true, send: () => true, editLast: () => false });

/** State from Markdown with the selection over [from, to] counted in characters of the whole text (lines joined by \n). */
function stateOf(md: string, from = 0, to = from) {
  const doc = fromMarkdown(md);
  // Map a character offset in the text (lines joined by \n) to a document position.
  const starts: Array<[number, number, number]> = []; // [text offset, doc pos, length]
  let seen = 0;
  doc.descendants((node, p) => {
    if (!node.isTextblock) return true;
    starts.push([seen, p + 1, node.content.size]);
    seen += node.content.size + 1;
    return false;
  });
  const pos = (n: number) => { const s = starts.find(([o, , l]) => n <= o + l) ?? starts[starts.length - 1]; return s[1] + Math.min(n - s[0], s[2]); };
  return EditorState.create({ doc, plugins, selection: TextSelection.create(doc, pos(from), pos(to)) });
}
const apply = (s: EditorState, cmd: (s: EditorState, d: (tr: import('prosemirror-state').Transaction) => void) => boolean) => {
  let next = s;
  expect(cmd(s, (tr) => { next = s.apply(tr); })).toBe(true);
  return next;
};
const md = (s: EditorState) => toMarkdown(s.doc);

describe('list and quote commands', () => {
  it('numbers every selected line, and toggles back', () => {
    const s = apply(stateOf('a\nb', 0, 3), toggleList(N.ordered_list));
    expect(md(s)).toBe('1. a\n2. b');
    expect(blockActive(s, N.ordered_list)).toBe(true);
    expect(md(apply(s, toggleList(N.ordered_list)))).toBe('a\nb');
  });
  it('switches list style instead of nesting', () => {
    const s = apply(stateOf('- a\n- b', 0), toggleList(N.ordered_list));
    expect(md(s)).toBe('1. a\n2. b');
  });
  it('quotes and unquotes', () => {
    const s = apply(stateOf('hi'), toggleQuote);
    expect(md(s)).toBe('> hi');
    expect(md(apply(s, toggleQuote))).toBe('hi');
  });
  it('makes one code block from several lines', () => {
    const s = apply(stateOf('x = 1\ny = 2', 0, 11), toggleCodeBlock);
    expect(md(s)).toBe('```\nx = 1\ny = 2\n```');
    expect(md(apply(s, toggleCodeBlock))).toBe('x = 1\ny = 2');
  });
});

describe('links', () => {
  it('links the selection', () => {
    const s = apply(stateOf('see docs', 4, 8), setLink('https://example.com'));
    expect(md(s)).toBe('see [docs](https://example.com)');
  });
  it('finds, changes and removes the link under the caret', () => {
    const s = stateOf('see [docs](https://a.com) now', 6);
    expect(linkRange(s)?.href).toBe('https://a.com');
    expect(md(apply(s, setLink('https://b.com')))).toBe('see [docs](https://b.com) now');
    expect(md(apply(s, setLink('')))).toBe('see docs now');
  });
});

describe('typing Markdown', () => {
  function type(text: string) {
    const view = new EditorView(document.createElement('div'), { state: EditorState.create({ doc: fromMarkdown(''), plugins }) });
    for (const ch of text) {
      const { from, to } = view.state.selection;
      const handled = view.someProp('handleTextInput', (f) => f(view, from, to, ch, () => view.state.tr.insertText(ch, from, to)));
      if (!handled) view.dispatch(view.state.tr.insertText(ch, from, to));
    }
    const out = toMarkdown(view.state.doc);
    view.destroy();
    return out;
  }
  it.each([
    ['**bold** ', '**bold**'],
    ['*it* ', '*it*'],
    ['~~old~~ ', '~~old~~'],
    ['`x` ', '`x`'],
    ['- item', '- item'],
    ['1. first', '1. first'],
    ['> said', '> said'],
    ['snake_case_name', 'snake_case_name'],
  ])('%j becomes %j', (typed, out) => expect(type(typed)).toBe(out));
});

describe('custom emoji in the composer (M14-02)', () => {
  const src = { shipit: '/api/v1/emoji/shipit/image?v=1', party_parrot: '/api/v1/emoji/party_parrot/image?v=2' };
  function typed(text: string) {
    const view = new EditorView(document.createElement('div'), { state: EditorState.create({ doc: fromMarkdown(''), plugins }) });
    for (const ch of text) {
      const { from, to } = view.state.selection;
      const handled = view.someProp('handleTextInput', (f) => f(view, from, to, ch, () => view.state.tr.insertText(ch, from, to)));
      if (!handled) view.dispatch(view.state.tr.insertText(ch, from, to));
    }
    const imgs = view.dom.querySelectorAll('img.cemoji').length;
    const out = toMarkdown(view.state.doc);
    view.destroy();
    return { out, imgs };
  }
  it('typing the closing colon of an existing emoji shows its image and still sends :name:', () => {
    setEmojiSources(src);
    expect(typed('ship :shipit: now')).toEqual({ out: 'ship :shipit: now', imgs: 1 });
    expect(typed(':party_parrot:')).toEqual({ out: ':party_parrot:', imgs: 1 });
    expect(typed('at 10:30: ok :nope:')).toEqual({ out: 'at 10:30: ok :nope:', imgs: 0 });
    expect(typed('`:shipit:` ')).toEqual({ out: '`:shipit:`', imgs: 0 });
    setEmojiSources({});
    expect(typed(':shipit:').imgs).toBe(0);
  });
  it('drafts and edited messages load their emoji as images, outside code only', () => {
    setEmojiSources(src);
    const doc = fromMarkdown('a :shipit: b `:shipit:` **:party\\_parrot:**');
    const names: string[] = [];
    doc.descendants((n) => { if (n.type === N.emoji) names.push(n.attrs.name); });
    expect(names).toEqual(['shipit', 'party_parrot']);
    expect(toMarkdown(doc)).toBe('a :shipit: b `:shipit:` **:party_parrot:**');
    setEmojiSources({});
  });
});
