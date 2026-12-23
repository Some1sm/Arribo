/**
 * A vehicle canvas only as large as what it shows. The town has a few buses on a canvas of its
 * own, and one of the size of the screen would be megabytes of pixels for them. With none in
 * view it is 0x0. What is painted is the same as on a full canvas.
 */
import L from 'leaflet';
import { halfSize, radiusForZoom, VehicleLayer } from './vehicleCanvas';

/** The sides move in steps of this many CSS pixels, so that a gliding bus seldom resizes it. */
const STEP = 64;

export interface Area {
  x0: number;
  y0: number;
  x1: number;
  y1: number;
}

const NONE: Area = { x0: 0, y0: 0, x1: 0, y1: 0 };
const area = (a: Area) => (a.x1 - a.x0) * (a.y1 - a.y0);

/** The canvas for what `need`s showing: the one there is, if it holds it and is not much larger. */
export function cropTo(now: Area, need: Area, width: number, height: number): Area {
  if (need.x1 <= need.x0 || need.y1 <= need.y0) return NONE;
  const next = {
    x0: Math.floor(need.x0 / STEP) * STEP,
    y0: Math.floor(need.y0 / STEP) * STEP,
    x1: Math.min(width, Math.ceil(need.x1 / STEP) * STEP),
    y1: Math.min(height, Math.ceil(need.y1 / STEP) * STEP),
  };
  const holds = now.x0 <= need.x0 && now.y0 <= need.y0 && now.x1 >= need.x1 && now.y1 >= need.y1;
  return holds && now.x1 <= width && now.y1 <= height && area(now) <= 2 * area(next) ? now : next;
}

export class CroppedVehicleLayer extends VehicleLayer {
  /** The part of the padded view the canvas covers. */
  private crop: Area = NONE;

  /** Only the view: `draw` sizes and places the canvas. */
  protected override place({ bounds, center, zoom } = this.measure()): void {
    Object.assign(this.internals, { _bounds: bounds, _center: center, _zoom: zoom });
    this.ratio = L.Browser.retina ? 2 : 1;
  }

  override draw(): void {
    const ctx = this.context;
    const { _map: map, _bounds: bounds, _container: canvas, _zoom: zoom } = this.internals;
    // While zooming, by animation or by pinching, the old picture is being scaled.
    if (!ctx || !map || !bounds || map._animatingZoom || map.getZoom() !== zoom) return;
    const origin = map.getPixelOrigin();
    const scale = 256 * 2 ** zoom;
    const left = origin.x + bounds.min!.x;
    const top = origin.y + bounds.min!.y;
    const size = bounds.getSize();
    this.crop = cropTo(this.crop, this.extent(scale, left, top, size.x, size.y), size.x, size.y);
    const { x0, y0, x1, y1 } = this.crop;
    L.DomUtil.setPosition(canvas, bounds.min!.add([x0, y0]));
    const width = x1 - x0;
    const height = y1 - y0;
    // Setting the size clears the bitmap; only do it when it changes.
    if (canvas.width !== this.ratio * width || canvas.height !== this.ratio * height) {
      canvas.width = this.ratio * width;
      canvas.height = this.ratio * height;
      canvas.style.width = `${width}px`;
      canvas.style.height = `${height}px`;
    }
    ctx.setTransform(1, 0, 0, 1, 0, 0);
    ctx.clearRect(0, 0, canvas.width, canvas.height);
    if (width) this.paint(ctx, scale, left + x0, top + y0, width, height);
  }

  /** What the dots cover of a canvas of the whole padded view. */
  private extent(scale: number, left: number, top: number, width: number, height: number): Area {
    const half = halfSize(radiusForZoom(this.internals._zoom));
    let x0 = width;
    let y0 = height;
    let x1 = 0;
    let y1 = 0;
    for (const dot of this.dots) {
      const x = dot.x * scale - left;
      const y = dot.y * scale - top;
      if (x <= -half || y <= -half || x >= width + half || y >= height + half) continue;
      x0 = Math.min(x0, Math.max(0, Math.floor(x - half)));
      y0 = Math.min(y0, Math.max(0, Math.floor(y - half)));
      x1 = Math.max(x1, Math.min(width, Math.ceil(x + half) + 1));
      y1 = Math.max(y1, Math.min(height, Math.ceil(y + half) + 1));
    }
    return { x0, y0, x1, y1 };
  }

  /** Leaflet's own, which takes the canvas to start at the corner of the padded view. */
  _updateTransform(center: L.LatLng, zoom: number): void {
    const { _map: map, _center, _zoom, _container: canvas } = this.internals;
    const scale = map.getZoomScale(zoom, _zoom);
    const newOrigin = (map as unknown as { _getNewPixelOrigin: (c: L.LatLng, z: number) => L.Point })._getNewPixelOrigin(center, zoom);
    const offset = map.getSize().multiplyBy(0.5 + (this.options.padding ?? 0)).multiplyBy(-scale)
      .add(map.project(_center, zoom))
      .subtract(newOrigin)
      .add(L.point(this.crop.x0, this.crop.y0).multiplyBy(scale));
    if (L.Browser.any3d) L.DomUtil.setTransform(canvas, offset, scale);
    else L.DomUtil.setPosition(canvas, offset);
  }
}
