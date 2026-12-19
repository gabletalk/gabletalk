import { useLayoutEffect, useRef, useState } from 'react';
import { useLocale } from '../../i18n';

export type DayPoint = { date: string; value: number };

const H = 180;
const PAD_L = 34;
const PAD_B = 22;
const PAD_T = 8;

/** Parse "YYYY-MM-DD" as a calendar day (no time zone shift). */
export function parseDay(s: string): Date {
  const [y, m, d] = s.split('-').map(Number);
  return new Date(y, m - 1, d);
}

/** A rounded axis maximum with 3 even steps (0 → 3 when everything is 0). */
export function niceMax(max: number): number {
  if (max <= 3) return 3;
  const step = max / 3;
  const mag = 10 ** Math.floor(Math.log10(step));
  const nice = [1, 1.5, 2, 2.5, 3, 5, 10].find((f) => f * mag >= step)! * mag;
  return nice * 3;
}

/**
 * Single-series daily bar chart: one axis, recessive grid, rounded bar tops on a shared
 * baseline, hover tooltip per bar, and a visually hidden table for screen readers.
 */
export function DailyChart({ title, points }: { title: string; points: DayPoint[] }) {
  const locale = useLocale();
  const [hover, setHover] = useState<number | null>(null);
  // draw in real pixels so text and bar radii are never stretched
  const plotRef = useRef<HTMLDivElement>(null);
  const [W, setW] = useState(520);
  useLayoutEffect(() => {
    const el = plotRef.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setW(Math.max(200, Math.round(el.clientWidth))));
    ro.observe(el);
    setW(Math.max(200, Math.round(el.clientWidth)));
    return () => ro.disconnect();
  }, []);
  const nf = new Intl.NumberFormat(locale);
  const compact = new Intl.NumberFormat(locale, { notation: 'compact' });
  const many = points.length > 10;
  const dayFmt = new Intl.DateTimeFormat(locale, many ? { month: 'numeric', day: 'numeric' } : { weekday: 'short' });
  const fullFmt = new Intl.DateTimeFormat(locale, { weekday: 'short', month: 'short', day: 'numeric' });
  const max = niceMax(Math.max(0, ...points.map((p) => p.value)));
  const plotW = W - PAD_L;
  const plotH = H - PAD_T - PAD_B;
  const slot = plotW / Math.max(1, points.length);
  const gap = Math.max(2, slot * (many ? 0.25 : 0.4));
  const bw = slot - gap;
  const y = (v: number) => PAD_T + plotH - (v / max) * plotH;
  const labelEvery = many ? 5 : 1;
  const hp = hover === null ? null : points[hover];
  return (
    <figure className="chart">
      <figcaption>{title}</figcaption>
      <div className="chart-plot" ref={plotRef} onMouseLeave={() => setHover(null)}>
        <svg viewBox={`0 0 ${W} ${H}`} width={W} height={H} role="img" aria-label={title}>
          {[0, 1, 2, 3].map((k) => {
            const v = (max / 3) * k;
            return (
              <g key={k}>
                <line x1={PAD_L} x2={W} y1={y(v)} y2={y(v)} className={k === 0 ? 'base' : 'grid'} />
                <text x={PAD_L - 6} y={y(v) + 3.5} textAnchor="end" className="tick">{compact.format(v)}</text>
              </g>
            );
          })}
          {points.map((p, i) => {
            const x = PAD_L + i * slot + gap / 2;
            const h = Math.max(0, y(0) - y(p.value));
            const r = Math.min(4, bw / 2, h);
            // rounded top, square base on the axis
            const d = h <= 0 ? '' : `M${x},${y(0)}V${y(p.value) + r}Q${x},${y(p.value)} ${x + r},${y(p.value)}H${x + bw - r}Q${x + bw},${y(p.value)} ${x + bw},${y(p.value) + r}V${y(0)}Z`;
            return (
              <g key={p.date}>
                {d && <path d={d} className={`bar${hover === i ? ' on' : ''}`} />}
                <rect x={PAD_L + i * slot} y={PAD_T} width={slot} height={plotH} className="hit" onMouseEnter={() => setHover(i)} />
                {i % labelEvery === (points.length - 1) % labelEvery && (
                  <text x={x + bw / 2} y={H - 6} textAnchor="middle" className="tick">{dayFmt.format(parseDay(p.date))}</text>
                )}
              </g>
            );
          })}
        </svg>
        {hp && hover !== null && (
          <div className="chart-tip" style={{ insetInlineStart: `${((PAD_L + hover * slot + slot / 2) / W) * 100}%` }}>
            <span>{fullFmt.format(parseDay(hp.date))}</span><b>{nf.format(hp.value)}</b>
          </div>
        )}
      </div>
      <table className="sr-only">
        <caption>{title}</caption>
        <tbody>{points.map((p) => <tr key={p.date}><th scope="row">{fullFmt.format(parseDay(p.date))}</th><td>{nf.format(p.value)}</td></tr>)}</tbody>
      </table>
    </figure>
  );
}
