/** The network map's vehicles, filters, legend, route clicks and feeds, one piece at a time. */
import L from 'leaflet';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { Fleet } from '../src/map/networkFleet';
import { NetworkFeeds, type FeedSink } from '../src/map/networkFeeds';
import { otherLineVisible, parseLineFilter, townLineVisible, userFilter } from '../src/map/networkFilter';
import { unitX, unitY } from '../src/map/networkGeo';
import { routeStroke } from '../src/map/networkRoutes';
import { buildLegend, routeHits, type OtherRoute, type TownRoute } from '../src/map/networkRoutesView';
import { HIT_TOLERANCE, radiusForZoom, VehicleLayer, type Dot } from '../src/map/vehicleCanvas';
import type { Vehicle } from '../src/shared/api/line';
import { clearSharedCache } from '../src/shared/api/client';
import { reply, until } from './helpers';

const TOKENS = { neutral: '#111111', ring: '#222222', live: '#333333', estimated: '#444444' };
const inView = () => true;
const train = (id: string, more: Record<string, unknown> = {}) => ({ id, agencyId: 'fgc', lineCode: 'R5', lat: 41.5, lon: 2, ...more });
const bus = (more: Record<string, unknown> = {}) => ({ vehicleId: 'v1', lineCode: 'L1', lat: 41.53, lon: 2.43, ...more }) as unknown as Vehicle;

function fleet(): Fleet {
  const made = new Fleet(TOKENS);
  made.townLines.set('L1', { color: '#ff0000', name: 'Línia 1', primary: [], secondary: [] });
  made.meta.set('fgc:R5', { code: 'R5', name: 'Manresa', agency: 'FGC', color: '#00ff00', lineRef: 'fgc:R5', openable: true });
  return made;
}

afterEach(() => {
  vi.useRealTimers();
});

describe('how a vehicle looks', () => {
  it('takes new theme colours on every dot without new data', () => {
    const f = fleet();
    f.applyTrains({ enabled: true, trains: [train('t1'), train('t2', { isEstimated: true }), train('t3', { stale: true })] });
    f.setTokens({ neutral: '#aaaaaa', ring: '#bbbbbb', live: '#cccccc', estimated: '#dddddd' });
    const style = (id: string) => f.trains.get(id)!.style;
    expect(style('t1')).toMatchObject({ fill: '#00ff00', ring: '#bbbbbb', dot: '#cccccc', square: true, dashed: false });
    expect(style('t2').dot).toBe('#dddddd');
    expect(style('t3')).toMatchObject({ fill: '#bbbbbb', fillOpacity: 0.55, ring: '#aaaaaa', dot: '#aaaaaa', dashed: true });
    expect(f.trains.get('t1')!.key).toBe('');
  });

  it('paints an unknown or broken colour neutral', () => {
    const f = fleet();
    f.applyRegional({ enabled: true, vehicles: [{ id: 'm1', agencyId: 'moventis', lineCode: 'e11', lat: 41, lon: 2, color: 'red;x' }] });
    expect(f.regional.get('m1')!.style.fill).toBe(TOKENS.neutral);
    expect(f.regional.get('m1')!.style.dot).toBe(TOKENS.estimated);
  });
});

describe('how long a bus stays', () => {
  beforeEach(() => {
    vi.useFakeTimers({ now: Date.parse('2026-12-01T12:00:00Z') });
  });
  const ago = (ms: number) => new Date(Date.now() - ms).toISOString();

  it('carries an estimate over a stream snapshot for 150 s, also one with no readable time', () => {
    const f = fleet();
    f.applyLineBuses('L1', [
      bus({ vehicleId: 'EST_new', lastUpdate: ago(150_000) }),
      bus({ vehicleId: 'EST_old', lastUpdate: ago(150_001) }),
      bus({ vehicleId: 'EST_none' }),
      bus({ vehicleId: 'EST_bad', lastUpdate: 'soon' }),
      bus({ vehicleId: 'gone' }),
    ], inView);
    f.applySnapshot([bus({ vehicleId: 'v2' })], inView);
    expect(f.townBuses.get('L1')!.map((b) => b.vehicleId)).toEqual(['v2', 'EST_new', 'EST_none', 'EST_bad']);
  });

  it('keeps the dot of a bus that stops answering for 90 s', () => {
    const f = fleet();
    f.applyLineBuses('L1', [bus()], inView);
    vi.advanceTimersByTime(90_000);
    f.applyLineBuses('L1', [], inView);
    expect(f.town.size).toBe(1);
    vi.advanceTimersByTime(1);
    f.applyLineBuses('L1', [], inView);
    expect(f.town.size).toBe(0);
  });

  it('draws a special service that has no line of its own', () => {
    const f = fleet();
    f.applySnapshot([bus({ lineCode: 'L9', isSpecialService: true })], inView);
    const [dot] = [...f.town.values()];
    expect(dot!.style.fill).toBe('#64748b');
    expect(dot!.context.showLineLink).toBe(false);
  });

  it('counts only what the filters show, and leaves other lines out for a bus line', () => {
    const f = fleet();
    f.applyLineBuses('L1', [bus(), bus({ vehicleId: 'EST_1' })], inView);
    f.applyTrains({ enabled: true, bbox: [1], trains: [train('t1'), train('t2', { stale: true })] });
    expect(f.counts()).toEqual({ live: 1, estimated: 1, trains: 2, staleTrains: 1, trainsInView: true, scope: '' });
    f.filter = parseLineFilter('L1');
    f.applyFilters();
    expect(f.counts()).toMatchObject({ live: 1, estimated: 1, trains: 0, staleTrains: 0, scope: 'L1' });
  });

  it('skips a train with no position or id', () => {
    const f = fleet();
    f.applyTrains({ enabled: true, trains: [train('ok', { lat: 0, lon: 0 }), train('', {}), train('nowhere', { lat: null })] });
    expect([...f.trains.keys()]).toEqual(['ok']);
    f.applyTrains(null);
    expect(f.trains.size).toBe(0);
  });
});

describe('what the filters let through', () => {
  it('reads the chips of the home page', () => {
    expect(parseLineFilter('all')).toEqual({ kind: 'all' });
    expect(parseLineFilter('mode:metro')).toEqual({ kind: 'mode', mode: 'metro' });
    expect(parseLineFilter('op:fgc')).toEqual({ kind: 'op', agencyId: 'fgc' });
    expect(parseLineFilter('fgc:R5')).toEqual({ kind: 'rail', agencyId: 'fgc', code: 'R5' });
    expect(parseLineFilter('2')).toEqual({ kind: 'bus', code: 'L2' });
  });

  it('applies them to the town buses', () => {
    const none = userFilter();
    const shows = (chip: string, user = none) => townLineVisible('L1', parseLineFilter(chip), user);
    expect(['all', 'mode:bus', 'op:mataro', '1'].map((chip) => shows(chip))).toEqual([true, true, true, true]);
    expect(['mode:rail', 'op:fgc', '2', 'fgc:R5'].map((chip) => shows(chip))).toEqual([false, false, false, false]);
    expect(shows('all', userFilter({ modes: ['bus'], operators: [], lines: [] }))).toBe(false);
    expect(shows('all', userFilter({ modes: [], operators: [], lines: ['mataro:L2'] }))).toBe(false);
  });

  it('guesses metro for TMB and rail for the rest when the feed gives no mode', () => {
    const none = userFilter();
    expect(otherLineVisible(parseLineFilter('mode:metro'), none, 'tmb', 'L1')).toBe(true);
    expect(otherLineVisible(parseLineFilter('mode:rail'), none, 'fgc', 'R5')).toBe(true);
    expect(otherLineVisible(parseLineFilter('mode:rail'), none, 'tmb', 'L1')).toBe(false);
    expect(otherLineVisible(parseLineFilter('fgc:R5'), none, 'fgc', 'R5', 'rail', 'fgc:R5')).toBe(true);
    expect(otherLineVisible(parseLineFilter('fgc:R5'), none, 'fgc', 'R6')).toBe(false);
  });
});

describe('clicking a vehicle', () => {
  const at = (x: number): Dot => ({ x, y: 0.5, style: {} as Dot['style'], key: '' });

  it('takes the nearest within its circle and a margin', () => {
    const layer = new VehicleLayer();
    const zoom = 12;
    const pixel = 1 / (256 * 2 ** zoom);
    const near = at(0.5);
    const far = at(0.5 + 8 * pixel);
    layer.dots = [near, far];
    expect(layer.hit(0.5 + 3 * pixel, 0.5, zoom)).toBe(near);
    expect(layer.hit(0.5 + 6 * pixel, 0.5, zoom)).toBe(far);
    const reach = radiusForZoom(zoom) + HIT_TOLERANCE;
    expect(layer.hit(far.x + (reach - 0.5) * pixel, 0.5, zoom)).toBe(far);
    expect(layer.hit(far.x + (reach + 0.5) * pixel, 0.5, zoom)).toBeNull();
    layer.dots = [];
    expect(layer.hit(0.5, 0.5, zoom)).toBeNull();
  });
});

describe('the legend and the lines under a click', () => {
  const view = { minX: 0, minY: 0, maxX: 1, maxY: 1 };
  const line = (lat: number) => [[lat, 1.9], [lat, 2.1]] as [number, number][];
  const other = (code: string, lat: number, agencyId = 'fgc'): OtherRoute => {
    const stroke = routeStroke(line(lat), '#00ff00');
    stroke.visible = true;
    return { agencyId, code, mode: 'rail', lineRef: `${agencyId}:${code}`, stroke };
  };
  const drawn = (f: Fleet, otherRoutes: OtherRoute[], townRoutes = new Map<string, TownRoute>()) =>
    ({ fleet: f, leaflet: { getZoom: () => 9 } as L.Map, townRoutes, otherRoutes });

  it('lists up to 16 lines, then one entry per operator by its short name', () => {
    const routes = Array.from({ length: 16 }, (_, i) => other(`R${i}`, 41.5));
    const names = new Map([['fgc', 'FGC']]);
    expect(buildLegend(drawn(fleet(), routes), view, names)).toHaveLength(16);
    expect(buildLegend(drawn(fleet(), [...routes, other('T1', 41.5, 'tram')]), view, names).map((item) => item.text))
      .toEqual(['FGC · 16', 'tram · 1']);
  });

  it('lists a town line by its buses while its route is hidden', () => {
    const f = fleet();
    f.applyLineBuses('L1', [bus()], inView);
    expect(buildLegend(drawn(f, []), view, new Map())).toEqual([{ color: '#ff0000', text: 'L1' }]);
  });

  it('gives the lines within 11px, nearest first, six at most', () => {
    const zoom = 12;
    const pixelLat = (px: number) => 41.5 - (px / (256 * 2 ** zoom)) * 360 * Math.cos((41.5 * Math.PI) / 180);
    const at = L.latLng(41.5, 2);
    expect(Math.abs(unitY(pixelLat(1)) - unitY(41.5))).toBeCloseTo(1 / (256 * 2 ** zoom), 8);
    expect(unitX(2)).toBeGreaterThan(0);
    const routes = [other('far', pixelLat(14)), other('b', pixelLat(6)), other('a', pixelLat(1)),
      ...[2, 3, 4, 5, 7].map((px) => other(`n${px}`, pixelLat(px)))];
    expect(routeHits(drawn(fleet(), routes), at, zoom).map((hit) => hit.code)).toEqual(['a', 'n2', 'n3', 'n4', 'n5', 'b']);
  });

  it('gives the trains before nearer buses while the buses are drawn thin', () => {
    const buses = Array.from({ length: 8 }, (_, i) => {
      const route = other(`B${i}`, 41.5, 'moventis');
      route.stroke.bus = true;
      return route;
    });
    const map = drawn(fleet(), [...buses, other('R5', 41.5005)]);
    const at = L.latLng(41.5, 2);
    expect(routeHits(map, at, 12, true).map((hit) => hit.code)).toEqual(['R5', 'B0', 'B1', 'B2', 'B3', 'B4']);
    expect(routeHits(map, at, 12).map((hit) => hit.code)).not.toContain('R5');
  });

  it('offers to open a line only when the catalogue can open it', () => {
    const f = fleet();
    f.meta.set('fgc:R6', { code: 'R6', name: 'Igualada', agency: 'FGC', color: '', lineRef: 'fgc:R6', openable: false });
    const town = new Map<string, TownRoute>([['L1', { code: 'L1', color: '#ff0000', name: '', strokes: [Object.assign(routeStroke(line(41.5), '#ff0000'), { visible: true })] }]]);
    const hits = routeHits(drawn(f, [other('R5', 41.5), other('R6', 41.5), other('R7', 41.5)], town), L.latLng(41.5, 2), 12);
    expect(hits.map((hit) => [hit.code, hit.openLine, hit.openRailLine])).toEqual([
      ['L1', 'L1', null], ['R5', null, 'fgc:R5'], ['R6', null, null], ['R7', null, 'fgc:R7'],
    ]);
  });
});

describe('the first answers', () => {
  const sink = () => ({
    bbox: () => '1,2,3,4', railRoutes: vi.fn(), busRoutes: vi.fn(), vehicles: vi.fn(), vehiclesFailed: vi.fn(), framed: vi.fn(), trains: vi.fn(), regional: vi.fn(),
  }) satisfies FeedSink;

  it('draws routes and buses without waiting for slow or failing trains, and asks for no single line', async () => {
    clearSharedCache();
    const urls: string[] = [];
    let trainsAnswer: (r: Response) => void = () => {};
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      urls.push(url);
      if (url.startsWith('/api/trains')) return new Promise<Response>((resolve) => { trainsAnswer = resolve; });
      return reply({ lines: [{ id: '1', code: 'L1' }] });
    }));
    const to = sink();
    const feeds = new NetworkFeeds(to);
    feeds.start();
    await until(() => to.framed.mock.calls.length > 0);
    expect(to.busRoutes).toHaveBeenCalledTimes(1);
    expect(to.vehicles).toHaveBeenCalledTimes(1);
    expect(to.trains).not.toHaveBeenCalled();
    expect(urls.some((url) => url.startsWith('/api/line/'))).toBe(false);
    trainsAnswer(reply({ error: 'down' }, 503));
    await until(() => to.regional.mock.calls.length > 0);
    expect(to.trains).toHaveBeenCalledWith(null);
    feeds.stop();
  });
});

describe('buses that could not be asked', () => {
  it('are reported as such, never as an empty fleet', async () => {
    clearSharedCache();
    vi.stubGlobal('fetch', vi.fn(async (url: string) => (url.startsWith('/api/network/vehicles')
      ? reply({ error: 'down' }, 503) : reply({ lines: [{ id: '1', code: 'L1' }] }))));
    const to = {
      bbox: () => '1,2,3,4', railRoutes: vi.fn(), busRoutes: vi.fn(), vehicles: vi.fn(), vehiclesFailed: vi.fn(), framed: vi.fn(), trains: vi.fn(), regional: vi.fn(),
    } satisfies FeedSink;
    const feeds = new NetworkFeeds(to);
    feeds.start();
    await until(() => to.framed.mock.calls.length > 0);
    expect(to.vehiclesFailed).toHaveBeenCalledTimes(1);
    expect(to.vehicles).not.toHaveBeenCalled();
    feeds.stop();
  });
});

describe('a bus off its route', () => {
  it('is drawn where it says it is, not pulled onto the road', () => {
    const f = fleet();
    f.townLines.set('L1', { color: '#ff0000', name: 'Línia 1', primary: [[41.53, 2.42], [41.53, 2.44]], secondary: [] });
    const near = { lat: 41.5302, lon: 2.43 };
    f.applyLineBuses('L1', [bus({ vehicleId: 'on', ...near }), bus({ vehicleId: 'off', offRoute: true, ...near })], inView);
    const at = [...f.town.values()].map((dot) => dot.targetLat);
    expect(at[0]).toBeCloseTo(41.53, 6);
    expect(at[1]).toBe(41.5302);
  });
});
