import type { Message } from '@app/client-sdk';
import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { renderMarkdown } from '../src/lib/markdown';
import { MessageBody } from '../src/pages/app/MessageList';

const msg = (body: string) => ({ id: 'x', body } as Message);

describe('mentions and markdown', () => {
  it('highlights a mention of me differently from others', () => {
    render(<><MessageBody m={msg('hi [@Me](mention:user:u-me) and [@Bob](mention:user:u-bob)')} selfId="u-me" /></>);
    const me = screen.getByText('@Me');
    const bob = screen.getByText('@Bob');
    expect(me).toHaveClass('mention', 'mention-me');
    expect(bob).toHaveClass('mention');
    expect(bob).not.toHaveClass('mention-me');
  });
  it('treats @channel and @here as highlighted for everyone', () => {
    const html = renderMarkdown('[@channel](mention:channel) [@here](mention:here)', { selfId: 'u-me' });
    expect(html.match(/mention-me/g)).toHaveLength(2);
  });
  it('does not render raw HTML or unsafe links', () => {
    const html = renderMarkdown('<img src=x onerror=alert(1)> [click](javascript:alert(1)) <script>1</script>');
    expect(html).not.toMatch(/<img|<script|href="javascript:/i);
  });
  it('renders code blocks and links safely', () => {
    const html = renderMarkdown('```js\nconst a = 1;\n```\n[site](https://example.com)');
    expect(html).toContain('<code');
    expect(html).toMatch(/href="https:\/\/example.com"/);
    expect(html).toMatch(/rel="[^"]*noopener/);
  });
});
