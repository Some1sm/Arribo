// What the figures of /dades stand on: feeds without positions, one period, few observations.
import { afterEach, describe, expect, it, vi } from 'vitest';
import { setLang } from '../../src/shared/i18n/runtime';
import { $, $$, asked, click, closeDades, openDades, OPERATORS, waitFor } from './fixtures';
import { buildQuery, readUrl } from '../../src/pages/dades/state';

afterEach(async () => {
  closeDades();
  vi.useRealTimers();
  vi.restoreAllMocks();
  await setLang('ca');
});

const amb = (feed: object) => ({
  '/api/analytics/operators': {
    ...OPERATORS,
    operators: [{ ...OPERATORS.operators[0], id: 'amb', name: 'AMB', shortName: 'AMB', mode: 'bus', feed }],
  },
});

describe('an operator whose feed gives predictions only', () => {
  it('says so instead of "0 buses now"', async () => {
    await openDades('', amb({ positions: false, tripsNow: 512, fetchAgeSec: 20 }));
    await setLang('ca');
    const chip = await waitFor('[aria-labelledby="op-amb"] .op-feed');
    expect(chip.textContent).toContain('previsions de 512 viatges (sense posicions)');
    expect(chip.textContent).not.toContain('busos ara');
    await setLang('en');
    await waitFor('[aria-labelledby="op-amb"] .op-feed');
    expect($('[aria-labelledby="op-amb"] .op-feed').textContent).toContain('predictions for 512 trips (no positions)');
  });
});

const pressed = () => $$('#journalism-timeframe-tabs [aria-pressed="true"]').map((b) => b.dataset.hours);
const incidentHours = (fetch: Awaited<ReturnType<typeof openDades>>) =>
  asked(fetch, '/api/analytics/incidents').map((u) => new URL(u, 'http://x').searchParams.get('hours'));

describe('one period for the whole page', () => {
  it('the incidents start at seven days, and a chosen period holds on every view', async () => {
    const fetch = await openDades('?xarxa=mataro&tab=incidents');
    await waitFor('.inc-header-card');
    expect(pressed()).toEqual(['168']);
    expect(incidentHours(fetch)).toEqual(['168']);
    expect($$('[data-incident-hours]')).toEqual([]);
    await click('[data-hours="48"]');
    await waitFor('.inc-header-card');
    expect($('#btn-observatori-incidents').getAttribute('aria-selected')).toBe('true');
    expect(incidentHours(fetch).at(-1)).toBe('48');
    expect(window.location.search).toBe('?xarxa=mataro&tab=incidents&h=48');
    await click('#tab-dades-overview');
    expect(pressed()).toEqual(['48']);
    expect(window.location.search).toBe('?xarxa=mataro&h=48');
  });

  it('keeps ?h= links, also 24 h on the incidents', async () => {
    const fetch = await openDades('?xarxa=mataro&tab=incidents&h=24');
    await waitFor('.inc-header-card');
    expect(pressed()).toEqual(['24']);
    expect(incidentHours(fetch)).toEqual(['24']);
    expect(buildQuery({ ...readUrl('?tab=incidents&h=24'), xarxa: 'all', lineActive: true })).toBe('?tab=incidents&h=24');
  });

  it('shows no period selector where it does nothing', async () => {
    await openDades('?xarxa=mataro');
    const views = [['#btn-observatori-monthly', true], ['#btn-observatori-termometre', true], ['#btn-observatori-incidents', false], ['#tab-dades-signal', false], ['#tab-dades-rankings', false]] as const;
    for (const [tab, hidden] of views) {
      await click(tab);
      expect($('#journalism-timeframe-tabs').classList.contains('u-hidden'), tab).toBe(hidden);
      expect($('.observatori-csv-actions').classList.contains('u-hidden'), tab).toBe(hidden);
    }
  });
});

describe('the daily trend', () => {
  it('opens at its newest day', async () => {
    // jsdom lays nothing out: a chart wider than its box.
    const size = (name: 'clientWidth' | 'scrollWidth', px: number) => vi.spyOn(HTMLElement.prototype, name, 'get').mockReturnValue(px);
    size('clientWidth', 300);
    size('scrollWidth', 900);
    const set = vi.spyOn(Element.prototype, 'scrollLeft', 'set');
    await openDades('');
    await waitFor('#op-trend-fgc .hourly-chart-container');
    const chart = $('#op-trend-fgc .hourly-chart-container');
    expect(set.mock.contexts).toContain(chart);
    expect(set.mock.calls.at(-1)).toEqual([900]);
  });
});
