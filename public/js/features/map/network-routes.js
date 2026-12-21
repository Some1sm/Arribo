// NetworkMap route visibility, rail/user/line filters, theme sync, line geometry, and framing.

/** Coerces a route payload into [[lat, lon], ...], preserving zero coordinates. */
function normalizeCoords(coords) {
  if (!Array.isArray(coords)) return [];
  const out = [];
  for (const p of coords) {
    if (!p) continue;
    const lat = Number(Array.isArray(p) ? p[0] : p.lat);
    const lon = Number(Array.isArray(p) ? p[1] : p.lon);
    if (Number.isFinite(lat) && Number.isFinite(lon)) out.push([lat, lon]);
  }
  return out;
}

(function () {
  'use strict';

  const { canonicalLineCode, CATALONIA_BOUNDS, NETWORK_LEGEND_MAX, pathCrossesBounds } = window.NetworkMapHelpers;

  Object.assign(window.NetworkMap.prototype, {
    setAllBusRoutesShown(show) {
      this.allBusRoutesShown = Boolean(show);
      this.applyLineVisibility();
      this.renderRailRoutes();
    },

    /** Puts each non-Mataró line's path on the map when the filter allows it;
     *  the "Hide trains" toggle hides only rail lines (Rodalies/FGC), leaving
     *  Moventis, AMB, Sagalés, Girona, TMB and TRAM routes visible. */
    renderRailRoutes() {
      if (!this.railRouteLayer) return;
      const filterOpen = this.railFilterOpen();
      const f = this.mapFilter || { kind: 'all' };
      const specificFilter = f.kind === 'op' || f.kind === 'rail';
      const showAllBus = specificFilter || this.allBusRoutesShown;
      const zoom = this.map ? this.map.getZoom() : 12;
      const viewBounds = this.map ? this.map.getBounds().pad(0.35) : null;
      for (const r of this.railRoutes || []) {
        const isBus = r.mode === 'bus';
        let want = filterOpen && this.isRailLineVisible(r.agencyId, r.code, r.mode, r.lineRef);
        if (want && isBus && !showAllBus) {
          if (zoom < 11) {
            want = false;
          } else if (viewBounds && r.bounds && !viewBounds.intersects(r.bounds)) {
            want = false;
          }
        }
        const has = r._shown === undefined ? this.railRouteLayer.hasLayer(r.polyline) : r._shown;
        if (want && !has) { this.railRouteLayer.addLayer(r.polyline); r._shown = true; }
        else if (!want && has) { this.railRouteLayer.removeLayer(r.polyline); r._shown = false; }
        else r._shown = has;
      }
      this.renderLegend();
    },

    /** Whether a train/metro/tram/bus line passes the active and user map filters. */
    isRailLineVisible(agencyId, code, mode = null, lineRef = null) {
      const m = mode || (agencyId === 'tmb' ? 'metro' : 'rail');
      const ref = lineRef || `${agencyId}:${code}`;
      const uf = this.userFilter;
      if (uf) {
        if (uf.hiddenModes?.has(m)) return false;
        if (uf.hiddenOps?.has(agencyId)) return false;
        if (uf.onlyLines?.size > 0 && !uf.onlyLines.has(ref) && !uf.onlyLines.has(`${agencyId}:${code}`)) return false;
      }
      const f = this.mapFilter || { kind: 'all' };
      if (f.kind === 'all') return true;
      if (f.kind === 'mode') return m === f.mode;
      if (f.kind === 'op') return f.agencyId === agencyId;
      if (f.kind === 'rail') {
        if (f.agencyId !== agencyId) return false;
        return lineRef ? ref === `${f.agencyId}:${f.code}` : f.code === code;
      }
      return false; // a Mataró bus line is selected
    },

    /** Takes an /api/trains body; null (or enabled:false) clears the layer. */
    applyTrains(feed) {
      this.trainFeed = feed && feed.enabled && Array.isArray(feed.trains) ? feed : null;
      this.renderTrains();
    },

    /** Applies user-selected map filter checkboxes (modes, operators, lines) persisted in cookies. */
    setUserFilter(cfg) {
      this.userFilter = {
        hiddenModes: new Set(cfg?.hiddenModes || []),
        hiddenOps: new Set(cfg?.hiddenOps || []),
        onlyLines: new Set(cfg?.onlyLines || [])
      };
      this.applyLineVisibility();
      this.renderTrains();
      this.renderMoventis();
      this.renderRailRoutes();
      this.renderLegend();
    },

    /** Whether the filter lets any rail/metro/tram/catalog line through: everything, a mode, a train operator, or a train line. */
    railFilterOpen() {
      const f = this.mapFilter || { kind: 'all' };
      return f.kind === 'all' || f.kind === 'mode' || f.kind === 'rail' || (f.kind === 'op' && f.agencyId !== 'mataro');
    },

    /** Trains layer stays attached whenever feed & route filter allow it; per-mode/operator/line gating happens in isRailLineVisible. */
    trainsVisible() {
      return Boolean(this.trainFeed) && this.railFilterOpen();
    },

    /** Cached theme-token lookup: getComputedStyle() runs once per theme, not on
     *  every SSE tick. */
    themeTokens() {
      const key = document.documentElement.getAttribute('data-theme') || '';
      if (!this._themeTokens || this._themeTokens.key !== key) {
        const css = getComputedStyle(document.documentElement);
        const token = (name) => css.getPropertyValue(name).trim();
        this._themeTokens = {
          key,
          neutral: token('--text-muted'),
          ring: token('--bg-surface'),
          liveDot: token('--accent-live'),
          estDot: token('--accent-warning')
        };
      }
      return this._themeTokens;
    },

    /** Re-syncs Canvas vehicle marker rings and status dots whenever dark/light
     *  theme toggles so markers never stay stuck with the previous theme's ring. */
    setTheme(theme) {
      window.TransitMap.prototype.setTheme.call(this, theme);
      this._themeTokens = null;
      if (!this.map) return;
      const { ring, liveDot, estDot, neutral } = this.themeTokens();
      for (const entry of this.busMarkersMap.values()) {
        const dotColor = (entry.isGhost || entry.isEst) ? estDot : liveDot;
        entry.marker?.setStyle?.({
          color: ring,
          _ringColor: ring,
          _dotColor: dotColor
        });
        entry.ring = ring;
      }
      for (const entry of this.movMarkers.values()) {
        const dotColor = entry.isLiveGps ? liveDot : estDot;
        entry.marker?.setStyle?.({
          color: ring,
          _ringColor: ring,
          _dotColor: dotColor
        });
        entry.ring = ring;
      }
      for (const entry of this.trainMarkers.values()) {
        const stale = Boolean(entry.stale);
        const pinBg = stale ? ring : (entry.lineColor || neutral);
        const dotColor = stale ? neutral : (entry.data?.isEstimated ? estDot : liveDot);
        entry.marker?.setStyle?.({
          color: stale ? neutral : ring,
          fillColor: pinBg,
          _ringColor: ring,
          _dotColor: dotColor
        });
        entry.ring = ring;
      }
      if (this.vehicleCanvas?._ctx && typeof this.vehicleCanvas._redraw === 'function') this.vehicleCanvas._redraw();
      if (this.busCanvas?._ctx && typeof this.busCanvas._redraw === 'function') this.busCanvas._redraw();
    },

    /** Operator id -> short name, for the legend's per-operator entries. */
    setOperatorNames(ops) {
      this.operatorNames = new Map();
      for (const o of Array.isArray(ops) ? ops : []) {
        if (o && o.id) this.operatorNames.set(String(o.id), o.shortName || o.name || String(o.id));
      }
      this.renderLegend();
    },

    // -------------------------------------------------------------- geometry

    /**
     * Stores one line's geometry and draws it. Idempotent: a second call for the
     * same line updates the stored coordinates without stacking duplicates.
     */
    loadLineGeometry(lineCode, payload) {
      if (!this.map || !payload) return;
      const code = canonicalLineCode(lineCode);
      if (!code) return;
      const catalogEntry = this.lineCatalog.find(l => l.code === code);
      const color = payload.color || catalogEntry?.color || '#009485';
      const name = payload.name || catalogEntry?.name || '';

      const primary = typeof payload.enc === 'string' && payload.enc
        ? this.decodePolyline5(payload.enc)
        : normalizeCoords(payload.coords || payload.polyline);
      const secondary = typeof payload.secondaryEnc === 'string' && payload.secondaryEnc
        ? this.decodePolyline5(payload.secondaryEnc)
        : normalizeCoords(payload.secondaryCoords || payload.secondaryPolyline);

      const alreadyDrawn = this.lineGeometries.has(code);
      this.lineGeometries.set(code, { color, name, primary, secondary });
      if (alreadyDrawn) return;

      this.drawLineGeometry(code, color, primary, secondary, payload.stops, payload.secondaryStops);
      this.applyLineVisibility();
    },

    drawLineGeometry(code, color, primary, secondary, stops, secondaryStops) {
      // `routes` is a featureGroup so routeLayer.getBounds() can recurse into it.
      const routes = L.featureGroup().addTo(this.routeLayer);
      const stopsGroup = L.layerGroup();
      const arrows = [];

      if (primary && primary.length > 1) {
        L.polyline(primary, {
          renderer: this.routeCanvas,
          color,
          weight: 2.5,
          opacity: 0.7,
          smoothFactor: 1.8,
          interactive: false
        }).addTo(routes);
      }
      if (secondary && secondary.length > 1) {
        L.polyline(secondary, {
          renderer: this.routeCanvas,
          color,
          weight: 2.2,
          opacity: 0.55,
          dashArray: '6 6',
          smoothFactor: 1.8,
          interactive: false
        }).addTo(routes);
      }

      const paths = [];
      if (primary && primary.length > 1) paths.push(primary);
      if (secondary && secondary.length > 1) paths.push(secondary);
      this.lineLayers.set(code, { routes, stops: stopsGroup, arrows, paths, color, bounds: routes.getBounds() });
      this.applyLineVisibility();
      this.renderLegend();
    },

    // ----------------------------------------------------------------- filter

    /**
     * Filters the map to a single line, mode, operator, or rail line without
     * tearing down markers, geometry, or popup state.
     */
    setLineFilter(filter) {
      const raw = String(filter ?? 'all').trim();
      let f = { kind: 'all' };
      if (raw.startsWith('mode:') && raw.length > 5) {
        f = { kind: 'mode', mode: raw.slice(5) };
      } else if (raw.startsWith('op:') && raw.length > 3) {
        f = { kind: 'op', agencyId: raw.slice(3) };
      } else if (window.TransitUtils?.isRailLineId?.(raw)) {
        const i = raw.indexOf(':');
        f = { kind: 'rail', agencyId: raw.slice(0, i), code: raw.slice(i + 1) };
      } else if (raw && raw !== 'all') {
        f = { kind: 'bus', code: canonicalLineCode(raw) || raw.toUpperCase() };
      }
      this.mapFilter = f;
      this.lineFilter = f.kind === 'bus' ? f.code : 'all';
      this.applyLineVisibility();
      this.renderLegend();
      this.renderTrains();
      this.renderMoventis();
      this.renderRailRoutes();
    },

    /** Whether a Mataró bus line passes the active and user map filters. */
    isLineVisible(code) {
      const norm = canonicalLineCode(code);
      const uf = this.userFilter;
      if (uf) {
        if (uf.hiddenModes?.has('bus')) return false;
        if (uf.hiddenOps?.has('mataro')) return false;
        if (uf.onlyLines?.size > 0 && !uf.onlyLines.has(`mataro:${norm}`)) return false;
      }
      const f = this.mapFilter || { kind: 'all' };
      if (f.kind === 'all') return true;
      if (f.kind === 'mode') return f.mode === 'bus';
      if (f.kind === 'op') return f.agencyId === 'mataro';
      if (f.kind === 'bus') return norm === f.code;
      return false; // a train line is selected
    },

    /** Shows or hides every layer and bus marker that the filter excludes. */
    applyLineVisibility() {
      if (!this.map) return;
      const f = this.mapFilter || { kind: 'all' };
      const specificFilter = f.kind === 'op' || f.kind === 'bus' || this.allBusRoutesShown;
      const zoom = this.map.getZoom();

      for (const [code, layers] of this.lineLayers.entries()) {
        const visible = this.isLineVisible(code) && (specificFilter || zoom >= 11);
        if (visible) {
          this.routeLayer.addLayer(layers.routes);
        } else {
          this.routeLayer.removeLayer(layers.routes);
        }
      }

      for (const [key, obj] of this.busMarkersMap.entries()) {
        const code = obj.lineCode || String(key).split('|')[0];
        const visible = this.isLineVisible(code);
        const attached = this.busLayer.hasLayer(obj.marker);
        if (visible && !attached) this.busLayer.addLayer(obj.marker);
        else if (!visible && attached) this.busLayer.removeLayer(obj.marker);
      }
    },

    /** Renders the visible lines and live markers legend (batched via requestAnimationFrame). */
    renderLegend() {
      if (this._legendFrame) return;
      const run = () => { this._legendFrame = 0; this.renderLegendNow(); };
      if (typeof requestAnimationFrame === 'function') this._legendFrame = requestAnimationFrame(run);
      else run();
    },

    renderLegendNow() {
      const host = document.getElementById('network-map-legend');
      if (!host) return;
      const view = this.map?.getBounds?.() || null;
      const inView = (layer) => !view || pathCrossesBounds(layer, view);
      const inViewPt = (lat, lon) => Number.isFinite(lat) && Number.isFinite(lon) && (!view
        || (typeof view.contains === 'function' ? view.contains([lat, lon])
          : lat >= view.getSouth() && lat <= view.getNorth() && lon >= view.getWest() && lon <= view.getEast()));
      const entries = [];
      const seen = new Set();
      const push = (group, code, color, ref = null) => {
        const key = ref || `${group}:${code}`;
        if (!seen.has(key)) { seen.add(key); entries.push({ group, code, color }); }
      };
      const layerOnMap = (layer) => !layer || !this.map?.hasLayer || this.map.hasLayer(layer);
      const markerInView = (layer, obj, fbLat, fbLon) => {
        if (!obj?.marker || (layer?.hasLayer && !layer.hasLayer(obj.marker))) return false;
        const ll = obj.marker.getLatLng?.() || null;
        return inViewPt(Number(ll ? ll.lat : fbLat), Number(ll ? ll.lng : fbLon));
      };
      const mataroColors = new Map();
      for (const line of this.lineCatalog) {
        mataroColors.set(line.code, line.color);
        const layers = this.lineLayers.get(line.code);
        if (!layers || !this.isLineVisible(line.code) || !this.routeLayer?.hasLayer(layers.routes)) continue;
        let shown = false;
        layers.routes.eachLayer((pl) => { if (!shown && inView(pl)) shown = true; });
        if (shown) push('mataro', line.code, line.color);
      }
      // Include visible bus/rail markers even when bus route polylines are hidden (zoom < 11).
      if (this.busMarkersMap && layerOnMap(this.busLayer)) {
        for (const [key, obj] of this.busMarkersMap.entries()) {
          const code = obj?.lineCode || String(key).split('|')[0];
          if (code && this.isLineVisible(code) && markerInView(this.busLayer, obj, obj.targetLat, obj.targetLon)) push('mataro', code, obj.pinBg || mataroColors.get(code));
        }
      }
      const zoom = this.map?.getZoom?.() ?? 12;
      for (const r of this.railRoutes || []) {
        if (!this.railRouteLayer?.hasLayer(r.polyline)) continue;
        if (view && ((r.bounds?.isValid() && !view.intersects(r.bounds)) || (zoom >= 12 && entries.length <= NETWORK_LEGEND_MAX && !pathCrossesBounds(r.polyline, view)))) continue;
        push(r.agencyId, r.code, r.polyline.options.color, r.lineRef);
      }
      if (this.trainMarkers && layerOnMap(this.trainLayer)) {
        for (const obj of this.trainMarkers.values()) {
          const t = obj?.data;
          if (!t?.agencyId || !t.lineCode) continue;
          const mode = t.mode || (t.agencyId === 'tmb' ? 'metro' : 'rail');
          if (this.isRailLineVisible(t.agencyId, t.lineCode, mode, obj.lineRef) && markerInView(this.trainLayer, obj, t.lat, t.lon)) push(t.agencyId, t.lineCode, obj.lineColor || obj.pinBg, obj.lineRef || `${t.agencyId}:${t.lineCode}`);
        }
      }
      if (this.movMarkers && layerOnMap(this.movLayer)) {
        for (const obj of this.movMarkers.values()) {
          const b = obj?.data;
          if (b?.agencyId && b.lineCode && this.isRailLineVisible(b.agencyId, b.lineCode, b.mode || 'bus', b.lineRef || b.lineId) && markerInView(this.movLayer, obj, b.lat, b.lon)) push(b.agencyId, b.lineCode, obj.pinBg || b.color, b.lineRef || `${b.agencyId}:${b.lineCode}`);
        }
      }
      const items = [];
      if (entries.length <= NETWORK_LEGEND_MAX) {
        for (const e of entries) items.push([e.color, e.code]);
      } else {
        const groups = new Map();
        for (const e of entries) { const g = groups.get(e.group) || { color: e.color, n: 0 }; g.n++; groups.set(e.group, g); }
        for (const [id, g] of groups) items.push([g.color, `${this.operatorNames.get(id) || id} · ${g.n}`]);
      }
      const sig = items.map(it => `${it[0]}|${it[1]}`).join(',');
      if (this._lastLegendSig === sig && host.hidden === (items.length === 0)) return;
      this._lastLegendSig = sig;
      host.textContent = '';
      host.hidden = items.length === 0;
      for (const [color, text] of items) {
        const pill = document.createElement('span'); pill.className = 'network-map-legend-item';
        const dot = document.createElement('span'); dot.className = 'network-map-legend-dot'; dot.style.background = color;
        pill.appendChild(dot); pill.appendChild(document.createTextNode(text));
        host.appendChild(pill);
      }
    },

    /**
     * Frames whatever is currently visible.
     */
    fitToNetwork(options = {}) {
      if (!this.map) return;
      let bounds = null;
      const f = this.mapFilter || { kind: 'all' };
      if (f.kind === 'all') {
        bounds = L.latLngBounds(CATALONIA_BOUNDS[0], CATALONIA_BOUNDS[1]);
      } else {
        for (const layer of [this.routeLayer, this.railRouteLayer]) {
          if (typeof layer?.getBounds !== 'function') continue;
          const b = layer.getBounds();
          if (!b || !b.isValid()) continue;
          bounds = bounds ? bounds.extend(b) : L.latLngBounds(b.getSouthWest(), b.getNorthEast());
        }
      }
      if (!bounds || !bounds.isValid()) return;
      this.hasFittedNetworkBounds = true;
      const fitOpts = { padding: [30, 30], maxZoom: 15 };
      if (options && typeof options.animate === 'boolean') fitOpts.animate = options.animate;
      this.map.fitBounds(bounds, fitOpts);
    },

    /**
     * Pans the map when an opened popup would be obscured by the landing
     * hero card or bottom discovery sheet so the full popup card fits cleanly on screen.
     */
    panPopupIntoView(popup) {
      if (!this.map || !popup || typeof this.map.panBy !== 'function') return;
      if (!document.body?.classList?.contains('is-landing-view')) return;
      if (document.body.classList.contains('is-map-explore')) return;

      const adjust = () => {
        const el = popup.getElement?.();
        const container = this.map?.getContainer?.();
        if (!el || !container || typeof el.getBoundingClientRect !== 'function' || typeof container.getBoundingClientRect !== 'function') return;
        const pop = el.getBoundingClientRect();
        const mapRect = container.getBoundingClientRect();
        if (!pop.width || !pop.height || !mapRect.width || !mapRect.height) return;

        const pad = 16;
        let safeTop = mapRect.top + pad;
        let safeBottom = mapRect.bottom - pad;
        const safeLeft = mapRect.left + pad;
        const safeRight = mapRect.right - pad;

        const hero = document.querySelector('#view-landing .landing-hero-card');
        if (hero && typeof hero.getBoundingClientRect === 'function') {
          const hr = hero.getBoundingClientRect();
          const overlapsHeroX = pop.right > hr.left && pop.left < hr.right;
          if (overlapsHeroX && hr.bottom > safeTop && hr.top < mapRect.bottom) {
            safeTop = Math.max(safeTop, hr.bottom + 14);
          }
        }

        const sheet = document.getElementById('landing-discovery-sheet');
        if (sheet && typeof sheet.getBoundingClientRect === 'function') {
          const sr = sheet.getBoundingClientRect();
          const overlapsSheetX = pop.right > sr.left && pop.left < sr.right;
          if (overlapsSheetX && sr.top < safeBottom && sr.top > mapRect.top) {
            safeBottom = Math.min(safeBottom, sr.top - 14);
          }
        }

        let dx = 0;
        let dy = 0;
        if (pop.left < safeLeft) dx = pop.left - safeLeft;
        else if (pop.right > safeRight) dx = pop.right - safeRight;

        if (pop.top < safeTop) {
          dy = pop.top - safeTop;
        } else if (pop.bottom > safeBottom) {
          const upNeeded = pop.bottom - safeBottom;
          const maxUp = Math.max(0, pop.top - safeTop);
          dy = Math.min(upNeeded, maxUp);
        }

        if (Math.abs(dx) >= 2 || Math.abs(dy) >= 2) {
          const reduceMotion = Boolean(window.TransitUtils?.prefersReducedMotion?.());
          this.map.panBy([Math.round(dx), Math.round(dy)], {
            animate: !reduceMotion,
            duration: 0.25
          });
        }
      };

      if (typeof requestAnimationFrame === 'function') {
        requestAnimationFrame(adjust);
      } else {
        adjust();
      }
    }
  });
})();
