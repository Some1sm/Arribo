/**
 * The rest of the old stop_features_state suite: storage limits, the line a star is filed
 * under, and the zone picker's other controls.
 */
import { createSignal, flush } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { favorites, isFavoriteLine, toggleFavoriteLine } from '../src/pages/home/state/favorites';
import { t } from '../src/shared/i18n/runtime';
import { createFavorites, FAV_LINES_KEY, FAV_STOPS_KEY } from '../src/shared/stops/favorites';
import { createNearby, formatZoneRadius, type Nearby, type NearbyState } from '../src/shared/stops/nearby';
import { NearbySection } from '../src/shared/stops/NearbySection';
import { ZonePickerDialog } from '../src/shared/stops/ZonePickerDialog';
import type { ZoneMap } from '../src/shared/stops/zoneMap';
import { reply } from './helpers';
import { $, click, fakeTimers, mount, pass, prepare, type, unmountAll, useCatalog } from './home_landing_helpers';

beforeEach(async () => {
  await prepare();
  useCatalog([{ id: 'fgc:L6', lineRef: 'fgc:L6', code: 'L6', name: 'Línia 6', agency: 'FGC', agencyId: 'fgc' }]);
  vi.spyOn(Element.prototype, 'getClientRects').mockReturnValue([{}] as unknown as DOMRectList);
  fakeTimers();
});
afterEach(() => {
  for (const l of [...favorites.lines()]) toggleFavoriteLine(l.id);
  flush();
  unmountAll();
  vi.useRealTimers();
});

describe('stored favourites', () => {
  const many = (n: number) => [{ name: 'no id' }, null, ...Array.from({ length: n }, (_, i) => ({ id: String(i + 1) }))];

  it('keeps at most 100 stops and 50 lines, and only entries with an id', () => {
    localStorage.setItem(FAV_STOPS_KEY, JSON.stringify(many(110)));
    localStorage.setItem(FAV_LINES_KEY, JSON.stringify(many(60)));
    const stored = createFavorites();
    expect([stored.stops().length, stored.stops()[0]!.id, stored.stops().at(-1)!.id]).toEqual([100, '1', '100']);
    expect([stored.lines().length, stored.lines().at(-1)!.id]).toEqual([50, '50']);
  });

  it('names a stop without one, and keeps working when storage refuses', () => {
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('full'); });
    const stored = createFavorites();
    expect(stored.toggleStop('202')).toBe(true);
    flush();
    expect(stored.stops()[0]!.name).toBe(t('stopFeat.stopFallback', { id: '202' }));
    expect(stored.isFavoriteStop(' 202 ')).toBe(true);
  });

  it('files a line under the catalogue reference whatever the letter case, with its operator', () => {
    expect(toggleFavoriteLine('FGC:l6')).toBe(true);
    flush();
    expect(favorites.lines()[0]).toMatchObject({ id: 'fgc:L6', code: 'L6', agency: 'FGC', agencyId: 'fgc' });
    expect([isFavoriteLine('fgc:L6'), isFavoriteLine('fgc:l6')]).toEqual([true, true]);
    expect(toggleFavoriteLine('fgc:l6')).toBe(false);
  });
});

describe('zones', () => {
  it('writes radii and never asks for less than 100 m', async () => {
    expect([450, 0, NaN, 3000].map(formatZoneRadius)).toEqual(['450 m', '800 m', '800 m', '3 km']);
    const fetch = vi.fn(async (_url: string) => reply({ stops: [] }));
    vi.stubGlobal('fetch', fetch);
    await createNearby().load(41.5, 2.4, 'x', 5);
    const asked = new URL(fetch.mock.calls[0]![0], 'http://x').searchParams;
    expect([asked.get('radius'), asked.get('limit')]).toEqual(['100', '24']);
  });

  it('picks by city, slider and Enter, clears the search and says when a circle is empty or fails', async () => {
    let broken = false;
    const fetch = vi.fn(async (url: string) => {
      if (url.includes('geocode')) return reply({ results: [{ name: 'Estació', lat: 41.6, lon: 2.5 }] });
      return broken ? reply({}, 500) : reply({ stops: [] });
    });
    vi.stubGlobal('fetch', fetch);
    vi.stubGlobal('requestAnimationFrame', (frame: (at: number) => void) => setTimeout(() => frame(0), 16));
    const map = {
      setCenter: vi.fn(), zoom: () => 13, setRadius: vi.fn(), fitCircle: vi.fn(), showStops: vi.fn(),
      invalidateSize: vi.fn(), onPick: vi.fn(), destroy: vi.fn(),
    } satisfies ZoneMap;
    const applied = vi.fn();
    const [shown, setShown] = createSignal(false);
    mount(() => <ZonePickerDialog open={shown()} zone={null} createMap={() => Promise.resolve(map)} onApply={applied} onClose={() => setShown(false)} />);
    setShown(true);
    flush();
    await pass(50);
    await pass(300);
    const pill = () => $('#zone-preview-pill').textContent;

    click($('.zone-city-chip[data-name="Girona"]'));
    await pass(200);
    expect($('.zone-city-chip.active').textContent).toBe('Girona');
    expect(pill()).toBe(t('zones.previewEmpty', { r: '800 m' }));

    const slider = $<HTMLInputElement>('#zone-radius-slider');
    broken = true;
    type(slider, '1200');
    await pass(200);
    expect($('#zone-radius-value').textContent).toBe('1.2 km');
    expect(map.setRadius).toHaveBeenLastCalledWith(1200);
    expect(pill()).toBe(t('zones.previewError'));

    const address = $<HTMLInputElement>('#zone-address-input');
    const clear = $<HTMLButtonElement>('#btn-zone-address-clear');
    const geocoded = () => fetch.mock.calls.filter((c) => c[0].includes('geocode')).length;
    type(address, 'e');
    await pass(400);
    expect(geocoded()).toBe(0);
    expect(clear.classList.contains('u-hidden')).toBe(false);
    type(address, 'esta');
    address.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
    await pass(10);
    expect(geocoded()).toBe(1);
    expect(address.value).toBe('Estació');
    await pass(400);
    expect(geocoded()).toBe(1);

    click(clear);
    expect([address.value, document.activeElement]).toEqual(['', address]);
    expect(clear.classList.contains('u-hidden')).toBe(true);
    click($('#btn-zone-picker-apply'));
    expect(applied).toHaveBeenCalledWith(41.6, 2.5, 'Estació', 1200, null);
  });
});

describe('the nearby section', () => {
  it('sums up the lines of the area and lists departures, "now" first', () => {
    const stop = (id: string, extra: object) => ({ id, name: id, distanceMeters: 250, walkingMinutes: 3, lines: [{ id: '1' }, { id: '2' }], ...extra });
    const state = {
      status: 'stops', lat: 1, lon: 1, radius: 500, label: '',
      stops: [stop('a', { departures: [{ lineId: 'L1', destination: 'Cap a Centre', minutesAway: 0 }, { minutesAway: 7 }, { departureTime: '14:30' }] }), stop('b', {})],
    } as unknown as NearbyState;
    mount(() => <NearbySection nearby={{ state: () => state, close() {} } as unknown as Nearby} onChangeZone={() => {}} onStop={() => {}} onLine={() => {}} />);
    expect($('.nearby-lines-summary-label').textContent).toBe(t('zones.linesInArea', { n: 2 }));
    const [first, second] = [...document.querySelectorAll('.landing-nearby-card .landing-fav-arrivals')];
    expect([...first!.querySelectorAll('.landing-fav-arrival-pill > strong')].map((e) => e.textContent)).toEqual([t('common.now'), '7 min', '14:30']);
    expect(first!.textContent).toContain('L1');
    expect(first!.textContent).not.toContain('Cap a Centre');
    expect(second!.textContent).toBe(t('stopFeat.clickFull'));
  });
});
