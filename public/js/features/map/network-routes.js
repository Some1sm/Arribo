// NetworkMap route visibility, rail/user/line filters, theme sync, line geometry, and framing controller.

import { TransitUtils } from '../../shared/utils.js';
import {
  canonicalLineCode,
  CATALONIA_BOUNDS,
  normalizeCoords
} from './network-helpers.js';

export class NetworkRoutesController {
  constructor({ mapInstance, store }) {
    this.mapInstance = mapInstance;
    this.store = store;
  }

  setAllBusRoutesShown(show) {
    const inst = this.mapInstance;
    inst.allBusRoutesShown = Boolean(show);
    inst.applyLineVisibility();
    inst.renderRailRoutes();
  }

  renderRailRoutes() {
    const inst = this.mapInstance;
    if (!inst.railRouteLayer) return;
    const filterOpen = inst.railFilterOpen();
    const f = inst.mapFilter || { kind: 'all' };
    const specificFilter = f.kind === 'op' || f.kind === 'rail';
    const showAllBus = specificFilter || inst.allBusRoutesShown;
    const zoom = inst.map ? inst.map.getZoom() : 12;
    const viewBounds = inst.map ? inst.map.getBounds().pad(0.35) : null;
    for (const r of inst.railRoutes || []) {
      const isBus = r.mode === 'bus';
      let want = filterOpen && inst.isRailLineVisible(r.agencyId, r.code, r.mode, r.lineRef);
      if (want && isBus && !showAllBus) {
        if (zoom < 11) {
          want = false;
        } else if (viewBounds && r.bounds && !viewBounds.intersects(r.bounds)) {
          want = false;
        }
      }
      const has = inst.railRouteLayer.hasLayer(r.polyline);
      if (want && !has) inst.railRouteLayer.addLayer(r.polyline);
      if (!want && has) inst.railRouteLayer.removeLayer(r.polyline);
    }
    inst.renderLegend();
  }

  isRailLineVisible(agencyId, code, mode = null, lineRef = null) {
    const inst = this.mapInstance;
    const m = mode || (agencyId === 'tmb' ? 'metro' : 'rail');
    const ref = lineRef || `${agencyId}:${code}`;
    const uf = inst.userFilter;
    if (uf) {
      if (uf.hiddenModes?.has(m)) return false;
      if (uf.hiddenOps?.has(agencyId)) return false;
      if (uf.onlyLines?.size > 0 && !uf.onlyLines.has(ref) && !uf.onlyLines.has(`${agencyId}:${code}`)) return false;
    }
    const f = inst.mapFilter || { kind: 'all' };
    if (f.kind === 'all') return true;
    if (f.kind === 'mode') return m === f.mode;
    if (f.kind === 'op') return f.agencyId === agencyId;
    if (f.kind === 'rail') {
      if (f.agencyId !== agencyId) return false;
      return lineRef ? ref === `${f.agencyId}:${f.code}` : f.code === code;
    }
    return false;
  }

  applyTrains(feed) {
    const inst = this.mapInstance;
    inst.trainFeed = feed && feed.enabled && Array.isArray(feed.trains) ? feed : null;
    inst.renderTrains();
  }

  setUserFilter(cfg) {
    const inst = this.mapInstance;
    inst.userFilter = {
      hiddenModes: new Set(cfg?.hiddenModes || []),
      hiddenOps: new Set(cfg?.hiddenOps || []),
      onlyLines: new Set(cfg?.onlyLines || [])
    };
    inst.applyLineVisibility();
    inst.renderTrains();
    inst.renderMoventis();
    inst.renderRailRoutes();
    inst.renderLegend();
  }

  railFilterOpen() {
    const f = this.mapInstance.mapFilter || { kind: 'all' };
    return f.kind === 'all' || f.kind === 'mode' || f.kind === 'rail' || (f.kind === 'op' && f.agencyId !== 'mataro');
  }

  trainsVisible() {
    const inst = this.mapInstance;
    return Boolean(inst.trainFeed) && inst.railFilterOpen();
  }

  themeTokens() {
    const inst = this.mapInstance;
    const key = document.documentElement.getAttribute('data-theme') || '';
    if (!inst._themeTokens || inst._themeTokens.key !== key) {
      const css = getComputedStyle(document.documentElement);
      const token = (name) => css.getPropertyValue(name).trim();
      inst._themeTokens = {
        key,
        neutral: token('--text-muted'),
        ring: token('--bg-surface'),
        liveDot: token('--accent-live'),
        estDot: token('--accent-warning')
      };
    }
    return inst._themeTokens;
  }

  syncThemeStyles() {
    const inst = this.mapInstance;
    inst._themeTokens = null;
    if (!inst.map) return;
    const { ring, liveDot, estDot, neutral } = inst.themeTokens();
    for (const entry of inst.busMarkersMap.values()) {
      const dotColor = (entry.isGhost || entry.isEst) ? estDot : liveDot;
      entry.marker?.setStyle?.({ color: ring, _ringColor: ring, _dotColor: dotColor });
      entry.ring = ring;
    }
    for (const entry of inst.movMarkers.values()) {
      const dotColor = entry.isLiveGps ? liveDot : estDot;
      entry.marker?.setStyle?.({ color: ring, _ringColor: ring, _dotColor: dotColor });
      entry.ring = ring;
    }
    for (const entry of inst.trainMarkers.values()) {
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
    if (inst.vehicleCanvas?._ctx && typeof inst.vehicleCanvas._redraw === 'function') inst.vehicleCanvas._redraw();
    if (inst.busCanvas?._ctx && typeof inst.busCanvas._redraw === 'function') inst.busCanvas._redraw();
  }

  setOperatorNames(ops) {
    const inst = this.mapInstance;
    inst.operatorNames = new Map();
    for (const o of Array.isArray(ops) ? ops : []) {
      if (o && o.id) inst.operatorNames.set(String(o.id), o.shortName || o.name || String(o.id));
    }
    inst.renderLegend();
  }

  loadLineGeometry(lineCode, payload) {
    const inst = this.mapInstance;
    if (!inst.map || !payload) return;
    const code = canonicalLineCode(lineCode);
    if (!code) return;
    const catalogEntry = inst.lineCatalog.find(l => l.code === code);
    const color = payload.color || catalogEntry?.color || '#009485';
    const name = payload.name || catalogEntry?.name || '';

    const primary = typeof payload.enc === 'string' && payload.enc
      ? inst.decodePolyline5(payload.enc)
      : normalizeCoords(payload.coords || payload.polyline);
    const secondary = typeof payload.secondaryEnc === 'string' && payload.secondaryEnc
      ? inst.decodePolyline5(payload.secondaryEnc)
      : normalizeCoords(payload.secondaryCoords || payload.secondaryPolyline);

    const alreadyDrawn = inst.lineGeometries.has(code);
    inst.lineGeometries.set(code, { color, name, primary, secondary });
    if (alreadyDrawn) return;

    inst.drawLineGeometry(code, color, primary, secondary, payload.stops, payload.secondaryStops);
    inst.applyLineVisibility();
  }

  drawLineGeometry(code, color, primary, secondary) {
    const inst = this.mapInstance;
    const routes = L.featureGroup().addTo(inst.routeLayer);
    const stopsGroup = L.layerGroup();
    const arrows = [];

    if (primary && primary.length > 1) {
      L.polyline(primary, {
        renderer: inst.routeCanvas,
        color,
        weight: 2.5,
        opacity: 0.7,
        smoothFactor: 1.8,
        interactive: false
      }).addTo(routes);
    }
    if (secondary && secondary.length > 1) {
      L.polyline(secondary, {
        renderer: inst.routeCanvas,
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
    inst.lineLayers.set(code, { routes, stops: stopsGroup, arrows, paths, color, bounds: routes.getBounds() });
    inst.applyLineVisibility();
    inst.renderLegend();
  }

  setLineFilter(filter) {
    const inst = this.mapInstance;
    const raw = String(filter ?? 'all').trim();
    let f = { kind: 'all' };
    if (raw.startsWith('mode:') && raw.length > 5) {
      f = { kind: 'mode', mode: raw.slice(5) };
    } else if (raw.startsWith('op:') && raw.length > 3) {
      f = { kind: 'op', agencyId: raw.slice(3) };
    } else if (TransitUtils?.isRailLineId?.(raw)) {
      const i = raw.indexOf(':');
      f = { kind: 'rail', agencyId: raw.slice(0, i), code: raw.slice(i + 1) };
    } else if (raw && raw !== 'all') {
      f = { kind: 'bus', code: canonicalLineCode(raw) || raw.toUpperCase() };
    }
    inst.mapFilter = f;
    inst.lineFilter = f.kind === 'bus' ? f.code : 'all';
    inst.applyLineVisibility();
    inst.renderLegend();
    inst.renderTrains();
    inst.renderMoventis();
    inst.renderRailRoutes();
  }

  isLineVisible(code) {
    const inst = this.mapInstance;
    const norm = canonicalLineCode(code);
    const uf = inst.userFilter;
    if (uf) {
      if (uf.hiddenModes?.has('bus')) return false;
      if (uf.hiddenOps?.has('mataro')) return false;
      if (uf.onlyLines?.size > 0 && !uf.onlyLines.has(`mataro:${norm}`)) return false;
    }
    const f = inst.mapFilter || { kind: 'all' };
    if (f.kind === 'all') return true;
    if (f.kind === 'mode') return f.mode === 'bus';
    if (f.kind === 'op') return f.agencyId === 'mataro';
    if (f.kind === 'bus') return norm === f.code;
    return false;
  }

  applyLineVisibility() {
    const inst = this.mapInstance;
    if (!inst.map) return;
    const f = inst.mapFilter || { kind: 'all' };
    const specificFilter = f.kind === 'op' || f.kind === 'bus' || inst.allBusRoutesShown;
    const zoom = inst.map.getZoom();

    for (const [code, layers] of inst.lineLayers.entries()) {
      const visible = inst.isLineVisible(code) && (specificFilter || zoom >= 11);
      if (visible) inst.routeLayer.addLayer(layers.routes);
      else inst.routeLayer.removeLayer(layers.routes);
    }

    for (const [key, obj] of inst.busMarkersMap.entries()) {
      const code = obj.lineCode || String(key).split('|')[0];
      const visible = inst.isLineVisible(code);
      const attached = inst.busLayer.hasLayer(obj.marker);
      if (visible && !attached) inst.busLayer.addLayer(obj.marker);
      else if (!visible && attached) inst.busLayer.removeLayer(obj.marker);
    }
  }

  fitToNetwork(options = {}) {
    const inst = this.mapInstance;
    if (!inst.map) return;
    let bounds = null;
    const f = inst.mapFilter || { kind: 'all' };
    if (f.kind === 'all') {
      bounds = L.latLngBounds(CATALONIA_BOUNDS[0], CATALONIA_BOUNDS[1]);
    } else {
      for (const layer of [inst.routeLayer, inst.railRouteLayer]) {
        if (typeof layer?.getBounds !== 'function') continue;
        const b = layer.getBounds();
        if (!b || !b.isValid()) continue;
        bounds = bounds ? bounds.extend(b) : L.latLngBounds(b.getSouthWest(), b.getNorthEast());
      }
    }
    if (!bounds || !bounds.isValid()) return;
    inst.hasFittedNetworkBounds = true;
    const fitOpts = { padding: [30, 30], maxZoom: 15 };
    if (options && typeof options.animate === 'boolean') fitOpts.animate = options.animate;
    inst.map.fitBounds(bounds, fitOpts);
  }

  panPopupIntoView(popup) {
    const inst = this.mapInstance;
    if (!inst.map || !popup || typeof inst.map.panBy !== 'function') return;
    if (!document.body?.classList?.contains('is-landing-view')) return;
    if (document.body.classList.contains('is-map-explore')) return;

    const adjust = () => {
      const el = popup.getElement?.();
      const container = inst.map?.getContainer?.();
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
        const reduceMotion = Boolean(TransitUtils?.prefersReducedMotion?.());
        inst.map.panBy([Math.round(dx), Math.round(dy)], {
          animate: !reduceMotion,
          duration: 0.25
        });
      }
    };

    if (typeof requestAnimationFrame === 'function') requestAnimationFrame(adjust);
    else adjust();
  }
}
