/** Which physical vehicle a departure of the board belongs to. */
import { type Departure, type LineStop, type Vehicle } from '../../../../shared/api/line';

export interface VehicleRef {
  vehicleId?: string | null | undefined;
  tripId?: string | null | undefined;
  busCoords?: { lat: number; lon: number } | null | undefined;
  direction?: string | null | undefined;
}

export interface StopContext {
  stopSeq?: number | null | undefined;
  stopId?: string | null | undefined;
  /** Position of the departure on its board: the n-th one is the n-th vehicle coming. */
  index?: number | undefined;
}

const sameVehicle = (v: Vehicle, id: string) =>
  [v.tripId, v.vehicleId, v.id].some((own) => String(own || '').trim() === id);

const stopIs = (s: LineStop, id: string) =>
  [s.id, s.gtfsStopId, s.code, s.mouteStopId].some((own) => String(own) === id);

/** A departure is linked to a vehicle only if something says it is observed or estimated. */
export const isTracked = (d: Partial<Departure>): boolean =>
  Boolean(d.isRealTime || d.isEstimated || d.vehicleId || d.tripId || d.busCoords);

export function resolveVehicle(dep: VehicleRef, at: StopContext, vehicles: readonly Vehicle[], stops: readonly LineStop[]): Vehicle | null {
  if (!vehicles.length) return null;
  if (dep.vehicleId || dep.tripId) {
    const id = String(dep.vehicleId || dep.tripId).trim();
    const own = vehicles.find((v) => sameVehicle(v, id));
    if (own) return own;
  }
  const coords = dep.busCoords;
  if (coords?.lat && coords.lon) {
    const near = vehicles.find((v) => Math.abs(v.lat - coords.lat) < 0.001 && Math.abs(v.lon - coords.lon) < 0.001);
    if (near) return near;
  }
  let seq = at.stopSeq ?? null;
  if (seq === null && at.stopId) {
    const index = stops.findIndex((s) => stopIs(s, String(at.stopId)));
    if (index !== -1) seq = stops[index]!.seq || index + 1;
  }
  if (seq === null) return null;
  const wanted = String(dep.direction ?? '');
  const upstream = vehicles
    .filter((v) => {
      if (wanted && String(v.direction ?? '') !== '' && String(v.direction) !== wanted) return false;
      const own = Number(v.fromSeq || v.currentStopSeq || 0);
      return own > 0 && own <= seq;
    })
    .sort((a, b) => Number(b.fromSeq || b.currentStopSeq || 0) - Number(a.fromSeq || a.currentStopSeq || 0));
  return upstream[at.index ?? 0] ?? null;
}
