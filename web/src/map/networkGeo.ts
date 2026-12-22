/**
 * The geometry of the network map. Positions are kept as web mercator "unit" coordinates
 * (0..1, the world at zoom 0 divided by 256), so that projecting at any zoom is one
 * multiplication and draws nothing new into memory.
 */
import type { LatLon } from '../shared/api/line';

export const unitX = (lon: number): number => lon / 360 + 0.5;

export function unitY(lat: number): number {
  const clamped = Math.max(-85.05112878, Math.min(85.05112878, lat));
  const sin = Math.sin((clamped * Math.PI) / 180);
  return 0.5 - Math.log((1 + sin) / (1 - sin)) / (4 * Math.PI);
}

export interface UnitBox {
  minX: number;
  minY: number;
  maxX: number;
  maxY: number;
}

export function emptyBox(): UnitBox {
  return { minX: Infinity, minY: Infinity, maxX: -Infinity, maxY: -Infinity };
}

export function extend(box: UnitBox, other: UnitBox): void {
  if (other.minX < box.minX) box.minX = other.minX;
  if (other.minY < box.minY) box.minY = other.minY;
  if (other.maxX > box.maxX) box.maxX = other.maxX;
  if (other.maxY > box.maxY) box.maxY = other.maxY;
}

export const overlaps = (a: UnitBox, b: UnitBox): boolean =>
  a.maxX >= b.minX && a.minX <= b.maxX && a.maxY >= b.minY && a.minY <= b.maxY;

/** A path as [x0, y0, x1, y1, ...] in unit coordinates, with its box. */
export function toUnitPath(points: readonly LatLon[]): { xy: Float64Array; box: UnitBox } {
  const xy = new Float64Array(points.length * 2);
  const box = emptyBox();
  for (let i = 0; i < points.length; i++) {
    const x = unitX(points[i]![1]);
    const y = unitY(points[i]![0]);
    xy[i * 2] = x;
    xy[i * 2 + 1] = y;
    if (x < box.minX) box.minX = x;
    if (x > box.maxX) box.maxX = x;
    if (y < box.minY) box.minY = y;
    if (y > box.maxY) box.maxY = y;
  }
  return { xy, box };
}

/** Whether some segment of the path enters the box (Liang-Barsky, no allocations). */
export function pathCrosses(xy: Float64Array, view: UnitBox): boolean {
  const { minX, minY, maxX, maxY } = view;
  for (let i = 0; i < xy.length; i += 2) {
    const x = xy[i]!;
    const y = xy[i + 1]!;
    if (x >= minX && x <= maxX && y >= minY && y <= maxY) return true;
    if (i === 0) continue;
    const px = xy[i - 2]!;
    const py = xy[i - 1]!;
    const dx = x - px;
    const dy = y - py;
    let t0 = 0;
    let t1 = 1;
    let inside = true;
    for (let edge = 0; edge < 4 && inside; edge++) {
      const p = edge === 0 ? -dx : edge === 1 ? dx : edge === 2 ? -dy : dy;
      const q = edge === 0 ? px - minX : edge === 1 ? maxX - px : edge === 2 ? py - minY : maxY - py;
      if (p === 0) {
        inside = q >= 0;
        continue;
      }
      const r = q / p;
      if (p < 0) {
        if (r > t1) inside = false;
        else if (r > t0) t0 = r;
      } else if (r < t0) inside = false;
      else if (r < t1) t1 = r;
    }
    if (inside) return true;
  }
  return false;
}

/** Distance from (x, y) to the path, in unit coordinates. */
export function distanceToPath(xy: Float64Array, x: number, y: number): number {
  let best = Infinity;
  for (let i = 2; i < xy.length; i += 2) {
    const ax = xy[i - 2]!;
    const ay = xy[i - 1]!;
    const dx = xy[i]! - ax;
    const dy = xy[i + 1]! - ay;
    const length = dx * dx + dy * dy;
    const t = length > 0 ? Math.max(0, Math.min(1, ((x - ax) * dx + (y - ay) * dy) / length)) : 0;
    const d = (x - ax - t * dx) ** 2 + (y - ay - t * dy) ** 2;
    if (d < best) best = d;
  }
  return Math.sqrt(best);
}

/** Google encoded polyline, precision 1e5, as [[lat, lon], ...]. */
export function decodePolyline(text: unknown): LatLon[] {
  if (typeof text !== 'string' || !text) return [];
  const points: LatLon[] = [];
  let index = 0;
  let lat = 0;
  let lon = 0;
  const next = () => {
    let byte: number;
    let shift = 0;
    let result = 0;
    do {
      byte = text.charCodeAt(index++) - 63;
      result |= (byte & 0x1f) << shift;
      shift += 5;
    } while (byte >= 0x20 && index < text.length);
    return result & 1 ? ~(result >> 1) : result >> 1;
  };
  while (index < text.length) {
    lat += next();
    lon += next();
    points.push([lat / 1e5, lon / 1e5]);
  }
  return points;
}

/** [[lat, lon]] from pairs or {lat, lon} objects; zero is a coordinate. */
export function normalizeCoords(coords: unknown): LatLon[] {
  if (!Array.isArray(coords)) return [];
  const out: LatLon[] = [];
  for (const p of coords as unknown[]) {
    if (!p) continue;
    const pair = Array.isArray(p) ? (p as unknown[]) : [(p as { lat?: unknown }).lat, (p as { lon?: unknown }).lon];
    const lat = Number(pair[0]);
    const lon = Number(pair[1]);
    if (Number.isFinite(lat) && Number.isFinite(lon)) out.push([lat, lon]);
  }
  return out;
}

export interface Snapped {
  lat: number;
  lon: number;
  index: number;
  bearing: number;
  distanceMeters: number;
}

/** 0 = north, 90 = east. */
export function bearingBetween(lat1: number, lon1: number, lat2: number, lon2: number): number {
  const rad = Math.PI / 180;
  const y = Math.sin((lon2 - lon1) * rad) * Math.cos(lat2 * rad);
  const x = Math.cos(lat1 * rad) * Math.sin(lat2 * rad) - Math.sin(lat1 * rad) * Math.cos(lat2 * rad) * Math.cos((lon2 - lon1) * rad);
  return Math.round(((Math.atan2(y, x) / rad) + 360) % 360);
}

/**
 * The closest point of a route. `hint` is the segment of the last answer: on a long route only
 * the segments around it are searched, and followed as far as the bus has gone.
 */
export function snapToPath(lat: number, lon: number, path: readonly LatLon[], hint = -1): Snapped {
  if (path.length === 0) return { lat, lon, index: 0, bearing: 0, distanceMeters: 0 };
  if (path.length === 1) return { lat: path[0]![0], lon: path[0]![1], index: 0, bearing: 0, distanceMeters: 0 };
  const cos = Math.cos((lat * Math.PI) / 180) || 0.75;
  let bestIndex = 0;
  let bestLat = 0;
  let bestLon = 0;
  let bestSq = Infinity;
  const scan = (start: number, end: number) => {
    bestSq = Infinity;
    for (let i = start; i <= end; i++) {
      const [y1, x1] = path[i]!;
      const [y2, x2] = path[i + 1]!;
      const dx = x2 - x1;
      const dy = y2 - y1;
      const length = dx * dx + dy * dy;
      const t = length > 0 ? Math.max(0, Math.min(1, ((lon - x1) * dx + (lat - y1) * dy) / length)) : 0;
      const sq = (lat - y1 - t * dy) ** 2 + ((lon - x1 - t * dx) * cos) ** 2;
      if (sq < bestSq) {
        bestSq = sq;
        bestIndex = i;
        bestLat = y1 + t * dy;
        bestLon = x1 + t * dx;
      }
    }
  };
  const meters = () => Math.sqrt(bestSq) * 111320;
  const last = path.length - 2;
  if (hint >= 0 && hint <= last && path.length > 60) {
    let lo = Math.max(0, hint - 15);
    let hi = Math.min(last, hint + 30);
    scan(lo, hi);
    // Best match on the window's edge: the bus is past it (30 segments can be under 50 m), so follow it.
    while ((bestIndex === lo && lo > 0) || (bestIndex === hi && hi < last)) {
      if (bestIndex === lo) lo = Math.max(0, lo - 45);
      else hi = Math.min(last, hi + 45);
      scan(lo, hi);
    }
    // Any other match must not be clearly beaten by the rest of the route.
    if (meters() >= 15) {
      const local = { index: bestIndex, lat: bestLat, lon: bestLon, sq: bestSq };
      const localMeters = meters();
      scan(0, last);
      if (localMeters < 60 && localMeters - meters() < 15) ({ index: bestIndex, lat: bestLat, lon: bestLon, sq: bestSq } = local);
    }
  } else {
    scan(0, last);
  }
  const a = path[bestIndex]!;
  const b = path[bestIndex + 1]!;
  return { lat: bestLat, lon: bestLon, index: bestIndex, bearing: bearingBetween(a[0], a[1], b[0], b[1]), distanceMeters: meters() };
}
