/** Every list of /dades names a line by the code people know, never by the one the history keeps. */
import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { afterEach, expect, it, vi } from 'vitest';
import { $$, click, closeDades, JOURNALISM, LINES, openDades, settle, waitFor } from './fixtures';

const map = vi.hoisted(() => ({ setTheme: vi.fn(), show: vi.fn(), select: vi.fn(), focus: vi.fn(), drawPaths: vi.fn(), highlight: vi.fn(), destroy: vi.fn() }));
vi.mock('../../src/map/gapsMap', () => ({ createGapsMap: () => map }));

afterEach(closeDades);

const SHOWN: Record<string, string> = { L1: 'Primera', L2: 'Segona', S1: 'Vallès' };
const KNOWN = { ...LINES, lines: LINES.lines.map((l) => ({ ...l, code: SHOWN[l.id]! })) };
const CELL = { lat: 41.5, lon: 2.4, count: 3, vehicles: 2, recurrent: true, lines: ['L1'], stopName: 'Plaça Alfa', medianGapSec: 90, maxGapSec: 120 };
const GAPS = { success: true, agency: 'mataro', signalMode: 'gps', totals: { mapped: 3, vehicles: 2 }, lines: ['L1'], cells: [CELL], gaps: [], buses: [{ vehicleId: '2601', lines: ['L2'], gaps: 3, verdict: 'normal' }] };
const PEAK = { ...JOURNALISM.report.peakHours[0]!, worstStopsDuringHour: [{ stopName: 'Carrer Beta', lineCode: 'L2', avgDelay: 6 }] };
const ROUTES = {
  '/api/lines': KNOWN,
  '/api/analytics/gps-gaps': GAPS,
  '/api/analytics/journalism': { ...JOURNALISM, report: { ...JOURNALISM.report, peakHours: [PEAK] } },
};

/** Texts of the page, one per element; two filters list Mataró's own lines by hand. */
const texts = () => $$('body *').filter((e) => !e.children.length && !e.closest('select, script, style, [data-incident-line]')).map((e) => e.textContent!.trim());

it.each([
  ['the overview', '?xarxa=mataro', '.bottleneck-line'],
  ['the rankings', '?xarxa=mataro&view=rankings', '.observatori-line-cell'],
  ['the monthly report', '?xarxa=mataro&tab=monthly', '#journalism-monthly-container table'],
  ['the incidents', '?xarxa=mataro&tab=incidents', '.inc-line-badge'],
  ['the GPS losses', '?view=signal', '[data-gps-cell] .line-chip'],
])('%s', async (_name, search, ready) => {
  await openDades(search, ROUTES);
  await waitFor(ready);
  await settle();
  expect(texts().filter((text) => Object.values(SHOWN).includes(text)).length).toBeGreaterThan(0);
  expect(texts().filter((text) => text in SHOWN)).toEqual([]);
});

it('the table of an operator and the detail of a line', async () => {
  await openDades('?xarxa=fgc', ROUTES);
  await click(await waitFor('[data-op-line="S1"]'));
  await waitFor('.op-line-detail-head');
  expect($$('[data-op-line="S1"], .op-line-detail-head .line-badge').map((e) => e.textContent!.trim())).toEqual(['Vallès', 'Vallès']);
});

it('no component writes a code of the history straight into the page', () => {
  const root = join(__dirname, '../../src/pages/dades');
  const files = readdirSync(root, { recursive: true, encoding: 'utf8' }).filter((f) => f.endsWith('.tsx'));
  expect(files.length).toBeGreaterThan(50);
  // As a text, `>{l().lineCode}<`, or inside one, t('…', { line: x.lineCode }): both belong inside codeOf().
  const text = />\s*\{[\w().?!]*\b(?:lineCode|line)(?:\(\))?\}\s*</g;
  const inside = /\bt\([^)]*\b(?:line|code): (?!codeOf)[\w().?!]*\.(?:lineCode|line)\b/g;
  const found = files.flatMap((f) => {
    const source = readFileSync(join(root, f), 'utf8');
    return [...source.matchAll(text), ...source.matchAll(inside)].map((m) => `${f}: ${m[0].trim()}`);
  });
  expect(found).toEqual([]);
});
