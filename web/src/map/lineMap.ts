/** The map of the line view (the `LineMap` of ./types.ts). */
import L from 'leaflet';
import type { Vehicle } from '../shared/api/line';
import { parseCoordPair } from '../shared/coords';
import { LANG_EVENT, t } from '../shared/i18n/runtime';
import { serviceArea } from '../shared/serviceArea';
import { prefersReducedMotion } from '../shared/settings';
import { esc } from '../shared/text';
import { createBaseMap } from './base';
import { centerInView, fitOptions } from './lineFit';
import { createRouteLayer } from './lineStops';
import { createVehicleLayer } from './lineVehicles';
import type { LineMap, LineMapFactory, LineOnMap } from './types';
import { createUserLocation } from './userLocation';
import { followWheel } from './wheelZoom';

/** Two trail points further apart than this (degrees², about 2 km) are a gap, not a drive. */
const TRAIL_GAP_SQ = 0.0004;

export const createLineMap: LineMapFactory = (element, { theme, handlers }): LineMap => {
  const area = serviceArea();
  const base = createBaseMap(element, {
    theme,
    center: area?.center ?? [41.54, 2.44],
    zoom: area?.zoom ?? 13,
    zoomControl: true,
    // The wheel is followWheel's.
    scrollWheelZoom: false,
    tilesWhileDragging: true,
    fadeAnimation: true,
    zoomAnimation: true,
  });
  const map = base.map;
  const stopWheel = followWheel(map);
  const speeds = L.layerGroup().addTo(map);
  const route = createRouteLayer(map, handlers.onStop);
  const vehicles = createVehicleLayer(map, handlers.onVehicle);
  const location = createUserLocation(map);

  /** The canvas Leaflet draws the paths on, once there is one. */
  const paths = () => (map as unknown as { _renderer?: { _container?: HTMLCanvasElement; _update: () => void } })._renderer;

  /** Leaflet draws the paths again only when a drag ends: past the margin of its canvas the route is cut off. */
  function keepPathsInView(event: L.LeafletEvent): void {
    const drawn = (paths() as { _bounds?: L.Bounds } | undefined)?._bounds;
    if (!line || !drawn || (event as { pinch?: boolean }).pinch || !Number.isInteger(map.getZoom())) return;
    const from = map.containerPointToLayerPoint([0, 0]);
    if (!drawn.contains(L.bounds(from, from.add(map.getSize())))) paths()!._update();
  }
  map.on('drag', keepPathsInView);

  let line: LineOnMap | null = null;
  let latest: readonly Vehicle[] = [];
  let trail: L.Polyline | null = null;
  let fitted = false;
  let fitTimer: ReturnType<typeof setTimeout> | undefined;
  let badge: HTMLDivElement | null = null;

  // The animation loop runs only while something moves and the map can be seen.
  let frame = 0;
  let last = 0;
  let inView = true;

  function tick(now: number): void {
    frame = 0;
    const dt = last ? Math.min(0.06, Math.max(0.004, (now - last) / 1000)) : 1 / 60;
    last = now;
    if (vehicles.step(dt, prefersReducedMotion())) wake();
    else last = 0;
  }
  function wake(): void {
    if (!frame && line && inView && !document.hidden) frame = requestAnimationFrame(tick);
  }
  function sleep(): void {
    cancelAnimationFrame(frame);
    frame = 0;
    last = 0;
  }
  const onVisibility = () => (document.hidden ? sleep() : wake());
  document.addEventListener('visibilitychange', onVisibility);
  const observer = typeof IntersectionObserver === 'undefined' ? null : new IntersectionObserver((seen) => {
    inView = seen.at(-1)?.isIntersecting ?? inView;
    if (inView) wake();
    else sleep();
  });
  observer?.observe(element);

  /** The badge saying the drawn path is computed, not the operator's own. */
  function sourceBadge(): void {
    const estimated = Boolean(line?.geometry?.estimated);
    if (!badge) {
      if (!estimated) return;
      badge = document.createElement('div');
      badge.id = 'route-source-badge';
      badge.className = 'route-source-badge';
      element.appendChild(badge);
    }
    badge.textContent = t('map.routeEst.badge');
    badge.title = t('map.routeEst.title');
    badge.style.display = estimated ? 'block' : 'none';
  }

  function fitRoute(attempt = 0): void {
    clearTimeout(fitTimer);
    map.invalidateSize({ pan: false });
    const size = map.getSize();
    if (!size.x || !size.y) {
      if (attempt < 20) fitTimer = setTimeout(() => fitRoute(attempt + 1), 100);
      return;
    }
    const bounds = route.bounds();
    if (bounds?.isValid()) map.fitBounds(bounds, fitOptions(size));
  }

  function drawVehicles(): void {
    if (!line) return;
    vehicles.set(latest, {
      lineCode: line.lineId,
      color: line.color || '#009485',
      secondaryColor: line.secondaryColor || '#38bdf8',
      path: route.primary,
      secondaryPath: route.secondary,
    });
    wake();
  }

  function clearTrail(): void {
    trail?.remove();
    trail = null;
  }

  function refreshSize(): void {
    if (element.offsetParent === null || !element.clientWidth || !element.clientHeight) return;
    map.invalidateSize({ pan: false, debounceMoveend: true });
  }

  const relabel = () => {
    route.relabel();
    vehicles.relabel();
    sourceBadge();
  };
  document.addEventListener(LANG_EVENT, relabel);

  return {
    showLine(next, { fit }) {
      line = next;
      // `clear` gave its pixels back.
      if (paths()?._container?.width === 0) paths()!._update();
      if (route.draw(next)) {
        vehicles.clear();
        clearTrail();
        drawVehicles();
      }
      sourceBadge();
      route.setTarget(next.targetStopId);
      if (fit || !fitted) {
        fitted = true;
        // Measures the map: after the page has settled its classes, so that it is laid out once.
        const shown = next;
        queueMicrotask(() => { if (line === shown) fitRoute(); });
      }
    },
    setVehicles(list) {
      latest = list;
      drawVehicles();
    },
    selectVehicle(id, options) {
      let at = vehicles.select(id);
      if (!at && options?.at) {
        const pair = parseCoordPair(options.at.lat, options.at.lon);
        if (pair) at = L.latLng(pair.lat, pair.lon);
      }
      if (options?.pan && at) {
        const zoom = Math.max(map.getZoom(), 15);
        map.setView(centerInView(map, at, zoom), zoom, prefersReducedMotion() ? { animate: false } : { animate: true, duration: 0.6 });
      }
    },
    showTrail(points, color) {
      clearTrail();
      const valid = points.filter((p) => p && typeof p.lat === 'number' && typeof p.lon === 'number');
      // The last unbroken stretch.
      let start = valid.length - 1;
      while (start > 0 && (valid[start]!.lat - valid[start - 1]!.lat) ** 2 + (valid[start]!.lon - valid[start - 1]!.lon) ** 2 <= TRAIL_GAP_SQ) start--;
      const stretch = valid.slice(Math.max(0, start));
      if (stretch.length < 2) return;
      trail = L.polyline(stretch.map((p) => [p.lat, p.lon] as [number, number]), {
        color: color || '#38bdf8', weight: 4, opacity: 0.85, dashArray: '6, 6', lineCap: 'round', lineJoin: 'round',
      }).addTo(map);
    },
    clearTrail,
    focusStop(lat, lon, id) {
      const pair = parseCoordPair(lat, lon);
      if (!pair) return;
      // Leaflet cannot fly on a map without a size (behind another tab of the phone view).
      const size = map.getSize();
      const center = centerInView(map, L.latLng(pair.lat, pair.lon), 16);
      if (prefersReducedMotion() || !size.x || !size.y) map.setView(center, 16, { animate: false });
      else map.flyTo(center, 16, { duration: 1 });
      refreshSize();
      route.focus(pair.lat, pair.lon, id);
    },
    fitRoute: () => fitRoute(),
    setSpeeds(stretches) {
      speeds.clearLayers();
      element.classList.toggle('has-speeds', Boolean(stretches?.length));
      if (!stretches?.length) return;
      // The line's own colour would read as a speed: grey where nothing was measured.
      for (const path of [route.primary, route.secondary]) {
        if (path && path.length > 1) {
          L.polyline([...path], { color: '#64748b', weight: 7, opacity: 1, lineCap: 'round', lineJoin: 'round' })
            .bindTooltip(esc(t('line.speedUnknown')), { sticky: true, className: 'traffic-tooltip' })
            .addTo(speeds);
        }
      }
      for (const { coords, kmh, runs, color, few } of stretches) {
        L.polyline(coords, { color: color ?? '#10b981', weight: 7, opacity: few ? 0.45 : 1, lineCap: 'butt', lineJoin: 'round' })
          .bindTooltip(esc(t(runs === 1 ? 'line.speedTipOne' : few ? 'line.speedTipFew' : 'line.speedTip', { v: Math.round(kmh), n: runs })), { sticky: true, className: 'traffic-tooltip' })
          .addTo(speeds);
      }
    },
    clear() {
      sleep();
      clearTimeout(fitTimer);
      line = null;
      latest = [];
      fitted = false;
      route.clear();
      vehicles.clear();
      speeds.clearLayers();
      element.classList.remove('has-speeds');
      clearTrail();
      sourceBadge();
      // The map stays for the next line, but behind the home page its canvas is megabytes for nothing.
      const canvas = paths()?._container;
      if (canvas) canvas.width = canvas.height = 0;
    },
    setTheme: base.setTheme,
    refreshSize,
    destroy() {
      sleep();
      stopWheel();
      clearTimeout(fitTimer);
      document.removeEventListener('visibilitychange', onVisibility);
      document.removeEventListener(LANG_EVENT, relabel);
      observer?.disconnect();
      location.destroy();
      route.clear();
      badge?.remove();
      base.destroy();
    },
  };
};
