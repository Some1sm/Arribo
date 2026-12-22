import { readFileSync } from 'node:fs';
import { flush } from 'solid-js';
import { beforeEach, describe, expect, it } from 'vitest';
import { RENAMED_LINES, renamedHash, renamedLine } from '../src/shared/lineCodes';
import { createFavorites, FAV_LINES_KEY } from '../src/shared/stops/favorites';

describe('lines whose code changed', () => {
  beforeEach(() => window.localStorage.clear());

  it('is the same table as the server holds', () => {
    const go = readFileSync('../app/linecodes.go', 'utf8');
    const table = go.slice(go.indexOf('var renamedLineRefs'), go.indexOf('// currentLineRef'));
    expect(Object.fromEntries([...table.matchAll(/"([^"]+)":\s*"([^"]+)"/g)].map((m) => [m[1], m[2]]))).toEqual(RENAMED_LINES);
  });

  it('renames a reference and a shared link, and leaves the rest', () => {
    expect(renamedLine('atm_urban:tdb-u2')).toBe('atm_urban:TRD-U2');
    expect(renamedLine('atm_urban:TDB-L1')).toBeUndefined();
    expect(renamedHash('#latm_urban:TRD-L1?stop=A1')).toBe('#latm_urban:TDB-L1?stop=A1');
    expect(renamedHash('#atm_urban:TDB-U1')).toBe('#atm_urban:TRD-U1');
    const temporal = renamedHash(`#l${encodeURI('atm_urban:TDB-Línia 3 Temporal')}&dir=0`);
    expect(decodeURIComponent(temporal ?? '')).toBe('#latm_urban:TRD-Línia 3 Temporal&dir=0');
    expect(renamedHash('#lfgc:L6')).toBeNull();
    expect(renamedHash('#l3')).toBeNull();
    expect(renamedHash('')).toBeNull();
  });

  it('reads a saved favourite with the present code', () => {
    window.localStorage.setItem(FAV_LINES_KEY, JSON.stringify([
      { id: 'atm_urban:TDB-U1', code: 'TDB-U1', name: 'Urbanitzacions 1', agencyId: 'atm_urban' },
      { id: '3', code: 'L3' },
    ]));
    const favorites = createFavorites();
    expect(favorites.lines().map((l) => [l.id, l.code])).toEqual([['atm_urban:TRD-U1', 'TRD-U1'], ['3', 'L3']]);
    expect(favorites.isFavoriteLine('atm_urban:TRD-U1')).toBe(true);
    expect(favorites.toggleLine('atm_urban:TRD-U1')).toBe(false);
    flush();
    expect(favorites.lines().map((l) => l.id)).toEqual(['3']);
  });
});
