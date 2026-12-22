/**
 * The planner's map: one route with its walks, stops and labels, the pins of points picked on
 * the map and the visitor's position.
 */
import L from 'leaflet';
import type { Itinerary, PlanLeg, PlanStop, PlanWalk } from '../shared/api/plan';
import { pickCoord } from '../shared/coords';
import { t } from '../shared/i18n/runtime';
import { currentTheme, type Theme } from '../shared/settings';
import { esc } from '../shared/text';
import { createBaseMap } from './base';
import { layoutBadges, type Badge } from './itineraryBadges';
import { createStopPopups, type StopInfo } from './itineraryPopup';
import { createPlanLocation } from './planLocation';

type Point = [number, number];
type Side = 'origin' | 'dest';

export interface ItineraryMap {
  render: (itinerary: Itinerary, options?: { fitBounds?: boolean }) => void;
  clear: () => void;
  /** The element changed size: measure, and frame the route again. */
  resized: () => void;
  panTo: (coord: [number | undefined, number | undefined], animate: boolean) => void;
  setPickMarker: (side: Side, lat: number, lon: number) => void;
  clearPickMarkers: () => void;
  setPicking: (on: boolean) => void;
  setTheme: (theme: Theme) => void;
  relabel: () => void;
  destroy: () => void;
}

const isPoint = (value: unknown): value is Point => Array.isArray(value) && Number.isFinite(value[0]) && Number.isFinite(value[1]);
const stopPoint = (stop: PlanStop): Point | null => {
  const lat = pickCoord(stop, 'lat', 'latitude');
  const lon = pickCoord(stop, 'lon', 'longitude');
  return lat === null || lon === null ? null : [lat, lon];
};
const legColor = (raw: string | null | undefined, fallback: string): string =>
  typeof raw === 'string' && /^#[0-9a-fA-F]{3,8}$|^rgba?\([0-9,.\s%]+\)$/.test(raw.trim()) ? raw.trim() : fallback;
const meters = (value: number) => `${new Intl.NumberFormat(document.documentElement.lang || 'ca').format(Math.round(value))} m`;

/** Screen readers and hover get the same sentence. */
function nameMarker(marker: L.Marker, label: string): void {
  const el = marker.getElement();
  el?.setAttribute('aria-label', label);
  el?.setAttribute('title', label);
}

function bearing([lat1, lon1]: Point, [lat2, lon2]: Point): number {
  const rad = Math.PI / 180;
  const y = Math.sin((lon2 - lon1) * rad) * Math.cos(lat2 * rad);
  const x = Math.cos(lat1 * rad) * Math.sin(lat2 * rad) - Math.sin(lat1 * rad) * Math.cos(lat2 * rad) * Math.cos((lon2 - lon1) * rad);
  return Math.round((Math.atan2(y, x) / rad + 360) % 360);
}

/** A ▲ pointing along the line about every 800 m. */
function arrows(line: Point[], color: string, layer: L.LayerGroup): void {
  let travelled = 0;
  for (let i = 0; i < line.length - 1; i++) {
    const a = line[i]!;
    const b = line[i + 1]!;
    travelled += Math.hypot((b[0] - a[0]) * 111320, (b[1] - a[1]) * 111320 * Math.cos((a[0] * Math.PI) / 180));
    if (travelled < 800) continue;
    travelled = 0;
    const html = `<div style="transform: rotate(${bearing(a, b)}deg);color: ${color};font-size: 13px;font-weight: 900;line-height: 1;display: flex;align-items: center;justify-content: center;text-shadow: 0 0 3px #000, 0 0 6px #000;pointer-events: none;user-select: none;" aria-hidden="true">▲</div>`;
    const icon = L.divIcon({ html, className: 'polyline-dir-arrow', iconSize: [14, 14], iconAnchor: [7, 7] });
    layer.addLayer(L.marker([(a[0] + b[0]) / 2, (a[1] + b[1]) / 2], { icon, interactive: false, keyboard: false }));
  }
}

export function createItineraryMap(element: HTMLElement, options: { onClick: (lat: number, lon: number) => void }): ItineraryMap {
  const base = createBaseMap(element, { theme: currentTheme(), center: [41.72, 1.82], zoom: 8 });
  const map = base.map;
  const layer = L.layerGroup().addTo(map);
  const popups = createStopPopups(map);
  const location = createPlanLocation(map);
  const pins: Partial<Record<Side, L.Marker>> = {};
  let badges: Badge[] = [];
  let points: Point[] = [];
  let drawn = false;
  let frame = 0;

  const layout = () => {
    if (drawn) layoutBadges(map, badges);
  };
  map.on('zoomend moveend', layout);
  map.on('click', (e: L.LeafletMouseEvent) => options.onClick(e.latlng.lat, e.latlng.lng));

  /** Frames the route, with room for its labels on a narrow map. */
  function fit(): void {
    const size = map.getSize();
    if (!drawn || points.length < 2 || size.x <= 0 || size.y <= 0) return;
    const bounds = L.latLngBounds(points);
    if (!bounds.isValid()) return;
    if (size.x <= 768 || window.innerWidth <= 768) {
      const x = Math.max(28, Math.min(56, Math.round(size.x * 0.14)));
      const top = Math.max(48, Math.min(82, Math.round(size.y * 0.18)));
      const bottom = Math.max(64, Math.min(96, Math.round(size.y * 0.22)));
      map.fitBounds(bounds, { paddingTopLeft: [x, top], paddingBottomRight: [x, bottom], maxZoom: 16, animate: false });
    } else {
      map.fitBounds(bounds, { padding: [60, 60], maxZoom: 16 });
    }
  }

  function openStop(at: Point, info: StopInfo): void {
    popups.open(at, info);
  }

  function drawLeg(leg: PlanLeg, index: number): void {
    const color = legColor(leg.lineColor || leg.color, index === 0 ? '#0ea5e9' : '#10b981');
    const line = (Array.isArray(leg.polyline) ? leg.polyline : []).filter(isPoint);
    if (line.length > 1) {
      points.push(...line);
      layer.addLayer(L.polyline(line, { color: '#000000', weight: 8, opacity: 0.45, lineCap: 'round', lineJoin: 'round' }));
      const path = L.polyline(line, { color, weight: 5.5, opacity: 0.95, lineCap: 'round', lineJoin: 'round' });
      const stops = leg.stopsCount || leg.stopCount || 0;
      path.bindTooltip(t(stops === 1 ? 'map.itin.legTooltipOne' : 'map.itin.legTooltipMany', {
        line: `<strong>${esc(leg.lineCode)}</strong>`,
        dest: esc(leg.destination || ''),
        n: stops,
        min: leg.durationMinutes || leg.travelTimeMins || 0,
      }), { sticky: true, className: 'stop-hover-tooltip' });
      layer.addLayer(path);
      arrows(line, color, layer);
    }
    const between = leg.intermediateStops ?? [];
    between.slice(1, -1).forEach((stop, i) => {
      const at = stopPoint(stop);
      if (!at) return;
      points.push(at);
      const dot = L.circleMarker(at, { radius: 5.5, fillColor: '#ffffff', fillOpacity: 0.92, color, weight: 2 });
      dot.bindTooltip(`<strong>${esc(stop.name)}</strong><br><span class="itin-stop-tip-meta">${esc(leg.lineCode)} · ${esc(t('map.itin.stopClickHint'))}</span>`,
        { direction: 'top', offset: [0, -5], className: 'stop-hover-tooltip' });
      dot.on('click', () => openStop(at, { stop, leg, role: 'pass', stopNum: i + 2, totalStops: between.length }));
      layer.addLayer(dot);
    });
  }

  function drawWalk(
    walk: PlanWalk | null | undefined,
    color: string,
    tooltip: 'map.itin.walkOrigin' | 'map.itin.walkTransfer' | 'map.itin.walkDest',
    pin?: 'origin' | 'dest',
  ): void {
    if (!walk || !(walk.distanceMeters > 5) || !isPoint(walk.from) || !isPoint(walk.to)) return;
    points.push(walk.from, walk.to);
    const path = L.polyline(walk.polyline || [walk.from, walk.to], { color, weight: 4, opacity: 0.9, dashArray: '6, 8', lineCap: 'round' });
    const approximate = Boolean(walk.approximate);
    const values = { dist: meters(walk.distanceMeters), min: walk.walkingMinutes };
    path.bindTooltip(t(approximate ? `${tooltip}Approx` : tooltip, values), { sticky: true, className: 'stop-hover-tooltip' });
    layer.addLayer(path);
    if (!pin) return;

    const origin = pin === 'origin';
    const icon = L.divIcon({
      className: 'custom-itinerary-pin',
      html: `<div class="itinerary-walk-pin" style="--pin-bg:${origin ? '#0284c7' : '#ef4444'};"><span class="itinerary-walk-pin-emoji">${origin ? '📍' : '🏁'}</span></div>`,
      iconSize: [28, 28],
      iconAnchor: [14, 14],
    });
    const name = (origin ? walk.fromName : walk.toName) || t(origin ? 'map.itin.originFallback' : 'map.itin.destFallback');
    const header = t(origin ? 'map.itin.originPin' : 'map.itin.destPin', { name: esc(name) });
    const meta = t(approximate ? 'map.itin.walkPinMetaApprox' : 'map.itin.walkPinMeta', values);
    const label = [header.replace(/<[^>]*>/g, '').trim(), meta.trim()].filter(Boolean).join(' · ');
    const marker = L.marker(origin ? walk.from : walk.to, { icon, zIndexOffset: 2500, title: label });
    marker.bindTooltip(`${header}<br><span class="stop-tooltip-meta">${esc(meta)}</span>`, { direction: 'top', offset: [0, -12], className: 'stop-hover-tooltip' });
    layer.addLayer(marker);
    nameMarker(marker, label);
  }

  /** The label at a stop where the visitor gets on, changes or gets off. */
  function drawBadge(stop: PlanStop | undefined, leg: PlanLeg, role: 'board' | 'transfer' | 'alight', prevLeg?: PlanLeg): void {
    const at = stop && stopPoint(stop);
    if (!stop || !at) return;
    points.push(at);
    const departure = leg.departureTime && leg.departureTime !== 'En breu' ? leg.departureTime : '';
    let html: string;
    let size: Point;
    let anchor: Point;
    if (role === 'alight') {
      html = `<div class="itinerary-node-badge node-destination"><span class="node-icon">🏁</span><div class="node-label"><div class="node-action">${esc(t('map.itin.alightLine', { line: leg.lineCode }))}</div><div class="node-name">${esc(stop.name)}</div></div></div>`;
      size = [160, 36];
      anchor = [20, 18];
    } else {
      const board = role === 'board';
      const nodeColor = board ? legColor(leg.lineColor || leg.color, '#10b981') : '#f59e0b';
      const [timeColor, timeBg] = board ? ['#10b981', 'rgba(16,185,129,0.15)'] : ['#f59e0b', 'rgba(245,158,11,0.15)'];
      size = [board ? 185 : 195, 42];
      anchor = [20, 21];
      const time = departure ? `<span class="itinerary-node-time" style="--time-color:${timeColor};--time-bg:${timeBg};">🕐 ${esc(departure)}</span>` : '';
      const live = `<span class="itinerary-node-rt itinerary-node-rt--${leg.isRealTime ? 'live' : 'sched'}">${esc(t(leg.isRealTime ? 'map.itin.live' : 'map.itin.timetable'))}</span>`;
      html = `<div class="itinerary-node-badge ${board ? 'node-origin' : 'node-transfer'}" style="--node-color:${nodeColor};min-width:${size[0]}px;"><span class="node-icon">${board ? '🟢' : '🔄'}</span><div class="node-label"><div class="node-action node-action--row"><span>${esc(t('map.itin.boardLine', { line: leg.lineCode }))}</span>${time}</div><div class="node-name node-name--row"><span class="node-name-text">${esc(stop.name)}</span>${live}</div></div></div>`;
    }
    const label = [
      t(role === 'alight' ? 'map.itin.alightLine' : 'map.itin.boardLine', { line: leg.lineCode || '' }),
      stop.name,
      role === 'alight' ? '' : departure,
    ].filter(Boolean).join(' · ');
    const icon = L.divIcon({ className: 'custom-itinerary-marker', html, iconSize: size, iconAnchor: anchor });
    const marker = L.marker(at, { icon, zIndexOffset: 2000, title: label });
    marker.on('click', () => openStop(at, prevLeg ? { stop, leg, role, prevLeg } : { stop, leg, role }));
    layer.addLayer(marker);
    nameMarker(marker, label);
    badges.push({ marker, anchorX: anchor[0], anchorY: anchor[1] });
  }

  function clear(): void {
    drawn = false;
    points = [];
    badges = [];
    layer.clearLayers();
  }

  return {
    render(itinerary, { fitBounds = true } = {}) {
      if (!Array.isArray(itinerary.legs)) return;
      clear();
      const { legs } = itinerary;
      legs.forEach(drawLeg);
      drawWalk(itinerary.walkToFirstStop, '#38bdf8', 'map.itin.walkOrigin', 'origin');
      drawWalk(itinerary.transferWalk, '#f59e0b', 'map.itin.walkTransfer');
      drawWalk(itinerary.walkFromLastStop, '#f59e0b', 'map.itin.walkDest', 'dest');
      const first = legs[0];
      const last = legs[legs.length - 1];
      if (first) drawBadge(first.fromStop, first, 'board');
      legs.slice(1).forEach((next, i) => drawBadge(legs[i]!.toStop || next.fromStop, next, 'transfer', legs[i]));
      if (last) drawBadge(last.toStop, last, 'alight');
      drawn = true;
      if (fitBounds) fit();
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(layout);
    },
    clear,
    resized() {
      map.invalidateSize({ pan: false });
      if (!drawn) return;
      fit();
      layout();
    },
    panTo([lat, lon], animate) {
      if (Number.isFinite(lat) && Number.isFinite(lon)) map.panTo([lat!, lon!], animate ? { animate: true, duration: 0.6 } : { animate: false });
    },
    setPickMarker(side, lat, lon) {
      pins[side]?.remove();
      const icon = L.divIcon({
        className: '',
        html: `<div class="plan-pick-pin plan-pick-pin-${side}" aria-hidden="true">${side === 'dest' ? 'B' : 'A'}</div>`,
        iconSize: [26, 26],
        iconAnchor: [13, 13],
      });
      pins[side] = L.marker([lat, lon], { icon, zIndexOffset: 600, interactive: false, keyboard: false }).addTo(map);
    },
    clearPickMarkers() {
      pins.origin?.remove();
      pins.dest?.remove();
    },
    setPicking(on) {
      element.classList.toggle('is-map-picking', on);
      location.setSuspended(on);
    },
    setTheme: base.setTheme,
    relabel: location.relabel,
    destroy() {
      cancelAnimationFrame(frame);
      popups.destroy();
      location.destroy();
      base.destroy();
    },
  };
}
