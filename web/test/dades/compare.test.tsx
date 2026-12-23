import { afterEach, describe, expect, it, vi } from 'vitest';
import { choices, limitText, parseRefs, slower, speedClass } from '../../src/pages/dades/compare/model';
import { setLang } from '../../src/shared/i18n/runtime';
import { reply } from '../helpers';
import { $, $$, asked, click, closeDades, LINES, openDades, settle, waitFor } from './fixtures';

vi.mock('../../src/map/gapsMap', () => ({
  createGapsMap: () => ({ setTheme() {}, show() {}, select() {}, focus() {}, drawPaths() {}, highlight() {}, destroy() {} }),
}));

afterEach(async () => {
  closeDades();
  vi.restoreAllMocks();
  await setLang('ca');
});

const BY_HOUR = [
  { hour: '08', samples: 6, avgDelay: 3, onTimePct: 70 },
  { hour: '00', samples: 6, avgDelay: 1, onTimePct: 90 },
];
const ROW = { tier: 'measured', avgDelay: 2.5, medianDelay: 2, p90Delay: 7, onTimePct: 80, byHour: BY_HOUR };
const DELAYS = {
  success: true,
  hours: 24,
  onTimeMinMins: -1,
  onTimeMaxMins: 3,
  lines: [
    { agencyId: 'mataro', line: 'L1', operator: 'Mataró Bus', samples: 12, ...ROW },
    { agencyId: 'fgc', line: 'S1', operator: 'FGC', samples: 12, ...ROW },
    { agencyId: 'mataro', line: 'L2', operator: 'Mataró Bus', samples: 0, byHour: [] },
  ],
};
const SPEEDS = {
  success: true,
  agencyId: 'mataro',
  line: 'L1',
  days: 7,
  since: '2026-12-15',
  basis: 'gps',
  directions: [
    {
      directionId: 0,
      headsign: 'Hospital',
      missing: 1,
      overLimit: 1,
      total: { scheduledKmh: 20, realKmh: 15, limitKmh: 43 },
      sections: [{ from: 'Stop Alpha', to: 'Stop Beta', runs: 4, held: 1, scheduledKmh: 20, realKmh: 14, limitLow: 30, limitHigh: 50, limitKnownPct: 80, overLimit: true }],
    },
  ],
};
const open = (search: string, speeds: unknown = SPEEDS) =>
  openDades(search, { '/api/analytics/compare': DELAYS, '/api/analytics/speeds': speeds });

describe('compared lines', () => {
  it('are read from the address: known shape, no repeats, four at most', () => {
    expect(parseRefs(null)).toEqual([]);
    expect(parseRefs('mataro:L1, fgc:S1,fgc:S1,Bad:1,nope,aa:')).toEqual(['mataro:L1', 'fgc:S1']);
    expect(parseRefs('aa:1,aa:2,aa:3,aa:4,aa:5')).toHaveLength(4);
  });

  it('offer only operators whose delays are recorded', () => {
    const got = choices(LINES.lines as never, new Set(['fgc']));
    expect(got.map((o) => o.id)).toEqual(['fgc']);
    expect(got[0]!.lines[0]!.ref).toBe('fgc:S1');
  });

  it('go by group, and each line keeps the company that runs it', () => {
    const line = { id: 'L1', code: 'L1', name: 'Igualada', agency: 'Monbus', agencyId: 'gencat_bus', groupName: 'Bus Interurbà', lineRef: 'gencat_bus:L1' };
    const [group] = choices([line], new Set(['gencat_bus']));
    expect(group!.name).toBe('Bus Interurbà');
    expect(group!.lines[0]!.company).toBe('Monbus');
  });

  it('are called slow against their own timetable only', () => {
    expect(slower({ realKmh: 15, scheduledKmh: 20 })).toBe(25);
    expect(slower({ realKmh: 15 })).toBeNull();
    expect(speedClass({ realKmh: 14, scheduledKmh: 20 })).toBe('op-severe');
    expect(speedClass({ realKmh: 20, scheduledKmh: 20 })).toBe('op-ontime');
    expect(speedClass({})).toBe('');
  });
});

describe('/dades comparison', () => {
  it('shows the delays and real speeds of the lines in the address, and changes them', async () => {
    const fetch = await open('?compara=mataro:L1,fgc:S1');
    await waitFor('[data-cmp-row="fgc:S1"]');
    expect(decodeURIComponent(asked(fetch, '/api/analytics/compare')[0]!)).toContain('lines=mataro:L1,fgc:S1');
    // A line without observations says so.
    expect($('[data-cmp-row="mataro:L2"] td[colspan]').textContent).toBeTruthy();
    // The service day starts in the morning: 8 h comes before midnight.
    expect($$('.cmp-hours thead th').slice(1).map((th) => th.textContent)).toEqual(['8h', '0h']);
    await waitFor('#compare-section .spd-direction');
    for (const table of $$('#compare-section table')) expect(table.querySelector('caption')?.textContent).toBeTruthy();
    expect($('#compare-section .spd-direction').textContent).toContain('Stop Beta');
    expect($$('#compare-section .spd-table tbody td').slice(0, 2).map((td) => td.textContent)).toEqual(['30–50', '20 ⚠']);
    expect($('#compare-section .spd-direction').textContent).toContain('43 km/h');
    expect($('[data-spd-over]').textContent).toContain('1');
    expect(asked(fetch, '/api/analytics/speeds')[0]).toContain('agency=mataro&line=L1');

    const add = $<HTMLSelectElement>('[data-cmp-line]');
    add.value = 'mataro:L2';
    add.dispatchEvent(new Event('change', { bubbles: true }));
    await settle();
    expect(new URLSearchParams(location.search).get('compara')).toBe('mataro:L1,fgc:S1,mataro:L2');
    await click('.cmp-remove');
    expect(new URLSearchParams(location.search).get('compara')).toBe('fgc:S1,mataro:L2');
  });

  it('keeps both lists in place, above the lines, when no more fit', async () => {
    await open('?compara=mataro:L1,fgc:S1,mataro:L2,fgc:S2');
    await waitFor('[data-cmp-row="fgc:S1"]');
    const picker = $('.cmp-picker');
    expect(picker.firstElementChild).toBe($('.cmp-add'));
    expect($<HTMLSelectElement>('[data-cmp-line]').disabled).toBe(true);
    expect($<HTMLSelectElement>('[data-cmp-operator]').disabled).toBe(false);
    expect($('[data-cmp-full]').textContent).toBeTruthy();
    await click('.cmp-remove');
    expect($<HTMLSelectElement>('[data-cmp-line]').disabled).toBe(false);
    expect($('[data-cmp-full]')).toBeNull();
  });

  it('asks again by itself when refused, and offers to when it keeps failing', async () => {
    let status = 429;
    const compare = () => (status === 200 ? reply(DELAYS) : ({ ...reply({}, status), headers: new Headers({ 'Retry-After': '1' }) }) as Response);
    await openDades('?compara=mataro:L1,fgc:S1', { '/api/analytics/compare': compare, '/api/analytics/speeds': SPEEDS });
    const waiting = await waitFor('[data-cmp-wait="waiting"]');
    expect(waiting.textContent).toContain('1 s');
    expect(waiting.querySelector('button')).toBeNull();
    status = 400;
    await vi.waitFor(() => expect($('[data-cmp-retry]')).toBeTruthy(), 3000);
    status = 200;
    await click('[data-cmp-retry]');
    await waitFor('[data-cmp-row="fgc:S1"]');
    expect($('[data-cmp-wait]')).toBeNull();
  });

  it('says when the limit of a section is not known', async () => {
    const [direction] = SPEEDS.directions;
    const { limitLow: _low, limitHigh: _high, limitKnownPct: _known, overLimit: _over, ...bare } = direction!.sections[0]!;
    await open('?compara=mataro:L1', { ...SPEEDS, directions: [{ ...direction, sections: [bare] }] });
    await waitFor('#compare-section .spd-direction');
    expect($('#compare-section .spd-table tbody td').textContent).toBe('desconegut');
  });

  it('says so when an operator gives nothing to measure speeds with', async () => {
    await open('?compara=mataro:L1', { ...SPEEDS, since: null, basis: null, directions: [] });
    const before = await waitFor('#compare-section [data-spd-none]');
    expect(before.textContent).toBeTruthy();
    expect($('#compare-section .spd-direction')).toBeNull();
  });
});

describe('speed limits', () => {
  it('shows one limit, a range, or that it is the general one', () => {
    expect(limitText({ limitLow: 50, limitHigh: 50, limitKnownPct: 100 })).toBe('50');
    expect(limitText({ limitLow: 30, limitHigh: 80, limitKnownPct: 90 })).toBe('30–80');
    expect(limitText({ limitLow: 30, limitHigh: 30, limitKnownPct: 0 })).toBe('≈30');
    expect(limitText({})).toBe('—');
  });
});
