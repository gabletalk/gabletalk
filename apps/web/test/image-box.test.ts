import { describe, expect, it } from 'vitest';
import { imageBox } from '../src/pages/app/files';

// The image box must have its final size before the image loads; otherwise a new message
// grows after the list has scrolled to the bottom and the latest message is cut off.
describe('imageBox', () => {
  it('reserves the scaled size (max 360 wide, 240 tall)', () => {
    expect(imageBox({ width: 1200, height: 800 })).toMatchObject({ inlineSize: 360, aspectRatio: '1200 / 800' });
    expect(imageBox({ width: 800, height: 1600 })).toMatchObject({ inlineSize: 120 });
    expect(imageBox({ width: 100, height: 50 })).toMatchObject({ inlineSize: 100 });
    expect(imageBox({ width: 1, height: 1 })).toMatchObject({ inlineSize: 48 }); // tiny images stay visible and clickable
  });
  it('falls back to a placeholder size when dimensions are unknown', () => {
    expect(imageBox({ width: null, height: null })).toEqual({ minBlockSize: 80, minInlineSize: 120 });
  });
});
