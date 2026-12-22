/**
 * The routes of every operator, thin and in each line's colour, under the vehicles. A worker
 * strokes them: around Barcelona they are hundreds, too many for one frame. Until the new picture
 * is there the last one stays, moved and scaled with the map.
 */
import L from 'leaflet';
import type { LatLon } from '../shared/api/line';
import { CanvasLayer } from './vehicleCanvas';
import { toUnitPath } from './networkGeo';
import { paintRoutes, type RouteOrder, type RouteStroke, type RouteView } from './routePaint';

export type { RouteStroke } from './routePaint';

export function routeStroke(path: readonly LatLon[], color: string, style: { width?: number; opacity?: number; dashed?: boolean } = {}): RouteStroke {
  return {
    ...toUnitPath(path),
    color,
    width: style.width ?? 2.5,
    opacity: style.opacity ?? 0.7,
    dashed: style.dashed ?? false,
    visible: false,
  };
}

function startWorker(): Worker | null {
  if (typeof Worker === 'undefined' || typeof OffscreenCanvas === 'undefined' || typeof ImageBitmapRenderingContext === 'undefined') return null;
  try {
    return new Worker(new URL('./routeWorker.ts', import.meta.url), { type: 'module' });
  } catch {
    return null;
  }
}

/** Where a picture belongs: valid while the map keeps this zoom and pixel origin. */
interface Frame {
  bounds: L.Bounds;
  center: L.LatLng;
  zoom: number;
  origin: L.Point;
}

export class RouteLayer extends CanvasLayer {
  /** Give a new array when the routes change; `visible` may change in place. */
  strokes: readonly RouteStroke[] = [];
  private worker: Worker | null = null;
  /** The routes the worker has. */
  private known: readonly RouteStroke[] | null = null;
  /** The picture being painted, and whether the map changed since it was asked for. */
  private asked: Frame | null = null;
  private again = false;

  override _initContainer(): void {
    this.worker = startWorker();
    if (!this.worker) {
      super._initContainer();
      return;
    }
    this.internals._container = document.createElement('canvas');
    this.worker.onmessage = (event: MessageEvent<ImageBitmap>) => this.show(event.data);
    // Its file may be gone after an update of the site: paint on the page instead.
    this.worker.onerror = () => this.withoutWorker();
  }

  override _destroyContainer(): void {
    this.dropWorker();
    super._destroyContainer();
  }

  private dropWorker(): void {
    this.worker?.terminate();
    this.worker = this.known = this.asked = null;
    this.again = false;
  }

  private withoutWorker(): void {
    this.dropWorker();
    const old = this.internals._container;
    super._initContainer();
    const canvas = this.internals._container;
    canvas.className = old.className;
    old.replaceWith(canvas);
    this._update();
  }

  override _update(): void {
    if (!this.worker) {
      super._update();
      return;
    }
    const { _map: map, _bounds: placed } = this.internals;
    if (map._animatingZoom && placed) return;
    // Leaflet scales the canvas from the view it was painted for: only `show` changes that.
    if (!placed) this.place();
    this.ask();
  }

  /** The map jumped to another view: the last picture says nothing about it. */
  _reset(): void {
    if (this.worker) this.internals._container.style.visibility = 'hidden';
    this._update();
    const { _map: map } = this.internals;
    this.internals._updateTransform(map.getCenter(), map.getZoom());
  }

  override draw(): void {
    if (this.worker) this.ask();
    else super.draw();
  }

  private ask(): void {
    const { worker } = this;
    const { _map: map } = this.internals;
    if (!worker || !map || map._animatingZoom) return;
    if (this.asked) {
      this.again = true;
      return;
    }
    const frame = { ...this.measure(), origin: map.getPixelOrigin() };
    this.asked = frame;
    const order = (message: RouteOrder) => worker.postMessage(message);
    if (this.known !== this.strokes) {
      this.known = this.strokes;
      order({ strokes: this.strokes });
    }
    const size = frame.bounds.getSize();
    const view: RouteView = {
      scale: 256 * 2 ** frame.zoom,
      left: frame.origin.x + frame.bounds.min!.x,
      top: frame.origin.y + frame.bounds.min!.y,
      width: size.x,
      height: size.y,
      ratio: L.Browser.retina ? 2 : 1,
    };
    order({ view, visible: Uint8Array.from(this.strokes, (stroke) => (stroke.visible ? 1 : 0)) });
  }

  private show(picture: ImageBitmap): void {
    const { asked: frame, again } = this;
    const { _map: map, _container: canvas } = this.internals;
    this.asked = null;
    this.again = false;
    // Zoomed meanwhile: the end of the zoom asks for its own picture.
    if (frame && !map._animatingZoom && map.getZoom() === frame.zoom && map.getPixelOrigin().equals(frame.origin)) {
      this.place(frame);
      canvas.getContext('bitmaprenderer')?.transferFromImageBitmap(picture);
      canvas.style.visibility = '';
    }
    picture.close();
    if (again) this.ask();
  }

  protected paint(ctx: CanvasRenderingContext2D, scale: number, left: number, top: number, width: number, height: number): void {
    paintRoutes(ctx, this.strokes, { scale, left, top, width, height, ratio: this.ratio });
  }
}
