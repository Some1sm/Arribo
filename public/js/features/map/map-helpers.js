// Shared helpers, icon SVGs, and geometry utilities for TransitMap modules.

/**
 * HTML-escapes upstream-derived strings (stop names, destinations, IDs) before
 * they are interpolated into Leaflet tooltips/popup HTML.
 */
function escHtml(value) {
  return window.TransitUtils.esc(value);
}

function mapT(key, vars, fallback) {
  if (typeof window !== 'undefined' && window.ArriboI18n && typeof window.ArriboI18n.t === 'function') {
    return window.ArriboI18n.t(key, vars);
  }
  return fallback !== undefined ? fallback : key;
}

function mapFmtMeters(meters) {
  const n = Math.round(Number(meters) || 0);
  const lang = (typeof window !== 'undefined' && window.ArriboI18n && window.ArriboI18n.lang) || 'ca';
  try {
    return `${new Intl.NumberFormat(lang).format(n)} m`;
  } catch {
    return `${n} m`;
  }
}

const _svg = (a, b) => `<svg ${a} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="${b}</svg>`;
const _cap = ' stroke-linecap="round" stroke-linejoin="round">';
const CANONICAL_BUS_ICON_INNER_SVG = '<svg class="canonical-bus-icon--mid" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M4.7 17.5H3.4A1.4 1.4 0 0 1 2 16.1V6.4A1.4 1.4 0 0 1 3.4 5H17.5A4.5 4.5 0 0 1 22 9.5v6.6a1.4 1.4 0 0 1-1.4 1.4h-1.3"/><path d="M9.3 17.5h5.4"/><path d="M2 11.6h20"/><path d="M7.5 5v6.6M12.5 5v6.6M17.6 5.2v6.4"/><circle cx="7" cy="17.5" r="2.3"/><circle cx="17" cy="17.5" r="2.3"/></svg>';
// Trains (GTFS-RT, Rodalies / FGC) get their own front-view drawing, so a
// train on a rail line never looks like a bus.
const TRAIN_ICON_INNER_SVG = _svg('class="train-icon-svg" width="14" height="14"', `2.2"${_cap}<rect x="5" y="3" width="14" height="14" rx="3"/><path d="M5 10h14"/><path d="M12 3v7"/><circle cx="9" cy="13.5" r="0.7"/><circle cx="15" cy="13.5" r="0.7"/><path d="M8 21l2-4"/><path d="M16 21l-2-4"/>`);
const METRO_ICON_INNER_SVG = _svg('class="metro-icon-svg" width="14" height="14"', `2.3"${_cap}<polygon points="12 2 22 12 12 22 2 12"/><path d="M8.5 15.5V8.5l3.5 4.2 3.5-4.2v7"/>`);
const TRAM_ICON_INNER_SVG = _svg('class="tram-icon-svg" width="14" height="14"', `2.1"${_cap}<path d="M9 3h6M12 3v3"/><rect x="5" y="6" width="14" height="12" rx="2.5"/><path d="M5 12h14"/><circle cx="9" cy="15" r="0.7"/><circle cx="15" cy="15" r="0.7"/><path d="M8 21l1.5-3M16 21l-1.5-3"/>`);
const vehicleIconForMode = (mode) => (mode === 'metro' ? METRO_ICON_INNER_SVG : (mode === 'tram' ? TRAM_ICON_INNER_SVG : (mode === 'rail' ? TRAIN_ICON_INNER_SVG : CANONICAL_BUS_ICON_INNER_SVG)));

const MAP_POPUP_SVGS = {
  bus18: CANONICAL_BUS_ICON_INNER_SVG.replace('class="canonical-bus-icon--mid" width="14" height="14"', 'width="18" height="18"').replace('stroke-width="2.2"', 'stroke-width="2"'),
  speed: _svg('width="12" height="12"', '2"><path d="M13 2L3 14h9l-1 8 10-12h-9l1-8z"/>'),
  clock: _svg('width="12" height="12"', '2"><circle cx="12" cy="12" r="10"/><polyline points="12 6 12 12 16 14"/>'),
  compass: _svg('width="12" height="12"', '2"><polygon points="12 2 19 21 12 17 5 21 12 2"/>'),
  progress: _svg('width="12" height="12"', '2"><line x1="18" y1="20" x2="18" y2="10"/><line x1="12" y1="20" x2="12" y2="4"/><line x1="6" y1="20" x2="6" y2="14"/>'),
  share: _svg('width="14" height="14"', `2"${_cap}<circle cx="18" cy="5" r="3"></circle><circle cx="6" cy="12" r="3"></circle><circle cx="18" cy="19" r="3"></circle><line x1="8.59" y1="13.51" x2="15.42" y2="17.49"></line><line x1="15.41" y1="6.51" x2="8.59" y2="10.49"></line>`),
  arrowRight: _svg('width="14" height="14"', `2.5"${_cap}<line x1="5" y1="12" x2="19" y2="12"/><polyline points="12 5 19 12 12 19"/>`),
  openLine: _svg('width="14" height="14"', `2"${_cap}<polygon points="3 11 22 2 13 21 11 13 3 11"></polygon>`)
};

/**
 * Projects a stop position onto the nearest vertex of a route polyline using a
 * local equirectangular approximation. Returns [lat, lon] of the nearest
 * polyline vertex if within maxSnapM metres, otherwise null (keep true coords).
 * Pure helper — does not mutate any stop objects.
 */
function snapStopToPolyline(stopLat, stopLon, polyCoords, maxSnapM = 120) {
  if (!Array.isArray(polyCoords) || polyCoords.length < 10) return null;
  let bestD2 = Infinity;
  let bestLat = null;
  let bestLon = null;
  for (let i = 0; i < polyCoords.length; i++) {
    const p = polyCoords[i];
    if (!p || typeof p[0] !== 'number' || typeof p[1] !== 'number') continue;
    const meanLat = (stopLat + p[0]) / 2;
    const dLat = (p[0] - stopLat) * 111320;
    const dLon = (p[1] - stopLon) * 111320 * Math.cos(meanLat * Math.PI / 180);
    const d2 = dLat * dLat + dLon * dLon;
    if (d2 < bestD2) {
      bestD2 = d2;
      bestLat = p[0];
      bestLon = p[1];
    }
  }
  if (bestLat === null || Math.sqrt(bestD2) > maxSnapM) return null;
  return [bestLat, bestLon];
}

// Distance in meters between two lat/lon points
function mapDistanceMeters(lat1, lon1, lat2, lon2) {
  const dLat = (lat2 - lat1) * 111320;
  const dLon = (lon2 - lon1) * 111320 * Math.cos((lat1 * Math.PI) / 180);
  return Math.sqrt(dLat * dLat + dLon * dLon);
}

// Bearing angle in degrees between two lat/lon points (0 = North, 90 = East)
function mapBearing(lat1, lon1, lat2, lon2) {
  const y = Math.sin((lon2 - lon1) * Math.PI / 180) * Math.cos(lat2 * Math.PI / 180);
  const x = Math.cos(lat1 * Math.PI / 180) * Math.sin(lat2 * Math.PI / 180) -
            Math.sin(lat1 * Math.PI / 180) * Math.cos(lat2 * Math.PI / 180) * Math.cos((lon2 - lon1) * Math.PI / 180);
  const brng = Math.atan2(y, x) * 180 / Math.PI;
  return Math.round((brng + 360) % 360);
}

function mapSafeLegColor(rawColor, fallback) {
  return (typeof rawColor === 'string' && /^#[0-9a-fA-F]{3,8}$|^rgba?\([0-9,.\s%]+\)$/.test(rawColor.trim()))
    ? rawColor.trim()
    : fallback;
}

function buildItineraryWalkPinLabel(pin, pinMeta) {
  const rawName = (pin && pin.rawName) || mapT(pin?.fallbackKey, null, pin?.fallbackText || '');
  const header = String(mapT(pin?.headerKey, { name: rawName }, rawName) || '').replace(/<[^>]*>/g, '').trim();
  const meta = String(pinMeta || '').trim();
  return [header, meta].filter(Boolean).join(' · ');
}

function buildItineraryNodeLabel(cfg) {
  const line = cfg?.leg?.lineCode || '';
  const stopName = cfg?.stop?.name || '';
  const action = cfg?.role === 'alight'
    ? mapT('map.itin.alightLine', { line }, `Baixar de ${line}`)
    : mapT('map.itin.boardLine', { line }, `Pujar a ${line}`);
  const parts = [action, stopName];
  if (cfg?.role !== 'alight' && cfg?.leg?.departureTime && cfg.leg.departureTime !== 'En breu') {
    parts.push(cfg.leg.departureTime);
  }
  return parts.filter(Boolean).join(' · ');
}

function fitItineraryBoundsOnMap(map, points) {
  if (!map || !Array.isArray(points) || points.length < 2) return false;
  if (typeof L === 'undefined' || typeof L.latLngBounds !== 'function') return false;
  const size = typeof map.getSize === 'function' ? map.getSize() : null;
  if (size && (size.x <= 0 || size.y <= 0)) return false;

  const bounds = L.latLngBounds(points);
  if (!bounds || !bounds.isValid()) return false;

  const isNarrow = (size && size.x <= 768) || (typeof window !== 'undefined' && window.innerWidth <= 768);
  if (isNarrow && size) {
    const padX = Math.max(28, Math.min(56, Math.round(size.x * 0.14)));
    const padTop = Math.max(48, Math.min(82, Math.round(size.y * 0.18)));
    const padBottom = Math.max(64, Math.min(96, Math.round(size.y * 0.22)));
    map.fitBounds(bounds, {
      paddingTopLeft: [padX, padTop],
      paddingBottomRight: [padX, padBottom],
      maxZoom: 16,
      animate: false
    });
  } else {
    map.fitBounds(bounds, { padding: [60, 60], maxZoom: 16 });
  }
  return true;
}

function layoutItineraryBadgeList(map, badgeMarkers) {
  if (!map || !Array.isArray(badgeMarkers) || badgeMarkers.length === 0) return;
  const size = typeof map.getSize === 'function' ? map.getSize() : null;
  const mapW = (size && size.x > 0) ? size.x : 1280;
  const mapH = (size && size.y > 0) ? size.y : 800;
  const baseCompact = map.getZoom() <= 10 || mapW <= 480;
  const pad = 8;
  const edgeMargin = 8;
  const minX = edgeMargin;
  const maxX = Math.max(minX, mapW - edgeMargin);
  const minY = edgeMargin;
  const maxY = Math.max(minY, mapH - edgeMargin);
  const placed = [];
  const overlapArea = (a, b) => Math.max(0, Math.min(a.r, b.r) - Math.max(a.l, b.l)) * Math.max(0, Math.min(a.b, b.b) - Math.max(a.t, b.t));

  const obstacles = [];
  const container = typeof map.getContainer === 'function' ? map.getContainer() : null;
  const containerRect = (container && typeof container.getBoundingClientRect === 'function')
    ? container.getBoundingClientRect()
    : null;
  const pushOverlayRect = (el, extraPad = 4) => {
    if (!el || el.hidden || !containerRect || typeof el.getBoundingClientRect !== 'function') return;
    if (el.style && el.style.display === 'none') return;
    const r = el.getBoundingClientRect();
    if (!r || r.width <= 0 || r.height <= 0) return;
    const box = {
      l: r.left - containerRect.left - extraPad,
      t: r.top - containerRect.top - extraPad,
      r: r.right - containerRect.left + extraPad,
      b: r.bottom - containerRect.top + extraPad
    };
    if (box.r > 0 && box.l < mapW && box.b > 0 && box.t < mapH) obstacles.push(box);
  };

  if (container && containerRect && containerRect.width > 0 && containerRect.height > 0) {
    if (typeof container.querySelector === 'function') {
      pushOverlayRect(container.querySelector('.leaflet-control-zoom'), 4);
      pushOverlayRect(container.querySelector('.leaflet-control-attribution'), 4);
      pushOverlayRect(container.querySelector('.user-location-badge'), 4);
    }
    if (typeof container.querySelectorAll === 'function') {
      container.querySelectorAll('.itinerary-walk-pin').forEach((pin) => pushOverlayRect(pin, 4));
    }
    const parent = container.parentElement;
    if (parent && typeof parent.querySelector === 'function') {
      pushOverlayRect(parent.querySelector('.plan-map-pick-banner'), 4);
      pushOverlayRect(parent.querySelector('.btn-floating-routes'), 6);
    }
  } else if (mapW <= 768) {
    obstacles.push({ l: 0, t: 0, r: 52, b: 86 });
    obstacles.push({ l: 0, t: Math.max(0, mapH - 86), r: mapW, b: mapH });
  }

  for (const item of badgeMarkers) {
    const root = item.marker?.getElement?.();
    const el = root ? root.querySelector('.itinerary-node-badge') : null;
    if (!el) continue;

    el.classList.toggle('is-compact', baseCompact);
    let w = el.offsetWidth || 190;
    let h = el.offsetHeight || 42;
    if (!baseCompact && w > mapW - edgeMargin * 2) {
      el.classList.add('is-compact');
      w = el.offsetWidth || Math.min(160, w);
      h = el.offsetHeight || h;
    }

    const p = map.latLngToContainerPoint(item.marker.getLatLng());
    const stepY = h + 10;
    const leftX = -(w - item.anchorX * 2);
    const minDx = minX - (p.x - item.anchorX);
    const maxDx = maxX - (p.x - item.anchorX + w);
    const clampDx = (dx) => (minDx <= maxDx ? Math.max(minDx, Math.min(maxDx, dx)) : Math.round((minDx + maxDx) / 2));
    const minDy = minY - (p.y - item.anchorY);
    const maxDy = maxY - (p.y - item.anchorY + h);
    const clampDy = (dy) => (minDy <= maxDy ? Math.max(minDy, Math.min(maxDy, dy)) : Math.round((minDy + maxDy) / 2));

    const clampedX0 = Math.round(clampDx(0));
    const candidates = [
      [0, 0], [0, -stepY], [0, stepY], [leftX, 0], [leftX, -stepY],
      [leftX, stepY], [0, -stepY * 2], [0, stepY * 2], [leftX, -stepY * 2], [leftX, stepY * 2],
      [clampedX0, 0], [clampedX0, -stepY], [clampedX0, stepY],
      [clampedX0, Math.round(clampDy(0))], [clampedX0, Math.round(clampDy(-stepY))], [clampedX0, Math.round(clampDy(stepY))]
    ];

    let best = candidates[0];
    let bestScore = Infinity;
    for (const cand of candidates) {
      const rawL = p.x - item.anchorX + cand[0];
      const rawT = p.y - item.anchorY + cand[1];
      const rawR = rawL + w;
      const rawB = rawT + h;
      const box = { l: rawL - pad, t: rawT - pad, r: rawR + pad, b: rawB + pad };
      const rawBox = { l: rawL, t: rawT, r: rawR, b: rawB };

      const overflowX = Math.max(0, minX - rawL) + Math.max(0, rawR - maxX);
      const overflowY = Math.max(0, minY - rawT) + Math.max(0, rawB - maxY);
      let badgeOverlap = 0;
      for (const other of placed) badgeOverlap += overlapArea(box, other);
      let obstacleOverlap = 0;
      for (const obs of obstacles) obstacleOverlap += overlapArea(rawBox, obs);

      const score = overflowX * 100000 + overflowY * 50000 + badgeOverlap * 100 + obstacleOverlap * 10;
      if (score === 0) { best = cand; break; }
      if (score < bestScore) { bestScore = score; best = cand; }
    }

    const finalDx = Math.round(clampDx(best[0]));
    const finalDy = Math.round(best[1]);
    const finalL = p.x - item.anchorX + finalDx;
    const finalT = p.y - item.anchorY + finalDy;
    el.style.setProperty('--badge-dx', `${finalDx}px`);
    el.style.setProperty('--badge-dy', `${finalDy}px`);
    placed.push({ l: finalL - pad, t: finalT - pad, r: finalL + w + pad, b: finalT + h + pad });
  }
}

function sourceToggleLabels() {
  return {
    expandLabel: mapT('map.popup.sourceInfoExpand', null, "Veure d'on prové aquesta posició"),
    collapseLabel: mapT('map.popup.sourceInfoCollapse', null, "Amagar origen d'aquesta posició")
  };
}

function resolveSourceInfo(bus, isEst, isGhost) {
  if (isGhost) return { shortText: '', detailText: '' };
  if (bus.positionSource === 'stop_predictions') {
    return {
      shortText: mapT('map.popup.sourceStopPreds', null, 'Posició estimada (previsions)'),
      detailText: mapT('map.popup.sourceDetailStopPreds', null, "Posició estimada a partir de les previsions d'arribada (ETA) a les parades properes — no és GPS directe.")
    };
  }
  if (isEst || bus.positionSource === 'gps_extrapolated') {
    return {
      shortText: mapT('map.popup.sourceDeadReckoning', null, 'Càlcul per estima (GPS perdut)'),
      detailText: mapT('map.popup.sourceDetailDeadReckoning', null, "Posició estimada al llarg de la ruta a partir de l'últim GPS real rebut (senyal temporalment perdut).")
    };
  }
  if (bus.positionSource === 'operator_gps') {
    return {
      shortText: mapT('map.popup.sourceAmbGps', null, 'GPS en directe (AMB)'),
      detailText: mapT('map.popup.sourceDetailAmbGps', null, "GPS en temps real rebut del canal de vehicles d'AMB.")
    };
  }
  return {
    shortText: mapT('map.popup.sourceLiveGps', null, 'GPS Directe (SIRI)'),
    detailText: mapT('map.popup.sourceDetailLiveGps', null, "GPS en temps real rebut directament del canal SIRI de l'operador.")
  };
}

function sourceNoticeHtml(sourceNoticeId, sourceNoticeOpen, sourceInfo, attribution) {
  if (!sourceInfo || !sourceInfo.detailText) return '';
  const title = mapT('map.popup.sourceDetailTitle', null, 'Origen de la posició');
  const meta = attribution ? `<span class="map-popup-source-meta">${escHtml(attribution)}</span>` : '';
  return `<div id="${escHtml(sourceNoticeId)}" class="map-popup-source-notice${sourceNoticeOpen ? ' is-open' : ''}"><span class="map-popup-source-icon" aria-hidden="true">i</span><div class="map-popup-source-copy"><strong>${escHtml(title)}:</strong> ${escHtml(sourceInfo.detailText)}${meta}</div></div>`;
}

function bindPopupNoticeToggle(selector, noticeClass, getLabels) {
  document.addEventListener('click', (ev) => {
    const btn = ev.target?.closest?.(selector);
    if (!btn) return;
    const card = btn.closest('.map-popup-card');
    const notice = card?.querySelector(noticeClass);
    if (!notice) return;
    const open = !notice.classList.contains('is-open');
    notice.classList.toggle('is-open', open);
    const { expandLabel, collapseLabel } = getLabels();
    const controlsId = notice.id || btn.getAttribute('aria-controls') || '';
    if (window.__ArriboShared?.syncDisclosureButton) {
      window.__ArriboShared.syncDisclosureButton(btn, {
        expanded: open,
        expandLabel,
        collapseLabel,
        controlsId
      });
    } else {
      const label = open ? collapseLabel : expandLabel;
      btn.setAttribute('aria-expanded', String(open));
      btn.setAttribute('aria-label', label);
      btn.setAttribute('title', label);
      if (controlsId) btn.setAttribute('aria-controls', controlsId);
    }
  });
}

function bindLandingScrollUpZoom(app) {
  const mapEl = document.getElementById('network-map-container');
  if (!mapEl || typeof mapEl.addEventListener !== 'function' || mapEl.dataset?.wheelZoomReady === '1') return;
  if (mapEl.dataset) mapEl.dataset.wheelZoomReady = '1';
  const resetBtn = document.getElementById('network-map-reset-view');
  let baseZoom = null;
  let baseCenter = null;
  let boundMap = null;
  let zoomAcc = 0;
  let zoomDir = 0;
  let zoomTimer = null;
  let lastZoomAt = 0;
  const resetZoom = () => {
    zoomAcc = 0;
    zoomDir = 0;
    if (zoomTimer) {
      clearTimeout(zoomTimer);
      zoomTimer = null;
    }
  };
  const syncResetBtn = (map) => {
    if (!resetBtn || !map) return;
    if (baseZoom === null && typeof map.getZoom === 'function') {
      baseZoom = map.getZoom();
      if (typeof map.getCenter === 'function') baseCenter = map.getCenter();
    }
    const z = typeof map.getZoom === 'function' ? map.getZoom() : null;
    const onLanding = Boolean(document.body?.classList?.contains('is-landing-view'));
    resetBtn.hidden = !(onLanding && z !== null && baseZoom !== null && z > baseZoom + 0.01);
  };
  const ensureMapSynced = (map) => {
    if (!map || boundMap === map) return;
    boundMap = map;
    if (baseZoom === null && typeof map.getZoom === 'function') {
      baseZoom = map.getZoom();
      if (typeof map.getCenter === 'function') baseCenter = map.getCenter();
    }
    if (typeof map.on === 'function') map.on('zoomend', () => syncResetBtn(map));
    syncResetBtn(map);
  };
  if (resetBtn && typeof resetBtn.addEventListener === 'function' && !resetBtn.dataset?.ready) {
    if (resetBtn.dataset) resetBtn.dataset.ready = '1';
    resetBtn.addEventListener('click', () => {
      const map = app?.networkMap?.map;
      if (!map) return;
      if (baseZoom !== null && baseCenter && typeof map.setView === 'function') {
        map.setView(baseCenter, baseZoom, { animate: true });
      } else if (baseZoom !== null && typeof map.setZoom === 'function') {
        map.setZoom(baseZoom);
      }
      resetBtn.hidden = true;
    });
  }
  mapEl.addEventListener('wheel', (e) => {
    const body = document.body;
    const map = app?.networkMap?.map;
    const rawDy = Number(e?.deltaY);
    const rawDx = Number(e?.deltaX);
    const dy = (e?.shiftKey && rawDy === 0 && Number.isFinite(rawDx) && rawDx !== 0) ? rawDx : rawDy;
    const dir = dy < 0 ? 1 : (dy > 0 && e?.shiftKey ? -1 : 0);
    if (!map || !Number.isFinite(dy) || dir === 0 || e?.ctrlKey || e?.metaKey) {
      resetZoom();
      return;
    }
    if (!body?.classList?.contains('is-landing-view')
        || body.classList.contains('is-map-explore')
        || body.classList.contains('is-map-collapsed')) {
      resetZoom();
      return;
    }
    const y = typeof window.scrollY === 'number' ? window.scrollY : (window.pageYOffset || 0);
    if (y > 0 || window.TransitUtils?.ModalFocusManager?.isOpen?.()) {
      resetZoom();
      return;
    }
    if (e?.target?.closest?.('.leaflet-popup, .network-map-filter-menu')) {
      resetZoom();
      return;
    }
    ensureMapSynced(map);
    if (typeof e.preventDefault === 'function') e.preventDefault();
    if (zoomDir !== dir) {
      zoomAcc = 0;
      zoomDir = dir;
    }
    const scale = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? 400 : 1;
    zoomAcc += Math.abs(dy) * scale;
    clearTimeout(zoomTimer);
    zoomTimer = setTimeout(resetZoom, 250);
    const now = Date.now();
    if (zoomAcc < 40 || now - lastZoomAt < 180) return;
    resetZoom();
    lastZoomAt = now;
    const z = typeof map.getZoom === 'function' ? map.getZoom() : null;
    const maxZ = typeof map.getMaxZoom === 'function' ? map.getMaxZoom() : Infinity;
    const minZ = typeof map.getMinZoom === 'function' ? map.getMinZoom() : -Infinity;
    if (dir > 0) {
      if (z !== null && z >= maxZ) return;
      if (typeof map.setZoomAround === 'function' && typeof map.mouseEventToContainerPoint === 'function' && z !== null) {
        map.setZoomAround(map.mouseEventToContainerPoint(e), Math.min(maxZ, z + 1));
      } else if (typeof map.zoomIn === 'function') {
        map.zoomIn(1);
      }
    } else {
      if (z !== null && z <= minZ) return;
      if (typeof map.setZoomAround === 'function' && typeof map.mouseEventToContainerPoint === 'function' && z !== null) {
        map.setZoomAround(map.mouseEventToContainerPoint(e), Math.max(minZ, z - 1));
      } else if (typeof map.zoomOut === 'function') {
        map.zoomOut(1);
      }
    }
    syncResetBtn(map);
  }, { passive: false });
}

function bindLandingExpandMapButton(app) {
  const d = typeof document !== 'undefined' ? document : null;
  const g = (id) => d && d.getElementById(id);
  const btn = g('btn-landing-expand-map');
  if (!btn || btn.dataset?.ready) return;
  if (btn.dataset) btn.dataset.ready = '1';
  const focusNoScroll = (el) => {
    if (!el || typeof el.focus !== 'function' || el.disabled || el.hidden || el.inert || el.getAttribute?.('aria-hidden') === 'true') return false;
    if (typeof window.getComputedStyle === 'function' && typeof Element === 'function' && el instanceof Element) {
      const s = window.getComputedStyle(el);
      if (s.display === 'none' || s.visibility === 'hidden') return false;
    }
    try { el.focus({ preventScroll: true }); } catch { try { el.focus(); } catch { return false; } }
    return d.activeElement === el;
  };
  btn.addEventListener('click', () => {
    const ae = d.activeElement;
    const hadFocus = Boolean(ae && (ae === btn || btn.contains?.(ae)));
    app.scrollToLandingTop();
    const inv = () => app.networkMap?.map?.invalidateSize?.();
    if (typeof requestAnimationFrame === 'function') requestAnimationFrame(inv);
    else inv();
    if (hadFocus && !focusNoScroll(g('network-map-fullscreen'))) focusNoScroll(g('landing-hero-search-input'));
  });
}

if (typeof window !== 'undefined') {
  window.vehicleIconForMode = vehicleIconForMode;
  window.TransitMapHelpers = {
    escHtml,
    mapT,
    mapFmtMeters,
    CANONICAL_BUS_ICON_INNER_SVG,
    TRAIN_ICON_INNER_SVG,
    METRO_ICON_INNER_SVG,
    TRAM_ICON_INNER_SVG,
    vehicleIconForMode,
    MAP_POPUP_SVGS,
    snapStopToPolyline,
    calculateDistanceMeters: mapDistanceMeters,
    calculateBearing: mapBearing,
    safeLegColor: mapSafeLegColor,
    buildItineraryWalkPinLabel,
    buildItineraryNodeLabel,
    fitItineraryBoundsOnMap,
    layoutItineraryBadgeList,
    sourceToggleLabels,
    resolveSourceInfo,
    sourceNoticeHtml,
    bindPopupNoticeToggle,
    bindLandingScrollUpZoom,
    bindLandingExpandMapButton
  };
}
