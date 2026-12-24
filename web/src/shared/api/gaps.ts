/** /api/analytics/gps-gaps and /api/analytics/incidents. */

export interface GapCell {
  lat: number;
  lon: number;
  regainedLat?: number;
  regainedLon?: number;
  stopName?: string;
  count: number;
  vehicles: number;
  recurrent?: boolean;
  medianGapSec?: number;
  maxGapSec?: number;
  lastTs?: string | number;
  lines: string[];
  gapIds?: number[];
}

export interface Gap {
  lostLat: number;
  lostLon: number;
  regainedLat: number;
  regainedLon: number;
  cell?: number;
}

export interface GapBus {
  vehicleId: string;
  lines: string[];
  gaps: number;
  visits?: number;
  per100?: number;
  ratio?: number | null;
  sharedPct?: number;
  verdict?: string;
}

export interface GapAgency {
  id: string;
  name: string;
  supportsStopMode?: boolean;
}

export interface GpsGaps {
  success?: boolean;
  agency?: string;
  signalMode?: string;
  days?: number;
  lineCode?: string;
  vehicleId?: string;
  hidden?: string[];
  lines?: string[];
  availableAgencies?: GapAgency[];
  totals?: { mapped?: number; vehicles?: number; medianGapSec?: number; recurrentShare?: number; atTerminal?: number; feedWide?: number };
  cells?: GapCell[];
  gaps?: Gap[];
  buses?: GapBus[];
  fleet?: { inService?: number; withoutLoss?: number };
}

export interface GapPath {
  id: number;
  lineCode: string;
  vehicleId?: string;
  lostTs?: number;
  gapSec?: number;
  lengthM: number;
  /** [lat, lon] pairs; absent when the loss could not be placed on a route. */
  path?: Array<[number, number]>;
}

export interface GapPathsResponse {
  success?: boolean;
  paths?: GapPath[];
}

export interface PassBus {
  vehicleId: string;
  lines: string[];
  lost: number;
  gpsPasses: number;
}

export interface GapPasses {
  success?: boolean;
  buses: PassBus[];
  totals?: { buses: number; lost: number; gpsPasses: number; lossBuses: number; cleanBuses: number };
}

/* Incidents */

export interface Incident {
  rank?: number;
  delayMins: number;
  lineCode: string;
  vehicleId?: string;
  stopName: string;
  stopId?: string;
  formattedDate?: string;
  trafficTag?: string;
  isRealTime?: boolean;
  timestamp?: number;
  anomalyType?: string;
  diagnosticBadge?: string;
}

export interface TripStop {
  stopName: string;
  delayMins: number | null;
  isRecovered?: boolean;
  belowThreshold?: boolean;
}

export interface NextTrip {
  ts: number;
  stopName: string;
  delayMins: number;
}

export interface IncidentTrip {
  vehicleId?: string;
  lineCode: string;
  startTime?: string;
  startTs?: number;
  endMomentTs?: number;
  endReason?: string;
  endStop?: string;
  lastStop?: string;
  endDelayMins?: number;
  nextTrip?: NextTrip | null;
  sampleCount?: number;
  durationMinutes?: number;
  incidentType?: string;
  incidentTypeLabel?: string;
  isMovingTraffic?: boolean;
  maxDelayMins?: number;
  stopsCount?: number;
  trafficTag?: string;
  firstStop?: string;
  stopsTraversed?: string[];
  stopProgression?: TripStop[];
  relink?: { stopName: string; delayBefore: number; delayAfter: number };
  backwardLeg?: { lastServedStop: string; stepsBack: number; lowestStop: string };
  deadhead?: { lastServedStop: string; resumeStop: string; returnMinutes: number; towards: string; oppositeTripMinutes: number };
}

export interface EdgeCase {
  kind: string;
  lineCode: string;
  vehicleId?: string;
  fromTs?: number;
  toTs?: number;
  fromStop?: string;
  toStop?: string;
  delayBefore: number | null;
  delayAfter: number | null;
  detail?: { samples?: number; stops?: number; returnMinutes?: number; oppositeTripMinutes?: number; records?: number; elapsedMins?: number; stepsBack?: number; visits?: number; silentMinutes?: number };
  signal?: string;
  signalGapSec?: number;
  gpsPoints?: number;
  gpsExpired?: boolean;
  stop: string;
  at?: number;
}

export interface IncidentsResponse {
  success?: boolean;
  summary?: {
    maxDelayMins?: number | null;
    maxCommercialDelayMins?: number | null;
    maxDelayIsFromInvestigationTier?: boolean;
    minDelayThreshold?: number;
    worstBasis?: string;
    worstStop?: string | null;
    worstStopCount?: number;
    worstHour?: string;
    worstHourLatePct?: number | null;
    worstHourTag?: string;
    rawSamplesOverThreshold?: number;
    totalRecordedIncidents?: number;
    listedCommercialEpisodes?: number;
    commercialEpisodeLimit?: number;
    nonRealtimeSampleCount?: number;
    nonRealtimeSamplePct?: number;
    dataQuality?: { totalRawRows?: number; rowsWithoutVehicleId?: number; rowsWithoutProvenance?: number; distinctEpisodes?: number; episodeGapMinutes?: number; episodesNote?: string };
  };
  topIncidents?: Incident[];
  investigationIncidents?: Incident[];
  telemetryAnomalies?: Incident[];
  incidentTrips?: IncidentTrip[];
  edgeCases?: EdgeCase[];
  snapshotRetentionHours?: number;
}

/* /api/analytics/incidents/inspect */

export interface RunStop {
  stopName?: string;
  direction?: string;
  time?: string;
  lastTime?: string;
  delayMins: number;
  isRealTime?: boolean;
  scheduledTime?: string;
  actualTime?: string;
  timesProvenance?: string;
  isClicked?: boolean;
  newTrip?: boolean;
  phantom?: boolean;
  originStart?: boolean;
  delayGrowth?: number;
}

export interface JoinedMidRoute {
  skippedCount: number;
  firstSkipped?: string;
  lastSkipped?: string;
  evidence?: { signal: string; gaps?: Array<{ gapSec?: number; stopName?: string; feedWide?: boolean; atTerminal?: boolean }>; snapshots?: number; fromTs?: number; toTs?: number };
}

export interface RunTrip {
  startIndex: number;
  towards?: string;
  fromTime?: string;
  toTime?: string;
  firstDelay?: number;
  lastDelay?: number;
  isClickedTrip?: boolean;
  isDeadhead?: boolean;
  phantomKind?: string;
  joinedMidRoute?: JoinedMidRoute | null;
}

export interface OriginEvent {
  kind?: string;
  previousStop?: string;
  stopName?: string;
  fromTime?: string;
  toTime?: string;
  fromDelay: number;
  toDelay: number;
}

export interface Episode {
  verdict?: string;
  peakDelayMins?: number;
  distinctVehicles?: string[];
  vehicleAmbiguous?: boolean;
  timesProvenance?: string;
  evidence?: { snapshotRetentionHours?: number; snapshotTrailPoints?: number; vehicleIdGapExplained?: boolean; timesProvenance?: string };
  tripKey?: { vehicleId?: string; lineCode?: string; startTs: number; endTs: number };
  deadheadReturn?: {
    lastServedStop: string;
    lastServedTime: string;
    lastServedDelay: number;
    vehicleId: string;
    resumeStop: string;
    resumeTime: string;
    skippedDeparture?: string;
    skippedFrom: string;
    skippedTo: string;
    oppositeTripMinutes: number;
    returnMinutes: number;
    phantoms: Array<{ stopName: string; delayMins: number }>;
    unservedGap?: { stopName: string; fromTime: string; toTime: string; minutes: number; plannedHeadwayMinutes?: number };
  } | null;
  backwardLeg?: { lastServedStop: string; lastServedTime: string; lastServedDelay: number; vehicleId: string; lowestStop: string; stepsBack: number; visitCount: number; fromTime: string; toTime: string } | null;
  tripRelink?: { stopName: string; delayBefore: number; delayAfter: number } | null;
  delayJump?: { vehicleId: string; delayBefore: number; beforeStop: string; beforeTime: string; delayAfter: number; jumpStop: string; jumpTime: string; elapsedMins: number } | null;
  run?: {
    stops: RunStop[];
    trips?: RunTrip[];
    summary?: { pattern?: string; fromTime?: string; toTime?: string; minDelay?: number; maxDelay?: number; firstDelay?: number; lastDelay?: number; stopCount?: number };
    origin?: {
      tripsBefore: number;
      events: OriginEvent[];
      onTime?: { time: string; stopName: string; delayMins: number } | null;
      since: { time: string; delayMins: number };
    } | null;
  } | null;
  rawRows?: Array<{ stopName?: string; direction?: string; formattedDate?: string; delayMins: number; isRealTime?: boolean; scheduledTime?: string; actualTime?: string; timesProvenance?: string }>;
}

export interface InspectResponse {
  found?: boolean;
  error?: string;
  stopName?: string;
  episode?: Episode;
}
