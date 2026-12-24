import { beforeEach, describe, expect, it, vi } from 'vitest';
import { busPanel, describeError, moventisPanel, railPanel } from '../../src/pages/dades/health/items';
import { gapsUrl, createGaps, daysOf, defaultFilters } from '../../src/pages/dades/gps/controller';
import { emptyText, figures, gapDuration, notCounted, passesVerdict, regainMetres, singlesByDefault } from '../../src/pages/dades/gps/model';
import { contextDetail, matchTrip, originOf, outcomeOf, shortTurnWhy, verdictOf, headlineOf } from '../../src/pages/dades/incidents/drilldown/model';
import { delayChange, edgeRow } from '../../src/pages/dades/incidents/edges';
import { failureOf } from '../../src/pages/dades/monthly/controller';
import { busColumns, operatorColumns, serviceHours } from '../../src/pages/dades/overview/hourly';
import { bandOf, legendKeys, level, visibleHours } from '../../src/pages/dades/rankings/heat';
import { moventisReport, railReport } from '../../src/pages/dades/report/adapters';
import { buildModel, kpiSummary } from '../../src/pages/dades/report/model';
import { DEFAULT_SORTS, nextSort, rankReport } from '../../src/pages/dades/report/rank';
import { headerNetworks, scopeItems } from '../../src/pages/dades/scope';
import { buildQuery, readUrl } from '../../src/pages/dades/state';
import { ApiError } from '../../src/shared/api/client';
import type { Episode, IncidentTrip } from '../../src/shared/api/gaps';
import type { Moventis, NetworkOperator } from '../../src/shared/api/analytics';
import { initI18n, setLang } from '../../src/shared/i18n/runtime';
import { commonNs } from '../../src/shared/i18n/ns/common';
import { dadesNs } from '../../src/shared/i18n/ns/dades';
import { reply } from '../helpers';
import { hours, JOURNALISM, NETWORK } from './fixtures';

beforeEach(async () => {
  await initI18n([commonNs, dadesNs]);
  await setLang('ca');
});

const NO_URL = { view: 'overview' as const, hours: 24 as const, text: '', line: '', grouped: false, stopsMode: 'bottlenecks' as const, month: '', xarxa: 'all', lineActive: true, incidentLine: 'all', compare: [] };

describe('address', () => {
  it('reads what it knows and ignores the rest', () => {
    expect(readUrl('?view=rankings&h=168&q=a&linia=l2&grouped=1&stops=all&month=2026-09')).toMatchObject({ view: 'rankings', hours: 168, text: 'a', line: 'L2', grouped: true, stopsMode: 'all', month: '2026-09' });
    expect(readUrl('?view=x&tab=y&h=5&linia=<x>&month=june')).toMatchObject({ view: 'overview', hours: 24, line: '', month: '' });
    expect(readUrl('?tab=monthly').view).toBe('monthly');
    expect(['?tab=incidents&line=L2', '?tab=incidents', '?line=L2', '?tab=incidents&line=<x>'].map((q) => readUrl(q).incidentLine)).toEqual(['L2', 'all', 'all', 'all']);
  });
  it('writes only what differs, per tab', () => {
    expect(buildQuery(NO_URL)).toBe('');
    expect(buildQuery({ ...NO_URL, view: 'incidents', incidentLine: 'L2' })).toBe('?tab=incidents&line=L2');
    expect(buildQuery({ ...NO_URL, view: 'monthly', month: '2026-09' })).toBe('?tab=monthly&month=2026-09');
    expect(buildQuery({ ...NO_URL, view: 'termometre', hours: 48 })).toBe('?tab=termometre');
    expect(buildQuery({ ...NO_URL, line: 'L2', lineActive: false, xarxa: 'fgc' })).toBe('?xarxa=fgc');
  });
});

describe('operator adapters', () => {
  const moventis = (total: number): Moventis => ({
    enabled: true,
    lines: [{ code: 'e11', name: 'Named' }],
    delays: {
      summary: { observations: total, onTimeMaxMins: 3 },
      byHour: [{ hour: 7, observations: 19, avgDelayMins: 9 }, { hour: 8, observations: total - 19, avgDelayMins: 2 }, { hour: 18, observations: 25, avgDelayMins: 4 }],
      byStop: [
        { stopId: 101, stopName: 'A', observations: 30, avgDelayMins: 1, hourly: hours([18, 3, 5]), isBottleneck: true },
        { stopId: 102, observations: 30, avgDelayMins: 0, hourly: hours([18, 0, 5]) },
      ],
      byLine: [{ lineCode: 'e11', observations: total, avgDelayMins: 2 }],
    },
  });

  it('shapes Moventis like the bus report, hiding thin hours and stops without delay', () => {
    const r = moventisReport(moventis(1000), 24);
    expect(r.peakHours!.map((h) => h.hour)).toEqual(['18', '08']);
    expect(r.peakHours![0]!.worstStopsDuringHour!.map((s) => s.stopName)).toEqual(['A']);
    expect(r.allStopDelays![1]!.stopName).toContain('102');
    expect(r.rankingWorstStops).toHaveLength(1);
    expect(r.rankingMostDelayed![0]).toMatchObject({ name: 'Named', agencyId: 'moventis' });
    expect(r.agencyStats![0]).toMatchObject({ tier: 'predicted', onTimeMaxMins: 3 });
    expect(r.railOp.hourlyDelays).toHaveLength(24);
  });

  it('keeps a train operator\'s own on-time bound and peak floor', () => {
    const op: NetworkOperator = {
      agencyId: 'renfe_rodalies', agency: 'Rodalies', onTimeMaxMins: 5,
      hourlyDelays: hours([6, 30, 39], [7, 5, 1961]),
      allStopDelays: [{ stopName: 'X', lineCode: 'R1', avgDelay: 8, isBottleneck: true, hourly: hours([7, 8, 3]) }, { stopName: 'Y', lineCode: 'R1', avgDelay: 2, hourly: hours([7, 2, 1]) }],
      agencyStats: { totalVisits: 2000, linesCount: 3 },
    };
    const r = railReport(op, 24);
    expect(r.peakHours!.map((h) => h.hour)).toEqual(['07']);
    expect(r.peakHours![0]!.worstStopsDuringHour!.map((s) => s.stopName)).toEqual(['X']);
    expect(r.rankingWorstStops![0]!.onTimeMaxMins).toBe(5);
    expect(r.summary).toMatchObject({ totalStopVisits: 2000, monitoredLinesCount: 3 });
  });
});

describe('the report model', () => {
  const input = { report: JOURNALISM.report, network: NETWORK as never, moventis: null, hours: 24, xarxa: 'all' };

  it('never shows one network under another\'s name', () => {
    expect(buildModel({ ...input, dadesScope: 'rail', xarxa: 'renfe_rodalies' }).kind).toBe('rail-missing');
    expect(buildModel({ ...input, dadesScope: 'est' }).kind).toBe('moventis-warming');
    const fgc = buildModel({ ...input, dadesScope: 'rail', xarxa: 'fgc' });
    expect(fgc.kind === 'report' && fgc.stops.map((s) => s.stopName)).toEqual(['Station Delta']);
  });

  it('lists every network under "Tot", and hides unmeasured or thin rows on request', () => {
    const model = buildModel({ ...input, dadesScope: 'all' });
    if (model.kind !== 'report') throw new Error(model.kind);
    expect(model.lines.map((l) => l.lineCode)).toEqual(['S1', 'L2', 'L1']);
    const filters = { text: '', line: '', tier: 'measured' as const, minVisitsOnly: false, minVisits: 1000, stopsMode: 'all' as const, sorts: DEFAULT_SORTS };
    expect(rankReport(model, filters).lines).toHaveLength(3);
    expect(rankReport(model, { ...filters, minVisitsOnly: true }).lines).toEqual([]);
    const text = rankReport(model, { ...filters, text: 'placa' });
    expect(text.stops.map((s) => s.stopName)).toEqual(['Plaça Alfa']);
    expect(rankReport(model, { ...filters, text: '·' }).stops).toEqual([]);
    const accent = rankReport(model, { ...filters, text: 'Plaça' });
    expect(accent.stops.map((s) => s.stopName)).toEqual(['Plaça Alfa']);
    expect(rankReport(model, { ...filters, line: 'L2' }).stops.map((s) => s.stopName)).toEqual(['Carrer Beta', 'Ronda Gamma']);
    // The row objects are the model's own, so an unchanged row is not rebuilt.
    expect(model.stops).toContain(accent.stops[0]);
  });

  it('counts everyone\'s volume but only measured punctuality', () => {
    expect(kpiSummary([
      { totalVisits: 100, onTimePct: 90, avgDelay: 1, cancelled: 2 },
      { totalVisits: 300, onTimePct: 10, avgDelay: 9, tier: 'predicted' },
    ])).toEqual({ totalVisits: 400, activeOps: 2, measuredOpsCount: 1, measuredPunctPct: 90, measuredAvgDelay: 1, totalCancelled: 2 });
  });

  it('flips a sorted column and starts names A to Z', () => {
    expect(nextSort({ key: 'avgDelay', asc: false }, 'avgDelay')).toEqual({ key: 'avgDelay', asc: true });
    expect(nextSort({ key: 'avgDelay', asc: false }, 'stopName')).toEqual({ key: 'stopName', asc: true });
  });
});

describe('charts and heatmap', () => {
  it('uses the service hours that have data, after-midnight last, else 06 to 23', () => {
    expect(serviceHours(hours([8, 1, 1], [1, 1, 1])).map((h) => h.hour)).toEqual(expect.arrayContaining(['08', '23', '00', '01']));
    expect(serviceHours(hours([8, 1, 1], [1, 1, 1])).at(-1)!.hour).toBe('01');
    expect(serviceHours(hours()).map((h) => h.hour)).toEqual(Array.from({ length: 18 }, (_, i) => String(i + 6).padStart(2, '0')));
    const cols = busColumns(serviceHours(hours([6, 0, 5], [8, 4, 5], [9, 2, 5])));
    expect(cols.map((c) => c.tone)).toEqual(['good', 'none', 'bad', 'mid']);
    expect(cols[1]!.val).toBe('-');
  });

  it('draws a train operator\'s scheduled hours, gaps included', () => {
    const op = { agencyId: 'fgc', agency: 'FGC', onTimeMaxMins: 5, scheduledHours: [7, 8, 1], hourlyDelays: hours([8, 10, 3], [23, 0, 3], [4, 1, 3]) };
    const cols = operatorColumns(op);
    expect(cols.map((c) => c.label)).toEqual(['04h', '07h', '08h', '23h', '01h']);
    expect(cols.map((c) => c.tone)).toEqual(['good', 'none', 'bad', 'good', 'none']);
    expect(cols[3]).toMatchObject({ h: 6, val: '0m' });
    expect(operatorColumns({ agencyId: 'x', agency: 'x', hourlyDelays: hours() })).toEqual([]);
  });

  it('bounds delay bands by operator: 3/5 for buses, 5/15 for trains', () => {
    const stop = (over: object) => ({ stopName: '', lineCode: '', avgDelay: 0, ...over });
    const bus = bandOf(stop({}), {});
    const rail = bandOf(stop({ onTimeMaxMins: 5 }), {});
    expect(bus).toEqual({ onTime: 3, severe: 5 });
    expect(rail).toEqual({ onTime: 5, severe: 15 });
    const cell = (avgDelay: number) => ({ sampleCount: 1, avgDelay });
    expect([3.5, 5, 5.1].map((v) => level(cell(v), bus))).toEqual(['moderate', 'moderate', 'late']);
    expect([3.5, 5.1, 15, 15.1].map((v) => level(cell(v), rail))).toEqual(['regular', 'moderate', 'moderate', 'late']);
    expect(level({ sampleCount: 0, avgDelay: 9 }, bus)).toBe('empty');
    expect(legendKeys([bus, rail])[0]).toBe('dades.heatLegendMixedLow');
    expect(legendKeys([bus])[0]).toBe('dades.heatLegendLow');
    expect(visibleHours([])).toHaveLength(17);
  });
});

describe('data status', () => {
  it('names errors and leaves unknown ones as they are', () => {
    expect(describeError('http_503')).toContain('503');
    expect(describeError('mystery')).toBe('mystery');
  });

  it('is neutral without data', () => {
    const panel = busPanel(null);
    expect(panel.summary.tone).toBe('none');
    expect([...panel.items, panel.fleet!.item].every((i) => i.tone === 'none')).toBe(true);
  });

  it('has Moventis and train checks of their own', () => {
    expect(moventisPanel(null).items.map((i) => i.tone)).toEqual(['none']);
    const now = Date.now();
    const mov = moventisPanel({ enabled: true, status: { lastOkAt: now - 10000, backoffSec: 30, sampledStops: 40 }, lines: [{ code: 'a', routes: [] }], vehicleCount: 0 }, now);
    expect(mov.items.map((i) => i.tone)).toEqual(['ok', 'warn', 'ok', 'warn', 'none', 'none']);
    const rail = railPanel({ agencyId: 'fgc', agency: 'FGC', feed: { vehiclesNow: 0, fetchAgeSec: 999, implausibleDropped: 2 }, agencyStats: { cancelled: 1 }, method: 'x' }, 24);
    expect(rail.items.map((i) => i.tone)).toEqual(['ok', 'warn', 'none', 'warn', 'none', 'ok']);
    expect(railPanel({ agencyId: 'fgc', agency: 'FGC' }, 24).items[0]!.tone).toBe('none');
  });
});

describe('an investigated delay', () => {
  const ep = (over: Partial<Episode> = {}): Episode => ({ peakDelayMins: 26, ...over });
  const run = (pattern?: string, extra: object = {}) => ({ stops: [{ delayMins: 1 }], summary: { pattern, stopCount: 1, fromTime: '08:00:00', toTime: '08:05:00', minDelay: 1, maxDelay: 2, firstDelay: 1, lastDelay: 2 }, ...extra });

  it('words every verdict', () => {
    for (const v of ['corroborated', 'derived_only', 'poll_inflated', 'unverifiable', 'telemetry_anomaly', 'trip_relink', 'delay_jump', 'deadhead_return', 'backward_leg']) {
      const [, title, text] = verdictOf(v);
      expect(title.startsWith('dades.')).toBe(false);
      expect(text).toBeTruthy();
    }
    expect(verdictOf(undefined)[2]).toBe('');
    expect(new Set(['deadhead_return', 'delay_jump', 'backward_leg', 'x'].map((verdict) => contextDetail(ep({ verdict })))).size).toBe(4);
  });

  it('words phantom stretches and every run pattern', () => {
    const titles = [
      headlineOf(ep({ verdict: 'deadhead_return', deadheadReturn: { lastServedStop: 'A', lastServedTime: '1', vehicleId: '2', resumeStop: 'B', resumeTime: '3' } as never })),
      headlineOf(ep({ verdict: 'backward_leg', backwardLeg: { lastServedStop: 'A', lastServedTime: '1', lastServedDelay: 3, vehicleId: '2', lowestStop: 'B', stepsBack: 4, visitCount: 3, fromTime: '1', toTime: '2' } })),
      headlineOf(ep({ tripRelink: { stopName: 'A', delayBefore: 12, delayAfter: 0 } })),
      headlineOf(ep({ verdict: 'delay_jump', delayJump: { vehicleId: '2', delayBefore: 20, beforeStop: 'A', beforeTime: '1', delayAfter: 0, jumpStop: 'B', jumpTime: '2', elapsedMins: 3 } })),
      headlineOf(ep()),
      ...['sustained', 'building', 'recovering', 'isolated', 'other'].map((p) => headlineOf(ep({ run: run(p) }))),
    ].map((h) => h.title);
    expect(new Set(titles).size).toBe(titles.length);
  });

  it('tells where a real delay came from, never for phantom records', () => {
    const origin = { tripsBefore: 1, events: [], since: { time: '1', delayMins: 2 } };
    expect(originOf(ep({ run: run('building', { origin }) }))).toBe(origin);
    expect(originOf(ep({ verdict: 'delay_jump', run: run('building', { origin }) }))).toBeNull();
  });

  it('says only what was found in a silence, and how a trip ended', () => {
    const why = ['lost', 'feed_stalled', 'terminal', 'kept', 'unknown'].map((signal) => shortTurnWhy({ skippedCount: 2, evidence: { signal, gaps: [{ gapSec: 420, stopName: 'Parc' }], snapshots: 3 } }));
    expect(new Set(why).size).toBe(5);
    expect(why[0]).toContain('420');
    expect(shortTurnWhy({ skippedCount: 2 })).toBeTruthy();
    const base: IncidentTrip = { lineCode: 'L1', endStop: 'Fi', endDelayMins: 3, endMomentTs: 1_790_000_000_000, nextTrip: { ts: 1_790_000_600_000, stopName: 'Seg', delayMins: 0 } };
    const out = ['recovered', 'trip_change', 'end_of_line', 'signal_lost', 'ongoing', 'relinked', 'deadhead_return', 'backward_leg'].map((endReason) => outcomeOf({ ...base, endReason }));
    expect(out.every(Boolean)).toBe(true);
    expect(new Set(out).size).toBe(8);
    expect(outcomeOf(base)).toBe('');
  });

  it('links a trip card only to the same bus, line and time', () => {
    const at = 1_790_000_000_000;
    const key = { vehicleId: '2601', lineCode: 'L2', startTs: at, endTs: at + 60000 };
    const trips = [{ vehicleId: '2602', lineCode: '2', startTs: at }, { vehicleId: '2601', lineCode: '2', startTs: at + 3600000 }, { vehicleId: '2601', lineCode: '2', startTs: at }];
    expect(matchTrip(ep({ tripKey: key }), trips)).toBe(trips[2]);
    expect(matchTrip(ep(), trips)).toBeNull();
  });
});

describe('unusual cases', () => {
  const edge = (delayBefore: number | null, delayAfter: number | null) => ({ kind: 'relink', lineCode: 'L1', delayBefore, delayAfter, stop: 'x' });
  it('writes the delay change', () => {
    expect([edge(null, 1), edge(27, 0), edge(0, 11), edge(5, null)].map(delayChange)).toEqual(['—', '+27 → 0 min', '+0 → +11 min', '+5 min']);
  });
  it('says what GPS and signal there were', () => {
    expect(edgeRow({ ...edge(1, 1), gpsExpired: true }, 6).gps).toContain('6');
    expect(edgeRow({ ...edge(1, 1), signal: 'lost', signalGapSec: 99 }, 6).signal).toContain('99');
    expect(edgeRow({ ...edge(1, 1), kind: 'other' }, 6)).toMatchObject({ kind: 'other', detail: '' });
  });
});

describe('GPS gaps', () => {
  it('builds the address of the chosen filters', () => {
    expect(gapsUrl(defaultFilters(null), 1)).toBe('/api/analytics/gps-gaps?days=1&line=all');
    expect(gapsUrl({ ...defaultFilters('fgc') }, 2)).toBe('/api/analytics/gps-gaps?days=2&line=all&agency=fgc');
    expect(gapsUrl({ ...defaultFilters(null), hide: 'suspect' }, 1)).toContain('&hide=suspect');
    expect(gapsUrl({ ...defaultFilters('moventis'), mode: 'stop' }, 1)).toContain('&mode=stop');
    expect([daysOf(24), daysOf(48), daysOf(168), daysOf(9999)]).toEqual([1, 2, 7, 30]);
    expect(defaultFilters('tmb').agency).toBe('mataro');
  });

  it('writes durations, distances and verdicts', () => {
    expect([gapDuration(45), gapDuration(120), gapDuration(125), gapDuration('x')]).toEqual(['45 s', '2 min', '2 min 5 s', '--']);
    expect(regainMetres({ lat: 41.5, lon: 2.4, regainedLat: 41.501, regainedLon: 2.4, count: 1, vehicles: 1, lines: [] })).toBe(111);
    expect(regainMetres({ lat: 0, lon: 0, count: 1, vehicles: 1, lines: [] })).toBeNull();
    const totals = { buses: 3, lost: 1, gpsPasses: 20, lossBuses: 1, cleanBuses: 3 };
    const verdict = (over: object, buses: never[] = []) => passesVerdict({ buses, totals: { ...totals, ...over } });
    expect(new Set([verdict({ gpsPasses: 2 }), verdict({ lost: 20, lossBuses: 2 }), verdict({ cleanBuses: 1 }), verdict({})]).size).toBe(4);
  });

  const spots = (...repeats: boolean[]) => repeats.map((recurrent) => ({ recurrent })) as never[];

  it('sums an answer up in three figures', () => {
    const totals = { mapped: 30, vehicles: 2, medianGapSec: 100, recurrentShare: 64 };
    const values = (over: object) => figures({ success: true, days: 7, totals, cells: spots(true, true, false), ...over }, 'mataro').map((f) => f.value);
    expect(values({})).toEqual(['30', '1 min 40 s', '64%']);
    expect(values({ cells: spots(false) })[2]).toBe('0%');
    // One bus: in how many places.
    expect(values({ vehicleId: '2601', buses: [{ vehicleId: '2601', sharedPct: 40 }] })[2]).toBe('3');
    expect(emptyText({ success: true, lineCode: 'L4', totals: { mapped: 0 } })).toContain('L4');
  });

  it('says what is left out of the figures and of the map', () => {
    const text = notCounted({ success: true, totals: { atTerminal: 12 }, hidden: ['2699'] });
    expect(text).toContain('12');
    expect(text).toContain('2699');
    expect(notCounted({ success: true })).toBe('');
  });

  it('leaves one-off losses off the map once a few spots repeat', () => {
    expect(singlesByDefault({ cells: spots(true, true, true, false) })).toBe(false);
    expect(singlesByDefault({ cells: spots(true, true, false) })).toBe(true);
    expect(singlesByDefault({ vehicleId: '2601', cells: spots(true, true, true, false) })).toBe(true);
  });

  it('sends one request for quick changes, keeps the map on a 429 and retries', async () => {
    vi.useFakeTimers();
    let status = 200;
    const fetch = vi.fn(async (_url: string) => status === 200
      ? reply({ success: true, cells: [{ count: 1 }], availableAgencies: [{ id: 'mataro', name: 'M' }] })
      : ({ ...reply({}, status), headers: new Headers({ 'Retry-After': '15' }) }) as Response);
    vi.stubGlobal('fetch', fetch);
    const gaps = createGaps();
    const { flush } = await import('solid-js');
    const tick = async (ms: number) => { await vi.advanceTimersByTimeAsync(ms); flush(); };
    gaps.load('/a');
    gaps.load('/b');
    await tick(250);
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(gaps.agencies()).toHaveLength(1);
    gaps.load('/b');
    await tick(250);
    expect(fetch).toHaveBeenCalledTimes(1);
    status = 429;
    gaps.load('/c');
    await tick(250);
    expect(gaps.loaded().note).toEqual({ kind: 'rate', seconds: 15 });
    expect(gaps.loaded().data!.cells).toHaveLength(1);
    status = 200;
    await tick(15000);
    expect(gaps.loaded().note).toBeNull();
    gaps.dispose();
    vi.useRealTimers();
  });
});

describe('networks', () => {
  it('ranks the scope pills by volume with Mataró first', () => {
    const ops = [{ id: 'a', name: 'A', observations: 5, visits: 5 }, { id: 'b', name: 'B', observations: 50, visits: 50 }];
    expect(scopeItems(ops, true, 'Tot').map((i) => i.id)).toEqual(['all', 'mataro', 'b', 'a', 'moventis']);
    expect(scopeItems([], false, 'Tot').map((i) => i.id)).toEqual(['all', 'mataro']);
  });
  it('names them in the header once there is data beyond Mataró', () => {
    const catalog = [{ id: 'mataro', name: 'Mataró Bus' }, { id: 'fgc', name: 'FGC', trackable: false }] as never[];
    expect(headerNetworks([], catalog, false)).toBeNull();
    expect(headerNetworks([{ id: 'fgc', name: 'FGC', visits: 2 }], catalog, true)).toEqual({ names: ['Mataró Bus', 'FGC', 'Moventis'], trains: true });
  });
});

describe('monthly failures', () => {
  it('tells a timeout, a refusal and a dead connection apart', () => {
    expect(failureOf(Object.assign(new Error(), { name: 'TimeoutError' }))).toEqual({ kind: 'timeout' });
    expect(failureOf(new ApiError('x', 503, { error: 'warming' }))).toMatchObject({ kind: 'load' });
    expect(failureOf(new Error('offline'))).toEqual({ kind: 'connect', detail: 'offline' });
  });
});
