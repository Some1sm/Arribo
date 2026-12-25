/** The planner's map with the real Leaflet: the drawn route, its popups, labels, pins and the visitor. */
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import L from 'leaflet';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ArrowLayer } from '../src/map/arrows';
import { createItineraryMap, type ItineraryMap } from '../src/map/itineraryMap';
import type { Itinerary, PlanStop } from '../src/shared/api/plan';
import { planNs } from '../src/shared/i18n/ns/plan';
import { commonNs } from '../src/shared/i18n/ns/common';
import { initI18n, setLang, t } from '../src/shared/i18n/runtime';
import { deferred, reply } from './helpers';

const stop = (id: string, name: string, lat: number, lon: number, code?: string): PlanStop => ({ id, name, lat, lon, ...(code ? { code } : {}) });

// About 1.8 km long, so the first leg gets direction arrows.
const twoLegs = (): Itinerary => ({
  totalDurationMins: 30,
  legs: [
    {
      lineId: 'L1', lineCode: 'L1', lineColor: 'javascript:alert(1)', direction: 0, destination: 'Hospital <North>', departureTime: '14:10',
      isRealTime: true, stopsCount: 1, durationMinutes: 6,
      polyline: [[41.530, 2.440], [41.538, 2.440], [41.546, 2.440], ['bad', null] as unknown as [number, number]],
      fromStop: stop('S1', 'Origin <Plaza>', 41.530, 2.440, '101'), toStop: stop('S3', 'Transfer Hub', 41.546, 2.440, '103'),
      intermediateStops: [stop('S1', 'Origin <Plaza>', 41.530, 2.440), stop('S2', 'Midway Stop', 41.538, 2.440, '102'), stop('S3', 'Transfer Hub', 41.546, 2.440)],
    },
    {
      lineId: 'L2', lineCode: 'L2', lineColor: '#16a34a', direction: 1, destination: 'Harbor Pier', departureTime: '14:22', isRealTime: false,
      stopsCount: 3, travelTimeMins: 9, polyline: [[41.547, 2.442], [41.547, 2.455]],
      fromStop: stop('S4', 'Transfer Annex', 41.547, 2.442, '201'), toStop: stop('S6', 'Harbor Pier', 41.547, 2.455, '203'),
      intermediateStops: [stop('S4', 'Transfer Annex', 41.547, 2.442), stop('S5', 'Park Gate', 41.547, 2.449, '202'), stop('S6', 'Harbor Pier', 41.547, 2.455)],
    },
  ],
  walkToFirstStop: { distanceMeters: 180, walkingMinutes: 2, fromName: 'Start <Street>', from: [41.528, 2.439], to: [41.530, 2.440] },
  transferWalk: { distanceMeters: 110, walkingMinutes: 2, approximate: true, from: [41.546, 2.440], to: [41.547, 2.442] },
  walkFromLastStop: { distanceMeters: 240, walkingMinutes: 3, approximate: true, toName: 'Pier <4>', from: [41.547, 2.455], to: [41.548, 2.457] },
});

let element: HTMLDivElement;
let itineraryMap: ItineraryMap | null = null;
let leaflet: L.Map;
const clicked = vi.fn();

function sized(width: number, height: number): void {
  Object.defineProperty(element, 'clientWidth', { value: width, configurable: true });
  Object.defineProperty(element, 'clientHeight', { value: height, configurable: true });
  leaflet?.invalidateSize();
}

function create(width = 1000, height = 700): ItineraryMap {
  sized(width, height);
  const made = vi.spyOn(L, 'map');
  itineraryMap = createItineraryMap(element, { onClick: clicked });
  leaflet = made.mock.results[0]!.value as L.Map;
  return itineraryMap;
}

beforeEach(async () => {
  await initI18n([commonNs, planNs]);
  await setLang('en');
  vi.useFakeTimers();
  // jsdom has no canvas and no ResizeObserver.
  const context = new Proxy({}, { get: () => () => ({}), set: () => true });
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(context as never);
  vi.stubGlobal('ResizeObserver', class { observe() {} disconnect() {} });
  localStorage.clear();
  sessionStorage.clear();
  document.body.innerHTML = '<section><div></div></section>';
  element = document.querySelector('div')!;
});
afterEach(() => {
  itineraryMap?.destroy();
  itineraryMap = null;
  leaflet = undefined as unknown as L.Map;
  delete (navigator as { geolocation?: unknown }).geolocation;
  delete (navigator as { permissions?: unknown }).permissions;
  vi.useRealTimers();
});

const values = <T>(spy: { mock: { results: { value: unknown }[] } }) => spy.mock.results.map((r) => r.value as T);
const tooltip = (layer: L.Layer) => String(layer.getTooltip()?.getContent() ?? '');
const markers = (spy: { mock: { results: { value: unknown }[] } }, className: string) =>
  values<L.Marker>(spy).filter((m) => (m.options.icon as L.DivIcon | undefined)?.options.className === className);
const badgeHtml = (marker: L.Marker) => String((marker.options.icon as L.DivIcon).options.html);
// A closing popup fades out: the last one is the open one.
const popup = () => [...element.querySelectorAll<HTMLElement>('.itin-stop-popup')].at(-1)!;
const departures = () => popup().querySelector<HTMLElement>('.itin-stop-deps');

function draw(itinerary: Itinerary = twoLegs(), options?: { fitBounds?: boolean }) {
  const lines = vi.spyOn(L, 'polyline');
  const dots = vi.spyOn(L, 'circleMarker');
  const made = vi.spyOn(L, 'marker');
  itineraryMap!.render(itinerary, options);
  return { lines: values<L.Polyline>(lines), dots: values<L.CircleMarker>(dots), made };
}

describe('the route', () => {
  it('draws cased lines, dashed walks, arrows, stop dots, pins and labels, and frames them', () => {
    create();
    const fit = vi.spyOn(leaflet, 'fitBounds');
    const { lines, dots, made } = draw();

    // Two legs with a casing each, and three walks.
    expect(lines).toHaveLength(7);
    expect(lines.map((l) => l.options.color)).toEqual(['#000000', '#0ea5e9', '#000000', '#16a34a', '#38bdf8', '#f59e0b', '#f59e0b']);
    expect((lines[1]!.getLatLngs() as L.LatLng[])).toHaveLength(3);
    expect(tooltip(lines[1]!)).toContain('<strong>L1</strong>');
    expect(tooltip(lines[1]!)).toContain('Hospital &lt;North&gt;');
    for (const walk of lines.slice(4)) {
      expect(walk.options.dashArray).toBe('6, 8');
      expect(tooltip(walk)).not.toBe('');
    }
    const arrows: ArrowLayer[] = [];
    leaflet.eachLayer((layer) => { if (layer instanceof ArrowLayer) arrows.push(layer); });
    expect(arrows.map((a) => [a.options.color, a.options.interactive, a.placed.length > 0])).toEqual([['#0ea5e9', false, true], ['#16a34a', false, true]]);
    expect(dots.map((d) => d.options.color)).toEqual(['#0ea5e9', '#16a34a']);
    expect(tooltip(dots[0]!)).toContain('Midway Stop');
    expect(tooltip(dots[1]!)).toContain('Park Gate');

    const pins = markers(made, 'custom-itinerary-pin');
    expect(pins).toHaveLength(2);
    expect(tooltip(pins[0]!)).toContain('Start &lt;Street&gt;');
    expect(tooltip(pins[1]!)).toContain('Pier &lt;4&gt;');
    for (const pin of pins) expect(pin.getElement()!.getAttribute('aria-label')).toBeTruthy();

    const [board, change, alight, ...more] = markers(made, 'custom-itinerary-marker').map(badgeHtml);
    expect(more).toEqual([]);
    expect(board).toContain('--node-color:#10b981');
    expect(board).toContain('Origin &lt;Plaza&gt;');
    expect(board).toContain('14:10');
    expect(board).toContain('<div class="node-name node-name--row"><span class="node-name-text">Origin &lt;Plaza&gt;</span><span class="itinerary-node-rt ');
    expect(change).toContain('<div class="node-name node-name--row"><span class="node-name-text">Transfer Hub</span><span class="itinerary-node-rt ');
    expect(alight).toContain('<div class="node-name">');
    expect(alight).not.toContain('node-name--row');
    expect(fit.mock.calls.map((c) => c[1])).toEqual([{ padding: [60, 60], maxZoom: 16 }]);
  });

  it('marks no change where the same bus goes on', () => {
    create();
    const trip = twoLegs();
    const { made } = draw({ ...trip, legs: [trip.legs[0]!, { ...trip.legs[1]!, staysOn: true }] });
    const badges = markers(made, 'custom-itinerary-marker').map(badgeHtml);
    expect(badges).toHaveLength(2);
    expect(badges.join()).not.toContain('Transfer Hub');
  });

  it('can be drawn without moving the map, skips walks of 5 m or less, and clears', () => {
    create();
    const fit = vi.spyOn(leaflet, 'fitBounds');
    const first = twoLegs();
    const { lines } = draw({
      totalDurationMins: 5,
      legs: [first.legs[0]!],
      walkToFirstStop: { distanceMeters: 5, walkingMinutes: 1, from: [41.529, 2.44], to: [41.53, 2.44] },
      walkFromLastStop: { distanceMeters: 4, walkingMinutes: 1, from: [41.546, 2.44], to: [41.5461, 2.44] },
    }, { fitBounds: false });
    expect(lines).toHaveLength(2);
    expect(fit).not.toHaveBeenCalled();
    itineraryMap!.clear();
    expect(element.querySelector('.custom-itinerary-marker')).toBeNull();
    itineraryMap!.resized();
    expect(fit).not.toHaveBeenCalled();
  });

  it('frames again after a resize, with less padding on a narrow map', () => {
    create(360, 600);
    const fit = vi.spyOn(leaflet, 'fitBounds');
    draw();
    itineraryMap!.resized();
    expect(fit).toHaveBeenCalledTimes(2);
    expect(fit.mock.calls[1]![1]).toMatchObject({ paddingTopLeft: [50, 82], paddingBottomRight: [50, 96], maxZoom: 16, animate: false });
  });

  it('keeps the label names short of the live badge', () => {
    const css = readFileSync(resolve(import.meta.dirname, '../src/styles/components/itinerary.css'), 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    const rule = (selector: string) => {
      const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
      const blocks = [...css.matchAll(new RegExp(`${escaped}\\s*\\{([^}]*)\\}`, 'g'))].map((m) => m[1]);
      expect(blocks.length, selector).toBeGreaterThan(0);
      return blocks.join('\n');
    };
    const name = rule('.itinerary-node-badge .node-name-text');
    for (const part of [/min-width:\s*0\b/, /overflow:\s*hidden\b/, /text-overflow:\s*ellipsis\b/, /white-space:\s*nowrap\b/]) expect(name).toMatch(part);
    const live = rule('.itinerary-node-rt');
    expect(live).toMatch(/flex-shrink:\s*0\b/);
    expect(live).toMatch(/white-space:\s*nowrap\b/);
    expect(Number(rule('.itinerary-node-badge .node-name--row').match(/max-width:\s*(\d+)px/)![1])).toBeGreaterThan(140);
    expect(Number(rule('.itinerary-node-badge.is-compact .node-name--row').match(/max-width:\s*(\d+)px/)![1])).toBeGreaterThan(115);
  });
});

describe('stop popups', () => {
  function server() {
    const answers: ReturnType<typeof deferred<Response>>[] = [];
    const fetch = vi.fn((_url: string, _init?: RequestInit) => {
      answers.push(deferred<Response>());
      return answers.at(-1)!.promise;
    });
    vi.stubGlobal('fetch', fetch);
    return { fetch, answers };
  }
  const flushed = async () => { await vi.advanceTimersByTimeAsync(0); };
  const open = () => {
    create();
    const { dots, made } = draw();
    const badges = markers(made, 'custom-itinerary-marker');
    return { dots, badges };
  };

  it('a boarding stop shows its line, the next three departures and both links', async () => {
    const { fetch, answers } = server();
    const { badges } = open();
    badges[0]!.fire('click');
    const text = popup().innerHTML;
    expect(text).toContain('Origin &lt;Plaza&gt;');
    expect(text).toContain('#101');
    expect(text).toContain('14:10');
    expect(text).toContain('/#lL1');
    expect(text).toContain('google.com/maps/search');
    expect(fetch.mock.calls[0]![0]).toBe('/api/line/L1/stop/S1/departures?direction=0');
    answers[0]!.resolve(reply({ data: { departures: [
      { minutesAway: 0, clockTime: '14:15', isRealTime: true },
      { minutesAway: 0.4, clockTime: '14:16', isRealTime: true },
      { minutesAway: 7.4, clockTime: '14:22' },
      { minutesAway: 15, clockTime: '14:30' },
    ] } }));
    await flushed();
    const box = departures()!.innerHTML;
    for (const part of ['is-live', '● ', '&lt;1 min', '7 min', '14:22']) expect(box).toContain(part);
    expect(box).not.toContain('14:30');
  });

  it('a transfer shows both lines; an arrival has no departure time; a failure is not "none"', async () => {
    const { answers } = server();
    const { badges } = open();
    badges[1]!.fire('click');
    expect(popup().querySelector('.itin-stop-badge-muted')!.textContent).toBe('L1');
    expect(popup().querySelector('.itin-stop-badge')!.textContent).toBe('L2');
    expect(popup().textContent).toContain('14:22');
    answers[0]!.resolve(reply({ departures: [] }));
    await flushed();
    expect(departures()!.querySelector('.itin-stop-dep-empty')!.textContent).toBe(t('map.itin.stopDepsEmpty'));
    badges[2]!.fire('click');
    expect(popup().querySelector('.itin-stop-time')).toBeNull();
    answers[1]!.reject(new Error('network error'));
    await flushed();
    expect(departures()!.querySelector('.itin-stop-dep-empty')!.textContent).toBe(t('map.itin.stopDepsError'));
  });

  it('an intermediate stop says which one it is', () => {
    server();
    const { dots } = open();
    dots[0]!.fire('click');
    expect(popup().textContent).toContain('Midway Stop');
    expect(popup().querySelector('.itin-stop-role')!.textContent).toMatch(/2.*3/);
  });

  it('a stop without an id asks for nothing', () => {
    const { fetch } = server();
    const itinerary = twoLegs();
    itinerary.legs[0]!.fromStop = { name: 'Unnamed', lat: 41.53, lon: 2.44 };
    create();
    const { made } = draw(itinerary);
    markers(made, 'custom-itinerary-marker')[0]!.fire('click');
    expect(fetch).not.toHaveBeenCalled();
    expect(departures()).toBeNull();
  });

  it('a late answer for an earlier popup changes nothing', async () => {
    const { answers } = server();
    const { badges } = open();
    badges[0]!.fire('click');
    badges[1]!.fire('click');
    answers[1]!.resolve(reply({ departures: [{ minutesAway: 3, clockTime: '14:31', isRealTime: true }] }));
    await flushed();
    answers[0]!.resolve(reply({ departures: [{ minutesAway: 99, clockTime: '16:00' }] }));
    await flushed();
    expect(element.textContent).toContain('3 min');
    expect(element.textContent).not.toContain('99 min');
  });
});

describe('label layout', () => {
  const PAD = 8;
  const W = 190;
  const H = 42;

  function placed() {
    return [...element.querySelectorAll<HTMLElement>('.itinerary-node-badge')].map((el) => ({
      compact: el.classList.contains('is-compact'),
      dx: parseFloat(el.style.getPropertyValue('--badge-dx')),
      dy: parseFloat(el.style.getPropertyValue('--badge-dy')),
    }));
  }

  it('is compact when zoomed out and pushes labels on one point apart', () => {
    create();
    vi.spyOn(leaflet, 'latLngToContainerPoint').mockReturnValue(L.point(400, 300));
    vi.spyOn(leaflet, 'getZoom').mockReturnValue(10);
    draw();
    vi.advanceTimersByTime(20);
    const badges = placed();
    expect(badges.map((b) => b.compact)).toEqual([true, true, true]);
    expect([badges[0]!.dx, badges[0]!.dy]).toEqual([0, 0]);
    const anchors = [[20, 21], [20, 21], [20, 18]];
    const boxes = badges.map((b, i) => {
      const l = 400 - anchors[i]![0]! + b.dx - PAD;
      const t = 300 - anchors[i]![1]! + b.dy - PAD;
      return { l, t, r: l + W + PAD * 2, b: t + H + PAD * 2 };
    });
    for (let i = 0; i < boxes.length; i++) {
      for (let j = i + 1; j < boxes.length; j++) {
        const x = Math.max(0, Math.min(boxes[i]!.r, boxes[j]!.r) - Math.max(boxes[i]!.l, boxes[j]!.l));
        const y = Math.max(0, Math.min(boxes[i]!.b, boxes[j]!.b) - Math.max(boxes[i]!.t, boxes[j]!.t));
        expect(x * y, `labels ${i} and ${j}`).toBe(0);
      }
    }
  });

  it('leaves well separated labels where they are when zoomed in', () => {
    create(1600, 900);
    let next = 0;
    vi.spyOn(leaflet, 'latLngToContainerPoint').mockImplementation(() => L.point(100 + (next++ % 3) * 400, 200));
    vi.spyOn(leaflet, 'getZoom').mockReturnValue(13);
    draw(twoLegs(), { fitBounds: false });
    vi.advanceTimersByTime(20);
    expect(placed()).toEqual(Array(3).fill({ compact: false, dx: 0, dy: 0 }));
  });

  it('is compact on a 360 px map and keeps every label inside it', () => {
    create(360, 600);
    const points = [L.point(340, 260), L.point(25, 30), L.point(200, 400)];
    let next = 0;
    vi.spyOn(leaflet, 'latLngToContainerPoint').mockImplementation(() => points[next++ % 3]!);
    vi.spyOn(leaflet, 'getZoom').mockReturnValue(14);
    draw(twoLegs(), { fitBounds: false });
    vi.advanceTimersByTime(20);
    placed().forEach((badge, i) => {
      expect(badge.compact).toBe(true);
      const left = points[i]!.x - 20 + badge.dx;
      expect(left).toBeGreaterThanOrEqual(0);
      expect(left + W).toBeLessThanOrEqual(360);
    });
  });
});

describe('picked points and the visitor', () => {
  it('passes on clicks, pins A and B, replacing the old pin, and marks picking', () => {
    create();
    leaflet.fire('click', { latlng: L.latLng(41.5, 2.4) });
    expect(clicked).toHaveBeenLastCalledWith(41.5, 2.4);
    const pins = () => [...element.querySelectorAll('.plan-pick-pin')].map((p) => p.textContent);
    itineraryMap!.setPickMarker('origin', 41.531, 2.441);
    itineraryMap!.setPickMarker('origin', 41.532, 2.442);
    expect(pins()).toEqual(['A']);
    itineraryMap!.setPickMarker('dest', 41.545, 2.455);
    for (const pin of element.querySelectorAll('.plan-pick-pin')) expect(pin.parentElement!.getAttribute('tabindex')).toBeNull();
    expect(pins()).toEqual(['A', 'B']);
    itineraryMap!.clearPickMarkers();
    expect(pins()).toEqual([]);
    itineraryMap!.setPicking(true);
    expect(element.classList.contains('is-map-picking')).toBe(true);
    itineraryMap!.setPicking(false);
    expect(element.classList.contains('is-map-picking')).toBe(false);
  });

  function position(permission: PermissionState) {
    const getCurrentPosition = vi.fn((ok: PositionCallback) => ok({ coords: { latitude: 41.54, longitude: 2.44, accuracy: 20 } } as GeolocationPosition));
    Object.defineProperty(navigator, 'geolocation', { value: { getCurrentPosition }, configurable: true });
    Object.defineProperty(navigator, 'permissions', { value: { query: async () => ({ state: permission }) }, configurable: true });
    vi.stubGlobal('isSecureContext', true);
    return getCurrentPosition;
  }
  const badge = () => element.querySelector<HTMLElement>('#user-location-badge');
  const ready = async () => { await vi.advanceTimersByTimeAsync(0); };

  it('shows the dot at once only when the position is already allowed', async () => {
    const get = position('granted');
    create();
    await ready();
    expect(get).toHaveBeenCalledTimes(1);
    expect(element.querySelector('.user-location-dot')).not.toBeNull();
    expect(badge()).toBeNull();
  });

  it('otherwise offers a button, which alone asks', async () => {
    const get = position('prompt');
    create();
    await ready();
    expect(get).not.toHaveBeenCalled();
    expect(badge()!.style.display).toBe('flex');
    badge()!.querySelector<HTMLElement>('.user-location-badge-retry')!.click();
    expect(get).toHaveBeenCalledTimes(1);
    expect(badge()!.style.display).toBe('none');
  });

  it('hides the hint while picking and brings it back, unless it was dismissed', async () => {
    position('prompt');
    create();
    await ready();
    itineraryMap!.setPicking(true);
    itineraryMap!.setPicking(true);
    expect(badge()!.style.display).toBe('none');
    itineraryMap!.setPicking(false);
    expect(badge()!.style.display).toBe('flex');
    badge()!.querySelector<HTMLElement>('.user-location-badge-close')!.click();
    expect(sessionStorage.getItem('arribo_loc_hint_dismissed')).toBe('1');
    itineraryMap!.setPicking(true);
    itineraryMap!.setPicking(false);
    expect(badge()!.style.display).toBe('none');
  });
});
