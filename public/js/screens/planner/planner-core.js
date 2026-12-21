/**
 * planner-core.js — PlannerPageApp state, formatting, layout and theme wiring.
 *
 * Classic script: declares the class and exposes it on window so the later
 * planner modules (bindings, form, results, polling, guide) can extend its
 * prototype. Load order matters; see public/plan.html.
 */

class PlannerPageApp {
  static POLL_REALTIME_DELAYS_MS = [30000, 60000, 120000];
  static POLL_TIMETABLE_DELAY_MS = 120000;
  static POLL_IDLE_CAP_MS = 15 * 60 * 1000;
  static POLL_RESUME_COOLDOWN_MS = 30000;

  constructor() {
    window.planApp = this;
    this.mapController = null;
    this.currentItineraries = [];
    this.activeItineraryIndex = 0;
    this.selectedPreference = 'fastest';
    this.timeMode = 'now';
    this.guideSteps = [];
    this.currentGuideStepIdx = 0;
    this._searchReq = null;
    this.pollTimer = null;
    this._pollBackoffStep = 0;
    this._lastPlanFetchAt = null;
    this._lastInteractionAt = null;
    this._lastRenderedFingerprint = null;
    this.lastSearchUrl = null;
    this.lastOriginStop = null;
    this.lastDestStop = null;
    this.lastResultView = null;
    this.currentSheetState = 'split';
    this.mapPickMode = null;
    this.mapPickMarkers = { origin: null, dest: null };
    this._sheetResizeTimer = null;
    this._autocompleteControllers = [];
    this._restoreLocBadgeAfterPick = false;
    this.init();
  }

  t(key, vars) {
    return window.ArriboI18n ? window.ArriboI18n.t(key, vars) : key;
  }

  lang() {
    return (window.ArriboI18n && window.ArriboI18n.lang) || 'ca';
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

  // Indicative ticket price of an itinerary (server `fare`); nothing when unknown.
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
    const secondary = document.getElementById('planner-secondary-options');
    if (secondary) {
      this.setSecondaryOptionsVisibility(!secondary.classList.contains('is-collapsed'));
    }
    this.journeyControls = new window.JourneyControls(this);
    window.TransitPwa?.init();
    document.addEventListener('arribo:lang', () => this.onLangChange());
    this.checkUrlParams();
    this._syncResultsSheetAccessibility(this.currentSheetState);

    // Suspend polling when tab is hidden, resume with cooldown when visible
    document.addEventListener('visibilitychange', () => this.handleVisibilityChange());

    // Handle responsive window resize
    window.addEventListener('resize', () => {
      if (window.innerWidth > 768) {
        const form = document.getElementById('plan-search-form');
        const summary = document.getElementById('plan-trip-summary');
        const focusInSummary = this._containsActiveElement(summary);
        if (form) form.style.display = 'block';
        if (focusInSummary && form) {
          this._focusContainerTarget(form, ['page-planner-origin']);
        }
        if (summary) summary.style.display = 'none';
      }
      this._syncResultsSheetAccessibility(this.currentSheetState);
    });
  }

  onLangChange() {
    const secondary = document.getElementById('planner-secondary-options');
    const isVisible = secondary ? !secondary.classList.contains('is-collapsed') : true;
    const toggleLabel = document.getElementById('label-secondary-toggle');
    if (toggleLabel) {
      toggleLabel.textContent = isVisible ? this.t('plan.lessOptions') : this.t('plan.moreOptions');
    }

    this.journeyControls?.render();

    if (this.mapPickMode) {
      const pickText = document.getElementById('plan-map-pick-text');
      if (pickText) {
        pickText.textContent = this.t(this.mapPickMode === 'dest' ? 'plan.pickDestBanner' : 'plan.pickOriginBanner');
      }
    }

    const routesCountLabel = document.getElementById('label-sheet-routes');
    if (routesCountLabel && this.currentItineraries.length > 0) {
      routesCountLabel.textContent = this.t('plan.routesCount', { n: this.currentItineraries.length });
    }

    const originErr = document.getElementById('page-planner-origin-error');
    if (originErr && !originErr.hidden) {
      originErr.textContent = this.t('plan.originRequired');
    }
    const destErr = document.getElementById('page-planner-dest-error');
    if (destErr && !destErr.hidden) {
      destErr.textContent = this.t('plan.destRequired');
    }

    if (this.currentItineraries.length > 0) {
      this.renderItineraries(this.currentItineraries, this.lastOriginStop, this.lastDestStop);
      this.selectItinerary(this.activeItineraryIndex, false);
      const activeIt = this.currentItineraries[this.activeItineraryIndex];
      if (activeIt && this.mapController && typeof this.mapController.renderItinerary === 'function') {
        this.mapController.renderItinerary(activeIt, { fitBounds: false });
      }
      const guideModal = document.getElementById('nav-guide-modal');
      if (guideModal && guideModal.classList.contains('active') && this.currentGuideItinerary) {
        this.guideSteps = this.buildGuideSteps(this.currentGuideItinerary);
        this.renderCurrentGuideStep(false);
      }
    } else if (this.lastResultView) {
      this.renderResultErrorView(this.lastResultView);
    }
  }

  initTheme() {
    const applyToMap = (theme) => {
      if (this.mapController) this.mapController.setTheme(theme);
    };
    if (window.TransitUtils && typeof window.TransitUtils.initThemeToggle === 'function') {
      window.TransitUtils.initThemeToggle('#btn-page-theme-toggle', applyToMap);
      return;
    }
    // Fallback when the shared theme helpers are not loaded.
    const readStored = () => (typeof window.TransitUtils?.getStoredTheme === 'function'
      ? window.TransitUtils.getStoredTheme()
      : (localStorage.getItem('arribo_theme') || localStorage.getItem('transit-theme') || 'dark'));
    const writeStored = (theme) => {
      if (typeof window.TransitUtils?.setStoredTheme === 'function') {
        window.TransitUtils.setStoredTheme(theme);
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
      this.mapController = new TransitMap('plan-map');
      if (this.mapController && this.mapController.map) {
        if (typeof this.mapController.map.setView === 'function') {
          this.mapController.map.setView([41.72, 1.82], 8);
        }
        this.mapController.map.on('click', (e) => this.handleMapPickClick(e));
      }
    } catch (err) {
      console.error('Error initializing map:', err);
    }
  }

  setSheetState(state) {
    this.currentSheetState = state;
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
      floatBtn.style.display = (state === 'peek' && this.currentItineraries.length > 0) ? 'flex' : 'none';
    }

    this._syncResultsSheetAccessibility(state);

    if (state === 'peek') {
      if (typeof this.closeOpenAutocompletes === 'function') this.closeOpenAutocompletes();
    } else if (typeof this.repositionOpenAutocompletes === 'function') {
      this.repositionOpenAutocompletes();
    }

    if (this._sheetResizeTimer) {
      clearTimeout(this._sheetResizeTimer);
      this._sheetResizeTimer = null;
    }

    this._sheetResizeTimer = setTimeout(() => {
      this._sheetResizeTimer = null;
      if (state !== 'peek' && typeof this.repositionOpenAutocompletes === 'function') {
        this.repositionOpenAutocompletes();
      }
      if (this.mapController && this.mapController.map) {
        try {
          this.mapController.map.invalidateSize({ pan: false });
          if (this.mapController.isItineraryMode) {
            if (typeof this.mapController.fitItineraryBounds === 'function') {
              this.mapController.fitItineraryBounds();
            }
            if (typeof this.mapController.layoutItineraryBadges === 'function') {
              this.mapController.layoutItineraryBadges();
            }
          }
        } catch {}
      }
    }, 320);
  }

  _syncResultsSheetAccessibility(state = this.currentSheetState) {
    const wrapper = document.querySelector('.plan-results-wrapper');
    if (!wrapper) return;

    const sidebar = document.getElementById('plan-sidebar');
    const isMobile = typeof window.innerWidth === 'number' && window.innerWidth <= 768;
    const effectiveState = state || (sidebar?.classList?.contains('sheet-peek') ? 'peek' : 'split');
    const isCollapsed = isMobile && effectiveState === 'peek';

    if (isCollapsed) {
      if (this._containsActiveElement(wrapper)) {
        const rescueRoot = sidebar || document.body;
        const rescued = this._focusContainerTarget(rescueRoot, [
          'btn-sheet-map',
          'btn-sheet-split',
          'btn-sheet-routes',
          'btn-edit-trip',
          'page-planner-origin'
        ]);
        if (!rescued) {
          const floatBtn = document.getElementById('btn-floating-routes');
          if (floatBtn && typeof floatBtn.focus === 'function' && floatBtn.style.display !== 'none') {
            try { floatBtn.focus(); } catch {}
          }
        }
      }
      wrapper.hidden = true;
      wrapper.inert = true;
      if (typeof wrapper.setAttribute === 'function') {
        wrapper.setAttribute('aria-hidden', 'true');
      }
    } else {
      wrapper.hidden = false;
      wrapper.inert = false;
      if (typeof wrapper.removeAttribute === 'function') {
        wrapper.removeAttribute('aria-hidden');
      }
    }
  }

  _containsActiveElement(container) {
    const active = document.activeElement;
    return Boolean(active && container && typeof container.contains === 'function' && container.contains(active));
  }

  _focusContainerTarget(container, preferredIds = []) {
    if (!container) return null;

    const isEligible = (el) => {
      if (!el || typeof el.focus !== 'function' || el.disabled || el.hidden || el.isConnected === false) return false;
      if (typeof container.contains === 'function' && !container.contains(el)) return false;
      if (typeof el.getAttribute === 'function') {
        if (el.getAttribute('aria-hidden') === 'true' || el.getAttribute('tabindex') === '-1') return false;
      }
      if (typeof el.closest === 'function') {
        const hiddenAncestor = el.closest('[hidden], [inert]');
        if (hiddenAncestor && (!container.contains || container.contains(hiddenAncestor))) return false;
      }
      if (typeof window.getComputedStyle === 'function') {
        try {
          const cs = window.getComputedStyle(el);
          if (cs && (cs.display === 'none' || cs.visibility === 'hidden')) return false;
        } catch {}
      }
      return true;
    };

    for (const id of preferredIds) {
      const candidate = document.getElementById(id);
      if (isEligible(candidate)) {
        try { candidate.focus(); } catch {}
        return candidate;
      }
    }

    const focusManager = window.TransitUtils?.ModalFocusManager || window.__ArriboShared?.ModalFocusManager;
    if (focusManager && typeof focusManager.getFocusable === 'function') {
      const focusables = focusManager.getFocusable(container);
      if (focusables.length > 0 && typeof focusables[0].focus === 'function') {
        try { focusables[0].focus(); } catch {}
        return focusables[0];
      }
    }
    return null;
  }

  toggleSearchForm(expand) {
    const summary = document.getElementById('plan-trip-summary');
    const form = document.getElementById('plan-search-form');
    if (!summary || !form) return;

    if (expand) {
      const focusInSummary = this._containsActiveElement(summary);
      form.style.display = 'block';
      if (focusInSummary) {
        this._focusContainerTarget(form, ['page-planner-origin']);
      }
      summary.style.display = 'none';
      if (window.innerWidth <= 768) {
        this.setSheetState('expanded');
      }
    } else {
      if (this.currentItineraries.length > 0 && window.innerWidth <= 768) {
        const focusInForm = this._containsActiveElement(form);
        summary.style.display = 'flex';
        if (focusInForm) {
          this._focusContainerTarget(summary, ['btn-trip-edit', 'btn-expand-search']);
        }
        form.style.display = 'none';
      } else {
        const focusInSummary = this._containsActiveElement(summary);
        form.style.display = 'block';
        if (focusInSummary) {
          this._focusContainerTarget(form, ['page-planner-origin']);
        }
        summary.style.display = 'none';
      }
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
    const fromPair = window.TransitUtils?.parseCoordPair?.(params.get('fromLat'), params.get('fromLon'));
    const toPair = window.TransitUtils?.parseCoordPair?.(params.get('toLat'), params.get('toLon'));
    const pref = params.get('preference');
    const depTime = params.get('departureTime');
    const depDate = params.get('departureDate');
    const itin = params.get('itin');
    const itinIdx = itin !== null && !isNaN(parseInt(itin, 10)) ? parseInt(itin, 10) : 0;
    const applyEp = (id, val, stopId, pair) => {
      const el = document.getElementById(id);
      if (!el) return;
      if (val) el.value = val;
      if (stopId) el.dataset.stopId = stopId;
      if (pair && !(pair.lat === 0 && pair.lon === 0)) { el.dataset.lat = String(pair.lat); el.dataset.lon = String(pair.lon); }
    };
    applyEp('page-planner-origin', from, params.get('fromId'), fromPair);
    applyEp('page-planner-dest', to, params.get('toId'), toPair);
    if (pref && ['fastest', 'least_walking', 'direct_only'].includes(pref)) {
      this.selectedPreference = pref;
      document.querySelectorAll?.('.plan-pref-pill')?.forEach(p => {
        const active = p.dataset?.pref === pref;
        p.classList?.toggle?.('active', active);
        p.setAttribute?.('aria-pressed', active ? 'true' : 'false');
      });
    }
    if (depTime || depDate) {
      this.timeMode = 'future';
      const tEl = document.getElementById('plan-time-val'), dEl = document.getElementById('plan-date-val'), box = document.getElementById('planner-time-inputs');
      if (depTime && tEl) tEl.value = depTime;
      if (depDate && dEl) dEl.value = depDate;
      if (box) { box.classList?.remove?.('u-hidden'); box.style.display = 'block'; }
      document.querySelectorAll?.('.plan-time-tab')?.forEach(t => t.classList?.toggle?.('active', t.dataset?.timeMode === 'future'));
    }
    if (from && to) this.runSearch(itinIdx);
  }

  esc(str) {
    return window.TransitUtils.esc(str);
  }

  // Same rule as TransitApp.safeUrl: only http(s) or a same-site path, so a
  // notice link from upstream can never be a javascript: URL.
  safeUrl(value) {
    const str = String(value || '').trim();
    if (/^https?:\/\//i.test(str)) return this.esc(str);
    if (/^\//.test(str) && !str.startsWith('//')) return this.esc(str);
    return '#';
  }
}

if (typeof window !== 'undefined') window.PlannerPageApp = PlannerPageApp;
