// NetworkMap vehicle rendering (trains, Moventis/regional buses, Mataró fleet),
// counts, and legend controller.

import { TransitUtils } from '../../shared/utils.js';
import {
  canonicalLineCode,
  networkBusMarkerKey,
  NETWORK_LEGEND_MAX,
  pathCrossesBounds,
  MAX_TRAIN_MARKERS,
  MAX_MOV_MARKERS,
  vehicleRadiusForZoom,
  SPECIAL_SERVICE_COLOR,
  isGhostBus,
  isStreamBlindBus,
  isCarriedEntryValid
} from './network-helpers.js';
import {
  buildTrainPopupHtml,
  buildMoventisPopupHtml
} from './network-popups.js';

const POPUP_OPTS = { className: 'arribo-bus-popup', minWidth: 290, maxWidth: 350, autoPan: true, autoPanPadding: [20, 20], closeButton: true };

export class NetworkVehiclesController {
  constructor({ mapInstance, store }) {
    this.mapInstance = mapInstance;
    this.store = store;
  }

  renderTrains() {
    const inst = this.mapInstance;
    if (!inst.map || !inst.trainLayer) return;
    const trains = inst.trainFeed ? inst.trainFeed.trains.slice(0, MAX_TRAIN_MARKERS) : [];
    const { neutral, ring, liveDot, estDot } = inst.themeTokens();
    const radius = inst._vehRadius || vehicleRadiusForZoom(inst.map.getZoom());
    const operators = new Map((inst.trainFeed?.operators || []).map(o => [o.id, o]));
    const seen = new Set();

    for (const t of trains) {
      const lat = Number(t?.lat ?? t?.latitude);
      const lon = Number(t?.lon ?? t?.longitude);
      if (t?.lat === null || t?.lon === null || !Number.isFinite(lat) || !Number.isFinite(lon) || !t.id) continue;
      const tMode = t.mode || (t.agencyId === 'tmb' ? 'metro' : 'rail');
      if (!inst.isRailLineVisible(t.agencyId, t.lineCode, tMode)) continue;
      seen.add(t.id);
      const lineColor = inst.trainColors.get(`${t.agencyId}:${t.lineCode}`) || neutral;
      const stale = Boolean(t.stale);
      const pinBg = stale ? ring : lineColor;
      const pinInk = stale ? neutral : (TransitUtils?.contrastInk ? TransitUtils.contrastInk(lineColor) : ring);
      const dotColor = stale ? neutral : (t.isEstimated ? estDot : liveDot);
      const op = operators.get(t.agencyId);
      const lineRef = inst.trainLineRefs.get(`${t.agencyId}:${t.lineCode}`);
      const existing = inst.trainMarkers.get(t.id);
      if (existing) {
        existing.data = t; existing.op = op; existing.lineRef = lineRef;
        existing.marker.setLatLng([lat, lon]);
        if (existing.stale !== stale || existing.pinBg !== pinBg || existing.dotColor !== dotColor || existing.lineColor !== lineColor || existing.pinInk !== pinInk) {
          existing.marker.setStyle({
            color: stale ? neutral : ring, fillColor: pinBg, fillOpacity: stale ? 0.55 : 0.96,
            dashArray: stale ? '3 3' : null, _ink: pinInk, _dotColor: dotColor, _ringColor: ring, _stale: stale, _label: t.lineCode || ''
          });
          existing.stale = stale; existing.pinBg = pinBg; existing.dotColor = dotColor; existing.lineColor = lineColor; existing.pinInk = pinInk;
        }
        if (existing.marker.isPopupOpen()) existing.marker.setPopupContent(buildTrainPopupHtml(t, op, lineRef));
        continue;
      }
      const entry = { marker: null, data: t, op, lineRef, stale, pinBg, dotColor, lineColor, pinInk };
      const marker = L.circleMarker([lat, lon], {
        renderer: inst.vehicleCanvas, radius, color: stale ? neutral : ring, weight: 2, opacity: 0.95,
        fillColor: pinBg, fillOpacity: stale ? 0.55 : 0.96, dashArray: stale ? '3 3' : null,
        _shape: 'rail', _ink: pinInk, _dotColor: dotColor, _ringColor: ring, _stale: stale, _label: t.lineCode || ''
      });
      marker.bindPopup(() => buildTrainPopupHtml(entry.data, entry.op, entry.lineRef), POPUP_OPTS);
      marker.addTo(inst.trainLayer);
      entry.marker = marker;
      inst.trainMarkers.set(t.id, entry);
    }
    for (const [id, obj] of Array.from(inst.trainMarkers.entries())) {
      if (seen.has(id)) continue;
      inst.trainLayer.removeLayer(obj.marker);
      inst.trainMarkers.delete(id);
    }
    const onMap = inst.map.hasLayer(inst.trainLayer);
    if (inst.trainsVisible() && !onMap) inst.map.addLayer(inst.trainLayer);
    if (!inst.trainsVisible() && onMap) inst.map.removeLayer(inst.trainLayer);
  }

  applyMoventis(feed) {
    const inst = this.mapInstance;
    inst.movFeed = feed && feed.enabled && Array.isArray(feed.vehicles) ? feed : null;
    inst.renderMoventis();
  }

  renderMoventis() {
    const inst = this.mapInstance;
    if (!inst.map || !inst.movLayer) return;
    const buses = inst.movFeed ? inst.movFeed.vehicles.slice(0, MAX_MOV_MARKERS) : [];
    const { neutral, ring, liveDot, estDot } = inst.themeTokens();
    const radius = inst._vehRadius || vehicleRadiusForZoom(inst.map.getZoom());
    const hex = v => (typeof v === 'string' && /^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i.test(v) ? v : null);
    const seen = new Set();
    for (const b of buses) {
      const lat = Number(b?.lat);
      const lon = Number(b?.lon);
      if (!b || !b.id || !Number.isFinite(lat) || !Number.isFinite(lon)) continue;
      if (!inst.isRailLineVisible(b.agencyId, b.lineCode, b.mode || 'bus', b.lineRef || b.lineId)) continue;
      seen.add(b.id);
      const isLiveGps = Boolean(b.isRealTime && !b.isEstimated);
      const pinBg = hex(b.color) || neutral;
      const pinInk = TransitUtils?.contrastInk ? TransitUtils.contrastInk(pinBg) : ring;
      const dotColor = isLiveGps ? liveDot : estDot;
      const existing = inst.movMarkers.get(b.id);
      if (existing) {
        existing.data = b;
        existing.marker.setLatLng([lat, lon]);
        if (existing.isLiveGps !== isLiveGps || existing.pinBg !== pinBg) {
          existing.marker.setStyle({ fillColor: pinBg, _ink: pinInk, _dotColor: dotColor, _ringColor: ring, _label: b.lineCode || '' });
          existing.isLiveGps = isLiveGps; existing.pinBg = pinBg;
        }
        if (existing.marker.isPopupOpen()) existing.marker.setPopupContent(buildMoventisPopupHtml(b, inst.movFeed));
        continue;
      }
      const entry = { marker: null, data: b, isLiveGps, pinBg };
      const marker = L.circleMarker([lat, lon], {
        renderer: inst.vehicleCanvas, radius, color: ring, weight: 2, opacity: 0.95,
        fillColor: pinBg, fillOpacity: 0.96, _shape: 'bus', _ink: pinInk, _dotColor: dotColor, _ringColor: ring, _label: b.lineCode || ''
      });
      marker.bindPopup(() => buildMoventisPopupHtml(entry.data, inst.movFeed), POPUP_OPTS);
      marker.addTo(inst.movLayer);
      entry.marker = marker;
      inst.movMarkers.set(b.id, entry);
    }
    for (const [id, obj] of Array.from(inst.movMarkers.entries())) {
      if (seen.has(id)) continue;
      inst.movLayer.removeLayer(obj.marker);
      inst.movMarkers.delete(id);
    }
  }

  trainCounts() {
    const inst = this.mapInstance;
    if (!inst.trainsVisible()) return { total: 0, stale: 0, available: Boolean(inst.trainFeed) };
    let stale = 0;
    let total = 0;
    for (const t of inst.trainFeed.trains.slice(0, MAX_TRAIN_MARKERS)) {
      const tMode = t?.mode || (t?.agencyId === 'tmb' ? 'metro' : 'rail');
      if (!t || !t.id || !Number.isFinite(Number(t.lat)) || !inst.isRailLineVisible(t.agencyId, t.lineCode, tMode)) continue;
      total++;
      if (t.stale) stale++;
    }
    return { total, stale, available: true, inView: Array.isArray(inst.trainFeed?.bbox) };
  }

  renderLegend() {
    const inst = this.mapInstance;
    if (inst._legendFrame) return;
    const run = () => { inst._legendFrame = 0; inst.renderLegendNow(); };
    if (typeof requestAnimationFrame === 'function') inst._legendFrame = requestAnimationFrame(run);
    else run();
  }

  renderLegendNow() {
    const inst = this.mapInstance;
    const host = document.getElementById('network-map-legend');
    if (!host) return;
    const view = inst.map && typeof inst.map.getBounds === 'function' ? inst.map.getBounds() : null;
    const inView = (layer) => !view || pathCrossesBounds(layer, view);
    const entries = [];
    const seen = new Set();
    const push = (group, code, color, ref = null) => {
      const key = ref || `${group}:${code}`;
      if (seen.has(key)) return;
      seen.add(key);
      entries.push({ group, code, color });
    };
    for (const line of inst.lineCatalog) {
      const layers = inst.lineLayers.get(line.code);
      if (!layers || !inst.isLineVisible(line.code) || !inst.routeLayer?.hasLayer(layers.routes)) continue;
      let shown = false;
      layers.routes.eachLayer((pl) => { if (!shown && inView(pl)) shown = true; });
      if (shown) push('mataro', line.code, line.color);
    }
    const zoom = inst.map && typeof inst.map.getZoom === 'function' ? inst.map.getZoom() : 12;
    for (const r of inst.railRoutes || []) {
      if (!inst.railRouteLayer?.hasLayer(r.polyline)) continue;
      if (view) {
        if (r.bounds && r.bounds.isValid() && !view.intersects(r.bounds)) continue;
        if (zoom >= 12 && entries.length <= NETWORK_LEGEND_MAX && !pathCrossesBounds(r.polyline, view)) continue;
      }
      push(r.agencyId, r.code, r.polyline.options.color, r.lineRef);
    }
    host.textContent = '';
    host.hidden = entries.length === 0;
    const add = (color, text) => {
      const pill = document.createElement('span');
      pill.className = 'network-map-legend-item';
      const dot = document.createElement('span');
      dot.className = 'network-map-legend-dot';
      dot.style.background = color;
      pill.appendChild(dot);
      pill.appendChild(document.createTextNode(text));
      host.appendChild(pill);
    };
    if (entries.length <= NETWORK_LEGEND_MAX) {
      for (const e of entries) add(e.color, e.code);
      return;
    }
    const groups = new Map();
    for (const e of entries) {
      const g = groups.get(e.group) || { color: e.color, n: 0 };
      g.n++;
      groups.set(e.group, g);
    }
    for (const [id, g] of groups) add(g.color, `${inst.operatorNames.get(id) || id} · ${g.n}`);
  }

  applyLineVehicles(lineCode, buses) {
    const inst = this.mapInstance;
    if (!inst.map) return;
    const code = canonicalLineCode(lineCode);
    if (!code) return;
    inst.busesByLine.set(code, Array.isArray(buses) ? buses.slice() : []);
    inst.redrawLineBuses(code);
  }

  applyVehicleSnapshot(vehicles) {
    const inst = this.mapInstance;
    if (!inst.map || !Array.isArray(vehicles) || vehicles.length === 0) return;
    const byLine = new Map();
    for (const v of vehicles) {
      const code = canonicalLineCode(v?.lineCode || v?.lineId);
      if (!code) continue;
      if (!byLine.has(code)) byLine.set(code, []);
      byLine.get(code).push(v);
    }
    for (const [code, list] of byLine.entries()) {
      if (!inst.lineGeometries.has(code) && list.some(v => v && v.isSpecialService)) {
        inst.lineGeometries.set(code, { color: SPECIAL_SERVICE_COLOR, name: '', primary: [], secondary: [] });
      }
      const previous = inst.busesByLine.get(code) || [];
      const incomingKeys = new Set(list.map(networkBusMarkerKey));
      const carried = previous.filter(b =>
        isStreamBlindBus(b) && !incomingKeys.has(networkBusMarkerKey(b)) && isCarriedEntryValid(b));
      inst.busesByLine.set(code, [...list, ...carried]);
      inst.redrawLineBuses(code);
    }
  }

  _setBusMarker(code, key, entry) {
    const inst = this.mapInstance;
    const lineCode = canonicalLineCode(code) || String(code || '').trim();
    entry.lineCode = lineCode;
    inst.busMarkersMap.set(key, entry);
    if (!inst.busKeysByLine) inst.busKeysByLine = new Map();
    let keys = inst.busKeysByLine.get(lineCode);
    if (!keys) { keys = new Set(); inst.busKeysByLine.set(lineCode, keys); }
    keys.add(key);
  }

  _deleteBusMarker(key, code = null) {
    const inst = this.mapInstance;
    const existing = inst.busMarkersMap.get(key);
    if (existing?.marker && inst.busLayer) inst.busLayer.removeLayer(existing.marker);
    inst.busMarkersMap.delete(key);
    const lineCode = code || existing?.lineCode || String(key).split('|')[0];
    const keys = inst.busKeysByLine?.get(lineCode);
    if (keys) {
      keys.delete(key);
      if (keys.size === 0) inst.busKeysByLine.delete(lineCode);
    }
  }

  _clearBusMarkers() {
    const inst = this.mapInstance;
    inst.busMarkersMap.clear();
    inst.busKeysByLine?.clear();
  }

  redrawLineBuses(code) {
    const inst = this.mapInstance;
    const geom = inst.lineGeometries.get(code);
    if (!geom) return;
    const lineCode = canonicalLineCode(code) || String(code || '').trim();
    const buses = inst.busesByLine.get(code) || [];
    const now = Date.now();
    const liveKeys = new Set();
    const { ring, liveDot, estDot, neutral } = inst.themeTokens();
    const radius = inst._vehRadius || vehicleRadiusForZoom(inst.map.getZoom());

    for (const bus of buses) {
      const key = networkBusMarkerKey(bus);
      if (!key.endsWith('|') && key !== '|') liveKeys.add(key);

      const bLat = bus.lat !== undefined ? bus.lat : bus.latitude;
      const bLon = bus.lon !== undefined ? bus.lon : bus.longitude;
      if (bLat === undefined || bLon === undefined || bLat === null || bLon === null) continue;
      const lat = Number(bLat);
      const lon = Number(bLon);
      if (!Number.isFinite(lat) || !Number.isFinite(lon)) continue;

      const isReturn = String(bus.direction) === '1' || bus.direction === 1;
      const targetPolyline = (isReturn && geom.secondary && geom.secondary.length > 1)
        ? geom.secondary
        : (geom.primary && geom.primary.length > 1 ? geom.primary : []);
      const followRoute = !bus.offRoute && targetPolyline.length > 1;
      const existing = inst.busMarkersMap.get(key);
      let snapped = { lat, lon, bearing: bus.bearing || 0 };
      if (followRoute) {
        const hintIndex = (existing && existing.targetPolyline === targetPolyline && Number.isInteger(existing._segIdx)) ? existing._segIdx : -1;
        snapped = inst.snapToPolyline(lat, lon, targetPolyline, hintIndex);
      }

      const isGhost = isGhostBus(bus);
      const isEst = Boolean(bus.isEstimated);
      const reportedBearing = (bus.bearing !== undefined && bus.bearing !== null && Number.isFinite(Number(bus.bearing))) ? Number(bus.bearing) : null;
      const roadBearing = (snapped.bearing !== undefined && snapped.bearing !== null && Number.isFinite(Number(snapped.bearing))) ? Number(snapped.bearing) : null;
      const bearingAngle = Math.round(reportedBearing !== null ? reportedBearing : (roadBearing !== null ? roadBearing : 0));
      const isHeadingWest = bearingAngle > 180 && bearingAngle < 360;

      const pinBg = geom.color || neutral;
      const pinInk = TransitUtils?.contrastInk ? TransitUtils.contrastInk(pinBg) : ring;
      const dotColor = (isGhost || isEst) ? estDot : liveDot;
      const popupOpts = {
        isGhost, isEst, isSecDir: isReturn && geom.secondary && geom.secondary.length > 1,
        busColor: geom.color, snapped, bearingAngle, lineCode: code, showLineLink: !bus.isSpecialService
      };

      if (existing) {
        existing.busData = bus; existing.popupOpts = popupOpts;
        existing.targetLat = snapped.lat; existing.targetLon = snapped.lon;
        existing._segIdx = followRoute ? (snapped.index ?? -1) : -1;
        existing.targetBearing = bearingAngle; existing.reportedBearing = reportedBearing;
        existing.targetPolyline = followRoute ? targetPolyline : null; existing.lastUpdated = now;
        if (bus.isTerminalLayover) existing.marker.setLatLng([snapped.lat, snapped.lon]);
        if (existing.isGhost !== isGhost || existing.isEst !== isEst || existing.pinBg !== pinBg || existing.ring !== ring) {
          existing.marker.setStyle({
            color: ring, fillColor: pinBg, fillOpacity: isGhost ? 0.82 : 0.96, dashArray: null,
            _ink: pinInk, _dotColor: dotColor, _ringColor: ring, _stale: false, _label: code
          });
          existing.isGhost = isGhost; existing.isEst = isEst; existing.pinBg = pinBg; existing.ring = ring;
        }
        if (existing.marker.isPopupOpen()) existing.marker.setPopupContent(inst.buildBusPopupHtml(bus, popupOpts));
        continue;
      }

      const entry = {
        marker: null, lineCode, busData: bus, popupOpts, isGhost, isEst, pinBg, ring,
        targetLat: snapped.lat, targetLon: snapped.lon, _segIdx: followRoute ? (snapped.index ?? -1) : -1,
        targetBearing: bearingAngle, reportedBearing, currentBearing: bearingAngle, isFacingWest: isHeadingWest,
        lastUpdated: now, subpath: null, targetPolyline: followRoute ? targetPolyline : null,
        wrapEl: null, ringEl: null, pinEl: null, dotEl: null, coneEl: null, iconEl: null
      };
      const marker = L.circleMarker([snapped.lat, snapped.lon], {
        renderer: inst.busCanvas, radius, color: ring, weight: 2, opacity: 0.95,
        fillColor: pinBg, fillOpacity: isGhost ? 0.82 : 0.96, dashArray: null,
        _shape: 'bus', _ink: pinInk, _dotColor: dotColor, _ringColor: ring, _stale: false, _label: code
      });
      if (inst.isLineVisible(code)) marker.addTo(inst.busLayer);
      marker.bindPopup(() => inst.buildBusPopupHtml(entry.busData, entry.popupOpts), { ...POPUP_OPTS, maxHeight: 520 });
      entry.marker = marker;
      inst._setBusMarker(lineCode, key, entry);
    }

    const lineKeys = inst.busKeysByLine?.get(lineCode);
    if (lineKeys) {
      for (const key of lineKeys) {
        if (liveKeys.has(key)) continue;
        const obj = inst.busMarkersMap.get(key);
        if (!obj) { inst._deleteBusMarker(key, lineCode); continue; }
        if (now - (obj.lastUpdated || now) <= 90000) continue;
        inst._deleteBusMarker(key, lineCode);
      }
    }
  }

  fleetCounts() {
    const inst = this.mapInstance;
    let live = 0;
    let estimated = 0;
    for (const [code, buses] of inst.busesByLine.entries()) {
      if (!inst.isLineVisible(code)) continue;
      for (const b of buses) {
        if (isGhostBus(b) || b.isEstimated) estimated++;
        else live++;
      }
    }
    for (const obj of inst.movMarkers.values()) {
      if (obj.isLiveGps) live++;
      else estimated++;
    }
    return { live, estimated, total: live + estimated };
  }
}
