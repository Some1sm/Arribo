import { ArriboI18n } from '../../i18n/i18n.js';
import { TransitUtils } from '../../shared/utils.js';

export function showLandingView() {
  this.activeRequestSeq = (this.activeRequestSeq || 0) + 1;
  this._inFlightRefreshKey = null;
  this._lineDetailsReq?.cancel();
  this._targetEtaReq?.cancel();
  this._scheduleSeq = (this._scheduleSeq || 0) + 1;
  this._scheduleReq?.cancel();
  this._cancelRailStationRequest();

  const landingView = document.getElementById('view-landing');
  const activeLineView = document.getElementById('view-active-line');

  if (landingView) {
    landingView.classList.add('active');
    landingView.removeAttribute('style');
  }
  if (activeLineView) {
    activeLineView.classList.remove('active');
    activeLineView.removeAttribute('style');
  }
  document.body?.classList?.add('is-landing-view');
  this._setWorkspaceReordering?.(false);
  this._syncNetworkMapFullscreen?.();
  this.syncLandingOpRowOverflow?.();

  const badge = document.getElementById('header-line-badge');
  const modeBadge = document.getElementById('header-mode-badge');
  const subtitle = document.getElementById('header-subtitle');

  if (badge) {
    badge.innerHTML = `<svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
      <path d="M4.7 17.5H3.4A1.4 1.4 0 0 1 2 16.1V6.4A1.4 1.4 0 0 1 3.4 5H17.5A4.5 4.5 0 0 1 22 9.5v6.6a1.4 1.4 0 0 1-1.4 1.4h-1.3"/>
      <path d="M9.3 17.5h5.4"/>
      <path d="M2 11.6h20"/>
      <path d="M7.5 5v6.6M12.5 5v6.6M17.6 5.2v6.4"/>
      <circle cx="7" cy="17.5" r="2.3"/>
      <circle cx="17" cy="17.5" r="2.3"/>
    </svg>`;
    badge.removeAttribute('style');
  }
  if (modeBadge) {
    modeBadge.textContent = 'Temps Real';
    modeBadge.className = 'header-mode-badge universal';
  }
  if (subtitle) {
    subtitle.textContent = 'Mataró Bus Urbà en directe';
  }

  document.title = 'Arribo! | Transport públic en temps real';
  this._landingFavRefreshElapsed = 0;
  this.renderLandingHeader();
  this.renderLandingFavoriteLines();
  this.renderLandingFavorites();
  this.updateHeaderFavoritesBadge();

  this.resumeNetworkMap();
  if (typeof requestAnimationFrame === 'function') {
    requestAnimationFrame(() => this.networkMap?.map?.invalidateSize?.());
  }
}

export function showActiveLineView() {
  this.ensureViewModeControlsExist();
  const landingView = document.getElementById('view-landing');
  const activeLineView = document.getElementById('view-active-line');

  if (landingView) {
    landingView.classList.remove('active');
    landingView.removeAttribute('style');
  }
  if (activeLineView) {
    activeLineView.classList.add('active');
    activeLineView.removeAttribute('style');
  }
  document.body?.classList?.remove('is-landing-view', 'is-map-explore', 'is-map-collapsed');
  this._scrollingToLandingTop = false;
  this.closeNetworkMapFilter?.({ restoreFocus: false });
  TransitUtils?.OverlayCoordinator?.dismissAll?.();
  this._syncNetworkMapFullscreen?.();
  this.setLandingForegroundInert(false);

  this.pauseNetworkMap();

  if (this.mapController) {
    this.mapController.invalidateSize();
    setTimeout(() => {
      this.mapController?.invalidateSize();
      this.mapController?.fitRouteBounds();
    }, 100);
    setTimeout(() => {
      this.mapController?.invalidateSize();
      this.mapController?.fitRouteBounds();
    }, 350);
  }
}

export function _preferredScrollBehavior() {
  return TransitUtils?.prefersReducedMotion?.() ? 'auto' : 'smooth';
}

export function scrollToLandingTop() {
  document.body?.classList?.remove('is-map-collapsed');
  const y = typeof window.scrollY === 'number' ? window.scrollY : (window.pageYOffset || 0);
  const behavior = this._preferredScrollBehavior();
  this._lastLandingScrollY = y;
  this._scrollingToLandingTop = behavior === 'smooth' && y > 0;
  if (typeof window.scrollTo === 'function') {
    window.scrollTo({ top: 0, behavior });
  }
  const afterY = typeof window.scrollY === 'number' ? window.scrollY : (window.pageYOffset || 0);
  if (behavior !== 'smooth' || afterY <= 0) {
    this._scrollingToLandingTop = false;
    this._lastLandingScrollY = 0;
  }
}

export function navigateToLanding() {
  this.activeLineId = null;
  if (window.location.hash) {
    window.history.pushState(null, '', window.location.pathname);
  }
  this.showLandingView();
  this.renderLandingLines();
  this.scrollToLandingTop();
}

export function switchLine(lineId, direction = null) {
  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
  this.activeLineId = String(lineId);
  this.selectedVehicleId = null;
  this._scheduleSeq = (this._scheduleSeq || 0) + 1;
  this._scheduleReq?.cancel();
  this._cancelRailStationRequest();
  this._scheduleData = null;
  this._scheduleStopId = '';
  this._scheduleDayType = null;
  this._scheduleDir = null;
  this.mapController?.clearVehicleTrail();

  const lineObj = this.railCatalogLine(lineId) || this.availableLines.find(l =>
    String(l.id).toLowerCase() === String(lineId).toLowerCase() ||
    String(l.code).toLowerCase() === String(lineId).toLowerCase()
  );
  if (direction !== null) {
    this.activeDirection = String(direction);
    this._autoPickActiveDirLine = null;
  } else if (lineObj?.directions?.length > 0) {
    this.activeDirection = String(lineObj.directions[0].dirId !== undefined ? lineObj.directions[0].dirId : '0');
    this._autoPickActiveDirLine = String(lineId);
  } else {
    this.activeDirection = '0';
    this._autoPickActiveDirLine = String(lineId);
  }

  const hash = `#l${this.activeLineId}`;
  if (window.location.hash !== hash) {
    window.history.pushState(null, '', hash);
  }

  this.showActiveLineView();
  this.updateActiveLineFavButton();
  this.syncSchedulePlacement();
  if (!this.isMapWidthExpanded() || this.stopsViewMode === 'schedule') {
    this.loadLineSchedule();
  }

  if (lineObj) {
    this.updateHeaderBrand(lineObj);
    this.renderLineBanner(lineObj);
    this.renderDirectionButtons(lineObj.directions || [], this.activeDirection);
  }

  const routeKey = `${this.activeLineId}_${this.activeDirection}`;
  const cached = this.lineCache.get(routeKey);
  let activeTargetId = null;
  if (cached) {
    this.activeLineData = cached;
    this.allStops = cached.stops || [];
    const savedStopId = this.targetStopsByLine[routeKey] || null;
    activeTargetId = savedStopId || this.allStops[0]?.id || null;
    this.populateSelect('target-stop-select', this.allStops, activeTargetId);
    this.renderRouteTimeline(cached, activeTargetId);
    this.renderStopsBrowser(cached, this.activeLineId);
  } else {
    this.mapController?.clearAll();
    this.activeLineData = null;
  }

  const etaCacheKey = activeTargetId ? `${routeKey}_${activeTargetId}` : null;
  const cachedEta = etaCacheKey ? this.targetEtaCache.get(etaCacheKey) : null;
  if (cachedEta && (Date.now() - cachedEta.ts < this.TARGET_ETA_TTL_MS)) {
    this.renderTargetCard(cachedEta.data, cached || lineObj);
  } else {
    const activeStop = this.allStops.find(s => String(s.id || s.mouteStopId || s.code) === String(activeTargetId)) || this.allStops[0];
    const stopName = activeStop?.name || t('stop.selected');
    const stopCode = activeStop?.code || activeStop?.id || '...';
    const activeDirObj = (lineObj?.directions || []).find(d => String(d.dirId ?? d.id) === String(this.activeDirection)) || lineObj?.directions?.[0];
    const destName = activeDirObj?.name || lineObj?.name || t('common.destination');
    this.renderTargetCardLoading(cached || lineObj, stopName, stopCode, destName);
  }

  this.secondsRemaining = this.pollInterval;
  this.updateCountdownLabel();
  this.refreshAllData(true);
  this.startAnimationLoop();
  if (typeof window.scrollTo === 'function') {
    window.scrollTo({ top: 0, behavior: this._preferredScrollBehavior() });
  }
}

export function switchDirection(dirId, opts = {}) {
  if (!dirId || dirId === this.activeDirection) return;
  if (this.activeDirection !== 'both') {
    this._lastSingleDir = this.activeDirection;
  }
  if (!opts.auto) {
    this._autoPickActiveDirLine = null;
  }
  this.activeDirection = String(dirId);
  this._cancelRailStationRequest();
  if (this.activeDirection !== 'both') {
    this._scheduleDir = this.activeDirection;
    if (this._scheduleData) {
      this._scheduleStopId = '';
      this.renderLineSchedule();
    }
  }
  this.selectedVehicleId = null;
  this.mapController?.clearVehicleTrail();

  const dirButtons = document.querySelectorAll('.btn-direction, .btn-stops-dir-tab');
  dirButtons.forEach(btn => {
    const bDir = btn.getAttribute('data-dir-id') || btn.getAttribute('data-direction');
    const isMatch = String(bDir) === String(dirId);
    btn.classList.toggle('active', isMatch);
    if (isMatch) {
      btn.classList.add('loading');
    } else {
      btn.classList.remove('loading');
    }
  });

  const lId = this.activeLineId;
  const routeKey = `${lId}_${this.activeDirection}`;
  const cached = this.lineCache.get(routeKey);
  if (cached) {
    this.activeLineData = cached;
    const isBoth = this.activeDirection === 'both' || cached.direction === 'both';
    if (isBoth && cached.allDirections && cached.allDirections.length > 1) {
      const merged = [];
      for (const dir of cached.allDirections) {
        for (const s of (dir.stops || [])) {
          const last = merged[merged.length - 1];
          if (!last || String(last.id || last.mouteStopId || last.code) !== String(s.id || s.mouteStopId || s.code)) {
            merged.push(s);
          }
        }
      }
      this.allStops = merged.map((s, idx) => ({ ...s, seq: idx + 1 }));
    } else {
      this.allStops = cached.stops || [];
    }

    const savedStopId = this.targetStopsByLine[routeKey] || null;
    const isSavedValid = savedStopId && this.allStops.some(s => String(s.id || s.mouteStopId || s.code) === String(savedStopId));
    const activeTargetId = isSavedValid ? savedStopId : (this.allStops[0]?.id || this.allStops[0]?.mouteStopId || this.allStops[0]?.code || null);

    this.updateHeaderBrand(cached);
    this.renderLineBanner(cached);
    this.populateSelect('target-stop-select', cached, activeTargetId);
    this.renderRouteTimeline(cached, activeTargetId);
    this.renderStopsBrowser(cached, lId);

    const lineColor = cached.color || '#009485';
    const coords = cached.coords || cached.polyline || cached.allDirections?.[0]?.coords || cached.allDirections?.[0]?.polyline || [];
    const secondaryCoords = isBoth ? (cached.secondaryCoords || cached.allDirections?.[1]?.coords || cached.allDirections?.[1]?.polyline || null) : null;
    const secondaryStops = isBoth ? (cached.secondaryStops || cached.allDirections?.[1]?.stops || null) : null;
    const secondaryColor = isBoth ? (cached.secondaryColor || '#38bdf8') : '#38bdf8';

    this.mapController.renderStops(
      cached.stops || [],
      activeTargetId,
      (s) => this.inspectStop(s.id || s.mouteStopId, s.name),
      true,
      lineColor,
      coords,
      secondaryCoords,
      secondaryStops,
      secondaryColor,
      lId,
      this.activeDirection,
      cached.geometryEstimated === undefined ? null : { estimated: Boolean(cached.geometryEstimated), source: String(cached.geometrySource || '') }
    );
    this.renderMapDirectionLegend(cached, isBoth, lineColor, secondaryColor);
  } else if (this.activeLineData) {
    const etaMins = document.getElementById('target-countdown');
    if (etaMins) {
      etaMins.innerHTML = '<span class="loading-spinner-inline" style="width:22px; height:22px; border-width:3px; margin-right:6px;"></span>';
    }
  }

  const refreshPromise = this.refreshAllData(true);
  const expectedSeq = this.activeRequestSeq;
  refreshPromise.finally(() => {
    if (this.activeRequestSeq === expectedSeq) {
      document.querySelectorAll('.btn-direction.loading, .btn-stops-dir-tab.loading').forEach(b => b.classList.remove('loading'));
    }
  });
}

export function renderMapDirectionLegend(lData, isBoth, primaryColor, secondaryColor) {
  const legend = document.getElementById('map-direction-legend');
  if (!legend) return;
  const dirs = (lData?.allDirections && lData.allDirections.length >= 2)
    ? lData.allDirections
    : (lData?.directions || []);
  const hasTwoDirs = dirs.length >= 2 || Boolean(lData?.secondaryStops?.length || lData?.secondaryCoords?.length);
  if (!isBoth || !hasTwoDirs) {
    legend.hidden = true;
    legend.replaceChildren();
    return;
  }

  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
  legend.hidden = false;
  legend.replaceChildren();

  const labelEl = document.createElement('span');
  labelEl.className = 'map-dir-legend-label';
  labelEl.textContent = t('map.dirLegendLabel');
  legend.appendChild(labelEl);

  const items = [
    {
      name: dirs[0]?.name || t('app.dirN', { id: 1 }),
      color: primaryColor || 'var(--c10-primary)'
    },
    {
      name: dirs[1]?.name || t('app.dirN', { id: 2 }),
      color: secondaryColor || 'var(--brand)'
    }
  ];

  for (const item of items) {
    const chip = document.createElement('span');
    chip.className = 'map-dir-legend-item';
    const dot = document.createElement('span');
    dot.className = 'map-dir-legend-dot';
    dot.setAttribute('aria-hidden', 'true');
    dot.style.setProperty('--dir-dot-color', item.color);
    const text = document.createElement('span');
    text.textContent = item.name;
    chip.appendChild(dot);
    chip.appendChild(text);
    legend.appendChild(chip);
  }
}

export const appViewsMethods = {
  showLandingView,
  showActiveLineView,
  _preferredScrollBehavior,
  scrollToLandingTop,
  navigateToLanding,
  switchLine,
  switchDirection,
  renderMapDirectionLegend
};
