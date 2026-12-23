/**
 * Which direction of the timetable is the one on the page. The two answers do not number them
 * the same way: the page counts 0 and 1, the town's timetable names them by route (11, 12),
 * and some timetables come from another feed with its own numbers and stop ids.
 */
import type { LineData, LineStop } from '../../../../shared/api/line';
import type { LineSchedule, ScheduleDirection } from '../../../../shared/api/schedule';

const nameKey = (name: string) => name.normalize('NFD').toLowerCase().replace(/[^a-z0-9]/g, '');

/** How many of the page's steps go forwards in a timetable direction, minus those that go back. */
function order(stops: readonly LineStop[], direction: ScheduleDirection, key: (s: { id?: string; name: string }) => string): number {
  const at = new Map<string, number>();
  (direction.stops ?? []).forEach((stop, i) => {
    const k = key(stop);
    if (k && !at.has(k)) at.set(k, i);
  });
  let score = 0;
  let last: number | undefined;
  for (const stop of stops) {
    const position = at.get(key(stop));
    if (position === undefined) continue;
    if (last !== undefined) score += Math.sign(position - last);
    last = position;
  }
  return score;
}

/** The timetable's name for the page's direction `dirId`, whose stops are `stops`. */
export function matchDirection(data: LineSchedule, line: LineData, dirId: string, stops: readonly LineStop[]): string | null {
  const routeId = line.directions?.find((d) => String(d.dirId) === dirId)?.routeId;
  const byRoute = data.directions.find((d) => routeId && String(d.direction) === String(routeId));
  if (byRoute) return String(byRoute.direction);
  // Same stops both ways, so only their order tells the directions apart.
  for (const key of [(s: { id?: string }) => String(s.id ?? ''), (s: { name: string }) => nameKey(s.name)]) {
    const scores = data.directions.map((d) => order(stops, d, key));
    const best = Math.max(...scores);
    if (best > 0 && scores.indexOf(best) === scores.lastIndexOf(best)) return String(data.directions[scores.indexOf(best)]!.direction);
  }
  const same = data.directions.find((d) => String(d.direction) === dirId);
  return same ? String(same.direction) : null;
}
