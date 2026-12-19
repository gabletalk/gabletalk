import { type Message, linkPreviewsOf } from '@app/client-sdk';
import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { LinkPreviews } from '../src/pages/app/LinkPreviews';

const withMeta = (meta: unknown) => ({ meta }) as Pick<Message, 'meta'>;

describe('link previews', () => {
  it('shows site, linked title and description as plain text', () => {
    render(<LinkPreviews m={withMeta({ link_previews: [
      { url: 'https://example.com/a', title: 'Page <b>A</b>', description: 'About A', site_name: 'Example' },
      { url: 'https://example.org/b', title: '', description: '', site_name: '' },
    ] })} />);
    const cards = screen.getAllByTestId('link-preview');
    expect(cards).toHaveLength(2);
    const a = screen.getByRole('link', { name: 'Page <b>A</b>' });
    expect(a.getAttribute('href')).toBe('https://example.com/a');
    expect(a.getAttribute('rel')).toContain('noopener');
    expect(a.getAttribute('target')).toBe('_blank');
    expect(screen.getByText('Example')).toBeTruthy();
    expect(screen.getByText('About A')).toBeTruthy();
    expect(cards[0].querySelector('b')).toBeNull(); // never rendered as HTML
    expect(screen.getByRole('link', { name: 'https://example.org/b' })).toBeTruthy(); // no title: the URL
  });

  it('ignores missing, malformed and non-http entries', () => {
    expect(linkPreviewsOf(withMeta({}))).toEqual([]);
    expect(linkPreviewsOf(withMeta(null))).toEqual([]);
    expect(linkPreviewsOf(withMeta({ link_previews: 'x' }))).toEqual([]);
    expect(linkPreviewsOf(withMeta({ link_previews: [
      { url: 'javascript:alert(1)', title: 't', description: '', site_name: '' },
      { url: 'https://ok.example', title: 1, description: '', site_name: '' },
      null,
    ] }))).toEqual([]);
    const { container } = render(<LinkPreviews m={withMeta({})} />);
    expect(container.innerHTML).toBe('');
  });
});
