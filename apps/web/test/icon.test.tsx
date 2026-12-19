import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Icon } from '../src/components/Icon';
import { ICONS } from '../src/components/icons.generated';

describe('Icon', () => {
  it('is decorative by default', () => {
    const { container } = render(<Icon name="hashtag" size={15} />);
    const svg = container.querySelector('svg')!;
    expect(svg.getAttribute('aria-hidden')).toBe('true');
    expect(svg.getAttribute('width')).toBe('15');
    expect(svg.querySelectorAll('path').length).toBeGreaterThan(0);
  });
  it('gets an accessible name from label', () => {
    const { getByRole } = render(<Icon name="search" label="Search" />);
    expect(getByRole('img', { name: 'Search' })).toBeInTheDocument();
  });
  it('uses the fill variant when asked, and falls back to line when there is none', () => {
    const lock = render(<Icon name="lock-2" fill />).container.querySelector('path')!.getAttribute('d');
    expect(lock).toBe(ICONS['lock-2'].fill![0]);
    const hash = render(<Icon name="hashtag" fill />).container.querySelector('path')!.getAttribute('d');
    expect(hash).toBe(ICONS.hashtag.line[0]);
  });
});
