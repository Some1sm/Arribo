import L from 'leaflet';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { RouteLayer, routeStroke, type RouteStroke } from '../src/map/networkRoutes';
import type { RouteOrder, RouteView } from '../src/map/routePaint';
import { sized, stubCanvas } from './mapStubs';

const strokes = (): RouteStroke[] => [
  Object.assign(routeStroke([[41.3, 2.0], [41.5, 2.3]], '#ff0000'), { visible: true }),
  routeStroke([[41.4, 2.0], [41.6, 2.3]], '#00ff00'),
];

class FakeWorker {
  static last: FakeWorker;
  orders: RouteOrder[] = [];
  onmessage: ((event: { data: unknown }) => void) | null = null;
  onerror: (() => void) | null = null;
  terminate = vi.fn();
  constructor() { FakeWorker.last = this; }
  postMessage(order: RouteOrder) { this.orders.push(order); }
  get views(): Array<{ view: RouteView; visible: Uint8Array }> {
    return this.orders.filter((o): o is { view: RouteView; visible: Uint8Array } => 'view' in o);
  }
  finish() {
    const picture = { close: vi.fn() };
    this.onmessage!({ data: picture });
    return picture;
  }
}

let map: L.Map;
let layer: RouteLayer;
const transfer = vi.fn();
const canvas = () => (layer as unknown as { _container: HTMLCanvasElement })._container;

function open(): FakeWorker {
  map = L.map(sized(), { zoomAnimation: false, fadeAnimation: false }).setView([41.4, 2.15], 12);
  layer = new RouteLayer({ padding: 0.15 });
  layer.strokes = strokes();
  layer.addTo(map);
  return FakeWorker.last;
}

beforeEach(() => {
  transfer.mockClear();
  stubCanvas();
  const flat = document.createElement('canvas').getContext('2d');
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockImplementation(((kind: string) => {
    return kind === 'bitmaprenderer' ? { transferFromImageBitmap: transfer } : flat;
  }) as never);
  vi.stubGlobal('Worker', FakeWorker);
  vi.stubGlobal('OffscreenCanvas', class {});
  vi.stubGlobal('ImageBitmapRenderingContext', class {});
});
afterEach(() => {
  map.remove();
  document.body.innerHTML = '';
});

describe('the routes are stroked by a worker', () => {
  it('gets the routes once, then only what to paint', () => {
    const worker = open();
    expect('strokes' in worker.orders[0]! && worker.orders[0].strokes).toHaveLength(2);
    expect([...worker.views[0]!.visible]).toEqual([1, 0]);
    worker.finish();
    expect(transfer).toHaveBeenCalledTimes(1);
    layer.strokes[1]!.visible = true;
    layer.draw();
    expect([...worker.views[1]!.visible]).toEqual([1, 1]);
    expect(worker.orders.filter((o) => 'strokes' in o)).toHaveLength(1);
    layer.strokes = strokes();
    worker.finish();
    layer.draw();
    expect(worker.orders.filter((o) => 'strokes' in o)).toHaveLength(2);
  });

  it('asks for one picture at a time, and once more for all that changed meanwhile', () => {
    const worker = open();
    layer.draw();
    layer.draw();
    layer.draw();
    expect(worker.views).toHaveLength(1);
    worker.finish();
    expect(worker.views).toHaveLength(2);
    worker.finish();
    expect(worker.views).toHaveLength(2);
  });

  it('leaves the last picture in place until the one of the new view is there', () => {
    const worker = open();
    worker.finish();
    const before = L.DomUtil.getPosition(canvas());
    map.panBy([80, 30], { animate: false });
    expect(L.DomUtil.getPosition(canvas())).toEqual(before);
    worker.finish();
    const after = L.DomUtil.getPosition(canvas());
    expect([after.x - before.x, after.y - before.y]).toEqual([80, 30]);
    expect(worker.views[1]!.view.left - worker.views[0]!.view.left).toBe(80);
  });

  it('never shows a picture of another zoom, and hides the old one when the map jumps', () => {
    const worker = open();
    worker.finish();
    map.setView([41.4, 2.15], 14, { animate: false });
    expect(canvas().style.visibility).toBe('hidden');
    // Jumps again before the picture of zoom 14 is there.
    map.setView([41.4, 2.15], 10, { animate: false });
    transfer.mockClear();
    const late = worker.finish();
    expect(transfer).not.toHaveBeenCalled();
    expect(late.close).toHaveBeenCalled();
    worker.finish();
    expect(transfer).toHaveBeenCalledTimes(1);
    expect(canvas().style.visibility).toBe('');
    expect(worker.views.at(-1)!.view.scale).toBe(256 * 2 ** 10);
  });

  it('paints on the page when the worker cannot load, and stops it with the map', () => {
    const worker = open();
    const old = canvas();
    const paint = vi.spyOn(layer as unknown as { paint: () => void }, 'paint');
    worker.onerror!();
    expect(worker.terminate).toHaveBeenCalled();
    expect(canvas()).not.toBe(old);
    expect(canvas().isConnected && !old.isConnected).toBe(true);
    expect(canvas().className).toBe(old.className);
    expect(paint).toHaveBeenCalled();

    map.remove();
    const second = open();
    layer.remove();
    expect(second.terminate).toHaveBeenCalled();
  });
});
