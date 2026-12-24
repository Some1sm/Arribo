/**
 * The two inputs of the planner. The text and the `data-*` attributes of each input are the
 * only record of an endpoint, as suggestions, the map, the GPS button and saved journeys all
 * write them.
 */
import { flush } from 'solid-js';
import { announceStatus } from '../../shared/a11y/announce';
import { LatestRequest } from '../../shared/api/client';
import type { PlanNearbyResponse, PlanNearbyStop, PlanStop } from '../../shared/api/plan';
import { t, type Key } from '../../shared/i18n/runtime';
import type { TripForm } from '../../shared/journeys/JourneyLibrary';
import type { Journey } from '../../shared/journeys/journeys';
import { box, type Box } from './box';
import { isNarrow, type Sheet } from './sheet';
import type { TripLink } from './link';
import type { EndpointData, Preference, TimeMode } from './query';
import { dateAndHour } from './when';
import type { WishList } from './wishes';

export type Side = 'origin' | 'dest';
export type ErrorKey = Extract<Key, 'plan.originRequired' | 'plan.destRequired' | 'plan.geoUnavailable' | 'plan.geoDenied' | 'plan.geoTimeout' | 'plan.geoError'>;

const KEYS = ['stopId', 'lat', 'lon', 'direction'] as const;

export interface FormRefs {
  origin?: HTMLInputElement;
  dest?: HTMLInputElement;
  time?: HTMLInputElement;
  date?: HTMLInputElement;
  speed?: HTMLSelectElement;
  maxWalk?: HTMLInputElement;
}

export interface EndpointHooks {
  sheet: Sheet;
  search: () => void;
  preference: Box<Preference>;
  timeMode: Box<TimeMode>;
  wishes: WishList;
  /** Draws the A or B pin. */
  pin: (side: Side, lat: number, lon: number) => void;
  picking: (active: boolean) => void;
}

/** The text of an input changed by hand: what was known about the old one no longer holds. */
export function forgetEndpoint(input: HTMLInputElement): void {
  for (const key of KEYS) delete input.dataset[key];
}

const stopsOf = (data: PlanNearbyResponse): PlanNearbyStop[] => data.data?.stops ?? data.stops ?? [];

export function createEndpoints(hooks: EndpointHooks) {
  const refs: FormRefs = {};
  const errors: Record<Side, Box<ErrorKey | null>> = { origin: box<ErrorKey | null>(null), dest: box<ErrorKey | null>(null) };
  const pickMode = box<Side | null>(null);
  const locating = box(false);
  const gpsRequest = new LatestRequest();
  const pickRequest = new LatestRequest();

  const input = (side: Side) => (side === 'origin' ? refs.origin! : refs.dest!);
  const filled = () => Boolean(refs.origin?.value.trim() && refs.dest?.value.trim());
  const clearError = (side: Side) => errors[side].set(null);
  const searchIfFilled = () => { if (filled()) hooks.search(); };

  function data(side: Side): EndpointData {
    const el = input(side);
    return { value: el.value.trim(), stopId: el.dataset.stopId, lat: el.dataset.lat, lon: el.dataset.lon };
  }

  function setData(el: HTMLInputElement, key: (typeof KEYS)[number], value: string | null | undefined): void {
    if (value === null || value === undefined) delete el.dataset[key];
    else el.dataset[key] = value;
  }

  function validate(): boolean {
    const missingOrigin = !refs.origin!.value.trim();
    const missingDest = !refs.dest!.value.trim();
    errors.origin.set(missingOrigin ? 'plan.originRequired' : null);
    errors.dest.set(missingDest ? 'plan.destRequired' : null);
    if (!missingOrigin && !missingDest) return true;
    const message = missingOrigin && missingDest ? t('plan.enterBothStops') : missingOrigin ? t('plan.originRequired') : t('plan.destRequired');
    announceStatus(message, 'assertive');
    return false;
  }

  function swap(): void {
    const a = refs.origin!;
    const b = refs.dest!;
    [a.value, b.value] = [b.value, a.value];
    for (const key of KEYS) {
      const from = a.dataset[key];
      setData(a, key, b.dataset[key]);
      setData(b, key, from);
    }
    if (a.value.trim()) clearError('origin');
    if (b.value.trim()) clearError('dest');
    if (a.value && b.value) hooks.search();
  }

  function geoError(key: ErrorKey): void {
    errors.origin.set(key);
    announceStatus(t(key), 'assertive');
    refs.origin?.focus();
  }

  /** Only from the GPS button: nothing else on this page asks for the position. */
  function locate(): void {
    if (!navigator.geolocation) {
      geoError('plan.geoUnavailable');
      return;
    }
    if (locating.now) return;
    locating.set(true);
    const asked = refs.origin!.value;
    navigator.geolocation.getCurrentPosition(
      async (position) => {
        const { latitude: lat, longitude: lon } = position.coords;
        const el = refs.origin!;
        if (el.value !== asked) {
          // Another origin was written meanwhile: the position is not that place's.
          locating.set(false);
          return;
        }
        el.dataset.lat = String(lat);
        el.dataset.lon = String(lon);
        const before = el.value;
        try {
          const nearest = stopsOf(await gpsRequest.json<PlanNearbyResponse>(`/api/stops/nearby?lat=${lat}&lon=${lon}&departures=false&limit=1`))[0];
          if (nearest && el.value === before) {
            el.value = nearest.name;
            el.dataset.stopId = nearest.id;
            clearError('origin');
          }
        } catch { /* the coordinates stay; the search accepts them */ }
        locating.set(false);
      },
      (error) => {
        geoError(error.code === 1 ? 'plan.geoDenied' : error.code === 3 ? 'plan.geoTimeout' : 'plan.geoError');
        locating.set(false);
      },
      { timeout: 8000, enableHighAccuracy: true },
    );
  }

  function setPickMode(side: Side | null): void {
    pickMode.set(side);
    hooks.picking(Boolean(side));
    if (side && isNarrow()) hooks.sheet.set('peek');
  }

  async function mapClicked(rawLat: number, rawLon: number): Promise<void> {
    const side = pickMode.now;
    if (!side) return;
    const lat = Number(rawLat.toFixed(6));
    const lon = Number(rawLon.toFixed(6));
    const el = input(side);
    hooks.pin(side, lat, lon);
    forgetEndpoint(el);
    el.dataset.lat = String(lat);
    el.dataset.lon = String(lon);
    el.value = `${lat.toFixed(4)}, ${lon.toFixed(4)}`;
    clearError(side);
    setPickMode(null);
    if (isNarrow()) hooks.sheet.set('split');
    try {
      const found = stopsOf(await pickRequest.json<PlanNearbyResponse>(`/api/stops/nearby?lat=${lat}&lon=${lon}&radius=150&departures=false&limit=1`))[0];
      if (found?.name && el.dataset.lat === String(lat) && el.dataset.lon === String(lon)) {
        el.value = found.name;
        if (found.id && (Number(found.distanceMeters) || 0) <= 60) el.dataset.stopId = found.id;
      }
    } catch { /* the coordinates name the point */ }
    searchIfFilled();
  }

  const walking = () => ({
    walkingSpeed: Number(refs.speed?.value) || 80,
    maxWalkingDistance: Number(refs.maxWalk?.value) || 2000,
  });

  const saved = (side: Side) => {
    const value = input(side).value.trim();
    return { query: value, name: value, ...input(side).dataset };
  };

  /** What the journey library records or saves. */
  function trip(): TripForm {
    return {
      from: saved('origin'),
      to: saved('dest'),
      walking: walking(),
      preference: hooks.preference.now,
      date: refs.date?.value || null,
      time: refs.time?.value || null,
      arrive: hooks.timeMode.now === 'arrive',
      ...hooks.wishes.now.now,
    };
  }

  /** Fills the form from a link, without searching. */
  function fill(link: TripLink): void {
    for (const [side, end] of [['origin', link.from], ['dest', link.to]] as const) {
      const el = input(side);
      forgetEndpoint(el);
      el.value = end.text;
      setData(el, 'lat', end.lat);
      setData(el, 'lon', end.lon);
      setData(el, 'stopId', end.stopId);
    }
    if (link.date) refs.date!.value = link.date;
    if (link.time) refs.time!.value = link.time;
    // What a link does not say is as usual (tripHash), whatever was chosen here before.
    refs.maxWalk!.value = link.maxWalk || '2000';
    refs.speed!.value = link.speed || '80';
    hooks.preference.set(link.preference ?? 'fastest');
    hooks.timeMode.set(link.timeMode);
    hooks.wishes.set({ without: link.without, stepFree: link.stepFree });
  }

  /** Whether the hour asked for is said. A date left out is today; leaving, an hour left out is now. */
  function momentReady(): boolean {
    if (hooks.timeMode.now === 'now') return true;
    const today = dateAndHour(Date.now());
    refs.date!.value ||= today.date;
    if (hooks.timeMode.now === 'future') refs.time!.value ||= today.time;
    if (refs.time!.value) return true;
    hooks.sheet.options.set(true);
    flush();
    refs.time!.reportValidity();
    return false;
  }

  /** The next search is for that moment. */
  function setMoment(mode: Exclude<TimeMode, 'now'>, at: number): void {
    const { date, time } = dateAndHour(at);
    refs.date!.value = date;
    refs.time!.value = time;
    hooks.timeMode.set(mode);
  }

  /** The trip starts now at another stop, at the time one gets there. */
  function startFrom(stop: PlanStop, at: number): void {
    const el = input('origin');
    forgetEndpoint(el);
    el.value = stop.name;
    setData(el, 'lat', stop.lat === undefined ? null : String(stop.lat));
    setData(el, 'lon', stop.lon === undefined ? null : String(stop.lon));
    if (at > Date.now() + 60000) setMoment('future', Math.ceil(at / 60000) * 60000);
    else hooks.timeMode.set('now');
  }

  function apply(journey: Journey): void {
    for (const [side, endpoint] of [['origin', journey.from], ['dest', journey.to]] as const) {
      const el = input(side);
      forgetEndpoint(el);
      el.value = endpoint.name || endpoint.query;
      for (const key of KEYS) {
        const value = endpoint[key];
        if (value !== null && value !== undefined) el.dataset[key] = String(value);
      }
      if (el.value.trim()) clearError(side);
    }
    refs.speed!.value = String(journey.walkingSpeed || 80);
    refs.maxWalk!.value = String(journey.maxWalkingDistance || 2000);
    hooks.preference.set(journey.preference || 'fastest');
    if (journey.departureDate) refs.date!.value = journey.departureDate;
    if (journey.departureTime) refs.time!.value = journey.departureTime;
    flush();
    const timed = journey.departureDate || journey.departureTime;
    hooks.timeMode.set(!timed ? 'now' : journey.arriveBy ? 'arrive' : 'future');
    hooks.wishes.set({ without: journey.without ?? [], stepFree: Boolean(journey.stepFree) || hooks.wishes.now.now.stepFree });
    hooks.search();
  }

  return {
    refs,
    errors,
    pickMode,
    locating,
    data,
    filled,
    searchIfFilled,
    validate,
    momentReady,
    swap,
    locate,
    setPickMode,
    mapClicked,
    clearError,
    trip,
    fill,
    setMoment,
    startFrom,
    apply,
    dispose(): void {
      gpsRequest.dispose();
      pickRequest.dispose();
    },
  };
}

export type Endpoints = ReturnType<typeof createEndpoints>;
