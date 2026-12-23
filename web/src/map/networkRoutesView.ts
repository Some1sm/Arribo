/** What the routes and vehicles in view are: the legend, and the lines under a click. */
import type L from 'leaflet';
import type { Fleet } from './networkFleet';
import { distanceToPath, overlaps, pathCrosses, unitX, unitY, type UnitBox } from './networkGeo';
import type { RouteStroke } from './networkRoutes';
import type { RouteHit } from './popupNetwork';
import type { LegendItem } from './types';

/** Most lines the legend lists one by one; beyond, one entry per operator. */
export const LEGEND_MAX = 16;
/** A click this close to a route (pixels) is a click on it. */
const ROUTE_REACH = 11;

export interface TownRoute {
  code: string;
  color: string;
  name: string;
  strokes: RouteStroke[];
}

export interface OtherRoute {
  agencyId: string;
  code: string;
  mode: string;
  lineRef: string;
  stroke: RouteStroke;
}

interface Drawn {
  fleet: Fleet;
  leaflet: L.Map;
  townRoutes: ReadonlyMap<string, TownRoute>;
  otherRoutes: readonly OtherRoute[];
}

export function buildLegend(map: Drawn, view: UnitBox, operators: ReadonlyMap<string, string>): LegendItem[] {
  const entries: Array<{ group: string; code: string; color: string }> = [];
  const seen = new Set<string>();
  const push = (group: string, code: string, color: string, ref?: string) => {
    const key = ref || `${group}:${code}`;
    if (!seen.has(key)) {
      seen.add(key);
      entries.push({ group, code, color });
    }
  };
  const inside = (x: number, y: number) => x >= view.minX && x <= view.maxX && y >= view.minY && y <= view.maxY;
  for (const route of map.townRoutes.values()) {
    if (route.strokes.some((s) => s.visible && overlaps(s.box, view) && pathCrosses(s.xy, view))) push('mataro', route.code, route.color);
  }
  // Buses in view count also while their routes are hidden (zoomed out).
  for (const dot of map.fleet.town.values()) {
    if (dot.visible && inside(dot.x, dot.y)) push('mataro', dot.line, dot.style.fill);
  }
  const zoom = map.leaflet.getZoom();
  for (const route of map.otherRoutes) {
    const { stroke } = route;
    if (!stroke.visible || !overlaps(stroke.box, view)) continue;
    // Close in, a box can cover the view while the path does not enter it.
    if (zoom >= 12 && entries.length <= LEGEND_MAX && !pathCrosses(stroke.xy, view)) continue;
    push(route.agencyId, route.code, stroke.color, route.lineRef);
  }
  for (const dot of map.fleet.trains.values()) {
    const { agencyId, lineCode } = dot.data;
    if (dot.visible && agencyId && lineCode && inside(dot.x, dot.y)) push(agencyId, lineCode, dot.color, dot.lineRef || `${agencyId}:${lineCode}`);
  }
  for (const dot of map.fleet.regional.values()) {
    const { agencyId, lineCode, lineRef } = dot.data;
    if (dot.visible && agencyId && lineCode && inside(dot.x, dot.y)) push(agencyId, lineCode, dot.color, lineRef || `${agencyId}:${lineCode}`);
  }
  if (entries.length <= LEGEND_MAX) return entries.map((e) => ({ color: e.color, text: e.code }));
  const groups = new Map<string, { color: string; n: number }>();
  for (const entry of entries) {
    const group = groups.get(entry.group);
    if (group) group.n++;
    else groups.set(entry.group, { color: entry.color, n: 1 });
  }
  return [...groups].map(([id, g]) => ({ color: g.color, text: `${operators.get(id) || id} · ${g.n}` }));
}

/**
 * Up to six visible lines under a point, the nearest first. `busesLast` while the buses are
 * drawn thin: dozens can pass there, and the train line on top is the one that was meant.
 */
export function routeHits(map: Drawn, at: L.LatLng, zoom: number, busesLast = false): RouteHit[] {
  const x = unitX(at.lng);
  const y = unitY(at.lat);
  const reach = ROUTE_REACH / (256 * 2 ** zoom);
  const near: UnitBox = { minX: x - reach, minY: y - reach, maxX: x + reach, maxY: y + reach };
  const distance = (s: RouteStroke) => (s.visible && overlaps(s.box, near) ? distanceToPath(s.xy, x, y) : Infinity);
  const hits: Array<RouteHit & { distance: number; bus: boolean }> = [];
  for (const route of map.townRoutes.values()) {
    const d = Math.min(...route.strokes.map(distance));
    if (d <= reach) {
      hits.push({ distance: d, bus: true, code: route.code, name: route.name || route.code, agency: 'Mataró Bus', color: route.color, openLine: route.code, openRailLine: null });
    }
  }
  const seen = new Set<string>();
  for (const route of map.otherRoutes) {
    const d = distance(route.stroke);
    if (d > reach || seen.has(route.lineRef)) continue;
    seen.add(route.lineRef);
    const meta = map.fleet.meta.get(route.lineRef) ?? map.fleet.meta.get(`${route.agencyId}:${route.code}`);
    hits.push({
      distance: d,
      bus: route.stroke.bus,
      code: meta?.code || route.code,
      name: meta?.name || route.code,
      agency: meta?.agency || route.agencyId,
      ended: meta?.ended,
      color: meta?.color || route.stroke.color,
      openLine: null,
      openRailLine: meta && !meta.openable ? null : meta?.lineRef || route.lineRef,
    });
  }
  return hits.sort((a, b) => (busesLast ? Number(a.bus) - Number(b.bus) : 0) || a.distance - b.distance).slice(0, 6);
}
