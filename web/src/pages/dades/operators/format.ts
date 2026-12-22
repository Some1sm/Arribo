/** The operators panel's own figures: compact minutes, percentages and the delay colour classes. */
import { dec } from '../common/text';
import { enough } from '../common/sample';
import { t } from '../../../shared/i18n/runtime';
import { lang, locale } from '../../../shared/i18n/runtime';

const missing = (v: unknown): v is null | undefined => v === null || v === undefined;

export const fmtMin = (v: number | null | undefined) => (missing(v) ? '—' : `${v > 0 ? '+' : ''}${dec(v)} min`);
export const fmtPct = (v: number | null | undefined) => (missing(v) ? '—' : lang() === 'en' ? `${v}%` : `${dec(v)} %`);

/** A percentage out of `n` observations, or that they are too few to give one. */
export const fmtRate = (v: number | null | undefined, n: unknown) => (missing(v) || enough(n) ? fmtPct(v) : t('dades.fewData', { n: Number(n) || 0 }));

const onTimeBound = (max: unknown) => (max !== null && max !== undefined && max !== '' && Number.isFinite(Number(max)) ? Number(max) : 5);

export function delayClass(v: number | null | undefined, onTimeMax?: unknown): string {
  if (missing(v)) return '';
  return v > 15 ? 'op-severe' : v > onTimeBound(onTimeMax) ? 'op-late' : v < -1 ? 'op-early' : 'op-ontime';
}

/** Modifiers of a KPI tile, only for figures that are themselves a verdict. */
export function delayVerdict(v: number | null | undefined, onTimeMax?: unknown): string {
  if (missing(v)) return '';
  return v > 15 ? 'is-bad' : v > onTimeBound(onTimeMax) ? 'is-warn' : v >= -1 ? 'is-good' : '';
}

export function dayList(from: string, to: string): string[] {
  const out: string[] = [];
  const d = new Date(`${from}T00:00:00Z`);
  const end = new Date(`${to}T00:00:00Z`);
  for (let i = 0; d <= end && i < 400; i++) {
    out.push(d.toISOString().slice(0, 10));
    d.setUTCDate(d.getUTCDate() + 1);
  }
  return out;
}

const formatters = new Map<string, Intl.DateTimeFormat>();

export function fmtDay(iso: string): string {
  const loc = locale();
  let fmt = formatters.get(loc);
  if (!fmt) {
    fmt = new Intl.DateTimeFormat(loc, { day: 'numeric', month: 'short', timeZone: 'UTC' });
    formatters.set(loc, fmt);
  }
  return fmt.format(new Date(`${iso}T12:00:00Z`));
}
