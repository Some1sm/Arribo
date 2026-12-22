/** The area the trackable operators cover, from the operator list the home page keeps. */
import type { Operator } from './api/lines';

export const OPERATORS_CACHE_KEY = 'arribo_operators_cache';

export interface ServiceArea {
  center: [number, number];
  zoom: number;
  bounds: [[number, number], [number, number]];
  contains: (lat: number, lon: number) => boolean;
}

export function serviceArea(): ServiceArea | null {
  let ops: unknown;
  try { ops = JSON.parse(window.localStorage.getItem(OPERATORS_CACHE_KEY) || 'null'); } catch { ops = null; }
  if (!Array.isArray(ops)) return null;
  const trackable = (ops as Array<Operator | null>).filter((o): o is Operator => Boolean(o) && o!.trackable !== false);
  const boxes = trackable
    .map((o) => o.bounds)
    .filter((b): b is NonNullable<typeof b> => !!b && [b.minLat, b.maxLat, b.minLon, b.maxLon].every(Number.isFinite));
  if (!boxes.length) return null;
  const box = {
    minLat: Math.min(...boxes.map((b) => b.minLat)),
    maxLat: Math.max(...boxes.map((b) => b.maxLat)),
    minLon: Math.min(...boxes.map((b) => b.minLon)),
    maxLon: Math.max(...boxes.map((b) => b.maxLon)),
  };
  const only = trackable.length === 1 ? trackable[0]! : null;
  const single = only?.center && only.center.every(Number.isFinite) ? only : null;
  return {
    center: single?.center ?? [(box.minLat + box.maxLat) / 2, (box.minLon + box.maxLon) / 2],
    zoom: single && typeof single.zoom === 'number' && Number.isFinite(single.zoom) ? single.zoom : 9,
    bounds: [[box.minLat, box.minLon], [box.maxLat, box.maxLon]],
    contains: (lat, lon) => boxes.some((b) => lat >= b.minLat && lat <= b.maxLat && lon >= b.minLon && lon <= b.maxLon),
  };
}
