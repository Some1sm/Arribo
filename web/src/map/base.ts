/**
 * What every map shares: a Leaflet map with the CARTO tiles of the current theme that follows
 * the size of its element. Pages load the map modules with a dynamic import; `leaflet.css` is
 * imported in the page's `main.ts`, before `base.css`, because the app's rules override it.
 */
import L from 'leaflet';
import { tileLayerUrl } from '../shared/tiles';
import { wheelTiles } from './wheelTiles';
import { followWheel } from './wheelZoom';

export type MapTheme = 'light' | 'dark';

export interface BaseMap {
  readonly map: L.Map;
  /** Swaps the tiles only: nothing else on the map depends on the theme. */
  setTheme: (theme: MapTheme) => void;
  /** Whether the wheel zooms the map (it does at first). */
  setWheelZoom: (on: boolean) => void;
  destroy: () => void;
}

const ATTRIBUTION = '&copy; <a href="https://carto.com/">CARTO</a> &copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a>';

export interface BaseMapOptions extends Omit<L.MapOptions, 'scrollWheelZoom'> {
  theme: MapTheme;
  center: [number, number];
  zoom: number;
  /** Loads tiles while a mouse drags the map, not only when it rests. */
  tilesWhileDragging?: boolean;
}

export function createBaseMap(element: HTMLElement, options: BaseMapOptions): BaseMap {
  const { theme, center, zoom, tilesWhileDragging, ...rest } = options;
  // Canvas for the vectors: thousands of vehicles and long routes would be too many elements.
  const map = L.map(element, { preferCanvas: true, ...rest, scrollWheelZoom: false }).setView(center, zoom);
  let current = theme;
  const tiles = L.tileLayer(tileLayerUrl(theme), {
    attribution: ATTRIBUTION,
    subdomains: 'abcd',
    maxZoom: 19,
    keepBuffer: 2,
    updateWhenIdle: !tilesWhileDragging || L.Browser.mobile,
    updateInterval: 150,
  }).addTo(map);
  const onTheWay = wheelTiles(map, tiles);
  let stopWheel: (() => void) | null = followWheel(map, onTheWay);

  const observer = new ResizeObserver((entries) => {
    if (entries.some((e) => e.contentRect.width > 0 && e.contentRect.height > 0)) {
      map.invalidateSize({ pan: false, debounceMoveend: true });
    }
  });
  observer.observe(element);

  return {
    map,
    setTheme(next) {
      if (next === current) return;
      current = next;
      tiles.setUrl(tileLayerUrl(next));
    },
    setWheelZoom(on) {
      if (on === Boolean(stopWheel)) return;
      stopWheel?.();
      stopWheel = on ? followWheel(map, onTheWay) : null;
    },
    destroy() {
      stopWheel?.();
      observer.disconnect();
      map.remove();
    },
  };
}
