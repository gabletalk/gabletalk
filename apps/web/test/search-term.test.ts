import { describe, expect, it } from 'vitest';
import { searchable } from '../src/pages/app/Lists';

describe('searchable', () => {
  it('needs 2 characters, or 1 Chinese, Japanese or Korean character', () => {
    expect(searchable('')).toBe(false);
    expect(searchable(' a ')).toBe(false);
    expect(searchable('1')).toBe(false);
    expect(searchable('ab')).toBe(true);
    expect(searchable(' 单 ')).toBe(true);
    expect(searchable('か')).toBe(true);
    expect(searchable('한')).toBe(true);
  });
});
