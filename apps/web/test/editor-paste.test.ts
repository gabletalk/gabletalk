import { DOMParser } from 'prosemirror-model';
import { describe, expect, it } from 'vitest';
import { toMarkdown } from '../src/lib/editor/markdown';
import { schema } from '../src/lib/editor/schema';

// What ProseMirror does with pasted HTML: parse it with the schema's rules. Anything the schema does not know
// is reduced to its text, so pasting from a web page or a word processor cannot bring in unsupported formatting.
const paste = (html: string) => {
  const el = document.createElement('div');
  el.innerHTML = html;
  return DOMParser.fromSchema(schema).parse(el);
};
const nodeTypes = (html: string) => {
  const types = new Set<string>();
  paste(html).descendants((n) => { types.add(n.type.name); n.marks.forEach((m) => types.add(`mark:${m.type.name}`)); });
  return types;
};

describe('pasting rich text', () => {
  it('reduces headings, tables, images, colours and fonts to plain supported content', () => {
    const html = `
      <h1 style="color:red">Title</h1>
      <p><span style="font-family:Comic Sans;color:#f00;background:yellow;font-size:40px">styled</span> <u>under</u> <sup>sup</sup></p>
      <table><tr><td>cell 1</td><td>cell 2</td></tr></table>
      <img src="https://example.com/a.png" alt="pic">
      <hr>
      <p><b>bold</b> <i>it</i> <s>gone</s> <code>x</code></p>`;
    const types = nodeTypes(html);
    for (const t of types) expect(['doc', 'paragraph', 'text', 'mark:strong', 'mark:em', 'mark:strike', 'mark:code', 'hard_break']).toContain(t);
    const md = toMarkdown(paste(html));
    for (const word of ['Title', 'styled', 'under', 'cell 1', 'cell 2', 'bold']) expect(md).toContain(word);
    expect(md).not.toMatch(/<|style=|color|png|#/);
    expect(md).toContain('**bold**');
  });

  it('drops scripts, frames, event handlers and unsafe links', () => {
    const html = `<p>a<script>alert(1)</script><iframe src="https://x"></iframe><img src=x onerror="alert(1)">
      <a href="javascript:alert(1)">js</a> <a href="data:text/html,x">data</a> <a href="https://example.com" onclick="alert(1)">ok</a></p>`;
    const doc = paste(html);
    const links: string[] = [];
    doc.descendants((n) => { n.marks.filter((m) => m.type.name === 'link').forEach((m) => links.push(m.attrs.href)); });
    expect(links).toEqual(['https://example.com']);
    const md = toMarkdown(doc);
    expect(md).not.toMatch(/alert|script|iframe|javascript|data:/);
    expect(md).toContain('[ok](https://example.com)');
  });

  it('keeps the supported block formats', () => {
    const types = nodeTypes('<ul><li>one</li></ul><ol start="3"><li>three</li></ol><blockquote><p>q</p></blockquote><pre>code</pre>');
    for (const t of ['bullet_list', 'ordered_list', 'list_item', 'blockquote', 'code_block']) expect(types).toContain(t);
  });

  it('a pasted mention keeps only a valid kind and needs a user id', () => {
    const types = nodeTypes('<p><span data-mention="admin">@root</span> <span data-mention="user">@nobody</span> <span data-mention="user" data-user-id="u1">@Ann</span></p>');
    expect(types).toContain('mention');
    const md = toMarkdown(paste('<p><span data-mention="admin">@root</span> <span data-mention="user">@nobody</span></p>'));
    expect(md).not.toContain('mention:');
  });
});
