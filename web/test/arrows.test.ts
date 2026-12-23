/** The arrows of a route, on a real Leaflet. */
import L from 'leaflet';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ArrowLayer, arrowSpots, arrowStep } from '../src/map/arrows';
import { frameClock, mapElement } from './mapDom';

/** Due south, a point every 200 m or so: from Barcelona's latitude to Málaga's. */
const across = Array.from({ length: 2600 }, (_, i) => [41.4 - i * 0.0018, 1] as [number, number]);

describe('the arrows of a route', () => {
  let map: L.Map;
  beforeEach(() => {
    frameClock();
    map = L.map(mapElement(), { preferCanvas: true, zoomAnimation: false, fadeAnimation: false }).setView([39, 1], 6);
  });
  afterEach(() => {
    map.remove();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });
  const near = (layer: ArrowLayer) => Math.min(...layer.placed.slice(1).map((a, i) => Math.hypot(a.x - layer.placed[i]!.x, a.y - layer.placed[i]!.y)));

  it('stay apart on the screen however long the route, and add no element to the page', () => {
    const before = map.getContainer().querySelectorAll('*').length;
    const layer = new ArrowLayer(across, '#5B2A86').addTo(map);
    for (const zoom of [5, 6, 8, 10, 12]) {
      map.setZoom(zoom, { animate: false });
      expect(near(layer), `zoom ${zoom}`).toBeGreaterThan(35);
      expect(near(layer), `zoom ${zoom}`).toBeLessThan(100);
    }
    map.setZoom(6, { animate: false });
    expect(layer.placed.length).toBeLessThan(25);
    expect(map.getContainer().querySelectorAll('.leaflet-marker-icon')).toHaveLength(0);
    // The canvas of the paths, and nothing per arrow.
    expect(map.getContainer().querySelectorAll('*').length - before).toBeLessThanOrEqual(1);
  });

  it('come no closer than 800 m on the ground', () => {
    expect(arrowSpots(across).length).toBeLessThan((2600 * 200) / 800 + 1);
    expect([arrowStep(41.5, 13), arrowStep(41.5, 17)]).toEqual([1, 1]);
    expect(arrowSpots([[41.5, 2.4], [41.501, 2.4]])).toEqual([]);
  });

  it('are none on a route too short for them', () => {
    const layer = new ArrowLayer([[39, 1], [39.001, 1]], '#000').addTo(map);
    map.setZoom(14, { animate: false });
    expect(layer.placed).toEqual([]);
  });

  it('point the way the route goes, also far out over its bends', () => {
    // A zigzag whose pieces run east and west while the route goes south.
    const bends = across.map(([lat], i) => [lat, 1 + (i % 2 ? 0.004 : 0)] as [number, number]);
    for (const [path, zoom] of [[across, 13], [across, 6], [bends, 6]] as const) {
      map.setView([39, 1], zoom, { animate: false });
      const layer = new ArrowLayer(path, '#000').addTo(map);
      for (const arrow of layer.placed) expect(Math.cos(arrow.angle), `zoom ${zoom}`).toBeLessThan(-0.95);
      layer.remove();
    }
  });
});
