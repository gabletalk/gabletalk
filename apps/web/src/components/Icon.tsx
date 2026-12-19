import { ICONS, type IconName } from './icons.generated';

export type { IconName };

/**
 * A Remix Icon (see scripts/gen-icons.mjs). Decorative by default (aria-hidden); pass `label` when the
 * icon is the only content of an element and has no other accessible name.
 * `fill` picks the solid variant, used for the active / selected state of navigation items.
 */
export function Icon({ name, size = 16, fill = false, label, className }: { name: IconName; size?: number; fill?: boolean; label?: string; className?: string }) {
  const icon: { line: readonly string[]; fill?: readonly string[] } = ICONS[name];
  const d = (fill && icon.fill) || icon.line;
  return (
    <svg
      className={className ? `icon ${className}` : 'icon'} width={size} height={size} viewBox="0 0 24 24" fill="currentColor" focusable="false"
      {...(label ? { role: 'img', 'aria-label': label } : { 'aria-hidden': true })}
    >
      {d.map((p) => <path key={p} d={p} />)}
    </svg>
  );
}
