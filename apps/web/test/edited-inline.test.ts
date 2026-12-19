import { describe, expect, it } from 'vitest';
import { appendInline, renderMarkdown } from '../src/lib/markdown';

const tag = ' <span class="edited">(edited)</span>';

describe('appendInline', () => {
  it('puts the label on the last line of a paragraph', () => {
    expect(appendInline(renderMarkdown('hello'), tag)).toBe(`<p>hello${tag}</p>\n`);
  });
  it('puts the label inside the last list item, not after the list', () => {
    const out = appendInline(renderMarkdown('title\n\n- one\n- two'), tag);
    expect(out).toContain(`<li>two${tag}</li>`);
    expect(out.trimEnd().endsWith('</ul>')).toBe(true);
  });
  it('handles nested lists and quotes', () => {
    expect(appendInline(renderMarkdown('- a\n  - b'), tag)).toContain(`b${tag}</li>`);
    expect(appendInline(renderMarkdown('> quoted'), tag)).toContain(`quoted${tag}</p>`);
  });
  it('falls back to a trailing paragraph after a code block', () => {
    const out = appendInline(renderMarkdown('```\nx\n```'), tag);
    expect(out.endsWith(`<p>${tag}</p>`)).toBe(true);
  });
});
