import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { edgeTsv, investigationReport } from '../../src/pages/dades/incidents/export';
import { setLang } from '../../src/shared/i18n/runtime';
import { $, $$, asked, click, closeDades, openDades, settle, waitFor, type Routes } from './fixtures';

vi.mock('../../src/map/gapsMap', () => ({
  createGapsMap: () => ({ setTheme() {}, show() {}, select() {}, focus() {}, drawPaths() {}, highlight() {}, destroy() {} }),
}));

beforeEach(() => setLang('ca'));
afterEach(async () => {
  closeDades();
  vi.restoreAllMocks();
  await setLang('ca');
});

const HOUR = 3600000;
/** Mataró has a month, FGC 30 hours. The fixture sets the clock, so the answer is made when asked. */
const since = (mataro = 720, fgc = 30, gaps = 720): Routes => ({
  '/api/analytics/since': () =>
    new Response(
      JSON.stringify({
        success: true,
        delays: { mataro: Date.now() - mataro * HOUR, fgc: Date.now() - fgc * HOUR },
        gaps: { fgc: Date.now() - gaps * HOUR },
      }),
      { status: 200 },
    ),
});
const note = () => $('#dades-partial-note')?.textContent ?? '';

describe('a period only partly covered', () => {
  it('names the operators and since when, only for the periods that begin earlier', async () => {
    const fetch = await openDades('', since());
    await settle();
    expect(asked(fetch, '/api/analytics/since')).toHaveLength(1);
    expect(note()).toBe('');
    await click('[data-hours="48"]');
    expect(note()).toMatch(/^El període no hi és sencer per a tothom\. Hi ha dades des de: FGC \(.+\)\.$/);
    expect(note()).not.toContain('Mataró');
    await click('[data-hours="24"]');
    expect(note()).toBe('');
  });

  it('says it for the one operator chosen, in the language of the page', async () => {
    await openDades('?xarxa=fgc&h=168', since());
    await settle();
    expect(note()).toMatch(/^Només hi ha dades des del .+: el període no hi és sencer\.$/);
    await setLang('en');
    await settle();
    expect(note()).toMatch(/^There is only data since .+: the period is not complete\.$/);
  });

  it('looks at the lost signals in their own view', async () => {
    await openDades('?xarxa=fgc&h=168&view=signal', since());
    await settle();
    expect(note()).toBe('');
  });

  it('covers the incidents and the month, and the text copied from them', async () => {
    await openDades('?xarxa=mataro&tab=incidents', since(50));
    await settle();
    expect(note()).toContain('Només hi ha dades des del');
    expect(investigationReport([], 'all', 168)).toContain('Dades disponibles des del');
    expect(investigationReport([], 'all', 24)).not.toContain('Dades disponibles des del');
    expect(edgeTsv([], 168).split('\n')).toHaveLength(1);
    closeDades();
    await openDades('?xarxa=mataro&tab=monthly&month=2020-02', since(50));
    await settle();
    expect(note()).toContain('Només hi ha dades des del');
  });

  it('says it for the operators compared', async () => {
    const line = (agencyId: string, operator: string, code: string) => ({
      agencyId, operator, line: code, tier: 'measured', samples: 50, avgDelay: 1, medianDelay: 1, p90Delay: 3, onTimePct: 90, byHour: [],
    });
    await openDades('?xarxa=mataro&h=48&compara=fgc:S1,mataro:L1', {
      ...since(),
      '/api/analytics/compare': {
        success: true, hours: 48, onTimeMinMins: -1, onTimeMaxMins: 3, lines: [line('fgc', 'FGC', 'S1'), line('mataro', 'Mataró Bus', 'L1')],
      },
    });
    const partial = await waitFor('[data-cmp-partial]');
    expect(partial.textContent).toContain('FGC');
    expect(partial.textContent).not.toContain('Mataró');
    expect($$('#dades-partial-note')).toHaveLength(0);
  });
});
