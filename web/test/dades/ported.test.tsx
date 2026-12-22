/** Assertions of the old page's suites in test/: headings, tabs, dictionaries, tiers and request life cycles. */
import { flush } from 'solid-js';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { copyReport, copyTable } from '../../src/pages/dades/incidents/copy';
import { createMonthly } from '../../src/pages/dades/monthly/controller';
import { createReport } from '../../src/pages/dades/report/controller';
import { initI18n, setLang } from '../../src/shared/i18n/runtime';
import { dadesNs } from '../../src/shared/i18n/ns/dades';
import { hangingFetch, reply } from '../helpers';
import { $, $$, click, closeDades, JOURNALISM, MONTHLY, OPERATORS, openDades, settle, waitFor } from './fixtures';

vi.mock('../../src/map/gapsMap', () => ({
  createGapsMap: () => ({ setTheme() {}, show() {}, select() {}, focus() {}, drawPaths() {}, highlight() {}, destroy() {} }),
}));

afterEach(async () => {
  closeDades();
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  await setLang('ca');
});

const noSkippedHeadings = () => {
  const levels = $$('h1, h2, h3, h4, h5, h6').map((h) => Number(h.tagName[1]));
  expect(levels.filter((l) => l === 1)).toHaveLength(1);
  levels.forEach((level, i) => expect([i, level - (levels[i - 1] ?? 0) <= 1]).toEqual([i, true]));
};

describe('/dades structure', () => {
  it('has one h1 and skips no heading level on the overview, rankings and monthly report', async () => {
    await openDades();
    await waitFor('#journalism-content-container figure');
    await waitFor('#op-fgc');
    noSkippedHeadings();
    await click('#tab-dades-rankings');
    await waitFor('#journalism-content-container table');
    noSkippedHeadings();
    expect($$('h4.observatori-table-title')).toEqual([]);
    closeDades();
    await openDades('?xarxa=mataro&tab=monthly');
    await waitFor('#journalism-monthly-container table');
    noSkippedHeadings();
  });

  it('ties every tab to a panel and announces the one chosen', async () => {
    await openDades('?xarxa=mataro');
    await waitFor('#journalism-content-container figure');
    for (const tab of $$('#dades-view-tabs [role=tab]')) {
      const panel = document.getElementById(tab.getAttribute('aria-controls')!);
      expect(panel?.getAttribute('role')).toBe('tabpanel');
    }
    const status = $('#dades-tab-status');
    expect(status.className).toContain('sr-only');
    expect(status.getAttribute('aria-live')).toBe('polite');
    for (const [id, said] of [['#tab-dades-rankings', 'Línies i Parades'], ['#tab-dades-overview', 'Resum'], ['#tab-dades-signal', 'GPS i Salut']] as const) {
      await click(id);
      expect(status.textContent).toContain(said);
      const panel = document.getElementById($(id).getAttribute('aria-controls')!)!;
      expect(panel.getAttribute('aria-labelledby')).toBe($(id).id);
    }
  });
});

describe('/dades dictionaries', () => {
  const all: Record<string, Record<string, string>> = { ca: dadesNs.ca };
  beforeAll(async () => {
    all.es = (await dadesNs.load.es()).default;
    all.en = (await dadesNs.load.en()).default;
  });

  it('keeps the Catalan GPS texts', () => {
    expect(all.ca).toMatchObject({
      'dades.gpsTitle': 'On perden el GPS els autobusos',
      'dades.gpsSubtitle': "Llocs on un bus deixa d'enviar la seva posició durant 90 s o més i el mapa en directe l'ha d'estimar.",
      'dades.gpsLegendRecurrent': 'Punt recurrent (3+ pèrdues, 2+ busos)',
      'dades.gpsBusesTitle': 'Quins busos el perden més',
      'dades.gpsAllLines': 'Totes',
    });
    expect(all.ca!['dades.gpsBusesIntro']).toBeTruthy();
  });

  it('does not drift in meaning', () => {
    expect(all.ca!['dades.gpsStopSummaryAll']).toContain('mediana {median}');
    expect(all.ca!['dades.gpsStopSummaryAll']).not.toContain('mitjana');
    expect(all.en!['dades.railScopeNote']).toContain('Thermometer');
    expect(all.en!['dades.railScopeNote']).not.toContain('Termòmetre');
    for (const lang of ['ca', 'es']) expect([lang, Object.values(all[lang]!).filter((v) => /\braw\b/i.test(v.replace(/\{\w+\}/g, '')))]).toEqual([lang, []]);
    expect([all.ca!['dades.incRawOne'], all.ca!['dades.incRawMany']]).toEqual(['mostra en brut', 'mostres en brut']);
    expect([all.es!['dades.incRawOne'], all.es!['dades.incRawMany']]).toEqual(['muestra en bruto', 'muestras en bruto']);
  });

  it('names every tier and never calls a timetable estimated; the heatmap toggle is not the column name', () => {
    for (const lang of ['ca', 'es', 'en']) {
      const d = all[lang]!;
      for (const key of ['measured', 'predicted', 'timetable', 'method.gps', 'method.operator_gps', 'method.operator_delay', 'method.operator_prediction', 'noRealtime', 'groupMeasured', 'groupPredicted', 'groupTimetable', 'predictedNote']) {
        expect([lang, key, Boolean(d[`tier.${key}`])]).toEqual([lang, key, true]);
      }
      expect(d['tier.timetable']).not.toMatch(/estima/i);
      for (const key of ['dades.heatColExpand', 'dades.heatColCollapse']) {
        expect(d[key]).toBeTruthy();
        expect(d[key]).not.toBe(d['dades.heatColStopLine']);
      }
    }
  });
});

const fgc = OPERATORS.operators[0]!;
const withOperators = (...operators: object[]) => ({ '/api/analytics/operators': { ...OPERATORS, operators } });
const card = (id: string) => $(`#op-${id}`).closest('article')!;

describe('/dades operator tiers', () => {
  it('claims no tier or method that was not sent, and draws no figures for a timetable', async () => {
    const { tier: _tier, method: _method, ...bare } = fgc;
    await openDades('', withOperators(
      { ...bare, id: 'bare', name: 'Bare' },
      { ...fgc, id: 'sched', name: 'Sched', tier: 'timetable' },
      { ...fgc, id: 'guess', name: 'Guess', tier: 'predicted', method: 'operator_prediction' },
    ));
    await waitFor('#op-guess');
    expect(card('bare').querySelector('[data-tier], [data-method]')).toBeNull();
    expect(card('bare').querySelector('.op-kpis')).toBeTruthy();
    expect(card('sched').querySelector('.op-kpis, .op-bar, .op-table, .op-stations')).toBeNull();
    expect(card('sched').textContent).not.toContain('60%');
    const predicted = $('[data-tier-group="predicted"]');
    expect(predicted.contains(card('guess'))).toBe(true);
    expect(predicted.textContent).toContain(dadesNs.ca['tier.predictedNote']);
  });

  it.each([
    [3, 'is-warn', 'op-late'],
    [5, 'is-good', 'op-ontime'],
    [undefined, 'is-good', 'op-ontime'],
  ])('grades 4.3 minutes by an on-time bound of %s', async (max, kpi, cell) => {
    await openDades('', withOperators({ ...fgc, avgDelay: 4.3, onTimeMaxMins: max, lines: [{ line: 'S1', avgDelay: 4.3, visits: 3 }] }));
    await waitFor('#op-fgc');
    const value = [...card('fgc').querySelectorAll('.kpi-value')][1]!;
    expect(value.classList.contains(kpi)).toBe(true);
    expect(card('fgc').querySelector('.op-table td')!.className).toBe(cell);
  });
});

describe('/dades monthly requests', () => {
  const stubbed = (answer: () => Promise<Response> | Response) => vi.stubGlobal('fetch', vi.fn(async () => answer()));
  const load = async (month: string) => {
    const monthly = createMonthly();
    await monthly.load(month, true);
    flush();
    return monthly.state();
  };

  it('tells an unreadable 500, a dead connection and a refused answer apart', async () => {
    stubbed(() => ({ ...reply(null, 500), json: async () => { throw new SyntaxError('no'); } }) as Response);
    expect(await load('2026-01')).toMatchObject({ status: 'error', failure: { kind: 'load', detail: expect.stringContaining('500') } });
    stubbed(() => Promise.reject(new TypeError('offline')));
    expect(await load('2026-01')).toMatchObject({ status: 'error', failure: { kind: 'connect', detail: 'offline' } });
    stubbed(() => reply({ success: true, error: 'broken' }));
    expect(await load('2026-01')).toMatchObject({ status: 'error', failure: { kind: 'load', detail: 'broken' } });
  });

  it('times out after 15 seconds', async () => {
    vi.useFakeTimers();
    vi.stubGlobal('fetch', hangingFetch().fetch);
    const monthly = createMonthly();
    const done = monthly.load('2026-02', true);
    await vi.advanceTimersByTimeAsync(15001);
    await done;
    flush();
    expect(monthly.state()).toMatchObject({ status: 'error', failure: { kind: 'timeout' } });
  });

  it('drops an older month and says nothing when the tab is left', async () => {
    const { fetch, calls } = hangingFetch();
    vi.stubGlobal('fetch', fetch);
    const monthly = createMonthly();
    const first = monthly.load('2026-03', true);
    const second = monthly.load('2026-04', true);
    expect(calls[0]!.signal.aborted).toBe(true);
    calls[1]!.answer.resolve(reply({ ...MONTHLY, month: '2026-04' }));
    await Promise.all([first, second]);
    flush();
    expect(monthly.state()).toMatchObject({ status: 'ready', data: { month: '2026-04' } });
    const third = monthly.load('2026-05', true);
    monthly.dispose();
    await third;
    flush();
    expect(calls[2]!.signal.aborted).toBe(true);
    expect(monthly.state().status).toBe('loading');
  });

  it('asks again from the retry button', async () => {
    let broken = true;
    await openDades('?xarxa=mataro&tab=monthly&month=2026-07', { '/api/analytics/report/monthly': () => (broken ? reply({ error: 'x' }, 500) : reply({ ...MONTHLY, month: '2026-07' })) });
    await waitFor('#btn-retry-monthly-report');
    broken = false;
    await click('#btn-retry-monthly-report');
    await settle();
    await waitFor('#journalism-monthly-container table');
    expect($$('#btn-retry-monthly-report')).toEqual([]);
  });
});

describe('/dades report requests', () => {
  const journalism = (calls: ReturnType<typeof hangingFetch>['calls'], hours: number) => calls.find((c) => c.url.includes(`journalism?hours=${hours}`))!;

  it('aborts the whole group of a period that was left and ignores its answers', async () => {
    const { fetch, calls } = hangingFetch();
    vi.stubGlobal('fetch', fetch);
    await initI18n([dadesNs]);
    const report = createReport();
    const first = report.load(24, true);
    const old = calls.filter((c) => !c.url.includes('moventis'));
    const asked = calls.length;
    const second = report.load(48, true);
    expect(old).toHaveLength(2);
    expect(old.every((c) => c.signal.aborted)).toBe(true);
    for (const call of calls.slice(asked)) call.answer.resolve(reply(call.url.includes('journalism') ? JOURNALISM : {}));
    journalism(old, 24).answer.resolve(reply(JOURNALISM));
    await Promise.all([first, second]);
    flush();
    expect(report.state()).toMatchObject({ status: 'ready', data: { hours: 48 } });
  });

  it('says so after 15 seconds without an answer', async () => {
    vi.useFakeTimers();
    vi.stubGlobal('fetch', hangingFetch().fetch);
    const report = createReport();
    const done = report.load(168, true);
    await vi.advanceTimersByTimeAsync(15001);
    await done;
    flush();
    expect(report.state().status).toBe('error');
  });
});

describe('/dades copy feedback', () => {
  it.each([
    ['the edge table', (b: HTMLElement) => copyTable(b, 'x'), 2500],
    ['a report', (b: HTMLElement) => copyReport(b, 'x', 'dades.copyAnomPrompt'), 3000],
  ])('puts the label of %s back', async (_name, copy, after) => {
    vi.useFakeTimers();
    vi.stubGlobal('navigator', Object.assign(Object.create(navigator), { clipboard: { writeText: async () => {} } }));
    await initI18n([dadesNs]);
    const button = document.body.appendChild(document.createElement('button'));
    button.textContent = 'Copy';
    copy(button);
    await vi.advanceTimersByTimeAsync(1);
    expect(button.textContent).not.toBe('Copy');
    await vi.advanceTimersByTimeAsync(after - 2);
    expect(button.textContent).not.toBe('Copy');
    await vi.advanceTimersByTimeAsync(2);
    expect(button.textContent).toBe('Copy');
  });
});
