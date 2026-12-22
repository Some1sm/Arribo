/**
 * Where on a line diagram each vehicle goes: at a stop (within 70 m of it) or on the stretch
 * between two stops, and in which of the two directions. Pure.
 */
import type { LineStop, Vehicle } from '../../../../shared/api/line';
import { pickCoord } from '../../../../shared/coords';

const DOCKED_RADIUS_M = 70;
const METRES_PER_DEGREE = 111320;

export interface StopPoint {
  index: number;
  lat: number;
  lon: number;
  cosLat: number;
}

export interface Match {
  index: number;
  distSq: number;
}

export interface Placement {
  /** By stop index. */
  docked: Map<number, Vehicle[]>;
  /** By the index of the stop the stretch starts at. */
  transit: Map<number, Vehicle[]>;
}

export interface DirectionTarget {
  dirId: string;
  name: string;
  stops: readonly LineStop[];
}

const latOf = (v: unknown) => pickCoord(v, 'latitude', 'lat') ?? pickCoord((v as LineStop).coords, 'lat');
const lonOf = (v: unknown) => pickCoord(v, 'longitude', 'lon') ?? pickCoord((v as LineStop).coords, 'lon');

export function stopPoints(stops: readonly LineStop[]): StopPoint[] {
  const points: StopPoint[] = [];
  stops.forEach((stop, index) => {
    const lat = latOf(stop);
    const lon = lonOf(stop);
    if (lat !== null && lon !== null) points.push({ index, lat, lon, cosLat: Math.cos((lat * Math.PI) / 180) });
  });
  return points;
}

/** By squared distance on a flat earth, which is exact enough to pick a stop. */
export function closestStop(lat: number, lon: number, points: readonly StopPoint[]): Match {
  const best: Match = { index: -1, distSq: Infinity };
  for (const point of points) {
    const dLat = (lat - point.lat) * METRES_PER_DEGREE;
    const dLon = (lon - point.lon) * METRES_PER_DEGREE * point.cosLat;
    const distSq = dLat * dLat + dLon * dLon;
    if (distSq < best.distSq) {
      best.distSq = distSq;
      best.index = point.index;
    }
  }
  return best;
}

function push<K, V>(map: Map<K, V[]>, key: K, value: V): void {
  const list = map.get(key);
  if (list) list.push(value);
  else map.set(key, [value]);
}

export function placeVehicles(stopCount: number, vehicles: readonly Vehicle[], points: readonly StopPoint[], known?: ReadonlyMap<Vehicle, Match>): Placement {
  const placement: Placement = { docked: new Map(), transit: new Map() };
  if (!stopCount) return placement;
  for (const vehicle of vehicles) {
    let match = known?.get(vehicle);
    if (!match) {
      const lat = latOf(vehicle);
      const lon = lonOf(vehicle);
      if (lat === null || lon === null) continue;
      match = closestStop(lat, lon, points);
    }
    if (match.index === -1) continue;
    if (match.distSq <= DOCKED_RADIUS_M ** 2) push(placement.docked, match.index, vehicle);
    // Nearest to the last stop: it is on the stretch that ends there.
    else push(placement.transit, match.index < stopCount - 1 ? match.index : Math.max(0, match.index - 1), vehicle);
  }
  return placement;
}

/**
 * Splits the vehicles of a line between its directions: by their direction id, else by their
 * destination, else by the nearest stop. The same order as `dirs` comes back.
 */
export function assignToDirections(dirs: readonly DirectionTarget[], vehicles: readonly Vehicle[]): { byDir: Vehicle[][]; matches: Map<Vehicle, Match> } {
  const byDir: Vehicle[][] = dirs.map(() => []);
  const matches = new Map<Vehicle, Match>();
  if (!dirs.length) return { byDir, matches };
  const names = dirs.map((d) => d.name.toLowerCase().trim());
  const points = dirs.map((d) => stopPoints(d.stops));
  for (const vehicle of vehicles) {
    const own = String(vehicle.direction ?? '').trim();
    let at = own ? dirs.findIndex((d) => d.dirId.trim() === own) : -1;
    if (at < 0 && vehicle.destination) {
      const dest = vehicle.destination.toLowerCase().trim();
      at = names.findIndex((name) => name && (name.includes(dest) || dest.includes(name.substring(0, 8))));
    }
    if (at < 0) {
      at = 0;
      const lat = latOf(vehicle);
      const lon = lonOf(vehicle);
      if (lat !== null && lon !== null) {
        let best: Match = { index: -1, distSq: Infinity };
        points.forEach((list, i) => {
          if (!list.length) return;
          const match = closestStop(lat, lon, list);
          if (match.distSq < best.distSq) {
            best = match;
            at = i;
          }
        });
        if (best.index !== -1) matches.set(vehicle, best);
      }
    }
    byDir[at]!.push(vehicle);
  }
  return { byDir, matches };
}
