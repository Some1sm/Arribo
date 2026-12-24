/** GET /api/analytics/arrivals: how far the arrival times were from when the vehicle passed. */
import { fetchShared } from './client';

export interface ArrivalFigures {
  samples: number;
  /** Half of the errors are smaller. */
  typicalMins: number;
  /** Above 0: it comes later than said. */
  biasMins: number;
  worstTenthMins: number;
}

export interface ArrivalAhead {
  minutes: number;
  shown: ArrivalFigures | null;
  operator: ArrivalFigures | null;
  ours: ArrivalFigures | null;
  timetable: ArrivalFigures | null;
}

export interface ArrivalOperator {
  agencyId: string;
  name: string;
  /** last_prediction: no positions; the last time predicted stands for the pass. */
  measuredWith: 'gps' | 'last_prediction';
  ahead: ArrivalAhead[];
}

export interface ArrivalsResponse {
  success: boolean;
  since: string | null;
  operators: ArrivalOperator[];
}

export function fetchArrivals(): Promise<ArrivalsResponse | null> {
  return fetchShared<ArrivalsResponse>('arrivals', '/api/analytics/arrivals', { ttlMs: 60000 });
}
