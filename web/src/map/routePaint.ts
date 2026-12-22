/** Strokes the routes on a canvas. Runs in the background worker, or on the page without one. */
import { overlaps, type UnitBox } from './networkGeo';

export interface RouteStroke {
  xy: Float64Array;
  box: UnitBox;
  color: string;
  width: number;
  opacity: number;
  dashed: boolean;
  bus: boolean;
  visible: boolean;
}

/** What the canvas shows: a point is at (unit * scale - left, unit * scale - top), in CSS pixels. */
export interface RouteView {
  scale: number;
  left: number;
  top: number;
  width: number;
  height: number;
  /** Device pixels per CSS pixel. */
  ratio: number;
  /** Bus routes thin and faint, so that they do not cover the trains and the map. */
  thinBuses: boolean;
}

/** To the worker: new routes, or a picture to paint with the routes it has. */
export type RouteOrder =
  | { strokes: readonly RouteStroke[] }
  | { view: RouteView; visible: Uint8Array };

/** Points closer than this to the last one drawn are skipped (pixels). */
const SMOOTH = 1.8;
const DASH = [6, 6];
/** Past the canvas edge by more than any line is wide. */
const EDGE = 8;
const SOLID: number[] = [];
const THIN = { width: 0.4, opacity: 0.75 };

export function paintRoutes(ctx: CanvasRenderingContext2D | OffscreenCanvasRenderingContext2D, strokes: readonly RouteStroke[], to: RouteView): void {
  const { scale, left, top, width, height, ratio, thinBuses } = to;
  ctx.setTransform(ratio, 0, 0, ratio, 0, 0);
  ctx.lineCap = 'round';
  ctx.lineJoin = 'round';
  const view: UnitBox = { minX: left / scale, minY: top / scale, maxX: (left + width) / scale, maxY: (top + height) / scale };
  for (const stroke of strokes) {
    if (!stroke.visible || !overlaps(stroke.box, view)) continue;
    const xy = stroke.xy;
    ctx.beginPath();
    // Only what is near the canvas goes into the path: dashing and stroking a line that
    // runs thousands of pixels outside costs as much as drawing it.
    let px = xy[0]! * scale - left;
    let py = xy[1]! * scale - top;
    let pen = false;
    for (let i = 2; i < xy.length; i += 2) {
      const x = xy[i]! * scale - left;
      const y = xy[i + 1]! * scale - top;
      if (i < xy.length - 2 && (x - px) ** 2 + (y - py) ** 2 < SMOOTH * SMOOTH) continue;
      const outside = (x < -EDGE && px < -EDGE) || (y < -EDGE && py < -EDGE)
        || (x > width + EDGE && px > width + EDGE) || (y > height + EDGE && py > height + EDGE);
      if (outside) pen = false;
      else {
        if (!pen) ctx.moveTo(px, py);
        ctx.lineTo(x, y);
        pen = true;
      }
      px = x;
      py = y;
    }
    const thin = thinBuses && stroke.bus;
    ctx.globalAlpha = stroke.opacity * (thin ? THIN.opacity : 1);
    ctx.lineWidth = stroke.width * (thin ? THIN.width : 1);
    ctx.strokeStyle = stroke.color;
    ctx.setLineDash(stroke.dashed ? DASH : SOLID);
    ctx.stroke();
  }
  ctx.setLineDash(SOLID);
  ctx.globalAlpha = 1;
}
