/** Synthetic answers of every endpoint /dades asks, and a way to mount the page over them. */
import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import { vi } from 'vitest';
import * as page from '../../src/pages/dades/Page';
import { clearIncidentCache } from '../../src/pages/dades/incidents/controller';
import { clearSharedCache } from '../../src/shared/api/client';
import { initI18n } from '../../src/shared/i18n/runtime';
import { initSettings } from '../../src/shared/settings';
import { reply, until } from '../helpers';
// The parts that load on demand: read before the tests, so that none waits for the disk.
import '../../src/pages/dades/compare/Section';
import '../../src/pages/dades/gps/Section';
import '../../src/pages/dades/incidents/drilldown/Drilldown';
import '../../src/pages/dades/incidents/Panel';
import '../../src/pages/dades/monthly/Panel';
import '../../src/pages/dades/moventis/Extras';
import '../../src/pages/dades/rankings/Rankings';
import '../../src/pages/dades/termometre/Panel';

export const hours = (...filled: Array<[number, number, number]>) =>
  Array.from({ length: 24 }, (_, h) => {
    const hit = filled.find((f) => f[0] === h);
    const hour = String(h).padStart(2, '0');
    return { hour, timeWindow: `${hour}:00`, sampleCount: hit?.[2] ?? 0, visitCount: hit?.[2] ?? 0, avgDelay: hit?.[1] ?? 0, latePercentage: hit ? 10 : 0 };
  });

const stop = (stopName: string, lineCode: string, avgDelay: number, isBottleneck: boolean) => ({
  stopId: stopName, stopName, lineCode, avgDelay, maxDelay: avgDelay + 4, arrivalCount: 40, visitCount: 40, sampleCount: 40,
  onTimePct: 70, severeLatePct: 10, isBottleneck, criticalHour: '08:00', criticalHourAvgDelay: avgDelay + 1, hourly: hours([8, avgDelay, 12], [23, 1, 4]),
});

export const JOURNALISM = {
  success: true,
  report: {
    summary: { totalRecordedArrivals: 500, totalStopVisits: 500, monitoredLinesCount: 2, hoursAnalyzed: 24, networkPunctualityPct: 82.5, earlyPct: 3, latePct: 14.5, networkAvgDelay: 1.4, networkMaxDelay: 19 },
    hourlyDelays: hours([4, 0, 0], [6, 0.5, 20], [8, 4.2, 60], [18, 2, 30]),
    peakHours: [{ hour: '08', timeWindow: '08:00 - 09:00', avgDelay: 4.2, latePercentage: 30, sampleCount: 60, worstStopsDuringHour: [] }],
    rankingMostDelayed: [
      { lineCode: 'L1', name: 'Line one', sampleCount: 200, visitCount: 200, avgDelay: 1, maxDelay: 9, onTimePercentage: 85, latePercentage: 12, earlyPercentage: 3 },
      { lineCode: 'L2', name: 'Line two', sampleCount: 300, visitCount: 300, avgDelay: 3, maxDelay: 19, onTimePercentage: 70, latePercentage: 28, earlyPercentage: 2 },
    ],
    allStopDelays: [stop('Plaça Alfa', 'L1', 2, false), stop('Carrer Beta', 'L2', 6, true), stop('Ronda Gamma', 'L2', 4, true)],
    rankingWorstStops: [stop('Carrer Beta', 'L2', 6, true), stop('Ronda Gamma', 'L2', 4, true)],
    agencyStats: [{ agency: 'Mataró Bus', agencyId: 'mataro', totalVisits: 500, totalSamples: 500, linesCount: 2, avgDelay: 1.4, maxDelay: 19, onTimePct: 82.5 }],
  },
};

export const NETWORK = {
  success: true,
  operators: [{
    agencyId: 'fgc', agency: 'FGC', shortName: 'FGC', mode: 'rail', tier: 'measured', method: 'gtfs_rt_trip_updates', onTimeMaxMins: 5, severeLateMins: 15,
    scheduledHours: [6, 7, 8], hourlyDelays: hours([8, 6, 100]), allStopDelays: [stop('Station Delta', 'S1', 7, true)],
    rankingMostDelayed: [{ lineCode: 'S1', sampleCount: 100, avgDelay: 6, maxDelay: 12, onTimePercentage: 60, latePercentage: 40 }],
    agencyStats: { agency: 'FGC', totalVisits: 100, totalSamples: 100, linesCount: 1, avgDelay: 6, onTimePct: 60, cancelled: 2 },
  }],
};

const opTrend = { success: true, from: '2026-10-01', to: '2026-10-05', firstDate: '2026-10-02', daily: [{ date: '2026-10-02', onTimePct: 90, avgDelay: 1, visits: 10 }, { date: '2026-10-04', onTimePct: 40, avgDelay: 8, visits: 5, partial: true, partialReason: 'first_day', cancelled: 2 }], total: { onTimePct: 75, avgDelay: 3, daysWithData: 2, visits: 15, cancelled: 2 } };

export const OPERATORS = {
  success: true,
  generatedAt: '2026-10-05T10:00:00Z',
  operators: [
    { id: 'fgc', name: 'FGC', shortName: 'FGC', mode: 'rail', tier: 'measured', method: 'gtfs_rt_trip_updates', visits: 100, observations: 100, onTimePct: 60, avgDelay: 6, cancelled: 2, onTimeMaxMins: 5, feed: { vehiclesNow: 3, fetchAgeSec: 20 }, buckets: { early: 1, onTime: 60, late15: 30, late30: 9 }, lines: [{ line: 'S1', avgDelay: 6, onTimePct: 60, visits: 100, cancelled: 2 }, { line: 'S2', avgDelay: 1, onTimePct: 90, visits: 10 }], worstStations: [{ station: 'Station Delta', avgDelay: 7, visits: 20 }], trend: opTrend },
    { id: 'tmg', name: 'TMG', tier: 'timetable', mode: 'bus', visits: 0 },
  ],
};

export const LINE = { success: true, agencyId: 'fgc', line: 'S1', visits: 100, onTimeMaxMins: 5, stationOrder: 'line', byHour: [{ hour: 23, avgDelay: 6.5, visits: 4 }, { hour: 5, avgDelay: -1.5, visits: 3 }, { hour: 7, avgDelay: 1, visits: 3 }], stations: [{ station: 'Station Delta', avgDelay: 7, visits: 20 }, { station: 'Station Branch', avgDelay: 1, visits: 2, onProfile: false }] };

export const LINES = {
  lines: [{ id: 'L1', code: 'L1', color: '#0055aa' }, { id: 'L2', code: 'L2', color: '#aa2200' }, { id: 'S1', code: 'S1', agencyId: 'fgc', color: '#00aa55', openable: false }],
  operators: [{ id: 'mataro', name: 'Mataró Bus', shortName: 'Mataró Bus' }, { id: 'fgc', name: 'FGC', shortName: 'FGC', trackable: false }],
};

export const HEALTH = {
  success: true,
  upstreamCanary: { ok: false, error: 'boom' },
  upstreamKnown: true,
  lastError: 'http_503',
  lastErrorAt: Date.now() - 60000,
  circuitOpen: true,
  fleetAnomaly: { detected: true, message: 'Drop in GPS' },
  fleet: { totalLiveGps: 2, totalEstimated: 1, totalScheduledBuses: 6, complete: true, lines: [{ lineCode: 'L1', scheduledBuses: 6, liveGpsVehicles: 2, estimatedVehicles: 1, notDrawn: { colocated: 2, no_position: 1, terminal_bus: 4 } }, { lineCode: 'L2', available: false, liveGpsVehicles: 0 }] },
  scheduleDrift: { drift: true, differencesCount: 3 },
  season: { seasonKnown: false, season: 'x' },
  reportFreshness: [{ fresh: false }],
};

export const EPISODE = {
  found: true,
  stopName: 'Carrer Beta',
  episode: {
    verdict: 'corroborated', peakDelayMins: 26, distinctVehicles: ['2601'],
    tripKey: { vehicleId: '2601', lineCode: 'L2', startTs: 1_790_000_000_000, endTs: 1_790_000_600_000 },
    run: {
      stops: [{ stopName: 'Plaça <script>', time: '08:00', delayMins: 20 }, { stopName: 'Carrer Beta', time: '08:05', delayMins: 26, isClicked: true }],
      summary: { pattern: 'building', fromTime: '08:00', toTime: '08:05', firstDelay: 20, lastDelay: 26, stopCount: 2 },
    },
  },
};

export const INCIDENTS = {
  success: true,
  summary: { minDelayThreshold: 5, maxDelayMins: 40, maxCommercialDelayMins: 20, worstStop: 'Carrer Beta', worstStopCount: 3, worstHour: '08:00', totalRecordedIncidents: 4 },
  topIncidents: [{ rank: 1, delayMins: 20, lineCode: 'L2', vehicleId: 'mataro_bus_2601', stopName: 'Carrer Beta', stopId: '77', formattedDate: '05/10 08:05', isRealTime: true, timestamp: 1_790_000_300_000 }],
  investigationIncidents: [{ delayMins: 40, lineCode: 'L2', vehicleId: '2672', stopName: 'Stop Gamma', formattedDate: '05/10 09:00', isRealTime: true }],
  telemetryAnomalies: [{ delayMins: 30, lineCode: 'L1', vehicleId: 'Bus', stopName: 'Depot', anomalyType: 'maintenance', isRealTime: false }],
  incidentTrips: [{ vehicleId: '2601', lineCode: 'L2', startTs: 1_790_000_000_000, startTime: '08:00', endReason: 'recovered', endStop: 'Ronda', endDelayMins: 2, maxDelayMins: 26, stopsCount: 2, sampleCount: 5, stopProgression: [{ stopName: 'Carrer Beta', delayMins: 26 }] }],
  edgeCases: [{ kind: 'relink', lineCode: 'L1', vehicleId: '2601', fromTs: 1_790_000_000_000, toTs: 1_790_000_600_000, fromStop: 'Stop Alpha', toStop: 'Stop Beta', delayBefore: 24, delayAfter: 0, detail: { samples: 2, stops: 1 }, gpsPoints: 4, stop: 'Stop Beta' }],
  snapshotRetentionHours: 6,
};

export const TERMOMETRE = {
  success: true,
  termometre: { grade: 'A', totalTripsAnalyzed: 90, timeframeHours: 48, punctualityPct: 91, networkAvgDelay: 0.6, peakHour: '08:00', peakHourDelay: 3, championLine: { code: 'L1', onTimePct: 96, avgDelay: 0.2 }, worstBottleneck: { stopName: 'Stop Central', lineCode: 'L2', avgDelay: 5 } },
};

const row = { visitCount: 50, onTimePct: 80, earlyPct: 2, latePct: 18, severeLatePct: 4, avgDelayMins: 1.5, maxDelayMins: 12 };
export const MONTHLY = {
  success: true,
  month: '2026-09',
  methodology: 'Consolidated stop visits methodology.',
  summary: { totalVisits: 1000, onTimePct: 80, earlyPct: 2, latePct: 18, severeLatePct: 4 },
  dataCoverage: { coveragePct: 97, activeFeedHours: 500, scheduledServiceHours: 515 },
  linesPunctuality: [{ lineCode: 'L1', ...row }],
  hourlyPunctuality: [{ hourLabel: '08:00', ...row }],
  worstStops: [],
};

export type Answer = unknown | (() => Response | Promise<Response>);
export type Routes = Record<string, Answer>;

export const ROUTES: Routes = {
  '/api/analytics/journalism': JOURNALISM,
  '/api/analytics/network': NETWORK,
  '/api/analytics/operators/history': opTrend,
  '/api/analytics/operators/line': LINE,
  '/api/analytics/operators': OPERATORS,
  '/api/analytics/incidents/inspect': EPISODE,
  '/api/analytics/incidents': INCIDENTS,
  '/api/analytics/termometre': TERMOMETRE,
  '/api/analytics/since': { success: true, delays: {}, gaps: {} },
  '/api/analytics/report/monthly': MONTHLY,
  '/api/analytics/gps-gaps': { success: true, cells: [], gaps: [] },
  '/api/moventis': { enabled: false },
  '/api/lines': LINES,
  '/api/data-health': HEALTH,
};

export function stubApi(routes: Routes = {}) {
  const all = { ...ROUTES, ...routes };
  const fetch = vi.fn(async (url: string, _init?: RequestInit) => {
    const answer = all[url.split('?')[0]!];
    if (answer === undefined) return reply({}, 404);
    return typeof answer === 'function' ? (answer as () => Response | Promise<Response>)() : reply(answer);
  });
  vi.stubGlobal('fetch', fetch);
  return fetch;
}

export const $ = <T extends HTMLElement = HTMLElement>(selector: string) => document.querySelector<T>(selector)!;
export const $$ = <T extends HTMLElement = HTMLElement>(selector: string) => [...document.querySelectorAll<T>(selector)];
export const asked = (fetch: ReturnType<typeof stubApi>, path: string) => fetch.mock.calls.map((c) => c[0]).filter((u) => u.split('?')[0] === path);

export async function settle(turns = 8) {
  for (let i = 0; i < turns; i++) await new Promise((r) => setTimeout(r, 0));
  flush();
}
/** Lazy sections load real modules, so wait by the clock rather than by turns. */
export async function waitFor(selector: string) {
  const end = performance.now() + 4000;
  while (!document.querySelector(selector) && performance.now() < end) await settle(1);
  await settle(2);
  const found = document.querySelector<HTMLElement>(selector);
  if (!found) throw new Error(`never appeared: ${selector}`);
  return found;
}
export async function click(target: string | HTMLElement) {
  (typeof target === 'string' ? $(target) : target).click();
  await settle(3);
}

let dispose: (() => void) | undefined;
// The page keeps answers in module caches with a lifetime: each mount is a later day.
const realNow = Date.now.bind(Date);
let later = 0;
export async function openDades(search = '', routes: Routes = {}) {
  window.history.replaceState({}, '', `/dades${search}`);
  const fetch = stubApi(routes);
  later += 86400000;
  if (!vi.isFakeTimers()) vi.spyOn(Date, 'now').mockImplementation(() => realNow() + later);
  initSettings();
  await initI18n(page.namespaces);
  dispose = render(() => <page.default />, document.body);
  await until(() => fetch.mock.calls.length > 3);
  await settle();
  return fetch;
}
export function closeDades() {
  dispose?.();
  dispose = undefined;
  clearSharedCache();
  clearIncidentCache();
  localStorage.clear();
  document.body.innerHTML = '';
  delete document.body.dataset.dadesScope;
}
