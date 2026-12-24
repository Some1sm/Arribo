/** The statistics page when something is slow, missing or cut short, and each operator's own limits. */
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createOperators } from '../../src/pages/dades/operators/controller';
import { createReport } from '../../src/pages/dades/report/controller';
import { buildModel } from '../../src/pages/dades/report/model';
import { DEFAULT_SORTS, rankReport } from '../../src/pages/dades/report/rank';
import { clock } from '../../src/pages/dades/common/text';
import { severeFrom } from '../../src/pages/dades/rankings/heat';
import type { StopDelay } from '../../src/shared/api/analytics';
import { clearSharedCache } from '../../src/shared/api/client';
import { flush } from 'solid-js';
import { hangingFetch, reply } from '../helpers';
import { $, $$, asked, click, closeDades, hours, INCIDENTS, JOURNALISM, NETWORK, openDades, OPERATORS, settle, waitFor } from './fixtures';

vi.mock('../../src/map/gapsMap', () => ({
  createGapsMap: () => ({ setTheme() {}, show() {}, select() {}, focus() {}, drawPaths() {}, highlight() {}, destroy() {} }),
}));

afterEach(() => {
  closeDades();
  clearSharedCache();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const content = () => $('#journalism-content-container').textContent!;
const RAIL = {
  success: true,
  operators: [{ ...NETWORK.operators[0]!, bottleneckRule: { avgDelayMins: 5, severeLatePct: 20 }, stopsTotal: 312, bottleneckStopsTotal: 40 }],
};
/** A stop of a train line 4 min late: no bottleneck for a train. */
const MILD = { ...RAIL.operators[0]!.allStopDelays[0]!, stopName: 'Station Mild', stopId: 'Station Mild', avgDelay: 4, isBottleneck: false, criticalHour: '--' };

describe('the other operators of the report', () => {
  const answers = (moventis: unknown) => {
    vi.useFakeTimers();
    const { fetch, calls } = hangingFetch();
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => (url.startsWith('/api/moventis') ? Promise.resolve(reply(moventis)) : fetch(url, init)));
    return { calls, give: (path: string, body: unknown, status = 200) => calls.findLast((c) => c.url.includes(path))!.answer.resolve(reply(body, status)) };
  };

  it('do not hold back a report that is here', async () => {
    const { calls, give } = answers({ enabled: false });
    const report = createReport();
    void report.load(168);
    give('journalism', JOURNALISM);
    await vi.advanceTimersByTimeAsync(1000);
    flush();
    expect(report.state().status).toBe('loading');
    await vi.advanceTimersByTimeAsync(600);
    flush();
    expect(report.state()).toMatchObject({ status: 'ready', data: { others: 'pending', network: null } });
    // Past the 15 s of an ordinary request the trains may still come.
    await vi.advanceTimersByTimeAsync(16000);
    expect(calls.find((c) => c.url.includes('network'))!.signal.aborted).toBe(false);
    give('network', NETWORK);
    await vi.advanceTimersByTimeAsync(0);
    flush();
    expect(report.state()).toMatchObject({ status: 'ready', data: { others: 'here', network: NETWORK } });
    expect(report.busy()).toBe(false);
  });

  it('that fail are asked for again, and the page says some are missing', async () => {
    let broken = true;
    const fetch = await openDades('', { '/api/analytics/network': () => (broken ? reply({}, 500) : reply(NETWORK)) });
    await waitFor('[data-others="missing"]');
    expect(content()).toContain('some data is missing');
    broken = false;
    await click('[data-others-retry]');
    await settle();
    expect($$('[data-others]')).toEqual([]);
    expect(asked(fetch, '/api/analytics/network')).toHaveLength(2);
    // Complete now: kept like any other report.
    await click('[data-hours="48"]');
    await click('[data-hours="24"]');
    await settle();
    expect(asked(fetch, '/api/analytics/network').filter((u) => u.includes('hours=24'))).toHaveLength(2);
  });

  it('are waited for in their own scope, not called missing', () => {
    const input = { report: JOURNALISM.report, network: null, moventis: null, hours: 24, xarxa: 'fgc' };
    expect(buildModel({ ...input, dadesScope: 'rail', others: 'pending' }).kind).toBe('pending');
    expect(buildModel({ ...input, dadesScope: 'est', others: 'pending' }).kind).toBe('pending');
    expect(buildModel({ ...input, dadesScope: 'est', others: 'missing' }).kind).toBe('rail-missing');
  });

  it('of a period that was left do not go under the new one', async () => {
    const { give } = answers({ enabled: true, vehicleCount: 7 });
    const report = createReport();
    const done = report.load(168);
    give('journalism', JOURNALISM);
    give('network', NETWORK);
    await vi.advanceTimersByTimeAsync(0);
    await done;
    report.updateMoventis(24, { enabled: true, vehicleCount: 24 });
    flush();
    expect(report.moventis()).toMatchObject({ vehicleCount: 7 });
    report.updateMoventis(168, { enabled: true, vehicleCount: 168 });
    flush();
    expect(report.moventis()).toMatchObject({ vehicleCount: 168 });
  });
});

describe('the limits of each operator', () => {
  const filters = { text: '', line: '', tier: 'all' as const, minVisitsOnly: false, minVisits: 10, stopsMode: 'all' as const, sorts: DEFAULT_SORTS };
  const model = (dadesScope: 'rail' | 'bus' | 'all') => {
    const m = buildModel({ report: JOURNALISM.report, network: RAIL as never, moventis: null, hours: 24, xarxa: 'fgc', dadesScope });
    if (m.kind !== 'report') throw new Error(m.kind);
    return m;
  };

  it('decide what a bottleneck is, and a hundred stops are not all of them', () => {
    expect(rankReport(model('bus'), filters)).toMatchObject({ bottleneckMins: 1.5, cutFrom: 0, matchingTotal: 3, matchingPunctual: 1 });
    expect(rankReport(model('rail'), filters)).toMatchObject({ bottleneckMins: 5, cutFrom: 312, matchingTotal: 312, matchingBottlenecks: 40, matchingPunctual: 272, listedTotal: 1 });
    expect(rankReport(model('rail'), { ...filters, text: 'delta' })).toMatchObject({ matchingTotal: 1, matchingBottlenecks: 1 });
    expect(rankReport(model('all'), filters)).toMatchObject({ bottleneckMins: null, cutFrom: 315, matchingTotal: 4 });
  });

  it('list every bottleneck of Mataró, not the first hundred', () => {
    const one = JOURNALISM.report.allStopDelays[1]!;
    const all = Array.from({ length: 119 }, (_, i) => ({ ...one, stopId: String(i), stopName: `Stop ${i}` }));
    const m = buildModel({ report: { ...JOURNALISM.report, allStopDelays: all, rankingWorstStops: all.slice(0, 100) }, network: null, moventis: null, hours: 24, xarxa: 'mataro', dadesScope: 'bus' });
    expect(m.kind === 'report' && m.bottlenecks).toHaveLength(119);
  });

  it('are the ones in the texts and colours of a train operator', async () => {
    const network = { success: true, operators: [{ ...RAIL.operators[0]!, allStopDelays: [...RAIL.operators[0]!.allStopDelays, MILD] }] };
    await openDades('?xarxa=fgc&view=rankings', { '/api/analytics/network': network });
    await waitFor('.stop-hourly-section');
    const notice = $('.observatori-filter-notice').textContent!;
    expect(notice).toContain('≥ 5 min');
    expect(notice).toContain('272');
    expect($('[data-stops-cut]').textContent).toContain('312');
    expect($('.stop-heat-cell-btn[data-hour="8"]').title).toContain('≥15 min');
    await click('[data-toggle-stop-mode="all"]');
    const row = $$('.observatori-table tbody tr').find((tr) => tr.textContent!.includes('Station Mild'))!;
    expect(row.querySelector('.observatori-cell-delay')!.className).toContain('u-text-warning');
    expect(row.querySelector('.observatori-stop-punctual')).not.toBeNull();
    expect($('.observatori-filter-notice').textContent).not.toContain('Showing all');
    await click('.stop-heat-col-btn[data-hour="8"]');
    await settle();
    expect($$('th').map((th) => th.textContent)).toContain('Delay ≥ 15 min');
  });

  it('are not named where the stops differ', () => {
    const stop = (onTimeMaxMins: number): StopDelay => ({ stopName: 'X', lineCode: 'L1', avgDelay: 1, onTimeMaxMins, hourly: hours() });
    expect(severeFrom([stop(3)], {})).toBe(5);
    expect(severeFrom([stop(3), stop(5)], {})).toBeNull();
  });
});

describe('small promises of the statistics page', () => {
  it('names the chosen period over the operators', async () => {
    await openDades('?h=168');
    await click('[data-hours="168"]');
    await waitFor('.dades-health-strip');
    expect($('.dades-health-strip-title').textContent).toContain('(7 days)');
  });

  it('keeps the operators\' cards when a refresh fails, and tries again when the first load does', async () => {
    vi.useFakeTimers();
    let broken = true;
    const fetch = vi.fn(async () => (broken ? reply({}, 502) : reply(OPERATORS)));
    vi.stubGlobal('fetch', fetch);
    const operators = createOperators(24);
    operators.setVisible(true);
    await operators.load();
    flush();
    expect(operators.failed()).toBe(true);
    broken = false;
    await vi.advanceTimersByTimeAsync(15000);
    flush();
    expect(operators.failed()).toBe(false);
    expect(operators.ops()).toHaveLength(2);
    broken = true;
    await vi.advanceTimersByTimeAsync(120000);
    flush();
    expect(operators.failed()).toBe(false);
    expect(operators.ops()).toHaveLength(2);
    operators.dispose();
  });

  it('offers to ask for the lines again when they cannot be compared', async () => {
    let broken = true;
    const lines = { lines: [{ id: 'L1', code: 'L1' }], operators: [] };
    await openDades('', { '/api/lines': () => (broken ? reply({}, 503) : reply(lines)), '/api/analytics/speeds': { success: true, directions: [] }, '/api/analytics/compare': { success: true, lines: [], hours: 24, onTimeMinMins: -1, onTimeMaxMins: 3 } });
    await waitFor('#compare-section [data-cmp-retry]');
    broken = false;
    await click('#compare-section [data-cmp-retry]');
    await settle();
    expect($$('#compare-section [data-cmp-retry]')).toEqual([]);
  });

  it('says there is no worst stop in the reader\'s words', async () => {
    const quiet = { ...INCIDENTS, summary: { ...INCIDENTS.summary, worstStop: null, worstStopCount: 0, maxDelayMins: null, maxCommercialDelayMins: null } };
    await openDades('?xarxa=mataro&tab=incidents', { '/api/analytics/incidents': quiet });
    await waitFor('.inc-kpi-stop');
    expect($('.inc-kpi-stop').textContent).toBe('None');
    expect($('.inc-kpi-grid .kpi-value').textContent).toBe('—');
  });

  it('writes its times in Catalonia\'s, summer and winter', () => {
    expect(clock(new Date('2026-01-10T08:30:05Z'))).toBe('09:30');
    expect(clock(new Date('2026-07-10T08:30:05Z'), 8)).toBe('10:30:05');
    expect(clock(new Date('2026-03-29T00:59:00Z'))).toBe('01:59');
    expect(clock(new Date('2026-03-29T01:00:00Z'))).toBe('03:00');
    expect(clock(new Date('2026-10-25T00:59:00Z'))).toBe('02:59');
    expect(clock(new Date('2026-10-25T01:00:00Z'))).toBe('02:00');
    expect(clock(new Date(NaN))).toBe('');
  });
});
