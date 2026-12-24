import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createNetworkMap, type ArriboNetworkMap } from '../src/map/networkMap';
import { POSITIONS_TTL_MS } from '../src/map/networkFeeds';
import { panPopupIntoView } from '../src/map/networkView';
import { regionalPopupHtml, trainPopupHtml } from '../src/map/popupNetwork';
import { vehiclePopupHtml } from '../src/map/popup';
import type { NetworkMapHandlers } from '../src/map/types';
import { createZoneMap } from '../src/map/zoneMap';
import { clearSharedCache } from '../src/shared/api/client';
import { initI18n, setLang } from '../src/shared/i18n/runtime';
import { commonNs } from '../src/shared/i18n/ns/common';
import { mainNs } from '../src/shared/i18n/ns/main';
import { reply, until } from './helpers';
import { sized, stubCanvas } from './mapStubs';

const HOSTILE = '<img src=x onerror=alert(1)>';
const LINES = [
  { id: '1', code: 'L1', name: 'Línia 1', color: '#ff00ff', agencyId: 'mataro' },
  { id: '3', code: 'L3', name: 'Línia 3', color: '#808080', agencyId: 'mataro' },
  { id: 'fgc:R5', code: 'R5', name: 'Manresa', color: '#00ff00', agencyId: 'fgc', lineRef: 'fgc:R5', openable: true },
];
const OPERATORS = [{ id: 'mataro', name: 'Mataró Bus' }, { id: 'fgc', name: 'FGC' }];
const BUS_ROUTES = { lines: [
  { id: '1', code: 'L1', coords: [[41.53, 2.43], [41.54, 2.45]] },
  { id: '3', code: 'L3', coords: [[41.55, 2.44], [41.56, 2.46]] },
  { id: '99', code: 'L99', coords: [[41.5, 2.4], [41.6, 2.5]] },
] };
const VEHICLES = { lines: [
  { id: '1', code: 'L1', activeBuses: [{ id: 'b1', lat: 41.53, lon: 2.43, lineCode: 'L1' }] },
  { id: '3', code: 'L3', activeBuses: [{ id: 'b3', lat: 41.55, lon: 2.44, lineCode: 'L3', isEstimated: true }] },
] };
const RAIL = { lines: [{ agencyId: 'fgc', code: 'R5', color: '#00ff00', path: [[41.4, 2.0], [41.7, 1.9]] }] };
const TRAINS = { enabled: true, bbox: [1], operators: [{ id: 'fgc', name: 'FGC' }], trains: [
  { id: 't1', agencyId: 'fgc', lineCode: 'R5', lat: 41.55, lon: 1.95 },
  { id: 't0', agencyId: 'fgc', lineCode: 'R5', lat: 0, lon: 0 },
  { id: 't2', agencyId: 'fgc', lineCode: 'R5', lat: 41.45, lon: 1.98, stale: true },
] };
const REGIONAL = { enabled: true, vehicles: [{ id: 'm1', agencyId: 'moventis', lineCode: 'e11', lat: 41.54, lon: 2.3, isRealTime: true }] };

let urls: string[] = [];
let map: ArriboNetworkMap | undefined;

function answers(url: string): Response {
  if (url.startsWith('/api/network/rail-routes')) return reply(RAIL);
  if (url.startsWith('/api/network/bus-routes')) return reply(BUS_ROUTES);
  if (url.startsWith('/api/network/vehicles')) return reply(VEHICLES);
  if (url.startsWith('/api/trains')) return reply(TRAINS);
  if (url.startsWith('/api/moventis')) return reply(REGIONAL);
  return reply({}, 404);
}

async function start(handlers: Partial<NetworkMapHandlers> = {}) {
  const all: NetworkMapHandlers = {
    onCounts: vi.fn(), onLegend: vi.fn(), onZoomedIn: vi.fn(), openLine: vi.fn(), openRailLine: vi.fn(), onVehicle: vi.fn(), ...handlers,
  };
  map = createNetworkMap(sized(), { theme: 'dark', handlers: all });
  map.setCatalog(LINES, OPERATORS);
  map.resume();
  await until(() => map!.fleet.regional.size > 0 && map!.otherRoutes.length > 0);
  return all;
}

beforeEach(async () => {
  stubCanvas();
  clearSharedCache();
  document.body.innerHTML = '';
  document.body.className = '';
  urls = [];
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    urls.push(url);
    return answers(url);
  }));
  await initI18n([commonNs, mainNs]);
  await setLang('ca');
});
afterEach(() => {
  map?.destroy();
  map = undefined;
  vi.useRealTimers();
});

describe('network map: feeds', () => {
  it('asks for the town first, then once for the area it framed', async () => {
    await start();
    const paths = urls.map((u) => u.split('?')[0]);
    expect(paths.filter((p) => p === '/api/network/bus-routes')).toHaveLength(1);
    expect(paths.filter((p) => p === '/api/network/vehicles')).toHaveLength(1);
    expect(paths.filter((p) => p === '/api/trains')).toHaveLength(1);
    expect(paths.filter((p) => p === '/api/moventis')).toHaveLength(1);
    expect(paths.indexOf('/api/trains')).toBeGreaterThan(paths.indexOf('/api/network/bus-routes'));
    expect(urls.find((u) => u.startsWith('/api/trains'))).toMatch(/\?bbox=-?\d+\.\d{4},-?\d+\.\d{4},-?\d+\.\d{4},-?\d+\.\d{4}$/);
    await new Promise((r) => setTimeout(r, 500));
    expect(urls.filter((u) => u.startsWith('/api/trains'))).toHaveLength(1);
  });

  it('asks once for a moved area, and nothing while paused', async () => {
    await start();
    urls = [];
    map!.leaflet.setView([41.6, 2.1], 12, { animate: false });
    map!.leaflet.setView([41.6, 2.2], 12, { animate: false });
    await new Promise((r) => setTimeout(r, 500));
    expect(urls.filter((u) => u.startsWith('/api/trains'))).toHaveLength(1);
    map!.pause();
    urls = [];
    map!.leaflet.setView([41.7, 2.2], 12, { animate: false });
    await new Promise((r) => setTimeout(r, 500));
    expect(urls).toEqual([]);
  });

  it('shows no vehicle of before a long pause while the new ones come, and all of them after a short one', async () => {
    vi.useFakeTimers({ toFake: ['Date'] });
    await start();
    vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})));
    const seen = () => [map!.fleet.town.size, map!.fleet.trains.size, map!.fleet.regional.size];
    map!.pause();
    vi.setSystemTime(Date.now() + POSITIONS_TTL_MS - 1000);
    map!.resume();
    expect(seen()).toEqual([2, 3, 1]);
    map!.pause();
    vi.setSystemTime(Date.now() + POSITIONS_TTL_MS + 1000);
    map!.resume();
    expect(seen()).toEqual([0, 0, 0]);
  });

  it('keeps the trains for two minutes without an answer, and no more', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] });
    await start();
    vi.stubGlobal('fetch', vi.fn(async () => { throw new TypeError('Failed to fetch'); }));
    for (let i = 0; i < 3; i++) {
      vi.advanceTimersByTime(30000);
      await new Promise((r) => setTimeout(r, 5));
    }
    expect([map!.fleet.trains.size, map!.fleet.regional.size]).toEqual([3, 1]);
    for (let i = 0; i < 3; i++) {
      vi.advanceTimersByTime(30000);
      await new Promise((r) => setTimeout(r, 5));
    }
    expect([map!.fleet.trains.size, map!.fleet.regional.size, map!.fleet.town.size]).toEqual([0, 0, 0]);
  });

  it('refreshes every 30 s without asking the geometry again', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    await start();
    urls = [];
    vi.advanceTimersByTime(30000);
    await until(() => urls.some((u) => u.startsWith('/api/moventis')));
    expect(urls.some((u) => u.startsWith('/api/network/vehicles'))).toBe(true);
    expect(urls.some((u) => u.startsWith('/api/network/bus-routes'))).toBe(false);
    expect(urls.some((u) => u.startsWith('/api/network/rail-routes'))).toBe(false);
  });
});

describe('network map: what is drawn', () => {
  it('keeps the catalogue lines, counts them and skips a vehicle at 0,0 only when it has no position', async () => {
    const handlers = await start();
    expect([...map!.townRoutes.keys()].sort()).toEqual(['L1', 'L3']);
    expect(map!.fleet.town.size).toBe(2);
    // Null Island is a position, not a missing one.
    expect(map!.fleet.trains.has('t0')).toBe(true);
    expect(handlers.onCounts).toHaveBeenLastCalledWith({ live: 2, estimated: 1, trains: 3, staleTrains: 1, trainsInView: true, scope: '' });
  });

  it('draws the town buses on their own canvas, and filtered ones not at all', async () => {
    const handlers = await start();
    expect(map!.townVehicles.dots).toHaveLength(2);
    expect(map!.vehicles.dots.length).toBeGreaterThan(0);
    map!.setLineFilter('L3');
    expect(map!.townVehicles.dots.map((d) => (d as { line?: string }).line)).toEqual(['L3']);
    expect(map!.vehicles.dots).toHaveLength(0);
    expect(handlers.onCounts).toHaveBeenLastCalledWith(expect.objectContaining({ scope: 'L3', trains: 0, live: 0, estimated: 1 }));
    map!.setLineFilter('all');
    expect(map!.townVehicles.dots).toHaveLength(2);
  });

  it('applies the visitor filter: modes, operators and single lines', async () => {
    await start();
    map!.setUserFilter({ modes: ['rail'], operators: [], lines: [] });
    expect([...map!.fleet.trains.values()].every((d) => !d.visible)).toBe(true);
    expect(map!.otherRoutes[0]!.stroke.visible).toBe(false);
    map!.setUserFilter({ modes: [], operators: ['mataro'], lines: [] });
    expect(map!.townVehicles.dots).toHaveLength(0);
    map!.setUserFilter({ modes: [], operators: [], lines: ['fgc:R5'] });
    expect(map!.townVehicles.dots).toHaveLength(0);
    expect(map!.fleet.trains.get('t1')!.visible).toBe(true);
    expect(map!.fleet.regional.get('m1')!.visible).toBe(false);
  });

  it('shows every bus route at any zoom: thin from afar, under the trains', async () => {
    await start();
    map!.leaflet.setView([41.55, 2.44], 8, { animate: false });
    expect(map!.routes.strokes.every((s) => s.visible)).toBe(true);
    expect(map!.routes.strokes.map((s) => s.bus)).toEqual([true, true, false]);
    expect(map!.routes.thinBuses).toBe(true);
    map!.setLineFilter('op:mataro');
    expect(map!.routes.thinBuses).toBe(false);
    map!.setLineFilter('mode:bus');
    expect(map!.routes.thinBuses).toBe(true);
    map!.setUserFilter({ modes: [], operators: [], lines: ['mataro:L1'] });
    expect(map!.routes.thinBuses).toBe(false);
    map!.setUserFilter({ modes: [], operators: [], lines: [] });
    map!.leaflet.setView([41.55, 2.44], 11, { animate: false });
    expect(map!.routes.thinBuses).toBe(false);
  });

  it('writes the legend once after the changes settle, grouped when the lines are many', async () => {
    const handlers = await start();
    map!.leaflet.setView([41.55, 2.2], 9, { animate: false });
    const legend = vi.mocked(handlers.onLegend);
    await new Promise((r) => setTimeout(r, 200));
    legend.mockClear();
    map!.setUserFilter({ modes: ['rail'], operators: [], lines: [] });
    map!.setUserFilter({ modes: [], operators: [], lines: [] });
    map!.setLineFilter('L1');
    await new Promise((r) => setTimeout(r, 200));
    expect(legend).toHaveBeenCalledTimes(1);
    expect(legend.mock.calls[0]![0].map((i) => i.text)).toEqual(['L1']);
  });

  it('frames the lines a chip leaves', async () => {
    await start();
    map!.setLineFilter('L3');
    map!.fit(false);
    expect(map!.leaflet.getCenter().lat).toBeCloseTo(41.555, 2);
    expect(map!.leaflet.getCenter().lng).toBeCloseTo(2.45, 2);
  });

  it('only swaps the tiles and the colours when the theme changes', async () => {
    await start();
    const before = [...map!.fleet.all()];
    const request = urls.length;
    map!.setTheme('light');
    expect([...map!.fleet.all()]).toEqual(before);
    expect(urls).toHaveLength(request);
    expect(map!.leaflet.getContainer().querySelector<HTMLImageElement>('.leaflet-tile')?.src ?? '').toContain('voyager');
  });

  it('asks for no animation frame while nothing moves', async () => {
    await start();
    await new Promise((r) => setTimeout(r, 100));
    const frames = vi.spyOn(window, 'requestAnimationFrame');
    map!.applySnapshot([{ id: 'b1', lat: 41.53, lon: 2.43, lineCode: 'L1' }]);
    await new Promise((r) => setTimeout(r, 100));
    const still = frames.mock.calls.length;
    await new Promise((r) => setTimeout(r, 100));
    expect(frames.mock.calls.length).toBe(still);
  });

  it('glides a moved town bus to its new place', async () => {
    await start();
    map!.leaflet.setView([41.54, 2.44], 13, { animate: false });
    const dot = [...map!.fleet.town.values()].find((d) => d.line === 'L1')!;
    map!.applySnapshot([{ id: 'b1', lat: 41.531, lon: 2.432, lineCode: 'L1' }]);
    expect(dot.lat).toBeCloseTo(41.53, 5);
    await until(() => !map!.fleet.isMoving, 2000);
    expect(dot.lat).toBeCloseTo(dot.targetLat, 6);
    expect(dot.lat).not.toBeCloseTo(41.53, 4);
  });
});

describe('network map: popups and clicks', () => {
  const click = (lat: number, lon: number) => map!.leaflet.fire('click', { latlng: { lat, lng: lon } });
  const popup = () => map!.leaflet.getContainer().querySelector<HTMLElement>('.leaflet-popup');

  it('gives the page the card of the vehicle under the click, and its news until the page closes it', async () => {
    const handlers = await start();
    const onVehicle = vi.mocked(handlers.onVehicle);
    const card = () => onVehicle.mock.lastCall![0].html({ ghostNoticeOpen: false, sourceNoticeOpen: false });
    map!.leaflet.setView([41.53, 2.43], 15, { animate: false });
    click(41.53, 2.43);
    expect(popup()).toBeNull();
    expect(card()).toContain('data-open-line="L1"');
    map!.applySnapshot([{ id: 'b1', lat: 41.53, lon: 2.43, lineCode: 'L1', destination: 'Cirera' }]);
    expect(card()).toContain('Cirera');
    map!.releaseVehicle();
    const calls = onVehicle.mock.calls.length;
    map!.applySnapshot([{ id: 'b1', lat: 41.53, lon: 2.43, lineCode: 'L1', destination: 'Rocafonda' }]);
    expect(onVehicle.mock.calls.length).toBe(calls);
    map!.leaflet.setView([41.55, 1.95], 15, { animate: false });
    click(41.55, 1.95);
    expect(card()).toContain('data-open-rail-line="fgc:R5"');
  });

  it('lists the lines under a click on a route', async () => {
    const handlers = await start();
    map!.leaflet.setView([41.55, 1.95], 12, { animate: false });
    click(41.475, 1.975);
    expect(popup()?.classList.contains('netmap-route-leaflet-popup')).toBe(true);
    expect(popup()!.textContent).toContain('R5');
    popup()!.querySelector<HTMLElement>('[data-open-rail-line]')!.click();
    expect(handlers.openRailLine).toHaveBeenCalledWith('fgc:R5');
  });

  it('escapes what the server says', () => {
    for (const html of [
      vehiclePopupHtml({ id: HOSTILE, lat: 0, lon: 0, lineCode: HOSTILE, destination: HOSTILE }, { lineCode: HOSTILE }),
      trainPopupHtml({ id: 't', lineCode: HOSTILE, stopName: HOSTILE, label: HOSTILE }, { name: HOSTILE, attribution: HOSTILE }, HOSTILE),
      regionalPopupHtml({ id: 'm', lineCode: HOSTILE, destination: HOSTILE, stopName: HOSTILE, color: HOSTILE }, { attribution: HOSTILE }),
    ]) {
      expect(html).not.toContain(HOSTILE);
    }
  });

  it('tells how far the next stop is when nobody predicts a time, and never "--"', () => {
    const bus = { id: 'a', agencyId: 'amb', lineCode: 'L96', isRealTime: true, stopName: 'Els Canyars', destination: 'Castelldefels' };
    const text = (extra: object) => regionalPopupHtml({ ...bus, ...extra }).replace(/<[^>]+>/g, '|');
    expect(text({ nextStopMeters: 338 })).toMatch(/Propera parada[|]+350 m/);
    expect(text({ nextStopMeters: 338 })).toContain('es calcula amb la posició i el recorregut');
    expect(text({ nextStopMeters: 1240 })).toContain('1,2 km');
    expect(text({ nextStopMeters: 12 })).toContain('A la parada');
    expect(text({ nextStopMeters: 338, nextStopEtaSec: 130 })).toMatch(/Propera parada[|]+2 min/);
    for (const unknown of [text({}), text({ nextStopMeters: null, nextStopEtaSec: null, destination: null })]) {
      expect(unknown).not.toContain('Propera parada');
      expect(unknown).not.toMatch(/Destinació[|]+--/);
    }
  });

  it('keeps a measured, an estimated and a timetable bus apart', () => {
    const measured = vehiclePopupHtml({ id: '1', lat: 41, lon: 2 }, {});
    const estimated = vehiclePopupHtml({ id: '1', lat: 41, lon: 2 }, { isEst: true });
    const ghost = vehiclePopupHtml({ id: '1', lat: 41, lon: 2 }, { isGhost: true });
    expect(ghost).toContain('map-popup-ghost-notice');
    expect(measured).not.toContain('map-popup-ghost-notice');
    expect(estimated).not.toBe(measured);
  });
});

describe('network map: zoom and layers', () => {
  it('zooms a step around the pointer within its limits, and goes back to where it was', async () => {
    const handlers = await start();
    const leaflet = map!.leaflet;
    leaflet.setView([41.55, 2.44], 12, { animate: false });
    const at = new MouseEvent('wheel', { clientX: 100, clientY: 100 });
    map!.zoomAt(at, 1);
    await until(() => vi.mocked(handlers.onZoomedIn).mock.lastCall?.[0] === true, 2000);
    expect(leaflet.getZoom()).toBe(13);
    expect(handlers.onZoomedIn).toHaveBeenLastCalledWith(true);
    map!.resetView();
    await until(() => Math.abs(leaflet.getCenter().lat - 41.55) < 0.001 && leaflet.getZoom() === 12, 2000);
    await new Promise((r) => setTimeout(r, 300));
    expect(leaflet.getCenter().lat).toBeCloseTo(41.55, 3);
    expect(handlers.onZoomedIn).toHaveBeenLastCalledWith(false);
    const zoom = vi.spyOn(leaflet, 'setZoomAround');
    leaflet.setView([41.55, 2.44], leaflet.getMaxZoom(), { animate: false });
    map!.zoomAt(at, 1);
    leaflet.setView([41.55, 2.44], leaflet.getMinZoom(), { animate: false });
    map!.zoomAt(at, -1);
    expect(zoom).not.toHaveBeenCalled();
  });

  it('keeps the vehicles in their own pane above the routes, out of the way of the pointer', async () => {
    await start();
    const pane = map!.leaflet.getPane('busPane')!;
    expect(pane.style.zIndex).toBe('410');
    expect(pane.style.pointerEvents).toBe('none');
    expect(pane.querySelectorAll('canvas')).toHaveLength(2);
  });
});

describe('network map: lifecycle', () => {
  it('cleans up', async () => {
    await start();
    const element = map!.leaflet.getContainer();
    map!.destroy();
    urls = [];
    await new Promise((r) => setTimeout(r, 500));
    expect(urls).toEqual([]);
    expect(element.querySelector('canvas')).toBeNull();
  });
});

describe('zone picker map', () => {
  it('places the pin, the circle and the stops, and reports a picked point', async () => {
    const element = sized(400, 300);
    const zone = await createZoneMap(element, { lat: 41.54, lon: 2.44, radius: 800 });
    const picked = vi.fn();
    zone.onPick(picked);
    expect(element.querySelector('.leaflet-marker-icon')).not.toBeNull();
    zone.showStops([{ id: 's', name: HOSTILE, lat: 41.54, lon: 2.44, distanceMeters: 10 }, { id: 'n', name: 'none', distanceMeters: 1 }]);
    zone.setRadius(3000);
    zone.fitCircle(28);
    zone.setCenter(0, 0, 13);
    expect(zone.zoom()).toBe(13);
    zone.destroy();
    expect(element.querySelector('.leaflet-pane')).toBeNull();
  });
});

describe('popup under the landing cards', () => {
  const rect = (left: number, top: number, width: number, height: number) =>
    ({ left, top, width, height, right: left + width, bottom: top + height }) as DOMRect;

  async function pan(popupBox: DOMRect, heroBox = rect(0, 0, 800, 200)) {
    const hero = document.createElement('div');
    hero.id = 'view-landing';
    hero.innerHTML = '<div class="landing-hero-card"></div>';
    document.body.appendChild(hero);
    hero.firstElementChild!.getBoundingClientRect = () => heroBox;
    const moved = vi.fn();
    const element = document.createElement('div');
    element.getBoundingClientRect = () => popupBox;
    const view = { getBoundingClientRect: () => rect(0, 0, 800, 600) };
    panPopupIntoView(
      { getContainer: () => view, panBy: moved } as never,
      { getElement: () => element, isOpen: () => true } as never,
    );
    await new Promise((r) => setTimeout(r, 50));
    return moved;
  }

  it('pans it below the hero card', async () => {
    document.body.className = 'is-landing-view';
    const moved = await pan(rect(100, 100, 300, 200));
    expect(moved).toHaveBeenCalledWith([0, -114], expect.objectContaining({ duration: 0.25 }));
  });

  it('leaves it alone in full screen, on the line view and when it is clear', async () => {
    document.body.className = 'is-landing-view is-map-explore';
    expect(await pan(rect(100, 100, 300, 200))).not.toHaveBeenCalled();
    document.body.className = '';
    expect(await pan(rect(100, 100, 300, 200))).not.toHaveBeenCalled();
    document.body.className = 'is-landing-view';
    expect(await pan(rect(100, 300, 300, 200))).not.toHaveBeenCalled();
  });
});
