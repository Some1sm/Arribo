/** Pure rules about the vehicles and stops of the open line. */
import { stopId, vehicleKey, type LineData, type LineStop, type Vehicle } from '../../../shared/api/line';
import { isPredictedPosition } from '../../../shared/vehicles';

/** Longer than the REST refresh, so a timetable vehicle does not blink between two of them. */
const GHOST_TTL_MS = 150_000;

const isTheoretical = (v: Vehicle) => Boolean(v.isGhostVehicle || v.isTheoretical || String(v.vehicleId ?? '').startsWith('EST_'));

function lastSeen(v: Vehicle): number {
  const raw = v.lastUpdate || v.lastSeen || v.recordedAt || v.timestamp;
  return typeof raw === 'number' ? raw : raw ? Date.parse(raw) : NaN;
}

/**
 * The stream only carries measured buses, so the timetable-only vehicles of the last refresh
 * are carried over while they are recent.
 */
export function mergeFleet(streamed: readonly Vehicle[], previous: readonly Vehicle[], lineId: string, direction: string, now = Date.now()): Vehicle[] {
  const inView = (v: Vehicle) =>
    String(v.lineId) === lineId && (direction === 'both' || v.direction === undefined || String(v.direction) === direction);
  const measured = streamed.filter(inView);
  const keys = new Set(measured.map(vehicleKey));
  const ghosts = previous.filter((v) => {
    if (!isTheoretical(v) || !inView(v) || keys.has(vehicleKey(v))) return false;
    const age = now - lastSeen(v);
    return !Number.isFinite(age) || age <= GHOST_TTL_MS;
  });
  return [...measured, ...ghosts];
}

export interface VehicleCounts {
  live: number;
  estimated: number;
  /** The estimates come from stop predictions, not from the timetable. */
  predicted: boolean;
}

export function countVehicles(vehicles: readonly Vehicle[], agencyId: string | undefined): VehicleCounts {
  const estimated = vehicles.filter((v) => v.isGhostVehicle || v.isEstimated || String(v.vehicleId ?? '').startsWith('EST_')).length;
  return {
    live: vehicles.length - estimated,
    estimated,
    predicted: agencyId === 'moventis'
      || vehicles.some((v) => isPredictedPosition(v.positionSource) || v.positionSource === 'gps_extrapolated'),
  };
}

/** The stops in travel order; of both directions one after the other, without repeating the turnaround. */
export function stopsInView(data: LineData, direction: string): LineStop[] {
  const both = direction === 'both' || data.direction === 'both';
  const lists = !both
    ? null
    : data.allDirections && data.allDirections.length > 1
      ? data.allDirections.map((d) => d.stops ?? [])
      : data.secondaryStops?.length
        ? [data.stops ?? [], data.secondaryStops]
        : null;
  if (!lists) return data.stops ?? [];
  const merged: LineStop[] = [];
  for (const stop of lists.flat()) {
    const last = merged.at(-1);
    if (!last || stopId(last) !== stopId(stop)) merged.push(stop);
  }
  return merged.map((s, i) => ({ ...s, seq: i + 1 }));
}
