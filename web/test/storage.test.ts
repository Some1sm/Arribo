import { beforeEach, describe, expect, it, vi } from 'vitest';
import { journeys, RECENT_LIMIT, SAVED_LIMIT } from '../src/shared/journeys/journeys';
import { createFavorites, FAV_LINES_KEY, FAV_STOPS_KEY } from '../src/shared/stops/favorites';
import { cookies, store } from '../src/shared/storage';

beforeEach(() => {
  localStorage.clear();
  for (const key of ['x', 'items', 'saved', 'saved_journeys', 'recent_searches']) store.remove(key);
});

const quota = () => new DOMException('Storage quota exceeded', 'QuotaExceededError');

describe('store', () => {
  it('falls back to memory when localStorage is disabled', () => {
    for (const method of ['getItem', 'setItem', 'removeItem'] as const) {
      vi.spyOn(Storage.prototype, method).mockImplementation(() => { throw new Error('SecurityError'); });
    }
    vi.spyOn(console, 'warn').mockImplementation(() => {});
    expect(store.available()).toBe(false);
    expect(store.write('saved', [{ id: 'a' }])).toEqual([{ id: 'a' }]);
    expect(store.read('saved', [])).toEqual([{ id: 'a' }]);
    store.remove('saved');
    expect(store.read('saved', [{ id: 'fallback' }])).toEqual([{ id: 'fallback' }]);
  });

  it('keeps the newest value in memory on a full quota and goes back to storage after', () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
    expect(store.available()).toBe(true);
    expect(localStorage.getItem('arribo_store_v1:__probe')).toBeNull();
    store.write('items', [{ id: 'old' }]);
    expect(localStorage.getItem('arribo_store_v1:items')).toBe('[{"id":"old"}]');
    const set = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw quota(); });
    store.write('items', [{ id: 'new' }]);
    expect(warn).toHaveBeenCalledTimes(1);
    expect(warn.mock.calls[0]![0]).toMatch(/quota exceeded/i);
    expect(store.read('items', [])).toEqual([{ id: 'new' }]);
    set.mockRestore();
    store.write('items', [{ id: 'persisted' }]);
    expect(localStorage.getItem('arribo_store_v1:items')).toBe('[{"id":"persisted"}]');
  });

  it('survives corrupt data, drops invalid entries and keeps the limit', () => {
    localStorage.setItem('arribo_store_v1:x', '{not json');
    expect(store.read('x', [{ id: 'fb' }])).toEqual([{ id: 'fb' }]);
    localStorage.setItem('arribo_store_v1:x', '{"id":"x"}');
    expect(store.read('x', [{ id: 'fb' }])).toEqual([{ id: 'fb' }]);
    localStorage.setItem('arribo_store_v1:x', JSON.stringify([
      null, 'primitive', { id: '' }, { id: 123 }, { id: 'no', ok: false }, { id: 'boom', boom: true },
      { id: 'k1', ok: true }, { id: 'k2', ok: true }, { id: 'k3', ok: true },
    ]));
    const read = store.read<{ id: string; ok?: boolean; boom?: boolean }>('x', [], (e) => {
      if (e.boom) throw new Error('bad');
      return e.ok === true;
    }, 2);
    expect(read.map((e) => e.id)).toEqual(['k1', 'k2']);
    expect(store.write('x', [{ id: '1' }, { id: '2' }, { id: '3' }], 2)).toEqual([{ id: '1' }, { id: '2' }]);
  });
});

describe('cookies', () => {
  it('writes, reads and removes; Secure only on https', () => {
    const writes: string[] = [];
    const real = Object.getOwnPropertyDescriptor(Document.prototype, 'cookie')!;
    vi.spyOn(document, 'cookie', 'set').mockImplementation((v) => { writes.push(v); real.set!.call(document, v); });
    vi.stubGlobal('location', { protocol: 'https:' });
    cookies.set('lang', 'ca-ES', 3600);
    expect(writes.at(-1)).toMatch(/SameSite=Lax; Secure$/);
    cookies.remove('lang');
    expect(writes.at(-1)).toMatch(/max-age=0; SameSite=Lax; Secure$/);
    vi.stubGlobal('location', { protocol: 'http:' });
    cookies.set('theme', 'dark', 1200);
    expect(cookies.get('theme')).toBe('dark');
    expect(writes.at(-1)).not.toMatch(/Secure/);
    cookies.remove('theme');
    expect(cookies.get('theme')).toBeNull();
  });

  it('round-trips JSON within 3400 encoded bytes', () => {
    cookies.setJSON('prefs', { walk: 80 });
    expect(cookies.getJSON('prefs', {})).toEqual({ walk: 80 });
    cookies.set('bad', '{broken');
    expect(cookies.getJSON('bad', { def: true })).toEqual({ def: true });
    cookies.set('prim', '42');
    expect(cookies.getJSON('prim', { def: true })).toEqual({ def: true });
    const exact = { s: 'a'.repeat(3378) };
    expect(encodeURIComponent(JSON.stringify(exact))).toHaveLength(3400);
    cookies.setJSON('cap', exact);
    expect(cookies.getJSON('cap', {})).toEqual(exact);
    cookies.setJSON('cap', { s: 'a'.repeat(3379) });
    expect(cookies.getJSON('cap', {})).toEqual(exact);
  });
});

describe('journeys', () => {
  const stop = (name: string, stopId: string, lat?: number) => ({ query: name, stopId, ...(lat === undefined ? {} : { lat, lon: 2.4 }) });

  it('ignores invalid endpoints', () => {
    expect(journeys.save(null as never, { query: 'B' })).toBeNull();
    expect(journeys.save({ query: 'A' }, 'no' as never)).toBeNull();
    journeys.addRecent(null as never, { query: 'B' }, 'fastest');
    expect(journeys.listSaved()).toHaveLength(0);
    expect(journeys.listRecent()).toHaveLength(0);
  });

  it('normalizes endpoints, walking settings and preference', () => {
    const saved = journeys.save(
      { query: 'Q'.repeat(150), name: 'N'.repeat(150), stopId: 'S'.repeat(40), lat: '41.5401', lon: '0' },
      { query: 'Dest B', stopId: '', lat: '', lon: 'nan' },
      'L'.repeat(100),
      { preference: 'teleport', walkingSpeed: 10, maxWalkingDistance: 99999, departureDate: '2026-12-16-extra', departureTime: '08:30:99' },
    )!;
    expect([saved.from.query.length, saved.from.name.length, saved.from.stopId!.length, saved.label!.length]).toEqual([120, 120, 24, 80]);
    expect([saved.from.lat, saved.from.lon]).toEqual([41.5401, 0]);
    expect(saved.to).toMatchObject({ stopId: null, lat: null, lon: null, name: 'Dest B' });
    expect(saved).toMatchObject({ preference: 'fastest', walkingSpeed: 80, maxWalkingDistance: 2000, departureDate: '2026-12-16', departureTime: '08:30' });
    expect(journeys.save(stop('a', '1'), stop('b', '2'), null, { preference: 'least_walking', walkingSpeed: 30, maxWalkingDistance: 50 }))
      .toMatchObject({ preference: 'least_walking', walkingSpeed: 30, maxWalkingDistance: 50, departureDate: null, label: 'a → b' });
    expect(journeys.save(stop('c', '3'), stop('d', '4'), 'x', { preference: 'direct_only', walkingSpeed: 120, maxWalkingDistance: 5000 }))
      .toMatchObject({ preference: 'direct_only', walkingSpeed: 120, maxWalkingDistance: 5000 });
    expect(journeys.save(stop('e', '5'), stop('f', '6'), 'x', { walkingSpeed: 121, maxWalkingDistance: 49 }))
      .toMatchObject({ walkingSpeed: 80, maxWalkingDistance: 2000 });
  });

  it('deduplicates routes, renames, removes and identifies', () => {
    const a = stop('Estacio', 'S1', 41.53);
    const b = stop('Hospital', 'S2', 41.55);
    const first = journeys.save(a, b, 'Morning')!;
    journeys.save(a, stop('Parc', 'S3', 41.54), 'Other');
    const replaced = journeys.save(a, b, 'Updated')!;
    expect(journeys.listSaved().map((j) => j.label)).toEqual(['Updated', 'Other']);
    expect(replaced.id).not.toBe(first.id);
    journeys.save(stop('Estacio', 'S99', 41.53), b, 'Different');
    expect(journeys.listSaved()).toHaveLength(3);
    journeys.rename(replaced.id, '   ');
    expect(journeys.listSaved().find((j) => j.id === replaced.id)!.label).toBe('Updated');
    journeys.rename(replaced.id, `  ${'R'.repeat(90)}  `);
    expect(journeys.listSaved().find((j) => j.id === replaced.id)!.label).toBe('R'.repeat(80));
    journeys.remove(12345 as never);
    expect(journeys.listSaved()).toHaveLength(3);
    journeys.remove(replaced.id);
    expect(journeys.listSaved().map((j) => j.id)).not.toContain(replaced.id);
    expect(journeys.identity({ id: 'x', usedAt: 0, from: { query: 'A', stopId: 'S1', lat: null, lon: null, name: 'A' }, to: { query: 'B', stopId: null, lat: 41.5, lon: null, name: 'B' } }))
      .toBe('A>B>S1>41.5');
  });

  it('keeps 20 saved and 10 recent, newest first', () => {
    expect([SAVED_LIMIT, RECENT_LIMIT]).toEqual([20, 10]);
    for (let i = 1; i <= 23; i++) journeys.save(stop(`O${i}`, `O${i}`), stop(`D${i}`, `D${i}`), `Trip ${i}`);
    const saved = journeys.listSaved();
    expect([saved.length, saved[0]!.label, saved[19]!.label]).toEqual([20, 'Trip 23', 'Trip 4']);
    for (let i = 1; i <= 13; i++) journeys.addRecent(stop(`R${i}`, `R${i}`), stop(`S${i}`, `S${i}`), i % 2 ? 'nope' : 'direct_only');
    journeys.addRecent(stop('R4', 'R4'), stop('S4', 'S4'), 'least_walking');
    const recent = journeys.listRecent();
    expect(recent).toHaveLength(10);
    expect([recent[0]!.from.query, recent[0]!.preference, recent[1]!.from.query, recent[1]!.preference]).toEqual(['R4', 'least_walking', 'R13', 'fastest']);
    expect(recent.map((r) => r.from.query)).not.toContain('R1');
    journeys.clearAll();
    expect(journeys.listSaved().concat(journeys.listRecent())).toHaveLength(0);
  });
});

describe('favourites (same keys and records as before)', () => {
  it('reads what the old pages stored and toggles stops and lines', () => {
    localStorage.setItem(FAV_STOPS_KEY, JSON.stringify([{ id: '12', code: '12', name: 'Old' }]));
    const favs = createFavorites();
    expect(favs.isFavoriteStop('12')).toBe(true);
    expect(favs.toggleStop('12')).toBe(false);
    expect(favs.toggleStop(' 34 ', 'New', ['L1'])).toBe(true);
    expect(JSON.parse(localStorage.getItem(FAV_STOPS_KEY)!)).toMatchObject([{ id: '34', code: '34', name: 'New', lines: ['L1'] }]);
    expect(favs.toggleLine('L1', 'mataro:L1', { name: 'Linia 1' })).toBe(true);
    expect(JSON.parse(localStorage.getItem(FAV_LINES_KEY)!)).toMatchObject([{ id: 'mataro:L1', name: 'Linia 1', agencyId: 'mataro' }]);
    expect(favs.toggleLine('mataro:l1')).toBe(false);
    expect(favs.toggleStop('')).toBe(false);
  });

  it('ignores corrupt storage', () => {
    localStorage.setItem(FAV_STOPS_KEY, '{oops');
    localStorage.setItem(FAV_LINES_KEY, '"text"');
    expect(createFavorites().count()).toBe(0);
  });
});
