/** GET /api/analytics/compare and /speeds: lines side by side, and real against scheduled speeds. */
import type { N, Tier } from './analytics';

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
}

export interface SpeedDirection {
  directionId: number;
  headsign?: string;
  total: SpeedFigures;
  /** Sections nothing passed over yet. */
  missing: number;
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
