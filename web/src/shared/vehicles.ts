/** Telemetry honesty: fresh GPS, extrapolation and timetable-only are never conflated. */
import { t } from './i18n/runtime';

export interface FreshnessInfo {
  source?: string | null;
  fetchedAt?: number | null;
  observedAt?: number | null;
  fallback?: boolean | null;
}

export interface Freshable {
  freshness?: FreshnessInfo | null;
  isRealTime?: boolean | null;
  isEstimated?: boolean | null;
}

export interface Freshness {
  source: string;
  stale: boolean;
  age: number | null;
  label: string;
}

const offlineNow = () => typeof navigator !== 'undefined' && navigator.onLine === false;

/** The age line of an arrival or vehicle. Reads the language, so it is reactive. */
export function freshness(item: Freshable | null | undefined, now = Date.now(), offline = offlineNow()): Freshness {
  const f = item?.freshness;
  const source = f?.source || (item?.isRealTime ? 'live' : item?.isEstimated ? 'position' : 'timetable');
  const fetched = f?.fetchedAt;
  const observed = f?.observedAt;
  const valid = (ts: unknown): ts is number => Number.isFinite(ts) && (ts as number) > 0 && (ts as number) <= now + 60000;
  const timestamp = valid(fetched) ? (valid(observed) ? Math.min(fetched, observed) : fetched) : null;
  const age = timestamp === null ? null : Math.max(0, now - timestamp);
  const stale = source !== 'timetable' && (offline || age === null || age > 60000 || f?.fallback === true);
  const ageText = age === null
    ? t('util.fresh.unknown')
    : age < 60000
      ? t('util.fresh.agoSec', { n: Math.floor(age / 1000) })
      : t('util.fresh.agoMin', { n: Math.floor(age / 60000) });
  const label = source === 'timetable'
    ? t('util.fresh.timetable')
    : stale
      ? t('util.fresh.lastKnown')
      : source === 'position'
        ? t('util.fresh.position')
        : t('util.fresh.live');
  const prefix = offline ? t('util.fresh.offlinePrefix') : '';
  return { source, stale, age, label: `${prefix}${label}${source === 'timetable' ? '' : ` · ${ageText}`}` };
}

/**
 * Where a drawn position comes from. The server names the source; the town's buses have none,
 * they come from the operator's own GPS channel (SIRI).
 */
export type PositionOrigin = 'siri' | 'ambApp' | 'operatorWeb' | 'feed' | 'lastGps' | 'predictions';

/** Worked out from arrival predictions: this vehicle's GPS was never seen. */
export const isPredictedPosition = (source: unknown): boolean => /(^|_)predictions$/.test(String(source ?? ''));

export function positionOrigin(v: { positionSource?: unknown; isEstimated?: boolean | null | undefined }): PositionOrigin {
  const source = String(v.positionSource ?? '');
  if (isPredictedPosition(source)) return 'predictions';
  if (v.isEstimated || source === 'gps_extrapolated') return 'lastGps';
  if (source === 'operator_gps') return 'ambApp';
  if (source.endsWith('_unofficial')) return 'operatorWeb';
  return source ? 'feed' : 'siri';
}

export interface VehicleIdentity extends Freshable {
  vehicleId?: string | null;
  vehicleRef?: string | null;
  isGhostVehicle?: boolean | null;
  isTheoretical?: boolean | null;
  observedAt?: number | string | null;
  tripStartTime?: string | null;
  departureTime?: string | null;
}

/** The number a bus carries, or '' when its id ("EST_…", "GPS_…") is only ours. */
export function busNumber(bus: Pick<VehicleIdentity, 'vehicleId' | 'vehicleRef'> | null | undefined): string {
  const real = [bus?.vehicleRef, bus?.vehicleId].map((id) => String(id ?? '').trim());
  return real.find((id) => id && !/^(EST|GPS)_/.test(id)) ?? '';
}

export function isEstimatedVehicle(bus: VehicleIdentity | null | undefined): boolean {
  if (!bus) return false;
  const id = String(bus.vehicleRef || bus.vehicleId || '');
  return Boolean(bus.isGhostVehicle || bus.isTheoretical || (!bus.isRealTime && bus.isEstimated) || id.startsWith('EST_'));
}

export function allEstimatedVehicles(list: ReadonlyArray<VehicleIdentity>): boolean {
  return Array.isArray(list) && list.length > 0 && list.every(isEstimatedVehicle);
}

/** "Planned departure 12:30" for a vehicle that has no identity of its own. */
export function formatFriendlyBusLabel(bus: VehicleIdentity | null | undefined): string {
  const dep = bus?.tripStartTime || bus?.departureTime;
  if (dep && /^\d{1,2}:\d{2}/.test(String(dep).trim())) {
    return t('timeline.plannedDep', { time: String(dep).trim().slice(0, 5) });
  }
  const m = String(bus?.vehicleId || '').match(/^EST_[^_]+_[^_]+_(\d{2})(\d{2})$/);
  return m ? t('timeline.plannedDep', { time: `${m[1]}:${m[2]}` }) : t('timeline.plannedBus');
}

/**
 * The SSE stream and the REST refresh race, and REST can answer from a cache one poll older:
 * of two reports of one vehicle keep the newer GPS fix so its marker never steps back.
 * Estimates never win over a new report.
 */
export function newestGpsFix<T extends VehicleIdentity>(bus: T, prev: T | null | undefined): T {
  if (!prev || prev.isEstimated) return bus;
  const at = (b: VehicleIdentity) => Number(b.observedAt || b.freshness?.observedAt || NaN);
  const lead = at(prev) - at(bus);
  return lead > 0 && lead <= 90000 ? prev : bus;
}
