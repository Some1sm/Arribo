/**
 * The report the page shows for one scope, as plain rows. The rows are built once per answer and
 * then only filtered and sorted (rank.ts), so a table never rebuilds a row that did not change.
 */
import type { AgencyStats, JournalismReport, LineDelay, Moventis, NetworkOperator, NetworkResponse, StopDelay, Tier } from '../../../shared/api/analytics';
import { moventisReport, railReport, type OperatorReport } from './adapters';

/** `''` while the operators are unknown. */
export type DadesScope = '' | 'all' | 'bus' | 'est' | 'rail';

export interface ScopeInput {
  report: JournalismReport;
  dadesScope: DadesScope;
  /** `?xarxa=`. */
  xarxa: string;
  network: NetworkResponse | null;
  moventis: Moventis | null;
  hours: number;
  /** The other operators' figures: on their way, or not to be had. */
  others?: Others;
}

export type Others = 'here' | 'pending' | 'missing';

export type Model =
  /** The scope's operator is one of those on their way. */
  | { kind: 'pending' }
  /** Moventis is followed but has no delays yet: its lines only. */
  | { kind: 'moventis-warming'; moventis: Moventis | null }
  /** A train scope without its figures: say so, never show Mataró's report under its name. */
  | { kind: 'rail-missing' }
  | ReportModel;

export interface ReportModel {
  kind: 'report';
  report: JournalismReport | OperatorReport;
  /** The other operators listed beside Mataró (scope "Tot" only). */
  netOps: NetworkOperator[];
  isAllScope: boolean;
  lines: LineDelay[];
  stops: StopDelay[];
  bottlenecks: StopDelay[];
  /** More than `stops` when an operator sends its hundred worst only. */
  stopsTotal: number;
  bottlenecksTotal: number;
  agencies: AgencyStats[];
}

/** Mataró's; every other operator sends its own. */
export const MATARO_BOTTLENECK_MINS = 1.5;
const bottleneckMins = (o: NetworkOperator) => o.bottleneckRule?.avgDelayMins ?? o.onTimeMaxMins ?? 3;

export const railOpInScope = (network: NetworkResponse | null, dadesScope: DadesScope, xarxa: string): NetworkOperator | null =>
  (dadesScope === 'rail' && network?.operators?.find((o) => o.agencyId === xarxa)) || null;

/** The operators with observations, and Moventis when it has delays. */
export function networkOps(network: NetworkResponse | null, moventis: Moventis | null, hours: number): NetworkOperator[] {
  const ops = (network?.operators ?? []).filter((o) => (o.agencyStats?.totalVisits || 0) > 0);
  if (moventis && (moventis.delays?.summary?.observations ?? 0) > 0) {
    const mov = moventisReport(moventis, hours);
    ops.push({ ...mov.railOp, agencyStats: mov.agencyStats![0], rankingMostDelayed: mov.rankingMostDelayed, allStopDelays: mov.allStopDelays });
  }
  return ops;
}

const byDelay = (a: { avgDelay?: number }, b: { avgDelay?: number }) => (Number(b.avgDelay) || 0) - (Number(a.avgDelay) || 0);

export function buildModel(input: ScopeInput): Model {
  const { dadesScope, moventis, hours } = input;
  let report: JournalismReport | OperatorReport = input.report;
  if (dadesScope === 'est') {
    if (!moventis && input.others === 'pending') return { kind: 'pending' };
    if (!moventis && input.others === 'missing') return { kind: 'rail-missing' };
    if (!moventis || !((moventis.delays?.summary?.observations ?? 0) > 0)) return { kind: 'moventis-warming', moventis };
    report = moventisReport(moventis, hours);
  } else {
    const railOp = railOpInScope(input.network, dadesScope, input.xarxa);
    if (railOp) report = railReport(railOp, hours);
    else if (dadesScope === 'rail') return { kind: input.others === 'pending' ? 'pending' : 'rail-missing' };
  }

  const netOps = dadesScope === 'all' ? networkOps(input.network, moventis, hours) : [];
  const railOp = 'railOp' in report ? report.railOp : undefined;
  const busMax = railOp?.onTimeMaxMins ?? 3;
  const bus = <T extends { agencyId?: string; onTimeMaxMins?: number }>(x: T) =>
    ({ ...x, agencyId: x.agencyId || 'mataro', tier: 'measured' as Tier, onTimeMaxMins: x.onTimeMaxMins ?? busMax });
  const limits = { bottleneckMins: railOp ? bottleneckMins(railOp) : MATARO_BOTTLENECK_MINS, severeLateMins: railOp?.severeLateMins };
  const busStop = (x: StopDelay): StopDelay => ({ ...bus(x), ...limits });

  const allSource = report.allStopDelays?.length ? report.allStopDelays : report.rankingWorstStops ?? [];
  const busStops = allSource.map(busStop);
  // `rankingWorstStops` ends at a hundred; the list of all of them does not.
  const busBottlenecks = report.allStopDelays?.length ? busStops.filter((s) => s.isBottleneck) : busStops;
  const netStops = netOps.flatMap((o) => (o.allStopDelays ?? []).map((st): StopDelay => ({
    ...st, tier: o.tier || 'measured', onTimeMaxMins: st.onTimeMaxMins ?? o.onTimeMaxMins ?? 3, bottleneckMins: bottleneckMins(o), severeLateMins: o.severeLateMins,
  })));

  const lines: LineDelay[] = [
    ...(report.rankingMostDelayed ?? []).map(bus),
    ...netOps.flatMap((o) => (o.rankingMostDelayed ?? []).map((l) => ({
      ...l, name: l.name || o.agency, agencyId: l.agencyId || o.agencyId, tier: o.tier || 'measured', onTimeMaxMins: l.onTimeMaxMins ?? o.onTimeMaxMins ?? 3,
    }))),
  ].filter((l) => (l.sampleCount || 0) > 0 || (l.avgDelay || 0) > 0);

  const agencies: AgencyStats[] = [
    ...(report.agencyStats ?? []).map((a) => ({ onTimeMaxMins: 3, tier: 'measured' as Tier, agencyId: 'mataro', ...a })),
    ...netOps.map((o) => ({ ...o.agencyStats, agencyId: o.agencyId, onTimeMaxMins: o.onTimeMaxMins, tier: o.tier })),
  ].filter((a) => (a.totalSamples || 0) > 0);

  const bottlenecks = netOps.length ? [...busBottlenecks, ...netStops.filter((s) => s.isBottleneck)].sort(byDelay) : busBottlenecks;
  const stops = netOps.length ? [...busStops, ...netStops].sort(byDelay) : busStops;
  const unsent = (total: number | undefined, sent: number) => Math.max(0, (total ?? 0) - sent);
  const cut = (field: 'stopsTotal' | 'bottleneckStopsTotal', only: (s: StopDelay) => unknown) =>
    [...netOps, ...(railOp ? [railOp] : [])].reduce((n, o) => n + unsent(o[field], (o.allStopDelays ?? report.allStopDelays ?? []).filter(only).length), 0);

  return {
    kind: 'report',
    report,
    netOps,
    isAllScope: dadesScope === 'all' && netOps.length > 0,
    lines: netOps.length ? lines.sort(byDelay) : lines,
    stops,
    bottlenecks,
    stopsTotal: stops.length + cut('stopsTotal', () => true),
    bottlenecksTotal: bottlenecks.length + cut('bottleneckStopsTotal', (s) => s.isBottleneck),
    agencies,
  };
}

export interface KpiSummary {
  totalVisits: number;
  activeOps: number;
  measuredOpsCount: number;
  measuredPunctPct: number | null;
  measuredAvgDelay: number | null;
  totalCancelled: number;
}

/** The cards of the "Tot" scope: volume counts everyone, punctuality only what was measured. */
export function kpiSummary(agencies: readonly AgencyStats[]): KpiSummary {
  let totalVisits = 0;
  let onTimeVisits = 0;
  let delayVisits = 0;
  let onTimeWeighted = 0;
  let delayWeighted = 0;
  let measuredOpsCount = 0;
  let totalCancelled = 0;
  const finite = (v: unknown) => v !== null && v !== undefined && Number.isFinite(Number(v));
  for (const a of agencies) {
    const v = Number(a.totalVisits || a.totalSamples) || 0;
    totalVisits += v;
    if (typeof a.cancelled === 'number') totalCancelled += a.cancelled;
    if ((a.tier || 'measured') !== 'measured' || v <= 0) continue;
    measuredOpsCount++;
    if (finite(a.onTimePct)) {
      onTimeVisits += v;
      onTimeWeighted += Number(a.onTimePct) * v;
    }
    if (finite(a.avgDelay)) {
      delayVisits += v;
      delayWeighted += Number(a.avgDelay) * v;
    }
  }
  const mean = (sum: number, n: number) => (n > 0 ? Math.round((sum / n) * 10) / 10 : null);
  return {
    totalVisits,
    activeOps: agencies.length,
    measuredOpsCount,
    measuredPunctPct: mean(onTimeWeighted, onTimeVisits),
    measuredAvgDelay: mean(delayWeighted, delayVisits),
    totalCancelled,
  };
}
