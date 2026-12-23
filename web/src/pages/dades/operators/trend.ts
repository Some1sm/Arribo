/** The daily trend's columns: days without data are gaps, never zero. */
import type { Trend } from '../../../shared/api/analytics';
import { t } from '../../../shared/i18n/runtime';
import type { Column } from '../common/Columns';
import { dayList, fmtDay, fmtMin, fmtPct, fmtRate } from './format';
import { enough } from '../common/sample';

export interface TrendView {
  cols: Column[];
  dense: boolean;
  summary: string;
  note: string;
}

export function trendView(d: Trend): TrendView {
  const start = d.firstDate! > d.from ? d.firstDate! : d.from;
  const days = dayList(start, d.to);
  const byDate = new Map((d.daily ?? []).map((r) => [r.date, r]));
  const dense = days.length > 31;
  const dayLabel = (day: string, i: number) => {
    const date = new Date(`${day}T12:00:00Z`);
    if (day === d.to) return t('ops.trendToday');
    if (dense && date.getUTCDay() !== 1) return ''; // dense: Mondays only
    return i === 0 || date.getUTCDate() === 1 ? `${date.getUTCDate()}/${date.getUTCMonth() + 1}` : String(date.getUTCDate());
  };
  const cols: Column[] = days.map((day, i) => {
    const r = byDate.get(day);
    if (!r) return { tone: 'none', h: 4, val: '—', label: dayLabel(day, i), tip: t('ops.trendNoData', { day: fmtDay(day) }) };
    const pct = Number(r.onTimePct) || 0;
    if (!enough(r.visits)) return { tone: 'none', partial: Boolean(r.partial), h: 4, val: '—', label: dayLabel(day, i), tip: `${fmtDay(day)}: ${t('dades.fewData', { n: r.visits ?? 0 })}` };
    const key = r.partialReason === 'first_day' ? 'ops.trendTooltipFirst' : r.partial ? 'ops.trendTooltipPartial' : 'ops.trendTooltip';
    const cancelled = typeof r.cancelled === 'number' ? ` · ${t('ops.trendCancelled', { n: r.cancelled })}` : '';
    return {
      tone: pct >= 90 ? 'good' : pct >= 75 ? 'mid' : 'bad',
      partial: Boolean(r.partial),
      h: Math.max(6, pct),
      val: `${Math.round(pct)}%`,
      label: dayLabel(day, i),
      tip: t(key, { day: fmtDay(day), pct: fmtPct(r.onTimePct), avg: fmtMin(r.avgDelay), visits: r.visits ?? 0 }) + cancelled,
    };
  });
  const tot = d.total!;
  const summary =
    t('ops.trendSummary', { pct: fmtRate(tot.onTimePct, tot.visits), avg: fmtMin(tot.avgDelay), days: tot.daysWithData ?? 0, visits: tot.visits ?? 0 }) +
    (typeof tot.cancelled === 'number' ? ` · ${t('ops.trendSummaryCancelled', { n: tot.cancelled })}` : '');
  const notes: string[] = [];
  if (d.firstDate! > d.from) notes.push(t('ops.trendSince', { day: fmtDay(d.firstDate!) }));
  // Cancellations were collected later than visits: said, so earlier days are not read as none.
  if (d.cancellationsSince && d.cancellationsSince > start) notes.push(t('ops.trendCancelSince', { day: fmtDay(d.cancellationsSince) }));
  if (days.some((day) => byDate.get(day)?.partial)) notes.push(t('ops.trendPartialNote'));
  return { cols, dense, summary, note: notes.join(' ') };
}
