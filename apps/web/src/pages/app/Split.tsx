import type { ReactNode } from 'react';
import { EmptyState } from '../../components/ui';

/**
 * A list pane beside an open conversation (DMs, mentions). Wide screens show both; below 1024px only
 * one: the list when nothing is open, otherwise the conversation (which brings its own back button).
 */
export function SplitLayout(p: {
  label: string;
  /** a wider list pane, for search with its filters */
  wide?: boolean;
  title: string;
  actions?: ReactNode;
  toolbar?: ReactNode;
  children: ReactNode;
  open: ReactNode | null;
  empty: { icon: ReactNode; title: string; text?: string; action?: ReactNode };
}) {
  return (
    <div className={`split ${p.wide ? 'wide' : ''} ${p.open ? 'has-open' : ''}`}>
      <section className="split-list" aria-label={p.label}>
        <header className="chead"><h1>{p.title}</h1><span className="grow" />{p.actions}</header>
        {p.toolbar && <div className="split-find">{p.toolbar}</div>}
        <div className="split-scroll">{p.children}</div>
      </section>
      <div className="split-open">
        {p.open ?? <div className="center split-empty"><EmptyState {...p.empty} /></div>}
      </div>
    </div>
  );
}
