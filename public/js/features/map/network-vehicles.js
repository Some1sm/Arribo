// NetworkMap Mataró bus fleet rendering, SSE snapshot merging, and fleet counts.

/** Staleness backstop for entries carried across a physical-only SSE snapshot. */
const CARRIED_ENTRY_TTL_MS = 150000;
/** Neutral slate for a special service: it has no catalog colour. */
const SPECIAL_SERVICE_COLOR = '#64748b';

function isGhostBus(bus) {
  return Boolean(bus && (bus.isGhostVehicle || bus.isTheoretical ||
    (bus.vehicleId && String(bus.vehicleId).startsWith('EST_'))));
}

function isStreamBlindBus(bus) {
  return isGhostBus(bus) || Boolean(bus && bus.isEstimated);
}

function carriedEntryAgeMs(bus) {
  const raw = bus.lastUpdate ?? bus.lastSeen ?? bus.observedAt ?? bus.recordedAt ?? bus.timestamp;
  if (raw === undefined || raw === null || raw === '') return NaN;
  const t = typeof raw === 'number' ? raw : Date.parse(raw);
  return Number.isFinite(t) ? t : NaN;
}

function isCarriedEntryValid(bus) {
  const t = carriedEntryAgeMs(bus);
  return !Number.isFinite(t) || (Date.now() - t) <= CARRIED_ENTRY_TTL_MS;
}

(function () {
  'use strict';

  const { canonicalLineCode, networkBusMarkerKey } = window.NetworkMapHelpers;

  Object.assign(window.NetworkMap.prototype, {
    // ----------------------------------------------------------------- buses

    /** Replaces the buses for one line from /api/line/L{n}?direction=both. */
    applyLineVehicles(lineCode, buses) {
      if (!this.map) return;
      const code = canonicalLineCode(lineCode);
      if (!code) return;
      this.busesByLine.set(code, Array.isArray(buses) ? buses.slice() : []);
      this.redrawLineBuses(code);
    },

    /** SSE top-up: merges physical-only stream vehicles while preserving ghosts & dead-reckoned buses. */
    applyVehicleSnapshot(vehicles) {
      if (!this.map || !Array.isArray(vehicles) || vehicles.length === 0) return;
      const byLine = new Map();
      for (const v of vehicles) {
        const code = canonicalLineCode(v?.lineCode || v?.lineId);
        if (!code) continue;
        if (!byLine.has(code)) byLine.set(code, []);
        byLine.get(code).push(v);
      }
      for (const [code, list] of byLine.entries()) {
        if (!this.lineGeometries.has(code) && list.some(v => v && v.isSpecialService)) {
          this.lineGeometries.set(code, { color: SPECIAL_SERVICE_COLOR, name: '', primary: [], secondary: [] });
        }
        const previous = this.busesByLine.get(code) || [];
        const incomingKeys = new Set(list.map(networkBusMarkerKey));
        const carried = previous.filter(b =>
          isStreamBlindBus(b) && !incomingKeys.has(networkBusMarkerKey(b)) && isCarriedEntryValid(b));
        this.busesByLine.set(code, [...list, ...carried]);
        this.redrawLineBuses(code);
      }
    },

    _setBusMarker(code, key, entry) {
      const lineCode = canonicalLineCode(code) || String(code || '').trim();
      entry.lineCode = lineCode;
      this.busMarkersMap.set(key, entry);
      if (!this.busKeysByLine) this.busKeysByLine = new Map();
      let keys = this.busKeysByLine.get(lineCode);
      if (!keys) { keys = new Set(); this.busKeysByLine.set(lineCode, keys); }
      keys.add(key);
    },

    _deleteBusMarker(key, code = null) {
      const existing = this.busMarkersMap.get(key);
      if (existing?.marker) {
        window.__ArriboShared?.clearMarkerPopupState?.(existing.marker);
        if (this.busLayer) this.busLayer.removeLayer(existing.marker);
      }
      this.busMarkersMap.delete(key);
      const lineCode = code || existing?.lineCode || String(key).split('|')[0];
      const keys = this.busKeysByLine?.get(lineCode);
      if (keys) {
        keys.delete(key);
        if (keys.size === 0) this.busKeysByLine.delete(lineCode);
      }
    },

    _clearBusMarkers() {
      for (const [, obj] of this.busMarkersMap.entries()) {
        if (obj?.marker) window.__ArriboShared?.clearMarkerPopupState?.(obj.marker);
      }
      this.busMarkersMap.clear();
      this.busKeysByLine?.clear();
    },

    clearAllBusMarkers() {
      window.TransitMap.prototype.clearAllBusMarkers.call(this);
      this.busKeysByLine?.clear();
    },

    /** Rebuilds the Canvas marker set for a single Mataró line on busCanvas. */
    redrawLineBuses(code) {
      const geom = this.lineGeometries.get(code);
      if (!geom) return;
      const lineCode = canonicalLineCode(code) || String(code || '').trim();
      const buses = this.busesByLine.get(code) || [];
      const now = Date.now();
      const liveKeys = new Set();
      const { ring, liveDot, estDot, neutral } = this.themeTokens();
      const radius = this._vehRadius || window.NetworkMapHelpers.vehicleRadiusForZoom(this.map.getZoom());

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
        const existing = this.busMarkersMap.get(key);
        let snapped = { lat, lon, bearing: bus.bearing || 0 };
        if (followRoute) {
          const hintIndex = (existing && existing.targetPolyline === targetPolyline && Number.isInteger(existing._segIdx)) ? existing._segIdx : -1;
          snapped = this.snapToPolyline(lat, lon, targetPolyline, hintIndex);
        }

        const isGhost = isGhostBus(bus);
        const isEst = Boolean(bus.isEstimated);
        const reportedBearing = (bus.bearing !== undefined && bus.bearing !== null && Number.isFinite(Number(bus.bearing))) ? Number(bus.bearing) : null;
        const roadBearing = (snapped.bearing !== undefined && snapped.bearing !== null && Number.isFinite(Number(snapped.bearing))) ? Number(snapped.bearing) : null;
        const bearingAngle = Math.round(reportedBearing !== null ? reportedBearing : (roadBearing !== null ? roadBearing : 0));
        const isHeadingWest = bearingAngle > 180 && bearingAngle < 360;

        const pinBg = geom.color || neutral;
        const pinInk = window.TransitUtils?.contrastInk ? window.TransitUtils.contrastInk(pinBg) : ring;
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
          if (existing.marker.isPopupOpen()) this.refreshBusPopup(existing.marker, bus, popupOpts, { onlyIfOpen: true });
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
          renderer: this.busCanvas, radius, color: ring, weight: 2, opacity: 0.95,
          fillColor: pinBg, fillOpacity: isGhost ? 0.82 : 0.96, dashArray: null,
          _shape: 'bus', _ink: pinInk, _dotColor: dotColor, _ringColor: ring, _stale: false, _label: code
        });
        if (this.isLineVisible(code)) marker.addTo(this.busLayer);
        marker.bindPopup(() => this.buildBusPopupHtml(entry.busData, entry.popupOpts), { ...window.NetworkMapHelpers.POPUP_OPTS, maxHeight: 520 });
        entry.marker = marker;
        this._setBusMarker(lineCode, key, entry);
      }

      const lineKeys = this.busKeysByLine?.get(lineCode);
      if (lineKeys) {
        for (const key of lineKeys) {
          if (liveKeys.has(key)) continue;
          const obj = this.busMarkersMap.get(key);
          if (!obj) { this._deleteBusMarker(key, lineCode); continue; }
          if (now - (obj.lastUpdated || now) <= 90000) continue;
          this._deleteBusMarker(key, lineCode);
        }
      }
    },

    /** Live/estimated split for the header badge, counting only visible lines. */
    fleetCounts() {
      let live = 0;
      let estimated = 0;
      for (const [code, buses] of this.busesByLine.entries()) {
        if (!this.isLineVisible(code)) continue;
        for (const b of buses) {
          if (isGhostBus(b) || b.isEstimated) estimated++;
          else live++;
        }
      }
      for (const obj of this.movMarkers.values()) {
        if (obj.isLiveGps) live++;
        else estimated++;
      }
      return { live, estimated, total: live + estimated };
    }
  });
})();
