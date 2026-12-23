/** GET /api/analytics/compare and /speeds: lines side by side, and real against scheduled speeds. */
import type { N, Tier } from './analytics';
import type { LatLon } from './line';

export interface ComparedLine {
  agencyId: string;
  line: string;
  operator: string;
  tier?: Tier;
  samples: number;
  avgDelay?: N;
  medianDelay?: N;
  p90Delay?: N;
  onTimePct?: N;
  earlyPct?: N;
  latePct?: N;
  firstTs?: N;
  lastTs?: N;
  byHour?: Array<{ hour: string; samples: number; avgDelay: N; onTimePct: N }>;
}

export interface CompareResponse {
  success: boolean;
  hours: number;
  onTimeMinMins: number;
  onTimeMaxMins: number;
  lines: ComparedLine[];
}

export interface SpeedFigures {
  held?: number;
  metres?: number;
  scheduledSec?: N;
  realSec?: N;
  scheduledKmh?: N;
  realKmh?: N;
}

export interface SpeedSection extends SpeedFigures {
  from: string;
  to: string;
  runs: number;
  /** Where it begins and ends. */
  fromAt?: LatLon;
  toAt?: LatLon;
  /** km/h allowed on the way, the lowest and the highest that matter; absent when not known. */
  limitLow?: number;
  limitHigh?: number;
  /** % of the way whose limit is on the map; the rest is the general one for its kind of road. */
  limitKnownPct?: number;
  /** The timetable asks for more than the limits allow. */
  overLimit?: boolean;
}

export interface SpeedDirection {
  directionId: number;
  headsign?: string;
  total: SpeedFigures & { limitKmh?: N };
  /** Sections nothing passed over yet. */
  missing: number;
  /** Sections whose timetable asks for more than the limits allow. */
  overLimit?: number;
  sections: SpeedSection[];
}

export interface SpeedsResponse {
  success: boolean;
  agencyId: string;
  line: string;
  days: number;
  since: string;
  /** Where the real times come from; null: this operator gives nothing to measure. */
  basis: 'gps' | 'gps_sparse' | 'predicted' | null;
  directions: SpeedDirection[];
}
