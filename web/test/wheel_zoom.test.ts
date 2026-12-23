/** The wheel of every map, on a real Leaflet. */
import { readdirSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import L from 'leaflet';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createBaseMap, type BaseMap } from '../src/map/base';
import { VehicleLayer } from '../src/map/vehicleCanvas';
import { followWheel, restLevel, wheelLevels } from '../src/map/wheelZoom';
import { frameClock, mapElement } from './mapDom';

const wheel = (deltaY: number, extra: Partial<WheelEventInit> = {}) => new WheelEvent('wheel', { deltaY, clientX: 100, clientY: 80, bubbles: true, cancelable: true, ...extra });

describe('the wheel', () => {
  it('asks for a level per notch, whatever the unit', () => {
    expect(wheelLevels(wheel(-120))).toBe(1);
    expect(wheelLevels(wheel(3, { deltaMode: 1 }))).toBe(-1);
    expect(wheelLevels(wheel(-6, { deltaMode: 1 })), 'Firefox on Linux: six lines a notch').toBe(1);
    expect(wheelLevels(wheel(-0.75, { deltaMode: 1 })), 'a wheel with fine steps').toBe(0.25);
    expect(wheelLevels(wheel(-5000))).toBe(2);
    expect(wheelLevels(wheel(-3, { ctrlKey: true })), 'a pinch on a trackpad').toBeCloseTo(0.1);
  });

  it('asks for the unit before the distance, so that Firefox answers in lines', () => {
    const read: string[] = [];
    const event = new Proxy(wheel(-3), {
      get(target, key: 'deltaY' | 'deltaMode' | 'ctrlKey') {
        read.push(key);
        return key === 'deltaMode' && read[0] === 'deltaMode' ? 1 : target[key];
      },
    });
    expect(wheelLevels(event)).toBe(1);
  });

  it('ends on a whole level, and a clear turn always counts', () => {
    expect([restLevel(13, 13.83), restLevel(13, 13.3), restLevel(13, 12.7), restLevel(13, 13.05), restLevel(13, 15.6)]).toEqual([14, 14, 12, 13, 16]);
  });
});

describe('a map that follows the wheel', () => {
  let map: L.Map;
  let stop: () => void;
  let clock: ReturnType<typeof frameClock>;
  const turn = (deltaY: number) => {
    const event = wheel(deltaY);
    map.getContainer().dispatchEvent(event);
    return event;
  };

  beforeEach(() => {
    clock = frameClock();
    map = L.map(mapElement(), { scrollWheelZoom: false, minZoom: 5, maxZoom: 18 }).setView([41.5, 2.4], 13);
    stop = followWheel(map);
  });
  afterEach(() => {
    stop();
    map.remove();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it('moves on the next frame, keeps the place under the pointer and rests on a whole level', () => {
    const under = map.containerPointToLatLng([100, 80]);
    const ends = vi.fn();
    map.on('zoomend', ends);
    expect(turn(-120).defaultPrevented).toBe(true);
    clock.run(1);
    expect(map.getZoom()).toBeGreaterThan(13);
    expect(map.getZoom()).toBeLessThan(14);
    clock.run(60);
    expect(map.getZoom()).toBe(14);
    expect(ends).toHaveBeenCalledTimes(1);
    const now = map.latLngToContainerPoint(under);
    expect(Math.abs(now.x - 100) + Math.abs(now.y - 80)).toBeLessThan(2);
  });

  it('reaches a whole level within 135 ms of a notch, and within 85 ms of the last of several', () => {
    for (const notches of [1, 3]) {
      const from = map.getZoom();
      for (let i = 0; i < notches; i++) {
        turn(-120);
        clock.run(notches > 1 ? 5 : 8);
      }
      expect(map.getZoom(), `${notches} notches`).toBe(from + notches);
      clock.run(60);
    }
  });

  it('counts the notches that come while it is moving', () => {
    for (let i = 0; i < 3; i++) {
      turn(120);
      clock.run(4);
    }
    clock.run(60);
    expect(map.getZoom()).toBe(10);
  });

  it('stays within the zoom levels of the map, and leaves the map to a view set meanwhile', () => {
    map.setZoom(18, { animate: false });
    turn(-120);
    clock.run(60);
    expect(map.getZoom()).toBe(18);
    turn(120);
    clock.run(2);
    map.setView([41.6, 2.5], 12, { animate: false });
    clock.run(60);
    expect(map.getZoom()).toBe(12);
    expect(map.getCenter().lat).toBeCloseTo(41.6, 2);
  });
});

describe('every map of the site', () => {
  let base: BaseMap;
  let clock: ReturnType<typeof frameClock>;
  const turn = () => {
    const event = wheel(-120);
    base.map.getContainer().dispatchEvent(event);
    return event;
  };

  beforeEach(() => {
    clock = frameClock();
    base = createBaseMap(mapElement(), { theme: 'light', center: [41.5, 2.4], zoom: 13 });
  });
  afterEach(() => {
    base.destroy();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it('is made by createBaseMap, so none is left with the wheel of Leaflet', () => {
    const dir = resolve(import.meta.dirname, '../src/map');
    const own = readdirSync(dir).filter((file) => /L\.map\(|scrollWheelZoom/.test(readFileSync(resolve(dir, file), 'utf8')));
    expect(own.sort()).toEqual(['base.ts', 'wheelZoom.ts']);
    expect(base.map.scrollWheelZoom.enabled()).toBe(false);
  });

  it('reacts on the next frame, and leaves the wheel to the page while switched off', () => {
    base.setWheelZoom(false);
    expect(turn().defaultPrevented).toBe(false);
    clock.run(5);
    expect(base.map.getZoom()).toBe(13);
    base.setWheelZoom(true);
    base.setWheelZoom(true);
    expect(turn().defaultPrevented).toBe(true);
    clock.run(1);
    expect(base.map.getZoom()).toBeGreaterThan(13);
    clock.run(60);
    expect(base.map.getZoom(), 'one notch counts once').toBe(14);
  });

  it('asks for the tiles of one notch at once, and lays out no level that is only passed', () => {
    const src = Object.getOwnPropertyDescriptor(HTMLImageElement.prototype, 'src')!;
    const asked: number[] = [];
    vi.spyOn(HTMLImageElement.prototype, 'src', 'set').mockImplementation(function (this: HTMLImageElement, url: string) {
      asked.push(Number(/\/(\d+)\/\d+\/\d+/.exec(url)?.[1]));
      src.set!.call(this, url);
    });
    const laidOut = () => [...new Set([...base.map.getContainer().querySelectorAll<HTMLImageElement>('.leaflet-tile')].map((i) => /\/(\d+)\/\d+\/\d+/.exec(i.src)?.[1]))];
    turn();
    clock.run(4);
    expect(new Set(asked)).toEqual(new Set([14]));
    expect(laidOut()).toEqual(['13']);
    turn();
    turn();
    const passed = new Set<string | undefined>();
    while (clock.pending) {
      clock.run(1);
      laidOut().forEach((level) => passed.add(level));
    }
    expect(base.map.getZoom()).toBe(16);
    expect([...passed]).toContain('16');
    expect(passed.has('14') || passed.has('15'), 'a level on the way').toBe(false);
  });

  it('leaves the other zooms of Leaflet as they were', () => {
    let tiles!: L.TileLayer;
    base.map.eachLayer((layer) => { if (layer instanceof L.TileLayer) tiles = layer; });
    turn();
    expect(tiles.options.updateWhenZooming).toBe(false);
    clock.run(60);
    expect(tiles.options.updateWhenZooming).toBe(true);
    turn();
    base.map.setView([41.6, 2.5], 12, { animate: false });
    expect(tiles.options.updateWhenZooming, 'moved by something else meanwhile').toBe(true);
  });

  it('does not repaint the vehicles over the picture that is being scaled', () => {
    const layer = new VehicleLayer();
    layer.addTo(base.map);
    const paint = vi.spyOn(layer as unknown as { paint: () => void }, 'paint');
    layer.draw();
    expect(paint).toHaveBeenCalledTimes(1);
    turn();
    clock.run(2);
    layer.draw();
    expect(paint, 'mid-zoom').toHaveBeenCalledTimes(1);
    clock.run(60);
    expect(paint, 'at rest').toHaveBeenCalledTimes(2);
  });
});
