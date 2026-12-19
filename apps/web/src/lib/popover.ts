// Placement for popovers rendered at the top level (position: fixed), so no scrolling
// container can clip them.

export const POP_GAP = 6;
export const POP_MARGIN = 8;

/** Place a popover of size w×h next to anchor rect a inside a vw×vh viewport:
 *  below if it fits, otherwise above, otherwise wherever there is more room;
 *  right-aligned to the anchor when `alignEnd`, then clamped horizontally. */
export function placePopover(a: { top: number; bottom: number; left: number; right: number }, w: number, h: number, vw: number, vh: number, alignEnd = false) {
  const below = vh - a.bottom - POP_GAP - POP_MARGIN;
  const above = a.top - POP_GAP - POP_MARGIN;
  const up = h > below && (h <= above || above > below);
  let top = up ? a.top - POP_GAP - h : a.bottom + POP_GAP;
  top = Math.max(POP_MARGIN, Math.min(top, vh - POP_MARGIN - h));
  let left = alignEnd ? a.right - w : a.left;
  left = Math.max(POP_MARGIN, Math.min(left, vw - POP_MARGIN - w));
  return { top, left };
}
