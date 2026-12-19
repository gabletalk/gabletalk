import { describe, expect, it } from 'vitest';
import { fromMarkdown, isEmptyDoc, toMarkdown } from '../src/lib/editor/markdown';
import { schema } from '../src/lib/editor/schema';

const rt = (md: string) => toMarkdown(fromMarkdown(md));

describe('editor Markdown round trip', () => {
  it.each([
    'plain text',
    '**bold** *italic* ~~gone~~ `code`',
    'line one\nline two',
    'para one\n\npara two',
    '- a\n- b',
    '1. a\n2. b',
    '> quoted\n> more',
    '```\nconst x = 1;\n```',
    '```go\nfunc main() {}\n```',
    'hi [@Bob Chen](mention:user:u-1) and [@here](mention:here)',
    '[docs](https://example.com)',
    'snake_case and [WIP] and ~5 min',
    '> quoted\n\nthanks [@Bob](mention:user:u-1) see [docs](https://example.com)',
  ])('keeps %j', (md) => expect(rt(md)).toBe(md));

  it('turns typed lines into one paragraph each', () => {
    const doc = fromMarkdown('a\nb\n\nc');
    expect(doc.childCount).toBe(4);
    expect(doc.child(2).content.size).toBe(0);
  });

  it('parses mentions into atoms', () => {
    const doc = fromMarkdown('[@Bob](mention:user:u-1)');
    const m = doc.firstChild!.firstChild!;
    expect(m.type.name).toBe('mention');
    expect(m.attrs).toEqual({ kind: 'user', id: 'u-1', name: 'Bob' });
  });

  it('escapes only text that would become formatting', () => {
    const doc = schema.node('doc', null, [
      schema.node('paragraph', null, [schema.text('2 * 3 = 6, _x_ and [a](b)')]),
      schema.node('paragraph', null, [schema.text('- not a list')]),
      schema.node('paragraph', null, [schema.text('1. not numbered')]),
    ]);
    const md = toMarkdown(doc);
    expect(md).toBe('2 \\* 3 = 6, \\_x\\_ and \\[a](b)\n\\- not a list\n1\\. not numbered');
    expect(rt(md)).toBe(md);
  });

  it('never throws on odd input', () => {
    expect(() => fromMarkdown('---\n# title\n<b>x</b>\n| a | b |')).not.toThrow();
  });

  it('knows when there is nothing to send', () => {
    expect(isEmptyDoc(fromMarkdown(''))).toBe(true);
    expect(isEmptyDoc(fromMarkdown('\n\n'))).toBe(true);
    expect(isEmptyDoc(fromMarkdown('[@Bob](mention:user:u-1)'))).toBe(false);
  });
});

describe('previews of composer output', () => {
  it('drops the escaping backslashes', async () => {
    const { plainText } = await import('../src/lib/markdown');
    expect(plainText('2 \\* 3 and \\[WIP] by [@Bob](mention:user:1)')).toBe('2 3 and [WIP] by @Bob');
  });
});
