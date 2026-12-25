/** /api/line/:id, its target ETA, a vehicle's trail and /api/ready. */
import type { Freshable, VehicleIdentity } from '../vehicles';
import type { LineDirection } from './lines';
import type { DayNote } from './service';

/** [lat, lon], as Leaflet wants it. */
export type LatLon = [number, number];

export interface LineStop {
  id?: string;
  mouteStopId?: string;
  gtfsStopId?: string;
  code?: string;
  name: string;
  seq?: number;
  lat: number;
  lon: number;
  zone?: string;
  color?: string;
  isCancelled?: boolean;
  cancelledReason?: string | null;
  [field: string]: unknown;
}

/** A stop the line does not call at for now, and is not among its stops. */
export interface ClosedStop extends LineStop {
  /** Null when either direction may have had it. */
  dirId?: string | null;
  /** The stop it came before; null when its place is not known. */
  beforeId?: string | null;
  /** The one to go to instead. */
  useStop?: { id: string; name: string } | null;
  lang?: string | null;
  url?: string | null;
}

/** A bus or train of a line: measured, extrapolated or timetable-only (see shared/vehicles.ts). */
export interface Vehicle extends VehicleIdentity {
  tripId?: string;
  lineId?: string;
  lineCode?: string;
  lineName?: string;
  direction?: string;
  lat: number;
  lon: number;
  bearing?: number | null;
  speedKmh?: number | null;
  hasSpeed?: boolean;
  delayMins?: number | null;
  hasDelay?: boolean;
  origin?: string;
  destination?: string;
  fromStop?: string;
  toStop?: string;
  toStopId?: string;
  nextStopId?: string;
  fromSeq?: number;
  toSeq?: number;
  currentStopSeq?: number;
  secondsToNextStop?: number | null;
  /** Along the route, when the operator predicts no time. */
  nextStopMeters?: number | null;
  stale?: boolean;
  positionSource?: string;
  lastUpdate?: number | string | null;
  lastSeen?: number | string | null;
  recordedAt?: number | string | null;
  timestamp?: number | string | null;
  [field: string]: unknown;
}

export interface DelayStats {
  totalVisits?: number;
  totalSamples?: number;
  avgDelayMins?: number;
  latePct?: number;
  [field: string]: unknown;
}

export interface Disruption {
  id?: string;
  title?: string;
  description?: string;
  linesAffected?: string[];
  affectedLines?: string;
  agency?: string;
  severity?: string;
  isSpecific?: boolean;
  url?: string;
  expiresAt?: string;
  active?: boolean;
  [field: string]: unknown;
}

export interface DirectionShape {
  dirId?: string;
  name?: string;
  polyline?: LatLon[];
  coords?: LatLon[];
  stops?: LineStop[];
}

export interface LineData {
  id?: string;
  lineId?: string;
  lineRef?: string;
  code?: string;
  name?: string;
  color?: string;
  textColor?: string;
  agency?: string;
  agencyId?: string;
  operatorWebsite?: string;
  direction?: string;
  directions?: LineDirection[];
  stops?: LineStop[];
  closedStops?: ClosedStop[];
  coords?: LatLon[] | null;
  polyline?: LatLon[] | null;
  secondaryCoords?: LatLon[] | null;
  secondaryStops?: LineStop[] | null;
  secondaryColor?: string | null;
  allDirections?: DirectionShape[];
  geometrySource?: string;
  geometryEstimated?: boolean;
  activeBuses?: Vehicle[];
  disruptions?: Disruption[];
  delayStats?: DelayStats | null;
  calendarInfo?: { calendarTag?: string };
  serviceStatus?: { calendarTag?: string };
  [field: string]: unknown;
}

export interface Departure extends Freshable {
  lineId?: string;
  lineCode?: string;
  destination?: string;
  direction?: string;
  directionId?: string;
  departureTime?: string;
  scheduledTime?: string;
  expectedIso?: string;
  minutesAway?: number | null;
  delayMinutes?: number | null;
  delayStatus?: string;
  isRegulating?: boolean;
  isToday?: boolean;
  isFirstOfDay?: boolean;
  /** Worked out from the stops around it: the operator does not publish this stop's times. */
  isApproximate?: boolean;
  /** YYYY-MM-DD, only of those hours away or on another day. */
  date?: string;
  /** Its trip should be on the road, others of the line are seen and it is not: never counted down. */
  notSeen?: boolean;
  vehicleId?: string | null;
  tripId?: string | null;
  busCoords?: { lat: number; lon: number } | null;
  statusText?: string;
  [field: string]: unknown;
}

/** /api/line/:id/target-eta: the arrivals of one stop. */
export interface TargetEta {
  targetStop: LineStop;
  nextBus: Departure | null;
  upcomingDepartures: Departure[];
  allDepartures?: Departure[];
  serviceStatus?: { isOperating?: boolean; period?: string; firstServiceTomorrow?: string; statusText?: string };
  calendarInfo?: { calendarTag?: string };
  /** Why its timetable times are not certain today. */
  holiday?: DayNote;
  /** The operator is slow: these are the timetable's times, ask again. */
  livePending?: boolean;
  [field: string]: unknown;
}

export interface Answer<T> {
  success?: boolean;
  data?: T;
}

export interface ReadyResponse {
  status?: string;
  fleet?: { anomaly?: string | null };
  upstream?: { canaryOk?: boolean };
}

export const linePath = (lineId: string, rest = '') => `/api/line/${encodeURIComponent(lineId)}${rest}`;

/** The id a stop goes by in every request and data attribute. */
export const stopId = (stop: LineStop | null | undefined): string => String(stop?.id || stop?.mouteStopId || stop?.code || '');
export const vehicleKey = (v: Vehicle): string => String(v.vehicleId || v.tripId || '');
