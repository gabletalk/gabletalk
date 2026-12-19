/**
 * Empty-state illustrations (DESIGN_SYSTEM §6): original line drawings made for this project,
 * coloured only with theme tokens so they follow light / dark and the buyer's brand colour.
 * Sources are recorded in branding/SOURCES.md.
 */
export type IllustrationName = 'search' | 'done' | 'offline' | 'empty';

const line = { fill: 'none', stroke: 'var(--text-mute)', strokeWidth: 2, strokeLinecap: 'round', strokeLinejoin: 'round' } as const;
const card = { fill: 'var(--surface)', stroke: 'var(--text-mute)', strokeWidth: 2, strokeLinejoin: 'round' } as const;
const soft = { fill: 'var(--brand-soft)' } as const;
const accent = { fill: 'none', stroke: 'var(--brand)', strokeWidth: 2.5, strokeLinecap: 'round', strokeLinejoin: 'round' } as const;

function Drawing({ name }: { name: IllustrationName }) {
  switch (name) {
    case 'search': // a page of text under a magnifier
      return (
        <>
          <ellipse cx="80" cy="108" rx="52" ry="6" {...soft} />
          <rect x="34" y="18" width="70" height="84" rx="8" {...card} />
          <path d="M46 36h46M46 50h38M46 64h42M46 78h24" {...line} />
          <circle cx="104" cy="74" r="20" {...accent} fill="var(--bg)" />
          <path d="M96 70a9 9 0 0 1 9-7" {...accent} strokeWidth={2} />
          <path d="M118 89l14 14" {...accent} strokeWidth={5} />
        </>
      );
    case 'done': // two cards, the front one ticked off
      return (
        <>
          <ellipse cx="80" cy="108" rx="52" ry="6" {...soft} />
          <rect x="48" y="16" width="76" height="56" rx="8" {...card} fill="var(--surface-2)" />
          <rect x="34" y="34" width="84" height="64" rx="8" {...card} />
          <path d="M48 54h36M48 68h26M48 82h32" {...line} />
          <circle cx="100" cy="72" r="14" {...soft} />
          <path d="M93 72l5 5 9-10" {...accent} />
        </>
      );
    case 'offline': // a cloud with a line struck through it
      return (
        <>
          <ellipse cx="80" cy="108" rx="52" ry="6" {...soft} />
          <path d="M52 88a20 20 0 0 1-3-39.8A28 28 0 0 1 102 40a22 22 0 0 1 10 48z" {...card} />
          <path d="M54 30l56 66" stroke="var(--bg)" strokeWidth={9} strokeLinecap="round" />
          <path d="M54 30l56 66" {...accent} />
        </>
      );
    case 'empty': // an open box with nothing in it
      return (
        <>
          <ellipse cx="80" cy="108" rx="52" ry="6" {...soft} />
          <path d="M36 52l44-14 44 14v40l-44 14-44-14z" {...card} />
          <path d="M36 52l44 14 44-14M80 66v40" {...line} />
          <path d="M36 52l-10 16 44 14 10-16M124 52l10 16-44 14-10-16" {...card} fill="var(--surface-2)" />
          <path d="M80 18v10M64 24l5 7M96 24l-5 7" {...accent} />
        </>
      );
  }
}

export function Illustration({ name, size = 160 }: { name: IllustrationName; size?: number }) {
  return (
    <svg className="illustration" width={size} height={size * 0.75} viewBox="0 0 160 120" aria-hidden="true" focusable="false" data-illustration={name}>
      <Drawing name={name} />
    </svg>
  );
}
