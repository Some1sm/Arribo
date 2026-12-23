/**
 * One canvas for thousands of vehicles. A vehicle is a small record, not a map layer: its
 * look is drawn once into a sprite and copied to where it is. Only vehicles on the canvas are
 * copied, and nothing runs while nothing changes.
 */
import L from 'leaflet';

/** How a vehicle looks. Change it with `restyle`, which drops the cached sprite. */
export interface DotStyle {
  /** A train, metro or tram is a rounded square. */
  square: boolean;
  fill: string;
  fillOpacity: number;
  ring: string;
  dashed: boolean;
  /** The line code, written from zoom 13. */
  label: string;
  ink: string;
  /** The status dot: live, estimated or stale. */
  dot: string;
  dotRing: string;
}

export interface Dot {
  /** Mercator unit coordinates, see networkGeo.ts. */
  x: number;
  y: number;
  style: DotStyle;
  /** Cache of `spriteKey`; empty after a change of style. */
  key: string;
  /** The same for the sizes without a label, where lines that look alike share one sprite. */
  plain?: string;
}

export function restyle(dot: Dot, style: DotStyle): void {
  dot.style = style;
  dot.key = dot.plain = '';
}

export function radiusForZoom(zoom: number): number {
  if (zoom <= 10) return 5;
  if (zoom <= 12) return 6.5;
  return zoom === 13 ? 9 : 11;
}

/** A click or the pointer counts this far outside the circle. */
export const HIT_TOLERANCE = 6;

/** The smallest circle with the line code in it: from zoom 13. */
const LABEL_RADIUS = 9;

function spriteKey(s: DotStyle, labelled: boolean): string {
  const text = labelled ? `${s.label}|${s.ink}` : '';
  return `${s.square ? 1 : 0}|${s.fill}|${s.fillOpacity}|${s.ring}|${s.dashed ? 1 : 0}|${text}|${s.dot}|${s.dotRing}`;
}

/** Half the side of a sprite, in CSS pixels. */
export const halfSize = (radius: number) => Math.ceil(radius + 5);

export function drawDot(ctx: CanvasRenderingContext2D, style: DotStyle, radius: number, cx: number, cy: number): void {
  const r = Math.max(Math.round(radius), 1);
  ctx.beginPath();
  if (style.square && r >= 5) {
    const side = r * 1.9;
    const x = cx - side / 2;
    const y = cy - side / 2;
    const corner = Math.max(2, Math.round(r * 0.45));
    if (ctx.roundRect) ctx.roundRect(x, y, side, side, corner);
    else {
      ctx.moveTo(x + corner, y);
      ctx.arcTo(x + side, y, x + side, y + side, corner);
      ctx.arcTo(x + side, y + side, x, y + side, corner);
      ctx.arcTo(x, y + side, x, y, corner);
      ctx.arcTo(x, y, x + side, y, corner);
      ctx.closePath();
    }
  } else ctx.arc(cx, cy, r, 0, Math.PI * 2);
  ctx.globalAlpha = style.fillOpacity;
  ctx.fillStyle = style.fill;
  ctx.fill();
  ctx.globalAlpha = 0.95;
  ctx.lineWidth = 2;
  ctx.lineCap = 'round';
  ctx.lineJoin = 'round';
  ctx.strokeStyle = style.ring;
  ctx.setLineDash(style.dashed ? [3, 3] : []);
  ctx.stroke();
  ctx.setLineDash([]);
  ctx.globalAlpha = 1;
  if (r >= LABEL_RADIUS && style.label) {
    const text = style.label.slice(0, 4);
    ctx.textAlign = 'center';
    ctx.textBaseline = 'middle';
    ctx.font = `700 ${text.length >= 4 ? 7 : 8.5}px system-ui,-apple-system,sans-serif`;
    ctx.fillStyle = style.ink;
    ctx.fillText(text, cx, cy + 0.5);
  }
  if (r >= 6 && style.dot) {
    ctx.beginPath();
    ctx.arc(cx + r * 0.68, cy + r * 0.68, r >= 9 ? 3.2 : 2.3, 0, Math.PI * 2);
    ctx.fillStyle = style.dot;
    ctx.fill();
    ctx.lineWidth = 1.2;
    ctx.strokeStyle = style.dotRing;
    ctx.stroke();
  }
}

export interface RendererInternals {
  _map: L.Map & { _animatingZoom?: boolean };
  _container: HTMLCanvasElement;
  _bounds?: L.Bounds;
  _center: L.LatLng;
  _zoom: number;
  _updateTransform: (center: L.LatLng, zoom: number) => void;
}

/**
 * The frame of a canvas layer: Leaflet moves and scales it while the map is dragged or zoomed,
 * and `paint` runs once the move ends. `paint` gets the canvas in layer coordinates.
 */
export abstract class CanvasLayer extends L.Renderer {
  private frame = 0;
  protected context: CanvasRenderingContext2D | null = null;
  protected ratio = 1;

  protected get internals(): RendererInternals {
    return this as unknown as RendererInternals;
  }

  _initContainer(): void {
    const canvas = document.createElement('canvas');
    this.internals._container = canvas;
    this.context = canvas.getContext('2d');
  }

  _destroyContainer(): void {
    if (this.frame) cancelAnimationFrame(this.frame);
    this.frame = 0;
    this.context = null;
    this.internals._container.remove();
  }

  /** The view of the map now, with the padding. */
  protected measure(): { bounds: L.Bounds; center: L.LatLng; zoom: number } {
    const { _map: map } = this.internals;
    const pad = this.options.padding ?? 0;
    const size = map.getSize();
    const min = map.containerPointToLayerPoint(size.multiplyBy(-pad)).round();
    return { bounds: L.bounds(min, min.add(size.multiplyBy(1 + pad * 2)).round()), center: map.getCenter(), zoom: map.getZoom() };
  }

  /** Puts the canvas where the view is, for a picture of that view. */
  protected place({ bounds, center, zoom } = this.measure()): void {
    Object.assign(this.internals, { _bounds: bounds, _center: center, _zoom: zoom });
    const { _container: canvas } = this.internals;
    const size = bounds.getSize();
    const ratio = L.Browser.retina ? 2 : 1;
    this.ratio = ratio;
    L.DomUtil.setPosition(canvas, bounds.min!);
    // Setting the size clears the bitmap; only do it when it changes.
    if (canvas.width !== ratio * size.x || canvas.height !== ratio * size.y) {
      canvas.width = ratio * size.x;
      canvas.height = ratio * size.y;
      canvas.style.width = `${size.x}px`;
      canvas.style.height = `${size.y}px`;
    }
  }

  _update(): void {
    const { _map: map, _bounds: previous } = this.internals;
    if (map._animatingZoom && previous) return;
    this.place();
    this.draw();
    this.fire('update');
  }

  /** Repaints in the next frame; several calls paint once. */
  requestDraw(): void {
    if (this.frame) return;
    this.frame = requestAnimationFrame(() => {
      this.frame = 0;
      this.draw();
    });
  }

  draw(): void {
    const ctx = this.context;
    const { _map: map, _bounds: bounds, _container: canvas } = this.internals;
    // While zooming, by animation, wheel or pinch, the old picture is being scaled: `_update` repaints at the end.
    if (!ctx || !map || !bounds || map._animatingZoom || map.getZoom() !== this.internals._zoom) return;
    ctx.setTransform(1, 0, 0, 1, 0, 0);
    ctx.clearRect(0, 0, canvas.width, canvas.height);
    const origin = map.getPixelOrigin();
    const scale = 256 * 2 ** this.internals._zoom;
    this.paint(ctx, scale, origin.x + bounds.min!.x, origin.y + bounds.min!.y, canvas.width / this.ratio, canvas.height / this.ratio);
  }

  /** A point is at (unit * scale - left, unit * scale - top), in CSS pixels of the canvas. */
  protected abstract paint(ctx: CanvasRenderingContext2D, scale: number, left: number, top: number, width: number, height: number): void;
}

export class VehicleLayer extends CanvasLayer {
  /** Painted in this order: the last one is on top. */
  dots: readonly Dot[] = [];
  private sprites = new Map<number, Map<string, HTMLCanvasElement>>();

  private sprite(dot: Dot, radius: number): HTMLCanvasElement {
    const labelled = radius >= LABEL_RADIUS;
    const key = labelled ? (dot.key ||= spriteKey(dot.style, true)) : (dot.plain ||= spriteKey(dot.style, false));
    // Every size is kept: zooming in and out again draws no sprite twice.
    let sized = this.sprites.get(radius);
    if (!sized) this.sprites.set(radius, (sized = new Map()));
    let sprite = sized.get(key);
    if (!sprite) {
      // Bounded: lines times states is a few hundred; past that start again.
      if (sized.size > 1500) sized.clear();
      const half = halfSize(radius);
      sprite = document.createElement('canvas');
      sprite.width = sprite.height = half * 2 * this.ratio;
      const ctx = sprite.getContext('2d');
      if (ctx) {
        ctx.scale(this.ratio, this.ratio);
        drawDot(ctx, dot.style, radius, half, half);
      }
      sized.set(key, sprite);
    }
    return sprite;
  }

  protected paint(ctx: CanvasRenderingContext2D, scale: number, left: number, top: number, width: number, height: number): void {
    const radius = radiusForZoom((this as unknown as RendererInternals)._zoom);
    const half = halfSize(radius);
    const ratio = this.ratio;
    const dots = this.dots;
    for (let i = 0; i < dots.length; i++) {
      const dot = dots[i]!;
      const x = dot.x * scale - left;
      const y = dot.y * scale - top;
      if (x < -half || y < -half || x > width + half || y > height + half) continue;
      // Whole device pixels, so that the copy is as sharp as a direct drawing.
      ctx.drawImage(this.sprite(dot, radius), Math.round((x - half) * ratio), Math.round((y - half) * ratio));
    }
  }

  /** The dot nearest to a mercator point, within its circle and the tolerance. */
  hit(x: number, y: number, zoom: number): Dot | null {
    const reach = (radiusForZoom(zoom) + HIT_TOLERANCE) / (256 * 2 ** zoom);
    let best: Dot | null = null;
    let bestDistance = reach * reach;
    for (let i = this.dots.length - 1; i >= 0; i--) {
      const dot = this.dots[i]!;
      const d = (dot.x - x) ** 2 + (dot.y - y) ** 2;
      if (d < bestDistance || (best === null && d === bestDistance)) {
        best = dot;
        bestDistance = d;
      }
    }
    return best;
  }
}
