/** Where buses lose GPS: a circle per spot, the first ones numbered as in the list, and for the selected one where its buses went without it. */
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
  /** The spots to draw, most losses first. */
  cells: readonly GapCell[];
  /** Each names its spot by its position in `all`. */
  gaps: readonly Gap[];
  all: readonly GapCell[];
  /** Per-stop mode has no street segment between loss and recovery. */
  stopMode: boolean;
}

interface Entry {
  cell: GapCell;
  marker: L.CircleMarker;
  /** 0 to 1: its losses against the busiest spot's. */
  share: number;
}

/** As many as the list shows at first. */
const NUMBERED = 5;

const cssVar = (name: string) => getComputedStyle(document.documentElement).getPropertyValue(name).trim();

export function createGapsMap(element: HTMLElement, options: GapsMapOptions) {
  const base = createBaseMap(element, options);
  const { map } = base;
  const spots = L.layerGroup().addTo(map);
  const streets = L.layerGroup().addTo(map);
  let entries: Entry[] = [];
  let source: GapsData | null = null;
  let selected: GapCell | null = null;
  let parts = new Map<number, Array<{ layer: L.Path; opacity: number }>>();

  const style = ({ cell, share }: Entry, on: boolean): L.PathOptions => {
    const colour = cell.recurrent ? '#f43f5e' : '#f59e0b';
    if (!on) return { color: colour, weight: 1.5, opacity: 0.45 + 0.5 * share, fillColor: colour, fillOpacity: 0.18 + 0.5 * share };
    return { color: cssVar('--text-primary') || colour, weight: 3, fillColor: colour, fillOpacity: 0.75 };
  };
  const entryOf = (cell: GapCell) => entries.find((e) => e.cell === cell);

  const build = (data: GapsData) => {
    const busiest = data.cells.reduce((m, c) => Math.max(m, c.count || 0), 1);
    entries = data.cells.map((cell) => {
      const share = (cell.count || 0) / busiest;
      const marker = L.circleMarker([cell.lat, cell.lon], { radius: cell.recurrent ? 4 + 14 * share : 3 + 3 * share });
      const entry = { cell, marker, share };
      marker.setStyle(style(entry, false));
      marker.on('click', (event) => {
        L.DomEvent.stopPropagation(event);
        options.onSelect(cell);
      });
      return entry;
    });
  };

  /** A dashed line per loss of the spot, from where the signal went to where it came back. */
  const drawGaps = (cell: GapCell) => {
    if (!source || source.stopMode) return;
    const at = source.all.indexOf(cell);
    for (const g of source.gaps) {
      if (g.cell !== at || (g.lostLat === g.regainedLat && g.lostLon === g.regainedLon)) continue;
      streets.addLayer(L.polyline([[g.lostLat, g.lostLon], [g.regainedLat, g.regainedLon]], {
        color: '#fbbf24', weight: 2.5, opacity: 0.8, dashArray: '4 6', interactive: false,
      }));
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
      const entry = selected && entryOf(selected);
      if (entry) entry.marker.setStyle(style(entry, true));
    },

    /** Draws the spots and frames them. */
    show(data: GapsData | null) {
      spots.clearLayers();
      clearStreets();
      selected = null;
      source = data;
      entries = [];
      if (!data) return;
      build(data);
      // Smallest first, so the busiest points are drawn on top.
      for (const e of [...entries].reverse()) spots.addLayer(e.marker);
      entries.slice(0, NUMBERED).forEach((e, n) => {
        const icon = L.divIcon({ className: 'gps-gaps-map-rank', html: String(n + 1), iconSize: [20, 20] });
        spots.addLayer(L.marker([e.cell.lat, e.cell.lon], { icon, interactive: false, keyboard: false, zIndexOffset: 100 - n }));
      });
      map.invalidateSize();
      if (entries.length) map.fitBounds(entries.map((e): [number, number] => [e.cell.lat, e.cell.lon]), { padding: [30, 30], maxZoom: 16 });
    },

    select(cell: GapCell | null) {
      clearStreets();
      const before = selected && entryOf(selected);
      if (before) before.marker.setStyle(style(before, false));
      selected = cell;
      const entry = cell && entryOf(cell);
      if (!entry) return;
      entry.marker.setStyle(style(entry, true)).bringToFront();
      drawGaps(entry.cell);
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
