/** Train operators and Moventis shaped like Mataró's report, so the page draws every operator with the same blocks. */
import type { JournalismReport, Moventis, NetworkOperator, PeakHour, StopDelay } from '../../../shared/api/analytics';
import { t } from '../../../shared/i18n/runtime';
import { hh } from '../common/text';

export interface OperatorReport extends JournalismReport {
  isRail: true;
  isMoventis?: boolean;
  railOp: NetworkOperator;
}

function worstDuringHour(stops: StopDelay[], hour: number, agencyId: string, minSamples: number, positiveOnly: boolean) {
  return stops
    .map((x) => ({ x, c: x.hourly?.[hour] }))
    .filter((e) => e.c && (e.c.sampleCount ?? 0) >= minSamples && e.c.avgDelay !== null && e.c.avgDelay !== undefined && (!positiveOnly || e.c.avgDelay > 0))
    .sort((a, b) => b.c!.avgDelay! - a.c!.avgDelay!)
    .slice(0, 3)
    .map((e) => ({ stopName: e.x.stopName, lineCode: e.x.lineCode, agencyId, avgDelay: e.c!.avgDelay!, arrivalCount: e.c!.sampleCount }));
}

/** The three hours with most average delay among those with a real share of the visits. */
export function railReport(op: NetworkOperator, currentHours: number): OperatorReport {
  const st = op.agencyStats ?? {};
  const onTimeMaxMins = op.onTimeMaxMins ?? 5;
  const stops = (op.allStopDelays ?? []).map((x) => ({ ...x, onTimeMaxMins: x.onTimeMaxMins ?? onTimeMaxMins }));
  const hourly = op.hourlyDelays ?? [];
  const total = hourly.reduce((n, h) => n + (h.visitCount || 0), 0);
  const minVisits = Math.max(20, total * 0.02);
  const peakHours: PeakHour[] = hourly
    .filter((h) => (h.visitCount ?? 0) >= minVisits && h.avgDelay !== null && h.avgDelay !== undefined)
    .sort((a, b) => b.avgDelay! - a.avgDelay!)
    .slice(0, 3)
    .map((h) => ({
      ...h,
      avgDelay: h.avgDelay!,
      sampleCount: h.visitCount,
      latePercentage: h.latePercentage ?? 0,
      severeFrom: op.onTimeMaxMins || 5,
      worstStopsDuringHour: worstDuringHour(stops, Number(h.hour), op.agencyId, 2, false),
    }));
  return {
    isRail: true,
    railOp: op,
    summary: {
      totalRecordedArrivals: st.totalVisits || 0,
      totalStopVisits: st.totalVisits || 0,
      monitoredLinesCount: st.linesCount || 0,
      hoursAnalyzed: currentHours,
      networkPunctualityPct: st.onTimePct,
      earlyPct: st.earlyPct,
      latePct: st.latePct,
      networkAvgDelay: st.avgDelay,
      networkMaxDelay: st.maxDelay,
    },
    hourlyDelays: [],
    peakHours,
    rankingMostDelayed: op.rankingMostDelayed ?? [],
    allStopDelays: stops,
    rankingWorstStops: stops.filter((x) => x.isBottleneck),
    agencyStats: [{ ...st, onTimeMaxMins: op.onTimeMaxMins, tier: op.tier }],
  };
}

export function moventisReport(m: Moventis, currentHours: number): OperatorReport {
  const delays = m.delays ?? {};
  const sum = delays.summary ?? {};
  const onMax = Number(sum.onTimeMaxMins) || 3;
  const lineMeta = new Map((m.lines ?? []).map((l) => [l.code, l]));
  const byHour = new Map((delays.byHour ?? []).map((h) => [Number(h.hour), h]));
  const optional = (v: number | undefined) => (v !== undefined ? Number(v) : null);
  const hourlyDelays = Array.from({ length: 24 }, (_, hr) => {
    const r = byHour.get(hr);
    const count = r ? Number(r.observations) || 0 : 0;
    return {
      hour: hh(hr),
      timeWindow: r?.timeWindow || `${hh(hr)}:00 - ${hh((hr + 1) % 24)}:00`,
      visitCount: count,
      sampleCount: count,
      avgDelay: r ? Number(r.avgDelayMins) : null,
      maxDelay: optional(r?.maxDelayMins),
      latePercentage: optional(r?.latePct),
      severeLatePercentage: optional(r?.severeLatePct),
    };
  });
  const stops: StopDelay[] = (delays.byStop ?? []).map((s) => {
    const count = Number(s.observations) || 0;
    return {
      stopId: String(s.stopId || ''),
      stopName: s.stopName || t('dades.stopFallback', { id: String(s.stopId) }),
      lineCode: s.lineCode ?? '',
      agency: 'Moventis',
      agencyId: 'moventis',
      arrivalCount: count,
      visitCount: count,
      sampleCount: count,
      avgDelay: Number(s.avgDelayMins) || 0,
      maxDelay: Number(s.maxDelayMins) || 0,
      onTimePct: s.onTimePct !== undefined ? Number(s.onTimePct) : null,
      severeLatePct: Number(s.severeLatePct) || 0,
      isBottleneck: Boolean(s.isBottleneck),
      criticalHour: s.criticalHour || '--',
      criticalHourAvgDelay: Number(s.criticalHourAvgDelay) || 0,
      hourly: Array.isArray(s.hourly) ? s.hourly : null,
    };
  });
  const total = hourlyDelays.reduce((n, h) => n + h.visitCount, 0);
  const minVisits = Math.max(5, total * 0.02);
  const peakHours: PeakHour[] = hourlyDelays
    .filter((h) => h.visitCount >= minVisits && h.avgDelay !== null)
    .sort((a, b) => b.avgDelay! - a.avgDelay!)
    .slice(0, 3)
    .map((h) => ({
      ...h,
      avgDelay: h.avgDelay!,
      latePercentage: h.latePercentage ?? 0,
      severeFrom: onMax,
      worstStopsDuringHour: worstDuringHour(stops, Number(h.hour), 'moventis', 1, true),
    }));
  const rankingMostDelayed = (delays.byLine ?? []).map((l) => ({
    lineCode: l.lineCode ?? '',
    name: l.lineName || lineMeta.get(l.lineCode ?? '')?.name || 'Moventis',
    agency: 'Moventis',
    agencyId: 'moventis',
    visitCount: Number(l.observations) || 0,
    sampleCount: Number(l.observations) || 0,
    avgDelay: Number(l.avgDelayMins) || 0,
    maxDelay: Number(l.maxDelayMins) || 0,
    onTimePercentage: Number(l.onTimePct) || 0,
    earlyPercentage: Number(l.earlyPct) || 0,
    latePercentage: Number(l.latePct) || 0,
  }));
  const count = Number(sum.observations) || 0;
  const linesCount = Number(sum.linesCount) || rankingMostDelayed.length;
  return {
    isRail: true,
    isMoventis: true,
    railOp: {
      agencyId: 'moventis', agency: 'Moventis', shortName: 'Moventis', mode: 'bus', tier: 'predicted', method: 'stop_predictions', onTimeMaxMins: onMax, hourlyDelays,
      ...(delays.stopsTotal !== undefined && { stopsTotal: delays.stopsTotal }),
      ...(delays.bottleneckStopsTotal !== undefined && { bottleneckStopsTotal: delays.bottleneckStopsTotal }),
      ...(delays.bottleneckRule && { bottleneckRule: delays.bottleneckRule }),
    },
    summary: {
      totalRecordedArrivals: count,
      totalStopVisits: count,
      monitoredLinesCount: linesCount,
      hoursAnalyzed: sum.hours || currentHours || 24,
      networkPunctualityPct: sum.onTimePct,
      earlyPct: sum.earlyPct ?? 0,
      latePct: sum.latePct ?? 0,
      networkAvgDelay: sum.avgDelayMins,
      networkMaxDelay: sum.maxDelayMins,
    },
    hourlyDelays: [],
    peakHours,
    rankingMostDelayed,
    allStopDelays: stops,
    rankingWorstStops: stops.filter((x) => x.isBottleneck),
    agencyStats: [{
      agency: 'Moventis', agencyId: 'moventis', mode: 'bus', totalVisits: count, totalSamples: count, linesCount,
      avgDelay: sum.avgDelayMins, maxDelay: sum.maxDelayMins, onTimePct: sum.onTimePct,
      earlyPct: sum.earlyPct ?? 0, latePct: sum.latePct ?? 0, onTimeMaxMins: onMax, tier: 'predicted',
    }],
  };
}
