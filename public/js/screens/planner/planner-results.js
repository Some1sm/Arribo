/**
 * planner-results.js — journey search, error views, and connectivity status.
 */

(() => {
  'use strict';

  function resolveNetworkErrorCopy(app, view) {
    let title = app.t('plan.connectErrTitle');
    let desc = app.t('plan.connectErrDesc');
    if (view.errKind === 'offline') {
      title = app.t('plan.offlineErrTitle');
      desc = app.t('plan.offlineErrDesc');
    } else if (view.errKind === 'unavailable') {
      title = app.t('plan.serverUnavailableTitle');
      desc = app.t('plan.serverUnavailableDesc');
    } else if (view.errKind === 'http' && view.httpStatus) {
      desc = app.t('plan.httpError', { status: view.httpStatus });
    } else if (view.serverMessage) {
      desc = view.serverMessage;
    }
    return { title, desc };
  }

  Object.assign(globalThis.PlannerPageApp.prototype, {
  async runSearch(targetIndex = 0) {
    this.stopPolling();
    this.searchAbortController?.abort();
    this.searchAbortController = new AbortController();
    const requestId = this.searchGeneration = (this.searchGeneration || 0) + 1;

    const originEl = document.getElementById('page-planner-origin');
    const destEl = document.getElementById('page-planner-dest');
    const originVal = originEl?.value.trim();
    const destVal = destEl?.value.trim();
    const resultsContainer = document.getElementById('page-planner-results');
    if (!resultsContainer) return;

    if (!this.validateEndpoints()) {
      return;
    }

    this.lastResultView = null;
    if (this.mapController && typeof this.mapController.clearItinerary === 'function') {
      this.mapController.clearItinerary();
    }
    this.setSecondaryOptionsVisibility(false);
    const calculatingMsg = this.t('plan.calculating');
    resultsContainer.innerHTML = `
      <div class="planner-loading-state">
        <div class="planner-loading-spinner"></div>
        <div class="planner-loading-label">${this.esc(calculatingMsg)}</div>
      </div>
    `;
    window.TransitUtils?.announceStatus?.(calculatingMsg, 'polite');

    try {
      const fromQuery = originEl?.dataset?.stopId || originVal.replace(/\s*\([^)]*\)$/, '').trim();
      const toQuery = destEl?.dataset?.stopId || destVal.replace(/\s*\([^)]*\)$/, '').trim();
      let url = `/api/mataro/plan?from=${encodeURIComponent(fromQuery)}&to=${encodeURIComponent(toQuery)}&fromName=${encodeURIComponent(originVal)}&toName=${encodeURIComponent(destVal)}&preference=${encodeURIComponent(this.selectedPreference || 'fastest')}`;
      if (this.timeMode === 'future') {
        const timeVal = document.getElementById('plan-time-val')?.value;
        const dateVal = document.getElementById('plan-date-val')?.value;
        if (timeVal) url += `&departureTime=${encodeURIComponent(timeVal)}`;
        if (dateVal) url += `&departureDate=${encodeURIComponent(dateVal)}`;
      }
      if (originEl?.dataset?.lat && originEl?.dataset?.lon) {
        url += `&fromLat=${originEl.dataset.lat}&fromLon=${originEl.dataset.lon}`;
      }
      if (destEl?.dataset?.lat && destEl?.dataset?.lon) {
        url += `&toLat=${destEl.dataset.lat}&toLon=${destEl.dataset.lon}`;
      }
      url += `&walkingSpeed=${encodeURIComponent(document.getElementById('plan-walking-speed')?.value || 80)}&maxWalkingDistance=${encodeURIComponent(document.getElementById('plan-max-walk')?.value || 2000)}`;
      const res = await fetch(url, { signal: this.searchAbortController.signal });
      if (!res.ok) {
        let serverErrorMsg = null;
        try {
          const errJson = await res.json();
          if (errJson.error) serverErrorMsg = errJson.error;
        } catch {}
        const httpErr = new Error(serverErrorMsg || this.t('plan.httpError', { status: res.status }));
        httpErr._httpStatus = serverErrorMsg ? null : res.status;
        throw httpErr;
      }

      const data = await res.json();
      if (requestId !== this.searchGeneration) return;

      if (!data.success) {
        this.currentItineraries = [];
        this._lastRenderedFingerprint = null;
        const scrollHint = document.getElementById('plan-scroll-hint');
        if (scrollHint) scrollHint.style.display = 'none';
        const searchBox = document.getElementById('plan-search-box');
        if (searchBox) searchBox.classList.remove('has-results');
        this.setSecondaryOptionsVisibility(false);
        this.lastResultView = { kind: 'not_found', serverMessage: data.error || data.message || null };
        this.renderResultErrorView(this.lastResultView);
        window.TransitUtils?.announceStatus?.(
          `${this.t('plan.notFoundTitle')}. ${this.lastResultView.serverMessage || this.t('plan.notFoundFallback')}`,
          'polite'
        );
        resultsContainer.scrollTop = 0;
        if (this.mapController && typeof this.mapController.clearItinerary === 'function') {
          this.mapController.clearItinerary();
        }
        return;
      }

      this.currentItineraries = data.itineraries || [];
      this.journeyControls?.record();
      if (this.currentItineraries.length === 0) {
        this._lastRenderedFingerprint = null;
        const scrollHint = document.getElementById('plan-scroll-hint');
        if (scrollHint) scrollHint.style.display = 'none';
        const searchBox = document.getElementById('plan-search-box');
        if (searchBox) searchBox.classList.remove('has-results');
        this.setSecondaryOptionsVisibility(false);
        this.lastResultView = { kind: 'no_routes', serverMessage: data.message || null };
        this.renderResultErrorView(this.lastResultView);
        window.TransitUtils?.announceStatus?.(
          `${this.t('plan.noRoutesTitle')}. ${this.lastResultView.serverMessage || this.t('plan.noRoutesFallback')}`,
          'polite'
        );
        resultsContainer.scrollTop = 0;
        if (this.mapController && typeof this.mapController.clearItinerary === 'function') {
          this.mapController.clearItinerary();
        }
        return;
      }

      // Hide secondary options (Horari, Paràmetres a peu, Els teus trajectes, Presets) so results take full prominence
      this.clearPickMarkers();
      this.setSecondaryOptionsVisibility(false);
      const searchBox = document.getElementById('plan-search-box');
      if (searchBox) searchBox.classList.add('has-results');

      // Save search state and reset polling backoff / idle timer
      const fetchCompletedAt = Date.now();
      this.lastSearchUrl = url;
      this.lastOriginStop = data.originStop;
      this.lastDestStop = data.destStop;
      this.lastResultView = null;
      this._lastPlanFetchAt = fetchCompletedAt;
      this.resetPollingState(fetchCompletedAt);

      // Update mobile trip summary text
      const sumFrom = document.getElementById('trip-summary-from');
      const sumTo = document.getElementById('trip-summary-to');
      if (sumFrom) sumFrom.textContent = originVal;
      if (sumTo) sumTo.textContent = destVal;

      const routesCountLabel = document.getElementById('label-sheet-routes');
      if (routesCountLabel) {
        routesCountLabel.textContent = this.t('plan.routesCount', { n: this.currentItineraries.length });
      }
      const floatBadge = document.getElementById('floating-routes-badge');
      if (floatBadge) {
        floatBadge.textContent = String(this.currentItineraries.length);
      }

      // Collapse search form on mobile so routes take up the entire sheet
      this.toggleSearchForm(false);

      // On mobile, automatically show the expanded routes view
      if (window.innerWidth <= 768) {
        this.setSheetState('expanded');
      }

      const scrollHint = document.getElementById('plan-scroll-hint');
      if (scrollHint) {
        scrollHint.style.display = this.currentItineraries.length > 1 ? 'flex' : 'none';
        scrollHint.style.opacity = '1';
      }

      // A live response from /api/plan proves connectivity is working; clear any stale offline banner.
      window.ArriboConnectivity?.markOnline?.();

      // Render Itineraries and scroll results to top
      this.renderItineraries(this.currentItineraries, data.originStop, data.destStop);
      window.TransitUtils?.announceStatus?.(
        this.t(this.currentItineraries.length === 1 ? 'plan.announceResultsOne' : 'plan.announceResultsMany', { n: this.currentItineraries.length }),
        'polite'
      );
      resultsContainer.scrollTop = 0;

      // Select target itinerary and paint on map
      const selectIdx = (targetIndex >= 0 && targetIndex < this.currentItineraries.length) ? targetIndex : 0;
      this.selectItinerary(selectIdx);
      this.startPolling();

      // Update URL without reload (uses originVal and destVal)
      const newUrl = `${window.location.pathname}?from=${encodeURIComponent(originVal)}&to=${encodeURIComponent(destVal)}&itin=${selectIdx}`;
      window.history.replaceState({}, '', newUrl);

    } catch (err) {
      if (err.name === 'AbortError' || requestId !== this.searchGeneration) return;
      console.error('Plan search error:', err);
      this.currentItineraries = [];
      this._lastRenderedFingerprint = null;
      const scrollHint = document.getElementById('plan-scroll-hint');
      if (scrollHint) scrollHint.style.display = 'none';
      const searchBox = document.getElementById('plan-search-box');
      if (searchBox) searchBox.classList.remove('has-results');
      this.setSecondaryOptionsVisibility(false);
      if (this.mapController && typeof this.mapController.clearItinerary === 'function') {
        this.mapController.clearItinerary();
      }

      let errKind = 'connect';
      if (!navigator.onLine) {
        errKind = 'offline';
      } else if (err.name === 'TypeError' && String(err.message).toLowerCase().includes('fetch')) {
        errKind = 'unavailable';
      } else if (err._httpStatus) {
        errKind = 'http';
      }
      this.lastResultView = {
        kind: 'network_error',
        errKind,
        httpStatus: err._httpStatus || null,
        serverMessage: errKind === 'connect' && err.message ? err.message : null
      };
      this.renderResultErrorView(this.lastResultView);
      const { title: errTitle, desc: errDesc } = resolveNetworkErrorCopy(this, this.lastResultView);
      window.TransitUtils?.announceStatus?.(`${errTitle}. ${errDesc}`, 'assertive');
    }
  },

  renderResultErrorView(view) {
    const resultsContainer = document.getElementById('page-planner-results');
    if (!resultsContainer || !view) return;

    if (view.kind === 'not_found') {
      const errorReason = view.serverMessage || this.t('plan.notFoundFallback');
      resultsContainer.innerHTML = `
        <div class="planner-state-card">
          <div class="planner-state-badge planner-state-badge--danger">!</div>
          <div class="planner-state-title">${this.esc(this.t('plan.notFoundTitle'))}</div>
          <div class="planner-state-desc">${this.esc(errorReason)}</div>
          <div class="planner-state-hint">${this.esc(this.t('plan.notFoundHint'))}</div>
        </div>
      `;
      return;
    }

    if (view.kind === 'no_routes') {
      resultsContainer.innerHTML = `
        <div class="planner-state-card planner-state-card--muted">
          <div class="planner-state-badge planner-state-badge--muted">?</div>
          <div class="planner-state-title">${this.esc(this.t('plan.noRoutesTitle'))}</div>
          <div class="planner-state-desc--tight">${this.esc(view.serverMessage || this.t('plan.noRoutesFallback'))}</div>
        </div>
      `;
      return;
    }

    const { title: errorTitle, desc: errorDesc } = resolveNetworkErrorCopy(this, view);

    resultsContainer.innerHTML = `
      <div class="planner-error-card">
        <div class="planner-error-icon">!</div>
        <div class="planner-error-title planner-error-title--lg">${this.esc(errorTitle)}</div>
        <div class="planner-error-desc planner-error-desc--spaced">${this.esc(errorDesc)}</div>
        <button type="button" class="btn-primary plan-retry-btn">
          <span>${this.esc(this.t('plan.retryConn'))}</span>
        </button>
      </div>
    `;
  },

  isOffline() {
    if (window.ArriboConnectivity && typeof window.ArriboConnectivity.isOffline === 'function') {
      return window.ArriboConnectivity.isOffline();
    }
    return navigator.onLine === false;
  },

  getResultsStatusLabel(offline = this.isOffline()) {
    if (offline) {
      return this.t('plan.statusOfflineCached');
    }
    return this.timeMode === 'future'
      ? this.t('plan.statusScheduled')
      : this.t('plan.statusUpdating');
  },

  updateConnectivityStatus(offline = this.isOffline()) {
    const labelEl = document.querySelector?.('[data-planner-status-label]');
    if (labelEl) {
      labelEl.textContent = this.getResultsStatusLabel(offline);
    }
    const dotEl = document.querySelector?.('[data-planner-status-dot]');
    if (dotEl) {
      dotEl.classList.toggle('is-offline', Boolean(offline));
    }
  }
  });
})();
