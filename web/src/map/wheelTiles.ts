/**
 * The tiles while the wheel zooms. Leaflet would load and lay out every level on the way, and most of them
 * are gone before anybody sees them. Here the level of the first notch is asked for at once, and only what
 * stays on the screen becomes part of the page.
 */
import L from 'leaflet';

/** What Leaflet's own zoom loads the tiles with. */
interface GridInternals {
  _tileZoom?: number;
  _setView: (center: L.LatLng, zoom: number, noPrune: boolean, noUpdate: boolean) => void;
  _isValidTile: (coords: L.Coords) => boolean;
}

export interface WheelTiles {
  /** The wheel moves the map: no level is loaded until asked for. */
  begin: () => void;
  /** Fetches the pictures of a view the map is on its way to, without laying them out. */
  aim: (center: L.LatLng, zoom: number) => void;
  /** Lays out the tiles of a view. */
  draw: (center: L.LatLng, zoom: number) => void;
  end: () => void;
}

export function wheelTiles(map: L.Map, layer: L.TileLayer): WheelTiles {
  const inner = layer as unknown as GridInternals;

  function aim(center: L.LatLng, zoom: number): void {
    const middle = map.project(center, zoom);
    const half = map.getSize().divideBy(2);
    const size = layer.getTileSize();
    const from = middle.subtract(half).unscaleBy(size).floor();
    const to = middle.add(half).unscaleBy(size).floor();
    const before = inner._tileZoom;
    // The address of a tile is that of the layer's level, whatever its coordinates say.
    inner._tileZoom = zoom;
    for (let y = from.y; y <= to.y; y++) {
      for (let x = from.x; x <= to.x; x++) {
        const coords = Object.assign(L.point(x, y), { z: zoom }) as L.Coords;
        if (inner._isValidTile(coords)) new Image().src = layer.getTileUrl(coords);
      }
    }
    inner._tileZoom = before;
  }

  return {
    begin() { layer.options.updateWhenZooming = false; },
    aim,
    draw(center, zoom) { inner._setView(center, zoom, true, false); },
    end() { layer.options.updateWhenZooming = true; },
  };
}
