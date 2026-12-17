/**
 * planner-core.js — PlannerPageApp ES module orchestrator.
 *
 * Wires PlannerStore with cohesive feature controllers (bindings, form,
 * results, polling, guided navigation) without prototype patching.
 */
import { ArriboI18n } from '../../i18n/i18n.js';
import { TransitUtils } from '../../shared/utils.js';
import { TransitPwa, registerPlannerApp } from '../../shared/pwa.js';
import { ensureScreenStore } from '../../shared/screenStore.js';
import { JourneyControls } from '../../features/journeys/journeyControls.js';
import { TransitMap } from '../../features/map/map-core.js';
import {
  createPlannerStore,
  PLANNER_STATE_KEYS,
  POLL_REALTIME_DELAYS_MS,
  POLL_TIMETABLE_DELAY_MS,
  POLL_IDLE_CAP_MS,
  POLL_RESUME_COOLDOWN_MS
} from './planner-store.js';
import { PlannerBindingsController } from './planner-bindings.js';
import { PlannerFormController } from './planner-form.js';
import { PlannerResultsController } from './planner-results.js';
import { PlannerPollingController } from './planner-polling.js';
import { PlannerGuideController } from './planner-guide.js';

export class PlannerPageApp {
  static POLL_REALTIME_DELAYS_MS = POLL_REALTIME_DELAYS_MS;
  static POLL_TIMETABLE_DELAY_MS = POLL_TIMETABLE_DELAY_MS;
  static POLL_IDLE_CAP_MS = POLL_IDLE_CAP_MS;
  static POLL_RESUME_COOLDOWN_MS = POLL_RESUME_COOLDOWN_MS;

  constructor() {
    this._ensureStore();
    registerPlannerApp(this);
    this.init();
  }

  _ensureStore() {
    return ensureScreenStore(this, createPlannerStore, PLANNER_STATE_KEYS);
  }

  get store() {
    return this._ensureStore();
  }

  get bindingsCtrl() {
    return (this._bindingsCtrl ??= new PlannerBindingsController({ app: this, store: this.store }));
  }

  get formCtrl() {
    return (this._formCtrl ??= new PlannerFormController({ app: this, store: this.store }));
  }

  get resultsCtrl() {
    return (this._resultsCtrl ??= new PlannerResultsController({ app: this, store: this.store }));
  }

  get pollingCtrl() {
    return (this._pollingCtrl ??= new PlannerPollingController({ app: this, store: this.store }));
  }

  get guideCtrl() {
    return (this._guideCtrl ??= new PlannerGuideController({ app: this, store: this.store }));
  }

  t(key, vars) {
    return ArriboI18n ? ArriboI18n.t(key, vars) : key;
  }

  lang() {
    return (ArriboI18n && ArriboI18n.lang) || 'ca';
  }

  fmtMeters(meters) {
    const n = Math.round(Number(meters) || 0);
    try {
      return `${new Intl.NumberFormat(this.lang()).format(n)} m`;
    } catch {
      return `${n} m`;
    }
  }

  fmtEuro(val) {
    return new Intl.NumberFormat(this.lang(), { style: 'currency', currency: 'EUR' }).format(Number(val));
  }

  fareHtml(it) {
    const f = it && it.fare;
    if (!f || !f.cheapestSingle) return '';
    const parts = [this.t('plan.fareSingle', { price: this.fmtEuro(f.cheapestSingle.price) })];
    if (f.perTripWithTen) parts.push(this.t('plan.farePerTrip', { price: this.fmtEuro(f.perTripWithTen.price) }));
    const zones = f.zones && f.zones.count ? this.t('plan.fareZones', { n: f.zones.count }) : '';
    const date = String(f.validFrom || '').split('-').reverse().join('/');
    const reval = f.needsRevalidation ? ` ${this.esc(this.t('plan.fareRevalidate'))}` : '';
    return `<div class="planner-fare">
              <strong>${this.esc(parts.join(' · '))}</strong>${zones ? ` <span>${this.esc(zones)}</span>` : ''}
              <span class="planner-fare-note">${this.esc(this.t('plan.fareNote', { date }))}${reval}</span>
            </div>`;
  }

  fmtKm(val) {
    const num = Number(val);
    if (!Number.isFinite(num)) return String(val || '3.5');
    try {
      return new Intl.NumberFormat(this.lang(), { maximumFractionDigits: 1 }).format(num);
    } catch {
      return String(num);
    }
  }

  fmtClock(isoOrMs) {
    if (!isoOrMs) return '--:--';
    try {
      return new Date(isoOrMs).toLocaleTimeString(this.lang(), { timeZone: 'Europe/Madrid', hour: '2-digit', minute: '2-digit', hour12: false });
    } catch {
      return '--:--';
    }
  }

  fmtCo2(it) {
    const g = Number(it?.co2SavedGrams);
    if (Number.isFinite(g) && g > 0) {
      try {
        const nf = new Intl.NumberFormat(this.lang(), { maximumFractionDigits: 1 });
        return g >= 1000 ? `~${nf.format(g / 1000)} kg` : `~${nf.format(Math.round(g))} g`;
      } catch {
        return g >= 1000 ? `~${(g / 1000).toFixed(1)} kg` : `~${Math.round(g)} g`;
      }
    }
    return it?.co2Formatted || '~350 g';
  }

  fmtDepartureTime(dep) {
    if (!dep || dep === 'En breu') return this.t('plan.guideSoon');
    return dep;
  }

  async init() {
    this.initTheme();
    this.initMap();
    this.bindEvents();
    this.store.set('journeyControls', new JourneyControls(this));
    TransitPwa?.init();
    document.addEventListener('arribo:lang', () => this.onLangChange());
    this.checkUrlParams();

    document.addEventListener('visibilitychange', () => this.handleVisibilityChange());

    window.addEventListener('resize', () => {
      if (window.innerWidth > 768) {
        const form = document.getElementById('plan-search-form');
        const summary = document.getElementById('plan-trip-summary');
        if (form) form.style.display = 'block';
        if (summary) summary.style.display = 'none';
      }
    });
  }

  onLangChange() {
    const secondary = document.getElementById('planner-secondary-options');
    const isVisible = secondary ? !secondary.classList.contains('is-collapsed') : true;
    const toggleLabel = document.getElementById('label-secondary-toggle');
    if (toggleLabel) {
      toggleLabel.textContent = isVisible ? this.t('plan.lessOptions') : this.t('plan.moreOptions');
    }

    this.store.get('journeyControls')?.render();

    const mapPickMode = this.store.get('mapPickMode');
    if (mapPickMode) {
      const pickText = document.getElementById('plan-map-pick-text');
      if (pickText) {
        pickText.textContent = this.t(mapPickMode === 'dest' ? 'plan.pickDestBanner' : 'plan.pickOriginBanner');
      }
    }

    const itineraries = this.store.get('currentItineraries');
    const routesCountLabel = document.getElementById('label-sheet-routes');
    if (routesCountLabel && itineraries.length > 0) {
      routesCountLabel.textContent = this.t('plan.routesCount', { n: itineraries.length });
    }

    const originErr = document.getElementById('page-planner-origin-error');
    if (originErr && !originErr.hidden) {
      originErr.textContent = this.t('plan.originRequired');
    }
    const destErr = document.getElementById('page-planner-dest-error');
    if (destErr && !destErr.hidden) {
      destErr.textContent = this.t('plan.destRequired');
    }

    if (itineraries.length > 0) {
      this.renderItineraries(itineraries, this.store.get('lastOriginStop'), this.store.get('lastDestStop'));
      const activeIdx = this.store.get('activeItineraryIndex');
      this.selectItinerary(activeIdx, false);
      const activeIt = itineraries[activeIdx];
      const mapController = this.store.get('mapController');
      if (activeIt && mapController && typeof mapController.renderItinerary === 'function') {
        mapController.renderItinerary(activeIt, { fitBounds: false });
      }
      const guideModal = document.getElementById('nav-guide-modal');
      const guideItin = this.store.get('currentGuideItinerary');
      if (guideModal && guideModal.classList.contains('active') && guideItin) {
        this.store.set('guideSteps', this.buildGuideSteps(guideItin));
        this.renderCurrentGuideStep(false);
      }
    } else if (this.store.get('lastResultView')) {
      this.renderResultErrorView(this.store.get('lastResultView'));
    }
  }

  initTheme() {
    const applyToMap = (theme) => {
      const mapController = this.store.get('mapController');
      if (mapController) mapController.setTheme(theme);
    };
    if (TransitUtils && typeof TransitUtils.initThemeToggle === 'function') {
      TransitUtils.initThemeToggle('#btn-page-theme-toggle', applyToMap);
      return;
    }
    const readStored = () => (typeof TransitUtils?.getStoredTheme === 'function'
      ? TransitUtils.getStoredTheme()
      : (localStorage.getItem('arribo_theme') || localStorage.getItem('transit-theme') || 'dark'));
    const writeStored = (theme) => {
      if (typeof TransitUtils?.setStoredTheme === 'function') {
        TransitUtils.setStoredTheme(theme);
      } else {
        document.documentElement.setAttribute('data-theme', theme);
        localStorage.setItem('arribo_theme', theme);
        localStorage.setItem('transit-theme', theme);
      }
    };
    writeStored(readStored());
    const btnTheme = document.getElementById('btn-page-theme-toggle');
    if (btnTheme) {
      btnTheme.addEventListener('click', () => {
        const cur = document.documentElement.getAttribute('data-theme') || 'dark';
        const next = cur === 'dark' ? 'light' : 'dark';
        writeStored(next);
        applyToMap(next);
      });
    }
  }

  initMap() {
    try {
      const mapController = new TransitMap('plan-map');
      this.store.set('mapController', mapController);
      if (mapController && mapController.map) {
        mapController.map.on('click', (e) => this.handleMapPickClick(e));
      }
    } catch (err) {
      console.error('Error initializing map:', err);
    }
  }

  setSheetState(state) {
    this.store.set('currentSheetState', state);
    const sidebar = document.getElementById('plan-sidebar');
    const btnMap = document.getElementById('btn-sheet-map');
    const btnSplit = document.getElementById('btn-sheet-split');
    const btnRoutes = document.getElementById('btn-sheet-routes');
    const floatBtn = document.getElementById('btn-floating-routes');

    if (sidebar) {
      sidebar.classList.remove('sheet-peek', 'sheet-split', 'sheet-expanded');
      sidebar.classList.add(`sheet-${state}`);
    }

    if (btnMap) btnMap.classList.toggle('active', state === 'peek');
    if (btnSplit) btnSplit.classList.toggle('active', state === 'split');
    if (btnRoutes) btnRoutes.classList.toggle('active', state === 'expanded');

    if (floatBtn) {
      floatBtn.style.display = (state === 'peek' && this.store.get('currentItineraries').length > 0) ? 'flex' : 'none';
    }

    const mapController = this.store.get('mapController');
    if (mapController && mapController.map) {
      setTimeout(() => {
        try {
          mapController.map.invalidateSize();
        } catch {}
      }, 320);
    }
  }

  toggleSearchForm(expand) {
    const summary = document.getElementById('plan-trip-summary');
    const form = document.getElementById('plan-search-form');
    if (!summary || !form) return;

    if (expand) {
      summary.style.display = 'none';
      form.style.display = 'block';
      if (window.innerWidth <= 768) {
        this.setSheetState('expanded');
      }
    } else if (this.store.get('currentItineraries').length > 0 && window.innerWidth <= 768) {
      summary.style.display = 'flex';
      form.style.display = 'none';
    } else {
      summary.style.display = 'none';
      form.style.display = 'block';
    }
  }

  setSecondaryOptionsVisibility(visible) {
    const secondaryOptions = document.getElementById('planner-secondary-options');
    const toggleBtn = document.getElementById('btn-toggle-secondary-options');
    const toggleLabel = document.getElementById('label-secondary-toggle');
    if (!secondaryOptions) return;

    if (visible) {
      secondaryOptions.classList.remove('is-collapsed');
      if (toggleBtn) {
        toggleBtn.classList.add('is-open');
        toggleBtn.setAttribute('aria-expanded', 'true');
      }
      if (toggleLabel) {
        toggleLabel.textContent = this.t('plan.lessOptions');
      }
    } else {
      secondaryOptions.classList.add('is-collapsed');
      if (toggleBtn) {
        toggleBtn.classList.remove('is-open');
        toggleBtn.setAttribute('aria-expanded', 'false');
      }
      if (toggleLabel) {
        toggleLabel.textContent = this.t('plan.moreOptions');
      }
    }
  }

  checkUrlParams() {
    const params = new URLSearchParams(window.location.search);
    const from = params.get('from') || params.get('origin');
    const to = params.get('to') || params.get('dest') || params.get('destination');
    const itin = params.get('itin');
    const itinIdx = itin !== null && !isNaN(parseInt(itin, 10)) ? parseInt(itin, 10) : 0;

    const originInput = document.getElementById('page-planner-origin');
    const destInput = document.getElementById('page-planner-dest');

    if (from && originInput) originInput.value = from;
    if (to && destInput) destInput.value = to;

    if (from && to) {
      this.runSearch(itinIdx);
    }
  }

  esc(str) {
    return TransitUtils.esc(str);
  }

  safeUrl(value) {
    const str = String(value || '').trim();
    if (/^https?:\/\//i.test(str)) return this.esc(str);
    if (/^\//.test(str) && !str.startsWith('//')) return this.esc(str);
    return '#';
  }

  // Controller delegation methods
  bindEvents() { return this.bindingsCtrl.bindEvents(); }
  setupAutocomplete(inputElem, dropdownElem) { return this.formCtrl.setupAutocomplete(inputElem, dropdownElem); }
  setMapPickMode(target) { return this.formCtrl.setMapPickMode(target); }
  placePickMarker(target, lat, lon) { return this.formCtrl.placePickMarker(target, lat, lon); }
  handleMapPickClick(e) { return this.formCtrl.handleMapPickClick(e); }
  clearPickMarkers() { return this.formCtrl.clearPickMarkers(); }
  showGeoFieldError(message) { return this.formCtrl.showGeoFieldError(message); }
  handleGpsLocation() { return this.formCtrl.handleGpsLocation(); }
  setFieldError(inputId, errorId, message) { return this.formCtrl.setFieldError(inputId, errorId, message); }
  clearFieldError(inputId, errorId) { return this.formCtrl.clearFieldError(inputId, errorId); }
  validateEndpoints() { return this.formCtrl.validateEndpoints(); }

  runSearch(targetIndex = 0) { return this.resultsCtrl.runSearch(targetIndex); }
  renderResultErrorView(view) { return this.resultsCtrl.renderResultErrorView(view); }
  isOffline() { return this.resultsCtrl.isOffline(); }
  getResultsStatusLabel(offline) { return this.resultsCtrl.getResultsStatusLabel(offline); }
  updateConnectivityStatus(offline) { return this.resultsCtrl.updateConnectivityStatus(offline); }
  renderItineraries(itineraries, originStop, destStop) { return this.resultsCtrl.renderItineraries(itineraries, originStop, destStop); }
  selectItinerary(index, repaintMap = true) { return this.resultsCtrl.selectItinerary(index, repaintMap); }

  hasRealTimeItineraries(itineraries) { return this.pollingCtrl.hasRealTimeItineraries(itineraries); }
  computeItinerariesFingerprint(itineraries) { return this.pollingCtrl.computeItinerariesFingerprint(itineraries); }
  resetPollingState(now) { return this.pollingCtrl.resetPollingState(now); }
  getPollDelayMs() { return this.pollingCtrl.getPollDelayMs(); }
  handleVisibilityChange() { return this.pollingCtrl.handleVisibilityChange(); }
  startPolling(overrideDelayMs = null) { return this.pollingCtrl.startPolling(overrideDelayMs); }
  stopPolling() { return this.pollingCtrl.stopPolling(); }
  refreshLiveDepartures() { return this.pollingCtrl.refreshLiveDepartures(); }

  buildGuideSteps(itin) { return this.guideCtrl.buildGuideSteps(itin); }
  startGuidedNavigation(index) { return this.guideCtrl.startGuidedNavigation(index); }
  renderCurrentGuideStep(shouldPan = true) { return this.guideCtrl.renderCurrentGuideStep(shouldPan); }
  nextGuideStep() { return this.guideCtrl.nextGuideStep(); }
  prevGuideStep() { return this.guideCtrl.prevGuideStep(); }
  closeGuidedNavigation() { return this.guideCtrl.closeGuidedNavigation(); }
}

export default PlannerPageApp;
