import L from 'leaflet';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { CroppedVehicleLayer, cropTo } from '../src/map/croppedVehicles';
import { unitX, unitY } from '../src/map/networkGeo';
import { halfSize, radiusForZoom, restyle, VehicleLayer, type Dot } from '../src/map/vehicleCanvas';
import { sized, stubCanvas } from './mapStubs';

const style = { square: false, fill: '#f00', fillOpacity: 1, ring: '#fff', dashed: false, label: '1', ink: '#fff', dot: '#0f0', dotRing: '#fff' };
const dot = (lat: number, lon: number): Dot => ({ x: unitX(lon), y: unitY(lat), style, key: '' });

let map: L.Map;
let layer: CroppedVehicleLayer;
const canvas = () => (layer as unknown as { _container: HTMLCanvasElement })._container;
/** Where the canvas is on the screen, in CSS pixels. */
const box = () => {
  const at = map.layerPointToContainerPoint(L.DomUtil.getPosition(canvas()));
  return { x0: at.x, y0: at.y, x1: at.x + parseFloat(canvas().style.width), y1: at.y + parseFloat(canvas().style.height) };
};
const holds = (lat: number, lon: number) => {
  const p = map.latLngToContainerPoint([lat, lon]);
  const half = halfSize(radiusForZoom(map.getZoom()));
  const b = box();
  return b.x0 <= p.x - half && b.y0 <= p.y - half && b.x1 >= p.x + half && b.y1 >= p.y + half;
};

beforeEach(() => {
  stubCanvas();
  map = L.map(sized(), { zoomAnimation: false, fadeAnimation: false }).setView([41.54, 2.44], 13);
  layer = new CroppedVehicleLayer({ padding: 0.15 });
  layer.addTo(map);
});
afterEach(() => {
  map.remove();
  document.body.innerHTML = '';
});

describe('the canvas of the town buses', () => {
  it('is 0x0 with no bus in view', () => {
    layer.draw();
    expect([canvas().width, canvas().height]).toEqual([0, 0]);
    layer.dots = [dot(40, 0)];
    layer.draw();
    expect([canvas().width, canvas().height]).toEqual([0, 0]);
  });

  it('holds every bus whole, also after a drag and a zoom, and no more than them', () => {
    layer.dots = [dot(41.54, 2.44), dot(41.545, 2.45)];
    layer.draw();
    expect(holds(41.54, 2.44) && holds(41.545, 2.45)).toBe(true);
    expect(box().x1 - box().x0).toBeLessThan(300);
    map.panBy([200, -90], { animate: false });
    expect(holds(41.54, 2.44) && holds(41.545, 2.45)).toBe(true);
    map.setView([41.54, 2.44], 15, { animate: false });
    expect(holds(41.54, 2.44)).toBe(true);
  });

  it('is cut at the edge of the padded view, never short of it', () => {
    const edge = map.containerPointToLatLng([-800 * 0.15, 300]);
    layer.dots = [dot(edge.lat, edge.lng), dot(41.54, 2.44)];
    layer.draw();
    expect(box().x0).toBeCloseTo(-120, 0);
  });

  it('keeps its size while a bus glides', () => {
    const sizes = vi.fn();
    layer.dots = [dot(41.54, 2.44)];
    layer.draw();
    Object.defineProperty(canvas(), 'width', { configurable: true, get: () => Number(canvas().getAttribute('width')), set: (v: number) => { sizes(v); canvas().setAttribute('width', String(v)); } });
    const bus = layer.dots[0]!;
    for (let i = 0; i < 60; i++) {
      bus.x += 0.3 / (256 * 2 ** 13);
      layer.draw();
    }
    expect(sizes.mock.calls.length).toBeLessThanOrEqual(1);
  });

  it('is scaled during a zoom like the full canvas it is cut from', () => {
    layer.dots = [dot(41.54, 2.44)];
    layer.draw();
    const full = new VehicleLayer({ padding: 0.15 }).addTo(map);
    const at = (which: unknown) => {
      const it = which as { _updateTransform: (c: L.LatLng, z: number) => void; _container: HTMLCanvasElement };
      it._updateTransform(L.latLng(41.55, 2.43), 14);
      const [, x, y] = /translate3d\((\S+)px, (\S+)px/.exec(it._container.style.transform)!;
      return L.point(Number(x), Number(y));
    };
    const corner = box();
    const inset = L.point(corner.x0, corner.y0).add([800 * 0.15, 600 * 0.15]);
    const difference = at(layer).subtract(at(full));
    expect(difference.x).toBeCloseTo(inset.x * 2, 0);
    expect(difference.y).toBeCloseTo(inset.y * 2, 0);
  });

  it('grows in steps and shrinks only when much too large', () => {
    const first = cropTo({ x0: 0, y0: 0, x1: 0, y1: 0 }, { x0: 70, y0: 70, x1: 100, y1: 100 }, 1000, 800);
    expect(first).toEqual({ x0: 64, y0: 64, x1: 128, y1: 128 });
    const wide = cropTo(first, { x0: 70, y0: 70, x1: 500, y1: 100 }, 1000, 800);
    expect(wide).toEqual({ x0: 64, y0: 64, x1: 512, y1: 128 });
    expect(cropTo(wide, { x0: 70, y0: 70, x1: 300, y1: 100 }, 1000, 800)).toBe(wide);
    expect(cropTo(wide, { x0: 70, y0: 70, x1: 100, y1: 100 }, 1000, 800)).toEqual(first);
  });
});

describe('the sprites of the vehicles', () => {
  it('are shared by lines that look alike until the zoom that writes the line code', () => {
    const drawn = () => (layer as unknown as { sprites: Map<number, Map<string, unknown>> }).sprites.get(radiusForZoom(map.getZoom()))!.size;
    layer.dots = [dot(41.54, 2.44), { ...dot(41.541, 2.441), style: { ...style, label: '2', ink: '#000' } }];
    map.setView([41.54, 2.44], 12, { animate: false });
    layer.draw();
    expect(drawn()).toBe(1);
    map.setView([41.54, 2.44], 13, { animate: false });
    layer.draw();
    expect(drawn()).toBe(2);
    restyle(layer.dots[1]!, { ...style, fill: '#00f' });
    map.setView([41.54, 2.44], 12, { animate: false });
    layer.draw();
    expect(drawn()).toBe(2);
  });
});
