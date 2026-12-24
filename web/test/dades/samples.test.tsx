// Punctuality needs enough observations: the same minimum in every table, and in the order of a ranking.
import { afterEach, describe, expect, it, vi } from 'vitest';
import { setLang } from '../../src/shared/i18n/runtime';
import { rankReport, DEFAULT_SORTS, type Sorts } from '../../src/pages/dades/report/rank';
import { fmtRate } from '../../src/pages/dades/operators/format';
import type { ReportModel } from '../../src/pages/dades/report/model';
import { $$, closeDades, openDades, OPERATORS, waitFor } from './fixtures';

afterEach(async () => {
  closeDades();
  vi.restoreAllMocks();
  await setLang('ca');
});

const model = {
  isAllScope: false,
  netOps: [],
  lines: [
    { lineCode: 'L1', sampleCount: 2, avgDelay: 30, onTimePercentage: 0 },
    { lineCode: 'L2', sampleCount: 100, avgDelay: 4, onTimePercentage: 60 },
    { lineCode: 'L3', sampleCount: 10, avgDelay: 1, onTimePercentage: 90 },
  ],
  stops: [],
  bottlenecks: [],
  agencies: [],
} as unknown as ReportModel;

const order = (sorts: Partial<Sorts>) =>
  rankReport(model, { text: '', line: '', tier: 'all', minVisitsOnly: false, minVisits: 10, stopsMode: 'all', sorts: { ...DEFAULT_SORTS, ...sorts } }).lines.map((l) => l.lineCode);

describe('few observations', () => {
  it('never lead a ranking, in either direction', () => {
    expect(order({})).toEqual(['L2', 'L3', 'L1']);
    expect(order({ mostDelayed: { key: 'onTimePercentage', asc: true } })).toEqual(['L2', 'L3', 'L1']);
    expect(order({ mostDelayed: { key: 'onTimePercentage', asc: false } })).toEqual(['L3', 'L2', 'L1']);
    // A count or a name is no ranking: the plain order.
    expect(order({ mostDelayed: { key: 'sampleCount', asc: true } })).toEqual(['L1', 'L3', 'L2']);
    expect(order({ mostDelayed: { key: 'lineCode', asc: true } })).toEqual(['L1', 'L2', 'L3']);
  });

  it('names the lines whose delay cannot be known, also without any figure', async () => {
    const op = { ...OPERATORS.operators[0], unknownLines: ['L10', 'L20'], visits: 0, lines: [] };
    await openDades('', { '/api/analytics/operators': { ...OPERATORS, operators: [op] } });
    await setLang('en');
    const note = '[aria-labelledby="op-fgc"] [data-unknown-lines]';
    await waitFor(note);
    expect($$(note)[0]!.textContent).toContain('We cannot tell if these run on time: L10, L20.');
  });

  it('show so in an operator card, after the lines with enough', async () => {
    const op = { ...OPERATORS.operators[0], lines: [{ line: 'S9', avgDelay: 20, onTimePct: 0, visits: 2 }, { line: 'S1', avgDelay: 6, onTimePct: 60, visits: 100 }] };
    await openDades('', { '/api/analytics/operators': { ...OPERATORS, operators: [op] } });
    await setLang('ca');
    await waitFor('[aria-labelledby="op-fgc"] .op-table tbody tr');
    const rows = $$('[aria-labelledby="op-fgc"] .op-table tbody tr').map((r) => [...r.children].map((c) => c.textContent!.trim()));
    expect(rows.map((r) => r[0])).toEqual(['S1', 'S9']);
    expect(rows[1]![2]).toBe('poques dades (2)');
    await setLang('es');
    expect(fmtRate(100, 9)).toBe('pocos datos (9)');
    expect(fmtRate(50, 10)).toBe('50 %');
  });
});
