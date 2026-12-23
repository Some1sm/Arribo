/** The scorecard's values as text. An empty window is not a perfect score: it has no grade. */
import type { Termometre } from '../../../shared/api/analytics';
import { locale } from '../../../shared/i18n/runtime';
import { dec, signedMin } from '../common/text';
import { enough } from '../common/sample';

/** No trips analysed, however the answer is graded, means there is nothing to show or export. */
export const hasNoData = (d: Termometre) => Boolean(d.noData) || d.grade === null || d.grade === undefined || (d.totalTripsAnalyzed || 0) === 0;

export function figures(d: Termometre) {
  const missing = (v: unknown) => v === null || v === undefined;
  const pct = (v: unknown) => (missing(v) ? '—' : `${dec(v)}%`);
  const mins = (v: unknown) => signedMin(v, ' min', { dec: true });
  const champion = d.championLine;
  const worst = d.worstBottleneck;
  return {
    hours: d.timeframeHours || 24,
    grade: enough(d.totalTripsAnalyzed) ? d.grade ?? '—' : '—',
    champion: champion ? champion.code : '—',
    championPct: champion ? pct(champion.onTimePct) : '—',
    championDelay: champion ? mins(champion.avgDelay) : '—',
    worstStop: worst ? worst.stopName : '—',
    worstLine: worst ? worst.lineCode || '' : '',
    worstDelay: worst ? mins(worst.avgDelay) : '—',
    peak: d.peakHour || '—',
    peakDelay: d.peakHour ? mins(d.peakHourDelay) : '—',
    punctuality: enough(d.totalTripsAnalyzed) ? pct(d.punctualityPct) : '—',
    netDelay: mins(d.networkAvgDelay),
    visits: (d.totalTripsAnalyzed || 0).toLocaleString(locale()),
  };
}

export type Figures = ReturnType<typeof figures>;

/**
 * The grade's colour twice: the page badge follows the theme; the downloadable image is a
 * standalone dark one where CSS variables do not resolve.
 */
export function gradeColors(grade: string): { css: string; svg: string } {
  if (grade === '—') return { css: 'var(--text-secondary)', svg: '#94a3b8' };
  if (grade.startsWith('A')) return { css: 'var(--accent-live)', svg: '#10b981' };
  if (grade.startsWith('B')) return { css: 'var(--accent-scheduled)', svg: '#38bdf8' };
  if (grade.startsWith('C')) return { css: 'var(--accent-warning)', svg: '#f59e0b' };
  return { css: 'var(--accent-danger)', svg: '#ef4444' };
}
