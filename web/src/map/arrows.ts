/**
 * The arrows that say which way a route goes. They are painted on the canvas of the paths, as far apart as the
 * screen needs: a line across Spain has hundreds of kilometres in one view, and an element with a shadow every
 * 800 m made the map slow and hid the line under a black band.
 */
import L from 'leaflet';
import { contrastInk } from '../shared/colors';
import { distanceM } from './vehicleMarkers';

type Point = readonly [number, number];

/** Metres between two arrows at the closest. */
const SPACING_M = 800;
/** Pixels between two arrows at the closest. */
const SPACING_PX = 40;
/** From the middle of an arrow to its outline. */
const REACH = 8;

/** A piece of the path that can carry an arrow, about every 800 m. */
export function arrowSpots(path: readonly Point[]): Array<[Point, Point]> {
  const spots: Array<[Point, Point]> = [];
  let walked = 0;
  for (let i = 0; i + 1 < path.length; i++) {
    const from = path[i]!;
    const to = path[i + 1]!;
    walked += distanceM(from[0], from[1], to[0], to[1]);
    if (walked < SPACING_M) continue;
    walked = 0;
    spots.push([from, to]);
  }
  return spots;
}

/** Every how many spots, `metres` apart, there is an arrow. Doubling keeps the arrows of a zoom level where they were on the next. */
export function arrowStep(lat: number, zoom: number, metres = SPACING_M): number {
  const metresPerPixel = (40_075_016 * Math.cos((lat * Math.PI) / 180)) / (256 * 2 ** zoom);
  return 2 ** Math.max(0, Math.ceil(Math.log2((SPACING_PX * metresPerPixel) / metres)));
}

export interface PlacedArrow {
  x: number;
  y: number;
  /** Radians, clockwise from up. */
  angle: number;
}

interface PathInternals {
  _map: L.Map;
  _pxBounds?: L.Bounds;
  _renderer: { _drawing?: boolean; _ctx: CanvasRenderingContext2D; _bounds?: L.Bounds };
}

export class ArrowLayer extends L.Path {
  private readonly spots: Array<[Point, Point]>;
  /** Between two spots on average: a path with few points has them far apart. */
  private readonly metres: number;
  private readonly outline: string;
  /** In layer pixels of the zoom level the map is at. */
  placed: PlacedArrow[] = [];

  constructor(path: readonly Point[], color: string) {
    super();
    L.setOptions(this, { color, interactive: false });
    this.outline = contrastInk(color);
    this.spots = arrowSpots(path);
    let length = 0;
    for (let i = 1; i < path.length; i++) length += distanceM(path[i - 1]![0], path[i - 1]![1], path[i]![0], path[i]![1]);
    this.metres = Math.max(SPACING_M, length / Math.max(1, this.spots.length));
  }

  private get inner(): PathInternals { return this as unknown as PathInternals; }

  _project(): void {
    const map = this.inner._map;
    this.placed = [];
    const bounds = L.bounds([]);
    if (this.spots.length) {
      const step = arrowStep(this.spots[0]![0][0], map.getZoom(), this.metres);
      const at = ([a, b]: [Point, Point]) => map.latLngToLayerPoint([(a[0] + b[0]) / 2, (a[1] + b[1]) / 2]);
      const last = this.spots.length - 1;
      // From the middle of the first gap, so that a short route has its arrow inside.
      for (let i = step >> 1; i <= last; i += step) {
        const spot = this.spots[i]!;
        const place = at(spot);
        // Far out, a bend of a few metres says nothing: the arrow follows the road around it.
        const side = step >> 1;
        let from = side ? at(this.spots[Math.max(0, i - side)]!) : map.latLngToLayerPoint([spot[0][0], spot[0][1]]);
        let to = side ? at(this.spots[Math.min(last, i + side)]!) : map.latLngToLayerPoint([spot[1][0], spot[1][1]]);
        if (side && from.distanceTo(to) < 4) [from, to] = [map.latLngToLayerPoint([spot[0][0], spot[0][1]]), map.latLngToLayerPoint([spot[1][0], spot[1][1]])];
        this.placed.push({ x: place.x, y: place.y, angle: Math.atan2(to.x - from.x, from.y - to.y) });
        bounds.extend(place);
      }
    }
    this.inner._pxBounds = this.placed.length ? L.bounds(bounds.min!.subtract([REACH, REACH]), bounds.max!.add([REACH, REACH])) : undefined;
  }

  _update(): void {
    if (this.inner._map) this._updatePath();
  }

  _updatePath(): void {
    const { _drawing: drawing, _ctx: ctx, _bounds: view } = this.inner._renderer;
    if (!drawing) return;
    ctx.save();
    ctx.fillStyle = this.options.color!;
    ctx.strokeStyle = this.outline;
    ctx.lineWidth = 2;
    ctx.lineJoin = 'round';
    ctx.globalAlpha = 1;
    ctx.setLineDash?.([]);
    for (const { x, y, angle } of this.placed) {
      if (view && (x < view.min!.x - REACH || x > view.max!.x + REACH || y < view.min!.y - REACH || y > view.max!.y + REACH)) continue;
      const up = [Math.sin(angle), -Math.cos(angle)] as const;
      const side = [Math.cos(angle), Math.sin(angle)] as const;
      ctx.beginPath();
      ctx.moveTo(x + up[0] * 5.5, y + up[1] * 5.5);
      ctx.lineTo(x - up[0] * 4 + side[0] * 5, y - up[1] * 4 + side[1] * 5);
      ctx.lineTo(x - up[0] * 4 - side[0] * 5, y - up[1] * 4 - side[1] * 5);
      ctx.closePath();
      ctx.stroke();
      ctx.fill();
    }
    ctx.restore();
  }
}
