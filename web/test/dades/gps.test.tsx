/** The signal-loss section: its lists, what the map is given and the ranking. */
import { afterEach, expect, it, vi } from 'vitest';
import type { GapsData } from '../../src/map/gapsMap';
import { setLang } from '../../src/shared/i18n/runtime';
import { $, $$, asked, click, closeDades, openDades, settle, waitFor } from './fixtures';

const map = vi.hoisted(() => ({ setTheme: vi.fn(), show: vi.fn(), select: vi.fn(), focus: vi.fn(), drawPaths: vi.fn(), highlight: vi.fn(), destroy: vi.fn() }));
vi.mock('../../src/map/gapsMap', () => ({ createGapsMap: () => map }));

afterEach(async () => {
  closeDades();
  vi.restoreAllMocks();
  await setLang('ca');
});

const cell = (count: number, recurrent: boolean) => ({ lat: 41.5, lon: 2.4, count, vehicles: 2, recurrent, medianGapSec: 100, lines: ['L1'], stopName: `Stop ${count}` });
const ANSWER = {
  success: true,
  agency: 'mataro',
  days: 7,
  availableAgencies: [{ id: 'mataro', name: 'Mataró Bus' }, { id: 'fgc', name: 'FGC' }],
  totals: { mapped: 60, vehicles: 9, medianGapSec: 125, recurrentShare: 70 },
  cells: [...[20, 12, 9, 7, 5, 4, 3].map((n) => cell(n, true)), cell(1, false), cell(1, false)],
  gaps: [],
  buses: Array.from({ length: 8 }, (_, i) => ({ vehicleId: `26${i}0`, lines: ['L1'], gaps: 9 - i, verdict: i ? 'normal' : 'suspect' })),
  fleet: { inService: 20, withoutLoss: 11 },
};
const drawn = () => (map.show.mock.calls.at(-1)![0] as GapsData).cells.length;
const tick = async (box: string) => {
  const input = $<HTMLInputElement>(box);
  input.checked = !input.checked;
  input.dispatchEvent(new Event('change', { bubbles: true }));
  await settle();
};
const choose = async (list: string, value: string) => {
  const select = $<HTMLSelectElement>(list);
  select.value = value;
  select.dispatchEvent(new Event('change', { bubbles: true }));
  await settle();
};

it('shows the spots that repeat first, and the rest on request', async () => {
  const fetch = await openDades('?view=signal', { '/api/analytics/gps-gaps': ANSWER });
  await waitFor('[data-gps-cell]');
  expect($$('#gps-gaps-figures .kpi-value').map((e) => e.textContent)).toEqual(['60', '2 min 5 s', '70%']);
  expect($('#gps-gaps-summary').hidden).toBe(true);
  expect(drawn()).toBe(7);
  await tick('#gps-gaps-singles');
  expect(drawn()).toBe(9);

  expect($$('[data-gps-cell]')).toHaveLength(5);
  await click('[data-gps-more="spots"]');
  expect($$('[data-gps-cell]')).toHaveLength(9);
  expect($$('[data-gps-bus]')).toHaveLength(6);
  await click('[data-gps-more="buses"]');
  expect($$('[data-gps-bus]')).toHaveLength(8);
  expect($<HTMLDetailsElement>('#gps-gaps-how').open).toBe(false);

  const last = () => asked(fetch, '/api/analytics/gps-gaps').at(-1)!;
  await choose('#gps-gaps-lines', 'L4');
  await vi.waitFor(() => expect(last()).toContain('line=L4'));
  await tick('#gps-gaps-hide');
  await vi.waitFor(() => expect(last()).toContain('hide=suspect'));
  await choose('#gps-gaps-agency', 'fgc');
  await vi.waitFor(() => expect(last()).toMatch(/line=all&agency=fgc$/));
});
