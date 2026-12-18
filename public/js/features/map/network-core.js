// All-lines network map for the landing screen — core class, panes/canvas,
// catalog & rail-route setup, encoded geometry decoding, and route click handling.
// Subclasses TransitMap so it shares tile layer, theme handling, resize observer,
// road-snapping / subpath / glide maths, and bus popup template.
(function () {
  'use strict';
  /**
   * Canonical line key: always 'L<n>', from either shape.
   *
   * /api/line/L<n>?direction=both returns activeBuses carrying only a bare `lineId` ("2")
   * while the fleet stream returns `lineCode` ("L2"). Normalising here ensures both
   * sources address the same marker.
   */
  function canonicalLineCode(value) {
    const m = /^L?(\d+)$/i.exec(String(value ?? '').trim());
    return m ? `L${m[1]}` : '';
  }
  /** Matches TransitMap.busMarkerKey's identity, scoped by line so two lines can
   *  never collide on one map. */
  function networkBusMarkerKey(bus) {
    const id = String(bus.vehicleId || bus.tripId || '').trim();
    return `${canonicalLineCode(bus.lineCode || bus.lineId)}|${id}`;
  }
  // Most lines the legend lists one by one; beyond, one entry per operator.
  const NETWORK_LEGEND_MAX = 16;
  /**
   * Whether a polyline's path crosses the bounds: its box first (cheap), then
   * each segment, so a line whose box covers the view but whose path does not
   * enter it is not counted.
   */
  function pathCrossesBounds(layer, bounds) {
    if (!layer || typeof layer.getBounds !== 'function' || typeof layer.getLatLngs !== 'function') return false;
    const box = layer.getBounds();
    if (!box.isValid() || !bounds.intersects(box)) return false;
    const s = bounds.getSouth(); const n = bounds.getNorth();
    const w = bounds.getWest(); const e = bounds.getEast();
    const inside = (p) => p.lat >= s && p.lat <= n && p.lng >= w && p.lng <= e;
    // Liang-Barsky clip of segment a-b against the rectangle.
    const crosses = (a, b) => {
      let t0 = 0; let t1 = 1;
      const dx = b.lng - a.lng; const dy = b.lat - a.lat;
      const edges = [[-dx, a.lng - w], [dx, e - a.lng], [-dy, a.lat - s], [dy, n - a.lat]];
      for (const [p, q] of edges) {
        if (p === 0) { if (q < 0) return false; continue; }
        const r = q / p;
        if (p < 0) { if (r > t1) return false; if (r > t0) t0 = r; } else { if (r < t0) return false; if (r < t1) t1 = r; }
      }
      return true;
    };
    const parts = layer.getLatLngs();
    const lists = parts.length && Array.isArray(parts[0]) ? parts : [parts];
    for (const pts of lists) {
      for (let i = 0; i < pts.length; i++) {
        if (inside(pts[i])) return true;
        if (i > 0 && crosses(pts[i - 1], pts[i])) return true;
      }
    }
    return false;
  }

  const CATALONIA_CENTER = [41.72, 1.82];
  const CATALONIA_ZOOM = 8;
  const CATALONIA_BOUNDS = [{ lat: 40.52, lng: 0.16 }, { lat: 42.86, lng: 3.33 }];

  /**
   * Custom Leaflet Canvas renderer for network-map vehicle pins: draws circular
   * bus pins and rounded-square rail/metro/tram pins with crisp rings, status
   * dots (z >= 11), and centred line codes (z >= 13) in a single Canvas pass.
   */
  function createVehicleCanvas(options) {
    const VehicleCanvas = L.Canvas.extend({
      _updateCircle(layer) {
        if (!this._drawing || layer._empty()) return;
        const p = layer._point;
        const ctx = this._ctx;
        const r = Math.max(Math.round(layer._radius), 1);
        const opts = layer.options;
        ctx.save();
        ctx.beginPath();
        if (opts._shape === 'rail' && r >= 5) {
          const s = r * 1.9;
          const x = p.x - s / 2;
          const y = p.y - s / 2;
          const cr = Math.max(2, Math.round(r * 0.45));
          ctx.moveTo(x + cr, y);
          ctx.arcTo(x + s, y, x + s, y + s, cr);
          ctx.arcTo(x + s, y + s, x, y + s, cr);
          ctx.arcTo(x, y + s, x, y, cr);
          ctx.arcTo(x, y, x + s, y, cr);
          ctx.closePath();
        } else {
          ctx.arc(p.x, p.y, r, 0, Math.PI * 2, false);
        }
        if (opts.fill) {
          ctx.globalAlpha = opts.fillOpacity;
          ctx.fillStyle = opts.fillColor || opts.color;
          ctx.fill();
        }
        if (opts.stroke && opts.weight !== 0) {
          if (ctx.setLineDash && opts.dashArray) {
            ctx.setLineDash(Array.isArray(opts.dashArray) ? opts.dashArray : String(opts.dashArray).split(/\s+|,/).map(Number));
          }
          ctx.globalAlpha = opts.opacity;
          ctx.lineWidth = opts.weight;
          ctx.strokeStyle = opts.color;
          ctx.stroke();
          if (ctx.setLineDash && opts.dashArray) ctx.setLineDash([]);
        }
        // Line code inside the pin when zoomed in enough to read cleanly.
        if (r >= 9 && opts._label) {
          const txt = String(opts._label).slice(0, 4);
          ctx.globalAlpha = 1;
          ctx.fillStyle = opts._ink || opts.color;
          ctx.font = `700 ${txt.length >= 4 ? 7 : 8.5}px system-ui, -apple-system, sans-serif`;
          ctx.textAlign = 'center';
          ctx.textBaseline = 'middle';
          ctx.fillText(txt, p.x, p.y + 0.5);
        }
        // Status indicator dot at bottom-right rim (live GPS vs estimated vs stale).
        if (r >= 6 && opts._dotColor) {
          const dr = r >= 9 ? 3.2 : 2.3;
          const dx = p.x + r * 0.68;
          const dy = p.y + r * 0.68;
          ctx.globalAlpha = 1;
          ctx.beginPath();
          ctx.arc(dx, dy, dr, 0, Math.PI * 2, false);
          ctx.fillStyle = opts._dotColor;
          ctx.fill();
          ctx.lineWidth = 1.2;
          ctx.strokeStyle = opts._ringColor || opts.color;
          ctx.stroke();
        }
        ctx.restore();
      }
    });
    return new VehicleCanvas(options);
  }

  class NetworkMap extends window.TransitMap {
    initMap() {
      if (typeof L === 'undefined') {
        console.warn('Leaflet not loaded yet.');
        return;
      }

      // Same options as TransitMap.initMap — preferCanvas is a hard invariant.
      this.map = L.map(this.containerId, {
        zoomControl: true,
        scrollWheelZoom: true,
        preferCanvas: true,
        fadeAnimation: true,
        zoomAnimation: true
      }).setView(CATALONIA_CENTER, CATALONIA_ZOOM);

      this.operatorNames = this.operatorNames || new Map();
      // Dedicated non-interactive Canvas for static route polylines.
      this.routeCanvas = L.canvas({ padding: 0.5, tolerance: 0 });
      // Dedicated interactive Canvas for regional/metropolitan buses, trains, metro & trams.
      this.vehicleCanvas = createVehicleCanvas({ padding: 0.5, tolerance: 6 });
      // Dedicated interactive Canvas for gliding Mataró buses in its own pane above overlayPane.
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
      this.railRoutes = [];              // [{ agencyId, code, mode, color, path, polyline, bounds }]
      this.catalogMeta = new Map();      // "agencyId:code" -> { name, agency, mode, color, textColor, lineRef, openable }
      this._lastPopupAt = 0;
      this.allBusRoutesShown = false;    // when true, show all bus polylines even at zoom < 11
      this.routeLayer = L.featureGroup().addTo(this.map);
      this.stopLayer = L.layerGroup().addTo(this.map);
      this.busLayer = L.layerGroup().addTo(this.map);
      this.trainLayer = L.layerGroup().addTo(this.map);
      this.trainMarkers = new Map();     // train id -> { marker, data, op, lineRef, stale, pinBg }
      this.movLayer = L.layerGroup().addTo(this.map);
      this.movMarkers = new Map();       // bus id -> { marker, data, isLiveGps, pinBg }
      this.movFeed = null;
      this.trainColors = new Map();      // "<agencyId>:<line code>" -> line colour
      this.trainLineRefs = new Map();    // "<agencyId>:<line code>" -> lineRef
      this.trainFeed = null;             // last /api/trains body with enabled:true, else null
      this.userFilter = { hiddenModes: new Set(), hiddenOps: new Set(), onlyLines: new Set() };

      this.lineGeometries = new Map();   // code -> { color, name, primary, secondary }
      this.lineLayers = new Map();       // code -> { routes, stops, arrows }
      this.lineCatalog = [];
      this.busesByLine = new Map();      // code -> array of buses
      this.busKeysByLine = new Map();    // code -> Set(markerKey)
      this.lineFilter = 'all';
      this.directionalArrowMarkers = [];
      this.hasFittedNetworkBounds = false;
      this.networkSeq = 0;

      this.updateTileLayer();
      this.setupResizeObserver();

      const applyZoomClass = () => {
        const z = this.map.getZoom();
        const r = window.NetworkMapHelpers.vehicleRadiusForZoom(z);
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

      // NOTE: requestUserLocation() is deliberately NOT called here because the
      // single-line map already owns the 'user-location-badge' DOM id.
      this.map.on('popupopen', (e) => {
        this._lastPopupAt = Date.now();
        this.panPopupIntoView(e.popup);
        window.TransitUtils?.bindMapPopupHandlers?.(e.popup, (ev) => {
          const railBtn = ev.target?.closest?.('[data-open-rail-line]');
          if (railBtn && window.transitApp?.switchLine) {
            window.transitApp.switchLine(railBtn.dataset.openRailLine);
            return;
          }
          const lineBtn = ev.target?.closest?.('[data-open-line]');
          if (lineBtn) {
            const code = String(lineBtn.dataset.openLine || '').trim();
            if (code && window.transitApp?.openLineFromNetwork) {
              window.transitApp.openLineFromNetwork(code);
            }
          }
        });
      });

      this.map.on('click', (e) => {
        this.handleRouteClick(e);
      });
    }

    // ---------------------------------------------------------------- catalog

    /**
     * Adopts the app's existing line catalog so colours come from /api/lines
     * instead of a second hardcoded palette.
     */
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

    // ---------------------------------------------------------------- trains

    /** Line colours for the trains, from the full catalog (trackable or not). */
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
        if (codeKey !== refKey && !this.catalogMeta.has(codeKey)) {
          this.catalogMeta.set(codeKey, meta);
        }
        if (l.openable && l.lineRef) {
          this.trainLineRefs.set(refKey, l.lineRef);
          if (codeKey !== refKey && !this.trainLineRefs.has(codeKey)) {
            this.trainLineRefs.set(codeKey, l.lineRef);
          }
        }
        if (typeof l.color !== 'string') continue;
        if (!/^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i.test(l.color.trim())) continue;
        this.trainColors.set(refKey, l.color.trim());
        if (codeKey !== refKey && !this.trainColors.has(codeKey)) {
          this.trainColors.set(codeKey, l.color.trim());
        }
      }
      this.renderTrains();
    }

    /**
     * Decodes a Google Encoded Polyline string (1e5 precision) into [[lat, lon], ...].
     */
    decodePolyline5(str) {
      if (typeof str !== 'string' || !str) return [];
      const pts = [];
      let index = 0;
      let lat = 0;
      let lon = 0;
      const len = str.length;
      while (index < len) {
        let b;
        let shift = 0;
        let result = 0;
        do {
          b = str.charCodeAt(index++) - 63;
          result |= (b & 0x1f) << shift;
          shift += 5;
        } while (b >= 0x20 && index < len);
        lat += (result & 1) ? ~(result >> 1) : (result >> 1);

        shift = 0;
        result = 0;
        do {
          b = str.charCodeAt(index++) - 63;
          result |= (b & 0x1f) << shift;
          shift += 5;
        } while (b >= 0x20 && index < len);
        lon += (result & 1) ? ~(result >> 1) : (result >> 1);
        pts.push([lat / 1e5, lon / 1e5]);
      }
      return pts;
    }

    /**
     * Draws the train lines' paths (/api/network/rail-routes "lines"), thin and
     * in each line's own colour, under everything else.
     */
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

    /** Hit-tests visible route polylines on map click without enabling per-polyline
     *  mousemove hit-testing (keeps pan/zoom at 60 fps across 1,250+ routes). */
    handleRouteClick(e) {
      if (!this.map || !e?.latlng) return;
      if (Date.now() - this._lastPopupAt < 140) return;

      const clickPt = this.map.latLngToLayerPoint(e.latlng);

      if (this.busLayer && this.busMarkersMap.size > 0) {
        const hitRadius = (this._vehRadius || window.NetworkMapHelpers.vehicleRadiusForZoom(this.map.getZoom())) + 6;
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

      // 1. Check visible Mataró Bus lines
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
              dist,
              isMataro: true,
              code,
              name: meta.name || code,
              agency: 'Mataró Bus',
              color: meta.color || layers.color || '#007a5a',
              openKey: code
            });
          }
        }
      }

      // 2. Check visible Catalonia rail/metro/tram/bus lines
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
              dist,
              isMataro: false,
              code: meta.code || r.code,
              name: meta.name || r.code,
              agency: meta.agency || r.agencyId,
              color: meta.color || r.color || '#007a5a',
              openKey: meta.lineRef || key,
              openable: meta.openable !== false
            });
          }
        }
      }

      if (hits.length === 0) return;
      hits.sort((a, b) => a.dist - b.dist);
      const top = hits.slice(0, 6);

      const headerHtml = top.length > 1
        ? `<div class="netmap-route-popup-head">${window.TransitUtils.esc(window.TransitUtils.t('netMap.routePopupMulti', { n: top.length }))}</div>`
        : '';
      const rowsHtml = top.map(h => {
        const attr = h.isMataro
          ? `data-open-line="${window.TransitUtils.esc(h.openKey)}"`
          : (h.openable ? `data-open-rail-line="${window.TransitUtils.esc(h.openKey)}"` : '');
        const actionHtml = attr
          ? `<button type="button" class="netmap-route-popup-open" ${attr}>${window.TransitUtils.esc(window.TransitUtils.t('netMap.routePopupOpen'))}</button>`
          : '';
        const ink = window.TransitUtils?.contrastInk ? window.TransitUtils.contrastInk(h.color) : '#ffffff';
        return `
          <div class="netmap-route-popup-row">
            <span class="netmap-route-popup-badge" style="background:${window.TransitUtils.esc(h.color)};color:${window.TransitUtils.esc(ink)};">${window.TransitUtils.esc(h.code)}</span>
            <div class="netmap-route-popup-info">
              <div class="netmap-route-popup-name">${window.TransitUtils.esc(h.name)}</div>
              <div class="netmap-route-popup-agency">${window.TransitUtils.esc(h.agency)}</div>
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
      if (this._routeMoveTimer) {
        clearTimeout(this._routeMoveTimer);
        this._routeMoveTimer = null;
      }
      if (this._legendFrame) {
        cancelAnimationFrame(this._legendFrame);
        this._legendFrame = null;
      }
      if (this.resizeObserver) {
        try { this.resizeObserver.disconnect(); } catch {}
        this.resizeObserver = null;
      }
      if (this.map) {
        try { this.map.remove(); } catch {}
        this.map = null;
      }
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
  }

  globalThis.NetworkMap = NetworkMap;
  if (typeof window !== 'undefined') {
    window.NetworkMap = NetworkMap;
    window.NetworkMapHelpers = {
      canonicalLineCode,
      networkBusMarkerKey,
      NETWORK_LEGEND_MAX,
      pathCrossesBounds,
      CATALONIA_CENTER,
      CATALONIA_ZOOM,
      CATALONIA_BOUNDS,
      createVehicleCanvas
    };
  }
})();
