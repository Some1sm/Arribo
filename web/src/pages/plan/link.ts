/**
 * A link to one route, as the MCP endpoint gives (app/mcptrip.go) and the share button makes:
 * `/plan#from=…&fromLat=…&fromLon=…&to=…&trip=…&at=16:51`. It is all in the fragment because a
 * browser does not send that part to any server, and it may say where somebody is.
 */
import type { Itinerary } from '../../shared/api/plan';
import type { EndpointData, Preference, SearchForm, TimeMode } from './query';
import { dateAndHour, leavesAt } from './when';
import type { Wishes } from './wishes';

export interface LinkEnd {
  text: string;
  lat?: string;
  lon?: string;
  stopId?: string;
}

export interface TripLink extends Wishes {
  from: LinkEnd;
  to: LinkEnd;
  timeMode: TimeMode;
  date: string;
  time: string;
  preference: Preference | null;
  maxWalk: string;
  speed: string;
  /** The itinerary's id and the clock time of its first departure. */
  trip: string;
  at: string;
}

const PREFERENCES: readonly string[] = ['fastest', 'least_walking', 'direct_only'];
const DATE = /^\d{4}-\d{2}-\d{2}$/;
const HOUR = /^\d{2}:\d{2}$/;
/** A trip this many minutes from the one linked is another one. */
const SAME_TRIP_MIN = 15;
/** Asked from a little before it leaves, the trip is among the first. */
const BEFORE_MS = 120000;

export function parseTripLink(hash: string): TripLink | null {
  const params = new URLSearchParams(hash.replace(/^#/, ''));
  const get = (name: string) => params.get(name)?.trim() ?? '';
  const matching = (name: string, shape: RegExp) => (shape.test(get(name)) ? get(name) : '');
  const end = (side: 'from' | 'to'): LinkEnd | null => {
    const [lat, lon] = [get(`${side}Lat`), get(`${side}Lon`)];
    const isPoint = lat !== '' && lon !== '' && Math.abs(Number(lat)) <= 90 && Math.abs(Number(lon)) <= 180;
    const text = get(side) || (isPoint ? `${Number(lat).toFixed(4)}, ${Number(lon).toFixed(4)}` : '');
    const stopId = matching(`${side}Stop`, /^[\w.:|-]{1,80}$/);
    if (!text) return null;
    return { text, ...(isPoint && { lat: String(Number(lat)), lon: String(Number(lon)) }), ...(stopId && { stopId }) };
  };
  const [from, to] = [end('from'), end('to')];
  if (!from || !to) return null;
  const walk = Number(get('maxWalkingDistance'));
  const arrive = matching('arrivalTime', HOUR);
  const time = arrive || matching('departureTime', HOUR);
  const date = matching(arrive ? 'arrivalDate' : 'departureDate', DATE);
  return {
    from,
    to,
    timeMode: arrive ? 'arrive' : date || time ? 'future' : 'now',
    date,
    time,
    preference: PREFERENCES.includes(get('preference')) ? get('preference') as Preference : null,
    maxWalk: walk >= 50 && walk <= 5000 ? String(walk) : '',
    speed: matching('walkingSpeed', /^(50|80|100)$/),
    without: matching('without', /^[a-z0-9_]{1,80}(,[a-z0-9_]{1,80}){0,19}$/).split(',').filter(Boolean),
    stepFree: get('stepFree') === '1',
    trip: get('trip'),
    at: matching('at', HOUR),
  };
}

/** The fragment that opens one trip of an answer, on its day. */
export function tripHash(form: SearchForm, itinerary: Itinerary): string {
  const params = new URLSearchParams();
  const end = (side: 'from' | 'to', { value, stopId, lat, lon }: EndpointData) => {
    params.set(side, value);
    if (stopId) params.set(`${side}Stop`, stopId);
    if (lat && lon) {
      params.set(`${side}Lat`, lat);
      params.set(`${side}Lon`, lon);
    }
  };
  end('from', form.from);
  end('to', form.to);
  // By its timetable: how late it is today is of no use tomorrow.
  const late = (itinerary.legs[0]?.isRealTime && itinerary.legs[0].delaySeconds || 0) * 1000;
  const boards = Date.parse(itinerary.legs[0]?.boardAt ?? '');
  if (Number.isFinite(boards)) {
    // Asked as it was found: the trips to arrive by an hour are looked for in another way.
    const arrives = new Date(itinerary.arrivalAt ?? NaN).getTime();
    const [side, moment] = form.timeMode === 'arrive' && Number.isFinite(arrives)
      ? ['arrival', arrives - Math.min(0, late) + BEFORE_MS] as const
      : ['departure', leavesAt(itinerary) - Math.max(0, late) - BEFORE_MS] as const;
    const asked = dateAndHour(moment);
    params.set(`${side}Date`, asked.date);
    params.set(`${side}Time`, asked.time);
    params.set('at', dateAndHour(boards - late).time);
  }
  if (itinerary.id) params.set('trip', String(itinerary.id));
  if (form.preference !== 'fastest') params.set('preference', form.preference);
  if (form.maxWalk && form.maxWalk !== '2000') params.set('maxWalkingDistance', form.maxWalk);
  if (form.walkingSpeed && form.walkingSpeed !== '80') params.set('walkingSpeed', form.walkingSpeed);
  if (form.without.length) params.set('without', form.without.join());
  if (form.stepFree) params.set('stepFree', '1');
  return `#${params}`;
}

const minutes = (clock: string | null | undefined) => (clock && /^\d{1,2}:\d{2}/.test(clock) ? Number(clock.split(':')[0]) * 60 + Number(clock.slice(-2)) : NaN);

/** An id without the operators' numbers of the trips, which are others in each timetable they publish (FGC's have a "|"). */
const shape = (id: string) => {
  const rides: string[] = [];
  let ride = '';
  for (const part of id.replace(/^rail\|/, '').split('|')) {
    ride += part;
    const parts = ride.split(':');
    if (parts.length > 4) rides.push([parts[0], parts[1], ...parts.slice(-2)].join(':'));
    ride = parts.length > 4 ? '' : `${ride}|`;
  }
  return rides.join('|') + ride;
};

/** Where the link's trip is among those found: the same lines and stops, at that time. -1 when it is not there. */
export function linkedIndex(itineraries: readonly Itinerary[], { trip, at }: TripLink): number {
  if (!trip) return 0;
  const said = itineraries.findIndex((itinerary) => itinerary.linked);
  if (said >= 0) return said;
  let best = -1;
  let bestGap = Infinity;
  itineraries.forEach((itinerary, index) => {
    const id = String(itinerary.id ?? '');
    if (shape(id) !== shape(trip)) return;
    const apart = Math.abs(minutes(itinerary.legs?.[0]?.departureTime) - minutes(at));
    const gap = (Number.isNaN(apart) ? 0 : Math.min(apart, 1440 - apart)) + (id === trip ? 0 : 0.5);
    if (gap <= SAME_TRIP_MIN && gap < bestGap) [best, bestGap] = [index, gap];
  });
  return best;
}
