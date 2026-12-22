/**
 * A link to one route, as the MCP endpoint gives (app/mcptrip.go):
 * `/plan#from=…&fromLat=…&fromLon=…&to=…&trip=…&at=16:51`. It is all in the fragment because a
 * browser does not send that part to any server, and it may say where somebody is.
 */
import type { Itinerary } from '../../shared/api/plan';
import type { Preference } from './query';

export interface LinkEnd {
  text: string;
  lat?: string;
  lon?: string;
}

export interface TripLink {
  from: LinkEnd;
  to: LinkEnd;
  date: string;
  time: string;
  preference: Preference | null;
  maxWalk: string;
  /** The itinerary's id and the clock time of its first departure. */
  trip: string;
  at: string;
}

const PREFERENCES: readonly string[] = ['fastest', 'least_walking', 'direct_only'];

export function parseTripLink(hash: string): TripLink | null {
  const params = new URLSearchParams(hash.replace(/^#/, ''));
  const get = (name: string) => params.get(name)?.trim() ?? '';
  const matching = (name: string, shape: RegExp) => (shape.test(get(name)) ? get(name) : '');
  const end = (side: 'from' | 'to'): LinkEnd | null => {
    const [lat, lon] = [get(`${side}Lat`), get(`${side}Lon`)];
    const isPoint = lat !== '' && lon !== '' && Math.abs(Number(lat)) <= 90 && Math.abs(Number(lon)) <= 180;
    const text = get(side) || (isPoint ? `${Number(lat).toFixed(4)}, ${Number(lon).toFixed(4)}` : '');
    if (!text) return null;
    return isPoint ? { text, lat: String(Number(lat)), lon: String(Number(lon)) } : { text };
  };
  const [from, to] = [end('from'), end('to')];
  if (!from || !to) return null;
  const walk = Number(get('maxWalkingDistance'));
  return {
    from,
    to,
    date: matching('departureDate', /^\d{4}-\d{2}-\d{2}$/),
    time: matching('departureTime', /^\d{2}:\d{2}$/),
    preference: PREFERENCES.includes(get('preference')) ? get('preference') as Preference : null,
    maxWalk: walk >= 50 && walk <= 5000 ? String(walk) : '',
    trip: get('trip'),
    at: matching('at', /^\d{2}:\d{2}$/),
  };
}

const minutes = (clock: string | null | undefined) => (clock && /^\d{1,2}:\d{2}/.test(clock) ? Number(clock.split(':')[0]) * 60 + Number(clock.slice(-2)) : NaN);

/** Where the link's trip is among those found: the same lines and stops, at the nearest time. */
export function linkedIndex(itineraries: readonly Itinerary[], { trip, at }: TripLink): number {
  let best = 0;
  let bestGap = Infinity;
  itineraries.forEach((itinerary, index) => {
    if (String(itinerary.id ?? '') !== trip) return;
    const apart = Math.abs(minutes(itinerary.legs?.[0]?.departureTime) - minutes(at));
    const gap = Number.isNaN(apart) ? 720 : Math.min(apart, 1440 - apart);
    if (gap < bestGap) [best, bestGap] = [index, gap];
  });
  return best;
}
