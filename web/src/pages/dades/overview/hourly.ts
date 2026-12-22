/** The columns of the delay-by-hour charts, in service-day order. */
import type { HourBucket, NetworkOperator } from '../../../shared/api/analytics';
import { t } from '../../../shared/i18n/runtime';
import type { Column } from '../common/Columns';
import { hh, serviceOrder, signedMin } from '../common/text';


/** Mataró's hours, trimmed to the first and last with samples; 06–23 when there are none. */
export function serviceHours(hourly: readonly HourBucket[]): HourBucket[] {
  const parsed = hourly
    .map((h) => {
      const raw = String(h?.hour ?? '').trim();
      const n = /^\d+$/.test(raw) ? parseInt(raw, 10) : NaN;
      return Number.isInteger(n) && n >= 0 && n <= 23 ? { h, n } : null;
    })
    .filter((x): x is { h: HourBucket; n: number } => x !== null)
    .sort((a, b) => serviceOrder(a.n) - serviceOrder(b.n));
  const sampled = (x: { h: HourBucket }) => (Number(x.h.sampleCount) || 0) > 0;
  const first = parsed.findIndex(sampled);
  if (first === -1) return parsed.filter((x) => x.n >= 6 && x.n <= 23).map((x) => x.h);
  let last = parsed.length - 1;
  while (!sampled(parsed[last]!)) last--;
  return parsed.slice(first, last + 1).map((x) => x.h);
}

const sampled = (h: HourBucket) => (Number(h.sampleCount) || 0) > 0;
export const hourDelay = (h: HourBucket): number | null => (sampled(h) ? Number(h.avgDelay) || 0 : null);

export function busColumns(hours: readonly HourBucket[]): Column[] {
  const max = Math.max(2, ...hours.map((h) => Math.abs(Number(h.avgDelay) || 0)));
  return hours.map((h) => {
    const d = hourDelay(h);
    return {
      tone: d === null ? 'none' : d >= 3.5 ? 'bad' : d >= 1.5 ? 'mid' : 'good',
      h: d === null ? 6 : Math.max(6, Math.min(100, Math.round((Math.abs(d) / max) * 100))),
      val: d === null ? '-' : signedMin(d, 'm', { dec: true }),
      label: `${h.hour}h`,
      tip: t('dades.hourlyBarTip', { win: h.timeWindow ?? '', d: signedMin(d, ' min', { dec: true }), pct: h.latePercentage ?? 0, n: h.sampleCount ?? 0 }),
    };
  });
}

export const busSummary = (hours: readonly HourBucket[], locale: string) =>
  t('dades.hourlyChartSummary', {
    hours: hours.length,
    max: hours.reduce((m, h) => Math.max(m, Number(h.avgDelay) || 0), 0).toLocaleString(locale),
  });

/**
 * A train operator's (or Moventis's) hours: those its timetable has trains and any with data. A
 * scheduled hour without data is a gap, one with nothing scheduled is left out.
 */
export function operatorColumns(op: NetworkOperator): Column[] {
  const rows = (op.hourlyDelays ?? []).filter((h) => (h.visitCount ?? 0) > 0);
  if (!rows.length) return [];
  const byHour = new Map(rows.map((h) => [Number(h.hour), h]));
  const max = Math.max(2, ...rows.map((h) => Math.abs(Number(h.avgDelay) || 0)));
  const on = op.onTimeMaxMins || 5;
  let shown: number[];
  if (Array.isArray(op.scheduledHours)) {
    shown = [...new Set([...op.scheduledHours.map(Number), ...byHour.keys()])];
  } else {
    const a = Math.min(6, ...byHour.keys());
    const b = Math.max(21, ...byHour.keys());
    shown = Array.from({ length: b - a + 1 }, (_, i) => a + i);
  }
  return shown
    .sort((a, b) => serviceOrder(a) - serviceOrder(b))
    .map((hour): Column => {
      const h = byHour.get(hour);
      const label = `${hh(hour)}h`;
      if (!h) return { tone: 'none', h: 4, val: '—', label, tip: t('ops.hourNoData', { hour }) };
      const d = Number(h.avgDelay) || 0;
      return {
        tone: d > on ? 'bad' : d > 2 ? 'mid' : 'good',
        h: Math.round(Math.max(6, (Math.abs(d) / max) * 100)),
        val: signedMin(d, 'm'),
        label,
        tip: t('dades.railHourTip', { win: h.timeWindow ?? '', d: signedMin(d), pct: h.latePercentage ?? 0, n: h.visitCount ?? 0 }),
      };
    });
}

