/**
 * The line map on a real Leaflet. Ported from the old suites map_marker_a11y (1-4, 5a),
 * map_marker_indexes_and_snap_hints (1, 2, 6), bus_animation_idle_sleep,
 * map_selection_itinerary (selection and target stop), map_location_heatmap_i18n (traffic and
 * language), zero_coordinate (map) and main_screen_tracking_vm (trail).
 */
import L from 'leaflet';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ArrowLayer } from '../src/map/arrows';
import { createLineMap } from '../src/map/lineMap';
import type { LineMap, LineOnMap } from '../src/map/types';
import type { LatLon, LineStop, Vehicle } from '../src/shared/api/line';
import { setLang } from '../src/shared/i18n/runtime';
import { tileLayerUrl } from '../src/shared/tiles';
import { all, FakeObserver, frameClock, labels, language, mapElement, stylesheet } from './mapDom';

// No zoom transitions: Leaflet finishes one on a timer, after the map is gone.
Object.assign(L.Browser, { any3d: false });

const path: LatLon[] = Array.from({ length: 30 }, (_, i) => [41.53 + i * 0.001, 2.44]);
const stop = (id: string, i: number, extra: Partial<LineStop> = {}): LineStop => ({ id, name: `Parada ${id}`, lat: path[i]![0], lon: path[i]![1], ...extra });
const line = (extra: Partial<LineOnMap> = {}): LineOnMap => ({
  lineId: '1', direction: '0', code: 'L1', color: '#009485', secondaryColor: '#38bdf8',
  stops: [stop('a', 0), stop('b', 10), stop('c', 20, { isCancelled: true })], path,
  secondaryStops: null, secondaryPath: null, directions: [], geometry: null, targetStopId: 'b', ...extra,
});
const bus = (id: string, i: number, extra: Partial<Vehicle> = {}): Vehicle => ({
  vehicleId: id, direction: '0', lat: path[i]![0], lon: path[i]![1], offRoute: false, ...extra,
});

let element: HTMLElement;
let clock: ReturnType<typeof frameClock>;
let map: LineMap;
let leaflet: L.Map;
const onStop = vi.fn();
const onVehicle = vi.fn();
const onVehicleNews = vi.fn();

const markers = (className: string) => {
  const found: L.Marker[] = [];
  leaflet.eachLayer((layer) => {
    if (layer instanceof L.Marker && layer.options.icon?.options.className?.includes(className)) found.push(layer);
  });
  return found;
};
const vehicle = (id: string) => markers('c10-live-bus-icon').find((m) => m.getElement()!.title.includes(`#${id},`));
const at = (id: string) => vehicle(id)!.getLatLng();
const dots = () => all('.c10-stop-marker .stop-marker-dot');
const hidden = (value: boolean) => {
  vi.spyOn(document, 'hidden', 'get').mockReturnValue(value);
  document.dispatchEvent(new Event('visibilitychange'));
};

beforeEach(async () => {
  document.documentElement.removeAttribute('data-motion');
  document.body.className = '';
  sessionStorage.setItem('arribo_loc_hint_dismissed', '1');
  await language('ca');
  element = mapElement();
  clock = frameClock();
  const made = vi.spyOn(L.Map.prototype, 'setView');
  map = createLineMap(element, { theme: 'dark', handlers: { onStop, onVehicle, onVehicleNews } });
  leaflet = made.mock.contexts[0] as L.Map;
});
afterEach(() => {
  map.destroy();
  onStop.mockClear();
  onVehicle.mockClear();
  onVehicleNews.mockClear();
  vi.useRealTimers();
});

describe('stops', () => {
  it('are named 24 px controls in the look of the app: target, cancelled and the rest', () => {
    map.showLine(line(), { fit: true });
    expect(labels('.c10-stop-marker')).toEqual(['Parada 1: Parada a', 'Parada 2: Parada b', 'Parada 3: Parada c, fora de servei']);
    for (const marker of markers('c10-stop-marker')) {
      expect(marker.options.icon!.options.iconSize).toEqual([24, 24]);
      expect(marker.options.icon!.options.iconAnchor).toEqual([12, 12]);
      expect(marker.getElement()!.title).toBe(marker.getElement()!.getAttribute('aria-label'));
      expect(marker.getElement()!.getAttribute('role')).toBe('button');
      expect(marker.getElement()!.tabIndex).toBe(0);
    }
    const [plain, target, cancelled] = dots() as [HTMLElement, HTMLElement, HTMLElement];
    expect([plain.classList.contains('target'), plain.style.width, plain.style.height, plain.style.animation]).toEqual([false, '14px', '14px', '']);
    expect(plain.style.backgroundColor).toBe('rgb(6, 182, 212)');
    expect([target.classList.contains('target'), target.style.width, target.style.height]).toEqual([true, '22px', '22px']);
    expect(target.style.backgroundColor).toBe('rgb(0, 148, 133)');
    expect(target.style.boxShadow).toContain('0px 0px 10px');
    expect(target.style.animation).toContain('pulse-dot');
    expect(cancelled.style.width).toBe('20px');
    expect(cancelled.querySelector('[aria-hidden="true"]')!.textContent).toBe('✕');
  });

  it('draw the closed ones that are none of the line’s where they were, without a number', () => {
    const closed = { id: 'x', name: 'Tancada', lat: 41.531, lon: 2.4405, isCancelled: true };
    map.showLine(line({ closedStops: [closed] }), { fit: true });
    expect(labels('.c10-stop-marker').at(-1)).toBe('Parada ✕: Tancada, fora de servei');
    const drawn = markers('cancelled').find((m) => m.options.title!.includes('Tancada'))!;
    expect(drawn.getLatLng()).toMatchObject({ lat: 41.531, lng: 2.4405 });
    drawn.fire('click');
    expect(onStop.mock.calls[0]![0]).toMatchObject({ id: 'x' });
    // Open again: the marks of the old notice go.
    map.showLine(line(), { fit: false });
    expect(labels('.c10-stop-marker')).toHaveLength(3);
  });

  it('write the stop number on the line\'s colour in an ink that can be read', () => {
    map.showLine(line(), { fit: true });
    const badge = (html: unknown) => Object.assign(document.createElement('div'), { innerHTML: String(html) }).querySelector<HTMLElement>('.stop-tooltip-badge')!;
    const first = badge(markers('c10-stop-marker')[0]!.getTooltip()!.getContent());
    // The line is #009485: dark ink reads better on it than white.
    expect(first.style.color).not.toBe('');
    expect(first.style.color).not.toBe('white');
  });

  it('only restyle when another stop is chosen', () => {
    map.showLine(line(), { fit: true });
    const before = dots();
    map.showLine(line({ targetStopId: 'a' }), { fit: false });
    expect(dots()).toEqual(before);
    expect(dots().map((d) => d.classList.contains('target'))).toEqual([true, false, false]);
    expect(before[1]!.style.width).toBe('14px');
  });

  it('answer a click and Enter, and follow the language', async () => {
    const both = line({ direction: 'both', secondaryStops: [stop('z', 25)], secondaryPath: [...path].reverse() });
    map.showLine(both, { fit: true });
    const [first] = all('.c10-stop-marker') as [HTMLElement];
    first.click();
    first.dispatchEvent(new KeyboardEvent('keypress', { key: 'Enter', keyCode: 13, bubbles: true }));
    expect(onStop.mock.calls.map(([s]) => (s as LineStop).id)).toEqual(['a', 'a']);
    expect(dots().at(-1)!.classList.contains('secondary')).toBe(true);
    expect(dots()[0]!.style.backgroundColor, 'the colour the legend gives this direction').toBe('rgb(0, 148, 133)');
    expect(labels('.c10-stop-marker').at(-1)).toBe('Parada 1: Parada z (Sentit 2)');
    await setLang('en');
    expect(labels('.c10-stop-marker')).toEqual(['Stop 1: Parada a', 'Stop 2: Parada b', 'Stop 3: Parada c, out of service', 'Stop 1: Parada z (Direction 2)']);
    expect(all('.c10-stop-marker').at(-1)!.title).toBe('Stop 1: Parada z (Direction 2)');
  });

  it('keep zero coordinates and skip missing ones', () => {
    const zero: LineStop[] = [{ id: 'e', name: 'E', lat: 41.2, lon: 0 }, { id: 'p', name: 'P', lat: 0, lon: 2.4 }, { id: 'n', name: 'N', lat: null as never, lon: 2 }];
    map.showLine(line({ stops: zero, path: [] }), { fit: false });
    expect(markers('c10-stop-marker').map((m) => [m.getLatLng().lat, m.getLatLng().lng])).toEqual([[41.2, 0], [0, 2.4]]);
  });

  it('are drawn inside their 24 px target with a focus ring', () => {
    const css = stylesheet('components/map-markers.css');
    const rule = /\.c10-stop-marker\s*\{([^}]*)\}/.exec(css)![1]!;
    for (const declaration of ['display: flex', 'align-items: center', 'justify-content: center', 'min-width: 24px', 'min-height: 24px']) {
      expect(rule).toContain(declaration);
    }
    expect(css).toMatch(/\.c10-stop-marker:focus-visible,\s*\.c10-live-bus-icon:focus-visible\s*\{[^}]*outline:\s*2px solid var\(--focus-ring\);/);
  });

  it('leave the direction arrows to the canvas, out of the keyboard order, and without them while the speeds show', () => {
    map.showLine(line({ path: Array.from({ length: 30 }, (_, i) => [41.5 + i * 0.002, 2.4] as LatLon) }), { fit: true });
    const arrows = () => {
      const found: ArrowLayer[] = [];
      leaflet.eachLayer((layer) => { if (layer instanceof ArrowLayer) found.push(layer); });
      return found;
    };
    expect(arrows()).toHaveLength(1);
    expect(arrows()[0]!.placed.length).toBeGreaterThan(0);
    expect(arrows()[0]!.options.interactive).toBe(false);
    map.setSpeeds([{ coords: [[41.5, 2.4], [41.51, 2.4]], kmh: 20, runs: 9, color: '#10b981', few: false }]);
    expect(arrows()).toHaveLength(0);
    map.setSpeeds(null);
    expect(arrows()).toHaveLength(1);
  });
});

describe('vehicles', () => {
  beforeEach(() => map.showLine(line(), { fit: true }));

  it('are named, and renamed when what is known changes, without being rebuilt', async () => {
    map.setVehicles([bus('2675', 2), bus('EST_1', 15, { isGhostVehicle: true }), bus('2679', 28, { isTerminalLayover: true })]);
    expect(labels('.c10-live-bus-icon')).toEqual([
      'Vehicle línia 1, #2675, en directe',
      // EST_1 is an id of ours, not a number painted on a bus.
      'Vehicle línia 1, horari programat',
      'Vehicle línia 1, #2679, aturat a capçalera',
    ]);
    const element0 = all('.c10-live-bus-icon')[0]!;
    await setLang('es');
    expect(element0.getAttribute('aria-label')).toBe('Vehículo línea 1, #2675, en directo');
    expect(element0.title).toBe(element0.getAttribute('aria-label'));
    map.setVehicles([bus('2675', 3, { isEstimated: true }), bus('EST_1', 15, { isGhostVehicle: true }), bus('2679', 28)]);
    expect(all('.c10-live-bus-icon')[0]).toBe(element0);
    expect(element0.getAttribute('aria-label')).toBe('Vehículo línea 1, #2675, posición estimada');
    expect(element0.querySelector('.bus-status-dot')!.className).toContain('estimated');
  });

  it('hold a missing vehicle for 90 seconds as an estimate', () => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(1_800_000_000_000);
    map.setVehicles([bus('101', 2), bus('102', 25)]);
    vi.setSystemTime(1_800_000_030_000);
    map.setVehicles([bus('101', 3)]);
    expect(vehicle('102')!.getElement()!.querySelector('.bus-status-dot')!.className).toContain('estimated');
    vi.setSystemTime(1_800_000_095_000);
    map.setVehicles([bus('101', 3)]);
    expect(vehicle('102')).toBeUndefined();
    expect(all('.c10-live-bus-icon')).toHaveLength(1);
    map.setVehicles([]);
    expect(all('.c10-live-bus-icon')).toHaveLength(0);
  });

  it('tell the open card about the vehicle pressed, until it is not reported', () => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(1_800_000_000_000);
    map.setVehicles([bus('101', 2, { destination: 'Primera' }), bus('102', 25)]);
    expect(onVehicleNews).not.toHaveBeenCalled();
    vehicle('101')!.getElement()!.click();
    expect(onVehicle.mock.lastCall![1]).toContain('Primera');
    map.setVehicles([bus('101', 12, { destination: 'Segona' }), bus('102', 25)]);
    expect(onVehicleNews.mock.lastCall![0]).toContain('Segona');
    vi.setSystemTime(1_800_000_095_000);
    map.setVehicles([bus('102', 25)]);
    expect(onVehicleNews.mock.lastCall![0]).toBeNull();
    const calls = onVehicleNews.mock.calls.length;
    map.setVehicles([bus('102', 26)]);
    expect(onVehicleNews).toHaveBeenCalledTimes(calls);
  });

  it('keep one marker per physical vehicle and drop the timetable entries a measured one replaces', () => {
    const ghost = (id: string, i: number, direction: string, extra: Partial<Vehicle> = {}) => bus(id, i, { isGhostVehicle: true, direction, ...extra });
    map.setVehicles([
      bus('2680', 5), bus('EST_OLD', 5, { vehicleRef: '2681' }),
      ghost('EST_SAME', 29, '0'),
      ghost('EST_NEAR', 9, '1'),
      ghost('EST_FAR', 29, '1'),
    ]);
    map.setVehicles([
      bus('2680', 5), bus('2681', 5),
      ghost('EST_FAR', 29, '1'),
    ]);
    for (const marker of all('.c10-live-bus-icon')) marker.click();
    const ids = onVehicle.mock.calls.map(([v]) => (v as Vehicle).vehicleId);
    expect(ids.sort()).toEqual(['2680', '2681', 'EST_FAR']);
  });

  it('do not go back on an older fix, keep a listed ghost, and draw far operator GPS where it is', () => {
    const T = Date.now();
    const ghost = bus('EST_1', 28, { isGhostVehicle: true, isEstimated: true });
    const tick = () => { clock.run(); };
    const ghostElement = () => all('.c10-live-bus-icon').find((e) => !e.title.includes('#'));
    map.setVehicles([bus('2680', 10, { observedAt: T }), ghost]);
    tick();
    const element1 = ghostElement();
    expect(element1).toBeDefined();
    map.setVehicles([bus('2680', 5, { observedAt: T - 20_000 }), ghost]);
    tick();
    expect(at('2680').lat).toBeCloseTo(path[10]![0], 6);
    expect(ghostElement()).toBe(element1);
    map.setVehicles([bus('2680', 12, { observedAt: T + 20_000 }), ghost]);
    tick();
    expect(at('2680').lat).toBeCloseTo(path[12]![0], 6);
    map.setVehicles([{ vehicleId: 'amb-1', direction: '0', lat: path[10]![0] + 0.01, lon: path[10]![1] + 0.01 }]);
    tick();
    expect(at('amb-1')).toMatchObject({ lat: path[10]![0] + 0.01, lng: path[10]![1] + 0.01 });
  });

  it('show their card when pressed', () => {
    map.setVehicles([bus('2675', 2)]);
    all('.c10-live-bus-icon')[0]!.click();
    expect(onVehicle).toHaveBeenCalledOnce();
    expect((onVehicle.mock.calls[0]![0] as Vehicle).vehicleId).toBe('2675');
    expect(onVehicle.mock.calls[0]![1]).toContain('2675');
  });

  it('are highlighted and brought into view when selected', () => {
    map.setVehicles([bus('2675', 2), bus('2680', 20)]);
    const setView = vi.spyOn(leaflet, 'setView');
    setView.mockClear();
    const look = (id: string) => {
      const root = vehicle(id)!.getElement()!;
      return [
        root.querySelector('.live-bus-marker-wrap')!.classList.contains('selected'),
        root.querySelector<HTMLElement>('.bus-selection-ring')!.style.display,
        vehicle(id)!.options.zIndexOffset,
      ];
    };
    map.selectVehicle('2675');
    expect(look('2675')).toEqual([true, 'block', 5000]);
    expect(look('2680')).toEqual([false, 'none', 2000]);
    expect(setView).not.toHaveBeenCalled();
    leaflet.setZoom(13, { animate: false });
    setView.mockClear();
    map.selectVehicle('2680', { pan: true });
    expect(look('2680')).toEqual([true, 'block', 5000]);
    expect(look('2675')).toEqual([false, 'none', 2000]);
    // Leaflet adds its own keys to the options it was given.
    expect(setView.mock.lastCall!.slice(0, 2)).toEqual([vehicle('2680')!.getLatLng(), 15]);
    expect(setView.mock.lastCall![2]).toMatchObject({ animate: true, duration: 0.6 });
    leaflet.setZoom(17, { animate: false });
    document.documentElement.setAttribute('data-motion', 'reduced');
    map.selectVehicle('2675', { pan: true });
    expect(setView.mock.lastCall!.slice(0, 2)).toEqual([vehicle('2675')!.getLatLng(), 17]);
    expect(setView.mock.lastCall![2]).toMatchObject({ animate: false });
    for (const [lat, lon] of [[41.2, 0], [0, 2.4]] as const) {
      map.selectVehicle('gone', { pan: true, at: { lat, lon } });
      expect(setView.mock.lastCall![0]).toMatchObject({ lat, lng: lon });
    }
    const calls = setView.mock.calls.length;
    map.selectVehicle('gone', { pan: true, at: { lat: null as never, lon: 2 } });
    expect(setView).toHaveBeenCalledTimes(calls);
    map.selectVehicle(null);
    expect(look('2675')).toEqual([false, 'none', 2000]);
  });
});

describe('the animation loop', () => {
  beforeEach(() => {
    map.showLine(line(), { fit: true });
    map.setVehicles([bus('2675', 2)]);
    clock.run();
  });
  const move = (i: number) => map.setVehicles([bus('2675', i)]);

  it('runs while something moves and then sleeps', () => {
    clock.scheduled = 0;
    expect(clock.pending).toBe(0);
    move(3);
    const frames = clock.run();
    expect(frames).toBeGreaterThan(20);
    expect(frames).toBeLessThan(180);
    expect(at('2675').lat).toBeCloseTo(path[3]![0], 6);
    expect(clock.pending).toBe(0);
    expect(clock.scheduled).toBe(frames);
    move(3);
    expect(clock.run()).toBeLessThanOrEqual(1);
  });

  it('stops while the tab is hidden or the map off screen, and resumes', () => {
    hidden(true);
    move(3);
    expect(clock.pending).toBe(0);
    hidden(false);
    expect(clock.pending).toBe(1);
    FakeObserver.last!.see(false);
    expect(clock.pending).toBe(0);
    move(4);
    expect(clock.pending).toBe(0);
    FakeObserver.last!.see(true);
    expect(clock.run()).toBeGreaterThan(1);
  });

  it('does not run without an open line', () => {
    map.clear();
    move(3);
    expect(clock.pending).toBe(0);
    expect(all('.c10-live-bus-icon, .c10-stop-marker')).toHaveLength(0);
  });

  it('takes one frame with reduced motion', () => {
    document.documentElement.setAttribute('data-motion', 'reduced');
    move(5);
    expect(clock.run()).toBe(1);
    expect(at('2675').lat).toBeCloseTo(path[5]![0], 6);
  });
});

describe('overlays', () => {
  const lines = () => {
    const found: L.Polyline[] = [];
    leaflet.eachLayer((layer) => { if (layer instanceof L.Polyline && !(layer instanceof L.Circle)) found.push(layer); });
    return found;
  };

  it('paints the measured stretches, says how fast, and replaces them', () => {
    const before = lines().length;
    const coords: LatLon[] = [[41.5, 2.4], [41.51, 2.41]];
    map.setSpeeds([{ coords, kmh: 8.4, runs: 12, color: '#ef4444' }, { coords, kmh: 28, runs: 1, color: '#10b981' }]);
    const drawn = lines().slice(before);
    expect(drawn.map((l) => l.options.color)).toEqual(['#ef4444', '#10b981']);
    const tooltip = drawn[0]!.getTooltip()!;
    expect(tooltip.options).toMatchObject({ sticky: true, className: 'traffic-tooltip' });
    expect(drawn.map((l) => l.getTooltip()!.getContent())).toEqual(['De mitjana 8 km/h (12 viatges)', '28 km/h (1 viatge)']);
    map.setSpeeds([{ coords, kmh: 15, runs: 2 }]);
    expect(lines()).toHaveLength(1);
    expect(document.getElementById('map-container')!.classList.contains('has-speeds')).toBe(true);
    map.setSpeeds(null);
    expect(lines()).toHaveLength(0);
    expect(document.getElementById('map-container')!.classList.contains('has-speeds')).toBe(false);
    map.showLine(line(), { fit: false });
    const route = lines().length;
    map.setSpeeds([{ coords, kmh: 15, runs: 2 }]);
    expect(lines()[route]!.options.color, 'grey where nothing was measured').toBe('#64748b');
    expect(lines()[route]!.getTooltip()!.getContent()).toBe('Sense mesures aquí');
  });

  it('draws the last unbroken stretch of a trail', () => {
    map.showTrail([{ lat: 41, lon: 2 }, { lat: 41.5, lon: 2.4 }, { lat: 41.501, lon: 2.401 }], '#22c55e');
    expect(lines()).toHaveLength(1);
    expect(lines()[0]!.options.color).toBe('#22c55e');
    expect(lines()[0]!.getLatLngs()).toHaveLength(2);
    map.showTrail([{ lat: 41.5, lon: 2.4 }], '#22c55e');
    expect(lines()).toHaveLength(0);
  });

  it('says when the path is only an estimate, in the current language', async () => {
    map.showLine(line({ geometry: { estimated: true, source: 'x' } }), { fit: true });
    const badge = document.getElementById('route-source-badge')!;
    expect(badge.style.display).toBe('block');
    const catalan = badge.textContent;
    await setLang('en');
    expect(badge.textContent).not.toBe(catalan);
    map.showLine(line(), { fit: false });
    expect(badge.style.display).toBe('none');
  });

  it('swaps only the tiles when the theme changes', () => {
    map.showLine(line(), { fit: true });
    const before = [...markers('c10-stop-marker').map((m) => m.getElement()), ...lines()];
    const tiles: L.TileLayer[] = [];
    leaflet.eachLayer((layer) => { if (layer instanceof L.TileLayer) tiles.push(layer); });
    const setUrl = vi.spyOn(tiles[0]!, 'setUrl');
    map.setTheme('dark');
    expect(setUrl).not.toHaveBeenCalled();
    map.setTheme('light');
    expect(setUrl).toHaveBeenCalledWith(tileLayerUrl('light'));
    expect([...markers('c10-stop-marker').map((m) => m.getElement()), ...lines()]).toEqual(before);
  });

  it('flies to a stop, also at zero coordinates', () => {
    const flyTo = vi.spyOn(leaflet, 'flyTo').mockReturnValue(leaflet);
    map.focusStop(41.2, 0);
    map.focusStop(0, 2.4);
    map.focusStop(null as never, 2);
    expect(flyTo.mock.calls.map(([center]) => center)).toEqual([L.latLng(41.2, 0), L.latLng(0, 2.4)]);
  });

  it('centres a vehicle in what the panels leave free, also from a page scrolled down', () => {
    document.body.className = 'is-active-line-view';
    vi.stubGlobal('matchMedia', () => ({ matches: false }));
    document.body.insertAdjacentHTML('beforeend', '<div id="view-active-line"><div class="direction-bar"></div><div class="target-card"></div></div>');
    const height = leaflet.getSize().y;
    let scrolled = 0;
    vi.spyOn(window, 'scrollY', 'get').mockImplementation(() => scrolled);
    document.querySelector('.direction-bar')!.getBoundingClientRect = () => ({ bottom: 20 - scrolled }) as DOMRect;
    document.querySelector('.target-card')!.getBoundingClientRect = () => ({ top: height * 0.7 - scrolled }) as DOMRect;
    const setView = vi.spyOn(leaflet, 'setView').mockReturnValue(leaflet);
    const shownAt = () => {
      map.selectVehicle('gone', { pan: true, at: { lat: 41.53, lon: 2.43 } });
      const [center, zoom] = setView.mock.lastCall!;
      return height / 2 + leaflet.project([41.53, 2.43], zoom).y - leaflet.project(center, zoom).y;
    };
    const top = shownAt();
    expect(top).toBeLessThan(height / 2 - 5);
    scrolled = 400;
    expect(shownAt()).toBeCloseTo(top, 3);
  });

  it('leaves room for the panels when it fits the route', async () => {
    const fit = vi.spyOn(leaflet, 'fitBounds');
    map.showLine(line(), { fit: true });
    await Promise.resolve();
    expect(fit.mock.lastCall![1]).toEqual({ maxZoom: 15, padding: [35, 35] });
    document.body.className = 'is-active-line-view';
    vi.stubGlobal('matchMedia', (query: string) => ({ matches: query === '(min-width: 1081px)' }));
    map.fitRoute();
    expect(fit.mock.lastCall![1]).toEqual({ maxZoom: 15, paddingTopLeft: [360, 88], paddingBottomRight: [48, 56] });
    vi.stubGlobal('matchMedia', () => ({ matches: false }));
    map.fitRoute();
    expect(fit.mock.lastCall![1]).toEqual({ maxZoom: 15, paddingTopLeft: [32, 60], paddingBottomRight: [32, 36] });
    document.body.classList.add('is-line-map-explore');
    map.fitRoute();
    expect(fit.mock.lastCall![1]).toEqual({ maxZoom: 15, padding: [35, 35] });
  });

  it('clears stops, route, vehicles, trail and the badge', () => {
    map.showLine(line({ geometry: { estimated: true, source: 'x' } }), { fit: true });
    map.setVehicles([bus('2675', 2)]);
    map.showTrail([{ lat: 41.5, lon: 2.4 }, { lat: 41.501, lon: 2.401 }], '#22c55e');
    map.clear();
    expect([markers('c10-stop-marker').length, markers('c10-live-bus-icon').length, lines().length]).toEqual([0, 0, 0]);
    expect(document.getElementById('route-source-badge')!.style.display).toBe('none');
  });

  it('keeps the look of a cancelled stop that is the target', () => {
    map.showLine(line(), { fit: true });
    map.showLine(line({ targetStopId: 'c' }), { fit: false });
    const cancelled = dots()[2]!;
    expect([cancelled.style.width, cancelled.classList.contains('target')]).toEqual(['20px', false]);
    expect(dots()[1]!.style.width).toBe('14px');
  });
});

describe('the canvas of the paths', () => {
  it('is 0x0 once the line is closed, and whole again with the next one', () => {
    const canvas = () => element.querySelector<HTMLCanvasElement>('.leaflet-overlay-pane canvas')!;
    map.showLine(line(), { fit: true });
    const whole = [canvas().width, canvas().height];
    expect(whole[0]).toBeGreaterThan(0);
    map.clear();
    expect([canvas().width, canvas().height]).toEqual([0, 0]);
    map.showLine(line(), { fit: true });
    expect([canvas().width, canvas().height]).toEqual(whole);
  });
});
