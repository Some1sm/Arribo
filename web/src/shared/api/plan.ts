/** GET /api/mataro/plan: the journey planner. */
import type { DayNote, StopNotice } from './service';

export interface PlanStop {
  id?: string;
  name: string;
  code?: string | number;
  mouteStopId?: string;
  lat?: number;
  lon?: number;
  latitude?: number;
  longitude?: number;
}

export interface PlanLeg {
  agencyId?: string;
  lineCode: string;
  lineId?: string;
  lineColor?: string | null;
  color?: string | null;
  destination?: string;
  direction?: string | number | null;
  fromStop: PlanStop;
  toStop: PlanStop;
  tripId?: string;
  boardAt?: string;
  alightAt?: string;
  departureTime?: string | null;
  isRealTime?: boolean;
  delayMinutes?: number;
  delaySeconds?: number;
  /** The bus of the ride before, which goes on: nobody gets off. */
  staysOn?: boolean;
  /** Said by /api/plan/live. */
  canceled?: boolean;
  /** Only the Generalitat's timetable has this bus. */
  unconfirmed?: boolean;
  /** The timetable may not hold that day. */
  holiday?: DayNote['kind'];
  notice?: DayNote;
  /** A bus that the timetable has in the place of a train. */
  replacementBus?: boolean;
  nextDepartureMins?: number | null;
  stopsCount?: number;
  stopCount?: number;
  travelTimeMins?: number;
  durationMinutes?: number;
  polyline?: [number, number][];
  intermediateStops?: PlanStop[];
  /** Without steps, when it was asked for. */
  stepFree?: { from: StepFree; to: StepFree; vehicle: StepFree };
}

export type StepFree = 'yes' | 'partly' | 'no' | 'unknown';

export interface PlanWalk {
  distanceMeters: number;
  walkingMinutes: number;
  durationSeconds?: number;
  approximate?: boolean;
  from?: [number, number];
  to?: [number, number];
  fromName?: string;
  toName?: string;
  polyline?: [number, number][];
}

/** Another trip by the same lines. */
export interface PlanTime {
  departAt: string;
  arrivalAt: string;
}

/** A change between two rides. */
export interface PlanConnection {
  walk?: PlanWalk | null;
  minutes: number;
  seconds: number;
  /** The least it takes, the walk included. */
  needSeconds: number;
  atRisk: boolean;
  /** Of the ride before, when it puts the change at risk. */
  lateMinutes?: number;
  /** For who misses it: null when there is none, absent when nobody looked. */
  next?: (PlanTime & { lineCode: string; lineColor?: string | null }) | null;
  /** Said by /api/plan/live: the next ride leaves before one gets there. */
  missed?: boolean;
}

/** GET /api/plan/live: how a trip is going. */
export interface PlanLive {
  success?: boolean;
  legs: { boardAt: string; alightAt: string; isRealTime: boolean; delayMinutes: number; canceled: boolean }[];
  connections: PlanConnection[];
  canceled: boolean;
  missed: boolean;
}

export interface PlanFare {
  cheapestSingle?: { price: number } | null;
  perTripWithTen?: { price: number } | null;
  zones?: { count?: number } | null;
  validFrom?: string;
  needsRevalidation?: boolean;
}

export interface PlanNotice extends Partial<Omit<StopNotice, 'title' | 'url'>> {
  title: string;
  url?: string;
}

export interface Itinerary {
  id?: string;
  /** The trip asked for by its id. */
  linked?: boolean;
  type?: string;
  totalDurationMins: number;
  arrivalAt?: string | number | null;
  requestedDepartureAt?: string | null;
  /** The hour to arrive by, when that was asked. */
  requestedArrivalAt?: string | null;
  walkingMinutes?: number;
  waitMinutes?: number;
  rideMinutes?: number;
  timingSource?: string;
  isRealTime?: boolean;
  nextDepartureMinutes?: number | null;
  nextDepartureMins?: number | null;
  co2SavedGrams?: number;
  co2Formatted?: string;
  transitDistanceKm?: number | string;
  fare?: PlanFare | null;
  walkToFirstStop?: PlanWalk | null;
  /** Only the first change's: `connections` has them all. */
  transferWalk?: PlanWalk | null;
  connections?: PlanConnection[];
  nextOne?: PlanTime | null;
  lastOne?: PlanTime | null;
  isLast?: boolean;
  walkFromLastStop?: PlanWalk | null;
  notices?: PlanNotice[];
  legs: PlanLeg[];
}

export interface LeftOut {
  reason: 'expired' | 'missing';
  names: string[];
}

export interface PlanResponse {
  success?: boolean;
  error?: string;
  message?: string;
  itineraries?: Itinerary[];
  /** Offered apart: a train whose seat is booked, or a bus only one of its line's two timetables has. */
  toCheck?: Itinerary[];
  /** Operators at either end that are not in the answer: their timetable has ended or lacks the day. */
  leftOut?: LeftOut[];
  arriveBy?: string;
  /** Nobody gets there by then: these are the soonest. */
  tooLate?: boolean;
  originStop?: PlanStop | null;
  destStop?: PlanStop | null;
}

/** GET /api/search/stops. */
export interface SearchStop {
  id: string;
  name: string;
  code?: string;
  zone?: string;
  directionText?: string;
  lat?: number;
  lon?: number;
}

export interface SearchStreet {
  name: string;
  subtitle?: string;
  cityName?: string;
  lat?: number;
  lon?: number;
  nearestStop?: { id?: string } | null;
}

export interface SearchStopsResponse {
  stops?: SearchStop[];
  streets?: SearchStreet[];
}

/** GET /api/stops/nearby with `departures=false`: some answers wrap the list in `data`. */
export interface PlanNearbyResponse {
  data?: { stops?: PlanNearbyStop[] };
  stops?: PlanNearbyStop[];
}

export interface PlanNearbyStop {
  id: string;
  name: string;
  distanceMeters?: number;
}
