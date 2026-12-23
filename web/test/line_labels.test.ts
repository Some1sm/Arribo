/** Lines whose code in the data is not the one people know, or that have none. */
import { flush } from 'solid-js';
import { describe, expect, it } from 'vitest';
import { codeOf, createLineColors } from '../src/pages/dades/common/colors';
import { choices } from '../src/pages/dades/compare/model';
import { lineMatcher } from '../src/pages/home/landing/lineSearch';
import type { CatalogLine } from '../src/shared/api/lines';
import { lineTitle } from '../src/pages/home/Page';
import { codeAndName, lineLabel } from '../src/shared/lineCode';

const line = (id: string, code: string, name: string): CatalogLine => ({ id, code, name, agencyId: 'gencat_bus', lineRef: `gencat_bus:${id}`, agency: 'TEISA', color: '#C8102E' }) as CatalogLine;
const nameless = line('L0062', 'Bus', 'Banyoles - Olot');
const night = line('L0109', 'N80', 'Barcelona - Mataró');

describe('a line without a public code', () => {
  it('is listed by its name', () => {
    expect(codeAndName(nameless)).toBe('Banyoles - Olot');
    expect(codeAndName(night)).toBe('N80: Barcelona - Mataró');
    expect(choices([nameless, night], new Set(['gencat_bus'])).flatMap((g) => g.lines).map((l) => [l.ref, l.label])).toEqual([
      ['gencat_bus:L0062', 'Banyoles - Olot'], ['gencat_bus:L0109', 'N80 · Barcelona - Mataró'],
    ]);
  });

  it('is called by its name in titles and sentences', () => {
    expect(lineTitle(nameless, 'x')).toBe('Banyoles - Olot');
    expect(lineTitle(night, 'x')).toBe('N80 — Barcelona - Mataró');
    expect([nameless, night, { code: 'Bus' }].map(lineLabel)).toEqual(['Banyoles - Olot', 'N80', 'Bus']);
  });

  it('is found by its number and its name, not by the word shown for it', () => {
    const found = (q: string) => lineMatcher(q).matches(nameless);
    expect([found('L0062'), found('olot'), found('bus')]).toEqual([true, true, false]);
  });
});

it('a figure of the history has the code and colour people know', () => {
  const colors = createLineColors(() => []);
  colors.load([line('L9', 'L0109', 'Another'), night]);
  flush();
  expect(codeOf('L0109', 'gencat_bus'), 'its own number goes before another line\'s code').toBe('N80');
  expect(colors.colorOf('n80', 'gencat_bus')).toBe('#C8102E');
  expect(codeOf('L3')).toBe('L3');
});
