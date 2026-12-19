import { describe, expect, it } from 'vitest';
import { detectSuggest } from '../src/pages/app/Composer';

describe('detectSuggest', () => {
  it('opens mentions after spaces, punctuation and Chinese text, but not inside email addresses', () => {
    expect(detectSuggest('hi @an', 6)).toEqual({ kind: 'mention', query: 'an', start: 3 });
    expect(detectSuggest('@', 1)).toEqual({ kind: 'mention', query: '', start: 0 });
    expect(detectSuggest('好了，@Pri', 7)).toEqual({ kind: 'mention', query: 'Pri', start: 3 });
    expect(detectSuggest('请@林', 3)).toEqual({ kind: 'mention', query: '林', start: 1 });
    expect(detectSuggest('(@an', 4)).toEqual({ kind: 'mention', query: 'an', start: 1 });
    expect(detectSuggest('mail@an', 7)).toBeNull();
    expect(detectSuggest('ann.lee@ex', 10)).toBeNull();
    expect(detectSuggest('a_b+c-d@ex', 10)).toBeNull();
  });
});
