// All-lines network map for the landing screen — core orchestrator class,
// panes/canvas, catalog & rail-route setup, and route click hit-testing.

import { TransitUtils } from '../../shared/utils.js';
import { ArriboI18n } from '../../i18n/i18n.js';
import { ensureScreenStore } from '../../shared/screenStore.js';
import { TransitMap } from './map-core.js';
import { getMapHandlers } from './map-store.js';
import {
  canonicalLineCode,
  CATALONIA_CENTER,
  CATALONIA_ZOOM,
  createVehicleCanvas,
  decodePolyline5,
  vehicleRadiusForZoom,
  NetworkMapHelpers
} from './network-helpers.js';
import { NETWORK_STATE_KEYS, createNetworkStore } from './network-store.js';
import { NetworkRoutesController } from './network-routes.js';
import { NetworkVehiclesController } from './network-vehicles.js';
import { buildTrainPopupHtml, buildMoventisPopupHtml } from './network-popups.js';

export class NetworkMap extends TransitMap {
  get netStore() {
    if (!this._netStore) {
      this._netStore = ensureScreenStore(this, createNetworkStore, NETWORK_STATE_KEYS, '_netStore');
    }
    return this._netStore;
  }

  get routesCtrl() {
    return (this._routesCtrl ??= new NetworkRoutesController({ mapInstance: this, store: this.netStore }));
  }

  get netVehiclesCtrl() {
    return (this._netVehiclesCtrl ??= new NetworkVehiclesController({ mapInstance: this, store: this.netStore }));
  }

  initMap() {
    // Initialize NetworkMap's explicit state store before setting fields.
    void this.netStore;

    if (typeof L === 'undefined') {
      console.warn('Leaflet not loaded yet.');
      return;
    }

    this.map = L.map(this.containerId, {
      zoomControl: true,
      scrollWheelZoom: true,
      preferCanvas: true,
      fadeAnimation: true,
      zoomAnimation: true
    }).setView(CATALONIA_CENTER, CATALONIA_ZOOM);

    this.operatorNames = this.operatorNames || new Map();
    this.routeCanvas = L.canvas({ padding: 0.5, tolerance: 0 });
    this.vehicleCanvas = createVehicleCanvas({ padding: 0.5, tolerance: 6 });
    const busPane = typeof this.map.createPane === 'function' ? this.map.createPane('busPane') : null;
    if (busPane?.style) {
      busPane.style.zIndex = '410';
      busPane.style.pointerEvents = 'none';
    }
    this.busCanvas = createVehicleCanvas({
      ...(busPane ? { pane: 'busPane' } : {}),
      padding: 0.5,
      tolerance: 6
    });
    this.railRouteLayer = L.featureGroup().addTo(this.map);
    this.railRoutes = [];
    this.catalogMeta = new Map();
    this._lastPopupAt = 0;
    this.allBusRoutesShown = false;
    this.routeLayer = L.featureGroup().addTo(this.map);
    this.stopLayer = L.layerGroup().addTo(this.map);
    this.busLayer = L.layerGroup().addTo(this.map);
    this.trainLayer = L.layerGroup().addTo(this.map);
    this.trainMarkers = new Map();
    this.movLayer = L.layerGroup().addTo(this.map);
    this.movMarkers = new Map();
    this.movFeed = null;
    this.trainColors = new Map();
    this.trainLineRefs = new Map();
    this.trainFeed = null;
    this.userFilter = { hiddenModes: new Set(), hiddenOps: new Set(), onlyLines: new Set() };

    this.lineGeometries = new Map();
    this.lineLayers = new Map();
    this.lineCatalog = [];
    this.busesByLine = new Map();
    this.busKeysByLine = new Map();
    this.lineFilter = 'all';
    this.directionalArrowMarkers = [];
    this.hasFittedNetworkBounds = false;
    this.networkSeq = 0;

    this.updateTileLayer();
    this.setupResizeObserver();

    const applyZoomClass = () => {
      const z = this.map.getZoom();
      const r = vehicleRadiusForZoom(z);
      if (r !== this._vehRadius) {
        this._vehRadius = r;
        for (const obj of this.trainMarkers.values()) obj.marker.setRadius(r);
        for (const obj of this.movMarkers.values()) obj.marker.setRadius(r);
        for (const obj of this.busMarkersMap.values()) obj.marker.setRadius(r);
        if (this.vehicleCanvas?._ctx && typeof this.vehicleCanvas._redraw === 'function') this.vehicleCanvas._redraw();
        if (this.busCanvas?._ctx && typeof this.busCanvas._redraw === 'function') this.busCanvas._redraw();
      }
    };
    this.map.on('zoomend', () => {
      applyZoomClass();
      this.applyLineVisibility();
      this.renderRailRoutes();
    });
    this._routeMoveTimer = null;
    this.map.on('moveend', () => {
      if (this._routeMoveTimer) clearTimeout(this._routeMoveTimer);
      this._routeMoveTimer = setTimeout(() => {
        this._routeMoveTimer = null;
        this.renderRailRoutes();
      }, 120);
    });
    applyZoomClass();

    this.map.on('popupopen', (e) => {
      this._lastPopupAt = Date.now();
      this.panPopupIntoView(e.popup);
      const root = e.popup.getElement();
      if (!root || root._arriboPopupBound) return;
      root._arriboPopupBound = true;
      root.addEventListener('click', (ev) => {
        const handlers = getMapHandlers();
        const shareBtn = ev.target.closest('[data-share-vehicle]');
        if (shareBtn) {
          handlers.shareLiveBus?.(shareBtn.dataset.shareVehicle, shareBtn.dataset.shareLine);
          return;
        }
        const railBtn = ev.target.closest('[data-open-rail-line]');
        if (railBtn) {
          handlers.switchLine?.(railBtn.dataset.openRailLine);
          return;
        }
        const lineBtn = ev.target.closest('[data-open-line]');
        if (lineBtn) {
          const code = String(lineBtn.dataset.openLine || '').trim();
          if (code) handlers.openLineFromNetwork?.(code);
        }
      });
    });

    this.map.on('click', (e) => {
      this.handleRouteClick(e);
    });
  }

  setLineCatalog(lines) {
    if (!Array.isArray(lines) || lines.length === 0) return;
    this.lineCatalog = lines.map(l => ({
      code: canonicalLineCode(l.code || l.id) || String(l.code || l.id || '').toUpperCase(),
      name: l.name || '',
      color: l.color || '#009485'
    })).filter(l => l.code);

    this.geometriesLoaded = false;
    this.renderLegend();
  }

  setTrainCatalog(lines) {
    this.trainColors.clear();
    this.trainLineRefs.clear();
    this.catalogMeta.clear();
    for (const l of Array.isArray(lines) ? lines : []) {
      if (!l || !l.agencyId) continue;
      const refKey = l.lineRef || `${l.agencyId}:${l.id || l.code}`;
      const codeKey = `${l.agencyId}:${l.code || l.id}`;
      const meta = {
        code: l.code || l.id || '',
        name: l.name || '',
        agency: l.agency || l.agencyId,
        mode: l.mode || '',
        color: typeof l.color === 'string' ? l.color.trim() : '',
        textColor: typeof l.textColor === 'string' ? l.textColor.trim() : '',
        lineRef: refKey,
        openable: Boolean(l.openable)
      };
      this.catalogMeta.set(refKey, meta);
      if (codeKey !== refKey && !this.catalogMeta.has(codeKey)) this.catalogMeta.set(codeKey, meta);
      if (l.openable && l.lineRef) {
        this.trainLineRefs.set(refKey, l.lineRef);
        if (codeKey !== refKey && !this.trainLineRefs.has(codeKey)) this.trainLineRefs.set(codeKey, l.lineRef);
      }
      if (typeof l.color !== 'string') continue;
      if (!/^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i.test(l.color.trim())) continue;
      this.trainColors.set(refKey, l.color.trim());
      if (codeKey !== refKey && !this.trainColors.has(codeKey)) this.trainColors.set(codeKey, l.color.trim());
    }
    this.renderTrains();
  }

  decodePolyline5(str) {
    return decodePolyline5(str);
  }

  setRailRoutes(lines) {
    if (!this.map || !this.railRouteLayer) return;
    this.railRouteLayer.clearLayers();
    this.railRoutes = [];
    for (const l of Array.isArray(lines) ? lines : []) {
      const path = typeof l?.enc === 'string' && l.enc
        ? this.decodePolyline5(l.enc)
        : (Array.isArray(l?.path) ? l.path.filter(p => Array.isArray(p) && Number.isFinite(p[0]) && Number.isFinite(p[1])) : []);
      if (path.length < 2 || !l.agencyId || !l.code) continue;
      const color = typeof l.color === 'string' && /^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i.test(l.color) ? l.color : '#007a5a';
      const polyline = L.polyline(path, {
        renderer: this.routeCanvas,
        color,
        weight: 2.5,
        opacity: 0.7,
        smoothFactor: 1.8,
        dashArray: l.fromStops ? '6 6' : null,
        interactive: false
      });
      const mode = typeof l.mode === 'string' && l.mode ? l.mode : (l.agencyId === 'renfe_rodalies' || l.agencyId === 'fgc' ? 'rail' : 'bus');
      const lineRef = l.lineRef || `${l.agencyId}:${l.code}`;
      this.railRoutes.push({ lineRef, agencyId: l.agencyId, code: l.code, mode, color, path, polyline, bounds: polyline.getBounds() });
    }
    this.renderRailRoutes();
  }

  handleRouteClick(e) {
    if (!this.map || !e?.latlng) return;
    if (Date.now() - this._lastPopupAt < 140) return;

    const clickPt = this.map.latLngToLayerPoint(e.latlng);

    if (this.busLayer && this.busMarkersMap.size > 0) {
      const hitRadius = (this._vehRadius || vehicleRadiusForZoom(this.map.getZoom())) + 6;
      let bestBus = null;
      let bestDist = hitRadius;
      for (const obj of this.busMarkersMap.values()) {
        if (!obj?.marker || !this.busLayer.hasLayer(obj.marker)) continue;
        const ll = obj.marker.getLatLng?.();
        if (!ll) continue;
        const pt = this.map.latLngToLayerPoint(ll);
        const d = Math.hypot(clickPt.x - pt.x, clickPt.y - pt.y);
        if (d <= bestDist) {
          bestDist = d;
          bestBus = obj.marker;
        }
      }
      if (bestBus && typeof bestBus.openPopup === 'function') {
        bestBus.openPopup();
        return;
      }
    }

    const maxPx = 11;
    const pt2 = L.point(clickPt.x + maxPx, clickPt.y + maxPx);
    const ll2 = this.map.layerPointToLatLng(pt2);
    const dLat = Math.abs(ll2.lat - e.latlng.lat);
    const dLon = Math.abs(ll2.lng - e.latlng.lng);
    const clickBox = L.latLngBounds(
      [e.latlng.lat - dLat, e.latlng.lng - dLon],
      [e.latlng.lat + dLat, e.latlng.lng + dLon]
    );

    const minDistToPath = (pts) => {
      if (!Array.isArray(pts) || pts.length < 2) return Infinity;
      let best = Infinity;
      let prev = this.map.latLngToLayerPoint(pts[0]);
      for (let i = 1; i < pts.length; i++) {
        const cur = this.map.latLngToLayerPoint(pts[i]);
        const d = L.LineUtil.pointToSegmentDistance(clickPt, prev, cur);
        if (d < best) best = d;
        prev = cur;
      }
      return best;
    };

    const hits = [];
    const seen = new Set();

    for (const [code, layers] of this.lineLayers.entries()) {
      if (!this.routeLayer.hasLayer(layers.routes)) continue;
      if (layers.bounds && !layers.bounds.intersects(clickBox)) continue;
      let dist = Infinity;
      for (const pts of layers.paths || []) {
        const d = minDistToPath(pts);
        if (d < dist) dist = d;
      }
      if (dist <= maxPx) {
        const key = `mataro:${code}`;
        if (!seen.has(key)) {
          seen.add(key);
          const meta = this.lineCatalog.find(l => l.code === code) || {};
          hits.push({
            dist, isMataro: true, code, name: meta.name || code,
            agency: 'Mataró Bus', color: meta.color || layers.color || '#007a5a', openKey: code
          });
        }
      }
    }

    for (const r of this.railRoutes || []) {
      if (!this.railRouteLayer.hasLayer(r.polyline)) continue;
      if (r.bounds && !r.bounds.intersects(clickBox)) continue;
      const dist = minDistToPath(r.path);
      if (dist <= maxPx) {
        const key = r.lineRef || `${r.agencyId}:${r.code}`;
        if (!seen.has(key)) {
          seen.add(key);
          const meta = this.catalogMeta.get(key) || this.catalogMeta.get(`${r.agencyId}:${r.code}`) || {};
          hits.push({
            dist, isMataro: false, code: meta.code || r.code, name: meta.name || r.code,
            agency: meta.agency || r.agencyId, color: meta.color || r.color || '#007a5a',
            openKey: meta.lineRef || key, openable: meta.openable !== false
          });
        }
      }
    }

    if (hits.length === 0) return;
    hits.sort((a, b) => a.dist - b.dist);
    const top = hits.slice(0, 6);
    const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
    const esc = TransitUtils.esc;

    const headerHtml = top.length > 1
      ? `<div class="netmap-route-popup-head">${esc(t('netMap.routePopupMulti', { n: top.length }))}</div>`
      : '';
    const rowsHtml = top.map(h => {
      const attr = h.isMataro
        ? `data-open-line="${esc(h.openKey)}"`
        : (h.openable ? `data-open-rail-line="${esc(h.openKey)}"` : '');
      const actionHtml = attr
        ? `<button type="button" class="netmap-route-popup-open" ${attr}>${esc(t('netMap.routePopupOpen'))}</button>`
        : '';
      const ink = TransitUtils?.contrastInk ? TransitUtils.contrastInk(h.color) : '#ffffff';
      return `
        <div class="netmap-route-popup-row">
          <span class="netmap-route-popup-badge" style="background:${esc(h.color)};color:${esc(ink)};">${esc(h.code)}</span>
          <div class="netmap-route-popup-info">
            <div class="netmap-route-popup-name">${esc(h.name)}</div>
            <div class="netmap-route-popup-agency">${esc(h.agency)}</div>
          </div>
          ${actionHtml}
        </div>`;
    }).join('');

    L.popup({ maxWidth: 300, className: 'netmap-route-leaflet-popup' })
      .setLatLng(e.latlng)
      .setContent(`<div class="netmap-route-popup">${headerHtml}${rowsHtml}</div>`)
      .openOn(this.map);
  }

  destroy() {
    if (this._routeMoveTimer) { clearTimeout(this._routeMoveTimer); this._routeMoveTimer = null; }
    if (this._legendFrame) { cancelAnimationFrame(this._legendFrame); this._legendFrame = null; }
    if (this.resizeObserver) { try { this.resizeObserver.disconnect(); } catch {} this.resizeObserver = null; }
    if (this.map) { try { this.map.remove(); } catch {} this.map = null; }
    this.busCanvas = null;
    this.vehicleCanvas = null;
    this.routeCanvas = null;
    this._clearBusMarkers();
    this.trainMarkers.clear();
    this.movMarkers.clear();
    this.lineGeometries.clear();
    this.lineLayers.clear();
    this.busesByLine.clear();
    this.railRoutes = [];
  }

  setTheme(theme) {
    super.setTheme(theme);
    this.routesCtrl.syncThemeStyles();
  }

  clearAllBusMarkers() {
    super.clearAllBusMarkers();
    this.busKeysByLine?.clear();
  }

  // Controller delegations — Routes & Filters
  setAllBusRoutesShown(...args) { return this.routesCtrl.setAllBusRoutesShown(...args); }
  renderRailRoutes(...args) { return this.routesCtrl.renderRailRoutes(...args); }
  isRailLineVisible(...args) { return this.routesCtrl.isRailLineVisible(...args); }
  applyTrains(...args) { return this.routesCtrl.applyTrains(...args); }
  setUserFilter(...args) { return this.routesCtrl.setUserFilter(...args); }
  railFilterOpen(...args) { return this.routesCtrl.railFilterOpen(...args); }
  trainsVisible(...args) { return this.routesCtrl.trainsVisible(...args); }
  themeTokens(...args) { return this.routesCtrl.themeTokens(...args); }
  setOperatorNames(...args) { return this.routesCtrl.setOperatorNames(...args); }
  loadLineGeometry(...args) { return this.routesCtrl.loadLineGeometry(...args); }
  drawLineGeometry(...args) { return this.routesCtrl.drawLineGeometry(...args); }
  setLineFilter(...args) { return this.routesCtrl.setLineFilter(...args); }
  isLineVisible(...args) { return this.routesCtrl.isLineVisible(...args); }
  applyLineVisibility(...args) { return this.routesCtrl.applyLineVisibility(...args); }
  fitToNetwork(...args) { return this.routesCtrl.fitToNetwork(...args); }
  panPopupIntoView(...args) { return this.routesCtrl.panPopupIntoView(...args); }

  // Controller delegations — Vehicles & Legend
  renderTrains(...args) { return this.netVehiclesCtrl.renderTrains(...args); }
  applyMoventis(...args) { return this.netVehiclesCtrl.applyMoventis(...args); }
  renderMoventis(...args) { return this.netVehiclesCtrl.renderMoventis(...args); }
  trainCounts(...args) { return this.netVehiclesCtrl.trainCounts(...args); }
  renderLegend(...args) { return this.netVehiclesCtrl.renderLegend(...args); }
  renderLegendNow(...args) { return this.netVehiclesCtrl.renderLegendNow(...args); }
  applyLineVehicles(...args) { return this.netVehiclesCtrl.applyLineVehicles(...args); }
  applyVehicleSnapshot(...args) { return this.netVehiclesCtrl.applyVehicleSnapshot(...args); }
  _setBusMarker(...args) { return this.netVehiclesCtrl._setBusMarker(...args); }
  _deleteBusMarker(...args) { return this.netVehiclesCtrl._deleteBusMarker(...args); }
  _clearBusMarkers(...args) { return this.netVehiclesCtrl._clearBusMarkers(...args); }
  redrawLineBuses(...args) { return this.netVehiclesCtrl.redrawLineBuses(...args); }
  fleetCounts(...args) { return this.netVehiclesCtrl.fleetCounts(...args); }
}

export { NetworkMapHelpers, buildTrainPopupHtml, buildMoventisPopupHtml };
