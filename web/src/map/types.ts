/** What the pages ask of the maps. The implementations import Leaflet; this file must not. */
import type { DirectionShape, LatLon, LineStop, Vehicle } from '../shared/api/line';
import type { CatalogLine, Operator } from '../shared/api/lines';
import type { MapTheme } from './base';

/** A line as the line map draws it. */
export interface LineOnMap {
  lineId: string;
  /** '0', '1' or 'both'. */
  direction: string;
  code: string;
  color: string;
  secondaryColor: string;
  stops: readonly LineStop[];
  path: readonly LatLon[];
  secondaryStops: readonly LineStop[] | null;
  secondaryPath: readonly LatLon[] | null;
  directions: readonly DirectionShape[];
  /** Null when the server says nothing about where the path comes from. */
  geometry: { estimated: boolean; source: string } | null;
  targetStopId: string;
}

export interface TrafficSegment {
  [field: string]: unknown;
}

export interface LineMapHandlers {
  onStop: (stop: LineStop) => void;
  /** A vehicle was pressed; `card` is its popup markup, shown as a dialog by the page. */
  onVehicle: (vehicle: Vehicle, card: string) => void;
}

/** The map of the line view. One instance lives while the page does. */
export interface LineMap {
  /** Draws route and stops. The same route again only moves the target stop's style. */
  showLine: (line: LineOnMap, options: { fit: boolean }) => void;
  /** Adds, moves (gliding along the path) and removes markers. */
  setVehicles: (vehicles: readonly Vehicle[]) => void;
  /** Highlights a vehicle; `pan` also brings it into view, at `at` when it has no marker yet. */
  selectVehicle: (id: string | null, options?: { pan?: boolean; at?: { lat: number; lon: number } | null; popup?: boolean }) => void;
  showTrail: (points: ReadonlyArray<{ lat: number; lon: number }>, color: string) => void;
  clearTrail: () => void;
  focusStop: (lat: number, lon: number, stopId?: string | null) => void;
  fitRoute: () => void;
  setTraffic: (segments: readonly TrafficSegment[] | null) => void;
  /** Removes route, stops, vehicles and trail. */
  clear: () => void;
  setTheme: (theme: MapTheme) => void;
  refreshSize: () => void;
  destroy: () => void;
}

export type LineMapFactory = (element: HTMLElement, options: { theme: MapTheme; handlers: LineMapHandlers }) => LineMap;

/** What the visitor picked in the map's own filter dialog (kept in a cookie). */
export interface NetworkFilter {
  modes: readonly string[];
  operators: readonly string[];
  lines: readonly string[];
}

export interface NetworkCounts {
  live: number;
  estimated: number;
  trains: number;
}

/** The map of the whole network on the landing page. */
export interface NetworkMap {
  setCatalog: (lines: readonly CatalogLine[], operators: readonly Operator[]) => void;
  /** The filter chips of the landing page: `all`, `mode:rail`, `op:fgc`, or one line's ref. */
  setLineFilter: (filter: string) => void;
  setUserFilter: (filter: NetworkFilter) => void;
  /** A snapshot of the live stream: measured buses only, on top of what the last refresh drew. */
  applySnapshot: (vehicles: readonly Vehicle[]) => void;
  counts: () => NetworkCounts;
  setTheme: (theme: MapTheme) => void;
  setWheelZoom: (on: boolean) => void;
  refreshSize: () => void;
  /** Stops timers, requests and animation (tab hidden, map off screen, line open); `resume` refreshes at once. */
  pause: () => void;
  resume: () => void;
  destroy: () => void;
}
