/** Where buses lose GPS: a circle per spot, a dashed line per loss and the streets driven without it. */
import 'leaflet/dist/leaflet.css';
import L from 'leaflet';
import type { Gap, GapCell, GapPath } from '../shared/api/gaps';
import { createBaseMap, type MapTheme } from './base';

export interface GapsMapOptions {
  theme: MapTheme;
  center: [number, number];
  zoom: number;
  /** A circle was clicked, or the background (null). */
  onSelect: (cell: GapCell | null) => void;
}

export interface GapsData {
  cells: readonly GapCell[];
  gaps: readonly Gap[];
  /** Per-stop mode has no street segment between loss and recovery. */
  stopMode: boolean;
}

interface Entry {
  cell: GapCell;
  marker: L.CircleMarker;
  lines: L.Polyline[];
}

const cssVar = (name: string) => getComputedStyle(document.documentElement).getPropertyValue(name).trim();

export function createGapsMap(element: HTMLElement, options: GapsMapOptions) {
  const base = createBaseMap(element, options);
  const { map } = base;
  const spots = L.layerGroup().addTo(map);
  const streets = L.layerGroup().addTo(map);
  let entries: Entry[] = [];
  let orphans: L.Polyline[] = [];
  let source: GapsData | null = null;
  let selected: GapCell | null = null;
  let parts = new Map<number, Array<{ layer: L.Path; opacity: number }>>();

  const style = (cell: GapCell, on: boolean): L.PathOptions => {
    const colour = cell.recurrent ? '#f43f5e' : '#f59e0b';
    if (!on) return { color: colour, weight: 2, fillColor: colour, fillOpacity: cell.recurrent ? 0.5 : 0.28 };
    return { color: cssVar('--text-primary') || colour, weight: 3, fillColor: colour, fillOpacity: 0.75 };
  };
  const entryOf = (cell: GapCell) => entries.find((e) => e.cell === cell);

  const build = (data: GapsData) => {
    source = data;
    entries = data.cells.map((cell) => {
      const marker = L.circleMarker([cell.lat, cell.lon], { radius: Math.min(26, 6 + 4 * Math.sqrt(cell.count)), ...style(cell, false) });
      marker.on('click', (event) => {
        L.DomEvent.stopPropagation(event);
        options.onSelect(cell);
      });
      return { cell, marker, lines: [] };
    });
    orphans = [];
    if (data.stopMode) return;
    for (const g of data.gaps) {
      if (g.lostLat === g.regainedLat && g.lostLon === g.regainedLon) continue;
      const line = L.polyline([[g.lostLat, g.lostLon], [g.regainedLat, g.regainedLon]], {
        color: '#fbbf24', weight: 2.5, opacity: 0.7, dashArray: '4 6', interactive: false,
      });
      const at = typeof g.cell === 'number' ? entries[g.cell] : undefined;
      if (at) at.lines.push(line);
      else orphans.push(line);
    }
  };

  const clearStreets = () => {
    streets.clearLayers();
    parts = new Map();
  };

  map.on('click', () => options.onSelect(null));

  return {
    setTheme(theme: MapTheme) {
      base.setTheme(theme);
      if (selected) entryOf(selected)?.marker.setStyle(style(selected, true));
    },

    /** Draws the spots with at least `min` losses; `fit` frames them. */
    show(data: GapsData | null, min: number, fit: boolean) {
      spots.clearLayers();
      clearStreets();
      selected = null;
      if (!data) {
        entries = [];
        source = null;
        return;
      }
      if (data !== source) build(data);
      const shown = entries.filter((e) => min <= 1 || e.cell.count >= min);
      if (min <= 1) for (const line of orphans) spots.addLayer(line);
      for (const e of shown) for (const line of e.lines) spots.addLayer(line);
      // Smallest first, so the busiest points are drawn on top.
      for (let i = shown.length - 1; i >= 0; i--) {
        shown[i]!.marker.setStyle(style(shown[i]!.cell, false));
        spots.addLayer(shown[i]!.marker);
      }
      map.invalidateSize();
      if (fit && shown.length) map.fitBounds(shown.map((e): [number, number] => [e.cell.lat, e.cell.lon]), { padding: [30, 30], maxZoom: 16 });
    },

    select(cell: GapCell | null) {
      clearStreets();
      if (selected) entryOf(selected)?.marker.setStyle(style(selected, false));
      selected = cell;
      if (cell) entryOf(cell)?.marker.setStyle(style(cell, true)).bringToFront();
    },

    focus(cell: GapCell) {
      const entry = entryOf(cell);
      if (entry) map.setView(entry.marker.getLatLng(), 16, { animate: false });
    },

    /** The streets of the selected spot's losses, one stripe width per line so shared streets show all. */
    drawPaths(cell: GapCell, paths: ReadonlyArray<GapPath & { path: Array<[number, number]> }>) {
      clearStreets();
      const casing = cssVar('--bg-surface') || '#12131a';
      const colourOf = (code: string) => {
        const n = /^L([1-8])$/.exec(code || '');
        return (n && cssVar(`--line-${n[1]}`)) || cssVar('--status-estimated') || '#f59e0b';
      };
      const byLine = new Map<string, typeof paths[number][]>();
      for (const p of paths) byLine.set(p.lineCode, [...(byLine.get(p.lineCode) ?? []), p]);
      const order = [...byLine.keys()].sort((a, b) => byLine.get(b)!.length - byLine.get(a)!.length);
      const widthOf = (code: string) => [8, 4, 2][Math.min(2, order.indexOf(code))]!;
      const line = { lineCap: 'round', lineJoin: 'round', interactive: false } as const;
      const add = (id: number, layer: L.Path, opacity: number) => {
        streets.addLayer(layer);
        parts.set(id, [...(parts.get(id) ?? []), { layer, opacity }]);
      };
      for (const p of paths) add(p.id, L.polyline(p.path, { ...line, color: casing, weight: widthOf(p.lineCode) + 4, opacity: 0.9 }), 0.9);
      for (const code of order) {
        for (const p of byLine.get(code)!) add(p.id, L.polyline(p.path, { ...line, color: colourOf(code), weight: widthOf(code), opacity: 0.95 }), 0.95);
      }
      // Where each bus's GPS came back.
      for (const p of paths) {
        const end = p.path[p.path.length - 1];
        if (end) add(p.id, L.circleMarker(end, { radius: 5, color: casing, weight: 2, fillColor: colourOf(p.lineCode), fillOpacity: 1, interactive: false }), 1);
      }
      const points: Array<[number, number]> = [];
      if (Number.isFinite(cell.lat) && Number.isFinite(cell.lon)) points.push([cell.lat, cell.lon]);
      for (const p of paths) points.push(...p.path);
      if (!points.length) return;
      const bounds = L.latLngBounds(points);
      // Not animated: the detail keeps growing the map, and an animation would end centred in the new height, off screen.
      if (!map.getBounds().contains(bounds)) map.fitBounds(bounds, { padding: [40, 40], maxZoom: 17, animate: false });
    },

    /** Shows one loss's street and fades the others; null shows them all. */
    highlight(id: number | null) {
      for (const [pid, layers] of parts) {
        const on = id === null || pid === id;
        for (const { layer, opacity } of layers) {
          layer.setStyle(layer instanceof L.CircleMarker ? { opacity: on ? 1 : 0.12, fillOpacity: on ? 1 : 0.12 } : { opacity: on ? opacity : 0.12 });
        }
      }
      if (id !== null) for (const { layer } of parts.get(id) ?? []) layer.bringToFront();
    },

    destroy: base.destroy,
  };
}

export type GapsMap = ReturnType<typeof createGapsMap>;
