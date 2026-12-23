/** Laying the measured speeds between stops (GET /api/analytics/speeds) on the drawn path of a line. */
import type { MeasuredStretch } from '../../../../map/types';
import type { SpeedDirection, SpeedSection } from '../../../../shared/api/compare';
import type { LatLon } from '../../../../shared/api/line';

export const SPEED_DAYS = 7;
/** Below this many trips a speed is what those trips did, not an average. */
export const MIN_RUNS = 5;

/** A stop further than this from the path is not on it. */
const NEAR_M = 150;
const RAD = Math.PI / 180;
const M_PER_DEG = 111320;

/** Below `slow` red, below `fast` amber, else green, in km/h. A train between towns is not measured like a bus. */
export interface SpeedScale { slow: number; fast: number }
export const speedScale = (mode: unknown): SpeedScale => (mode === 'Tren' ? { slow: 30, fast: 60 } : { slow: 10, fast: 20 });
export const SPEED_COLORS = { slow: '#ef4444', middle: '#f59e0b', fast: '#10b981' } as const;
export const speedColor = (kmh: number, scale: SpeedScale): string =>
  (kmh < scale.slow ? SPEED_COLORS.slow : kmh < scale.fast ? SPEED_COLORS.middle : SPEED_COLORS.fast);

/** A place on a path: vertex number and the part of the way to the next one. */
interface Spot { pos: number; away: number }

/** Where the path passes by a point: its closest place on every approach, not only the best one. */
function passes(point: LatLon, path: readonly LatLon[]): Spot[] {
  const cos = Math.cos(point[0] * RAD);
  const spots: Spot[] = [];
  let best: Spot | null = null;
  for (let i = 0; i + 1 < path.length; i++) {
    const a = path[i]!;
    const b = path[i + 1]!;
    const ax = (a[1] - point[1]) * cos;
    const ay = a[0] - point[0];
    const dx = (b[1] - a[1]) * cos;
    const dy = b[0] - a[0];
    const len = dx * dx + dy * dy;
    const at = len ? Math.max(0, Math.min(1, -(ax * dx + ay * dy) / len)) : 0;
    const away = Math.hypot(ax + at * dx, ay + at * dy) * M_PER_DEG;
    if (away <= NEAR_M) {
      if (!best || away < best.away) best = { pos: i + at, away };
    } else if (best) {
      spots.push(best);
      best = null;
    }
  }
  if (best) spots.push(best);
  return spots;
}

/**
 * The places of consecutive stops on the path, in its order, with the least total distance; null for a stop
 * the path does not reach. A path that passes twice by the same corner needs the order to tell which time is meant.
 */
export function placeInOrder(stops: readonly (LatLon | undefined)[], path: readonly LatLon[]): Array<number | null> {
  interface Step { stop: number; pos: number; cost: number; count: number; from: Step | null }
  const better = (a: Step, b: Step | null) => !b || a.count > b.count || (a.count === b.count && a.cost < b.cost);
  let ends: Step[] = [];
  stops.forEach((stop, index) => {
    if (!stop) return;
    const added = passes(stop, path).map((spot): Step => {
      let from: Step | null = null;
      for (const end of ends) if (end.pos <= spot.pos && better(end, from)) from = end;
      return { stop: index, pos: spot.pos, cost: (from?.cost ?? 0) + spot.away, count: (from?.count ?? 0) + 1, from };
    });
    ends = ends.concat(added);
  });
  const places: Array<number | null> = stops.map(() => null);
  let last: Step | null = null;
  for (const end of ends) if (better(end, last)) last = end;
  for (let step = last; step; step = step.from) places[step.stop] = step.pos;
  return places;
}

export function sliceOf(path: readonly LatLon[], from: number, to: number): LatLon[] {
  const at = (pos: number): LatLon => {
    const i = Math.min(Math.floor(pos), path.length - 2);
    const a = path[i]!;
    const b = path[i + 1]!;
    return [a[0] + (b[0] - a[0]) * (pos - i), a[1] + (b[1] - a[1]) * (pos - i)];
  };
  const out = [at(from)];
  for (let i = Math.floor(from + 1e-6) + 1; i < to - 1e-6; i++) out.push(path[i]!);
  out.push(at(to));
  return out;
}

const measured = (s: SpeedSection) => s.runs > 0 && Number.isFinite(s.realKmh) && (s.realKmh as number) > 0;

function layOn(path: readonly LatLon[], direction: SpeedDirection): { fit: number; stretches: MeasuredStretch[] } {
  const { sections } = direction;
  const places = placeInOrder(sections.flatMap((s) => [s.fromAt, s.toAt]), path);
  const stretches: MeasuredStretch[] = [];
  let fit = 0;
  sections.forEach((section, i) => {
    const from = places[2 * i];
    const to = places[2 * i + 1];
    if (typeof from !== 'number' || typeof to !== 'number' || to <= from) return;
    fit++;
    if (measured(section)) stretches.push({ coords: sliceOf(path, from, to), kmh: section.realKmh as number, runs: section.runs, few: section.runs < MIN_RUNS });
  });
  return { fit: sections.length ? fit / sections.length : 0, stretches };
}

/** The measured stretches of every drawn path, each from the direction whose stops it passes in order. */
export function measuredStretches(paths: ReadonlyArray<readonly LatLon[] | null>, directions: readonly SpeedDirection[]): MeasuredStretch[] {
  return paths.flatMap((path) => {
    if (!path || path.length < 2) return [];
    let best = { fit: 0.5, stretches: [] as MeasuredStretch[] };
    for (const direction of directions) {
      const laid = layOn(path, direction);
      if (laid.fit > best.fit) best = laid;
    }
    return best.stretches;
  });
}
