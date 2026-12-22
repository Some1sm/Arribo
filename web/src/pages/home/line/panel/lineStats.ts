/** The 24 h reliability of a line, asked once per five minutes. */
import { LatestRequest, isAbortError } from '../../../../shared/api/client';
import { linePath, type DelayStats } from '../../../../shared/api/line';

/** A share of a handful of stop visits is noise, and no data is not 0 %. */
export const MIN_VISITS = 20;
const TTL_MS = 5 * 60_000;

const cache = new Map<string, { at: number; stats: DelayStats | null }>();
const request = new LatestRequest();

export function cachedStats(line: string): DelayStats | null | undefined {
  const found = cache.get(line.toLowerCase());
  return found && Date.now() - found.at < TTL_MS ? found.stats : undefined;
}

/** Undefined when there is no answer worth showing (superseded or failed). */
export async function lineStats(line: string): Promise<DelayStats | null | undefined> {
  const known = cachedStats(line);
  if (known !== undefined) return known;
  try {
    const res = await request.json<{ success?: boolean; stats?: DelayStats }>(linePath(line, '/stats'));
    const stats = res.success && res.stats ? res.stats : null;
    cache.set(line.toLowerCase(), { at: Date.now(), stats });
    return stats;
  } catch (err) {
    if (!isAbortError(err)) return null;
    return undefined;
  }
}

export interface StatsView {
  visits: number;
  enough: boolean;
  latePct: number | null;
  average: string;
  level: '' | 'moderate' | 'severe';
}

export function statsView(stats: DelayStats | null | undefined): StatsView {
  const visits = stats ? Number(stats.totalVisits ?? stats.totalSamples ?? 0) || 0 : 0;
  const enough = visits >= MIN_VISITS;
  const latePct = enough && typeof stats?.latePct === 'number' ? stats.latePct : null;
  return {
    visits,
    enough,
    latePct,
    average: enough && typeof stats?.avgDelayMins === 'number' ? `${stats.avgDelayMins} min` : '-- min',
    level: latePct !== null && latePct > 25 ? 'severe' : latePct !== null && latePct > 10 ? 'moderate' : '',
  };
}
