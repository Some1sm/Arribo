/** Times, numbers, delays and line names as the screens show them. */
import { lang, t, type Lang } from './i18n/runtime';

export function timeStringToSeconds(time: unknown): number {
  if (typeof time !== 'string' || !time.includes(':')) return 0;
  const [h = NaN, m = NaN] = time.split(':').map(Number);
  return Number.isNaN(h) || Number.isNaN(m) ? 0 : h * 3600 + m * 60;
}

export function formatTimeHHMM(time: string | null | undefined): string {
  if (!time || typeof time !== 'string') return time || '--:--';
  return time.replace(/^(\d{1,2}:\d{2}):\d{2}$/, '$1');
}

export interface NumberOptions {
  /** Decimals. */
  fixed?: number;
  /** Use the decimal comma outside English. */
  dec?: boolean;
  lang?: Lang;
  /** Shown for a missing or non-numeric value. */
  empty?: string;
}

function localized(value: unknown, opts: NumberOptions): { n: number; text: string } | null {
  if (value === null || value === undefined || value === '') return null;
  const raw = Number(value);
  if (!Number.isFinite(raw)) return null;
  const fixed = typeof opts.fixed === 'number' ? opts.fixed : null;
  const rounded = fixed !== null ? Number(raw.toFixed(fixed)) : raw;
  const n = rounded === 0 ? 0 : rounded;
  const plain = fixed !== null ? n.toFixed(fixed) : String(n);
  const text = opts.dec && (opts.lang ?? lang()) !== 'en' ? plain.replace('.', ',') : plain;
  return { n, text };
}

export function formatSignedDelay(value: unknown, unit = ' min', opts: NumberOptions = {}): string {
  const res = localized(value, opts);
  if (!res) return opts.empty ?? '—';
  return `${res.n > 0 ? '+' : ''}${res.text}${unit}`;
}

export function formatPct(value: unknown, opts: NumberOptions & { suffix?: string } = {}): string {
  const res = localized(value, opts);
  if (!res) return opts.empty ?? '—';
  return `${res.text}${opts.suffix ?? '%'}`;
}

export function normalizeDisplayLineName(name: unknown): string {
  return String(name || '')
    .replace(/\bSant Vicenc\b/g, 'Sant Vicenç')
    .replace(/\bCircuït\b/g, 'Circuit')
    .replace(/\s+-(?=\S)/g, ' – ');
}

export interface DirectionView<S> {
  dirId: string;
  name: string;
  stops: S[];
}

export interface DirectedLine<S> {
  direction?: string;
  directionName?: string;
  stops?: S[];
  secondaryStops?: S[];
  allDirections?: DirectionView<S>[];
}

/** The two directions of a line shown as "both", or null when one direction is selected. */
export function resolveDirection<S>(
  line: DirectedLine<S> | null | undefined,
  activeDirection: string | null | undefined,
  opts: { primaryDirId?: string; secondaryDirId?: string } = {},
): DirectionView<S>[] | null {
  if (!line || typeof line !== 'object') return null;
  if (activeDirection !== 'both' && line.direction !== 'both') return null;
  if (line.allDirections && line.allDirections.length > 1) return line.allDirections;
  if (line.secondaryStops?.length) {
    return [
      { dirId: opts.primaryDirId ?? '1', name: line.directionName || t('timeline.dir1'), stops: line.stops ?? [] },
      { dirId: opts.secondaryDirId ?? '0', name: t('timeline.dir2'), stops: line.secondaryStops },
    ];
  }
  return null;
}
