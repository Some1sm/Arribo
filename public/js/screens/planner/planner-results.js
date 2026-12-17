/**
 * planner-results.js — journey search, result cards and map selection controller.
 */
import { TransitUtils } from '../../shared/utils.js';
import { ArriboConnectivity } from '../../shared/pwa.js';
import { buildResultErrorHtml, buildItinerariesHtml } from './planner-itinerary-render.js';

export class PlannerResultsController {
  constructor({ app, store }) {
    this.app = app;
    this.store = store;
  }

  async runSearch(targetIndex = 0) {
    const app = this.app;
    const store = this.store;
    app.stopPolling();
    store.get('searchAbortController')?.abort();
    const abortCtrl = new AbortController();
    const requestId = (store.get('searchGeneration') || 0) + 1;
    store.patch({ searchAbortController: abortCtrl, searchGeneration: requestId });

    const originEl = document.getElementById('page-planner-origin');
    const destEl = document.getElementById('page-planner-dest');
    const originVal = originEl?.value.trim();
    const destVal = destEl?.value.trim();
    const resultsContainer = document.getElementById('page-planner-results');
    if (!resultsContainer) return;

    if (!app.validateEndpoints()) {
      return;
    }

    store.set('lastResultView', null);
    const mapController = store.get('mapController');
    if (mapController && typeof mapController.clearItinerary === 'function') {
      mapController.clearItinerary();
    }
    app.setSecondaryOptionsVisibility(false);
    const calculatingMsg = app.t('plan.calculating');
    resultsContainer.innerHTML = `
      <div style="text-align:center; padding:3rem 1rem;">
        <div style="width:28px; height:28px; border:2px solid var(--border-subtle); border-top-color:var(--brand-primary); border-radius:50%; animation:spin 0.8s linear infinite; margin:0 auto;"></div>
        <div style="margin-top:0.75rem; font-weight:600; color:var(--text-primary); font-size:0.9rem;">${app.esc(calculatingMsg)}</div>
      </div>
    `;
    TransitUtils?.announceStatus?.(calculatingMsg, 'polite');

    try {
      const fromQuery = originEl?.dataset?.stopId || originVal.replace(/\s*\([^)]*\)$/, '').trim();
      const toQuery = destEl?.dataset?.stopId || destVal.replace(/\s*\([^)]*\)$/, '').trim();
      let url = `/api/mataro/plan?from=${encodeURIComponent(fromQuery)}&to=${encodeURIComponent(toQuery)}&fromName=${encodeURIComponent(originVal)}&toName=${encodeURIComponent(destVal)}&preference=${encodeURIComponent(store.get('selectedPreference') || 'fastest')}`;
      if (store.get('timeMode') === 'future') {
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
      const res = await fetch(url, { signal: abortCtrl.signal });
      if (!res.ok) {
        let serverErrorMsg = null;
        try {
          const errJson = await res.json();
          if (errJson.error) serverErrorMsg = errJson.error;
        } catch {}
        const httpErr = new Error(serverErrorMsg || app.t('plan.httpError', { status: res.status }));
        httpErr._httpStatus = serverErrorMsg ? null : res.status;
        throw httpErr;
      }

      const data = await res.json();
      if (requestId !== store.get('searchGeneration')) return;

      if (!data.success) {
        this._clearResultsUi(resultsContainer, { kind: 'not_found', serverMessage: data.error || data.message || null });
        TransitUtils?.announceStatus?.(
          `${app.t('plan.notFoundTitle')}. ${store.get('lastResultView').serverMessage || app.t('plan.notFoundFallback')}`,
          'polite'
        );
        return;
      }

      const itineraries = data.itineraries || [];
      store.set('currentItineraries', itineraries);
      store.get('journeyControls')?.record();
      if (itineraries.length === 0) {
        this._clearResultsUi(resultsContainer, { kind: 'no_routes', serverMessage: data.message || null });
        TransitUtils?.announceStatus?.(
          `${app.t('plan.noRoutesTitle')}. ${store.get('lastResultView').serverMessage || app.t('plan.noRoutesFallback')}`,
          'polite'
        );
        return;
      }

      app.clearPickMarkers();
      app.setSecondaryOptionsVisibility(false);
      const searchBox = document.getElementById('plan-search-box');
      if (searchBox) searchBox.classList.add('has-results');

      const fetchCompletedAt = Date.now();
      store.patch({
        lastSearchUrl: url,
        lastOriginStop: data.originStop,
        lastDestStop: data.destStop,
        lastResultView: null,
        _lastPlanFetchAt: fetchCompletedAt
      });
      app.resetPollingState(fetchCompletedAt);

      const sumFrom = document.getElementById('trip-summary-from');
      const sumTo = document.getElementById('trip-summary-to');
      if (sumFrom) sumFrom.textContent = originVal;
      if (sumTo) sumTo.textContent = destVal;

      const routesCountLabel = document.getElementById('label-sheet-routes');
      if (routesCountLabel) {
        routesCountLabel.textContent = app.t('plan.routesCount', { n: itineraries.length });
      }
      const floatBadge = document.getElementById('floating-routes-badge');
      if (floatBadge) {
        floatBadge.textContent = String(itineraries.length);
      }

      app.toggleSearchForm(false);
      if (window.innerWidth <= 768) {
        app.setSheetState('expanded');
      }

      const scrollHint = document.getElementById('plan-scroll-hint');
      if (scrollHint) {
        scrollHint.style.display = itineraries.length > 1 ? 'flex' : 'none';
        scrollHint.style.opacity = '1';
      }

      ArriboConnectivity?.markOnline?.();

      this.renderItineraries(itineraries, data.originStop, data.destStop);
      TransitUtils?.announceStatus?.(
        app.t(itineraries.length === 1 ? 'plan.announceResultsOne' : 'plan.announceResultsMany', { n: itineraries.length }),
        'polite'
      );
      resultsContainer.scrollTop = 0;

      const selectIdx = (targetIndex >= 0 && targetIndex < itineraries.length) ? targetIndex : 0;
      this.selectItinerary(selectIdx);
      app.startPolling();

      const newUrl = `${window.location.pathname}?from=${encodeURIComponent(originVal)}&to=${encodeURIComponent(destVal)}&itin=${selectIdx}`;
      window.history.replaceState({}, '', newUrl);
    } catch (err) {
      if (err.name === 'AbortError' || requestId !== store.get('searchGeneration')) return;
      console.error('Plan search error:', err);
      let errKind = 'connect';
      if (!navigator.onLine) {
        errKind = 'offline';
      } else if (err.name === 'TypeError' && String(err.message).toLowerCase().includes('fetch')) {
        errKind = 'unavailable';
      } else if (err._httpStatus) {
        errKind = 'http';
      }
      const errView = {
        kind: 'network_error',
        errKind,
        httpStatus: err._httpStatus || null,
        serverMessage: errKind === 'connect' && err.message ? err.message : null
      };
      this._clearResultsUi(resultsContainer, errView, false);
      let errTitle = app.t('plan.connectErrTitle');
      let errDesc = app.t('plan.connectErrDesc');
      if (errKind === 'offline') {
        errTitle = app.t('plan.offlineErrTitle');
        errDesc = app.t('plan.offlineErrDesc');
      } else if (errKind === 'unavailable') {
        errTitle = app.t('plan.serverUnavailableTitle');
        errDesc = app.t('plan.serverUnavailableDesc');
      } else if (errKind === 'http' && err._httpStatus) {
        errDesc = app.t('plan.httpError', { status: err._httpStatus });
      } else if (errView.serverMessage) {
        errDesc = errView.serverMessage;
      }
      TransitUtils?.announceStatus?.(`${errTitle}. ${errDesc}`, 'assertive');
    }
  }

  _clearResultsUi(resultsContainer, view, resetScroll = true) {
    this.store.patch({
      currentItineraries: [],
      _lastRenderedFingerprint: null,
      lastResultView: view
    });
    const scrollHint = document.getElementById('plan-scroll-hint');
    if (scrollHint) scrollHint.style.display = 'none';
    const searchBox = document.getElementById('plan-search-box');
    if (searchBox) searchBox.classList.remove('has-results');
    this.app.setSecondaryOptionsVisibility(false);
    this.renderResultErrorView(view);
    if (resetScroll) resultsContainer.scrollTop = 0;
    const mapController = this.store.get('mapController');
    if (mapController && typeof mapController.clearItinerary === 'function') {
      mapController.clearItinerary();
    }
  }

  renderResultErrorView(view) {
    const resultsContainer = document.getElementById('page-planner-results');
    if (!resultsContainer || !view) return;
    resultsContainer.innerHTML = buildResultErrorHtml(this.app, view);
  }

  isOffline() {
    if (ArriboConnectivity && typeof ArriboConnectivity.isOffline === 'function') {
      return ArriboConnectivity.isOffline();
    }
    return navigator.onLine === false;
  }

  getResultsStatusLabel(offline = this.isOffline()) {
    if (offline) {
      return this.app.t('plan.statusOfflineCached');
    }
    return this.store.get('timeMode') === 'future'
      ? this.app.t('plan.statusScheduled')
      : this.app.t('plan.statusUpdating');
  }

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

  renderItineraries(itineraries, originStop, destStop) {
    const originVal = originStop?.name || document.getElementById('page-planner-origin')?.value || '';
    const destVal = destStop?.name || document.getElementById('page-planner-dest')?.value || '';
    const container = document.getElementById('page-planner-results');
    if (!container) return;
    this.store.set('_lastRenderedFingerprint', this.app.computeItinerariesFingerprint(itineraries));

    const offline = this.isOffline();
    const statusLabel = this.getResultsStatusLabel(offline);
    container.innerHTML = buildItinerariesHtml(this.app, {
      itineraries,
      originVal,
      destVal,
      activeIndex: this.store.get('activeItineraryIndex'),
      offline,
      statusLabel
    });
  }

  selectItinerary(index, repaintMap = true) {
    const itineraries = this.store.get('currentItineraries');
    if (!itineraries[index]) return;
    this.store.set('activeItineraryIndex', index);

    document.querySelectorAll('.planner-itinerary-card').forEach((c, idx) => {
      const isSelected = idx === index;
      c.classList.toggle('plan-itinerary-active', isSelected);
      const selectBtn = c.querySelector('.planner-itinerary-select-btn');
      if (selectBtn) {
        selectBtn.setAttribute('aria-pressed', isSelected ? 'true' : 'false');
      }
      const statusHint = c.querySelector('.planner-itinerary-status-hint');
      if (statusHint) {
        statusHint.textContent = isSelected ? this.app.t('plan.showingOnMap') : this.app.t('plan.clickToView');
      }
    });

    if (repaintMap) {
      const it = itineraries[index];
      const mapController = this.store.get('mapController');
      if (mapController && typeof mapController.renderItinerary === 'function') {
        mapController.renderItinerary(it);
      }
      if (window.innerWidth <= 768 && this.store.get('currentSheetState') === 'expanded') {
        this.app.setSheetState('split');
      }
      this.app.resetPollingState();
      if (this.store.get('lastSearchUrl') && itineraries.length > 0 && !this.store.get('_pollInFlight') && !document.hidden && this.store.get('timeMode') !== 'future' && !this.isOffline()) {
        this.app.startPolling();
      }
    }
  }
}
