import { describe, expect, it } from 'vitest';
import { placePopover } from '../src/pages/app/MessageList';

const anchor = (top: number, left = 100) => ({ top, bottom: top + 24, left, right: left + 24 });

describe('placePopover', () => {
  it('opens below when there is room', () => {
    expect(placePopover(anchor(100), 280, 210, 1200, 800)).toEqual({ top: 130, left: 100 });
  });
  it('flips above when the anchor is near the bottom (composer)', () => {
    const p = placePopover(anchor(740), 280, 210, 1200, 800);
    expect(p.top).toBe(740 - 6 - 210);
    expect(p.top + 210).toBeLessThanOrEqual(740);
  });
  it('stays inside the viewport when neither side fits', () => {
    const p = placePopover(anchor(150), 280, 400, 1200, 500);
    expect(p.top).toBeGreaterThanOrEqual(8);
    expect(p.top + 400).toBeLessThanOrEqual(500 - 8);
  });
  it('aligns to the anchor end and clamps horizontally', () => {
    expect(placePopover(anchor(100, 1180), 280, 210, 1200, 800, true).left).toBe(1200 - 8 - 280);
    expect(placePopover(anchor(100, 0), 280, 210, 1200, 800, true).left).toBe(8);
  });
});
