/** The "stops near me / in this zone" state of the home page. */
import { createSignal } from 'solid-js';
import { isAbortError, LatestRequest } from '../api/client';
import { nearbyStopsUrl, type NearbyStop, type NearbyStopsResponse } from '../api/places';
import { isKey, t, type Key } from '../i18n/runtime';

export interface Zone {
  lat: number;
  lon: number;
  radius: number;
  label: string;
  /** Set when the label is one of ours, so it follows the language. */
  labelKey?: Key | null;
}

export type NearbyState =
  | { status: 'closed' }
  | ({ status: 'loading' | 'empty' | 'error' } & Zone)
  | ({ status: 'stops'; stops: NearbyStop[] } & Zone);

export function formatZoneRadius(meters: unknown): string {
  const m = Math.round(Number(meters) || 800);
  return m >= 1000 ? `${(m / 1000).toFixed(m % 1000 === 0 ? 0 : 1)} km` : `${m} m`;
}

/** The zone's name in the current language. Reactive. */
export function zoneName(zone: Zone): string {
  const key = zone.labelKey;
  if (key && isKey(key)) return t(key as 'stopFeat.nearbyDefault');
  return zone.label || t('stopFeat.nearbyDefault');
}

/** Longer than a minute, which is how often they are asked. */
const OLD_MS = 90_000;
const NEW_MS = 10_000;

export function createNearby() {
  const [state, setState] = createSignal<NearbyState>({ status: 'closed' });
  const request = new LatestRequest();
  let shownAt = 0;
  const ask = (zone: Zone) => request.json<NearbyStopsResponse>(nearbyStopsUrl(zone.lat, zone.lon, zone.radius, 24)).then((res) => {
    const stops = res?.stops ?? [];
    shownAt = Date.now();
    setState(stops.length ? { status: 'stops', stops, ...zone } : { status: 'empty', ...zone });
  });

  return {
    state,
    close(): void {
      request.cancel();
      setState({ status: 'closed' });
    },
    dispose: () => request.dispose(),
    async load(lat: number, lon: number, label = '', radius = 800, labelKey: Key | null = null): Promise<void> {
      const zone: Zone = {
        lat,
        lon,
        radius: Math.max(100, Math.min(10000, Math.round(Number(radius) || 800))),
        label,
        labelKey: labelKey ?? (label ? null : 'stopFeat.nearbyDefault'),
      };
      setState({ status: 'loading', ...zone });
      try {
        await ask(zone);
      } catch (err) {
        if (isAbortError(err)) return;
        console.error('Nearby stops fetch error:', err);
        setState({ status: 'error', ...zone });
      }
    },
    /** Asks for the minutes of the stops on the screen again. */
    async refresh(now: NearbyState): Promise<void> {
      if (now.status !== 'stops' || Date.now() - shownAt < NEW_MS) return;
      const { status: _status, stops, ...zone } = now;
      // Minutes counted before a pause are not shown while the new ones come.
      if (Date.now() - shownAt > OLD_MS && stops.some((s) => s.departures?.length)) {
        setState({ status: 'stops', stops: stops.map((s) => ({ ...s, departures: [] })), ...zone });
      }
      await ask(zone).catch(() => { /* asked again in a minute */ });
    },
  };
}

export type Nearby = ReturnType<typeof createNearby>;
