/**
 * The search request and what a failed one means. Origins and destinations may be somebody's
 * home: nothing here is logged.
 */
import { ApiError } from '../../shared/api/client';
import type { Itinerary } from '../../shared/api/plan';
import type { Wishes } from './wishes';

export type Preference = 'fastest' | 'least_walking' | 'direct_only';
/** Leave now, leave at a time, or arrive by it. */
export type TimeMode = 'now' | 'future' | 'arrive';

/** What an input holds: its text and, after a suggestion or a map point, where that is. */
export interface EndpointData {
  value: string;
  stopId?: string | undefined;
  lat?: string | undefined;
  lon?: string | undefined;
}

export interface SearchForm extends Wishes {
  from: EndpointData;
  to: EndpointData;
  preference: Preference;
  timeMode: TimeMode;
  time: string;
  date: string;
  walkingSpeed: string;
  maxWalk: string;
  /** The trip of the link that was opened. */
  trip?: { id: string; at: string } | undefined;
}

const withoutDirection = (value: string) => value.replace(/\s*\([^)]*\)$/, '').trim();

export function planUrl({ from, to, ...form }: SearchForm): string {
  const enc = encodeURIComponent;
  let url = `/api/mataro/plan?from=${enc(from.stopId || withoutDirection(from.value))}&to=${enc(to.stopId || withoutDirection(to.value))}`
    + `&fromName=${enc(from.value)}&toName=${enc(to.value)}&preference=${enc(form.preference)}`;
  const moment = form.timeMode === 'arrive' ? 'arrival' : 'departure';
  if (form.timeMode !== 'now') {
    if (form.time) url += `&${moment}Time=${enc(form.time)}`;
    if (form.date) url += `&${moment}Date=${enc(form.date)}`;
  }
  if (form.without.length) url += `&without=${enc(form.without.join())}`;
  if (form.stepFree) url += '&stepFree=1';
  if (form.trip) url += `&trip=${enc(form.trip.id)}&tripAt=${enc(form.trip.at)}`;
  if (from.lat && from.lon) url += `&fromLat=${from.lat}&fromLon=${from.lon}`;
  if (to.lat && to.lon) url += `&toLat=${to.lat}&toLon=${to.lon}`;
  return `${url}&walkingSpeed=${enc(form.walkingSpeed || '80')}&maxWalkingDistance=${enc(form.maxWalk || '2000')}`;
}

export interface NetworkFailure {
  kind: 'network_error';
  errKind: 'offline' | 'unavailable' | 'http' | 'connect';
  httpStatus: number | null;
  serverMessage: string | null;
}

export function classifyFailure(err: unknown, online: boolean): NetworkFailure {
  const error = err as { name?: string; message?: string } | null;
  const body = err instanceof ApiError ? (err.body as { error?: unknown } | null) : null;
  const serverError = body && typeof body.error === 'string' && body.error ? body.error : null;
  const httpStatus = !serverError && err instanceof ApiError ? err.status : null;
  let errKind: NetworkFailure['errKind'] = 'connect';
  if (!online) errKind = 'offline';
  else if (error?.name === 'TypeError' && String(error.message).toLowerCase().includes('fetch')) errKind = 'unavailable';
  else if (httpStatus) errKind = 'http';
  return { kind: 'network_error', errKind, httpStatus, serverMessage: errKind === 'connect' ? (serverError || error?.message || null) : null };
}

export function hasRealTime(itineraries: readonly Itinerary[]): boolean {
  return itineraries.some((it) => it.isRealTime || it.legs?.some((leg) => leg.isRealTime));
}

/** What a refreshed answer shows: equal fingerprints need no redraw. */
export function fingerprint(itineraries: readonly Itinerary[]): string {
  if (!itineraries.length) return '';
  return JSON.stringify(itineraries.map((it) => ({
    id: it.id ?? null,
    totalDurationMins: it.totalDurationMins ?? null,
    arrivalAt: it.arrivalAt ?? null,
    waitMinutes: it.waitMinutes ?? null,
    isRealTime: Boolean(it.isRealTime),
    nextDepartureMins: it.nextDepartureMinutes ?? it.nextDepartureMins ?? null,
    notices: (it.notices ?? []).map((n) => [n.title ?? '', n.url ?? '']),
    legs: (it.legs ?? []).map((leg) => ({
      departureTime: leg.departureTime ?? null,
      nextDepartureMins: leg.nextDepartureMins ?? null,
      isRealTime: Boolean(leg.isRealTime),
    })),
    changes: (it.connections ?? []).map((c) => [c.minutes, c.atRisk, c.next?.departAt ?? null]),
    around: [it.nextOne?.departAt ?? null, it.lastOne?.departAt ?? null, Boolean(it.isLast)],
  })));
}
