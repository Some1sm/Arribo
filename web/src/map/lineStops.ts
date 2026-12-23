/** The route of the line map: stops, the path of one or both directions, and their arrows. */
import L from 'leaflet';
import type { LatLon, LineStop } from '../shared/api/line';
import { stopId } from '../shared/api/line';
import { contrastInk, safeCssColor } from '../shared/colors';
import { parseCoordPair } from '../shared/coords';
import { t } from '../shared/i18n/runtime';
import { esc } from '../shared/text';
import type { LineOnMap } from './types';
import { bearingDeg, distanceM } from './vehicleMarkers';

interface StopEntry {
  marker: L.Marker;
  stop: LineStop;
  id: string;
  seq: number;
  cancelled: boolean;
  secondary: boolean;
  color: string;
}

/**
 * A marker that stays where it is on the map. Leaflet moves every marker with `translate3d`, which gives each one
 * a graphics layer of its own; a line with a hundred stops and arrows had a hundred to put together on every frame.
 */
const StillMarker = L.Marker.extend({
  _setPos(this: { _icon?: HTMLElement; _zIndex: number; options: L.MarkerOptions; _resetZIndex: () => void }, pos: L.Point) {
    if (this._icon) {
      L.DomUtil.setPosition(this._icon, pos);
      if (L.Browser.any3d) this._icon.style.transform = `translate(${pos.x}px,${pos.y}px)`;
    }
    this._zIndex = pos.y + (this.options.zIndexOffset ?? 0);
    this._resetZIndex();
  },
}) as unknown as new (at: L.LatLngExpression, options: L.MarkerOptions) => L.Marker;

/** A stop drawn on the road: the closest vertex of the path, if it is near enough. */
export function snapStopToPath(lat: number, lon: number, path: readonly LatLon[], maxM = 120): LatLon | null {
  if (path.length < 10) return null;
  let best = Infinity;
  let found: LatLon | null = null;
  for (const p of path) {
    const away = distanceM(lat, lon, p[0], p[1]);
    if (away < best) {
      best = away;
      found = p;
    }
  }
  return found && best <= maxM ? [found[0], found[1]] : null;
}

export function stopLabel(stop: LineStop, seq: number, cancelled: boolean, secondary: boolean): string {
  const name = String(stop.name || stop.id || stop.code || '').trim();
  if (cancelled) return t('map.stop.ariaCancelled', { seq, name });
  return secondary ? t('map.stop.ariaDir2', { seq, name }) : t('map.stop.ariaLabel', { seq, name });
}

/** Names a marker for screen readers and the pointer, on the element it has now. */
export function nameMarker(marker: L.Marker, label: string): void {
  marker.options.title = label;
  const el = marker.getElement();
  if (!el) return;
  if (el.getAttribute('aria-label') !== label) el.setAttribute('aria-label', label);
  if (el.getAttribute('title') !== label) el.setAttribute('title', label);
}

/** A marker is a `role="button"` element: Enter and space press it as they do a button. */
export function pressable(marker: L.Marker, press: () => void): void {
  marker.on('click', press);
  marker.on('keypress', (event) => {
    const key = (event as L.LeafletKeyboardEvent).originalEvent.key;
    if (key === 'Enter' || key === ' ') press();
  });
}

function tooltipHtml(stop: LineStop, seq: number, color: string, cancelled: boolean, secondary: boolean): string {
  if (secondary) {
    return `<div class="stop-tooltip-row"><span class="stop-tooltip-badge" style="background:${color};color:${contrastInk(color)};">${esc(t('map.stop.dir2'))}</span><span>${esc(stop.name)}</span></div>`;
  }
  if (cancelled) {
    return `<div class="stop-tooltip-col"><div class="stop-tooltip-row"><span class="stop-tooltip-badge stop-tooltip-badge--cancelled">${esc(t('map.stop.outOfService'))}</span><span class="stop-tooltip-name-cancelled">${esc(stop.name)}</span></div><div class="stop-tooltip-desc">${esc(t('map.stop.cancelledDesc'))}</div></div>`;
  }
  return `<div class="stop-tooltip-row"><span class="stop-tooltip-badge" style="background:${color};color:${contrastInk(color)};">#${esc(seq)}</span><span>${esc(stop.name)}</span></div>`;
}

function stopIcon(color: string, cancelled: boolean, secondary: boolean): L.DivIcon {
  const html = secondary
    ? `<div class="stop-marker-dot secondary" aria-hidden="true" style="--stop-color:${color};"></div>`
    : cancelled
      ? '<div class="stop-marker-dot cancelled" aria-hidden="true"><span aria-hidden="true">✕</span></div>'
      : '<div class="stop-marker-dot" aria-hidden="true"></div>';
  return L.divIcon({
    html,
    className: `c10-stop-marker ${secondary ? 'secondary' : cancelled ? 'cancelled' : ''}`,
    iconSize: [24, 24],
    iconAnchor: [12, 12],
  });
}

/** The look of a dot of the shown direction, set on the element itself. `both`: the other direction is drawn too, so
 *  the dots take their line's colour, as the legend says. */
function paintDot(dot: HTMLElement, entry: { color: string; cancelled: boolean }, target: boolean, both: boolean): void {
  const style = dot.style;
  if (entry.cancelled) {
    style.background = 'linear-gradient(135deg, #ef4444 0%, #b91c1c 100%)';
    style.border = '2px solid #ffffff';
    style.boxShadow = '0 0 0 3px rgba(220, 38, 38, 0.45), 0 0 14px rgba(239, 68, 68, 0.9)';
    style.width = style.height = '20px';
    return;
  }
  dot.classList.toggle('target', target);
  style.width = style.height = target ? '22px' : '14px';
  style.backgroundColor = target || both ? entry.color : '#06b6d4';
  style.boxShadow = target ? `0 0 10px ${entry.color}` : '0 0 10px rgba(0,0,0,0.5)';
  style.animation = target ? 'pulse-dot 1.5s 2' : '';
}

/** An arrow about every `spacing` metres, pointing along the path. */
export function directionArrows(path: readonly LatLon[], color: string, spacing = 800): L.Marker[] {
  const arrows: L.Marker[] = [];
  let walked = 0;
  for (let i = 0; i + 1 < path.length; i++) {
    const p1 = path[i]!;
    const p2 = path[i + 1]!;
    walked += distanceM(p1[0], p1[1], p2[0], p2[1]);
    if (walked < spacing) continue;
    walked = 0;
    const html = `<div class="polyline-dir-glyph" style="transform: rotate(${bearingDeg(p1[0], p1[1], p2[0], p2[1])}deg); color: ${color};" aria-hidden="true">▲</div>`;
    const icon = L.divIcon({ html, className: 'polyline-dir-arrow', iconSize: [14, 14], iconAnchor: [7, 7] });
    arrows.push(new StillMarker([(p1[0] + p2[0]) / 2, (p1[1] + p2[1]) / 2], { icon, interactive: false, keyboard: false }));
  }
  return arrows;
}

export interface RouteLayer {
  /** True when the route was drawn anew (and everything that lay on the old one should go). */
  draw: (line: LineOnMap) => boolean;
  setTarget: (id: string) => void;
  relabel: () => void;
  focus: (lat: number, lon: number, id?: string | null) => void;
  /** Of the drawn path(s), or null. */
  bounds: () => L.LatLngBounds | null;
  /** The path of the first direction as drawn, and of the second. */
  readonly primary: readonly LatLon[];
  readonly secondary: readonly LatLon[] | null;
  clear: () => void;
}

const fingerprint = (path: readonly LatLon[] | null) => (path?.length ? `${path.length}:${path[0]}:${path[path.length - 1]}` : '0');

export function createRouteLayer(map: L.Map, onStop: (stop: LineStop) => void): RouteLayer {
  const group = L.layerGroup().addTo(map);
  let entries: StopEntry[] = [];
  let primary: LatLon[] = [];
  let secondary: LatLon[] | null = null;
  let drawn = '';
  let lines: L.Polyline[] = [];
  let pulse: ReturnType<typeof setTimeout> | undefined;
  let open: ReturnType<typeof setTimeout> | undefined;

  function add(stop: LineStop, seq: number, at: LatLon, color: string, secondaryStop: boolean): void {
    const cancelled = !secondaryStop && Boolean(stop.isCancelled);
    const label = stopLabel(stop, seq, cancelled, secondaryStop);
    const marker = new StillMarker(at, { icon: stopIcon(color, cancelled, secondaryStop), title: label }).addTo(group);
    nameMarker(marker, label);
    marker.bindTooltip(tooltipHtml(stop, seq, color, cancelled, secondaryStop), {
      direction: 'top', offset: [0, secondaryStop ? -6 : -8], className: 'stop-hover-tooltip', opacity: 0.95,
    });
    pressable(marker, () => onStop(stop));
    entries.push({ marker, stop, id: stopId(stop), seq, cancelled, secondary: secondaryStop, color });
  }

  function polyline(path: LatLon[], color: string, style: L.PolylineOptions): void {
    lines.push(L.polyline(path, { color, lineCap: 'round', lineJoin: 'round', ...style }).addTo(group));
    for (const arrow of directionArrows(path, color)) arrow.addTo(group);
  }

  function clear(): void {
    clearTimeout(open);
    clearTimeout(pulse);
    group.clearLayers();
    entries = [];
    lines = [];
    primary = [];
    secondary = null;
    drawn = '';
  }

  function draw(line: LineOnMap): boolean {
    const color = safeCssColor(line.color);
    const ids = line.stops.map((s) => `${stopId(s)}:${s.isCancelled ? 1 : 0}`).join(',');
    const next = `${line.lineId}_${line.direction}_${ids}_${color}_${fingerprint(line.path)}_${fingerprint(line.secondaryPath)}`;
    if (next === drawn && entries.length) return false;
    clear();
    drawn = next;

    const raw: LatLon[] = [];
    const seen = new Set<string>();
    const place = (stop: LineStop) => parseCoordPair(stop.lat, stop.lon);
    const keyOf = (stop: LineStop, lat: number, lon: number) => `${stopId(stop)}|${lat.toFixed(5)},${lon.toFixed(5)}`;
    line.stops.forEach((stop, index) => {
      const pair = place(stop);
      if (!pair) return;
      raw.push([pair.lat, pair.lon]);
      seen.add(keyOf(stop, pair.lat, pair.lon));
      add(stop, stop.seq || index + 1, snapStopToPath(pair.lat, pair.lon, line.path) ?? [pair.lat, pair.lon], color, false);
    });
    const otherColor = safeCssColor(line.secondaryColor, '#38bdf8');
    line.secondaryStops?.forEach((stop, index) => {
      const pair = place(stop);
      if (!pair || seen.has(keyOf(stop, pair.lat, pair.lon))) return;
      const at = line.secondaryPath ? snapStopToPath(pair.lat, pair.lon, line.secondaryPath) : null;
      add(stop, stop.seq || index + 1, at ?? [pair.lat, pair.lon], otherColor, true);
    });

    primary = line.path.length > 1 ? [...line.path] : raw;
    if (primary.length > 1) polyline(primary, color, { weight: 4.5, opacity: 0.9 });
    secondary = line.secondaryPath && line.secondaryPath.length > 1 ? [...line.secondaryPath] : null;
    if (secondary) polyline(secondary, otherColor, { weight: 4, opacity: 0.85, dashArray: '8, 8' });
    return true;
  }

  return {
    draw,
    /** Styles the chosen stop on the markers there are; no marker is rebuilt. */
    setTarget(id) {
      const both = secondary !== null || entries.some((entry) => entry.secondary);
      for (const entry of entries) {
        if (entry.secondary) continue;
        const dot = entry.marker.getElement()?.querySelector<HTMLElement>('.stop-marker-dot');
        if (dot) paintDot(dot, entry, Boolean(id) && entry.id === id, both);
      }
    },
    relabel() {
      for (const entry of entries) {
        nameMarker(entry.marker, stopLabel(entry.stop, entry.seq, entry.cancelled, entry.secondary));
        entry.marker.setTooltipContent(tooltipHtml(entry.stop, entry.seq, entry.color, entry.cancelled, entry.secondary));
      }
    },
    /** Opens the stop's tooltip and makes its dot swell for a few seconds, once the map is there. */
    focus(lat, lon, id) {
      clearTimeout(open);
      open = setTimeout(() => {
        const found = entries.find((entry) => {
          if (id && entry.id === String(id)) return true;
          const at = entry.marker.getLatLng();
          return Math.abs(at.lat - lat) < 0.0006 && Math.abs(at.lng - lon) < 0.0006;
        });
        if (!found) return;
        found.marker.openTooltip();
        const dot = found.marker.getElement()?.querySelector<HTMLElement>('.stop-marker-dot');
        if (!dot) return;
        dot.style.transform = 'scale(2.2)';
        dot.style.boxShadow = '0 0 16px var(--c10-primary, #009485)';
        dot.style.transition = 'transform 0.4s ease, box-shadow 0.4s ease';
        clearTimeout(pulse);
        pulse = setTimeout(() => {
          dot.style.transform = '';
          dot.style.boxShadow = '';
        }, 3000);
      }, 450);
    },
    bounds() {
      if (lines.length) {
        const all = L.latLngBounds([]);
        for (const line of lines) all.extend(line.getBounds());
        return all;
      }
      return primary.length ? L.latLngBounds(primary) : null;
    },
    get primary() { return primary; },
    get secondary() { return secondary; },
    clear,
  };
}
