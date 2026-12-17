// Leaflet Map Module for Multi-Line Transit Platform (C-10 + Mataró Bus)
// Core TransitMap orchestrator: lifecycle, i18n relabeling, geolocation, tile layer, snapping & arrows.

import { TransitUtils } from '../../shared/utils.js';
import { ensureScreenStore } from '../../shared/screenStore.js';
import {
  escHtml,
  mapT,
  mapDistanceMeters,
  mapBearing,
  snapStopToPolyline,
  CANONICAL_BUS_ICON_INNER_SVG,
  TRAIN_ICON_INNER_SVG,
  METRO_ICON_INNER_SVG,
  TRAM_ICON_INNER_SVG,
  vehicleIconForMode,
  TransitMapHelpers
} from './map-helpers.js';
import {
  MAP_STATE_KEYS,
  createMapStore,
  getMapHandlers,
  registerMapHandlers
} from './map-store.js';
import { MapStopsController } from './map-stops.js';
import { MapItineraryController } from './map-itinerary.js';
import { MapVehiclesController } from './map-vehicles.js';

export class TransitMap {
  constructor(containerId) {
    ensureScreenStore(this, createMapStore, MAP_STATE_KEYS);
    this.containerId = containerId;
    this.initMap();
  }

  get store() {
    return ensureScreenStore(this, createMapStore, MAP_STATE_KEYS);
  }

  get stopsCtrl() {
    return (this._stopsCtrl ??= new MapStopsController({ mapInstance: this, store: this.store }));
  }

  get itineraryCtrl() {
    return (this._itineraryCtrl ??= new MapItineraryController({ mapInstance: this, store: this.store }));
  }

  get vehiclesCtrl() {
    return (this._vehiclesCtrl ??= new MapVehiclesController({ mapInstance: this, store: this.store }));
  }

  initMap() {
    if (typeof L === 'undefined') {
      console.warn('Leaflet not loaded yet.');
      return;
    }

    // Centered along the coastal corridor / Mataró
    this.map = L.map(this.containerId, {
      zoomControl: true,
      scrollWheelZoom: true,
      preferCanvas: true,
      fadeAnimation: true,
      zoomAnimation: true
    }).setView(TransitUtils?.serviceArea?.()?.center || [41.54, 2.44], TransitUtils?.serviceArea?.()?.zoom || 13);

    this.trafficLayerGroup = L.layerGroup().addTo(this.map);
    this.itineraryLayerGroup = L.layerGroup().addTo(this.map);
    this.updateTileLayer();
    this.setupResizeObserver();
    this.requestUserLocation();

    this._onLang = () => this.onLangChange();
    document.addEventListener('arribo:lang', this._onLang);

    // Delegated handler replacing inline onclick in map popups (CSP compliance)
    this.map.on('popupopen', (e) => {
      const root = e.popup.getElement();
      if (!root || root._arriboPopupBound) return;
      root._arriboPopupBound = true;
      root.addEventListener('click', (ev) => {
        const shareBtn = ev.target.closest('[data-share-vehicle]');
        if (shareBtn) {
          getMapHandlers().shareLiveBus?.(shareBtn.dataset.shareVehicle, shareBtn.dataset.shareLine);
        }
      });
    });

    // One-time zoomend handler for itinerary badge repositioning (A006);
    // guarded so it's a no-op outside itinerary mode.
    this.map.on('zoomend', () => {
      if (this.isItineraryMode) this.layoutItineraryBadges();
    });
  }

  onLangChange() {
    if (this._lastGeometryInfo) {
      this.updateRouteSourceBadge(this._lastGeometryInfo);
    }
    const locBadge = document.getElementById('user-location-badge');
    if (this._lastLocHintState && locBadge && locBadge.style.display !== 'none') {
      this.showLocationPermissionHint(this._lastLocHintState);
    }
    if (this.isItineraryMode && this._lastItinerary && !getMapHandlers().isPlannerScreen) {
      this.renderItinerary(this._lastItinerary, { fitBounds: false });
    }
    for (const marker of this.stopMarkers || []) {
      const meta = marker?._stopMeta;
      if (!meta) continue;
      const stopLabel = this.buildStopAriaLabel({ name: meta.name }, meta.seq, {
        isCancelled: meta.isCancelled,
        isSecondary: false
      });
      this.applyMarkerAccessibleName(marker, stopLabel);
    }
    for (const marker of this.secondaryStopMarkers || []) {
      const meta = marker?._stopMeta;
      if (!meta) continue;
      const stopLabel = this.buildStopAriaLabel({ name: meta.name }, meta.seq, {
        isCancelled: false,
        isSecondary: true
      });
      this.applyMarkerAccessibleName(marker, stopLabel);
    }
    for (const [, obj] of this.busMarkersMap.entries()) {
      if (obj.marker && obj.busData && obj.popupCtx) {
        obj.marker.setPopupContent(this.buildBusPopupHtml(obj.busData, obj.popupCtx));
        const vehicleLabel = this.buildVehicleAriaLabel(obj.busData, obj.popupCtx);
        this.applyMarkerAccessibleName(obj.marker, vehicleLabel);
      }
    }
  }

  applyMarkerAccessibleName(marker, label) {
    if (!marker || !label) return;
    if (marker.options) marker.options.title = label;
    const el = marker.getElement ? marker.getElement() : null;
    if (el) {
      if (el.getAttribute('aria-label') !== label) el.setAttribute('aria-label', label);
      if (el.getAttribute('title') !== label) el.setAttribute('title', label);
    }
  }

  buildStopAriaLabel(stop, seq, { isCancelled = false, isSecondary = false } = {}) {
    const name = String(stop?.name || stop?.id || stop?.code || '').trim();
    const seqStr = String(seq || '');
    if (isCancelled) return mapT('map.stop.ariaCancelled', { seq: seqStr, name }, `Parada ${seqStr}: ${name}, fora de servei`);
    if (isSecondary) return mapT('map.stop.ariaDir2', { seq: seqStr, name }, `Parada ${seqStr}: ${name} (Sentit 2)`);
    return mapT('map.stop.ariaLabel', { seq: seqStr, name }, `Parada ${seqStr}: ${name}`);
  }

  buildVehicleAriaLabel(bus, ctx = {}) {
    const isPredEst = bus && (bus.positionSource === 'stop_predictions' || bus.positionSource === 'gps_extrapolated');
    const isGhost = Boolean(ctx.isGhost) && !isPredEst;
    const isEst = Boolean(ctx.isEst !== undefined ? ctx.isEst : bus?.isEstimated);
    const lineBadge = String(bus?.lineCode || bus?.lineId || ctx.lineCode || this.currentLineId || '').trim();
    const busDisplayId = String(bus?.vehicleRef || bus?.vehicleId || '').trim();

    let status;
    if (isGhost) status = mapT('map.vehicle.statusTimetable', null, 'horari programat');
    else if (bus?.isTerminalLayover) status = mapT('map.vehicle.statusLayover', null, 'aturat a capçalera');
    else if (isEst) status = mapT('map.vehicle.statusEstimated', null, 'posició estimada');
    else status = mapT('map.vehicle.statusLive', null, 'en directe');

    if (lineBadge && busDisplayId) {
      return mapT('map.vehicle.ariaLabel', { line: lineBadge, id: busDisplayId, status }, `Vehicle línia ${lineBadge}, #${busDisplayId}, ${status}`);
    }
    const lineOrId = lineBadge || busDisplayId || 'Bus';
    return mapT('map.vehicle.ariaLabelNoId', { line: lineOrId, status }, `Vehicle línia ${lineOrId}, ${status}`);
  }

  requestUserLocation() {
    if (!this.map) return;
    try {
      if (sessionStorage.getItem('arribo_loc_hint_dismissed') === '1') return;
    } catch {}
    if (!navigator.geolocation || !window.isSecureContext) {
      this.showLocationPermissionHint(!window.isSecureContext ? 'insecure' : 'unsupported');
      return;
    }
    navigator.geolocation.getCurrentPosition(
      (pos) => {
        this.hideLocationPermissionHint();
        this.renderUserLocationMarker(pos.coords.latitude, pos.coords.longitude, pos.coords.accuracy);
      },
      (err) => {
        this.showLocationPermissionHint(err && err.code === 1 ? 'denied' : 'error');
      },
      { enableHighAccuracy: true, timeout: 10000, maximumAge: 60000 }
    );
  }

  renderUserLocationMarker(lat, lon, accuracyMeters = 0) {
    if (!this.map) return;
    if (this.userLocationMarker) {
      this.userLocationMarker.setLatLng([lat, lon]);
      if (this.userLocationAccuracyCircle) {
        if (accuracyMeters > 0) {
          this.userLocationAccuracyCircle.setLatLng([lat, lon]);
          this.userLocationAccuracyCircle.setRadius(Math.min(accuracyMeters, 500));
        } else {
          this.map.removeLayer(this.userLocationAccuracyCircle);
          this.userLocationAccuracyCircle = null;
        }
      }
      return;
    }
    const icon = L.divIcon({
      html: '<div class="user-location-dot"><div class="user-location-pulse"></div></div>',
      className: 'user-location-marker',
      iconSize: [22, 22],
      iconAnchor: [11, 11]
    });
    this.userLocationMarker = L.marker([lat, lon], {
      icon,
      zIndexOffset: 6000,
      interactive: false,
      keyboard: false
    }).addTo(this.map);
    if (Number.isFinite(accuracyMeters) && accuracyMeters > 0) {
      this.userLocationAccuracyCircle = L.circle([lat, lon], {
        radius: Math.min(accuracyMeters, 500),
        color: '#3b82f6',
        weight: 1,
        opacity: 0.35,
        fillColor: '#3b82f6',
        fillOpacity: 0.08,
        interactive: false
      }).addTo(this.map);
    }
  }

  showLocationPermissionHint(state = 'denied') {
    if (!this.map || !this.map.getContainer()) return;
    this._lastLocHintState = state;
    let badge = document.getElementById('user-location-badge');
    if (!badge) {
      badge = document.createElement('div');
      badge.id = 'user-location-badge';
      badge.className = 'user-location-badge';
      badge.setAttribute('role', 'status');
      const container = this.map.getContainer();
      container.appendChild(badge);
      badge.addEventListener('click', (e) => {
        if (e.target && e.target.closest('.user-location-badge-close')) {
          try { sessionStorage.setItem('arribo_loc_hint_dismissed', '1'); } catch {}
          badge.style.display = 'none';
          this._lastLocHintState = null;
          return;
        }
        if (e.target && e.target.closest('.user-location-badge-retry')) {
          badge.style.display = 'none';
          this.requestUserLocation();
        }
      });
    }
    const messages = {
      denied: mapT('map.loc.denied', null, '📍 Ubicació blocada: permet-la des del candau 🔒 de la barra d\'adreces del navegador'),
      insecure: mapT('map.loc.insecure', null, '📍 La geolocalització només funciona per HTTPS o localhost'),
      unsupported: mapT('map.loc.unsupported', null, '📍 El teu navegador no suporta geolocalització'),
      error: mapT('map.loc.error', null, '📍 Clica aquí per activar la teva ubicació al mapa')
    };
    const msg = messages[state] || messages.error;
    const closeAria = escHtml(mapT('map.loc.closeAria', null, 'Tanca l\'avís'));
    badge.innerHTML = `<button type="button" class="user-location-badge-retry">${escHtml(msg)}</button>` +
      `<button type="button" class="user-location-badge-close" aria-label="${closeAria}">✕</button>`;
    badge.style.display = 'flex';
  }

  hideLocationPermissionHint() {
    this._lastLocHintState = null;
    const badge = document.getElementById('user-location-badge');
    if (badge) badge.style.display = 'none';
  }

  setupResizeObserver() {
    const el = document.getElementById(this.containerId);
    if (!el || typeof ResizeObserver === 'undefined') return;
    this.resizeObserver = new ResizeObserver((entries) => {
      for (const entry of entries) {
        if (entry.contentRect && entry.contentRect.width > 0 && entry.contentRect.height > 0) {
          if (this.map) this.map.invalidateSize({ pan: false, debounceMoveend: true });
        }
      }
    });
    this.resizeObserver.observe(el);
  }

  destroy() {
    if (this._onLang) {
      document.removeEventListener('arribo:lang', this._onLang);
      this._onLang = null;
    }
    if (this.resizeObserver) {
      this.resizeObserver.disconnect();
      this.resizeObserver = null;
    }
    if (this.map) {
      this.clearAllBusMarkers();
      this.clearRouteOverlays();
      this.map.remove();
      this.map = null;
    }
    this.stopMarkers = [];
    this.secondaryStopMarkers = [];
    this.directionalArrowMarkers = [];
    this.busMarkersMap?.clear?.();
  }

  updateTileLayer() {
    if (!this.map) return;
    if (this.tileLayer) this.map.removeLayer(this.tileLayer);
    const tileUrl = TransitUtils.getTileLayerUrl(this.currentTheme);
    this.tileLayer = L.tileLayer(tileUrl, {
      attribution: '&copy; <a href="https://carto.com/">CARTO</a> &copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a>',
      subdomains: 'abcd',
      maxZoom: 19,
      keepBuffer: 2,
      updateWhenIdle: true,
      updateInterval: 150
    }).addTo(this.map);
  }

  setTheme(theme) {
    if (this.currentTheme === theme) return;
    this.currentTheme = theme;
    this.updateTileLayer();
  }

  calculateDistanceMeters(lat1, lon1, lat2, lon2) {
    return mapDistanceMeters(lat1, lon1, lat2, lon2);
  }

  calculateBearing(lat1, lon1, lat2, lon2) {
    return mapBearing(lat1, lon1, lat2, lon2);
  }

  snapToPolyline(lat, lon, polyline = this.activePolylineCoords, hintIndex = -1) {
    if (!polyline || polyline.length === 0) return { lat, lon, index: 0, bearing: 0 };
    if (polyline.length === 1) return { lat: polyline[0][0], lon: polyline[0][1], index: 0, bearing: 0 };

    const cosLat = Math.cos(lat * Math.PI / 180) || 0.75;
    const scanRange = (start, end) => {
      let minSq = Infinity;
      let bestIdx = start;
      let bestLat = polyline[start][0];
      let bestLon = polyline[start][1];
      let bestT = 0;

      for (let i = start; i <= end; i++) {
        const p1 = polyline[i];
        const p2 = polyline[i + 1];
        const x1 = p1[1], y1 = p1[0];
        const x2 = p2[1], y2 = p2[0];
        const dx = x2 - x1;
        const dy = y2 - y1;
        const lenSq = dx * dx + dy * dy;

        let t = 0;
        if (lenSq > 0) t = Math.max(0, Math.min(1, ((lon - x1) * dx + (lat - y1) * dy) / lenSq));
        const projX = x1 + t * dx;
        const projY = y1 + t * dy;
        const dLat = lat - projY;
        const dLon = (lon - projX) * cosLat;
        const sq = dLat * dLat + dLon * dLon;
        if (sq < minSq) {
          minSq = sq;
          bestIdx = i;
          bestLat = projY;
          bestLon = projX;
          bestT = t;
        }
      }
      const distM = Math.sqrt(minSq) * 111320;
      const bp1 = polyline[bestIdx];
      const bp2 = polyline[bestIdx + 1];
      return {
        lat: bestLat, lon: bestLon, index: bestIdx, t: bestT,
        bearing: this.calculateBearing(bp1[0], bp1[1], bp2[0], bp2[1]),
        distanceMeters: distM
      };
    };

    const maxSeg = polyline.length - 2;
    if (hintIndex >= 0 && polyline.length > 60) {
      const lo = Math.max(0, hintIndex - 15);
      const hi = Math.min(maxSeg, hintIndex + 30);
      const local = scanRange(lo, hi);
      if (local.distanceMeters < 60) return local;
    }
    return scanRange(0, maxSeg);
  }

  createDirectionalArrows(polylineCoords, color, spacingM = 800) {
    if (!polylineCoords || polylineCoords.length < 2) return [];
    const arrows = [];
    let accumulated = 0;

    for (let i = 0; i < polylineCoords.length - 1; i++) {
      const p1 = polylineCoords[i];
      const p2 = polylineCoords[i + 1];
      const d = this.calculateDistanceMeters(p1[0], p1[1], p2[0], p2[1]);
      accumulated += d;

      if (accumulated >= spacingM) {
        accumulated = 0;
        const midLat = (p1[0] + p2[0]) / 2;
        const midLon = (p1[1] + p2[1]) / 2;
        const bearing = this.calculateBearing(p1[0], p1[1], p2[0], p2[1]);
        const arrowHtml = `
          <div style="
            transform: rotate(${bearing}deg);
            color: ${color};
            font-size: 13px;
            font-weight: 900;
            line-height: 1;
            display: flex;
            align-items: center;
            justify-content: center;
            text-shadow: 0 0 3px #000, 0 0 6px #000;
            pointer-events: none;
            user-select: none;
          ">▲</div>
        `;
        const icon = L.divIcon({ html: arrowHtml, className: 'polyline-dir-arrow', iconSize: [14, 14], iconAnchor: [7, 7] });
        const marker = L.marker([midLat, midLon], { icon, interactive: false }).addTo(this.map);
        arrows.push(marker);
      }
    }
    return arrows;
  }

  // Controller delegations — Stops & Route Overlays
  renderStops(...args) { return this.stopsCtrl.renderStops(...args); }
  renderCongestionHeatmap(...args) { return this.stopsCtrl.renderCongestionHeatmap(...args); }
  clearCongestionHeatmap(...args) { return this.stopsCtrl.clearCongestionHeatmap(...args); }
  toggleTrafficHeatmap(...args) { return this.stopsCtrl.toggleTrafficHeatmap(...args); }
  applyStopTargetStyles(...args) { return this.stopsCtrl.applyStopTargetStyles(...args); }
  fitRouteBounds(...args) { return this.stopsCtrl.fitRouteBounds(...args); }
  clearRouteOverlays(...args) { return this.stopsCtrl.clearRouteOverlays(...args); }
  clearAll(...args) { return this.stopsCtrl.clearAll(...args); }
  updateRouteSourceBadge(...args) { return this.stopsCtrl.updateRouteSourceBadge(...args); }

  // Controller delegations — Itinerary
  renderItinerary(...args) { return this.itineraryCtrl.renderItinerary(...args); }
  openItineraryStopPopup(...args) { return this.itineraryCtrl.openItineraryStopPopup(...args); }
  layoutItineraryBadges(...args) { return this.itineraryCtrl.layoutItineraryBadges(...args); }
  clearItinerary(...args) { return this.itineraryCtrl.clearItinerary(...args); }

  // Controller delegations — Vehicles
  clearAllBusMarkers(...args) { return this.vehiclesCtrl.clearAllBusMarkers(...args); }
  busMarkerKey(...args) { return this.vehiclesCtrl.busMarkerKey(...args); }
  isBusSelected(...args) { return this.vehiclesCtrl.isBusSelected(...args); }
  highlightBus(...args) { return this.vehiclesCtrl.highlightBus(...args); }
  openBusPopup(...args) { return this.vehiclesCtrl.openBusPopup(...args); }
  buildBusPopupHtml(...args) { return this.vehiclesCtrl.buildBusPopupHtml(...args); }
  updateBusMarkers(...args) { return this.vehiclesCtrl.updateBusMarkers(...args); }
  stepBusAnimation(...args) { return this.vehiclesCtrl.stepBusAnimation(...args); }
  renderVehicleTrail(...args) { return this.vehiclesCtrl.renderVehicleTrail(...args); }
  clearVehicleTrail(...args) { return this.vehiclesCtrl.clearVehicleTrail(...args); }
  focusTargetStop(...args) { return this.vehiclesCtrl.focusTargetStop(...args); }
  invalidateSize(...args) { return this.vehiclesCtrl.invalidateSize(...args); }
}

export {
  snapStopToPolyline,
  CANONICAL_BUS_ICON_INNER_SVG,
  TRAIN_ICON_INNER_SVG,
  METRO_ICON_INNER_SVG,
  TRAM_ICON_INNER_SVG,
  vehicleIconForMode,
  TransitMapHelpers,
  registerMapHandlers
};
