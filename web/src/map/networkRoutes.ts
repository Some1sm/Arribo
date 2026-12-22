/** The routes of every operator, thin and in each line's colour, under the vehicles. */
import type { LatLon } from '../shared/api/line';
import { overlaps, toUnitPath, type UnitBox } from './networkGeo';
import { CanvasLayer } from './vehicleCanvas';

export interface RouteStroke {
  xy: Float64Array;
  box: UnitBox;
  color: string;
  width: number;
  opacity: number;
  dashed: boolean;
  visible: boolean;
}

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

/** Points closer than this to the last one drawn are skipped (pixels). */
const SMOOTH = 1.8;
const DASH = [6, 6];
/** Past the canvas edge by more than any line is wide. */
const EDGE = 8;
const SOLID: number[] = [];

export class RouteLayer extends CanvasLayer {
  strokes: readonly RouteStroke[] = [];

  protected paint(ctx: CanvasRenderingContext2D, scale: number, left: number, top: number, width: number, height: number): void {
    ctx.scale(this.ratio, this.ratio);
    ctx.lineCap = 'round';
    ctx.lineJoin = 'round';
    const view: UnitBox = { minX: left / scale, minY: top / scale, maxX: (left + width) / scale, maxY: (top + height) / scale };
    for (const stroke of this.strokes) {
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
      ctx.globalAlpha = stroke.opacity;
      ctx.lineWidth = stroke.width;
      ctx.strokeStyle = stroke.color;
      ctx.setLineDash(stroke.dashed ? DASH : SOLID);
      ctx.stroke();
    }
    ctx.setLineDash(SOLID);
    ctx.globalAlpha = 1;
  }
}
