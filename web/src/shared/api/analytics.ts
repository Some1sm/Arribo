/** The Observatori's answers: /api/analytics/*, /api/data-health and /api/moventis. */

export type Tier = 'measured' | 'predicted' | 'timetable';
export type N = number | null;

export interface HourBucket {
  hour?: string | number;
  timeWindow?: string;
  sampleCount?: number;
  visitCount?: number;
  avgDelay?: N;
  maxDelay?: N;
  latePercentage?: N;
  severeLatePct?: N;
}

export interface StopDelay {
  stopId?: string;
  stopName: string;
  lineCode: string;
  agency?: string;
  agencyId?: string;
  arrivalCount?: number;
  visitCount?: number;
  sampleCount?: number;
  avgDelay: number;
  maxDelay?: number;
  onTimePct?: N;
  severeLatePct?: number;
  isBottleneck?: boolean;
  criticalHour?: string;
  criticalHourAvgDelay?: number;
  hourly?: HourBucket[] | null;
  onTimeMaxMins?: number;
  severeLateMins?: number | undefined;
  /** From this average the stop is a bottleneck: the operator's own rule. */
  bottleneckMins?: number;
  tier?: Tier;
}

export interface LineDelay {
  lineCode: string;
  name?: string;
  agency?: string;
  agencyId?: string;
  sampleCount?: number;
  visitCount?: number;
  avgDelay?: number;
  maxDelay?: number;
  onTimePercentage?: N;
  earlyPercentage?: number;
  latePercentage?: number;
  onTimeMaxMins?: number;
  tier?: Tier;
}

export interface AgencyStats {
  agency?: string;
  agencyId?: string;
  mode?: string;
  linesCount?: number;
  totalVisits?: number;
  totalSamples?: number;
  avgDelay?: N;
  maxDelay?: N;
  onTimePct?: N;
  earlyPct?: number;
  latePct?: number;
  cancelled?: N;
  onTimeMaxMins?: number;
  tier?: Tier;
}

export interface PeakStop {
  stopName: string;
  lineCode: string;
  agencyId?: string;
  avgDelay: number;
  arrivalCount?: number;
}

export interface PeakHour {
  hour?: string | number;
  timeWindow?: string;
  avgDelay: number;
  latePercentage?: number;
  sampleCount?: number;
  severeFrom?: number;
  worstStopsDuringHour?: PeakStop[];
}

export interface DelayComparison {
  hasData?: boolean;
  method?: string;
  comparedVisits?: number;
  agreementPct?: N;
  operatorAvgDelay?: N;
  measuredAvgDelay?: N;
  biasMins?: N;
  tripConfirmedPct?: N;
  tripConfirmedVisits?: number;
  tripCheckedVisits?: number;
  byLine?: Array<{ lineCode: string; comparedVisits?: number; agreementPct?: N; biasMins?: N; tripConfirmedPct?: N }>;
  byHour?: Array<{ hour: string | number; comparedVisits: number; agreementPct?: N }>;
}

export interface ReportSummary {
  totalRecordedArrivals?: number;
  totalStopVisits?: number;
  totalSamples?: number;
  monitoredLinesCount?: number;
  hoursAnalyzed?: number;
  networkPunctualityPct?: N;
  earlyPct?: N;
  latePct?: N;
  networkAvgDelay?: N;
  networkMaxDelay?: N;
  samplingBreakdown?: { totalSamples?: number; nonRealtimeSamples?: number; nonRealtimePct?: number };
  delayMeasurementComparison?: DelayComparison;
}

export interface JournalismReport {
  meta?: { generatedAt?: string | number };
  summary?: ReportSummary;
  hourlyDelays?: HourBucket[];
  peakHours?: PeakHour[];
  rankingMostDelayed?: LineDelay[];
  allStopDelays?: StopDelay[];
  rankingWorstStops?: StopDelay[];
  agencyStats?: AgencyStats[];
}

export interface JournalismResponse extends JournalismReport {
  success?: boolean;
  report?: JournalismReport;
}

export interface BottleneckRule {
  avgDelayMins?: number;
  severeLatePct?: number;
}

/** `allStopDelays` is only the hundred worst: how many there are. */
export interface StopTotals {
  stopsTotal?: number;
  bottleneckStopsTotal?: number;
  bottleneckRule?: BottleneckRule;
}

/** One operator of /api/analytics/network: the bus report's shapes, per train operator. */
export interface NetworkOperator extends StopTotals {
  agencyId: string;
  agency: string;
  shortName?: string;
  mode?: string;
  tier?: Tier;
  method?: string;
  onTimeMaxMins?: number;
  severeLateMins?: number;
  staleAfterSec?: number;
  scheduledHours?: number[];
  hourlyDelays?: HourBucket[];
  rankingMostDelayed?: LineDelay[];
  allStopDelays?: StopDelay[];
  agencyStats?: AgencyStats;
  feed?: OperatorFeed | null;
}

export interface NetworkResponse {
  success?: boolean;
  operators?: NetworkOperator[];
}

export interface OperatorFeed {
  vehiclesNow?: number;
  /** False: the feed gives predictions only, and `tripsNow` counts them. */
  positions?: boolean;
  tripsNow?: number;
  fetchAgeSec?: number;
  vehiclesError?: string;
  tripUpdatesError?: string;
  implausibleDropped?: number;
}

export interface OperatorLine {
  line: string;
  avgDelay?: N;
  onTimePct?: N;
  maxDelay?: N;
  visits?: number;
  cancelled?: N;
}

export interface OperatorStation {
  station: string;
  avgDelay?: N;
  onTimePct?: N;
  maxDelay?: N;
  visits?: number;
  onProfile?: boolean;
}

export interface TrendDay {
  date: string;
  onTimePct?: N;
  avgDelay?: N;
  visits?: number;
  observations?: number;
  cancelled?: N;
  partial?: boolean;
  partialReason?: string;
}

export interface Trend {
  success?: boolean;
  onTimeMaxMins?: number;
  firstDate?: string;
  from: string;
  to: string;
  daily?: TrendDay[];
  cancellationsSince?: string;
  total?: { onTimePct?: N; avgDelay?: N; daysWithData?: number; visits?: number; cancelled?: N };
}

export interface Operator {
  id: string;
  name: string;
  shortName?: string;
  mode?: string;
  tier?: Tier;
  method?: string;
  source?: string;
  visits?: number;
  observations?: number;
  trains?: number;
  vehicles?: number;
  trips?: number;
  onTimePct?: N;
  avgDelay?: N;
  maxDelay?: N;
  cancelled?: N;
  onTimeMaxMins?: number;
  hasHistory?: boolean;
  feed?: OperatorFeed | null;
  buckets?: { early?: number; onTime?: number; late15?: number; late30?: number; late60?: number; lateOver60?: number };
  lines?: OperatorLine[];
  /** Lines whose delay cannot be known: no telling which trip a bus is on. */
  unknownLines?: string[];
  worstStations?: OperatorStation[];
  trend?: Trend;
}

export interface OperatorsResponse {
  success?: boolean;
  generatedAt?: string | number;
  operators?: Operator[];
}

export interface LineDetail {
  success?: boolean;
  agencyId: string;
  line: string;
  visits?: number;
  onTimeMaxMins?: number;
  stationOrder?: string;
  byHour?: Array<{ hour: number; avgDelay?: N; visits?: number }>;
  stations: OperatorStation[];
}

/* Moventis (/api/moventis?hours=H&includeVehicles=false) */

export interface MoventisDelayRow {
  lineCode?: string;
  lineName?: string;
  stopId?: string | number;
  stopName?: string;
  hour?: number | string;
  date?: string;
  timeWindow?: string;
  observations?: number;
  avgDelayMins?: number;
  maxDelayMins?: number;
  onTimePct?: number;
  earlyPct?: number;
  latePct?: number;
  severeLatePct?: number;
  isBottleneck?: boolean;
  criticalHour?: string;
  criticalHourAvgDelay?: number;
  hourly?: HourBucket[];
}

export interface Moventis {
  success?: boolean;
  enabled?: boolean;
  lines?: Array<{ code: string; name?: string; color?: string; lineRef?: string; routes?: Array<{ dest?: string; stops?: number }> }>;
  vehicles?: Array<{ lineCode: string }>;
  vehicleCount?: number;
  vehicleCountsByLine?: Record<string, number>;
  status?: {
    lastOkAt?: string | number | null;
    lastError?: string | null;
    backoffSec?: number;
    throttled?: number;
    requestGapSec?: number;
    sampledStops?: number;
    lastCycleSec?: number;
  };
  delays?: StopTotals & {
    summary?: {
      observations?: number;
      onTimeMaxMins?: number;
      linesCount?: number;
      hours?: number;
      onTimePct?: number;
      earlyPct?: number;
      latePct?: number;
      avgDelayMins?: number;
      maxDelayMins?: number;
      buckets?: { early?: number; onTime?: number; late15?: number; late30?: number; late60?: number; lateOver60?: number };
    };
    byHour?: MoventisDelayRow[];
    byStop?: MoventisDelayRow[];
    byLine?: MoventisDelayRow[];
    daily?: MoventisDelayRow[];
  };
}

/* /api/data-health */

export interface DataHealth {
  success?: boolean;
  upstreamCanary?: { ok?: boolean; checkedAt?: string | number; error?: string } | null;
  upstreamKnown?: boolean;
  lastError?: string | null;
  lastErrorAt?: string | number;
  circuitOpen?: boolean;
  fleetAnomaly?: { detected?: boolean; message?: string } | null;
  fleet?: {
    totalLiveGps?: number;
    totalEstimated?: number;
    totalScheduled?: number;
    totalScheduledBuses?: number;
    complete?: boolean;
    lines?: Array<{
      lineCode: string;
      available?: boolean;
      scheduledBuses?: number;
      scheduledVehicles?: number;
      liveGpsVehicles: number;
      estimatedVehicles?: number;
      notDrawn?: Record<string, number>;
    }>;
  } | null;
  scheduleDrift?: { drift?: boolean; layoutError?: string; differencesCount?: number } | null;
  season?: { season?: string; seasonKnown?: boolean; seasonSource?: string } | null;
  seasonOutlook?: { warning?: string } | null;
  holidaysKnownForYear?: boolean | null;
  holidayCoverage?: { warning?: string } | null;
  reportFreshness?: Array<{ fresh?: boolean }> | null;
  gtfsFeeds?: TimetableHealth[];
}

/** One operator's published timetable. Dates are YYYY-MM-DD. */
export interface TimetableHealth {
  agencyId: string;
  name: string;
  effectiveEndDate?: string | null;
  daysRemaining?: number | null;
  status?: 'ok' | 'expiring_soon' | 'expired' | 'unknown' | 'cutover_stale';
  /** Days in the next 60 on which a whole network has no trips, or less than half. */
  holes?: Array<{ kind: 'none' | 'few'; mode: 'bus' | 'tram' | 'metro' | 'train'; company?: string | null; lines: number; dates: string[] }>;
  /** Lines whose own timetable ends in the next 14 days, before the rest. */
  linesEnding?: Array<{ date: string; lines: string[] }>;
  /** A newer timetable was not used: it was much worse. */
  kept?: { since: string; reason: 'lines' | 'trips' | 'days' | 'cutover'; lines: number; newLines: number };
}

/* Termòmetre */

export interface Termometre {
  noData?: boolean;
  grade?: string | null;
  totalTripsAnalyzed?: number;
  timeframeHours?: number;
  punctualityPct?: N;
  networkAvgDelay?: N;
  peakHour?: string | null;
  peakHourDelay?: N;
  championLine?: { code: string; onTimePct?: N; avgDelay?: N } | null;
  worstBottleneck?: { stopName: string; lineCode?: string; avgDelay?: N } | null;
}

export interface TermometreResponse {
  success?: boolean;
  termometre?: Termometre;
}

/* Monthly report */

export interface MonthlyRow {
  lineCode?: string;
  agencyId?: string;
  hourLabel?: string;
  stopName?: string;
  linesServed?: string;
  visitCount: number;
  onTimePct: number;
  earlyPct?: number;
  latePct: number;
  severeLatePct: number;
  avgDelayMins: number;
  maxDelayMins?: number;
}

export interface MonthlyReport {
  success?: boolean;
  error?: string;
  month: string;
  dataVersion?: string;
  generationTimestamp?: string | number;
  methodology?: string;
  summary?: { totalVisits?: number; onTimePct?: number; earlyPct?: number; latePct?: number; severeLatePct?: number; basis?: string };
  dataCoverage?: { coveragePct?: number; activeFeedHours?: number; scheduledServiceHours?: number };
  linesPunctuality?: MonthlyRow[];
  hourlyPunctuality?: MonthlyRow[];
  worstStops?: MonthlyRow[];
}
