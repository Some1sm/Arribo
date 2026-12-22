/** What the zone picker needs from a map. src/map/ implements it with Leaflet. */
import type { NearbyStop } from '../api/places';

export interface ZoneMap {
  /** Moves marker and circle; `zoom` also recentres the view. */
  setCenter: (lat: number, lon: number, zoom?: number | null) => void;
  zoom: () => number;
  setRadius: (meters: number) => void;
  fitCircle: (padding?: number) => void;
  showStops: (stops: readonly NearbyStop[]) => void;
  invalidateSize: () => void;
  /** The marker was dragged or the map clicked. */
  onPick: (handler: (lat: number, lon: number) => void) => void;
  destroy: () => void;
}

export interface ZoneMapOptions {
  lat: number;
  lon: number;
  radius: number;
}

export type ZoneMapFactory = (element: HTMLElement, options: ZoneMapOptions) => Promise<ZoneMap>;
