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
  departureTime?: string | null;
  isRealTime?: boolean;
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
}

export interface PlanWalk {
  distanceMeters: number;
  walkingMinutes: number;
  approximate?: boolean;
  from?: [number, number];
  to?: [number, number];
  fromName?: string;
  toName?: string;
  polyline?: [number, number][];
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
  type?: string;
  totalDurationMins: number;
  arrivalAt?: string | number | null;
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
  transferWalk?: PlanWalk | null;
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
