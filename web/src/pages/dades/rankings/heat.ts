/** The stop by hour matrix: which hours are drawn and where each stop's bands lie. */
import type { HourBucket, StopDelay } from '../../../shared/api/analytics';
import type { Key } from '../../../shared/i18n/runtime';

export interface HeatRules {
  onTimeMaxMins?: number | undefined;
  severeLateMins?: number | undefined;
}

export interface Band {
  onTime: number;
  severe: number;
}

export const toNumber = (v: unknown): number | null => (v === null || v === undefined || v === '' ? null : Number.isFinite(+v) ? +v : null);

export function bandOf(stop: StopDelay, rules: HeatRules): Band {
  const onTime = toNumber(stop.onTimeMaxMins) ?? toNumber(rules.onTimeMaxMins) ?? 3;
  return { onTime, severe: toNumber(stop.severeLateMins) ?? toNumber(rules.severeLateMins) ?? (onTime > 3 ? 15 : 5) };
}

/** The minutes a severe delay starts at; null when the stops differ. */
export function severeFrom(stops: readonly StopDelay[], rules: HeatRules): number | null {
  const limits = new Set(stops.map((s) => bandOf(s, rules).severe));
  return limits.size === 1 ? [...limits][0]! : null;
}

/** The legend names the bounds only when every stop shares them. */
export function legendKeys(bands: readonly Band[]): readonly [Key, Key, Key] {
  const first = bands[0]!;
  return bands.every((b) => b.onTime === first.onTime && b.severe === first.severe)
    ? ['dades.heatLegendLow', 'dades.heatLegendMid', 'dades.heatLegendHigh']
    : ['dades.heatLegendMixedLow', 'dades.heatLegendMixedMid', 'dades.heatLegendMixedHigh'];
}

/** Hours any stop has samples in; 06–22 when none does. */
export function visibleHours(stops: readonly StopDelay[]): number[] {
  const hours = Array.from({ length: 24 }, (_, h) => h).filter((h) => stops.some((s) => (s.hourly?.[h]?.sampleCount || 0) > 0));
  return hours.length ? hours : Array.from({ length: 17 }, (_, i) => i + 6);
}

export function level(cell: HourBucket | undefined, band: Band): 'empty' | 'late' | 'moderate' | 'regular' {
  const avg = toNumber(cell?.avgDelay);
  if (!cell?.sampleCount || avg === null) return 'empty';
  return avg > band.severe ? 'late' : avg > band.onTime ? 'moderate' : 'regular';
}
