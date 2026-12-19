import { baseKeymap, chainCommands, exitCode, liftEmptyBlock, newlineInCode, setBlockType, splitBlock, toggleMark, wrapIn, lift } from 'prosemirror-commands';
import { history, redo, undo } from 'prosemirror-history';
import { InputRule, inputRules, textblockTypeInputRule, undoInputRule, wrappingInputRule } from 'prosemirror-inputrules';
import { keymap } from 'prosemirror-keymap';
import type { MarkType, NodeType } from 'prosemirror-model';
import { type Command, type EditorState, type Plugin, TextSelection } from 'prosemirror-state';
import { liftListItem, splitListItem, wrapInList } from 'prosemirror-schema-list';
import { schema } from './schema';
import { emojiSrc } from './emoji';

const N = schema.nodes;
const M = schema.marks;

// ---- state queries (toolbar highlighting) ----

export function markActive(state: EditorState, type: MarkType): boolean {
  const { from, $from, to, empty } = state.selection;
  if (empty) return !!type.isInSet(state.storedMarks || $from.marks());
  return state.doc.rangeHasMark(from, to, type);
}

/** The innermost ancestor of the selection start that has one of the given types. */
function ancestor(state: EditorState, ...types: NodeType[]) {
  const { $from } = state.selection;
  for (let d = $from.depth; d > 0; d--) if (types.includes($from.node(d).type)) return { node: $from.node(d), pos: $from.before(d), depth: d };
  return null;
}

export function blockActive(state: EditorState, type: NodeType): boolean {
  if (type === N.code_block) return state.selection.$from.parent.type === type;
  if (type === N.blockquote) return !!ancestor(state, type);
  return ancestor(state, N.bullet_list, N.ordered_list)?.node.type === type;
}

// ---- toolbar / shortcut commands ----

export const toggleList = (type: NodeType): Command => (state, dispatch) => {
  const list = ancestor(state, N.bullet_list, N.ordered_list);
  if (list?.node.type === type) return liftListItem(N.list_item)(state, dispatch);
  // Switch bullet ↔ numbered in place instead of nesting one list in the other.
  if (list) { dispatch?.(state.tr.setNodeMarkup(list.pos, type, type === N.ordered_list ? { order: 1, tight: true } : { tight: true })); return true; }
  return wrapInList(type)(state, dispatch);
};

export const toggleQuote: Command = (state, dispatch) => (blockActive(state, N.blockquote) ? lift(state, dispatch) : wrapIn(N.blockquote)(state, dispatch));

/** Code block on/off. Several selected lines become one block, one line of code each. */
export const toggleCodeBlock: Command = (state, dispatch) => {
  if (blockActive(state, N.code_block)) {
    // Each line of code goes back to being its own line of text.
    const { $from } = state.selection;
    if (dispatch) {
      const block = $from.parent; const start = $from.before();
      const paras = block.textContent.split('\n').map((l) => N.paragraph.create(null, l ? schema.text(l) : null));
      const tr = state.tr.replaceWith(start, start + block.nodeSize, paras);
      dispatch(tr.setSelection(TextSelection.near(tr.doc.resolve(start + 1))).scrollIntoView());
    }
    return true;
  }
  const { $from, $to } = state.selection;
  const range = $from.blockRange($to);
  if (!range) return false;
  const kids: string[] = [];
  let plain = true;
  for (let i = range.startIndex; i < range.endIndex; i++) {
    const c = range.parent.child(i);
    if (c.type !== N.paragraph) plain = false; else kids.push(c.textContent);
  }
  if (!plain || kids.length < 2) return setBlockType(N.code_block)(state, dispatch);
  if (dispatch) {
    const block = N.code_block.create(null, schema.text(kids.join('\n') || ' '));
    const tr = state.tr.replaceWith(range.start, range.end, block);
    dispatch(tr.setSelection(TextSelection.create(tr.doc, range.start + 1, range.start + block.nodeSize - 1)).scrollIntoView());
  }
  return true;
};

/** Adds, changes or (with an empty href) removes a link on the selection; inserts the URL itself when nothing is selected. */
export const setLink = (href: string): Command => (state, dispatch) => {
  const { from, to, empty } = state.selection;
  if (!dispatch) return true;
  const tr = state.tr;
  if (!href) {
    const r = linkRange(state);
    if (r) tr.removeMark(r.from, r.to, M.link);
    dispatch(tr);
    return true;
  }
  const mark = M.link.create({ href });
  const r = empty ? linkRange(state) : null;
  if (r) tr.removeMark(r.from, r.to, M.link).addMark(r.from, r.to, mark);
  else if (empty) tr.insert(from, schema.text(href, [mark]));
  else tr.addMark(from, to, mark);
  dispatch(tr.scrollIntoView());
  return true;
};

/** The extent of the link under the caret (or around the selection start). */
export function linkRange(state: EditorState): { from: number; to: number; href: string } | null {
  const { $from } = state.selection;
  const base = $from.start();
  const at = $from.parentOffset;
  // Merge neighbouring pieces carrying the same link into runs, then pick the run around the caret.
  const runs: Array<{ from: number; to: number; href: string }> = [];
  $from.parent.forEach((child, offset) => {
    const mark = M.link.isInSet(child.marks);
    if (!mark) return;
    const last = runs[runs.length - 1];
    if (last && last.to === offset && last.href === mark.attrs.href) last.to = offset + child.nodeSize;
    else runs.push({ from: offset, to: offset + child.nodeSize, href: mark.attrs.href });
  });
  const r = runs.find((x) => x.from <= at && at <= x.to);
  return r ? { from: base + r.from, to: base + r.to, href: r.href } : null;
}

// ---- input rules: type Markdown, get formatting ----

/** `**text**` style rule: m[1] is the whole delimited run, m[2] its content. */
function markRule(re: RegExp, type: MarkType) {
  return new InputRule(re, (state, m, start, end) => {
    const inner = m[2];
    if (!inner || !inner.trim()) return null;
    const from = start + m[0].length - m[1].length;
    const $from = state.doc.resolve(from);
    if (!$from.parent.type.allowsMarkType(type)) return null;
    const tr = state.tr.replaceWith(from, end, schema.text(inner, type.create().addToSet($from.marks())));
    return tr.removeStoredMark(type);
  });
}

/** Typing the closing ":" of ":name:" turns an existing custom emoji into its image (M14-02). */
const emojiRule = new InputRule(/:([a-z0-9_-]{1,32}):$/, (state, m, start, end) => {
  const $from = state.doc.resolve(start);
  if ($from.parent.type.spec.code || $from.marks().some((x) => x.type === M.code) || !emojiSrc(m[1])) return null;
  // inside an inline code span still being typed ("`:name:"): leave it as text
  if ((($from.parent.textBetween(0, $from.parentOffset, undefined, '\ufffc').match(/`/g) ?? []).length) % 2 === 1) return null;
  return state.tr.replaceWith(start, end, N.emoji.create({ name: m[1] }, null, $from.marks()));
});

// ￼ is a mention (leaf) in the text the rules see: never fold one into a mark.
export const rules = [
  wrappingInputRule(/^\s*([-+*])\s$/, N.bullet_list),
  wrappingInputRule(/^(\d+)\.\s$/, N.ordered_list, (m) => ({ order: Number(m[1]) }), (m, n) => n.childCount + n.attrs.order === Number(m[1])),
  wrappingInputRule(/^\s*>\s$/, N.blockquote),
  textblockTypeInputRule(/^```$/, N.code_block),
  markRule(/(?:^|[^*])(\*\*([^*￼]+)\*\*)$/, M.strong),
  markRule(/(?:^|[^*])(\*([^*\s￼](?:[^*￼]*[^*\s￼])?)\*)$/, M.em),
  markRule(/(?:^|[\s(])(_([^_\s￼](?:[^_￼]*[^_\s￼])?)_)$/, M.em),
  markRule(/(?:^|[^~])(~~([^~￼]+)~~)$/, M.strike),
  markRule(/(?:^|[^`])(`([^`￼]+)`)$/, M.code),
  emojiRule,
];

// ---- keys ----

/** Backspace at the start of a list item or quote steps out of it, as in other editors. */
const liftAtStart: Command = (state, dispatch) => {
  const { $cursor } = state.selection as TextSelection;
  if (!$cursor || $cursor.parentOffset > 0) return false;
  if (ancestor(state, N.list_item)) return liftListItem(N.list_item)(state, dispatch);
  if (ancestor(state, N.blockquote)) return lift(state, dispatch);
  return false;
};

/** Shift+Enter on the empty last line of a code block leaves the block. */
const exitCodeOnEmptyLine: Command = (state, dispatch) => {
  const { $head, empty } = state.selection;
  if (!empty || !$head.parent.type.spec.code || $head.parentOffset !== $head.parent.content.size || !$head.parent.textContent.endsWith('\n')) return false;
  if (!dispatch) return true;
  const tr = state.tr.delete($head.pos - 1, $head.pos);
  const after = tr.mapping.map($head.after());
  tr.insert(after, N.paragraph.create());
  dispatch(tr.setSelection(TextSelection.create(tr.doc, after + 1)).scrollIntoView());
  return true;
};

export const newLine = chainCommands(exitCodeOnEmptyLine, newlineInCode, splitListItem(N.list_item), liftEmptyBlock, splitBlock);

export const FORMAT_KEYS: Record<string, Command> = {
  'Mod-b': toggleMark(M.strong),
  'Mod-i': toggleMark(M.em),
  'Mod-Shift-x': toggleMark(M.strike),
  'Mod-Shift-7': toggleList(N.ordered_list),
  'Mod-Shift-8': toggleList(N.bullet_list),
  'Mod-Shift-9': toggleQuote,
};

/** Plugins shared by every composer; `send` handles the send keys (Enter or Mod-Enter per preference). */
export function editorPlugins(o: { sendOnEnter: () => boolean; send: () => boolean; editLast: () => boolean }): Plugin[] {
  const enter: Command = (s, d) => (o.sendOnEnter() ? o.send() : newLine(s, d));
  const modEnter: Command = (s, d) => (o.sendOnEnter() ? exitCode(s, d) || newLine(s, d) : o.send());
  return [
    history(),
    inputRules({ rules }),
    keymap({
      ...FORMAT_KEYS,
      Enter: enter,
      'Shift-Enter': newLine,
      'Mod-Enter': modEnter,
      'Mod-z': undo, 'Mod-Shift-z': redo, 'Mod-y': redo,
      Backspace: chainCommands(undoInputRule, liftAtStart),
      ArrowUp: (s) => (s.doc.textContent === '' && s.doc.childCount === 1 && s.doc.firstChild!.type === N.paragraph ? o.editLast() : false),
    }),
    keymap(baseKeymap),
  ];
}
