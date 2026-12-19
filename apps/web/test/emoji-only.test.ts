import { describe, expect, it } from 'vitest';
import { isEmojiOnly } from '../src/lib/emoji';

describe('isEmojiOnly (large emoji messages)', () => {
  it.each(['👍', ' 😐 ', '👍🎉', '👨‍👩‍👧 ❤️ 🇨🇳'])('%j is shown large', (t) => expect(isEmojiOnly(t)).toBe(true));
  it.each(['', 'ok 👍', '👍👍👍👍', '123', '#', '在吗'])('%j is normal text', (t) => expect(isEmojiOnly(t)).toBe(false));
});
