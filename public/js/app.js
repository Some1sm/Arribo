// Arribo! - Plataforma de Telemetria i Seguiment d'Autobusos en Temps Real
// Suport universal per a totes les línies d'autobús urbà i interurbà de Catalunya

// Read cross-file by public/js/stopFeatures.js via the shared classic-script
// global scope, so ESLint cannot see the reference from here.
// eslint-disable-next-line no-unused-vars
const MATARO_ZONES = [
  { id: 'tereses', name: 'Pl. de les Tereses / Centre', icon: '🏛️', desc: 'Línies L1, L2, L3, L4, L5, L7, L8', lat: 41.5392, lon: 2.4445 },
  { id: 'rodalies', name: 'Estació Rodalies Renfe', icon: '🚆', desc: 'Línies L1, L2, L3, L4, L5, L8', lat: 41.5327, lon: 2.4440 },
  { id: 'hospital', name: 'Hospital de Mataró', icon: '🏥', desc: 'Línies L1, L2, L3, L4, L5, L6, L7, L8', lat: 41.5562, lon: 2.4355 },
  { id: 'parc_central', name: 'Parc Central / Geganta', icon: '🌳', desc: 'Línies L1, L2, L3, L5, L6, L7', lat: 41.5430, lon: 2.4390 },
  { id: 'boet', name: "Pla d'en Boet / Camí del Mig", icon: '🏭', desc: 'Línies L1, L2, L6, L8', lat: 41.5320, lon: 2.4300 },
  { id: 'cerdanyola', name: 'Cerdanyola / Puig i Cadafalch', icon: '🏢', desc: 'Línies L2, L5, L6, L7', lat: 41.5390, lon: 2.4280 },
  { id: 'rocafonda', name: 'Rocafonda / El Palau', icon: '🏘️', desc: 'Línies L1, L3, L4, L6', lat: 41.5470, lon: 2.4530 },
  { id: 'molins', name: 'Els Molins / Torner', icon: '🏞️', desc: 'Línies L1, L2, L3, L4, L7', lat: 41.5510, lon: 2.4430 },
  { id: 'llantia', name: 'La Llàntia / Via Europa', icon: '🏫', desc: 'Línies L1, L2, L5, L8', lat: 41.5480, lon: 2.4320 }
];

const CANONICAL_BUS_ICON_SVG = '<svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" style="vertical-align:-1.5px; margin-right:3px; display:inline-block;"><path d="M4.7 17.5H3.4A1.4 1.4 0 0 1 2 16.1V6.4A1.4 1.4 0 0 1 3.4 5H17.5A4.5 4.5 0 0 1 22 9.5v6.6a1.4 1.4 0 0 1-1.4 1.4h-1.3"/><path d="M9.3 17.5h5.4"/><path d="M2 11.6h20"/><path d="M7.5 5v6.6M12.5 5v6.6M17.6 5.2v6.4"/><circle cx="7" cy="17.5" r="2.3"/><circle cx="17" cy="17.5" r="2.3"/></svg>';
const NETWORK_MAP_FILTER_COLLATOR = typeof Intl !== 'undefined' && typeof Intl.Collator === 'function'
  ? new Intl.Collator(undefined, { numeric: true })
  : null;
const NETWORK_MAP_FILTER_SEARCH_DEBOUNCE_MS = 120;

class TransitApp {
  constructor() {
    this.activeLineId = null;
    this.activeDirection = '1';

    this.availableLines = [];
    this.activeLineData = null;
    
    try { this.targetStopsByLine = JSON.parse(localStorage.getItem('bad_amb_target_stops') || '{}') || {}; } catch { this.targetStopsByLine = {}; }
    this.favoriteStops = this.loadFavoriteStops();
    this.favoriteLines = this.loadFavoriteLines();
    this.currentNearbyStops = [];
    this.activeNearbyZone = null;

    this.lineCache = new Map(); // LRU bounded to max 8 active routes
    this.stopDeparturesCache = new Map(); // Client-side SWR stop departures cache
    this.targetEtaCache = new Map(); // Client-side SWR target stop ETA cache
    this.TARGET_ETA_TTL_MS = 60000; // 60s target ETA cache TTL
    this.activeRequestSeq = 0; // Monotonic request sequence ID to prevent race conditions
    this._lineDetailsReq = null; // TransitRequest for /api/line/:id
    this._targetEtaReq = null; // TransitRequest for /api/line/:id/target-eta
    this._railStationReq = null; // TransitRequest for rail/catalog station departures
    this._railStationSeq = 0; // Sequence ID for rail/catalog station departures
    this._inFlightRefreshKey = null; // Active (line|dir|stop) key for background poll dedup
    this._inspectStopReq = null; // TransitRequest for stop modal departures
    this._inspectStopSeq = 0; // Sequence ID for stop modal departures
    this._activeInspectStopId = null; // Exact stop ID currently shown in stop modal
    this._hubConnReq = null; // TransitRequest for stop modal hub connections
    this._hubConnSeq = 0; // Sequence ID for stop modal hub connections
    this._scheduleReq = null; // TransitRequest for /api/line/:id/schedule
    this._scheduleSeq = 0; // Sequence ID for schedule fetches
    this._plannerRouteReq = null; // TransitRequest for planner modal /api/mataro/plan
    this._plannerRouteSeq = 0; // Sequence ID for planner modal route search
    this._plannerCancelFns = []; // Cancel callbacks for planner autocomplete inputs
    this._favArrivalReqs = new Map(); // Per-stop TransitRequest map for landing favorites
    this._favArrivalSeqs = new Map(); // Per-stop sequence map for landing favorites
    this._favArrivalBatchReqs = new Map(); // Active chunked TransitRequest map for landing favorites
    this._favArrivalBatchSeq = 0; // Sequence ID for batched landing favorite fetches
    this._landingSearchSeq = 0; // Sequence ID for landing search debounce
    this._globalSearchSeq = 0; // Sequence ID for global search debounce
    this._landingSearchAbort = null; // Active AbortController for landing hero stop search
    this._globalSearchAbort = null; // Active AbortController for global stop search
    this.allStops = [];
    this.activeBuses = [];
    this.selectedVehicleId = null;

    this.landingFilter = 'all';
    this.landingSearch = '';
    this.LANDING_SEARCH_CAP = 60; // max cards rendered per group during active search
    this.expandedGroups = new Set(); // Group IDs expanded by user on landing page
    this.linePickerExpandedGroups = new Set(); // Group IDs expanded by user in line picker modal
    this._lineSearchIndex = new WeakMap(); // Pre-folded search keys per catalog line

    this.pollInterval = 20;
    // REST refresh cadence while the SSE fleet stream is healthy. Vehicle
    // positions keep streaming at full rate, so this only governs how often the
    // departure board and line details are re-fetched -- and it is the one knob
    // that decides how stale a rider's board can look. Each refresh costs two
    // /api calls per open tab against a 120 req/min per-IP limiter, so this is
    // deliberately a named value rather than a literal repeated inline.
    this.sseRestRefreshSec = 30;
    this.secondsRemaining = this.pollInterval;
    this.pollTimer = null;
    this.searchDebounceTimer = null;
    this.landingSearchDebounceTimer = null;
    this.landingCatalogDebounceTimer = null;
    this.linePickerDebounceTimer = null;
    this.landingFavRefreshSec = 60;
    this._landingFavRefreshElapsed = 0;
    
    try { this.soundEnabled = localStorage.getItem('c10_sound') === 'true'; } catch { this.soundEnabled = false; }
    this.audioContext = null;
    this.lastAlertedTrip = null;

    // Inactive Tab Deep Sleep (Page Visibility API)
    this.isTabVisible = typeof document !== 'undefined' ? !document.hidden : true;
    this.animFrameId = null;

    // All-lines network map (landing screen). Built lazily the first time the
    // section scrolls into view so landing-page startup cost is unchanged, and
    // paused whenever the single-line view takes over.
    this.networkMap = null;
    this.networkMapObserver = null;
    this.networkMapInView = false;
    this.networkMapTimer = null;
    this.networkMapSeq = 0;
    this.networkRefreshSec = 30;

    // Train stations (Rodalies, FGC) appear in the stop search results: the
    // server returns them (railstations.go). false hides them again.
    this.showTrainsInUI = true;

    // Feature States: Traffic Congestion, Proximity Alarm & Journey Planner
    this.isTrafficVisible = false;
    this.activeProximityAlarm = null;
    this.alarmWatchId = null;
    this._plannerOriginCoords = null;
    this._plannerDestCoords = null;
    this.stopsViewMode = 'schematic';
    this.pendingFocusBusId = null;
    this.pendingFocusStopId = null;
    this.pendingSearchQuery = null;

    // Theme Management (Light / Dark Mode)
    this.currentTheme = this.getInitialTheme();
    this.initTheme();

    this.mapController = null;
    this.registerServiceWorker();
    this.init();
  }

  registerServiceWorker() {
    window.TransitPwa?.init();
  }

  ensureViewModeControlsExist() {
    // Ensure Stops Card Header Pills exist
    const headerRow = document.querySelector('.stops-card-header-row');
    if (headerRow && !document.getElementById('stops-view-mode-pills')) {
      const pillsDiv = document.createElement('div');
      pillsDiv.className = 'stops-view-mode-pills';
      pillsDiv.id = 'stops-view-mode-pills';
      pillsDiv.setAttribute('role', 'tablist');
      pillsDiv.setAttribute('aria-label', 'Mode de visualització de parades');
      pillsDiv.innerHTML = `
        <button type="button" class="btn-map-control btn-stops-view-mode ${this.stopsViewMode === 'schematic' ? 'active' : ''}" id="btn-stops-mode-schematic" data-mode="schematic" role="tab" aria-selected="${this.stopsViewMode === 'schematic'}" title="Veure termòmetre esquemàtic estil metro amb posició de busos en viu">
          <span>🚇 Termòmetre</span>
        </button>
        <button type="button" class="btn-map-control btn-stops-view-mode ${this.stopsViewMode === 'list' ? 'active' : ''}" id="btn-stops-mode-list" data-mode="list" role="tab" aria-selected="${this.stopsViewMode === 'list'}" title="Veure llista detallada de parades">
          <span>📋 Llista</span>
        </button>
      `;
      pillsDiv.addEventListener('click', (e) => {
        const btn = e.target.closest('.btn-stops-view-mode');
        if (!btn) return;
        e.preventDefault();
        const mode = btn.getAttribute('data-mode') || 'schematic';
        this.setStopsViewMode(mode);
      });
      const dirPills = document.getElementById('stops-card-dir-pills');
      if (dirPills) {
        headerRow.insertBefore(pillsDiv, dirPills);
      } else {
        headerRow.appendChild(pillsDiv);
      }
    }

    // 3. Ensure Stops Schematic Scroll container exists
    const browserCard = document.querySelector('.stops-browser-card');
    if (browserCard && !document.getElementById('stops-schematic-scroll')) {
      const schematicDiv = document.createElement('div');
      schematicDiv.className = 'stops-schematic-scroll';
      schematicDiv.id = 'stops-schematic-scroll';
      schematicDiv.style.display = this.stopsViewMode === 'schematic' ? 'block' : 'none';
      browserCard.appendChild(schematicDiv);
    }
  }

  loadFavoriteStops(...args) { return window.TransitStopFeatures.loadFavoriteStops.apply(this, args); }

  saveFavoriteStops(...args) { return window.TransitStopFeatures.saveFavoriteStops.apply(this, args); }

  isFavoriteStop(...args) { return window.TransitStopFeatures.isFavoriteStop.apply(this, args); }

  toggleFavoriteStop(...args) { return window.TransitStopFeatures.toggleFavoriteStop.apply(this, args); }

  updateHeaderFavoritesBadge(...args) { return window.TransitStopFeatures.updateHeaderFavoritesBadge.apply(this, args); }

  loadFavoriteLines(...args) { return window.TransitStopFeatures.loadFavoriteLines.apply(this, args); }

  saveFavoriteLines(...args) { return window.TransitStopFeatures.saveFavoriteLines.apply(this, args); }

  resolveFavoriteLineKey(...args) { return window.TransitStopFeatures.resolveFavoriteLineKey.apply(this, args); }

  isFavoriteLine(...args) { return window.TransitStopFeatures.isFavoriteLine.apply(this, args); }

  toggleFavoriteLine(...args) { return window.TransitStopFeatures.toggleFavoriteLine.apply(this, args); }

  // LRU Bounded Cache to prevent unbounded memory growth
  setLineCache(key, data) {
    if (this.lineCache.has(key)) {
      this.lineCache.delete(key);
    } else if (this.lineCache.size >= 8) {
      // Evict oldest cached route topology
      const oldestKey = this.lineCache.keys().next().value;
      this.lineCache.delete(oldestKey);
    }
    this.lineCache.set(key, data);
  }

  setTargetEtaCache(key, data) {
    if (this.targetEtaCache.has(key)) {
      this.targetEtaCache.delete(key);
    } else if (this.targetEtaCache.size >= 32) {
      const oldestKey = this.targetEtaCache.keys().next().value;
      this.targetEtaCache.delete(oldestKey);
    }
    this.targetEtaCache.set(key, { ts: Date.now(), data });
  }

  getInitialTheme() {
    if (typeof window !== 'undefined' && window.TransitUtils && typeof window.TransitUtils.getStoredTheme === 'function') {
      return window.TransitUtils.getStoredTheme();
    }
    const saved = localStorage.getItem('arribo_theme') || localStorage.getItem('bad_amb_theme');
    if (saved === 'light' || saved === 'dark') return saved;
    if (window.matchMedia && window.matchMedia('(prefers-color-scheme: light)').matches) {
      return 'light';
    }
    return 'dark';
  }

  initTheme() {
    document.documentElement.setAttribute('data-theme', this.currentTheme);
    this.updateThemeButton();
    if (window.matchMedia) {
      window.matchMedia('(prefers-color-scheme: dark)').addEventListener('change', (e) => {
        const hasSaved = localStorage.getItem('arribo_theme') || localStorage.getItem('bad_amb_theme');
        if (!hasSaved) {
          this.setTheme(e.matches ? 'dark' : 'light', false);
        }
      });
    }
  }

  setTheme(theme, save = true) {
    this.currentTheme = theme;
    if (save && typeof window !== 'undefined' && window.TransitUtils && typeof window.TransitUtils.setStoredTheme === 'function') {
      window.TransitUtils.setStoredTheme(theme);
    } else {
      document.documentElement.setAttribute('data-theme', theme);
      if (save) {
        localStorage.setItem('arribo_theme', theme);
        localStorage.setItem('bad_amb_theme', theme);
      }
    }
    this.updateThemeButton();
    if (this.mapController) {
      this.mapController.setTheme(theme);
    }
    if (this.networkMap) {
      this.networkMap.setTheme(theme);
    }
  }

  toggleTheme() {
    this.setTheme(this.currentTheme === 'dark' ? 'light' : 'dark');
  }

  updateThemeButton() {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const btn = document.getElementById('btn-theme-toggle');
    if (btn) {
      const key = this.currentTheme === 'dark' ? 'index.themeToLight' : 'index.themeToDark';
      const label = t(key);
      if (label !== key) {
        btn.setAttribute('aria-label', label);
        btn.setAttribute('title', label);
      }
    }
  }

  async init() {
    console.log('🚀 Initializing Arribo! Multi-Line Universal Engine...');

    try {
      // 1. Initialize Map
      this.mapController = new TransitMap('map-container');
      this.mapController.setTheme(this.currentTheme);

      // 2. Start fetching catalog immediately while wiring UI, observer & SSE in parallel
      const linesPromise = this.fetchLines();

      // 3. Setup DOM Listeners, Landing Page & Controls
      this.setupEventListeners();
      this.setupLandingControls();
      this.setupAudio();
      // Observes the all-lines map section; builds the map only once it is
      // actually scrolled into view.
      this.setupNetworkMapObserver();
      this.startAnimationLoop();
      this.setupFleetStream();

      await linesPromise;
      this.parseUrlHash();

      // 4. Initial Route or Landing View Routing
      if (this.activeLineId) {
        // Validate the hash-resolved line actually exists — otherwise show a
        // friendly 'not found' popup instead of an eternal loading screen.
        // A rail line exists when the catalog lists it as openable.
        const railLine = this.railCatalogLine(this.activeLineId);
        const lineObj = (railLine && railLine.openable ? railLine : null) || (railLine ? null : this.availableLines.find(l => 
          String(l.id).toLowerCase() === String(this.activeLineId).toLowerCase() || 
          String(l.code).toLowerCase() === String(this.activeLineId).toLowerCase()
        ));
        if (!lineObj) {
          this.showLineNotFoundModal(this.activeLineId);
          this.activeLineId = null;
          this.showLandingView();
          this.renderLandingLines();
        } else {
          this.showActiveLineView();
          this.updateActiveLineFavButton();
          this.updateHeaderFavoritesBadge();
          this.syncSchedulePlacement();
          if (!this.isMapWidthExpanded() || this.stopsViewMode === 'schedule') {
            this.loadLineSchedule();
          }
          await this.refreshAllData(true);
        }
      } else {
        this.showLandingView();
        this.renderLandingLines();
      }

      // 5. Start Polling
      this.checkUpstreamStatus();
      this.startAutoRefresh();
    } catch (err) {
      console.error('Fatal initialization error:', err);
    }
  }

  parseUrlHash() {
    let rawHash = window.location.hash.replace(/^#/, '').trim();
    let queryPart = '';

    // Extract query parameters if appended to the hash (e.g. #l1?bus=2675 or #l1&bus=2675)
    if (rawHash.includes('?') || rawHash.includes('&')) {
      const sep = rawHash.includes('?') ? '?' : '&';
      const parts = rawHash.split(sep);
      rawHash = parts[0];
      queryPart = parts.slice(1).join('&');
    }

    const searchStr = queryPart || window.location.search.replace(/^\?/, '');
    const params = new URLSearchParams(searchStr);
    const lineParam = params.get('line') || params.get('lineId') || params.get('linia');
    const busParam = params.get('bus') || params.get('vehicle') || params.get('vehicleId');
    const stopParam = params.get('stop') || params.get('stopId');
    const dirParam = params.get('dir') || params.get('direction');
    const qParam = params.get('q') || params.get('cerca');

    if (busParam) this.pendingFocusBusId = String(busParam).trim();
    if (stopParam) this.pendingFocusStopId = String(stopParam).trim();
    if (dirParam) this.pendingDirection = String(dirParam).trim();
    if (qParam) this.pendingSearchQuery = String(qParam).trim();

    if (!rawHash && lineParam) {
      rawHash = String(lineParam).trim();
    }

    const hash = rawHash.toLowerCase().trim();
    if (!hash || ['home', 'inici', 'lines', 'linies', 'totes', 'index'].includes(hash)) {
      this.activeLineId = null;
      return;
    }

    if (hash.startsWith('mataro-l') || hash.startsWith('mataro-')) {
      const match = hash.match(/mataro-?l?(\d+)/);
      if (match && match[1]) {
        this.activeLineId = match[1];
        return;
      }
    }

    if (hash.startsWith('l') && /^\d+$/.test(hash.replace('l', ''))) {
      this.activeLineId = hash.replace('l', '');
      return;
    }

    if (/^\d+$/.test(hash)) {
      this.activeLineId = hash;
      return;
    }

    const cleanHash = hash.replace(/^#/, '').replace(/^line-/, '').replace(/^linia-/, '').replace(/^l(?=[a-zA-Z0-9])/, '');

    // A rail line ("#lfgc:L6"): its catalog lineRef, else as written (the
    // server matches it case-insensitively).
    if (window.TransitUtils?.isRailLineId?.(cleanHash)) {
      this.activeLineId = this.railCatalogLine(cleanHash)?.lineRef || cleanHash;
      return;
    }

    const matchedLine = this.availableLines.find(l => 
      String(l.id).toLowerCase() === hash || 
      String(l.code).toLowerCase() === hash || 
      String(l.code).toLowerCase() === cleanHash ||
      String(l.id).toLowerCase() === cleanHash ||
      String(l.id).toLowerCase().includes(`_${cleanHash}`)
    );

    if (matchedLine) {
      this.activeLineId = String(matchedLine.id);
    } else if (hash) {
      this.activeLineId = hash;
    } else {
      this.activeLineId = null;
    }
  }

  // ==========================================
  // VIEW SWITCHING (LANDING HUB VS ACTIVE LINE)
  // ==========================================

  _getLineNotFoundCopy(lineId) {
    const i18n = window.ArriboI18n;
    const title = i18n ? i18n.t('app.lineNotFoundTitle') : 'app.lineNotFoundTitle';
    const body = i18n ? i18n.t('app.lineNotFoundBody', { lineId }) : 'app.lineNotFoundBody';
    const action = i18n ? i18n.t('app.lineNotFoundAction') : 'app.lineNotFoundAction';
    const isFallback = !i18n
      || title === 'app.lineNotFoundTitle'
      || body === 'app.lineNotFoundBody'
      || action === 'app.lineNotFoundAction';
    if (isFallback) {
      return {
        title: 'Línia no trobada',
        body: `La línia «${lineId}» no existeix o ja no està disponible.`,
        action: 'Veure totes les línies',
        isFallback: true
      };
    }
    return { title, body, action, isFallback: false };
  }

  _syncLineNotFoundModal(overlay = document.getElementById('line-not-found-overlay')) {
    if (!overlay || typeof overlay.querySelector !== 'function') return;
    const lineId = overlay.dataset?.lineId ?? '';
    const copy = this._getLineNotFoundCopy(lineId);
    const dialog = overlay.querySelector('[role="dialog"]');
    const titleEl = overlay.querySelector('#line-not-found-title');
    const descEl = overlay.querySelector('#line-not-found-desc');
    const actionEl = overlay.querySelector('#line-not-found-back');
    if (dialog) {
      if (copy.isFallback) dialog.setAttribute('lang', 'ca');
      else dialog.removeAttribute('lang');
    }
    if (titleEl) titleEl.textContent = copy.title;
    if (descEl) descEl.textContent = copy.body;
    if (actionEl) actionEl.textContent = copy.action;
  }

  /**
   * Popup for a line ID that doesn't exist (bad URL hash). Offers a button
   * back to the full line catalog.
   */
  showLineNotFoundModal(lineId) {
    if (document.getElementById('line-not-found-overlay')) return;
    const overlay = document.createElement('div');
    overlay.id = 'line-not-found-overlay';
    overlay.className = 'modal-backdrop line-not-found-backdrop';
    overlay.dataset.lineId = String(lineId ?? '');
    const copy = this._getLineNotFoundCopy(lineId);
    const langAttr = copy.isFallback ? ' lang="ca"' : '';
    overlay.innerHTML = `
      <div class="line-not-found-card" role="dialog" aria-modal="true" aria-labelledby="line-not-found-title" aria-describedby="line-not-found-desc"${langAttr}>
        <div class="line-not-found-icon" aria-hidden="true">🚏</div>
        <h2 id="line-not-found-title" class="line-not-found-title">${this.esc(copy.title)}</h2>
        <p id="line-not-found-desc" class="line-not-found-desc">${this.esc(copy.body)}</p>
        <button type="button" id="line-not-found-back" class="line-not-found-action">${this.esc(copy.action)}</button>
      </div>`;
    document.body.appendChild(overlay);
    const backBtn = overlay.querySelector('#line-not-found-back');
    const fallbackFocus = () => document.getElementById('landing-hero-search-input');
    let closed = false;
    const closeDialog = () => {
      if (closed) return;
      closed = true;
      this._closeModalBackdrop(overlay, { fallbackFocus });
      overlay.remove();
    };
    backBtn.addEventListener('click', () => {
      closeDialog();
      window.location.hash = '';
      history.replaceState(null, '', window.location.pathname);
      this.showLandingView();
      this.renderLandingLines();
    });
    this._openModalBackdrop(overlay, backBtn, { onClose: closeDialog, fallbackFocus });
  }

  showLandingView() {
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

    // Reset Header to Arribo! Brand State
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

    document.title = "Arribo! | Transport públic en temps real";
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

  showActiveLineView() {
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
    window.TransitUtils?.OverlayCoordinator?.dismissAll?.();
    this._syncNetworkMapFullscreen?.();
    this.setLandingForegroundInert(false);

    // The landing map is now off-screen; stop its poll and drop it out of the
    // animation loop so only the single-line map is doing per-frame work.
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

  _preferredScrollBehavior() {
    return window.TransitUtils?.prefersReducedMotion?.() ? 'auto' : 'smooth';
  }

  scrollToLandingTop() {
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

  navigateToLanding() {
    this.activeLineId = null;
    if (window.location.hash) {
      window.history.pushState(null, '', window.location.pathname);
    }
    this.showLandingView();
    this.renderLandingLines();
    this.scrollToLandingTop();
  }

  // ==========================================
  // 1. UNIVERSAL LINE NAVIGATION & CONTROLLER
  // ==========================================

  async fetchLines() {
    const defaultEmergencyLines = [
      { id: '1', code: 'L1', name: 'Línia 1 - Circular Mataró', color: '#ff00ff', textColor: '#09090b', agency: 'Mataró Bus (Avanza)', agencyId: 'mataro', group: 'mataro', directions: [{ dirId: '0', name: 'Circular' }] },
      { id: '2', code: 'L2', name: 'Línia 2 - Circular Mataró', color: '#804000', textColor: '#ffffff', agency: 'Mataró Bus (Avanza)', agencyId: 'mataro', group: 'mataro', directions: [{ dirId: '0', name: 'Circular' }] },
      { id: '3', code: 'L3', name: 'Línia 3 - Camí de la Serra - Rocafonda', color: '#808080', textColor: '#09090b', agency: 'Mataró Bus (Avanza)', agencyId: 'mataro', group: 'mataro', directions: [{ dirId: '0', name: 'Sentit Anada' }, { dirId: '1', name: 'Sentit Tornada' }] },
      { id: '4', code: 'L4', name: 'Línia 4 - Cirera - Molins', color: '#ff0000', textColor: '#09090b', agency: 'Mataró Bus (Avanza)', agencyId: 'mataro', group: 'mataro', directions: [{ dirId: '0', name: 'Sentit Anada' }, { dirId: '1', name: 'Sentit Tornada' }] },
      { id: '5', code: 'L5', name: 'Línia 5 - Estació Rodalies - Hospital de Mataró', color: '#00ea00', textColor: '#09090b', agency: 'Mataró Bus (Avanza)', agencyId: 'mataro', group: 'mataro', directions: [{ dirId: '0', name: 'Cap a Hospital' }, { dirId: '1', name: 'Cap a Estació' }] },
      { id: '6', code: 'L6', name: 'Línia 6 - Ctra. de Cirera - Institut Català Salut', color: '#febf01', textColor: '#09090b', agency: 'Mataró Bus (Avanza)', agencyId: 'mataro', group: 'mataro', directions: [{ dirId: '0', name: 'Sentit Anada' }, { dirId: '1', name: 'Sentit Tornada' }] },
      { id: '7', code: 'L7', name: 'Línia 7 - Pl. de les Tereses - Cerdanyola', color: '#80ffff', textColor: '#09090b', agency: 'Mataró Bus (Avanza)', agencyId: 'mataro', group: 'mataro', directions: [{ dirId: '0', name: 'Sentit Anada' }, { dirId: '1', name: 'Sentit Tornada' }] },
      { id: '8', code: 'L8', name: 'Línia 8 - Estació Rodalies - Galícia', color: '#008040', textColor: '#ffffff', agency: 'Mataró Bus (Avanza)', agencyId: 'mataro', group: 'mataro', directions: [{ dirId: '0', name: 'Cap a Galícia' }, { dirId: '1', name: 'Cap a Estació' }] }
    ];

    const cachedLinesStr = localStorage.getItem('arribo_lines_cache');
    if (cachedLinesStr) {
      try {
        const cached = JSON.parse(cachedLinesStr);
        if (Array.isArray(cached) && cached.length > 0) {
          this.availableLines = cached.filter(l => l.trackable !== false);
          this.catalogAllLines = cached;
        }
      } catch {}
    }

    if (!this.availableLines || this.availableLines.length === 0) {
      this.availableLines = defaultEmergencyLines;
    }
    try {
      const cachedOps = JSON.parse(localStorage.getItem('arribo_operators_cache') || 'null');
      if (Array.isArray(cachedOps)) this.availableOperators = cachedOps;
    } catch {}
    this.applyCatalog();

    // Fast non-blocking fetch to update the catalog in background
    try {
      const controller = new AbortController();
      const timeoutId = setTimeout(() => controller.abort(), 4000);
      const res = await fetch('/api/lines', { signal: controller.signal });
      clearTimeout(timeoutId);

      if (res.ok) {
        const json = await res.json();
        if (json.success && Array.isArray(json.lines) && json.lines.length > 0) {
          // All lines colour badges anywhere; only trackable ones (with a live
          // line view) are listed, filtered and drawn on the network map.
          this.catalogAllLines = json.lines;
          this.availableLines = json.lines.filter(l => l.trackable !== false);
          if (Array.isArray(json.operators)) this.availableOperators = json.operators;
          try {
            localStorage.setItem('arribo_lines_cache', JSON.stringify(json.lines));
            if (Array.isArray(json.operators)) localStorage.setItem('arribo_operators_cache', JSON.stringify(json.operators));
          } catch {}
          this.applyCatalog();
          if (this.activeLineId) {
        this.renderDirectionButtons?.(this.activeLineData?.directions, this.activeDirection);
        if (this._scheduleData) this.renderLineSchedule?.();
      }
      if (!this.activeLineId) {
            this.renderLandingLines();
          }
        }
      }
    } catch (e) {
      console.warn('[TransitApp] /api/lines background sync notice:', e.message);
    }
  }

  switchLine(lineId, direction = null) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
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

    // Instant optimistic render if line header info exists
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

    // Instant SWR Target Card render from client cache if available (<0ms)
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
    // Restart the glider animation loop: it self-suspends on the Landing view,
    // so navigating Landing -> Line needs an idempotent kick (cancels any prior rAF).
    this.startAnimationLoop();
    if (typeof window.scrollTo === 'function') {
      window.scrollTo({ top: 0, behavior: this._preferredScrollBehavior() });
    }
  }

  switchDirection(dirId, opts = {}) {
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

    // 1. Immediately toggle active and loading classes on all direction buttons & tabs (0ms response)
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

    // 2. Instant Optimistic Render from cached route data if available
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

    // 3. Fetch fresh data
    const refreshPromise = this.refreshAllData(true);
    const expectedSeq = this.activeRequestSeq;
    refreshPromise.finally(() => {
      if (this.activeRequestSeq === expectedSeq) {
        document.querySelectorAll('.btn-direction.loading, .btn-stops-dir-tab.loading').forEach(b => b.classList.remove('loading'));
      }
    });
  }

  renderMapDirectionLegend(lData, isBoth, primaryColor, secondaryColor) {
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

    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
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

  getContrastColor(hex) {
    if (!hex) return '#ffffff';
    let c = hex.replace('#', '');
    if (c.length === 3) c = c.split('').map(x => x + x).join('');
    const r = parseInt(c.substring(0, 2), 16) || 0;
    const g = parseInt(c.substring(2, 4), 16) || 0;
    const b = parseInt(c.substring(4, 6), 16) || 0;
    const yiq = (r * 299 + g * 587 + b * 114) / 1000;
    return yiq >= 160 ? '#0f172a' : '#ffffff';
  }


  // ==========================================
  // LANDING PAGE LINE CATALOG RENDERING
  // ==========================================

  setupLandingControls() {
    const heroInput = document.getElementById('landing-hero-search-input');
    const clearBtn = document.getElementById('btn-landing-search-clear');
    const filterDock = document.getElementById('landing-filter-tabs');
    // Language change (i18n.js): redraw the texts built from the catalog.
    document.addEventListener('arribo:lang', () => {
      const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
      this.updateThemeButton();
      this.updateHeaderFavoritesBadge?.();
      this.renderLandingFavoriteLines?.();
      this.renderLandingFavorites?.({ reuseCache: true });
      this.updateActiveLineFavButton?.();
      this.renderLandingFilterTabs();
      this.renderLandingHeader();
      this.renderLandingLines();
      this.renderPickerFilterTabs();
      this.renderLinePickerHeader();
      this.renderLinePicker();
      if (this.networkMap) {
        this.updateNetworkMapBadge();
        this.renderNetworkTrainToggle();
        this.networkMap.renderTrains?.();
        for (const code of this.networkMap.busesByLine?.keys?.() || []) {
          this.networkMap.redrawLineBuses(code);
        }
        this.wakeAnimationLoop();
      }
      if (this.activeLineId) {
        this.renderDirectionButtons?.(this.activeLineData?.directions, this.activeDirection);
        if (this._scheduleData) this.renderLineSchedule?.();
      }
      if (!this.activeLineId) {
        const chipCount = document.getElementById('incidents-count-text');
        if (chipCount && !/\d/.test(chipCount.textContent || '')) {
          chipCount.textContent = t('banner.notices');
        }
      }
      const disruptionsModal = document.getElementById('disruptions-modal-backdrop');
      if (disruptionsModal?.classList.contains('active') && Array.isArray(this._lastDisruptions)) {
        const q = document.getElementById('disruptions-search-input')?.value || '';
        this.renderDisruptionsList(this._lastDisruptions, q);
      }
      this._syncLineNotFoundModal?.();
      const plannerModal = document.getElementById('planner-modal-backdrop');
      if (plannerModal?.classList.contains('active') && Array.isArray(this._lastPlannedItineraries)) {
        this.renderPlannerResults(this._lastPlannedItineraries, this._lastPlannerOrigin, this._lastPlannerDest);
      }
      // Line view: redraw from the data already in memory (no refetch).
      if (this.activeLineId) {
        this.renderDirectionButtons([], this.activeDirection);
        if (this.currentTargetStopData) this.renderTargetCard(this.currentTargetStopData, this.currentTargetLineData);
        if (this._lastCockpitLineData) this.renderTelemetryCockpit(this._lastCockpitLineData, this._lastCockpitTargetData);
        this.updateTargetFavButton();
        this.updateCountdownLabel();
        this._applyMapExpandLabels?.();
        const telemetryToggle = document.getElementById('telemetry-toggle');
        if (telemetryToggle) this.setTelemetryExpanded(telemetryToggle.getAttribute('aria-expanded') === 'true');
        const lData = this.activeLineData;
        if (lData) {
          this.updateHeaderBrand(lData);
          this.renderLineBanner(lData);
          this.renderDisruptionsBanner(lData);
          this.renderRailPanel(lData);
          this.updateActiveBusesCount((this.activeBuses || []).length, lData);
          // The timeline updates in place while the route key is unchanged:
          // clear it so the texts are rebuilt in the new language.
          const savedStopId = this.targetStopsByLine[`${this.activeLineId}_${this.activeDirection}`] || null;
          const stops = this.allStops || [];
          const targetId = savedStopId && stops.some(s => String(s.id || s.mouteStopId || s.code) === String(savedStopId))
            ? savedStopId
            : (stops[0]?.id || stops[0]?.mouteStopId || stops[0]?.code || null);
          const timeline = document.getElementById('corridor-timeline-container');
          if (timeline) delete timeline.dataset.routeKey;
          this.populateSelect('target-stop-select', lData, targetId);
          this.renderRouteTimeline(lData, targetId);
          this.setStopsViewMode(this.stopsViewMode || 'schematic');
          this.renderStopsBrowser(lData, this.activeLineId);
          this.renderMapDirectionLegend(lData, String(this.activeDirection) === 'both', lData.color, lData.secondaryColor);
        }
      }
      this._syncWorkspaceReorderI18n?.();
      // An open stop window is redrawn from the departures cache (works from both line view and landing).
      const stopModal = document.getElementById('stop-modal-backdrop');
      if (stopModal?.classList.contains('active') && this._inspectArgs) this.inspectStop(...this._inspectArgs);
    });
    const container = document.getElementById('landing-lines-container');
    const favLinesGrid = document.getElementById('landing-favorite-lines-grid');
    const favGrid = document.getElementById('landing-favorites-grid');
    const nearbyGrid = document.getElementById('landing-nearby-grid');
    const zoneGrid = document.getElementById('zone-picker-grid');
    const dropdown = document.getElementById('landing-search-results-dropdown');
    this._landingSearchCombobox = (heroInput && dropdown && window.TransitUtils?.attachCombobox)
      ? window.TransitUtils.attachCombobox({
          input: heroInput,
          listbox: dropdown,
          optionSelector: '.search-result-item',
          activeClass: 'is-highlighted',
          openClass: 'active',
          selectFirstOnEnter: true,
          onSelect: (item) => this.selectSearchResultItem(item, heroInput)
        })
      : null;

    heroInput?.addEventListener('input', (e) => {
      const rawVal = e.target.value;
      const q = rawVal.trim();
      if (clearBtn) clearBtn.style.display = rawVal ? 'block' : 'none';
      this.cancelLandingSearch();
      const seq = ++this._landingSearchSeq;

      if (q.length < 1) {
        if (dropdown) {
          dropdown.innerHTML = '';
          if (this._landingSearchCombobox) this._landingSearchCombobox.close({ clearStatus: true });
          else dropdown.classList.remove('active');
        }
        this.landingSearch = '';
        this.landingSearchResults = null;
        this.renderLandingLines();
        return;
      }

      this.landingSearch = q;
      this.landingCatalogDebounceTimer = setTimeout(() => {
        this.landingCatalogDebounceTimer = null;
        if (seq === this._landingSearchSeq) this.renderLandingLines();
      }, 120);

      this.landingSearchDebounceTimer = setTimeout(async () => {
        this.landingSearchDebounceTimer = null;
        if (seq !== this._landingSearchSeq || heroInput.value.trim() !== q) return;
        const controller = new AbortController();
        this._landingSearchAbort = controller;
        const prevStopsKey = this.getLandingStopResultsKey(this.landingSearchResults);
        let stopsChanged = false;
        try {
          const res = await fetch(`/api/search/stops?q=${encodeURIComponent(q)}`, { signal: controller.signal }).then(r => r.json());
          if (seq !== this._landingSearchSeq || heroInput.value.trim() !== q) return;
          if (res.success && Array.isArray(res.results)) {
            this.landingSearchResults = res.results;
            stopsChanged = this.getLandingStopResultsKey(res.results) !== prevStopsKey;
            if (dropdown) {
              this.renderSearchResults(res.results, dropdown, heroInput, this._landingSearchCombobox);
            }
          }
        } catch (err) {
          if (err && err.name === 'AbortError') return;
          console.error('[LandingSearch] Search error:', err);
        } finally {
          if (this._landingSearchAbort === controller) this._landingSearchAbort = null;
        }
        if (seq === this._landingSearchSeq && (stopsChanged || this.landingCatalogDebounceTimer)) {
          clearTimeout(this.landingCatalogDebounceTimer);
          this.landingCatalogDebounceTimer = null;
          this.renderLandingLines();
        }
      }, 180);
    });

    heroInput?.addEventListener('focus', () => {
      if (heroInput.value.trim().length >= 1 && this.landingSearchResults && dropdown) {
        this.renderSearchResults(this.landingSearchResults, dropdown, heroInput, this._landingSearchCombobox);
      }
    });

    clearBtn?.addEventListener('click', (e) => {
      e.preventDefault();
      this.cancelLandingSearch();
      this._landingSearchSeq = (this._landingSearchSeq || 0) + 1;
      if (heroInput) {
        heroInput.value = '';
        heroInput.focus();
      }
      if (dropdown) {
        dropdown.innerHTML = '';
        if (this._landingSearchCombobox) this._landingSearchCombobox.close({ clearStatus: true });
        else dropdown.classList.remove('active');
      }
      clearBtn.style.display = 'none';
      this.landingSearch = '';
      this.landingSearchResults = null;
      this.renderLandingLines();
    });

    // The dock is rebuilt from the catalog (renderLandingFilterTabs), so one
    // delegated listener. The pills filter the network map, not the line
    // cards: the grid is the full catalogue and every line stays one click away.
    filterDock?.addEventListener('click', (e) => {
      const rowToggleBtn = e.target.closest('[data-op-row-toggle]');
      if (rowToggleBtn) {
        e.preventDefault();
        e.stopPropagation();
        const nextExpanded = !this.landingOpRowExpanded;
        if (nextExpanded) {
          window.TransitUtils?.OverlayCoordinator?.dismissAll?.('landing-op-row');
        }
        this.landingOpRowExpanded = nextExpanded;
        this.renderLandingFilterTabs({ focusToggle: true });
        return;
      }
      const toggleBtn = e.target.closest('[data-op-lines-toggle]');
      if (toggleBtn) {
        e.preventDefault();
        this.landingOpLinesExpanded = !this.landingOpLinesExpanded;
        this.renderLandingFilterTabs();
        return;
      }
      const tab = e.target.closest('[data-filter]');
      if (!tab) return;
      e.preventDefault();
      if (this.landingOpRowExpanded) {
        this.landingOpRowExpanded = false;
      }
      const next = tab.getAttribute('data-filter') || 'all';
      const prevOp = this.landingFilterOpKey?.(this.landingFilter);
      const nextOp = this.landingFilterOpKey?.(next);
      if (prevOp !== nextOp) {
        this.landingOpLineQuery = '';
        this.landingOpLinesExpanded = false;
      }
      this.landingFilter = next;
      // Rebuilt rather than toggled: picking an operator adds its line pills.
      this.renderLandingFilterTabs();
      this.applyLandingFilterToNetworkMap();
      this.renderLandingLines();
    });

    filterDock?.addEventListener('input', (e) => {
      const inp = e.target.closest('[data-op-line-filter]');
      if (!inp) return;
      this.landingOpLineQuery = inp.value || '';
      this.updateLandingOpLinePills();
    });

    // Action buttons: Nearby Stops GPS & Mataró Zones
    document.getElementById('btn-hero-geo')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.handleNearbyStopsRequest();
    });

    document.getElementById('btn-hero-zones')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.openZonePicker();
    });

    document.getElementById('btn-nearby-change-zone')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.openZonePicker();
    });

    document.getElementById('btn-nearby-close')?.addEventListener('click', (e) => {
      e.preventDefault();
      const sec = document.getElementById('landing-nearby-section');
      if (sec) sec.style.display = 'none';
    });

    document.getElementById('btn-header-favorites')?.addEventListener('click', (e) => {
      e.preventDefault();
      if (this.activeLineId) {
        this.navigateToLanding();
      }
      const favLinesSection = document.getElementById('landing-favorite-lines-section');
      const favSection = document.getElementById('landing-favorites-section');
      if (favLinesSection && this.favoriteLines?.length > 0) {
        favLinesSection.scrollIntoView({ behavior: 'smooth', block: 'center' });
      } else if (favSection && this.favoriteStops.length > 0) {
        favSection.scrollIntoView({ behavior: 'smooth', block: 'center' });
      } else {
        this.openZonePicker();
      }
    });

    document.getElementById('btn-active-line-fav')?.addEventListener('click', (e) => {
      e.preventDefault();
      if (this.activeLineId) {
        this.toggleFavoriteLine(this.activeLineId);
      }
    });

    favLinesGrid?.addEventListener('click', (e) => {
      const removeBtn = e.target.closest('.btn-fav-line-remove');
      if (removeBtn) {
        e.stopPropagation();
        e.preventDefault();
        const lineId = removeBtn.getAttribute('data-fav-line-id');
        if (lineId) this.toggleFavoriteLine(lineId);
        return;
      }

      const card = e.target.closest('.landing-fav-line-card');
      if (card) {
        e.preventDefault();
        const lineId = card.getAttribute('data-line-id');
        if (lineId) this.switchLine(lineId);
      }
    });

    document.getElementById('zone-picker-close-btn')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.closeZonePicker();
    });

    document.getElementById('zone-picker-modal-backdrop')?.addEventListener('click', (e) => {
      if (e.target.id === 'zone-picker-modal-backdrop') {
        this.closeZonePicker();
      }
    });

    // Favorites Grid Event Delegation
    favGrid?.addEventListener('click', (e) => {
      const removeBtn = e.target.closest('.btn-fav-remove');
      if (removeBtn) {
        e.stopPropagation();
        e.preventDefault();
        const stopId = removeBtn.getAttribute('data-stop-id');
        this.toggleFavoriteStop(stopId);
        return;
      }

      const card = e.target.closest('.landing-fav-card');
      if (card) {
        e.preventDefault();
        const stopId = card.getAttribute('data-stop-id');
        const stopName = card.getAttribute('data-stop-name');
        if (stopId) {
          this.inspectStop(stopId, stopName);
        }
      }
    });

    // Nearby Grid Event Delegation
    nearbyGrid?.addEventListener('click', (e) => {
      const lineBtn = e.target.closest('[data-nearby-line-id]');
      if (lineBtn) {
        e.preventDefault();
        e.stopPropagation();
        const lineId = lineBtn.getAttribute('data-nearby-line-id');
        if (lineId) {
          this.switchLine(lineId);
        }
        return;
      }
      const card = e.target.closest('.landing-nearby-card');
      if (card) {
        e.preventDefault();
        const lineId = card.getAttribute('data-line-id');
        const stopId = card.getAttribute('data-stop-id');
        const stopName = card.getAttribute('data-stop-name');
        if (lineId && lineId.includes(':')) {
          this.switchLine(lineId);
          if (stopId) {
            this.setTargetStop(stopId);
            this.inspectStop(stopId, stopName);
          }
          return;
        }
        if (stopId) {
          this.inspectStop(stopId, stopName);
        }
      }
    });

    // Zone Picker Grid Event Delegation
    zoneGrid?.addEventListener('click', (e) => {
      const card = e.target.closest('.zone-card');
      if (card) {
        e.preventDefault();
        const lat = parseFloat(card.getAttribute('data-lat'));
        const lon = parseFloat(card.getAttribute('data-lon'));
        const name = card.getAttribute('data-name');
        if (!isNaN(lat) && !isNaN(lon)) {
          this.closeZonePicker();
          this.loadNearbyStops(lat, lon, name);
        }
      }
    });

    // Single delegated click listener on container (eliminates thousands of closure allocations)
    container?.addEventListener('click', (e) => {
      const stopCard = e.target.closest('.landing-stop-card');
      if (stopCard) {
        e.preventDefault();
        const lineId = stopCard.getAttribute('data-line-id') || '1';
        const stopId = stopCard.getAttribute('data-stop-id');
        const stopName = stopCard.getAttribute('data-stop-name');
        const coords = window.TransitUtils.parseCoordPair(stopCard.getAttribute('data-lat'), stopCard.getAttribute('data-lon'));
        if (dropdown) dropdown.classList.remove('active');
        this.switchLine(lineId);
        if (stopId) {
          this.setTargetStop(stopId);
          if (coords) {
            this.mapController.focusTargetStop(coords.lat, coords.lon);
          }
          this.inspectStop(stopId, stopName);
        }
        return;
      }

      const favBtn = e.target.closest('.btn-line-card-fav');
      if (favBtn) {
        e.preventDefault();
        e.stopPropagation();
        const lineId = favBtn.getAttribute('data-fav-line-id');
        if (lineId) this.toggleFavoriteLine(lineId);
        return;
      }

      const card = e.target.closest('.landing-line-card');
      if (card) {
        e.preventDefault();
        const lineId = card.getAttribute('data-line-id');
        if (lineId) {
          if (dropdown) dropdown.classList.remove('active');
          this.switchLine(lineId);
        }
        return;
      }

      const expandBtn = e.target.closest('.btn-expand-landing-group');
      if (expandBtn) {
        e.preventDefault();
        const gId = expandBtn.getAttribute('data-group-id');
        if (gId) {
          this.expandedGroups.add(gId);
          this.renderLandingLines();
        }
      }
    });
  }

  // ==========================================
  // CATALOG: OPERATORS, LINE COLOURS, FILTERS
  // ==========================================

  /** Normalize and lowercase text for accent-insensitive search matching. */
  _foldSearchText(s) {
    return String(s || '').normalize('NFD').replace(/[\u0300-\u036f]/g, '').toLowerCase();
  }

  /** Compute folded search fields for a single line object. */
  _computeLineSearchKeys(l) {
    const code = this._foldSearchText(l.code || String(l.id));
    return {
      code,
      codeCompact: code.replace(/[^a-z0-9]/g, ''),
      name: this._foldSearchText(l.name),
      agency: this._foldSearchText(l.agency)
    };
  }

  /** Rebuild cached operator list, picker lines, and pre-folded search keys for the current catalog. */
  _rebuildCatalogCaches() {
    const availOps = Array.isArray(this.availableOperators) ? this.availableOperators : null;
    const availLines = Array.isArray(this.availableLines) ? this.availableLines : null;
    const catalogAll = Array.isArray(this.catalogAllLines) ? this.catalogAllLines : null;

    const ops = availOps
      ? availOps.map(o => ({ id: String(o.id), name: o.name || String(o.id), shortName: o.shortName || o.name || String(o.id), mode: o.mode || '', positions: o.positions || '', realtime: o.realtime || '', lineCount: Number(o.lineCount) || 0, attribution: typeof o.attribution === 'string' ? o.attribution : '' }))
      : [];
    const seenOpIds = new Set(ops.map(o => o.id));
    for (const l of availLines || []) {
      const id = l.agencyId || 'mataro';
      if (!seenOpIds.has(id)) {
        seenOpIds.add(id);
        ops.push({ id, name: l.agency || id, mode: l.mode || '' });
      }
    }
    this._cachedCatalogOperators = ops;
    this._cachedOpsAvailRef = availOps;
    this._cachedOpsAvailLen = availOps ? availOps.length : -1;
    this._cachedOpsLinesRef = availLines;
    this._cachedOpsLinesLen = availLines ? availLines.length : -1;

    const rail = (catalogAll || []).filter(l => l && l.lineRef && l.openable);
    const picker = [...(availLines || []), ...rail];
    this._cachedPickerLines = picker;
    this._cachedPickerAvailRef = availLines;
    this._cachedPickerAvailLen = availLines ? availLines.length : -1;
    this._cachedPickerCatalogRef = catalogAll;
    this._cachedPickerCatalogLen = catalogAll ? catalogAll.length : -1;

    const searchIndex = new WeakMap();
    for (const l of picker) {
      if (l && typeof l === 'object' && !searchIndex.has(l)) {
        searchIndex.set(l, this._computeLineSearchKeys(l));
      }
    }
    this._lineSearchIndex = searchIndex;
  }

  /** The catalog's operators in order: the server's list (/api/lines
   *  "operators"), plus any operator a line names that the list lacks. */
  catalogOperators() {
    const availOps = Array.isArray(this.availableOperators) ? this.availableOperators : null;
    const availLines = Array.isArray(this.availableLines) ? this.availableLines : null;
    if (
      this._cachedCatalogOperators &&
      this._cachedOpsAvailRef === availOps &&
      this._cachedOpsAvailLen === (availOps ? availOps.length : -1) &&
      this._cachedOpsLinesRef === availLines &&
      this._cachedOpsLinesLen === (availLines ? availLines.length : -1)
    ) {
      return this._cachedCatalogOperators;
    }
    const ops = availOps
      ? availOps.map(o => ({ id: String(o.id), name: o.name || String(o.id), shortName: o.shortName || o.name || String(o.id), mode: o.mode || '', positions: o.positions || '', realtime: o.realtime || '', lineCount: Number(o.lineCount) || 0, attribution: typeof o.attribution === 'string' ? o.attribution : '' }))
      : [];
    const seenOpIds = new Set(ops.map(o => o.id));
    for (const l of availLines || []) {
      const id = l.agencyId || 'mataro';
      if (!seenOpIds.has(id)) {
        seenOpIds.add(id);
        ops.push({ id, name: l.agency || id, mode: l.mode || '' });
      }
    }
    this._cachedCatalogOperators = ops;
    this._cachedOpsAvailRef = availOps;
    this._cachedOpsAvailLen = availOps ? availOps.length : -1;
    this._cachedOpsLinesRef = availLines;
    this._cachedOpsLinesLen = availLines ? availLines.length : -1;
    return ops;
  }

  /** Invalidates the cached network-map filter modal catalog index. */
  invalidateNetworkMapFilterCatalog() {
    this._networkMapFilterCatalog = null;
  }

  /**
   * Returns a cached, deduplicated, and pre-sorted catalog index for the
   * network-map filter modal. Rebuilds automatically when catalog array
   * references change or after invalidateNetworkMapFilterCatalog().
   */
  getNetworkMapFilterCatalog() {
    const availableLines = this.availableLines;
    const catalogAllLines = this.catalogAllLines;
    const availableOperators = this.availableOperators;
    const cached = this._networkMapFilterCatalog;
    if (
      cached
      && cached.availableLines === availableLines
      && cached.catalogAllLines === catalogAllLines
      && cached.availableOperators === availableOperators
    ) {
      return cached;
    }

    const opMap = new Map();
    for (const o of this.catalogOperators()) {
      if (o?.id && !opMap.has(o.id)) opMap.set(o.id, o.shortName || o.name || o.id);
    }

    const lines = [];
    const seenKeys = new Set();
    const sources = [availableLines, catalogAllLines];
    for (let s = 0; s < sources.length; s++) {
      const list = sources[s];
      if (!Array.isArray(list)) continue;
      for (let i = 0; i < list.length; i++) {
        const l = list[i];
        if (!l) continue;
        const agencyId = String(l.agencyId || 'mataro');
        if (!opMap.has(agencyId)) opMap.set(agencyId, String(l.agency || agencyId));
        const code = String(l.code || (l.id ? `L${l.id}` : '')).trim();
        if (!code) continue;
        const key = l.lineRef ? String(l.lineRef) : `${agencyId}:${code.toUpperCase()}`;
        if (seenKeys.has(key)) continue;
        seenKeys.add(key);
        const name = String(l.name || '');
        const agency = String(l.agency || opMap.get(agencyId) || agencyId);
        lines.push({
          key,
          code,
          name,
          agency,
          codeLower: code.toLowerCase(),
          nameLower: name.toLowerCase(),
          agencyLower: agency.toLowerCase(),
          keyLower: key.toLowerCase()
        });
      }
    }

    const ops = Array.from(opMap.entries(), ([id, name]) => ({
      id,
      name,
      idLower: id.toLowerCase(),
      nameLower: name.toLowerCase()
    }));

    if (NETWORK_MAP_FILTER_COLLATOR) {
      lines.sort((a, b) => NETWORK_MAP_FILTER_COLLATOR.compare(a.code, b.code));
    } else {
      lines.sort((a, b) => a.code.localeCompare(b.code, undefined, { numeric: true }));
    }

    const version = (this._networkMapFilterCatalogVersion || 0) + 1;
    this._networkMapFilterCatalogVersion = version;
    const index = {
      version,
      availableLines,
      catalogAllLines,
      availableOperators,
      ops,
      lines,
      lineKeys: seenKeys
    };
    this._networkMapFilterCatalog = index;
    return index;
  }

  /** Lines grouped under their operator, operators in catalog order, empty groups dropped. */
  linesByOperator(lines, ops = null) {
    const operators = Array.isArray(ops) ? ops : this.catalogOperators();
    if (!Array.isArray(lines) || lines.length === 0 || operators.length === 0) return [];
    const buckets = new Map();
    for (const l of lines) {
      const id = l.agencyId || 'mataro';
      let bucket = buckets.get(id);
      if (!bucket) {
        bucket = [];
        buckets.set(id, bucket);
      }
      bucket.push(l);
    }
    const groups = [];
    for (const op of operators) {
      const bucket = buckets.get(op.id);
      if (bucket && bucket.length > 0) {
        groups.push({ op, lines: bucket });
      }
    }
    return groups;
  }

  /** Lines the line picker lists: the trackable lines plus every rail line
   *  the line view can open (catalog `openable`), which open by lineRef. */
  pickerLines() {
    const availLines = Array.isArray(this.availableLines) ? this.availableLines : null;
    const catalogAll = Array.isArray(this.catalogAllLines) ? this.catalogAllLines : null;
    if (
      this._cachedPickerLines &&
      this._cachedPickerAvailRef === availLines &&
      this._cachedPickerAvailLen === (availLines ? availLines.length : -1) &&
      this._cachedPickerCatalogRef === catalogAll &&
      this._cachedPickerCatalogLen === (catalogAll ? catalogAll.length : -1)
    ) {
      return this._cachedPickerLines;
    }
    const rail = (catalogAll || []).filter(l => l && l.lineRef && l.openable);
    const picker = [...(availLines || []), ...rail];
    this._cachedPickerLines = picker;
    this._cachedPickerAvailRef = availLines;
    this._cachedPickerAvailLen = availLines ? availLines.length : -1;
    this._cachedPickerCatalogRef = catalogAll;
    this._cachedPickerCatalogLen = catalogAll ? catalogAll.length : -1;
    return picker;
  }

  /** The catalog entry of a rail line ("fgc:L6", any case), or undefined. */
  railCatalogLine(lineId) {
    if (!window.TransitUtils?.isRailLineId?.(lineId)) return undefined;
    const want = String(lineId).toLowerCase();
    const lines = this.catalogAllLines || [];
    const exact = lines.find(l => String(l.lineRef || '').toLowerCase() === want);
    if (exact) return exact;
    if (want.startsWith('gencat_bus:')) {
      const legacyCode = want.slice('gencat_bus:'.length);
      const matches = lines.filter(l => l && l.agencyId === 'gencat_bus' && String(l.code || '').toLowerCase() === legacyCode);
      if (matches.length === 1) return matches[0];
    }
    return undefined;
  }

  /** Catalog line for a line id or code, for badges outside the catalog lists. */
  catalogLine(lineId) {
    const rail = this.railCatalogLine(lineId);
    if (rail) return rail;
    const want = String(lineId ?? '').replace(/^L/i, '').toLowerCase();
    return (this.availableLines || []).find(l => String(l.id).toLowerCase() === want || String(l.code || '').toLowerCase() === String(lineId ?? '').toLowerCase());
  }

  /** data-line attribute for a line badge (colours from TransitUtils.applyLineColors). */
  lineAttr(line) {
    return line ? ` data-line="${this.esc(window.TransitUtils?.lineKey?.(line) ?? '')}"` : '';
  }

  /**
   * Landing and header texts that follow the catalog. With one operator the
   * page keeps its Mataró wording (the static HTML). With trains in the
   * catalog it names every network and says what each offers: bus lines
   * followed live by GPS, trains on the network map and in their line view.
   */
  renderLandingHeader() {
    // Header pill: every line the app follows (Mataró's and the train lines).
    const countEl = document.getElementById('header-lines-count');
    if (countEl) countEl.textContent = window.ArriboI18n ? window.ArriboI18n.t('header.linesCount', { n: this.pickerLines().length }) : `${this.pickerLines().length} línies`;
    const ops = this.catalogOperators();
    this.renderLandingFeatures(ops);
    window.TransitUtils?.renderFooterSources?.(ops);
    if (ops.length <= 1) return;
    const short = o => o.shortName || o.name;
    const i18n = window.ArriboI18n;
    const t = (key, vars) => (i18n ? i18n.t(key, vars) : key);
    const set = (id, text) => { const el = document.getElementById(id); if (el) el.textContent = text; };
    // Several operators: a count that stays true as operators are added; the
    // feature cards below say what kind of live data each one has.
    const eyebrowOps = ops.slice(0, 4).map(short).join(' · ') + (ops.length > 4 ? ` +${ops.length - 4}` : '');
    set('landing-hero-eyebrow', t('hero.eyebrow.multi', { ops: eyebrowOps }));
    const hasRail = ops.some(o => o.mode && o.mode !== 'bus');
    set('landing-hero-title', t(hasRail ? 'hero.title.trains' : 'hero.title.lines'));
    const openableCount = this.pickerLines().length;
    set('landing-hero-subtitle', t('hero.subtitle.multi', { n: openableCount || this.catalogLineTotal(ops), ops: ops.length }));
    set('header-city-pill', t('header.pill.multi'));
    if (!this.activeLineId) {
      document.title = t(hasRail ? 'title.trains' : 'title.lines');
    }
  }

  /** Every line of every operator in the catalog. */
  catalogLineTotal(ops) {
    const counted = ops.reduce((n, o) => n + (o.lineCount || 0), 0);
    return counted || (this.catalogAllLines || this.availableLines || []).length;
  }

  /**
   * The four feature cards under the landing, from the catalog: how many lines
   * and operators, what live data each operator has (GPS, positions the
   * operator reports, estimated positions, predicted times), which ones have a
   * timetable only, and the notices. Redrawn with the catalog and the language.
   */
  renderLandingFeatures(ops) {
    const i18n = window.ArriboI18n;
    const t = (key, vars) => (i18n ? i18n.t(key, vars) : key);
    const list = names => (i18n ? i18n.list(names) : names.join(', '));
    const short = o => o.shortName || o.name;
    const set = (id, text) => { const el = document.getElementById(id); if (el) el.textContent = text; };
    if (!ops.length) return;
    const names = ops.map(short);
    const shown = names.length > 6 ? [...names.slice(0, 5), t('feat.lines.more', { n: names.length - 5 })] : names;
    set('feat-lines-title', t('feat.lines.title', { n: this.catalogLineTotal(ops) }));
    set('feat-lines-desc', t('feat.lines.desc', { n: ops.length, ops: list(shown) }));
    const of = kind => ops.filter(o => (o.realtime || (o.id === 'mataro' ? 'gps' : '')) === kind).map(short);
    const parts = [];
    for (const kind of ['gps', 'positions', 'estimated', 'predicted']) {
      const k = of(kind);
      if (k.length) parts.push(t(`feat.rt.${kind}`, { ops: list(k) }));
    }
    set('feat-rt-title', t('feat.rt.title'));
    set('feat-rt-desc', parts.join('. ') + (parts.length ? '.' : ''));
    const ttOnly = of('timetable');
    set('feat-tt-title', t('feat.tt.title'));
    set('feat-tt-desc', t('feat.tt.desc') + (ttOnly.length ? ' ' + t('feat.tt.only', { ops: list(ttOnly) }) : ''));
    set('feat-alerts-title', t('feat.alerts.title'));
    set('feat-alerts-desc', t('feat.alerts.desc'));
  }

  /** Runs whenever the catalog changes: line colours and the landing filter dock. */
  applyCatalog() {
    this._rebuildCatalogCaches();
    this.invalidateNetworkMapFilterCatalog();
    this.renderLandingHeader();
    window.TransitUtils?.applyLineColors?.(this.catalogAllLines || this.availableLines || []);
    this.networkMap?.setTrainCatalog?.(this.catalogAllLines || []);
    this.renderLandingFilterTabs();
    this.renderPickerFilterTabs();
    this.loadNetworkRailRoutes();
    const filterMenu = typeof document !== 'undefined' ? document.getElementById('network-map-filter-menu') : null;
    if (filterMenu && !filterMenu.hidden) {
      this.renderNetworkMapFilterBody();
    }
  }

  /**
   * Draws the train lines' paths on the network map, once per page: they
   * only change when a timetable is re-imported. An empty answer (timetables
   * still loading at server start) is tried again on the next catalog.
   */
  async loadNetworkRailRoutes() {
    if (!this.networkMap || this._railRoutesLoaded || this._railRoutesLoading) return;
    this._railRoutesLoading = true;
    try {
      const res = await fetch('/api/network/rail-routes?enc=1', { headers: { Accept: 'application/json' } });
      const json = res.ok ? await res.json() : null;
      if (json?.success && Array.isArray(json.lines) && json.lines.length) {
        this.networkMap?.setRailRoutes?.(json.lines);
        this._railRoutesLoaded = true;
      }
    } catch {
      // Cosmetic: the map works without the paths.
    } finally {
      this._railRoutesLoading = false;
    }
  }

  landingFilterOpKey(filter) {
    const f = String(filter || 'all');
    if (f === 'all' || f.startsWith('mode:') || f.startsWith('op:')) return f;
    const i = f.indexOf(':');
    return i > 0 ? `op:${f.slice(0, i)}` : 'op:mataro';
  }

  renderLandingOpLinePillsHtml(lineItems) {
    const t = (k, v, fb) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : fb);
    const pill = i => {
      const on = i.value === this.landingFilter;
      return `<button type="button" class="pill${on ? ' is-active' : ''}" aria-pressed="${on}" data-filter="${this.esc(i.value)}" title="${this.esc(i.line?.name || i.label)}">${this.esc(i.label)}</button>`;
    };
    const q = (this.landingOpLineQuery || '').trim().toLowerCase();
    const filtered = q
      ? lineItems.filter(i => i.label.toLowerCase().includes(q) || String(i.line?.name || '').toLowerCase().includes(q))
      : lineItems;
    if (filtered.length === 0) {
      return `<span class="landing-op-empty">${this.esc(t('filter.noMatchingLines', null, 'Cap línia trobada'))}</span>`;
    }
    const COLLAPSE_MAX = 24;
    const expanded = Boolean(this.landingOpLinesExpanded) || Boolean(q) || filtered.length <= COLLAPSE_MAX;
    let shown = expanded ? filtered : filtered.slice(0, COLLAPSE_MAX);
    if (!expanded && this.landingFilter && !shown.some(i => i.value === this.landingFilter)) {
      const activeItem = filtered.find(i => i.value === this.landingFilter);
      if (activeItem) shown = [activeItem, ...shown.filter(x => x !== activeItem).slice(0, COLLAPSE_MAX - 1)];
    }
    let html = shown.map(pill).join('');
    if (!q && filtered.length > COLLAPSE_MAX) {
      const remaining = filtered.length - shown.length;
      const label = expanded
        ? t('filter.showFewerLines', null, 'Mostra menys')
        : t('filter.showAllLines', { n: remaining }, `+${remaining} més`);
      html += `<button type="button" class="pill landing-op-more-btn" data-op-lines-toggle="1">${this.esc(label)}</button>`;
    }
    return html;
  }

  updateLandingOpLinePills() {
    const host = document.querySelector('#landing-filter-tabs .landing-op-subdock-pills');
    if (!host || !Array.isArray(this._landingOpLineItems)) return;
    host.innerHTML = this.renderLandingOpLinePillsHtml(this._landingOpLineItems);
  }

  /**
   * The landing filter (a SegmentedControl) built from the catalog: "all",
   * then one pill per operator when there are several, or one per line while
   * there is a single operator. It filters the network map.
   */
  syncLandingOpRowOverflow(dock = document.getElementById('landing-filter-tabs')) {
    if (!dock) return;
    const wrap = dock.querySelector?.('.landing-op-row-wrap');
    const row = wrap?.querySelector?.('.landing-op-row');
    if (!wrap || !row) return;
    const pills = typeof row.querySelectorAll === 'function' ? Array.from(row.querySelectorAll('.pill')) : [];
    if (!pills.length) return;

    const clearPill = (pill) => {
      pill.inert = false;
      pill.removeAttribute?.('tabindex');
      pill.removeAttribute?.('aria-hidden');
      pill.classList?.remove?.('is-clipped');
    };

    const isCollapsedWithToggle = Boolean(
      wrap.classList?.contains?.('has-toggle') && !wrap.classList?.contains?.('is-expanded')
    );
    if (!isCollapsedWithToggle || typeof row.getBoundingClientRect !== 'function') {
      pills.forEach(clearPill);
      return;
    }

    const rowRect = row.getBoundingClientRect();
    if (!rowRect || !(rowRect.width > 0)) {
      pills.forEach(clearPill);
      return;
    }

    const activeEl = document.activeElement;
    let clippedActivePill = false;
    for (const pill of pills) {
      const rect = typeof pill.getBoundingClientRect === 'function' ? pill.getBoundingClientRect() : null;
      const isOverflowing = Boolean(rect && rect.width > 0 && rect.right > rowRect.right + 1);
      if (isOverflowing) {
        if (activeEl && (activeEl === pill || pill.contains?.(activeEl))) {
          clippedActivePill = true;
        }
        pill.inert = true;
        pill.setAttribute?.('tabindex', '-1');
        pill.setAttribute?.('aria-hidden', 'true');
        pill.classList?.add?.('is-clipped');
      } else {
        clearPill(pill);
      }
    }

    if (clippedActivePill) {
      const toggleBtn = dock.querySelector?.('[data-op-row-toggle]');
      if (toggleBtn && typeof toggleBtn.focus === 'function') {
        try {
          toggleBtn.focus({ preventScroll: true });
        } catch {
          try { toggleBtn.focus(); } catch { /* ignore focus errors */ }
        }
      }
    }
  }

  renderLandingFilterTabs({ focusToggle = false } = {}) {
    const dock = document.getElementById('landing-filter-tabs');
    if (!dock) return;
    const activeEl = document.activeElement;
    const activeInsideDock = Boolean(
      activeEl && typeof dock.contains === 'function' && dock.contains(activeEl)
    );
    const hadRowToggleFocus = Boolean(
      activeInsideDock && (
        activeEl.getAttribute?.('data-op-row-toggle') !== null
        || activeEl.closest?.('[data-op-row-toggle]')
      )
    );
    const hadLinesToggleFocus = Boolean(
      activeInsideDock && !hadRowToggleFocus && (
        activeEl.getAttribute?.('data-op-lines-toggle') !== null
        || activeEl.closest?.('[data-op-lines-toggle]')
      )
    );
    const activeFilterEl = activeInsideDock && !hadRowToggleFocus && !hadLinesToggleFocus
      ? (activeEl.getAttribute?.('data-filter') !== null ? activeEl : activeEl.closest?.('[data-filter]'))
      : null;
    const prevFilterValue = activeFilterEl?.getAttribute?.('data-filter') ?? null;
    const t = (k, v, fb) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : fb);
    const lines = this.pickerLines();
    const ops = this.catalogOperators().filter(o => lines.some(l => (l.agencyId || 'mataro') === o.id));
    const value = l => String(l.lineRef || l.id);
    const modeOf = l => l.mode || (l.agencyId === 'renfe_rodalies' || l.agencyId === 'fgc' ? 'rail' : 'bus');
    const items = [{ value: 'all', label: t('filter.allLines', { n: lines.length }, `Totes les línies (${lines.length})`) }];
    const modeDefs = [
      { id: 'rail', label: t('filter.modeRail', null, '🚆 Tren') },
      { id: 'metro', label: t('filter.modeMetro', null, '🚇 Metro') },
      { id: 'tram', label: t('filter.modeTram', null, '🚊 Tramvia') },
      { id: 'bus', label: t('filter.modeBus', null, '🚌 Bus') }
    ];
    for (const m of modeDefs) {
      if (lines.some(l => modeOf(l) === m.id)) {
        items.push({ value: `mode:${m.id}`, label: m.label });
      }
    }
    let lineItems = [];
    if (ops.length > 1) {
      ops.forEach(o => items.push({ value: `op:${o.id}`, label: o.shortName || o.name }));
      // The operator or mode picked (directly or through one of its lines) shows its lines too.
      const f = this.landingFilter || 'all';
      if (f.startsWith('mode:')) {
        const pickedMode = f.slice(5);
        if (pickedMode !== 'bus') {
          lineItems = lines.filter(l => modeOf(l) === pickedMode).map(l => ({ value: value(l), label: l.code || String(l.id), line: l }));
        }
      } else {
        const picked = f.startsWith('op:') ? f.slice(3)
          : (lines.find(l => value(l) === f)?.agencyId || (lines.some(l => value(l) === f) ? 'mataro' : null));
        if (picked) lineItems = lines.filter(l => (l.agencyId || 'mataro') === picked).map(l => ({ value: value(l), label: l.code || String(l.id), line: l }));
      }
    } else {
      lineItems = lines.map(l => ({ value: value(l), label: l.code || String(l.id), line: l }));
    }
    lineItems.sort((a, b) => a.label.localeCompare(b.label, undefined, { numeric: true, sensitivity: 'base' }));
    this._landingOpLineItems = lineItems;
    const all = [...items, ...lineItems];
    if (!all.some(i => i.value === this.landingFilter)) this.landingFilter = 'all';
    const pill = i => {
      const on = i.value === this.landingFilter;
      return `<button type="button" class="pill${on ? ' is-active' : ''}" aria-pressed="${on}" data-filter="${this.esc(i.value)}">${this.esc(i.label)}</button>`;
    };
    const showSearch = lineItems.length > 24;
    const subDock = lineItems.length
      ? `<div class="landing-op-subdock${this.landingOpLinesExpanded ? ' is-expanded' : ''}">` +
          (showSearch
            ? `<div class="landing-op-subdock-bar"><input type="search" class="landing-op-filter-input" data-op-line-filter="1" value="${this.esc(this.landingOpLineQuery || '')}" placeholder="${this.esc(t('filter.searchLines', { n: lineItems.length }, `Filtrar línies (${lineItems.length})…`))}" aria-label="${this.esc(t('filter.searchLines', { n: lineItems.length }, `Filtrar línies (${lineItems.length})…`))}"></div>`
            : '') +
          `<div class="landing-op-subdock-pills">${this.renderLandingOpLinePillsHtml(lineItems)}</div>` +
        '</div>'
      : '';
    const opRowExpanded = Boolean(this.landingOpRowExpanded);
    const hasRowToggle = items.length > 6;
    const expandLabel = opRowExpanded
      ? t('filter.lessOperators', null, 'Mostra menys operadors')
      : t('filter.moreOperators', null, 'Mostra tots els operadors');
    const rowToggleHtml = hasRowToggle
      ? `<button type="button" class="pill landing-op-row-toggle" data-op-row-toggle="1" aria-expanded="${opRowExpanded}" aria-label="${this.esc(expandLabel)}" title="${this.esc(expandLabel)}"><svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9"/></svg></button>`
      : '';
    dock.innerHTML = `<div class="landing-op-row-wrap${opRowExpanded ? ' is-expanded' : ''}${hasRowToggle ? ' has-toggle' : ''}"><div class="landing-op-row">${items.map(pill).join('')}</div>${rowToggleHtml}</div>${subDock}`;
    const overlayOpen = Boolean(hasRowToggle && opRowExpanded);
    dock.classList?.toggle?.('is-op-expanded', overlayOpen);
    document.querySelector?.('.landing-hero-card')?.classList?.toggle?.('is-op-expanded', overlayOpen);
    this.syncLandingOpRowOverflow(dock);

    const focusEl = (el) => {
      if (!el || typeof el.focus !== 'function') return;
      try {
        el.focus({ preventScroll: true });
      } catch {
        try { el.focus(); } catch { /* ignore focus errors */ }
      }
    };
    if (focusToggle || hadRowToggleFocus) {
      focusEl(dock.querySelector?.('[data-op-row-toggle]'));
    } else if (hadLinesToggleFocus) {
      focusEl(dock.querySelector?.('[data-op-lines-toggle]'));
    } else if (prevFilterValue !== null) {
      const pills = typeof dock.querySelectorAll === 'function' ? Array.from(dock.querySelectorAll('[data-filter]')) : [];
      const matchingPill = pills.find((el) => el.getAttribute?.('data-filter') === prevFilterValue);
      if (matchingPill && !matchingPill.inert && !matchingPill.classList?.contains?.('is-clipped')) {
        focusEl(matchingPill);
      } else {
        focusEl(dock.querySelector?.('[data-op-row-toggle]'));
      }
    }

    if (!this._opRowOutsideBound && typeof document.addEventListener === 'function') {
      this._opRowOutsideBound = true;
      window.TransitUtils?.OverlayCoordinator?.register?.('landing-op-row', {
        isOpen: () => Boolean(this.landingOpRowExpanded),
        close: () => {
          if (!this.landingOpRowExpanded) return;
          this.landingOpRowExpanded = false;
          this.renderLandingFilterTabs();
        }
      });
      document.addEventListener('click', (ev) => {
        if (!this.landingOpRowExpanded) return;
        const filterEl = document.getElementById('landing-filter-tabs');
        if (filterEl && typeof filterEl.contains === 'function' && !filterEl.contains(ev.target)) {
          this.landingOpRowExpanded = false;
          this.renderLandingFilterTabs();
        }
      });
      document.addEventListener('keydown', (ev) => {
        if (ev.key === 'Escape' && this.landingOpRowExpanded) {
          if (ev.defaultPrevented || window.TransitUtils?.ModalFocus?.isOpen?.()) return;
          ev.preventDefault?.();
          if (typeof ev.stopPropagation === 'function') ev.stopPropagation();
          this.landingOpRowExpanded = false;
          this.renderLandingFilterTabs({ focusToggle: true });
        }
      });
    }
    if (!this._opRowResizeBound && typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
      this._opRowResizeBound = true;
      window.addEventListener('resize', () => {
        this.syncLandingOpRowOverflow();
      });
    }
  }

  /** The line picker's filter dock, built like the landing one. */
  renderPickerFilterTabs() {
    const dock = document.getElementById('line-picker-filter-tabs');
    if (!dock) return;
    const lines = this.pickerLines();
    const ops = this.catalogOperators().filter(o => lines.some(l => (l.agencyId || 'mataro') === o.id));
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const items = [{ value: 'all', label: t('picker.allLines') }];
    if (ops.length > 1) ops.forEach(o => items.push({ value: `op:${o.id}`, label: o.name }));
    else lines.forEach(l => items.push({ value: String(l.id), label: l.code || String(l.id) }));
    if (!items.some(i => i.value === (this.linePickerFilter || 'all'))) this.linePickerFilter = 'all';
    const current = this.linePickerFilter || 'all';
    dock.innerHTML = items.map(i => {
      const on = i.value === current;
      return `<button type="button" class="pill${on ? ' is-active' : ''}" aria-pressed="${on}" data-city="${this.esc(i.value)}">${this.esc(i.label)}</button>`;
    }).join('');
  }

  cancelLandingSearch() {
    clearTimeout(this.landingSearchDebounceTimer);
    this.landingSearchDebounceTimer = null;
    clearTimeout(this.landingCatalogDebounceTimer);
    this.landingCatalogDebounceTimer = null;
    if (this._landingSearchAbort) {
      this._landingSearchAbort.abort();
      this._landingSearchAbort = null;
    }
  }

  cancelGlobalSearch() {
    clearTimeout(this.searchDebounceTimer);
    this.searchDebounceTimer = null;
    if (this._globalSearchAbort) {
      this._globalSearchAbort.abort();
      this._globalSearchAbort = null;
    }
  }

  getLandingStopResultsKey(results) {
    if (!Array.isArray(results)) return '';
    let stops = results.filter(r => !r.isLine && (r.type === 'stop' || r.stopId));
    if (!this.showTrainsInUI) {
      stops = stops.filter(r => !(r.isTrain || r.mode === 'rail'));
    }
    return stops.map(s => `${s.stopId || s.code || ''}:${s.lineId || ''}:${s.stopName || s.name || ''}`).join('|');
  }

  _buildLineSearchMatcher(rawQuery) {
    const q = this._foldSearchText((rawQuery || '').trim());
    const qCompact = q.replace(/[^a-z0-9]/g, '');
    const index = this._lineSearchIndex;
    const matches = (l) => {
      if (!q) return true;
      let keys = index && l && typeof l === 'object' ? index.get(l) : null;
      if (!keys) {
        keys = this._computeLineSearchKeys(l);
      }
      return keys.code.includes(q)
        || (qCompact && keys.codeCompact.includes(qCompact))
        || keys.name.includes(q)
        || keys.agency.includes(q)
        || ('linia ' + keys.code).includes(q);
    };
    return { q, matches };
  }

  renderLandingLines() {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);

    const container = document.getElementById('landing-lines-container');
    if (!container) return;

    // NOTE: the L1…L8 filter tabs deliberately do NOT narrow this list. They
    // drive the network map (applyLandingFilterToNetworkMap); the card grid is
    // the full catalogue: Mataró's lines and every train line the line view
    // can open (pickerLines), grouped by operator.
    const { q, matches: filterFn } = this._buildLineSearchMatcher(this.landingSearch);

    const linesToRender = this.pickerLines().filter(filterFn);
    // Renfe's route names keep their file's padding ("Molins de Rei -Maçanet").
    const lineName = (l) => (l.lineRef ? String(l.name || '').replace(/\s+-\s*|\s*-\s+/g, ' – ') : l.name);
    const GROUP_PREVIEW = 8; // lines shown per operator before "show all"

    let stopsToRender = [];
    if (q && Array.isArray(this.landingSearchResults)) {
      stopsToRender = this.landingSearchResults.filter(r => !r.isLine && (r.type === 'stop' || r.stopId));
      if (!this.showTrainsInUI) {
        stopsToRender = stopsToRender.filter(r => !(r.isTrain || r.mode === 'rail'));
      }
    }

    if (linesToRender.length === 0 && stopsToRender.length === 0) {
      container.innerHTML = `
        <div class="empty-state">
          <div class="empty-state-title">${this.esc(t('landing.noResults'))}</div>
          <div class="empty-state-text">${this.esc(t('landing.noResultsHint', { q: this.landingSearch }))}</div>
        </div>
      `;
      return;
    }

    let html = '';
    // One group per operator, in catalog order.
    for (const { op, lines } of this.linesByOperator(linesToRender)) {
      // A long operator (Rodalies, FGC) shows its first lines and a button,
      // unless the visitor expanded it or entered a 2+ character search.
      const groupId = `op:${op.id}`;
      const collapsed = q.length < 2 && lines.length > GROUP_PREVIEW && !this.expandedGroups.has(groupId);
      const shown = collapsed ? lines.slice(0, GROUP_PREVIEW) : lines;
      html += `
        <div class="landing-group-section">
          <div class="landing-group-header">
            <h2>${this.esc(op.name)}</h2>
            <span class="landing-group-badge">${this.esc(t(lines.length === 1 ? 'landing.linesOne' : 'landing.linesMany', { n: lines.length }))}</span>
          </div>
          <div class="landing-lines-grid">
            ${shown.map(l => {
              // Train lines open by their lineRef ("renfe_rodalies:R1"), as in the line picker.
              const openId = l.lineRef || l.id;
              const isFav = this.isFavoriteLine(openId);
              const favTitle = t(isFav ? 'line.favRemoveTitle' : 'line.favAddTitle');
              const dirCount = l.lineRef ? (l.mode || t('common.train')) : (l.directions ? t('common.directions', { n: l.directions.length }) : t('common.inService'));
              return `
                <div class="landing-line-card" data-line-id="${this.esc(openId)}">
                  <button type="button" class="landing-line-card-main" data-line-id="${this.esc(openId)}" title="${this.esc(t('landing.followLine', { code: l.code }))}">
                    <span class="landing-line-badge"${this.lineAttr(l)}>${this.esc(l.code)}</span>
                    <span class="landing-line-info">
                      <span class="landing-line-title">${this.esc(lineName(l))}</span>
                      <span class="landing-line-operator">
                        <span>${this.esc(l.agency || op.name)}</span>
                        <span>•</span>
                        <span>${this.esc(dirCount)}</span>
                      </span>
                    </span>
                  </button>
                  <button type="button" class="btn-line-card-fav${isFav ? ' is-favorite' : ''}" data-fav-line-id="${this.esc(openId)}" aria-pressed="${isFav}" title="${this.esc(favTitle)}" aria-label="${this.esc(favTitle)}">${isFav ? '★' : '☆'}</button>
                  <span class="landing-line-arrow" aria-hidden="true">
                    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6"/></svg>
                  </span>
                </div>
              `;
            }).join('')}
          </div>
          ${collapsed ? `<button type="button" class="btn btn-secondary btn-sm btn-expand-landing-group" data-group-id="${this.esc(groupId)}">${this.esc(t('landing.showAllLines', { n: lines.length }))}</button>` : ''}
        </div>
      `;
    }

    if (stopsToRender.length > 0) {
      html += `
        <div class="landing-group-section">
          <div class="landing-group-header">
            <h2>${this.esc(t('landing.stopsFound'))}</h2>
            <span class="landing-group-badge">${this.esc(t(stopsToRender.length === 1 ? 'landing.stopsOne' : 'landing.stopsMany', { n: stopsToRender.length }))}</span>
          </div>
          <div class="landing-lines-grid">
            ${stopsToRender.map(s => {
              return `
                <button type="button" class="landing-line-card landing-stop-card" data-stop-id="${this.esc(s.stopId || s.code)}" data-stop-name="${this.esc(s.stopName || s.name)}" data-line-id="${this.esc(s.lineId || '1')}" data-lat="${this.esc(window.TransitUtils.formatCoordAttr(s.lat))}" data-lon="${this.esc(window.TransitUtils.formatCoordAttr(s.lon))}" title="${this.esc(t('landing.seeArrivals', { stop: s.stopName || s.name }))}">
                  <span class="landing-line-badge"${this.lineAttr(this.catalogLine(s.lineId || s.lineCode))}>${this.esc(s.lineCode || 'Bus')}</span>
                  <span class="landing-line-info">
                    <span class="landing-line-title">${this.esc(s.stopName || s.name)}</span>
                    <span class="landing-line-operator">
                      <span>${this.esc(s.zone || 'Mataró Urbà')}${s.code && !s.isTrain ? ` • ${this.esc(t('landing.codeLabel', { code: s.code }))}` : ''}</span>
                      ${s.directionText ? `<span>• ${this.esc(s.directionText)}</span>` : ''}
                    </span>
                  </span>
                  <span class="landing-line-arrow" aria-hidden="true">
                    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6"/></svg>
                  </span>
                </button>
              `;
            }).join('')}
          </div>
        </div>
      `;
    }

    container.innerHTML = html;
  }
  syncLandingLineFavButtons() {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    for (const btn of document.querySelectorAll('#landing-lines-container .btn-line-card-fav[data-fav-line-id]')) {
      const id = btn.getAttribute('data-fav-line-id');
      const isFav = this.isFavoriteLine(id);
      const label = t(isFav ? 'line.favRemoveTitle' : 'line.favAddTitle');
      btn.classList.toggle('is-favorite', isFav);
      btn.setAttribute('aria-pressed', String(isFav));
      btn.setAttribute('title', label);
      btn.setAttribute('aria-label', label);
      btn.textContent = isFav ? '★' : '☆';
    }
  }

  updateActiveLineFavButton() {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const btn = document.getElementById('btn-active-line-fav');
    const icon = document.getElementById('active-line-star-icon');
    const label = document.getElementById('active-line-star-label');
    if (!btn) return;
    const isFav = this.isFavoriteLine(this.activeLineId);
    const tip = t(isFav ? 'line.favRemoveTitle' : 'line.favAddTitle');
    btn.classList.toggle('is-favorite', isFav);
    btn.setAttribute('aria-pressed', String(isFav));
    btn.setAttribute('title', tip);
    btn.setAttribute('aria-label', tip);
    if (icon) icon.textContent = isFav ? '★' : '☆';
    if (label) label.textContent = t('fav.label');
  }

  renderLandingFavoriteLines() {
    const section = document.getElementById('landing-favorite-lines-section');
    const grid = document.getElementById('landing-favorite-lines-grid');
    const badge = document.getElementById('fav-lines-count-badge');
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    if (!section || !grid) return;

    if (!this.favoriteLines || this.favoriteLines.length === 0) {
      section.hidden = true;
      grid.innerHTML = '';
      if (badge) badge.textContent = t('landing.favLinesCountZero');
      return;
    }

    section.hidden = false;
    if (badge) {
      badge.textContent = t(this.favoriteLines.length === 1 ? 'landing.linesOne' : 'landing.linesMany', { n: this.favoriteLines.length });
    }

    grid.innerHTML = this.favoriteLines.map(fav => {
      const liveMeta = this.catalogLine?.(fav.id) || this.railCatalogLine?.(fav.id) || fav;
      const openId = liveMeta.lineRef || fav.id;
      const code = liveMeta.code || fav.code || fav.id;
      const name = liveMeta.name || fav.name || code;
      const agency = liveMeta.agency || fav.agency || '';
      const sub = liveMeta.mode || (liveMeta.directions ? t('common.directions', { n: liveMeta.directions.length }) : '');
      return `
        <div class="landing-line-card landing-fav-line-card" data-line-id="${this.esc(openId)}">
          <button type="button" class="landing-line-card-main" data-line-id="${this.esc(openId)}" title="${this.esc(t('landing.followLine', { code }))}">
            <span class="landing-line-badge"${this.lineAttr(liveMeta)}>${this.esc(code)}</span>
            <span class="landing-line-info">
              <span class="landing-line-title">${this.esc(name)}</span>
              <span class="landing-line-operator">
                ${agency ? `<span>${this.esc(agency)}</span>` : ''}
                ${agency && sub ? '<span>•</span>' : ''}
                ${sub ? `<span>${this.esc(sub)}</span>` : ''}
              </span>
            </span>
          </button>
          <button type="button" class="btn-fav-remove btn-fav-line-remove" data-fav-line-id="${this.esc(fav.id)}" title="${this.esc(t('landing.favRemove'))}" aria-label="${this.esc(t('landing.favRemove'))}">&times;</button>
          <span class="landing-line-arrow" aria-hidden="true">
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6"/></svg>
          </span>
        </div>
      `;
    }).join('');
  }

  renderLandingFavorites({ reuseCache = false, fetchMissing = false } = {}) {
    const section = document.getElementById('landing-favorites-section');
    const grid = document.getElementById('landing-favorites-grid');
    const badge = document.getElementById('fav-stops-count-badge');
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    if (!section || !grid) return;

    if (!this.favoriteStops || this.favoriteStops.length === 0) {
      if (this._favArrivalsCache) this._favArrivalsCache.clear();
      this.cancelFavArrivalBatchRequests();
      if (this._favArrivalReqs) {
        for (const req of this._favArrivalReqs.values()) req.cancel();
        this._favArrivalReqs.clear();
      }
      if (this._favArrivalSeqs) this._favArrivalSeqs.clear();
      section.style.display = 'none';
      return;
    }

    const activeFavIds = new Set(this.favoriteStops.map(s => String(s.id)));
    if (this._favArrivalsCache) {
      for (const cachedId of this._favArrivalsCache.keys()) {
        if (!activeFavIds.has(cachedId)) this._favArrivalsCache.delete(cachedId);
      }
    }
    if (this._favArrivalReqs) {
      for (const [stopKey, req] of this._favArrivalReqs.entries()) {
        if (!activeFavIds.has(stopKey)) {
          req.cancel();
          this._favArrivalReqs.delete(stopKey);
          this._favArrivalSeqs?.delete(stopKey);
        }
      }
    }

    section.style.display = 'block';
    if (badge) badge.textContent = t(this.favoriteStops.length === 1 ? 'landing.stopsOne' : 'landing.stopsMany', { n: this.favoriteStops.length });

    grid.innerHTML = this.favoriteStops.map(stop => {
      const linePills = (stop.lines && stop.lines.length > 0)
        ? stop.lines.map(l => {
          const rawId = String((typeof l === 'object' && l !== null) ? (l.id || l.code || '') : (l ?? ''));
          const meta = this.catalogLine?.(rawId) || this.railCatalogLine?.(rawId) || (typeof l === 'object' ? l : null);
          const rawCode = (meta?.code || (typeof l === 'object' ? l?.code : '') || rawId);
          const displayCode = String(rawCode).includes(':') ? String(rawCode).split(':').pop() : String(rawCode);
          return `<span class="line-badge landing-fav-line-badge"${this.lineAttr(meta || { id: rawId })}>${this.esc(displayCode)}</span>`;
        }).join('')
        : '<span class="line-badge landing-fav-line-badge">L1..L8</span>';

      return `
        <div class="landing-fav-card" data-stop-id="${this.esc(stop.id)}" data-stop-name="${this.esc(stop.name)}">
          <div class="landing-fav-card-header">
            <button type="button" class="landing-fav-card-main" data-stop-id="${this.esc(stop.id)}" data-stop-name="${this.esc(stop.name)}">
              <span class="landing-fav-title">${this.esc(stop.name)}</span>
              <span class="landing-fav-code">${this.esc(t('landing.favCode', { code: stop.code || stop.id }))}</span>
            </button>
            <button type="button" class="btn-fav-remove" data-stop-id="${this.esc(stop.id)}" title="${this.esc(t('landing.favRemove'))}" aria-label="${this.esc(t('landing.favRemove'))}">&times;</button>
          </div>
          <div class="landing-fav-lines">${linePills}</div>
          <div class="landing-fav-arrivals" id="fav-arrivals-${this.esc(stop.id)}">
            <div style="font-size:0.75rem; color:var(--text-muted); display:flex; align-items:center; gap:4px;">
              <span class="loading-spinner-inline" style="width:10px;height:10px;border-width:1.5px;"></span> ${this.esc(t('landing.favLoading'))}
            </div>
          </div>
        </div>
      `;
    }).join('');

    if (reuseCache) {
      const missingIds = [];
      for (const stop of this.favoriteStops) {
        const stopId = String(stop.id);
        const cached = this._favArrivalsCache?.get(stopId);
        if (cached) {
          this.renderFavArrivals(stop.id, cached);
        } else {
          missingIds.push(stopId);
        }
      }
      if (fetchMissing && missingIds.length > 0) {
        this.fetchAndRenderFavArrivalsBatch(missingIds);
      } else if (missingIds.length === 0) {
        this.cancelFavArrivalBatchRequests();
      }
    } else {
      this.fetchAndRenderFavArrivalsBatch(this.favoriteStops.map(stop => stop.id));
    }
  }

  renderFavArrivals(stopId, cached) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const el = document.getElementById(`fav-arrivals-${stopId}`);
    if (!el || !cached) return;

    if (cached.status === 'error') {
      el.innerHTML = `<div style="font-size:0.75rem; color:var(--text-muted);">${this.esc(t('fav.fallback'))}</div>`;
      return;
    }

    const deps = cached.departures || [];
    if (deps.length === 0) {
      el.innerHTML = `<div style="font-size:0.75rem; color:var(--text-muted);">${this.esc(t('fav.none'))}</div>`;
      return;
    }

    const topDeps = deps.slice(0, 2);
    el.innerHTML = topDeps.map(d => {
      const lineCode = d.lineId ? `L${String(d.lineId).replace(/^L/i, '')}` : 'Bus';
      const lineObj = this.availableLines?.find(l => String(l.id) === String(d.lineId) || String(l.code) === lineCode);
      const lineColor = lineObj?.color || d.lineColor || '#0ea5e9';
      const contrastColor = this.getContrastColor(lineColor);

      const minsAway = d.minutesAway !== undefined && d.minutesAway !== null ? d.minutesAway : null;
      const minsText = minsAway !== null
        ? (minsAway <= 0 ? t('common.now') : (minsAway === 1 ? '1 min' : `${minsAway} min`))
        : (d.departureTime || '--:--');

      // Clean delay badge without duplicated emojis or wrapping
      let delayBadge = '';
      if (d.isRealTime) {
        const rawText = String(d.delayBadgeText || '').replace(/^[🟢⏱️⚠️]\s*/, '').trim();
        if (rawText.toLowerCase().includes('regulaci') || (d.delayBadgeText && d.delayBadgeText.includes('⏱️'))) {
          delayBadge = `<span class="fav-status-badge status-regulation">${this.esc(t('fav.regulation'))}</span>`;
        } else if (rawText.toLowerCase().includes('retard') || (d.delayMinutes && d.delayMinutes > 3)) {
          delayBadge = `<span class="fav-status-badge status-delay">+${d.delayMinutes || 4}m</span>`;
        } else if (d.delayMinutes && d.delayMinutes > 0) {
          delayBadge = `<span class="fav-status-badge status-ontime">+${d.delayMinutes}m</span>`;
        } else {
          delayBadge = `<span class="fav-status-badge status-ontime">${this.esc(t('dep.onTime'))}</span>`;
        }
      } else {
        delayBadge = `<span class="fav-status-badge status-scheduled">${this.esc(t('fav.scheduled'))}</span>`;
      }

      const cleanDest = (d.destination || t('common.destination')).replace(/^Cap a\s+/i, '').trim();

      return `
        <div class="landing-fav-arrival-pill">
          <div class="fav-arrival-route">
            <span class="fav-line-chip" style="background:${this.esc(lineColor)}; color:${contrastColor};">${this.esc(lineCode)}</span>
            <span class="fav-dest-text" title="${this.esc(cleanDest)}">${this.esc(cleanDest)}</span>
          </div>
          ${delayBadge}
          <span class="fav-countdown-badge ${minsAway !== null && minsAway <= 1 ? 'countdown-now' : ''}">${this.esc(minsText)}</span>
        </div>
      `;
    }).join('');
  }

  cancelFavArrivalBatchRequests() {
    this._favArrivalBatchSeq = (this._favArrivalBatchSeq || 0) + 1;
    if (this._favArrivalBatchReqs) {
      for (const req of this._favArrivalBatchReqs.values()) req.cancel();
      this._favArrivalBatchReqs.clear();
    }
  }

  async fetchAndRenderFavArrivalsBatch(stopIds, { cancelExisting = true } = {}) {
    const uniqueIds = [];
    const seen = new Set();
    for (const rawId of stopIds || []) {
      const id = String(rawId ?? '').trim();
      if (!id || seen.has(id)) continue;
      if (!document.getElementById(`fav-arrivals-${id}`)) continue;
      seen.add(id);
      uniqueIds.push(id);
    }

    if (cancelExisting) {
      this.cancelFavArrivalBatchRequests();
    } else {
      this._favArrivalBatchSeq = (this._favArrivalBatchSeq || 0) + 1;
    }

    if (uniqueIds.length === 0) return;

    if (!this._favArrivalsCache) this._favArrivalsCache = new Map();
    this._favArrivalBatchReqs ||= new Map();

    const batchSeq = this._favArrivalBatchSeq;
    const batchSize = 50;
    const chunks = [];
    for (let i = 0; i < uniqueIds.length; i += batchSize) {
      chunks.push(uniqueIds.slice(i, i + batchSize));
    }

    await Promise.all(chunks.map(async (chunk, chunkIdx) => {
      const reqKey = `${batchSeq}:${chunkIdx}`;
      const req = this._createRequest();
      this._favArrivalBatchReqs.set(reqKey, req);
      try {
        const res = await req.json(`/api/mataro/stops/departures?stopIds=${encodeURIComponent(chunk.join(','))}`);
        if (this._favArrivalBatchSeq !== batchSeq) return;
        const activeFavIds = new Set((this.favoriteStops || []).map(s => String(s.id)));
        const batchData = res?.data && typeof res.data === 'object' ? res.data : {};
        for (const stopId of chunk) {
          if (!activeFavIds.has(stopId)) continue;
          const stopData = batchData[stopId];
          const entry = (!stopData || stopData.error)
            ? { status: 'error', departures: [] }
            : { status: 'ok', departures: stopData.departures || [] };
          this._favArrivalsCache.set(stopId, entry);
          this.renderFavArrivals(stopId, entry);
        }
      } catch (err) {
        if (err?.name === 'AbortError') return;
        if (this._favArrivalBatchSeq !== batchSeq) return;
        const activeFavIds = new Set((this.favoriteStops || []).map(s => String(s.id)));
        for (const stopId of chunk) {
          if (!activeFavIds.has(stopId)) continue;
          const entry = { status: 'error', departures: [] };
          this._favArrivalsCache.set(stopId, entry);
          this.renderFavArrivals(stopId, entry);
        }
      } finally {
        if (this._favArrivalBatchReqs?.get(reqKey) === req) {
          this._favArrivalBatchReqs.delete(reqKey);
        }
      }
    }));
  }

  async fetchAndRenderFavArrivals(stopId) {
    const key = String(stopId);
    if (!document.getElementById(`fav-arrivals-${key}`)) return;
    if (!this._favArrivalsCache) this._favArrivalsCache = new Map();

    this._favArrivalReqs ||= new Map();
    this._favArrivalSeqs ||= new Map();
    let req = this._favArrivalReqs.get(key);
    if (!req) {
      req = this._createRequest();
      this._favArrivalReqs.set(key, req);
    }
    const reqSeq = (this._favArrivalSeqs.get(key) || 0) + 1;
    this._favArrivalSeqs.set(key, reqSeq);

    try {
      const res = await req.json(`/api/mataro/stop/${encodeURIComponent(stopId)}/departures`);
      if (this._favArrivalSeqs.get(key) !== reqSeq) return;
      const deps = res?.data?.departures || [];
      const entry = { status: 'ok', departures: deps };
      this._favArrivalsCache.set(key, entry);
      this.renderFavArrivals(stopId, entry);
    } catch (err) {
      if (err?.name === 'AbortError') return;
      if (this._favArrivalSeqs.get(key) !== reqSeq) return;
      const entry = { status: 'error', departures: [] };
      this._favArrivalsCache.set(key, entry);
      this.renderFavArrivals(stopId, entry);
    }
  }

  handleNearbyStopsRequest(...args) { return window.TransitStopFeatures.handleNearbyStopsRequest.apply(this, args); }

  openZonePicker(...args) { return window.TransitStopFeatures.openZonePicker.apply(this, args); }

  closeZonePicker(...args) { return window.TransitStopFeatures.closeZonePicker.apply(this, args); }

  loadNearbyStops(...args) { return window.TransitStopFeatures.loadNearbyStops.apply(this, args); }

  resolveBusForDeparture(dep, stopSeq = null, stopId = null, depIndex = 0) {
    const buses = this.activeLineData?.activeBuses || [];
    if (buses.length === 0 || !dep) return null;

    // A departure can only be linked to a physical bus if it has active telemetry
    const isLive = Boolean(dep.isRealTime || dep.isEstimated || dep.vehicleId || dep.tripId || dep.busCoords);
    if (!isLive) return null;

    // Resolve stop sequence from stops array if not given
    if (stopSeq === null && stopId && this.activeLineData?.stops) {
      const sIndex = this.activeLineData.stops.findIndex(s => 
        String(s.id) === String(stopId) || 
        String(s.gtfsStopId) === String(stopId) || 
        String(s.code) === String(stopId) ||
        String(s.mouteStopId) === String(stopId)
      );
      if (sIndex !== -1) {
        stopSeq = this.activeLineData.stops[sIndex].seq || (sIndex + 1);
      }
    }

    // 1. If explicit vehicleId / tripId is provided on departure:
    if (dep?.vehicleId || dep?.tripId) {
      const targetId = String(dep.vehicleId || dep.tripId).trim();
      const explicitBus = buses.find(b => this.mapController?.isBusSelected(b, targetId));
      if (explicitBus) {
        return explicitBus;
      }
    }

    // 2. If coordinates are provided, find matching bus
    if (dep?.busCoords?.lat && dep?.busCoords?.lon) {
      const coordBus = buses.find(b => 
        Math.abs(b.lat - dep.busCoords.lat) < 0.001 && 
        Math.abs(b.lon - dep.busCoords.lon) < 0.001
      );
      if (coordBus) {
        return coordBus;
      }
    }

    // 3. Find upstream approaching buses strictly ordered by proximity to target stop
    if (stopSeq !== null) {
      const wantDir = (dep.direction !== undefined && dep.direction !== null && String(dep.direction) !== '') ? String(dep.direction) : null;
      const upstreamBuses = buses.filter(b => {
        if (wantDir && b.direction !== undefined && b.direction !== null && String(b.direction) !== '' && String(b.direction) !== wantDir) {
          return false;
        }
        const bSeq = Number(b.fromSeq || b.currentStopSeq || 0);
        return bSeq > 0 && bSeq <= stopSeq;
      }).sort((a, b) => {
        const aSeq = Number(a.fromSeq || a.currentStopSeq || 0);
        const bSeq = Number(b.fromSeq || b.currentStopSeq || 0);
        return bSeq - aSeq; // Closest upstream bus first
      });

      if (depIndex < upstreamBuses.length) {
        return upstreamBuses[depIndex];
      }
    }

    return null;
  }

  focusBusOnMap(vehicleId, coords = null, stopSeq = null, stopId = null, depIndex = 0) {
    const buses = this.activeLineData?.activeBuses || [];
    let targetBus = null;

    if (this.activeLineData) {
      targetBus = this.resolveBusForDeparture(
        { vehicleId, busCoords: coords }, 
        stopSeq, 
        stopId, 
        depIndex
      );
    }

    if (targetBus) {
      vehicleId = targetBus.vehicleId || targetBus.tripId;
      coords = { lat: targetBus.lat, lon: targetBus.lon };
    } else if (!vehicleId && !coords && buses.length > 0) {
      targetBus = buses[0];
      vehicleId = targetBus.vehicleId || targetBus.tripId;
      coords = { lat: targetBus.lat, lon: targetBus.lon };
    }

    // If stop modal is currently open, close it cleanly before moving the viewport
    const stopModal = document.getElementById('stop-modal-backdrop');
    const modalMgr = window.TransitUtils?.ModalFocusManager;
    if (stopModal && (stopModal.classList.contains('active') || modalMgr?.isOpen?.(stopModal))) {
      this.closeStopModal();
    }

    if (!vehicleId && !coords) {
      if (stopId && this.allStops) {
        const sObj = this.allStops.find(s => String(s.id || s.mouteStopId || s.code) === String(stopId));
        if (sObj?.lat && sObj?.lon) {
          this.mapController?.focusTargetStop(sObj.lat, sObj.lon);
        }
      } else {
        this.mapController?.fitRouteBounds();
      }
      const mapSection = document.getElementById('map-container') || document.querySelector('.explorer-grid');
      if (mapSection) {
        mapSection.scrollIntoView({ behavior: 'smooth', block: 'center' });
      }
      return;
    }
    this.selectedVehicleId = vehicleId;

    // Highlight marker and zoom/pan to it
    this.mapController?.highlightBus(vehicleId, true, coords);
    this.mapController?.openBusPopup(vehicleId);

    // Fetch and render historical GPS breadcrumb trail for this bus
    if (vehicleId) {
      const requestedVehicleId = vehicleId;
      fetch(`/api/vehicle/${encodeURIComponent(vehicleId)}/trail`)
        .then(r => r.json())
        .then(res => {
          // Discard stale trail responses if user switched vehicle or line meanwhile
          if (this.selectedVehicleId !== requestedVehicleId || !this.activeLineId) return;
          if (res.success && res.trail && res.trail.length > 1) {
            const lineColor = this.activeLineData?.color || '#38bdf8';
            this.mapController?.renderVehicleTrail(res.trail, lineColor);
          }
        })
        .catch(() => {});
    }

    // Scroll viewport to map container smoothly
    const mapSection = document.getElementById('map-container') || document.querySelector('.explorer-grid');
    if (mapSection) {
      mapSection.scrollIntoView({ behavior: 'smooth', block: 'center' });
    }

    // Refresh telemetry cockpit selection
    if (this.activeLineData) {
      this.renderTelemetryCockpit(this.activeLineData);
    }
  }

  // ==========================================
  // 2. DATA REFRESH ENGINE (POLYMORPHIC)
  // ==========================================

  _cancelRailStationRequest() {
    this._railStationSeq = (this._railStationSeq || 0) + 1;
    this._railStationReq?.cancel();
  }

  _createRequest() {
    if (typeof window !== 'undefined' && typeof window.TransitRequest === 'function') {
      return new window.TransitRequest();
    }
    let generation = 0;
    let controller = null;
    return {
      get controller() { return controller; },
      cancel() { generation++; controller?.abort(); controller = null; },
      async json(url) {
        this.cancel();
        const gen = generation;
        controller = new AbortController();
        const ctrl = controller;
        try {
          const res = await fetch(url, { signal: ctrl.signal });
          if (gen !== generation) {
            const err = new Error('Obsolete request');
            err.name = 'AbortError';
            throw err;
          }
          if (!res.ok) throw new Error(`HTTP ${res.status}`);
          const body = await res.json();
          if (gen !== generation) {
            const err = new Error('Obsolete request');
            err.name = 'AbortError';
            throw err;
          }
          return body;
        } finally {
          if (controller === ctrl) controller = null;
        }
      },
      dispose() { this.cancel(); }
    };
  }

  async refreshAllData(shouldFitBounds = false, opts = {}) {
    const lId = this.activeLineId;
    const dir = this.activeDirection;
    if (!lId) return;

    const routeKey = `${lId}_${dir}`;
    const savedStopId = this.targetStopsByLine[routeKey] || null;
    const refreshKey = `${lId}|${dir}|${savedStopId ?? ''}`;

    // Background poll ticks skip duplicate work only when an identical
    // line + direction + target stop refresh is already in flight.
    if (opts && opts.background) {
      const hasInFlight = Boolean(this._lineDetailsReq?.controller || this._targetEtaReq?.controller);
      if (hasInFlight && this._inFlightRefreshKey === refreshKey) {
        return;
      }
    }

    this._lineDetailsReq ||= this._createRequest();
    this._targetEtaReq ||= this._createRequest();

    const reqSeq = (this.activeRequestSeq = (this.activeRequestSeq || 0) + 1);
    this._inFlightRefreshKey = refreshKey;

    this.secondsRemaining = this.fleetStreamOk ? this.sseRestRefreshSec : this.pollInterval;
    this.updateCountdownLabel();

    try {
      // 0. Instant Optimistic Render from in-memory cache if available
      const cached = this.lineCache.get(routeKey);
      if (cached && !this.activeLineData) {
        this.activeLineData = cached;
        this.allStops = cached.stops || [];
        this.updateHeaderBrand(cached);
        this.renderLineBanner(cached);
        this.populateSelect('target-stop-select', this.allStops, savedStopId || this.allStops[0]?.id);
      }

      // 1. Kick off Line details and Target ETA in parallel
      const linePromise = this._lineDetailsReq.json(`/api/line/${encodeURIComponent(lId)}?direction=${dir}`);
      const isRail = Boolean(window.TransitUtils?.isRailLineId?.(lId));
      // Rail lines have no stop ETA yet; their panel is built from the live trains.
      let etaPromise;
      if (isRail) {
        this._targetEtaReq.cancel();
        etaPromise = Promise.resolve({ ok: true, data: { success: false } });
      } else {
        const etaUrl = `/api/line/${encodeURIComponent(lId)}/target-eta?direction=${dir}${savedStopId ? `&stopId=${encodeURIComponent(savedStopId)}` : ''}`;
        etaPromise = this._targetEtaReq.json(etaUrl)
          .then(data => ({ ok: true, data }))
          .catch(err => ({ ok: false, err }));
      }

      // 2. Process Line details immediately (<5ms)
      const lineRes = await linePromise;

      // Guard: Discard stale responses if superseded or user navigated elsewhere
      if (reqSeq !== this.activeRequestSeq || this.activeLineId !== lId || this.activeDirection !== dir) {
        return;
      }

      let activeTargetId = null;
      let lData = null;
      if (lineRes && lineRes.success && lineRes.data) {
        lData = lineRes.data;
        this.activeLineData = lData;
        const isBoth = this.activeDirection === 'both' || lData.direction === 'both';

        // Set this.allStops properly to include all stops for accurate lookups and inspections
        if (isBoth && lData.allDirections && lData.allDirections.length > 1) {
          const merged = [];
          for (const dir of lData.allDirections) {
            for (const s of (dir.stops || [])) {
              const last = merged[merged.length - 1];
              // Avoid inserting duplicate consecutive turnaround stops
              if (!last || String(last.id || last.mouteStopId || last.code) !== String(s.id || s.mouteStopId || s.code)) {
                merged.push(s);
              }
            }
          }
          this.allStops = merged.map((s, idx) => ({ ...s, seq: idx + 1 }));
        } else if (isBoth && lData.secondaryStops && lData.secondaryStops.length > 0) {
          const merged = [...(lData.stops || [])];
          for (const s of lData.secondaryStops) {
            const last = merged[merged.length - 1];
            if (!last || String(last.id || last.mouteStopId || last.code) !== String(s.id || s.mouteStopId || s.code)) {
              merged.push(s);
            }
          }
          this.allStops = merged.map((s, idx) => ({ ...s, seq: idx + 1 }));
        } else {
          this.allStops = lData.stops || [];
        }

        this.activeBuses = lData.activeBuses || [];
        this.setLineCache(routeKey, lData);

        // Validate if savedStopId is in current route's stops; if not (or if not set), default to the 1st stop
        const isSavedValid = savedStopId && this.allStops.some(s => String(s.id || s.mouteStopId || s.code) === String(savedStopId));
        activeTargetId = isSavedValid 
          ? savedStopId 
          : (this.allStops[0]?.id || this.allStops[0]?.mouteStopId || this.allStops[0]?.code || null);

        // 1. Update Header, Banner & Directions immediately
        this.updateHeaderBrand(lData);
        this.renderLineBanner(lData);
        this.renderDisruptionsBanner(lData);

        const lineMeta = this.availableLines.find(l => String(l.id) === String(lId)) || lData;
        this.renderDirectionButtons(lineMeta.directions || lData.directions || [], this.activeDirection);
        this.populateSelect('target-stop-select', lData, activeTargetId);
        this.renderTelemetryCockpit(lData);
        this.renderRouteTimeline(lData, activeTargetId);
        this.renderStopsBrowser(lData, lId);

        // 2. Render Map Route & Bus Markers immediately
        this.updateActiveBusesCount(this.activeBuses.length, lData);
        const lineColor = lData.color || '#009485';
        const coords = lData.coords || lData.polyline || lData.allDirections?.[0]?.coords || lData.allDirections?.[0]?.polyline || [];
        const secondaryCoords = isBoth ? (lData.secondaryCoords || lData.allDirections?.[1]?.coords || lData.allDirections?.[1]?.polyline || null) : null;
        const secondaryStops = isBoth ? (lData.secondaryStops || lData.allDirections?.[1]?.stops || null) : null;
        const secondaryColor = isBoth ? (lData.secondaryColor || '#38bdf8') : '#38bdf8';
        const primaryStopsForMap = lData.stops || [];

        this.mapController.renderStops(
          primaryStopsForMap, 
          activeTargetId, 
          (s) => this.inspectStop(s.id || s.mouteStopId, s.name), 
          shouldFitBounds, 
          lineColor, 
          coords,
          secondaryCoords,
          secondaryStops,
          secondaryColor,
          lId,
          dir,
          lData.geometryEstimated === undefined ? null : { estimated: Boolean(lData.geometryEstimated), source: String(lData.geometrySource || '') }
        );
        this.renderMapDirectionLegend(lData, isBoth, lineColor, secondaryColor);
        this.mapController.updateBusMarkers(
          this.activeBuses, 
          lineColor, 
          secondaryColor, 
          this.selectedVehicleId,
          (bus) => {
            this.selectedVehicleId = bus.tripId || bus.vehicleId;
            this.renderTelemetryCockpit(lData);
            this.mapController?.highlightBus(this.selectedVehicleId, false);
          },
          lId
        );
        this.wakeAnimationLoop();

        // 2.1 Process pending shared link focus (bus, stop, or search query)
        this.processPendingSharedFocus(lData);

        // 2.2 When opening a line without an explicit direction, if the default
        // direction currently has no active transport, check if another single
        // direction is the only one with active transport and switch to it.
        if (this._autoPickActiveDirLine === String(lId) && !this.pendingDirection) {
          this._autoPickActiveDirLine = null;
          this.maybeAutoPickActiveDirection(lId, dir, lData, lineMeta);
        }
      }

      // Traffic segments are only measured for Mataró Bus lines.
      const trafficBtn = document.getElementById('btn-map-toggle-traffic');
      if (trafficBtn) {
        const isMataro = !window.TransitUtils?.isRailLineId?.(lId);
        trafficBtn.hidden = !isMataro;
        if (!isMataro && this.isTrafficVisible) {
          this.isTrafficVisible = false;
          trafficBtn.classList.remove('active');
          this.mapController?.toggleTrafficHeatmap(false);
        }
      }

      // 3. Asynchronously handle Target Stop ETA without delaying map transition
      const expectedTargetStopId = savedStopId ?? activeTargetId;
      etaPromise.then(etaOutcome => {
        if (!etaOutcome.ok && etaOutcome.err?.name === 'AbortError') return;
        const currentSavedStopId = this.targetStopsByLine[routeKey] || null;
        const currentTargetStopId = currentSavedStopId ?? activeTargetId;
        if (
          reqSeq !== this.activeRequestSeq ||
          this.activeLineId !== lId ||
          this.activeDirection !== dir ||
          String(currentSavedStopId ?? '') !== String(savedStopId ?? '') ||
          String(currentTargetStopId ?? '') !== String(expectedTargetStopId ?? '')
        ) {
          return;
        }
        if (!etaOutcome.ok) {
          console.error('Target ETA async handler error:', etaOutcome.err);
        }
        const etaRes = etaOutcome.ok ? etaOutcome.data : null;
        const lineContext = this.activeLineData || lData;
        if (etaRes && etaRes.success && etaRes.data) {
          const targetStopId = activeTargetId || etaRes.data.targetStop?.id || savedStopId;
          if (targetStopId) {
            this.setTargetEtaCache(`${routeKey}_${targetStopId}`, etaRes.data);
          }
          this.renderTargetCard(etaRes.data, lineContext);
          this.renderTelemetryCockpit(lineContext, etaRes.data);
          this.checkArrivalAlerts(lineContext, activeTargetId);
        } else {
          // Fallback if target-eta returned unready or error
          const fallbackStop = this.allStops.find(s => String(s.id || s.mouteStopId || s.code) === String(activeTargetId)) || this.allStops[0];
          if (fallbackStop) {
            this.renderTargetCard({
              targetStop: fallbackStop,
              nextBus: null,
              upcomingDepartures: [],
              _railPending: Boolean(window.TransitUtils?.isRailLineId?.(lId))
            }, lineContext);
          }
        }
      }).catch(err => {
        if (err?.name === 'AbortError') return;
        console.error('Target ETA async handler error:', err);
      });

      this.secondsRemaining = this.fleetStreamOk ? this.sseRestRefreshSec : this.pollInterval;
      this.updateCountdownLabel();
    } catch (err) {
      if (err?.name === 'AbortError') return;
      console.error('Data refresh error:', err);
    }
  }

  updateHeaderBrand(lData) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const code = lData.code || lData.id || 'C-10';
    const mapTitle = document.getElementById('map-line-title');
    if (mapTitle) {
      mapTitle.textContent = t('map.lineTitle', { code });
    }
  }

  renderLineBanner(lData) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const badge = document.getElementById('active-line-badge');
    const city = document.getElementById('active-line-city-name');
    const title = document.getElementById('active-line-title');

    const code = lData.code || lData.id || 'C-10';
    const color = lData.color || '#009485';
    const calTag = lData.calendarInfo?.calendarTag || lData.serviceStatus?.calendarTag || '';

    if (badge) {
      badge.textContent = code;
      badge.style.background = color;
      badge.style.color = this.getContrastColor(color);
    }

    if (city) {
      const agencyName = lData.agency || t('banner.agency');
      const text = calTag ? `${agencyName} • 📅 ${calTag}` : agencyName;
      if (lData.operatorWebsite) {
        city.innerHTML = `${this.esc(text)} • <a href="${this.safeUrl(lData.operatorWebsite)}" target="_blank" rel="noopener noreferrer" class="line-website-link" style="color:var(--brand-primary, #38bdf8); text-decoration:underline; font-weight:600; cursor:pointer;" title="${this.esc(t('banner.pdfTitle'))}">${this.esc(t('banner.pdfLink'))}</a>`;
      } else {
        city.textContent = text;
      }
    }

    if (title) {
      const name = lData.name || '';
      if (!name || name.toLowerCase() === code.toLowerCase()) {
        title.textContent = code;
      } else if (name.toLowerCase().startsWith(code.toLowerCase())) {
        title.textContent = name;
      } else {
        title.textContent = `${code} — ${name}`;
      }
    }

    // Render 24h Delay & Reliability Telemetry Metric
    this.renderLineDelayStats(lData);
  }

  async renderLineDelayStats(lData) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const pillEl = document.getElementById('line-stat-pill');
    const delayValEl = document.getElementById('line-stat-delay-val');
    const avgValEl = document.getElementById('line-stat-avg-val');
    const statsContainer = document.getElementById('line-selector-stats');
    if (!delayValEl) return;

    if (statsContainer) {
      statsContainer._currentLineQuery = lData?.code || lData?.id || this.activeLineId || '';
      statsContainer._currentAgencyId = lData?.agencyId || '';
      if (!statsContainer._boundClick) {
        statsContainer._boundClick = true;
        statsContainer.addEventListener('click', () => {
          this.openJournalismModal(24, statsContainer._currentLineQuery, statsContainer._currentAgencyId);
        });
        statsContainer.addEventListener('keydown', (e) => {
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault();
            this.openJournalismModal(24, statsContainer._currentLineQuery, statsContainer._currentAgencyId);
          }
        });
      }
    }

    let stats = lData?.delayStats || null;
    // A rail catalog entry's id is its bare code ("L6"), which is Mataró's L6:
    // address it by its lineRef.
    const lId = lData?.lineRef || lData?.id || lData?.code || this.activeLineId;
    if (!lId) return;

    if (!stats) {
      this._lineStatsCache = this._lineStatsCache || new Map();
      const cacheKey = String(lId).toLowerCase();
      const cached = this._lineStatsCache.get(cacheKey);
      if (cached && (Date.now() - cached.at) < 5 * 60 * 1000) {
        stats = cached.stats;
      } else {
        try {
          const res = await fetch(`/api/line/${encodeURIComponent(lId)}/stats`).then(r => r.json());
          // Discard stale response if the user switched lines while fetching
          if (String(this.activeLineId || '').toLowerCase() !== cacheKey) return;
          stats = (res.success && res.stats) ? res.stats : null;
          this._lineStatsCache.set(cacheKey, { at: Date.now(), stats });
        } catch {
          // Silently continue
        }
      }
    }

    // A share of a handful of stop visits is noise, and no data is not 0 %:
    // below LINE_STATS_MIN_VISITS the page says "--" rather than "0%".
    const LINE_STATS_MIN_VISITS = 20;
    const visits = stats ? Number(stats.totalVisits ?? stats.totalSamples ?? 0) || 0 : 0;
    const enough = visits >= LINE_STATS_MIN_VISITS;
    const latePct = enough && typeof stats.latePct === 'number' ? stats.latePct : null;
    const avgDelay = enough && typeof stats.avgDelayMins === 'number' ? `${stats.avgDelayMins} min` : '-- min';

    delayValEl.textContent = latePct === null ? '--' : `${latePct}%`;
    if (avgValEl) avgValEl.textContent = avgDelay;

    if (pillEl) {
      pillEl.classList.remove('moderate', 'severe');
      pillEl.title = enough ? '' : t('banner.lowData', { n: visits });
      if (latePct !== null && latePct > 25) {
        pillEl.classList.add('severe');
      } else if (latePct !== null && latePct > 10) {
        pillEl.classList.add('moderate');
      }
    }
  }

  /**
   * HTML-escapes an upstream/user-derived string so it can never break out of
   * its element context when interpolated into innerHTML templates.
   */
  // The platform chip of a rail departure: the timetable's or the live
  // one, a change marked as such, and Renfe's usual platform (before the
  // train announces one) labelled "habitual" so it is never read as confirmed.
  platformChip(d) {
    if (!d || !d.platform) return '';
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    let cls = 'dep-platform';
    let label = t('dep.platform', { n: d.platform });
    let title = t('dep.platformTimetable');
    if (d.platformChanged) {
      cls += ' is-changed';
      label = t('dep.platformMoved', { n: d.platform });
      title = t('dep.platformChanged', { from: d.scheduledPlatform });
    } else if (d.platformSource === 'usual') {
      cls += ' is-usual';
      label = t('dep.platformUsual', { n: d.platform });
      title = t('dep.platformUsualHint');
    } else if (d.platformSource === 'live') {
      title = t('dep.platformLive');
    }
    return `<span class="${cls}" title="${this.esc(title)}">${this.esc(label)}</span>`;
  }

  accessibleChip(d) {
    if (!d || d.accessible !== true) return '';
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    return `<span class="dep-accessible" title="${this.esc(t('dep.accessibleTitle'))}" aria-label="${this.esc(t('dep.accessibleTitle'))}">♿ ${this.esc(t('dep.accessible'))}</span>`;
  }

  turnaroundDelayChip(d) {
    const late = Number(d?.turnaroundDelayMins);
    if (!Number.isFinite(late) || late < 2) return '';
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    return `<span class="dep-turnaround-late" title="${this.esc(t('dep.turnaroundLateTitle', { n: late }))}">${this.esc(t('dep.turnaroundLate', { n: late }))}</span>`;
  }

  stopRestrictionChip(s) {
    if (!s || (!s.boardOnly && !s.alightOnly)) return '';
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const key = s.alightOnly ? 'stop.alightOnly' : 'stop.boardOnly';
    const cls = s.alightOnly ? 'is-alight-only' : 'is-board-only';
    return `<span class="stop-restriction-badge ${cls}">${this.esc(t(key))}</span>`;
  }

  esc(value) {
    return window.TransitUtils.esc(value);
  }

  timeStringToSeconds(value) {
    if (typeof window !== 'undefined' && window.TransitUtils && typeof window.TransitUtils.timeStringToSeconds === 'function') {
      return window.TransitUtils.timeStringToSeconds(value);
    }
    if (!value || typeof value !== 'string' || !value.includes(':')) return 0;
    const [h, m] = value.split(':').map(Number);
    return (isNaN(h) || isNaN(m)) ? 0 : (h * 3600 + m * 60);
  }

  /**
   * Strips seconds from a time string (e.g. '11:53:00' -> '11:53').
   * @param {string} value
   * @returns {string}
   */
  formatTimeHHMM(value) {
    if (typeof window !== 'undefined' && window.TransitUtils && typeof window.TransitUtils.formatTimeHHMM === 'function') {
      return window.TransitUtils.formatTimeHHMM(value);
    }
    if (!value || typeof value !== 'string') return value || '--:--';
    return value.replace(/^(\d{1,2}:\d{2}):\d{2}$/, '$1');
  }

  /**
   * Sanitizes a URL for safe use inside href/src attributes.
   * Only absolute http(s) URLs and same-origin relative paths are allowed;
   * everything else (e.g. javascript:, data:) returns '#'.
   */
  safeUrl(value) {
    return window.TransitUtils.safeUrl(value);
  }


  decodeHtml(str) {
    if (!str) return '';
    const txt = document.createElement('textarea');
    txt.innerHTML = str;
    return txt.value
      .replace(/&nbsp;/gi, ' ')
      .replace(/&middot;/gi, '·')
      .replace(/&#39;/g, "'")
      .replace(/<[^>]*>?/gm, ' ')
      .replace(/\s+/g, ' ')
      .trim();
  }

  renderDisruptionsBanner(lData) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const banner = document.getElementById('route-disruption-banner');
    const titleEl = document.getElementById('disruption-banner-title');
    const descEl = document.getElementById('disruption-banner-desc');
    const chipCount = document.getElementById('incidents-count-text');

    // A train line shows its operator's GTFS-RT service alerts (railAlerts
    // from /api/line/<agency>:<code>), in the operator's own words.
    if (window.TransitUtils?.isRailLineId?.(this.activeLineId)) {
      this.renderRailAlertsBanner(lData, { banner, titleEl, descEl, chipCount, t });
      return;
    }

    const lId = String(lData.lineId || lData.id || this.activeLineId || '');
    const disruptions = (lData.disruptions || []).filter(d =>
      this.isDisruptionActive(d) &&
      d.severity === 'warning' && (
        (Array.isArray(d.linesAffected) && d.linesAffected.includes(lId)) ||
        (!d.linesAffected || d.linesAffected.length === 0)
      )
    );

    if (chipCount) {
      chipCount.textContent = disruptions.length > 0
        ? t(disruptions.length === 1 ? 'banner.noticesOne' : 'banner.noticesMany', { n: disruptions.length })
        : t('banner.notices');
    }

    if (!banner || !titleEl || !descEl) return;

    if (disruptions.length > 0) {
      const wasVisible = banner.style.display === 'flex';
      const d = disruptions[0];
      titleEl.textContent = t('banner.alert', { title: this.decodeHtml(d.title) });
      descEl.textContent = this.decodeHtml(d.description || d.affectedStops || t('banner.defaultDesc'));

      const btn = document.getElementById('btn-view-disruption-details');
      if (btn) {
        btn.textContent = t('banner.details');
        btn.onclick = (e) => {
          e.preventDefault();
          this.openDisruptionsModal();
        };
      }
      banner.style.display = 'flex';
      const announcement = [titleEl.textContent, descEl.textContent].filter(Boolean).join('. ');
      if (!wasVisible || this._lastDisruptionAnnouncement !== announcement) {
        this._lastDisruptionAnnouncement = announcement;
        window.TransitUtils?.announceStatus?.(announcement, 'assertive');
      }
    } else {
      banner.style.display = 'none';
      this._lastDisruptionAnnouncement = null;
    }
  }

  /**
   * The disruption banner on a train line: the first active alert, and a
   * button that lists them all inside the banner. Text is the operator's,
   * marked with its language when it is not the visitor's.
   */
  renderRailAlertsBanner(lData, { banner, titleEl, descEl, chipCount, t }) {
    const alerts = Array.isArray(lData?.railAlerts) ? lData.railAlerts : [];
    if (chipCount) {
      chipCount.textContent = alerts.length > 0
        ? t(alerts.length === 1 ? 'banner.noticesOne' : 'banner.noticesMany', { n: alerts.length })
        : t('banner.notices');
    }
    if (!banner || !titleEl || !descEl) return;
    let drawer = document.getElementById('rail-alerts-drawer');
    if (alerts.length === 0) {
      banner.style.display = 'none';
      banner.classList.remove('is-expanded');
      drawer?.remove();
      this._lastDisruptionAnnouncement = null;
      return;
    }
    const wasVisible = banner.style.display === 'flex';
    const lang = window.ArriboI18n?.lang || 'ca';
    const firstSentence = (s) => {
      const m = String(s || '').match(/^(.{20,140}?[.!?])(\s|$)/);
      return m ? m[1] : String(s || '').slice(0, 140);
    };
    const titleOf = (a) => a.header || firstSentence(a.description) || t('banner.defaultDesc');
    const langTag = (a) => (a.lang && a.lang !== lang ? ` [${String(a.lang).toUpperCase()}]` : '');
    const stopsOf = (a) => (Array.isArray(a.stops) && a.stops.length ? t('railAlert.stations', { names: a.stops.map(s => s.name).join(', ') }) : '');
    const extraDescOf = (a) => {
      const desc = String(a.description || '').trim();
      const hdr = String(a.header || '').trim();
      if (!desc) return '';
      if (hdr && hdr.toLowerCase().includes(desc.toLowerCase())) return '';
      if (!hdr && titleOf(a).toLowerCase() === desc.toLowerCase()) return '';
      return desc;
    };
    // The link comes from the operator's feed: web links only.
    const safeUrl = (u) => /^https?:\/\//i.test(String(u || ''));
    const first = alerts[0];
    titleEl.textContent = t('banner.alert', { title: titleOf(first) }) + langTag(first);
    descEl.textContent = [extraDescOf(first), stopsOf(first)].filter(Boolean).join(' · ');

    const contentEl = banner.querySelector('.disruption-banner-content');
    const wasOpen = Boolean(drawer && drawer.classList.contains('is-open'));
    if (!drawer && contentEl) {
      drawer = document.createElement('div');
      drawer.id = 'rail-alerts-drawer';
      drawer.className = 'rail-alerts-drawer';
      drawer.innerHTML = '<div class="rail-alerts-drawer-inner"><ul id="rail-alerts-list" class="rail-alerts-list"></ul></div>';
      contentEl.appendChild(drawer);
    }
    const list = drawer?.querySelector('#rail-alerts-list');
    if (list) {
      list.innerHTML = alerts.map(a => {
        const extra = extraDescOf(a);
        const stops = stopsOf(a);
        return `<li><strong>${this.esc(titleOf(a))}${this.esc(langTag(a))}</strong>${extra ? `<p>${this.esc(extra)}</p>` : ''}${stops ? `<p class="rail-alerts-stops">${this.esc(stops)}</p>` : ''}${safeUrl(a.url) ? `<a class="rail-alerts-link" href="${this.esc(a.url)}" target="_blank" rel="noopener noreferrer">${this.esc(t('railAlert.more'))}<span aria-hidden="true">↗</span></a>` : ''}</li>`;
      }).join('');
    }
    if (drawer) {
      drawer.classList.toggle('is-open', wasOpen);
      drawer.setAttribute('aria-hidden', wasOpen ? 'false' : 'true');
    }
    banner.classList.toggle('is-expanded', wasOpen);

    const btn = document.getElementById('btn-view-disruption-details');
    if (btn) {
      btn.hidden = false;
      const btnLabel = alerts.length > 1 ? t('railAlert.showAll', { n: alerts.length }) : t('banner.details');
      btn.innerHTML = `<span>${this.esc(btnLabel)}</span><svg class="disruption-banner-chevron" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9"/></svg>`;
      btn.setAttribute('aria-expanded', wasOpen ? 'true' : 'false');
      btn.setAttribute('aria-controls', 'rail-alerts-drawer');
      btn.onclick = (e) => {
        e.preventDefault();
        const curDrawer = document.getElementById('rail-alerts-drawer');
        if (!curDrawer) return;
        const nextOpen = !curDrawer.classList.contains('is-open');
        curDrawer.classList.toggle('is-open', nextOpen);
        curDrawer.setAttribute('aria-hidden', nextOpen ? 'false' : 'true');
        banner.classList.toggle('is-expanded', nextOpen);
        btn.setAttribute('aria-expanded', nextOpen ? 'true' : 'false');
      };
    }
    banner.style.display = 'flex';
    const announcement = [titleEl.textContent, descEl.textContent].filter(Boolean).join('. ');
    if (!wasVisible || this._lastDisruptionAnnouncement !== announcement) {
      this._lastDisruptionAnnouncement = announcement;
      window.TransitUtils?.announceStatus?.(announcement, 'assertive');
    }
  }

  async maybeAutoPickActiveDirection(lId, currentDir, lData, lineMeta) {
    const countActive = (buses) => (Array.isArray(buses) ? buses.filter(b => b && !b.stale).length : 0);
    if (countActive(lData?.activeBuses) > 0) return;
    const dirs = (lineMeta?.directions || lData?.directions || [])
      .map(d => (d && d.dirId !== undefined ? String(d.dirId) : null))
      .filter((d, i, arr) => d !== null && d !== 'both' && arr.indexOf(d) === i);
    const others = dirs.filter(d => d !== String(currentDir));
    if (others.length === 0) return;

    const results = await Promise.all(others.map(async (otherDir) => {
      try {
        const res = await fetch(`/api/line/${encodeURIComponent(lId)}?direction=${otherDir}`).then(r => r.json());
        if (res && res.success && res.data) {
          this.setLineCache(`${lId}_${otherDir}`, res.data);
          return { dir: otherDir, count: countActive(res.data.activeBuses) };
        }
      } catch {
        // ignore probe error
      }
      return { dir: otherDir, count: 0 };
    }));

    if (this.activeLineId !== String(lId) || this.activeDirection !== String(currentDir)) return;
    const activeOthers = results.filter(r => r.count > 0);
    if (activeOthers.length === 1) {
      this.switchDirection(activeOthers[0].dir, { auto: true });
    }
  }

  renderUpstreamOutageBanner(isOutage) {
    const banner = document.getElementById('upstream-outage-banner');
    if (!banner) return;
    // The banner is about Mataró's bus feed; a rail line's data is its own.
    const onRail = window.TransitUtils?.isRailLineId?.(this.activeLineId);
    const wasVisible = banner.style.display === 'flex';
    const shouldShow = Boolean(isOutage && !onRail);
    banner.style.display = shouldShow ? 'flex' : 'none';
    if (shouldShow && !wasVisible) {
      const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
      const title = document.getElementById('upstream-outage-banner-title')?.textContent?.trim() || t('line.outageTitle');
      const desc = document.getElementById('upstream-outage-banner-desc')?.textContent?.trim() || t('line.outageDesc');
      window.TransitUtils?.announceStatus?.([title, desc].filter(Boolean).join('. '), 'assertive');
    }
  }

  /**
   * The target card of a rail line. There is no per-station timetable or
   * ETA for trains yet, so instead of the bus wording ("Sense bus", "no
   * departures", which would read as "no trains") it says how many trains
   * the operator reports on the line now and lists them, each with its
   * next station, how old its position is and its delay as reported. On a
   * Mataró line it only restores what it changed.
   */
  renderRailPanel(lData) {
    // A bus line of the catalog uses its operator's wording first (".amb": no
    // positions at all, predicted times only), then the ".bus" wording
    // (Moventis: buses estimated from stop predictions), then the trains'.
    const busLine = lData?.mode === 'Bus';
    const opKey = String(lData?.agencyId || '');
    const t = (k, v) => {
      const i18n = window.ArriboI18n;
      if (!i18n) return k;
      if (busLine && opKey) {
        const ok = `${k}.${opKey}`;
        const r = i18n.t(ok, v);
        if (r !== ok) return r;
      }
      if (busLine) {
        const bk = `${k}.bus`;
        const r = i18n.t(bk, v);
        if (r !== bk) return r;
      }
      return i18n.t(k, v);
    };
    const rail = window.TransitUtils?.isRailLineId?.(this.activeLineId);
    const title = document.getElementById('departures-card-title');
    const telemetry = document.getElementById('telemetry-card');
    if (telemetry) telemetry.hidden = Boolean(rail);
    if (title) title.textContent = rail ? t('rail.trainsNow') : t('dep.nextTitle');
    const corridorSub = document.getElementById('corridor-subtitle-text');
    if (corridorSub) {
      corridorSub.textContent = rail
        ? t('timeline.subtitleRail', { approx: lData?.geometryEstimated ? t('timeline.approxTrace') : '' })
        : t('timeline.subtitleBus');
    }
    if (!rail) {
      this._cancelRailStationRequest();
      return;
    }
    this.renderUpstreamOutageBanner(false);

    const esc = window.TransitUtils.esc;
    const trains = (Array.isArray(lData?.activeBuses) ? lData.activeBuses : []).filter(b => b && !b.isGhostVehicle);
    const n = trains.length;
    const staleN = Number(lData?.railData?.staleTrains) || 0;
    const etaBigEl = document.getElementById('eta-big-display');
    const etaClockEl = document.getElementById('eta-clock-display');
    const etaPillEl = document.getElementById('eta-status-pill');
    const etaStatusText = document.getElementById('eta-status-text');
    const destEl = document.getElementById('next-bus-dest');
    const badge = document.getElementById('dep-count-badge');
    const container = document.getElementById('departures-list-container');

    // The trains on the line now, kept under the station's departures.
    const chipFor = (b) => {
      const cls = b.delayStatus === 'delayed' ? (Number(b.delayMins) > 15 ? 'chip-severe' : 'chip-late')
        : (b.delayStatus === 'on_time' ? 'chip-on-time' : (b.delayStatus === 'early' ? 'chip-on-time' : 'chip-neutral chip-plain'));
      return `<span class="chip ${cls}">${esc(b.delayBadgeText || t('rail.noDelay'))}</span>`;
    };
    const ageText = (s) => (Number.isFinite(Number(s)) ? (Number(s) < 60 ? t('rail.ageSec', { n: Math.round(s) }) : t('rail.ageMin', { n: Math.round(s / 60) })) : t('rail.ageUnknown'));
    const ta = lData?.turnaround || null;
    const turnaroundHtml = (n === 0 && ta)
      ? `<div class="rail-turnaround-hint" role="status"><div class="rail-train-main"><strong>↩ ${esc(t('rail.turnaroundTitle'))}</strong><span class="rail-train-sub">${esc(t('rail.turnaroundSub', { dest: ta.fromDestination || '--', terminus: ta.terminusName || '--', mins: ta.etaMinutes ?? 0, time: ta.etaTime || '--' }))}</span></div><span class="chip chip-neutral chip-plain">${esc(t('rail.turnaroundChip', { mins: ta.etaMinutes ?? 0 }))}</span></div>`
      : '';
    const trainsHtml = () => `<h4 class="rail-section-title">${esc(t('rail.trainsOnLine', { n }))}</h4>` + (n === 0
      ? `<p class="rail-departures-note">${esc(t('rail.listNone') + (staleN > 0 ? t(staleN === 1 ? 'rail.staleOne' : 'rail.staleMany', { n: staleN }) : ''))}</p>${turnaroundHtml}`
      : trains.map(b => `
      <div class="rail-train-row">
        <div class="rail-train-main">
          <strong>${esc(b.toStop ? t(b.currentStatus === 'STOPPED_AT' ? 'rail.at' : 'rail.toward', { name: b.toStop }) : t('rail.noStation'))}${b.platform ? esc(` · ${t('dep.platform', { n: b.platform })}`) : ''}</strong>
          <span class="rail-train-sub">${esc(b.destination ? t('rail.dest', { name: b.destination }) : '')}${b.destination ? ' · ' : ''}${esc(t('rail.position', { age: ageText(b.ageSec) }))}${b.delaySource === 'timetable' ? esc(` · ${t('rail.delayTimetable')}`) : ''}</span>
        </div>
        ${chipFor(b)}
      </div>`).join('')) + (lData?.railData?.attribution ? `<p class="rail-departures-note">${esc(lData.railData.attribution)}</p>` : '');

    // The station the visitor picked: its next departures in this direction,
    // as the bus view shows the chosen stop's arrivals.
    const lineId = this.activeLineId;
    const stop = this.currentTargetStop || {};
    const stopId = stop.id || stop.code || null;
    const dir = String(this.activeDirection) === 'both' ? 'both' : String(this.activeDirection ?? '0');
    const key = `${lineId}|${stopId}|${dir}`;
    const draw = (deps, failed) => {
      // The next train that actually runs: a cancelled one stays in the list, marked.
      const next = Array.isArray(deps) ? (deps.find(d => !d.isCancelled) || null) : null;
      if (title) title.textContent = stop.name ? t('rail.departuresAt', { name: stop.name }) : t('rail.trainsNow');
      if (etaBigEl) {
        etaBigEl.classList.toggle('is-empty-state', !next);
        etaBigEl.textContent = next ? (Number(next.minutesAway) <= 0 ? t('common.now') : `${next.minutesAway} min`) : (failed ? '--' : t('rail.noDepartures'));
      }
      if (etaClockEl) {
        if (next) {
          etaClockEl.textContent = t('rail.nextAt', { time: next.departureTime, dest: next.destination || '--' }) + (next.scheduledTime && next.scheduledTime !== next.departureTime ? ` · ${t('dep.officialBracket', { time: next.scheduledTime }).trim()}` : '');
        } else {
          etaClockEl.innerHTML = `<span class="eta-notice-callout"><span class="eta-notice-icon" aria-hidden="true">!</span><span>${esc(failed ? t('rail.departuresError') : t('rail.noDeparturesHint'))}</span></span>`;
        }
      }
      if (etaPillEl && etaStatusText) {
        // Live only with the operator's forecast; estimated if propagated from an upstream live bus; else timetable, or a discarded delay.
        const live = Boolean(next?.isRealTime);
        const est = Boolean(!live && next?.isEstimated);
        const rawDelay = next?.delayMins !== undefined && next?.delayMins !== null ? Number(next.delayMins) : 0;
        const pillCls = live ? 'live' : (est ? (rawDelay >= 2 ? 'delayed' : (rawDelay <= -1 ? 'early' : 'estimated')) : 'scheduled');
        etaPillEl.className = `eta-status-pill ${pillCls}`;
        etaStatusText.textContent = !next ? t('rail.noneReported')
          : (next.delayDiscarded ? t('trainPopup.delayDiscarded')
            : (live ? t('rail.forecast')
              : (est ? (next.delayBadgeText ? `${t('dep.estUpstreamTag')} (${next.delayBadgeText})` : t('dep.estUpstreamTag')) : t('rail.scheduled'))));
      }
      if (destEl) {
        const d = (lData?.directions || []).find(x => String(x.dirId) === String(this.activeDirection));
        destEl.textContent = next?.destination || (d ? d.name.replace(/^Cap a /, '') : t('line.both'));
      }
      if (!container) return;
      if (Array.isArray(deps) && deps.length) {
        this.renderDeparturesInto('departures-list-container', 'dep-count-badge', deps.slice(0, 12));
      } else {
        if (badge) badge.textContent = '0';
        container.innerHTML = `<p class="rail-departures-note">${esc(failed ? t('rail.departuresError') : t('rail.noDepartures'))}</p>`;
      }
      container.insertAdjacentHTML('beforeend', trainsHtml());
    };

    if (!stopId) {
      this._cancelRailStationRequest();
      draw(null, false);
      return;
    }
    // Redraw at once from the last answer for this station, then refresh.
    const cached = this._railStationCache?.key === key ? this._railStationCache.deps : null;
    if (cached) draw(cached, false);
    const seq = (this._railStationSeq = (this._railStationSeq || 0) + 1);
    this._railStationReq ||= this._createRequest();
    const isStillCurrent = () => {
      if (seq !== this._railStationSeq) return false;
      if (String(this.activeLineId ?? '') !== String(lineId ?? '')) return false;
      const curDir = String(this.activeDirection) === 'both' ? 'both' : String(this.activeDirection ?? '0');
      if (curDir !== dir) return false;
      const curStop = this.currentTargetStop || {};
      const curStopId = curStop.id || curStop.code || null;
      if (String(curStopId ?? '') !== String(stopId ?? '')) return false;
      return true;
    };
    this._railStationReq.json(
      `/api/line/${encodeURIComponent(lineId)}/stop/${encodeURIComponent(stopId)}/departures?direction=${dir}`
    )
      .then(res => {
        if (!isStillCurrent()) return; // another station, direction, line, or view since
        const deps = res?.success && Array.isArray(res.data?.departures) ? res.data.departures : null;
        if (deps) this._railStationCache = { key, deps };
        draw(deps, !deps);
      })
      .catch(err => {
        if (err?.name === 'AbortError') return;
        if (isStillCurrent() && !cached) draw(null, true);
      });
  }

  async checkUpstreamStatus() {
    try {
      const res = await fetch('/api/ready').then(r => r.json());
      const isOutage = res.status === 'degraded' && (res.fleet?.anomaly === 'no_vehicles_during_service' || res.upstream?.canaryOk === false);
      this.renderUpstreamOutageBanner(isOutage);
    } catch {
      // Ignore network errors
    }
  }

  isDisruptionActive(d) {
    if (!d) return false;
    if (d.active === false) return false;
    const now = Date.now();
    if (d.expiresAt) {
      const expTime = new Date(d.expiresAt).getTime();
      if (!isNaN(expTime) && expTime < now) return false;
    }

    const text = ((d.title || '') + ' ' + (d.description || '')).toLowerCase();
    if (/fins(?:\s+a)?\s+nou\s+av[ií]s|hasta\s+nuevo\s+aviso/i.test(text)) {
      return true;
    }

    const currentYear = new Date().getFullYear();
    const dates = [];

    // 'del 01/09 al 02/09'
    const rangeRegex = /(?:del|des de|des del)\s+(\d{1,2})[\/\.-](\d{1,2})(?:[\/\.-](\d{2,4}))?\s+(?:al|fins al|fins el|fins a|fins|a|fins les|hasta el)\s+(\d{1,2})[\/\.-](\d{1,2})(?:[\/\.-](\d{2,4}))?/gi;
    let m;
    while ((m = rangeRegex.exec(text)) !== null) {
      const day = parseInt(m[4], 10);
      const month = parseInt(m[5], 10);
      let year = m[6] ? parseInt(m[6], 10) : currentYear;
      if (year < 100) year += 2000;
      dates.push(new Date(year, month - 1, day, 23, 59, 59));
    }

    // '05/09/2026'
    const standaloneRegex = /\b(\d{1,2})[\/\.-](\d{1,2})[\/\.-](\d{4})\b/g;
    while ((m = standaloneRegex.exec(text)) !== null) {
      const day = parseInt(m[1], 10);
      const month = parseInt(m[2], 10);
      const year = parseInt(m[3], 10);
      dates.push(new Date(year, month - 1, day, 23, 59, 59));
    }

    // Time check like 'a 22.30 hores'
    const timeRegex = /(?:a|fins a|fins les|fins a les)\s+(\d{1,2})[.:](\d{2})\s*(?:h|hores)?/gi;
    let lastTime = null;
    while ((m = timeRegex.exec(text)) !== null) {
      lastTime = m;
    }

    if (dates.length > 0) {
      dates.sort((a, b) => b.getTime() - a.getTime());
      const expiry = dates[0];
      if (lastTime) {
        const h = parseInt(lastTime[1], 10);
        const min = parseInt(lastTime[2], 10);
        if (h >= 0 && h <= 23 && min >= 0 && min <= 59) {
          expiry.setHours(h, min, 0, 0);
        }
      }
      if (expiry.getTime() < now) {
        return false;
      }
    }

    return true;
  }

  _openModalBackdrop(backdrop, focusEl, opts = {}) {
    if (!backdrop) return;
    const mgr = window.TransitUtils?.ModalFocusManager;
    if (mgr) {
      mgr.open(backdrop, {
        initialFocus: focusEl || undefined,
        onClose: opts.onClose || (() => this._closeModalBackdrop(backdrop)),
        fallbackFocus: opts.fallbackFocus,
        trigger: opts.trigger
      });
      return;
    }
    backdrop.classList.add('active');
    const target = focusEl || backdrop.querySelector('.modal-close-btn, [tabindex], button, input, a');
    if (target && typeof target.focus === 'function') {
      if (typeof requestAnimationFrame === 'function') {
        requestAnimationFrame(() => target.focus());
      } else {
        target.focus();
      }
    }
  }

  _closeModalBackdrop(backdrop, opts = {}) {
    if (!backdrop) return;
    const mgr = window.TransitUtils?.ModalFocusManager;
    if (mgr) {
      mgr.close(backdrop, opts);
      return;
    }
    backdrop.classList.remove('active');
  }

  async openDisruptionsModal(filterQuery = '') {
    const backdrop = document.getElementById('disruptions-modal-backdrop');
    const container = document.getElementById('disruptions-list-container');
    const searchInput = document.getElementById('disruptions-search-input');
    if (!backdrop || !container) return;

    this._openModalBackdrop(backdrop, searchInput);
    if (searchInput && filterQuery) {
      searchInput.value = filterQuery;
    }

    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const reqId = (this._disruptionsReq = (this._disruptionsReq || 0) + 1);
    this._disruptionsAbort?.abort();
    this._disruptionsAbort = new AbortController();
    try {
      container.innerHTML = `<div style="text-align:center; padding:2rem; color:var(--text-muted);">${this.esc(t('app.disruptionsLoading'))}</div>`;
      const res = await fetch('/api/disruptions', { signal: this._disruptionsAbort.signal }).then(r => r.json());
      if (reqId !== this._disruptionsReq) return;
      const mataroDisruptions = (res.disruptions || []).filter(d => this.isDisruptionActive(d));
      const railAlerts = (this.activeLineId && Array.isArray(this.activeLineData?.railAlerts))
        ? this.activeLineData.railAlerts.map(a => ({
            title: a.header || a.title || '',
            description: a.description || '',
            affectedLines: Array.isArray(a.lines) && a.lines.length ? a.lines.join(', ') : (this.activeLineData?.code || ''),
            affectedCities: this.activeLineData?.agency || '',
            url: a.url || '',
            active: true
          }))
        : [];
      const seenKeys = new Set(railAlerts.map(a => `${a.title}|${a.description}`));
      const merged = [...railAlerts];
      for (const d of mataroDisruptions) {
        const k = `${d.title || ''}|${d.description || ''}`;
        if (seenKeys.has(k)) continue;
        seenKeys.add(k);
        merged.push(d);
      }
      const disruptions = merged;
      this._lastDisruptions = disruptions;

      this.renderDisruptionsList(disruptions, searchInput ? searchInput.value : '');

      if (searchInput) {
        searchInput.oninput = (e) => {
          this.renderDisruptionsList(disruptions, e.target.value);
        };
      }
    } catch(err) {
      if (err?.name === 'AbortError' || reqId !== this._disruptionsReq) return;
      container.innerHTML = `<div style="text-align:center; padding:2rem; color:var(--text-muted);">${this.esc(t('app.disruptionsError', { err: err.message }))}</div>`;
    }
  }

  renderDisruptionsList(disruptions, query = '') {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const container = document.getElementById('disruptions-list-container');
    if (!container) return;

    const q = (query || '').toLowerCase().trim();
    const filtered = disruptions.filter(d => {
      if (!this.isDisruptionActive(d)) return false;
      if (!q) return true;
      return (d.title || '').toLowerCase().includes(q) ||
             (d.affectedLines || '').toLowerCase().includes(q) ||
             (d.affectedCities || '').toLowerCase().includes(q) ||
             (d.description || '').toLowerCase().includes(q);
    });

    if (filtered.length === 0) {
      container.innerHTML = `<div style="text-align:center; padding:2rem; color:var(--text-muted);">${this.esc(t('app.disruptionsEmpty'))}</div>`;
      return;
    }

    container.innerHTML = filtered.map(d => `
      <div class="disruption-item-card">
        <div class="disruption-header-row">
          <span class="disruption-title">⚠️ ${this.esc(this.decodeHtml(d.title))}</span>
          ${d.affectedCities ? `<span class="disruption-tag">📍 ${this.esc(this.decodeHtml(d.affectedCities.trim()))}</span>` : ''}
        </div>
        ${d.affectedLines ? `<div class="disruption-lines-badge">${CANONICAL_BUS_ICON_SVG} ${this.esc(this.decodeHtml(d.affectedLines))}</div>` : ''}
        ${d.affectedStops ? `<div style="font-size:0.75rem; color:var(--text-muted); margin-bottom:0.4rem;">🚏 ${this.esc(this.decodeHtml(d.affectedStops))}</div>` : ''}
        <div class="disruption-body-text">${this.esc(this.decodeHtml(d.description))}</div>
      </div>
    `).join('');
  }

  // ==========================================
  // 1.5 JOURNALISM & HISTORICAL DELAY ANALYTICS
  // ==========================================

  openJournalismModal(hours = 24, initialFilter = null, agencyId = null) {
    const params = new URLSearchParams();
    if (hours && Number(hours) !== 24) params.set('h', String(hours));
    if (agencyId && agencyId !== 'mataro') {
      params.set('xarxa', String(agencyId));
    }
    if (initialFilter) params.set('q', String(initialFilter));
    const qs = params.toString() ? '?' + params.toString() : '';
    window.location.href = `/dades${qs}`;
  }

  getDirectionsForLine(lineId, lineData) {
    if (lineData && Array.isArray(lineData.directions) && lineData.directions.length > 0) {
      return lineData.directions;
    }
    const meta = this.availableLines.find(l => String(l.id) === String(lineId));
    if (meta && Array.isArray(meta.directions) && meta.directions.length > 0) {
      return meta.directions;
    }

    return [];
  }

  localizeDirName(name) {
    if (!name || typeof name !== 'string') return name || '';
    const m = /^Cap a\s+(.+)$/i.exec(name.trim());
    if (m) {
      const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : `Cap a ${m[1]}`);
      return t('rail.toward', { name: m[1] });
    }
    return name;
  }

  renderDirectionButtons(directions, currentDir) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const container = document.getElementById('direction-toggle-group');
    const toolbarContainer = document.getElementById('stops-card-dir-toolbar');
    const cardPillsContainer = document.getElementById('stops-card-dir-pills');

    const resolvedDirs = (directions && directions.length > 0) 
      ? directions 
      : this.getDirectionsForLine(this.activeLineId, this.activeLineData);

    if (container) {
      if (!resolvedDirs || resolvedDirs.length === 0) {
        container.innerHTML = `
          <button type="button" class="btn-direction active" data-dir-id="1">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><path d="m9 18 6-6-6-6"/></svg>
            <span>${this.esc(t('line.singleDir'))}</span>
          </button>
        `;
      } else {
        let html = resolvedDirs.map((d, i) => {
          const dirId = String(d.dirId || d.id);
          const isActive = dirId === String(currentDir);
          const label = this.localizeDirName(d.name);
          return `
            <button type="button" class="btn-direction ${isActive ? 'active' : ''}" data-dir-id="${dirId}" title="${this.esc(label)}">
              <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><path d="${i === 0 ? 'm9 18 6-6-6-6' : 'm15 18-6-6 6-6'}"/></svg>
              <span>${this.esc(label)}</span>
            </button>
          `;
        }).join('');

        const isBothActive = String(currentDir) === 'both';
        html += `
          <button type="button" class="btn-direction ${isBothActive ? 'active' : ''}" data-dir-id="both" title="${this.esc(t('line.bothTitle'))}">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="17 1 21 5 17 9"/><path d="M3 11V9a4 4 0 0 1 4-4h14"/><polyline points="7 23 3 19 7 15"/><path d="M21 13v2a4 4 0 0 1-4 4H3"/></svg>
            <span>${this.esc(t('line.both'))}</span>
          </button>
        `;

        container.innerHTML = html;
      }
    }

    if (toolbarContainer) {
      if (!resolvedDirs || resolvedDirs.length === 0) {
        toolbarContainer.style.display = 'none';
        toolbarContainer.innerHTML = '';
      } else {
        let tabsHtml = resolvedDirs.map((d, i) => {
          const dirId = String(d.dirId || d.id);
          const isActive = dirId === String(currentDir);
          const icon = i === 0 ? '➔' : '⬅';
          const label = this.localizeDirName(d.name);
          return `
            <button type="button" class="btn-stops-dir-tab ${isActive ? 'active' : ''}" data-dir-id="${dirId}" title="${this.esc(t('line.stopsOfDir', { name: label }))}">
              <span>${icon} ${this.esc(label)}</span>
            </button>
          `;
        }).join('');

        const isBothActive = String(currentDir) === 'both';
        tabsHtml += `
          <button type="button" class="btn-stops-dir-tab ${isBothActive ? 'active' : ''}" data-dir-id="both" title="${this.esc(t('line.stopsBothTitle'))}">
            <span>⇄ ${this.esc(t('line.both'))}</span>
          </button>
        `;

        toolbarContainer.style.display = 'flex';
        toolbarContainer.innerHTML = tabsHtml;
      }
    }

    if (cardPillsContainer) {
      cardPillsContainer.innerHTML = '';
    }
  }

  renderTargetCardLoading(lData, stopName, stopCode = '...', destName = null) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    if (stopName === undefined) stopName = t('stop.selected');
    const titleEl = document.getElementById('target-stop-title');
    const codeEl = document.getElementById('target-stop-code');
    const dirSubEl = document.getElementById('target-direction-sub');
    const etaBigEl = document.getElementById('eta-big-display');
    const etaClockEl = document.getElementById('eta-clock-display');
    const etaPillEl = document.getElementById('eta-status-pill');
    const etaStatusText = document.getElementById('eta-status-text');
    const lineTagEl = document.getElementById('target-line-tag');
    const destEl = document.getElementById('next-bus-dest');
    const opEl = document.getElementById('target-operator-name');
    const depContainer = document.getElementById('departures-list-container');
    const depBadge = document.getElementById('dep-count-badge');

    if (titleEl) titleEl.textContent = stopName;
    if (codeEl) codeEl.textContent = stopCode;
    if (dirSubEl) dirSubEl.textContent = lData?.directions?.[0]?.name || t('stop.loadSchedules');
    if (lineTagEl && lData) {
      lineTagEl.textContent = lData.code || lData.id || 'C-10';
      lineTagEl.classList.add('target-line-pill');
      if (lData.color) {
        lineTagEl.style.background = lData.color;
        lineTagEl.style.color = window.TransitUtils?.contrastInk?.(lData.color, lData.textColor) || '#111315';
      }
    }
    if (destEl) destEl.textContent = destName || lData?.directions?.[0]?.name || t('stop.loadSync');
    if (opEl && lData) opEl.textContent = lData.agency || t('stop.operatorFallback');

    if (etaBigEl) {
      etaBigEl.classList.remove('is-empty-state');
      etaBigEl.innerHTML = `<span class="eta-loading-box"><span class="loading-spinner-inline"></span> ${this.esc(t('stop.loadSync'))}</span>`;
    }
    if (etaClockEl) {
      etaClockEl.innerHTML = `<span class="cockpit-val-loading"><span class="loading-spinner-inline" style="width:10px;height:10px;border-width:1.5px;"></span> ${this.esc(t('stop.loadNext'))}</span>`;
    }
    if (etaPillEl && etaStatusText) {
      etaPillEl.className = 'eta-status-pill';
      etaPillEl.style.background = 'rgba(255,255,255,0.06)';
      etaPillEl.style.color = 'var(--text-secondary)';
      etaStatusText.innerHTML = `<span class="loading-spinner-inline" style="width:10px;height:10px;border-width:1.5px;margin-right:4px;"></span> ${this.esc(t('stop.loadGps'))}`;
    }
    if (depContainer) {
      depContainer.innerHTML = `
        <div class="departures-loading-placeholder">
          <span class="loading-spinner-inline"></span>
          ${this.esc(t('stop.loadDepartures'))}
        </div>
      `;
    }
    if (depBadge) {
      depBadge.textContent = '...';
    }
  }

  getCurrentTargetStop() {
    if (this.currentTargetStop && (this.currentTargetStop.lat || this.currentTargetStop.id || this.currentTargetStop.code)) {
      if (this.currentTargetStop.lat && this.currentTargetStop.lon) return this.currentTargetStop;
    }
    const routeKey = `${this.activeLineId}_${this.activeDirection}`;
    const savedStopId = this.targetStopsByLine[routeKey] || this.targetStopsByLine[this.activeLineId];
    const selectVal = document.getElementById('target-stop-select')?.value;
    const targetId = savedStopId || selectVal || this.currentTargetStop?.id || this.currentTargetStop?.code;

    if (targetId) {
      const match = (this.activeLineData?.stops || []).find(s => 
        String(s.id) === String(targetId) || String(s.code) === String(targetId) || String(s.mouteStopId) === String(targetId)
      ) || (this.allStops || []).find(s => 
        String(s.id) === String(targetId) || String(s.code) === String(targetId) || String(s.mouteStopId) === String(targetId)
      );
      if (match) return match;
    }

    if (this.activeLineData?.targetStop) {
      return this.activeLineData.targetStop;
    }

    if (this.activeLineData?.stops && this.activeLineData.stops.length > 0) {
      return this.activeLineData.stops[0];
    }

    return this.currentTargetStop || null;
  }

  renderTargetCard(data, lData) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const titleEl = document.getElementById('target-stop-title');
    const codeEl = document.getElementById('target-stop-code');
    const dirSubEl = document.getElementById('target-direction-sub');
    const etaBigEl = document.getElementById('eta-big-display');
    const etaClockEl = document.getElementById('eta-clock-display');
    const etaPillEl = document.getElementById('eta-status-pill');
    const etaStatusText = document.getElementById('eta-status-text');
    const lineTagEl = document.getElementById('target-line-tag');
    const destEl = document.getElementById('next-bus-dest');
    const opEl = document.getElementById('target-operator-name');
    const mapsLinkEl = document.getElementById('target-maps-link');

    const stop = data.targetStop || {};
    this.currentTargetStop = stop;
    this.currentTargetStopData = data;
    this.currentTargetLineData = lData;
    const next = data.nextBus || (data.upcomingDepartures && data.upcomingDepartures[0]) || null;

    if (titleEl) titleEl.textContent = stop.name || t('stop.fallbackName');
    if (codeEl) codeEl.textContent = stop.code || stop.id || '--';
    if (dirSubEl) {
      if (data.calendarInfo?.calendarTag) {
        dirSubEl.innerHTML = `${this.esc(data.directionName || t('common.inService'))}<span class="nerd-only"><span aria-hidden="true"> • </span><span class="calendar-tag-badge">📅 ${this.esc(data.calendarInfo.calendarTag)}</span></span>`;
      } else {
        dirSubEl.textContent = data.directionName || t('common.inService');
      }
    }

    if (lineTagEl && lData) {
      lineTagEl.textContent = lData.code || lData.id || 'C-10';
      lineTagEl.classList.add('target-line-pill');
      if (lData.color) {
        lineTagEl.style.background = lData.color;
        lineTagEl.style.color = window.TransitUtils?.contrastInk?.(lData.color, lData.textColor) || '#111315';
      }
    }

    if (destEl) destEl.textContent = next?.destination || data.directionName || lData?.directions?.[0]?.name || '—';
    if (opEl && lData) opEl.textContent = lData.agency || t('stop.operatorFallback');

    // Synchronize target-stop-select dropdown to match the target stop code/id
    const targetSelect = document.getElementById('target-stop-select');
    if (targetSelect && (stop.id || stop.code)) {
      const matchOpt = Array.from(targetSelect.options).find(opt => 
        String(opt.value) === String(stop.id) || 
        String(opt.value) === String(stop.code) ||
        String(opt.value) === String(stop.mouteStopId)
      );
      if (matchOpt && targetSelect.value !== matchOpt.value) {
        targetSelect.value = matchOpt.value;
      }
    }

    if (mapsLinkEl) {
      if (stop.lat && stop.lon) {
        mapsLinkEl.href = `https://www.google.com/maps/search/?api=1&query=${stop.lat},${stop.lon}`;
      } else {
        const query = encodeURIComponent((stop.name || 'Mataró') + ' Mataró');
        mapsLinkEl.href = `https://www.google.com/maps/search/?api=1&query=${query}`;
      }
    }

    // Update target stop quick actions
    const planAction = document.getElementById('btn-target-plan-from');
    if (planAction) {
      planAction.href = `/plan?from=${encodeURIComponent(stop.name || '')}`;
      planAction.title = stop.name ? t('stop.planFrom', { name: stop.name }) : t('stop.planTitle');
    }
    this.updateTargetFavButton(stop.id || stop.code);

    if (!data._railPending) {
      this.renderEtaDisplay(next, etaBigEl, etaClockEl, etaPillEl, etaStatusText);
      this.renderDeparturesInto('departures-list-container', 'dep-count-badge', data.upcomingDepartures || []);
    } else {
      if (etaBigEl) {
        etaBigEl.classList.remove('is-empty-state');
        etaBigEl.innerHTML = '<span class="loading-spinner-inline" style="width:22px; height:22px; border-width:3px;"></span>';
      }
      if (etaClockEl) etaClockEl.textContent = t('stop.loadDepartures');
    }
    this.renderRailPanel(lData);
  }

  updateTargetFavButton(stopId) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const favBtn = document.getElementById('btn-target-toggle-fav');
    if (!favBtn) return;
    const currentId = stopId || this.currentTargetStop?.id || this.currentTargetStop?.code || this.getCurrentTargetStop()?.id;
    const isFav = currentId ? this.isFavoriteStop(currentId) : false;
    favBtn.classList.toggle('is-favorite', isFav);
    favBtn.setAttribute('aria-pressed', isFav ? 'true' : 'false');
    const starEl = document.getElementById('target-fav-star');
    if (starEl) {
      starEl.textContent = isFav ? '⭐' : '☆';
    }
    const textEl = document.getElementById('target-fav-text');
    if (textEl) {
      textEl.textContent = t('fav.label');
    }
    favBtn.title = isFav ? t('fav.targetIsFav') : t('fav.targetAdd');
  }

  renderEtaDisplay(next, etaBigEl, etaClockEl, etaPillEl, etaStatusText) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    if (etaBigEl) etaBigEl.classList.toggle('is-empty-state', !next);
    if (next) {
      const rawClock = (next.expectedIso && !next.expectedIso.startsWith('0001-') && !next.expectedIso.startsWith('1970-'))
        ? new Date(next.expectedIso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })
        : (next.departureTime || '--:--');
      const clockTime = this.formatTimeHHMM(rawClock);

      // A departure is ONLY the first service of tomorrow / morning resumption if explicitly tomorrow & not live/estimated
      const isTomorrow = next.isToday === false && !next.isRealTime && !next.isEstimated;
      const isFirstMorning = isTomorrow && (next.isFirstOfDay === true || next.isNextService === true);
      const isFirstToday = next.isToday === true && (next.isFirstOfDay === true || next.isNextService === true) && !next.isRealTime && !next.isEstimated;

      if (isFirstMorning) {
        if (etaBigEl) etaBigEl.textContent = `🌅 ${clockTime}`;
        if (etaClockEl) etaClockEl.textContent = t('stop.firstTomorrow', { time: clockTime });
        if (etaPillEl && etaStatusText) {
          etaPillEl.className = 'eta-status-pill scheduled';
          etaStatusText.textContent = t('stop.resumesMorning');
        }
      } else if (isFirstToday && (next.minutesAway === undefined || next.minutesAway > 180)) {
        if (etaBigEl) etaBigEl.textContent = `🌅 ${clockTime}`;
        if (etaClockEl) etaClockEl.textContent = t('stop.firstToday', { time: clockTime });
        if (etaPillEl && etaStatusText) {
          etaPillEl.className = 'eta-status-pill scheduled';
          etaStatusText.textContent = t('stop.firstService');
        }
      } else {
        const mins = next.minutesAway;
        const minsDisplay = (mins !== undefined && mins !== null)
          ? (mins <= 0 ? t('stop.imminent') : (mins === 1 ? '1 min' : `${mins} min`))
          : (next.formattedStatus || clockTime);

        const rawSched = next.aimedIso
          ? new Date(next.aimedIso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })
          : (next.departureTime || null);
        const schedTime = rawSched ? this.formatTimeHHMM(rawSched) : null;
        const isDiff = schedTime && schedTime !== clockTime && (next.isRealTime || next.isEstimated);

        if (etaBigEl) etaBigEl.textContent = minsDisplay;
        
        if (etaClockEl) {
          if (isDiff) {
            etaClockEl.innerHTML = `${this.esc(t('stop.estTime'))} <strong>${this.esc(clockTime)}</strong> <span class="eta-sched-tag" title="${this.esc(t('stop.officialTitle'))}">(${this.esc(t('stop.official'))} <strong>${this.esc(schedTime)}</strong>)</span>`;
          } else {
            etaClockEl.textContent = `${t('stop.estTime')} ${clockTime}`;
          }
        }

        if (etaPillEl && etaStatusText) {
          etaPillEl.className = 'eta-status-pill';
          // Freshness provenance: when the upstream prediction is stale
          // (fallback data or old observation), say so in plain text instead
          // of presenting it as a live countdown.
          const fresh = window.TransitUtils?.freshness?.(next);
          const isStaleLive = Boolean(fresh?.stale && next.isRealTime);
          if (fresh) etaPillEl.title = fresh.label;
          if (next.delayStatus === 'regulating' || next.isRegulating || next.isTerminalLayover) {
            etaPillEl.classList.add('regulating');
            etaStatusText.textContent = next.originTerminalName ? t('stop.regulatingAt', { name: next.originTerminalName }) : t('stop.regulatingTerminus');
            if (next.originTerminalName && next.originDepartureTime) {
              if (etaClockEl) {
                etaClockEl.innerHTML = `${this.esc(t('stop.arrivesHere'))} <strong>${this.esc(this.formatTimeHHMM(next.departureTime))}</strong> <span style="color:var(--accent-regulating); font-weight:700; margin-left:6px;">(${this.esc(t('stop.leavesFrom', { name: next.originTerminalName }))} <strong>${this.esc(this.formatTimeHHMM(next.originDepartureTime))}</strong>)</span>`;
              }
            } else if (next.arrivalTime && next.departureTime) {
              const cleanArr = this.formatTimeHHMM(next.arrivalTime);
              const cleanDep = this.formatTimeHHMM(next.departureTime);
              const aSec = this.timeStringToSeconds(cleanArr);
              const dSec = this.timeStringToSeconds(cleanDep);
              if (aSec < dSec) {
                if (etaClockEl) {
                  etaClockEl.innerHTML = `${this.esc(t('stop.plannedDeparture'))} <strong>${this.esc(cleanDep)}</strong> <span style="color:var(--accent-regulating); font-weight:700; margin-left:6px;">(${this.esc(t('stop.arrivalLabel'))} <strong>${this.esc(cleanArr)}</strong>)</span>`;
                }
              } else {
                if (etaClockEl) {
                  etaClockEl.innerHTML = `${this.esc(t('stop.plannedDeparture'))} <strong>${this.esc(cleanDep)}</strong>`;
                }
              }
            }
          } else if (next.delayStatus === 'delayed') {
            etaPillEl.classList.add('delayed');
            const cleanDelay = (next.delayBadgeText || '+2 min').replace(/retard/gi, '').trim();
            etaStatusText.textContent = t('stop.delayedTag', { delay: cleanDelay });
          } else if (next.delayStatus === 'early') {
            etaPillEl.classList.add('early');
            const cleanEarly = (next.delayBadgeText || '-2 min').replace(/avançat/gi, '').trim();
            etaStatusText.textContent = t('stop.earlyTag', { delay: cleanEarly });
          } else if (next.isEstimated) {
            etaPillEl.classList.add('estimated');
            etaStatusText.textContent = t('stop.estimatedOnRoute');
          } else if (next.isRealTime) {
            etaPillEl.classList.add(isStaleLive ? 'estimated' : 'live');
            etaStatusText.textContent = isStaleLive ? (fresh.label || t('stop.lastKnown')) : t('stop.liveActive');
          } else {
            etaPillEl.classList.add('scheduled');
            etaStatusText.textContent = t('stop.theoretical');
          }
        }
      }
    } else {
      if (etaBigEl) etaBigEl.textContent = t('stop.noBus');
      if (etaClockEl) etaClockEl.textContent = t('stop.noService90');
      if (etaPillEl && etaStatusText) {
        etaPillEl.className = 'eta-status-pill scheduled';
        etaStatusText.textContent = t('stop.noRuns');
      }
    }
  }

  buildDepartureRowsHtml(departures, options = {}) {
    if (!departures || departures.length === 0) return '';
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const {
      stopSeq = null,
      stopId = null,
      showLineBadge = false,
      showDestination = true,
      fallbackLineId = ''
    } = options;

    const itemsHtml = departures.map((dep, idx) => {
      const rawTime = (dep.expectedIso && !dep.expectedIso.startsWith('0001-') && !dep.expectedIso.startsWith('1970-'))
        ? new Date(dep.expectedIso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })
        : (dep.departureTime || '--:--');
      const clockTime = this.formatTimeHHMM(String(rawTime).replace(/^[A-Za-zÀ-ÿ\.]+\s*(a\s*les\s*)?/i, '').trim());

      const rawSched = dep.scheduledTime ||
        ((dep.aimedIso && !dep.isEstimated && !dep.aimedIso.startsWith('0001-') && !dep.aimedIso.startsWith('1970-'))
          ? new Date(dep.aimedIso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })
          : (dep.isRealTime && dep.scheduledTime ? dep.scheduledTime : null));
      const schedTime = rawSched ? this.formatTimeHHMM(String(rawSched).replace(/^[A-Za-zÀ-ÿ\.]+\s*(a\s*les\s*)?/i, '').trim()) : null;

      const isTomorrow = dep.isToday === false && !dep.isRealTime && !dep.isEstimated;
      const isFirstMorning = isTomorrow && (dep.isFirstOfDay === true || idx === 0) && !dep.isRealTime && !dep.isEstimated;
      const isFirstToday = dep.isToday === true && dep.isFirstOfDay === true && !dep.isRealTime && !dep.isEstimated;
      const isDiff = schedTime && schedTime !== clockTime && (!dep.isEstimated || dep.delaySource === 'upstream_propagated');
      const rawDelayMins = dep.delayMins !== undefined && dep.delayMins !== null ? Number(dep.delayMins) : 0;
      const isDelayedBand = dep.delayStatus ? dep.delayStatus === 'delayed' : rawDelayMins >= 2;
      const isEarlyBand = dep.delayStatus ? dep.delayStatus === 'early' : rawDelayMins <= -1;
      const delayText = isDelayedBand
        ? t('dep.late', { n: rawDelayMins })
        : (isEarlyBand ? t('dep.early', { n: Math.abs(rawDelayMins) }) : (rawDelayMins > 0 ? `+${rawDelayMins} min` : (rawDelayMins < 0 ? `${rawDelayMins} min` : t('dep.onTime'))));

      const isLiveOrEstimated = Boolean(dep.isRealTime || dep.isEstimated || dep.vehicleId);
      const matchedBus = isLiveOrEstimated ? this.resolveBusForDeparture(dep, stopSeq, stopId, idx) : null;
      const resolvedVehicleId = matchedBus?.vehicleId || matchedBus?.tripId || (dep.isRealTime ? dep.vehicleId : '');
      const resolvedLat = matchedBus?.lat || (dep.isRealTime ? dep.busCoords?.lat : '');
      const resolvedLon = matchedBus?.lon || (dep.isRealTime ? dep.busCoords?.lon : '');
      const hasActiveBus = Boolean(matchedBus && (resolvedVehicleId || (resolvedLat && resolvedLon)));

      const minsText = isFirstMorning
        ? `🌅 ${t('dep.tomorrow', { time: clockTime })}`
        : (isTomorrow
            ? t('dep.tomorrow', { time: clockTime })
            : (isFirstToday && (dep.minutesAway === undefined || dep.minutesAway > 180)
                ? `🌅 ${clockTime}`
                : ((dep.minutesAway !== undefined && dep.minutesAway >= 0 && dep.minutesAway <= 180)
                    ? (dep.minutesAway <= 0 ? t('common.now') : (dep.minutesAway === 1 ? '1 min' : `${dep.minutesAway} min`))
                    : `${clockTime}`)));

      const isRegulating = Boolean(dep.delayStatus === 'regulating' || dep.isRegulating || dep.isTerminalLayover || dep.arrivalTime);
      const arrTime = dep.arrivalTime ? this.formatTimeHHMM(String(dep.arrivalTime).trim()) : null;
      let depTime = (dep.departureTime && dep.departureTime !== '--:--') ? this.formatTimeHHMM(String(dep.departureTime).trim()) : clockTime;

      // Invariant: Departure time can NEVER be earlier than arrival time
      let hasValidLayoverInterval = false;
      let layoverMins = 0;
      let arrMinsAway = null;
      let depMinsAway = (dep.minutesAway !== undefined && dep.minutesAway !== null) ? Number(dep.minutesAway) : null;

      if (arrTime && depTime && depTime !== '--:--' && arrTime !== '--:--') {
        let aSec = this.timeStringToSeconds(arrTime);
        let dSec = this.timeStringToSeconds(depTime);
        if (dSec < aSec && aSec > 22 * 3600 && dSec < 3 * 3600) {
          dSec += 86400; // Midnight rollover
        }
        if (dSec < aSec) {
          depTime = arrTime;
        } else if (dSec >= aSec) {
          hasValidLayoverInterval = true;
          layoverMins = Math.round((dSec - aSec) / 60);
        }

        if (dep.arrivalMinutesAway !== undefined && dep.arrivalMinutesAway !== null) {
          arrMinsAway = Number(dep.arrivalMinutesAway);
        } else if (depMinsAway !== null && hasValidLayoverInterval) {
          arrMinsAway = depMinsAway - layoverMins;
        }
      }

      const isApproachingTerminal = isRegulating && arrMinsAway !== null && arrMinsAway > 0;
      const isParkedAtTerminal = isRegulating && arrMinsAway !== null && arrMinsAway <= 0;

      const tagLabel = isParkedAtTerminal
        ? ''
        : ((isFirstMorning || isFirstToday)
            ? `🌅 ${t('stop.firstService')}`
            : (isTomorrow ? t('dep.scheduled') : (dep.isEstimated ? `⚡ ${t(dep.delaySource === 'upstream_propagated' ? 'dep.estUpstreamTag' : 'dep.enRoute')}` : (dep.isRealTime ? `🟢 ${t('dep.realtime')}` : t('dep.scheduled')))));

      let regBadgeText = '';
      let regBadgeTitle = '';
      if (isRegulating) {
        if (isParkedAtTerminal) {
          regBadgeText = `🅿️ ${t('dep.atStop')}`;
          regBadgeTitle = arrTime ? t('dep.atStopSince', { time: arrTime }) : t('dep.atStopReg');
        } else if (isApproachingTerminal) {
          regBadgeText = `⏱️ ${t('dep.onWay')}`;
          regBadgeTitle = `${t('dep.termArrival', { time: arrTime })}${arrMinsAway !== null ? ` (${arrMinsAway <= 0 ? t('common.now') : (arrMinsAway === 1 ? '1 min' : `${arrMinsAway} min`)})` : ''}`;
        } else if (dep.originTerminalName) {
          regBadgeText = `⏱️ ${t('dep.regulating')}`;
          regBadgeTitle = (dep.originDepartureTime ? t('dep.regAtDep', { name: dep.originTerminalName, time: dep.originDepartureTime }) : t('dep.regAt', { name: dep.originTerminalName }));
        } else {
          regBadgeText = `⏱️ ${t('dep.regulating')}`;
          regBadgeTitle = t('dep.regLine');
        }
        if (schedTime && isDiff) {
          regBadgeTitle += t('dep.officialSuffix', { time: schedTime });
        }
      }

      let pillLabel;
      if (isRegulating) {
        if (isDelayedBand) {
          pillLabel = delayText;
        } else if (isEarlyBand) {
          pillLabel = t('dep.early', { n: Math.abs(rawDelayMins) });
        } else {
          pillLabel = `⏱️ ${t('dep.regulation')}`;
        }
      } else if (isFirstMorning || isFirstToday) {
        pillLabel = t('stop.firstService');
      } else if (isTomorrow) {
        pillLabel = t('dep.scheduled');
      } else if (dep.isEstimated) {
        pillLabel = (isDelayedBand || isEarlyBand) ? delayText : `⚡ ${t(dep.delaySource === 'upstream_propagated' ? 'dep.estUpstreamTag' : 'dep.enRoute')}`;
      } else if (dep.delayDiscarded) {
        // The operator published an impossible delay: say so, never "on time".
        pillLabel = t('trainPopup.delayDiscarded');
      } else if (dep.delayMins === null || dep.delayMins === undefined) {
        // No live delay for this departure: timetable only, never "on time".
        pillLabel = dep.isRealTime ? t('trainPopup.noDelay') : t('dep.scheduled');
      } else {
        pillLabel = delayText;
      }

      // The operator cancelled this trip: say so whatever else is known.
      if (dep.isCancelled) pillLabel = t('dep.cancelled');

      const pillClass = isRegulating
        ? (isDelayedBand ? 'delayed' : (isEarlyBand ? 'early' : 'regulating'))
        : ((isTomorrow || isFirstToday) ? 'scheduled' : (isDelayedBand ? 'delayed' : (isEarlyBand ? 'early' : (dep.delayStatus || 'on-time'))));

      const cleanDest = (dep.destination || t('common.destination')).replace(/^Cap a\s+/i, '').trim() || t('common.destination');
      let subtextHtml = '';
      let subtextTitle = '';

      const minsLabel = (n) => (n <= 0 ? t('common.now') : (n === 1 ? '1 min' : `${n} min`));
      const offBr = (schedTime && isDiff) ? t('dep.officialBracket', { time: schedTime }) : '';
      const layPause = layoverMins > 0 ? t('dep.pause', { n: layoverMins }) : '';
      const layMins = layoverMins > 0 ? ` • ${this.esc(t('dep.regMins', { n: layoverMins }))}` : '';
      const inDep = depMinsAway !== null ? t('dep.inMin', { n: depMinsAway }) : '';
      const leavesFor = t('dep.leavesFor', { dest: cleanDest, time: depTime }) + inDep;

      if (isRegulating) {
        if (hasValidLayoverInterval) {
          if (isApproachingTerminal) {
            subtextHtml = `<span>⏱️ ${this.esc(t('dep.arrivalShort', { time: arrTime }))}${arrMinsAway !== null ? ` (${this.esc(minsLabel(arrMinsAway))})` : ''}${layMins}</span>`;
            subtextTitle = `${t('dep.tTermReg', { time: arrTime })}${arrMinsAway !== null ? t('dep.inMin', { n: arrMinsAway <= 0 ? '0' : arrMinsAway }) : ''}${layPause}${leavesFor}${offBr}`;
          } else {
            subtextHtml = `<span>⏱️ ${this.esc(t('dep.atStopSinceShort', { time: arrTime }))}${layMins}</span>`;
            subtextTitle = `${t('dep.tTermAtStop', { time: arrTime })}${layPause}${leavesFor}${offBr}`;
          }
        } else if (dep.originTerminalName) {
          subtextHtml = `<span>⏱️ ${this.esc(t('dep.regulatingAtShort', { name: dep.originTerminalName }))}${dep.originDepartureTime ? ` • ${this.esc(t('dep.leavesAt', { time: dep.originDepartureTime }))}` : ''}</span>`;
          subtextTitle = `${t('dep.tOriginReg', { name: dep.originTerminalName })}${dep.originDepartureTime ? t('dep.tOriginDep', { time: dep.originDepartureTime }) : ''}${t('dep.arrivesHereAt', { time: depTime })}${inDep}${offBr}`;
        } else {
          subtextHtml = `<span>⏱️ ${this.esc(t('dep.regAtTerminal', { time: depTime }))}</span>`;
          subtextTitle = `${t('dep.tRegTerminal', { time: depTime })}${inDep}${offBr}`;
        }
      } else if (isFirstMorning) {
        subtextHtml = `<span>📅 ${this.esc(t('dep.firstMorningSub', { time: clockTime }))}</span>`;
        subtextTitle = t('dep.firstMorningTitle', { time: clockTime });
      } else if (isFirstToday) {
        subtextHtml = `<span>📅 ${this.esc(t('dep.firstTodaySub', { time: clockTime }))}</span>`;
        subtextTitle = t('dep.firstTodayTitle', { time: clockTime });
      } else if (isTomorrow) {
        subtextHtml = `<span>📅 ${this.esc(t('dep.timetableLabel'))} <strong class="sched-strong">${this.esc(t('dep.tomorrowAt', { time: clockTime }))}</strong></span>`;
        subtextTitle = t('dep.tomorrowTitle', { time: clockTime });
      } else if (dep.isRealTime) {
        if (schedTime && isDiff) {
          subtextHtml = `<span>📅 ${this.esc(t('dep.timetableLabel'))} <strong class="sched-strong">${this.esc(schedTime)}</strong> <span class="dep-delay-note ${isDelayedBand ? 'delay' : (isEarlyBand ? 'early' : 'on-time')}">(${this.esc(delayText)})</span></span>`;
          subtextTitle = t(this.rtSourceKey('dep.tRealDiff'), { time: schedTime, delay: delayText });
        } else {
          subtextHtml = `<span>🟢 ${this.esc(t(this.rtSourceKey('dep.realtimeSub')))}</span>`;
          subtextTitle = t(this.rtSourceKey('dep.realtimeTitle'));
        }
      } else if (dep.isEstimated) {
        if (dep.delaySource === 'upstream_propagated' && schedTime) {
          subtextHtml = `<span>⚡ ${this.esc(t('dep.estUpstreamSub', { time: schedTime, delay: delayText }))}</span>`;
          subtextTitle = t('dep.estUpstreamTitle', { time: schedTime, delay: delayText });
        } else {
          subtextHtml = `<span>⚡ ${this.esc(t('dep.estSub'))}</span>`;
          subtextTitle = t('dep.estTitle');
        }
      } else {
        subtextHtml = `<span>📅 ${this.esc(t('dep.schedSub'))}</span>`;
        subtextTitle = t('dep.schedTitle');
      }

      const safePillClass = /^[a-z0-9_-]+$/i.test(String(pillClass || '')) ? pillClass : 'scheduled';
      const effectiveLineId = dep.lineId || fallbackLineId;
      const linePrefix = effectiveLineId ? t('dep.linePrefix', { id: effectiveLineId }) : '';
      const etaSuffix = minsText ? `, ${minsText}` : '';
      const lineBadgeHtml = (showLineBadge && dep.lineId)
        ? `<span class="line-badge-sm">${this.esc(dep.lineId)}</span>`
        : '';

      return `
        <div class="departure-item ${idx === 0 ? 'highlight-next' : ''} ${hasActiveBus ? 'clickable-bus-dep' : ''}"
             data-vehicle-id="${this.esc(resolvedVehicleId)}"
             data-bus-lat="${this.esc(resolvedLat)}"
             data-bus-lon="${this.esc(resolvedLon)}"
             data-stop-seq="${this.esc(stopSeq || '')}"
             data-stop-id="${this.esc(stopId || '')}"
             data-dep-index="${idx}"
             ${hasActiveBus ? 'tabindex="0" role="button"' : 'role="group"'}
             aria-label="${this.esc(t(hasActiveBus ? 'dep.ariaLocate' : 'dep.ariaPlain', { prefix: linePrefix, time: depTime, dest: cleanDest, eta: etaSuffix }))}"
             title="${hasActiveBus ? this.esc(t('dep.locateTitle')) : ''}">
          <div class="dep-time-group">
            <div class="dep-time-row">
              <span class="dep-clock">${this.esc(depTime)}</span>
              ${isRegulating
                ? `<span class="dep-regulating-pill" title="${this.esc(regBadgeTitle)}">${this.esc(regBadgeText)}</span>`
                : (isDiff ? `<span class="dep-sched-pill" title="${this.esc(t('dep.officialTitle', { time: schedTime }))}">${this.esc(t('dep.officialPill', { time: schedTime }))}</span>` : '')}
              ${(!isParkedAtTerminal && tagLabel) ? `<span class="dep-tag-sub ${(isFirstMorning || isFirstToday) ? 'first-service' : ''}" title="${this.esc(tagLabel)}">${this.esc(tagLabel)}</span>` : ''}
              ${this.platformChip(dep)}
              ${this.accessibleChip(dep)}
              ${this.turnaroundDelayChip(dep)}
            </div>
            ${showDestination ? `<div class="dep-dest" title="${this.esc(t('dep.towards'))} ${this.esc(cleanDest)}">
              ${lineBadgeHtml}
              ${this.esc(t('dep.towards'))} <strong>${this.esc(cleanDest)}</strong>
            </div>` : ''}
            <div class="dep-time-sub" title="${this.esc(subtextTitle)}">
              ${subtextHtml}
            </div>
          </div>
          <div class="dep-status">
            <span class="dep-mins${(isFirstMorning || isFirstToday) ? ' is-first-service' : (isTomorrow ? ' is-tomorrow' : '')}">${this.esc(minsText)}</span>
            <span class="dep-delay-pill ${safePillClass}" title="${this.esc((dep.isEstimated && rawDelayMins >= 2) ? pillLabel : (dep.delayBadgeText || pillLabel))}">
              ${this.esc(pillLabel)}
            </span>
            ${hasActiveBus ? `
              <span class="dep-map-cta">
                <svg width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><circle cx="12" cy="12" r="10"/><polygon points="12 8 8 12 12 16 12 8"/></svg>
                ${this.esc(t('dep.viewMap'))}
              </span>
            ` : ''}
          </div>
        </div>
      `;
    }).join('');

    const footerHint = departures.length > 5 ? `
      <div class="dep-scroll-footer" style="text-align: center; padding: 0.6rem 0.5rem; font-size: 0.72rem; color: var(--text-muted); border-top: 1px dashed var(--border-subtle); margin-top: 0.25rem;">
        📜 ${this.esc(t('dep.footer'))}
      </div>
    ` : '';

    return itemsHtml + footerHint;
  }

  renderDeparturesInto(containerId, badgeId, departures) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const container = document.getElementById(containerId);
    const badge = document.getElementById(badgeId);
    if (!container) return;

    if (badge) badge.textContent = t(departures.length === 1 ? 'dep.countOne' : 'dep.count', { n: departures.length });

    if (!departures || departures.length === 0) {
      container.innerHTML = `
        <div class="departure-item" style="justify-content: center; color: var(--text-muted); font-size: 0.8rem; padding: 1.25rem;">
          ${this.esc(t('dep.none'))}
        </div>
      `;
      return;
    }

    const targetStopSeq = this.activeLineData?.targetStop?.seq || null;
    const targetStopId = this.targetStopId || this.activeLineData?.targetStop?.id || null;
    const targetStop = (this.activeLineData?.stops || []).find(s => String(s.id) === String(targetStopId)) || this.activeLineData?.targetStop || null;
    const cancelledBanner = targetStop?.isCancelled ? `
      <div class="cancelled-stop-banner">
        <span class="cancelled-stop-banner-icon">⚠️</span>
        <div><strong>${this.esc(t('dep.cancelledTitle'))}</strong> ${this.esc(t('dep.cancelledText'))}</div>
      </div>
    ` : '';

    container.innerHTML = cancelledBanner + this.buildDepartureRowsHtml(departures, {
      stopSeq: targetStopSeq,
      stopId: targetStopId,
      showLineBadge: false,
      showDestination: this.activeDirection === 'both' || this.activeLineData?.direction === 'both',
      fallbackLineId: this.activeLineId || ''
    });
  }

  // ==========================================
  // 4. TELEMETRY COCKPIT & VEHICLE SWITCHER
  // ==========================================

  renderTelemetryCockpit(lineData, targetData = null) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    this._lastCockpitLineData = lineData;
    this._lastCockpitTargetData = targetData;
    const buses = lineData.activeBuses || [];
    const bar = document.getElementById('telemetry-vehicles-bar');
    const chipsContainer = document.getElementById('telemetry-vehicles-chips');

    if (buses.length > 0) {
      if (bar) bar.style.display = 'flex';

      const activeBus = buses.find(b => String(b.tripId || b.vehicleId) === String(this.selectedVehicleId)) || buses[0];
      this.selectedVehicleId = activeBus.tripId || activeBus.vehicleId;

      if (chipsContainer) {
        chipsContainer.innerHTML = buses.map((b, idx) => {
          const isSelected = String(b.tripId || b.vehicleId) === String(this.selectedVehicleId);
          const isGhost = Boolean(b.isGhostVehicle || (b.vehicleId && String(b.vehicleId).startsWith('EST_')) || b.isTheoretical);
          const label = isGhost ? t('veh.chipTimetableOnly', { time: b.departureTime || t('veh.chipTimetable') }) : (b.vehicleId ? `Bus #${b.vehicleId}` : `Bus ${idx + 1}`);
          const isParked = b.isTerminalLayover;
          const chipClass = `telemetry-bus-chip ${isSelected ? 'active' : ''} ${isGhost ? 'ghost-chip' : ''}`;
          return `
            <button type="button" class="${chipClass}" data-bus-trip="${this.esc(b.tripId || b.vehicleId)}">
              <span>${isGhost ? '⚡' : (isParked ? '🅿️' : '🚌')}</span>
              <span>${this.esc(label)}</span>
              <span style="font-size:0.68rem; opacity:0.8;">(${this.esc(b.toStop || b.destination || t('veh.chipOnLine'))})</span>
            </button>
          `;
        }).join('');

        if (!chipsContainer._hasChipDelegation) {
          chipsContainer._hasChipDelegation = true;
          chipsContainer.addEventListener('click', (e) => {
            const btn = e.target.closest('.telemetry-bus-chip');
            if (!btn) return;
            e.preventDefault();
            this.selectedVehicleId = btn.getAttribute('data-bus-trip');
            if (this._lastCockpitLineData) {
              this.renderTelemetryCockpit(this._lastCockpitLineData, this._lastCockpitTargetData);
            }
            this.mapController?.highlightBus(this.selectedVehicleId, true);
          });
        }
      }

      this.renderTelemetryFields(activeBus, lineData, targetData);
    } else {
      if (bar) bar.style.display = 'none';
      this.renderTelemetryFields(null, lineData, targetData);
    }
  }

  setTelemetryExpanded(open) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const toggle = document.getElementById('telemetry-toggle');
    const body = document.getElementById('telemetry-body');
    const card = document.getElementById('telemetry-card');
    const label = document.getElementById('telemetry-toggle-label');
    if (toggle) toggle.setAttribute('aria-expanded', open ? 'true' : 'false');
    if (body) body.hidden = !open;
    if (card) card.classList.toggle('is-collapsed', !open);
    if (label) label.textContent = open ? t('veh.hideDetails') : t('veh.showDetails');
  }

  renderTelemetryFields(b, lineData, targetData = null) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const coordsEl = document.getElementById('telemetry-coords');
    const bearingEl = document.getElementById('telemetry-bearing');
    const speedEl = document.getElementById('telemetry-speed');
    const segmentEl = document.getElementById('telemetry-segment');
    const etaNextEl = document.getElementById('telemetry-eta-next');
    const tripStartEl = document.getElementById('telemetry-trip-start');
    const progressFill = document.getElementById('telemetry-progress-bar');
    const progressText = document.getElementById('telemetry-progress-text');
    const statusBadge = document.getElementById('telemetry-status-badge');
    const radarDot = document.getElementById('telemetry-radar-dot');
    const ghostNoticeEl = document.getElementById('telemetry-ghost-notice');

    const isGhostBus = Boolean(b && (b.isGhostVehicle || (b.vehicleId && String(b.vehicleId).startsWith('EST_')) || b.isTheoretical));

    if (ghostNoticeEl) {
      ghostNoticeEl.style.display = isGhostBus ? 'flex' : 'none';
    }

    if (!b) {
      const nextTime = targetData?.nextBus?.departureTime || lineData?.serviceStatus?.firstServiceTomorrow || '06:45';
      const targetName = targetData?.targetStop?.name || t('stop.fallbackName');
      if (coordsEl) coordsEl.textContent = t('veh.noBuses');
      if (bearingEl) bearingEl.textContent = '--';
      if (speedEl) speedEl.textContent = t('veh.stopped');
      if (segmentEl) segmentEl.textContent = t('veh.outOfHours');
      if (etaNextEl) etaNextEl.textContent = t('veh.passAt', { name: targetName, time: nextTime });
      if (tripStartEl) { tripStartEl.textContent = '--'; tripStartEl.removeAttribute('title'); }
      if (progressFill) progressFill.style.width = '0%';
      if (progressText) progressText.textContent = '0%';
      if (statusBadge) { 
        statusBadge.textContent = t('veh.night'); 
        statusBadge.className = 'telemetry-status-badge night'; 
      }
      if (radarDot) radarDot.className = 'telemetry-live-radar night';
      return;
    }

    const isGhost = isGhostBus;
    const isEst = Boolean(b.isEstimated);

    if (coordsEl) coordsEl.textContent = isGhost
      ? t('veh.theoPos', { lat: `${b.lat.toFixed(5)}°`, lon: `${b.lon.toFixed(5)}°` })
      : (b.coordinatesFormatted || `${b.lat.toFixed(5)}° N, ${b.lon.toFixed(5)}° E`);
    if (bearingEl) bearingEl.textContent = `${b.compass?.label || 'N/A'} (${b.bearing || 0}°)`;
    // Speed honesty: only show a km/h figure for a real finite measurement;
    // synthetic/estimated vehicles or a missing speed read as unknown, never a
    // fabricated number. Source-side fabrication (mataroSiriClient.js:319) is
    // fixed separately.
    const cockpitHasSpeed = b.speedKmh !== undefined && b.speedKmh !== null && Number.isFinite(Number(b.speedKmh));
    if (speedEl) speedEl.textContent = (isGhost || (isEst && !cockpitHasSpeed))
      ? t('veh.speedEst')
      : (cockpitHasSpeed ? `${Math.round(Number(b.speedKmh))} km/h` : t('veh.noData'));
    if (segmentEl) segmentEl.textContent = `${b.fromStop || t('veh.origin')} ➔ ${b.toStop || t('common.destination')}`;
    if (etaNextEl) etaNextEl.textContent = b.secondsToNextStop ? `~${Math.round(b.secondsToNextStop / 60)} min (${b.toStop})` : `${b.toStop || t('veh.enRoute')}`;
    if (tripStartEl) {
      // The feed never reports when a trip started. A timetable-only bus has
      // its departure; a live one carries the trip the server matched from its
      // reported delay. Both are timetable times, so both say so.
      const startTime = b.departureTime || b.tripStartTime;
      const startStop = b.tripStartStop || b.origin || '';
      if (startTime) {
        tripStartEl.textContent = t('veh.tripStartSched', { time: startTime });
        tripStartEl.title = startStop ? t('veh.tripStartTitleFrom', { stop: startStop, time: startTime }) : t('veh.tripStartTitle', { time: startTime });
      } else if (b.isTerminalLayover) {
        tripStartEl.textContent = t('veh.atTerminus');
        tripStartEl.title = t('veh.atTerminusTitle');
      } else {
        tripStartEl.textContent = t('veh.noData');
        tripStartEl.title = t('veh.noTripTitle');
      }
    }
    
    const prog = Math.min(100, Math.max(0, b.totalProgress || 0));
    if (progressFill) progressFill.style.width = `${prog}%`;
    if (progressText) progressText.textContent = `${prog}%`;

    if (statusBadge) {
      if (isGhost) {
        statusBadge.textContent = t('veh.ghostBadge');
        statusBadge.className = 'telemetry-status-badge ghost';
      } else {
        statusBadge.textContent = b.statusText || (b.isTerminalLayover ? t('veh.layover') : isEst ? t('veh.estimated') : t('veh.gpsLive'));
        statusBadge.className = `telemetry-status-badge ${isEst ? 'estimated' : ''}`;
      }
    }

    if (radarDot) {
      radarDot.className = `telemetry-live-radar ${isGhost ? 'ghost' : (isEst ? 'dead-zone' : '')}`;
    }
  }

  // ==========================================
  // 5. ROUTE PROGRESSION TIMELINE (UNIVERSAL)
  // ==========================================

  _computeTimelineStopState(stop, idx, activeTargetId, buses, primaryBus) {
    const sId = String(stop.id || stop.mouteStopId || stop.code);
    const isTarget = sId === String(activeTargetId);
    const busOnStop = buses.find(b => b.fromSeq === stop.seq || b.toSeq === stop.seq);
    const isPassed = Boolean(primaryBus && stop.seq < (primaryBus.fromSeq || 0));

    let nodeClass = 'step-node';
    let iconContent = `${stop.seq || idx + 1}`;

    if (busOnStop) {
      nodeClass += ' has-bus';
      iconContent = '🚌';
    } else if (isPassed) {
      nodeClass += ' passed';
      iconContent = '✓';
    } else if (isTarget) {
      nodeClass += ' target';
      iconContent = '⭐';
    }

    return { sId, isPassed, nodeClass, iconContent };
  }

  _filterTimelineBusesForDirection(activeBuses, dir) {
    const dirNamePrefix = (dir.name || '').toLowerCase().substring(0, 8);
    return activeBuses.filter(
      b => String(b.direction) === String(dir.dirId)
        || (b.destination && dirNamePrefix && b.destination.toLowerCase().includes(dirNamePrefix))
    );
  }

  _patchTimelineTrack(track, stops, activeTargetId, buses, existingSteps = null) {
    const stepEls = existingSteps || track.querySelectorAll('.corridor-step');
    const primaryBus = buses[0] || null;

    stops.forEach((s, idx) => {
      const stepEl = stepEls[idx];
      if (!stepEl) return;
      const { isPassed, nodeClass, iconContent } = this._computeTimelineStopState(
        s, idx, activeTargetId, buses, primaryBus
      );

      const expectedClass = `corridor-step ${isPassed ? 'passed' : ''}`;
      if (stepEl.className !== expectedClass) stepEl.className = expectedClass;

      const nodeEl = stepEl.querySelector('.step-node');
      if (nodeEl) {
        if (nodeEl.className !== nodeClass) nodeEl.className = nodeClass;
        const span = nodeEl.querySelector('span');
        if (span && span.textContent !== iconContent) span.textContent = iconContent;
      }
    });
    this.updateTimelineScrollButtons(track);
  }

  _buildTimelineTrackWrapperHtml(stops, activeTargetId, buses, t) {
    const primaryBus = buses[0] || null;
    const stepsHtml = stops.map((s, idx) => {
      const { sId, isPassed, nodeClass, iconContent } = this._computeTimelineStopState(
        s, idx, activeTargetId, buses, primaryBus
      );

      return `
        <div class="corridor-step ${isPassed ? 'passed' : ''}" data-target-id="${this.esc(sId)}" style="cursor:pointer;" title="${this.esc(t('timeline.pinStop', { name: s.name }))}">
          <div class="${nodeClass}">
            <span>${this.esc(iconContent)}</span>
          </div>
          <div class="step-info">
            <span class="step-name">${this.esc(s.name)}</span>
            <span class="step-zone">#${this.esc(s.seq || idx + 1)} • ${this.esc(s.zone || t('stop.fallbackName'))}</span>
          </div>
        </div>
      `;
    }).join('');

    return `
      <div class="corridor-timeline-wrapper">
        <button type="button" class="btn-timeline-scroll btn-timeline-scroll-left" title="${this.esc(t('timeline.scrollLeft'))}" aria-label="${this.esc(t('timeline.scrollLeft'))}">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="15 18 9 12 15 6"/></svg>
        </button>
        <div class="corridor-timeline-track">
          ${stepsHtml}
        </div>
        <button type="button" class="btn-timeline-scroll btn-timeline-scroll-right" title="${this.esc(t('timeline.scrollRight'))}" aria-label="${this.esc(t('timeline.scrollRight'))}">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6"/></svg>
        </button>
      </div>
    `;
  }

  renderRouteTimeline(lineData, activeTargetId) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const container = document.getElementById('corridor-timeline-container');
    const titleEl = document.getElementById('corridor-title-text');

    if (titleEl) {
      titleEl.textContent = t('timeline.title', { code: lineData.code || lineData.id || '', name: lineData.name || '' });
    }

    if (!container) return;

    const isBoth = this.activeDirection === 'both' || lineData.direction === 'both';
    const allDirs = (isBoth && lineData.allDirections && lineData.allDirections.length > 1) 
      ? lineData.allDirections 
      : ((isBoth && lineData.secondaryStops && lineData.secondaryStops.length > 0)
          ? [
              { dirId: '1', name: lineData.directionName || t('timeline.dir1'), stops: lineData.stops || [] },
              { dirId: '0', name: t('timeline.dir2'), stops: lineData.secondaryStops || [] }
            ]
          : null);

    const routeKey = `${lineData.id || this.activeLineId}_${this.activeDirection}`;

    if (isBoth && allDirs && allDirs.length > 1) {
      container.classList.add('multi-dir-grid');
      const activeBuses = lineData.activeBuses || [];
      const existingTracks = container.querySelectorAll('.corridor-timeline-track');
      const savedScrolls = Array.from(existingTracks).map(tr => tr.scrollLeft);

      const existingTrackSteps = existingTracks.length === allDirs.length && container.dataset.routeKey === routeKey
        ? allDirs.map((d, dIdx) => {
            const track = existingTracks[dIdx];
            const dirStops = d.stops || [];
            if (!track) return null;
            const stepEls = track.querySelectorAll('.corridor-step');
            return stepEls.length === dirStops.length ? stepEls : null;
          })
        : null;

      // In-place DOM update when tracking the same multi-direction route
      if (existingTrackSteps && existingTrackSteps.every(Boolean)) {
        allDirs.forEach((d, dIdx) => {
          const dirStops = d.stops || [];
          const dirBuses = this._filterTimelineBusesForDirection(activeBuses, d);
          this._patchTimelineTrack(existingTracks[dIdx], dirStops, activeTargetId, dirBuses, existingTrackSteps[dIdx]);
        });
        return;
      }

      container.dataset.routeKey = routeKey;
      container.innerHTML = allDirs.map((d, dIdx) => {
        const dirStops = d.stops || [];
        const dirBuses = this._filterTimelineBusesForDirection(activeBuses, d);

        return `
          <div class="timeline-dir-section">
            <div class="timeline-dir-header">
              <div class="timeline-dir-header-title">
                <span class="timeline-dir-icon">${dIdx === 0 ? '➔' : '⬅'}</span>
                <strong>${this.esc(d.name)}</strong>
                <span class="timeline-dir-badge">${this.esc(t('stops.count', { n: dirStops.length }))}</span>
              </div>
              <button type="button" class="btn-timeline-select-dir" data-dir-id="${this.esc(d.dirId)}" title="${this.esc(t('timeline.onlyDirTitle', { name: d.name }))}">
                <span>${this.esc(t('timeline.onlyDir'))}</span>
                <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6"/></svg>
              </button>
            </div>
            ${this._buildTimelineTrackWrapperHtml(dirStops, activeTargetId, dirBuses, t)}
          </div>
        `;
      }).join('');

      const newTracks = container.querySelectorAll('.corridor-timeline-track');
      newTracks.forEach((tr, idx) => {
        if (savedScrolls[idx]) tr.scrollLeft = savedScrolls[idx];
        this.updateTimelineScrollButtons(tr);
      });
    } else {
      container.classList.remove('multi-dir-grid');
      const stops = lineData.stops || [];
      if (stops.length === 0) return;

      const activeBuses = lineData.activeBuses || [];
      const existingTrack = container.querySelector('.corridor-timeline-track');
      const existingSteps = existingTrack ? existingTrack.querySelectorAll('.corridor-step') : [];

      // In-place DOM update when tracking the same line & direction (zero DOM destruction, preserves scrollLeft completely)
      if (existingTrack && existingSteps.length === stops.length && container.dataset.routeKey === routeKey) {
        this._patchTimelineTrack(existingTrack, stops, activeTargetId, activeBuses, existingSteps);
        return;
      }

      // Initial or route-change render: preserve prior scroll position if any
      const savedScroll = existingTrack ? existingTrack.scrollLeft : 0;
      container.dataset.routeKey = routeKey;
      container.innerHTML = this._buildTimelineTrackWrapperHtml(stops, activeTargetId, activeBuses, t);

      const newTrack = container.querySelector('.corridor-timeline-track');
      if (newTrack) {
        if (savedScroll > 0) newTrack.scrollLeft = savedScroll;
        this.updateTimelineScrollButtons(newTrack);
      }
    }
  }

  updateTimelineScrollButtons(track) {
    if (!track) return;
    const wrapper = track.closest('.corridor-timeline-wrapper');
    if (!wrapper) return;
    const leftBtn = wrapper.querySelector('.btn-timeline-scroll-left');
    const rightBtn = wrapper.querySelector('.btn-timeline-scroll-right');
    const canScroll = track.scrollWidth > track.clientWidth + 2;
    if (leftBtn) {
      const atStart = track.scrollLeft <= 5 || !canScroll;
      leftBtn.classList.toggle('is-disabled', atStart);
    }
    if (rightBtn) {
      const atEnd = Math.ceil(track.scrollLeft + track.clientWidth) >= (track.scrollWidth - 5) || !canScroll;
      rightBtn.classList.toggle('is-disabled', atEnd);
    }
  }

  // ==========================================
  // 6. STOPS BROWSER & SELECTOR (UNIVERSAL)
  // ==========================================

  populateSelect(selectId, lineDataOrStops, selectedId) {
    const select = document.getElementById(selectId);
    if (!select) return;

    // Avoid rebuilding <select> options on 20-30s polling ticks when the stop
    // list hasn't changed, which otherwise snaps shut an open native dropdown.
    const lang = window.ArriboI18n?.lang || 'ca';
    let fp = `${lang}|${this.activeLineId}|${this.activeDirection}|`;
    if (lineDataOrStops && typeof lineDataOrStops === 'object' && !Array.isArray(lineDataOrStops)) {
      const sArr = lineDataOrStops.stops || [];
      fp += `${sArr.length}:${sArr[0]?.id || sArr[0]?.code || ''}:${sArr[sArr.length - 1]?.id || sArr[sArr.length - 1]?.code || ''}:${(lineDataOrStops.allDirections || []).length}`;
    } else if (Array.isArray(lineDataOrStops)) {
      fp += `${lineDataOrStops.length}:${lineDataOrStops[0]?.id || lineDataOrStops[0]?.code || ''}`;
    }
    if (select._lastPopulateFp === fp) {
      if (selectedId !== undefined && selectedId !== null && select.value !== String(selectedId)) {
        select.value = String(selectedId);
      }
      return;
    }
    select._lastPopulateFp = fp;

    if (lineDataOrStops && typeof lineDataOrStops === 'object' && !Array.isArray(lineDataOrStops)) {
      const lineData = lineDataOrStops;
      const isBoth = this.activeDirection === 'both' || lineData.direction === 'both';
      const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
      const allDirs = (isBoth && lineData.allDirections && lineData.allDirections.length > 1) 
        ? lineData.allDirections 
        : ((isBoth && lineData.secondaryStops && lineData.secondaryStops.length > 0)
            ? [
                { dirId: '1', name: lineData.directionName || t('timeline.dir1'), stops: lineData.stops || [] },
                { dirId: '0', name: t('timeline.dir2'), stops: lineData.secondaryStops || [] }
              ]
            : null);

      if (isBoth && allDirs) {
        const prefDir = this._lastSingleDir ? String(this._lastSingleDir) : null;
        const hasPrefMatch = prefDir && allDirs.some(d => String(d.dirId ?? d.id) === prefDir && (d.stops || []).some(s => String(s.mouteStopId || s.id || s.code) === String(selectedId)));
        let selectedAssigned = false;
        select.innerHTML = allDirs.map(d => {
          const dId = String(d.dirId ?? d.id ?? '');
          const dirName = d.name || t('app.dirN', { id: d.dirId });
          const options = (d.stops || []).map(s => {
            const id = String(s.mouteStopId || s.id || s.code);
            const isSel = !selectedAssigned && id === String(selectedId) && (!hasPrefMatch || dId === prefDir);
            if (isSel) selectedAssigned = true;
            return `<option value="${id}" ${isSel ? 'selected' : ''}>#${s.seq || ''} ${this.esc(s.name)}</option>`;
          }).join('');
          return `<optgroup label="${this.esc(dirName)}">${options}</optgroup>`;
        }).join('');
        return;
      }

      const stops = lineData.stops || [];
      select.innerHTML = stops.map(s => {
        const id = String(s.mouteStopId || s.id || s.code);
        const isSel = id === String(selectedId);
        return `<option value="${id}" ${isSel ? 'selected' : ''}>#${s.seq || ''} ${this.esc(s.name)}</option>`;
      }).join('');
      return;
    }

    const stops = Array.isArray(lineDataOrStops) ? lineDataOrStops : [];
    select.innerHTML = stops.map(s => {
      const id = String(s.mouteStopId || s.id || s.code);
      const isSel = id === String(selectedId);
      return `<option value="${id}" ${isSel ? 'selected' : ''}>#${s.seq || ''} ${this.esc(s.name)}</option>`;
    }).join('');
  }

  setStopsViewMode(mode) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    this.stopsViewMode = mode;
    const listBtn = document.getElementById('btn-stops-mode-list');
    const schematicBtn = document.getElementById('btn-stops-mode-schematic');
    const schedBtn = document.getElementById('btn-stops-mode-schedule');
    const listScroll = document.getElementById('stops-list-scroll');
    const schematicScroll = document.getElementById('stops-schematic-scroll');
    const schedScroll = document.getElementById('stops-schedule-scroll');
    const searchWrapper = document.querySelector('.stops-search-wrapper');
    const searchInput = document.getElementById('stop-search-input');

    const setActive = (btn, on) => {
      if (!btn) return;
      btn.classList.toggle('active', on);
      btn.setAttribute('aria-selected', on ? 'true' : 'false');
    };
    setActive(schematicBtn, mode === 'schematic');
    setActive(listBtn, mode === 'list');
    setActive(schedBtn, mode === 'schedule');

    if (mode === 'schedule') {
      if (listScroll) listScroll.style.display = 'none';
      if (schematicScroll) schematicScroll.style.display = 'none';
      if (schedScroll) schedScroll.hidden = false;
      if (searchWrapper) searchWrapper.hidden = true;
      this.loadLineSchedule();
      return;
    }

    if (schedScroll) schedScroll.hidden = true;
    if (searchWrapper) searchWrapper.hidden = false;

    if (mode === 'schematic') {
      if (listScroll) listScroll.style.display = 'none';
      if (schematicScroll) schematicScroll.style.display = 'block';
      if (searchInput) {
        searchInput.style.display = 'block';
        searchInput.placeholder = t('stops.searchSchematic');
        if (searchInput.value) this.filterSchematicStops(searchInput.value.toLowerCase().trim());
      }
      this.renderSchematicThermometer(this.activeLineData, this.activeLineId);
    } else {
      if (schematicScroll) schematicScroll.style.display = 'none';
      if (listScroll) listScroll.style.display = 'block';
      if (this.activeLineData) {
        this.renderStopsBrowser(this.activeLineData, this.activeLineId);
      }
      if (searchInput) {
        searchInput.style.display = 'block';
        searchInput.placeholder = t('stops.searchList');
        if (searchInput.value) this.filterListStops(searchInput.value.toLowerCase().trim());
      }
    }
  }

  isMapWidthExpanded() {
    const explorerGrid = document.querySelector('.explorer-grid');
    return Boolean(explorerGrid && explorerGrid.classList.contains('expanded-width'));
  }

  getActiveScheduleContainer() {
    return this.isMapWidthExpanded()
      ? document.getElementById('stops-schedule-scroll')
      : document.getElementById('line-schedule-under-map');
  }

  syncSchedulePlacement() {
    const expanded = this.isMapWidthExpanded();
    const underCard = document.getElementById('line-schedule-card');
    const schedTabBtn = document.getElementById('btn-stops-mode-schedule');
    if (underCard) underCard.hidden = expanded;
    if (schedTabBtn) schedTabBtn.hidden = !expanded;
    if (!expanded && this.stopsViewMode === 'schedule') {
      this.setStopsViewMode('schematic');
    }
    if (this._scheduleData) {
      this.renderLineSchedule();
    }
  }

  async loadLineSchedule(stopId = null) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const box = this.getActiveScheduleContainer();
    if (!box || !this.activeLineId) return;
    const reqStop = stopId !== null ? String(stopId) : (this._scheduleStopId || '');
    const reqLine = this.activeLineId;
    if (
      this._scheduleData &&
      this._scheduleData._reqLine === reqLine &&
      (this._scheduleData._reqStop ?? '') === reqStop &&
      this._scheduleStopId === reqStop
    ) {
      this._scheduleReq?.cancel();
      this.renderLineSchedule();
      return;
    }
    this._scheduleStopId = reqStop;
    this._scheduleReq ||= this._createRequest();
    const reqSeq = (this._scheduleSeq = (this._scheduleSeq || 0) + 1);
    box.innerHTML = `<div class="sched-empty">${this.esc(t('schedule.loading'))}</div>`;
    try {
      const qs = reqStop ? `?stopId=${encodeURIComponent(reqStop)}` : '';
      const json = await this._scheduleReq.json(`/api/line/${encodeURIComponent(reqLine)}/schedule${qs}`);
      if (this._scheduleSeq !== reqSeq || this.activeLineId !== reqLine || this._scheduleStopId !== reqStop) return;
      const targetBox = this.getActiveScheduleContainer();
      if (!targetBox) return;
      if (!json?.success || !json.data || !Array.isArray(json.data.directions) || json.data.directions.length === 0) {
        targetBox.innerHTML = `<div class="sched-empty">${this.esc(t('schedule.unavailable'))}</div>`;
        return;
      }
      json.data._reqLine = reqLine;
      json.data._reqStop = reqStop;
      this._scheduleData = json.data;
      if (!this._scheduleDayType) {
        this._scheduleDayType = json.data.todayDayType || 'weekday';
      }
      if (!this._scheduleDir || !json.data.directions.some(d => String(d.direction) === String(this._scheduleDir))) {
        const matchActive = json.data.directions.find(d => String(d.direction) === String(this.activeDirection));
        this._scheduleDir = String((matchActive || json.data.directions[0]).direction);
      }
      this.renderLineSchedule();
    } catch (err) {
      if (err?.name === 'AbortError') return;
      const targetBox = this.getActiveScheduleContainer();
      if (this._scheduleSeq === reqSeq && this.activeLineId === reqLine && this._scheduleStopId === reqStop && targetBox) {
        targetBox.innerHTML = `<div class="sched-empty">${this.esc(t('schedule.unavailable'))}</div>`;
      }
    }
  }

  renderLineSchedule() {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const box = this.getActiveScheduleContainer();
    const data = this._scheduleData;
    if (!box || !data || !Array.isArray(data.directions) || data.directions.length === 0) return;

    const dirObj = data.directions.find(d => String(d.direction) === String(this._scheduleDir)) || data.directions[0];
    const dayKey = this._scheduleDayType || data.todayDayType || 'weekday';
    const dayInfo = (dirObj.days && dirObj.days[dayKey]) || { times: [], count: 0 };

    const dayOrder = [
      { key: 'weekday', label: t('schedule.weekdayShort') },
      { key: 'saturday', label: t('schedule.saturday') },
      { key: 'sunday', label: t('schedule.sundayShort') }
    ];

    const dayTabsHtml = dayOrder.map(d => {
      const cnt = dirObj.days?.[d.key]?.count || 0;
      const active = d.key === dayKey ? ' active' : '';
      return `<button type="button" class="sched-seg-btn${active}" data-sched-day="${d.key}"><span>${this.esc(d.label)}</span><span class="sched-seg-count">${cnt}</span></button>`;
    }).join('');

    const dirOptionsHtml = data.directions.map(d => {
      const sel = String(d.direction) === String(dirObj.direction) ? ' selected' : '';
      return `<option value="${this.esc(String(d.direction))}"${sel}>→ ${this.esc(this.localizeDirName(d.name || d.direction))}</option>`;
    }).join('');

    const selStopId = dirObj.selectedStop?.id ? String(dirObj.selectedStop.id) : '';
    const stopOptionsHtml = (dirObj.stops || []).map((st, idx) => {
      const sel = String(st.id) === selStopId ? ' selected' : '';
      return `<option value="${this.esc(String(st.id))}"${sel}>#${idx + 1} ${this.esc(st.name)}</option>`;
    }).join('');

    let headwayText = '—';
    if (dayInfo.avgHeadwayMin) {
      const mins = Math.round(dayInfo.avgHeadwayMin);
      if (mins >= 60) {
        const h = Math.floor(mins / 60);
        const rem = mins % 60;
        headwayText = rem > 0 ? t('schedule.everyHM', { h, m: rem }) : t('schedule.everyH', { h });
      } else {
        headwayText = t('schedule.everyMin', { m: mins });
      }
    }

    const kpisHtml = `
      <div class="sched-kpis">
        <div class="sched-kpi"><span class="sched-kpi-label">${this.esc(t('schedule.first'))}</span><span class="sched-kpi-val">${this.esc(dayInfo.first || '—')}</span></div>
        <div class="sched-kpi"><span class="sched-kpi-label">${this.esc(t('schedule.last'))}</span><span class="sched-kpi-val">${this.esc(dayInfo.last || '—')}</span></div>
        <div class="sched-kpi"><span class="sched-kpi-label">${this.esc(t('schedule.trips'))}</span><span class="sched-kpi-val">${dayInfo.count || 0}</span></div>
        <div class="sched-kpi"><span class="sched-kpi-label">${this.esc(t('schedule.headway'))}</span><span class="sched-kpi-val">${this.esc(headwayText)}</span></div>
      </div>`;

    let expiredHtml = '';
    if (data.cutoverWarning) {
      const cw = data.cutoverWarning;
      const lang = window.ArriboI18n?.getLang?.() || 'ca';
      const msg = (cw.notices && (cw.notices[lang] || cw.notices.ca))
        || t(cw.noticeKey || 'schedule.cutoverNote', {
          agency: data.agency || '',
          date: cw.effectiveDate || '',
          feed: cw.feedLabel || 'GTFS'
        });
      const safeRefUrl = /^https?:\/\//i.test(String(cw.referenceUrl || '')) ? this.safeUrl(cw.referenceUrl) : '';
      const linkHtml = safeRefUrl
        ? ` <a class="sched-note-link" href="${safeRefUrl}" target="_blank" rel="noopener noreferrer">${this.esc(t('schedule.cutoverOfficialLink'))}</a>`
        : '';
      expiredHtml = `<div class="sched-note sched-note-cutover">${this.esc(msg)}${linkHtml}</div>`;
    } else if (data.calendarExpired) {
      expiredHtml = `<div class="sched-note">${this.esc(t('schedule.expiredNote'))}</div>`;
    }

    let gridHtml = '';
    const times = Array.isArray(dayInfo.times) ? dayInfo.times : [];
    if (times.length === 0) {
      gridHtml = `<div class="sched-empty">${this.esc(t('schedule.noService'))}</div>`;
    } else {
      const now = new Date();
      const nowMins = now.getHours() * 60 + now.getMinutes();
      const highlightToday = dayKey === data.todayDayType;
      let nextIdx = -1;
      if (highlightToday) {
        nextIdx = times.findIndex(hhmm => {
          const [h, m] = hhmm.split(':').map(Number);
          return Number.isFinite(h) && Number.isFinite(m) && (h * 60 + m) >= nowMins;
        });
      }
      const byHour = [];
      const hourMap = new Map();
      times.forEach((hhmm, idx) => {
        const hh = hhmm.slice(0, 2);
        if (!hourMap.has(hh)) {
          const row = { hh, items: [] };
          hourMap.set(hh, row);
          byHour.push(row);
        }
        hourMap.get(hh).items.push({ hhmm, isNext: idx === nextIdx });
      });
      const multiCol = !this.isMapWidthExpanded() && byHour.length >= 6 ? ' sched-grid-wide' : '';
      gridHtml = `<div class="sched-grid${multiCol}">${byHour.map(row => `
        <div class="sched-hour-row">
          <span class="sched-hour-label">${this.esc(row.hh)}h</span>
          <div class="sched-mins">${row.items.map(it =>
            `<span class="sched-time-chip${it.isNext ? ' is-next' : ''}"${it.isNext ? ` title="${this.esc(t('schedule.nextBadge'))}"` : ''}>${this.esc(it.hhmm)}</span>`
          ).join('')}</div>
        </div>`).join('')}</div>`;
    }

    const dirControlHtml = data.directions.length > 1
      ? `<div class="sched-field">
          <label class="sched-field-label" for="sched-dir-select">${this.esc(t('schedule.dirLabel'))}</label>
          <select id="sched-dir-select" class="sched-select">${dirOptionsHtml}</select>
        </div>`
      : '';

    box.innerHTML = `
      <div class="sched-toolbar">
        <div class="sched-day-segment" role="tablist">${dayTabsHtml}</div>
        <div class="sched-controls-row${data.directions.length > 1 ? ' has-dir' : ''}">
          ${dirControlHtml}
          <div class="sched-field">
            <label class="sched-field-label" for="sched-stop-select">${this.esc(t('schedule.stopLabel'))}</label>
            <select id="sched-stop-select" class="sched-select">${stopOptionsHtml}</select>
          </div>
        </div>
      </div>
      ${kpisHtml}
      ${expiredHtml}
      ${gridHtml}`;

    box.querySelectorAll('[data-sched-day]').forEach(btn => {
      btn.addEventListener('click', () => {
        this._scheduleDayType = btn.dataset.schedDay;
        this.renderLineSchedule();
      });
    });
    const dirSel = box.querySelector('#sched-dir-select');
    if (dirSel) {
      dirSel.addEventListener('change', () => {
        this._scheduleDir = dirSel.value;
        this._scheduleStopId = '';
        this.renderLineSchedule();
      });
    }
    const sel = box.querySelector('#sched-stop-select');
    if (sel) {
      sel.addEventListener('change', () => {
        this.loadLineSchedule(sel.value);
      });
    }
  }

  filterSchematicStops(q) {
    const blocks = document.querySelectorAll('#stops-schematic-scroll .schematic-stop-block');
    const clearBtn = document.getElementById('btn-clear-stop-search');
    if (clearBtn) clearBtn.style.display = q ? 'flex' : 'none';

    if (!q) {
      blocks.forEach(b => {
        b.classList.remove('schematic-match', 'schematic-dimmed');
      });
      return;
    }

    let firstMatch = null;
    blocks.forEach(block => {
      const name = (block.querySelector('.schematic-stop-name')?.textContent || '').toLowerCase();
      const meta = (block.querySelector('.schematic-stop-meta')?.textContent || '').toLowerCase();
      const stopId = String(block.querySelector('.schematic-station-item')?.getAttribute('data-stop-id') || '').toLowerCase();
      
      const isMatch = name.includes(q) || meta.includes(q) || stopId.includes(q);
      if (isMatch) {
        block.classList.add('schematic-match');
        block.classList.remove('schematic-dimmed');
        if (!firstMatch) firstMatch = block;
      } else {
        block.classList.remove('schematic-match');
        block.classList.add('schematic-dimmed');
      }
    });

    if (firstMatch) {
      firstMatch.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
    }
  }

  filterListStops(q) {
    const clearBtn = document.getElementById('btn-clear-stop-search');
    if (clearBtn) clearBtn.style.display = q ? 'flex' : 'none';

    const sections = document.querySelectorAll('#stops-list-scroll .stops-dir-section');
    if (sections.length > 0) {
      sections.forEach(sec => {
        let visibleInSec = 0;
        sec.querySelectorAll('.stop-row-item').forEach(row => {
          const text = row.textContent.toLowerCase();
          const matches = !q || text.includes(q);
          row.style.display = matches ? 'flex' : 'none';
          if (matches) visibleInSec++;
        });
        sec.style.display = (visibleInSec > 0 || !q) ? 'flex' : 'none';
      });
    } else {
      document.querySelectorAll('#stops-list-scroll .stop-row-item').forEach(row => {
        const text = row.textContent.toLowerCase();
        row.style.display = (!q || text.includes(q)) ? 'flex' : 'none';
      });
    }
  }

  shareLiveBus(vehicleId, lineHint) {
    if (!vehicleId) return;
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    let resolvedLineId = (this.activeLineId !== null && this.activeLineId !== undefined && String(this.activeLineId).trim() !== '')
      ? String(this.activeLineId).trim()
      : '';
    if (!resolvedLineId && lineHint) {
      const rawHint = String(lineHint).trim();
      resolvedLineId = /^l\d+$/i.test(rawHint) ? rawHint.slice(1) : rawHint;
    }
    const line = this.activeLineData || {};
    const lineCode = line.code || (resolvedLineId ? (/^\d+$/.test(resolvedLineId) ? `L${resolvedLineId}` : resolvedLineId) : '');

    // Dynamically derive current origin and pathname (works on arribo.cat, localhost, or domain)
    const origin = window.location.origin || `${window.location.protocol}//${window.location.host}`;
    const shareUrl = resolvedLineId
      ? `${origin}${window.location.pathname}#l${resolvedLineId}?bus=${encodeURIComponent(vehicleId)}`
      : `${origin}${window.location.pathname}`;

    const shareTitle = lineCode ? `Arribo! — Bus #${vehicleId} (${lineCode})` : `Arribo! — Bus #${vehicleId}`;
    const shareText = t('app.shareText', { id: vehicleId, line: lineCode });

    if (navigator.share && /mobile|android|iphone|ipad/i.test(navigator.userAgent)) {
      navigator.share({
        title: shareTitle,
        text: shareText,
        url: shareUrl
      }).then(() => {
        this.showToast(t('app.shareDone'));
      }).catch((err) => {
        if (err.name !== 'AbortError') {
          this.copyToClipboard(shareUrl, t('app.shareCopiedBus', { id: vehicleId }));
        }
      });
    } else {
      this.copyToClipboard(shareUrl, t('app.shareCopied'));
    }
  }

  copyToClipboard(text, successMsg) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const msg = successMsg || t('app.shareCopied');
    if (navigator.clipboard && window.isSecureContext) {
      navigator.clipboard.writeText(text)
        .then(() => this.showToast(msg))
        .catch(() => this.fallbackCopyText(text, msg));
    } else {
      this.fallbackCopyText(text, msg);
    }
  }

  fallbackCopyText(text, successMsg) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    try {
      const ta = document.createElement('textarea');
      ta.value = text;
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      document.execCommand('copy');
      document.body.removeChild(ta);
      this.showToast(successMsg);
    } catch {
      prompt(t('app.sharePrompt'), text);
    }
  }

  showToast(message, duration = 3500) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    let toast = document.getElementById('app-toast-container');
    if (!toast) {
      toast = document.createElement('div');
      toast.id = 'app-toast-container';
      toast.className = 'app-toast-container';
      document.body.appendChild(toast);
    }
    const item = document.createElement('div');
    item.className = 'app-toast-item';
    item.innerHTML = `
      <span class="app-toast-msg">${this.esc(message)}</span>
      <button type="button" class="app-toast-close" aria-label="${this.esc(t('common.close'))}">✕</button>
    `;
    item.querySelector('.app-toast-close')?.addEventListener('click', () => {
      item.classList.add('hide');
      setTimeout(() => item.remove(), 250);
    });
    toast.appendChild(item);
    window.TransitUtils?.announceStatus?.(message, 'polite');
    requestAnimationFrame(() => item.classList.add('show'));
    setTimeout(() => {
      if (item.parentNode) {
        item.classList.remove('show');
        item.classList.add('hide');
        setTimeout(() => item.remove(), 300);
      }
    }, duration);
  }

  processPendingSharedFocus(lData) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    if (this.pendingDirection && this.pendingDirection !== this.activeDirection) {
      const targetDir = this.pendingDirection;
      this.pendingDirection = null;
      this.switchLine(this.activeLineId, targetDir);
      return;
    }

    if (this.pendingFocusBusId) {
      const busId = this.pendingFocusBusId;
      this.pendingFocusBusId = null;
      setTimeout(() => {
        const found = (this.activeBuses || []).find(b => 
          String(b.vehicleId || b.tripId || '').trim() === String(busId).trim() ||
          String(b.vehicleId || '').replace(/[^0-9]/g, '') === String(busId).replace(/[^0-9]/g, '')
        );
        if (found) {
          const vId = found.vehicleId || found.tripId;
          this.focusBusOnMap(vId, { lat: found.lat, lon: found.lon });
          this.mapController?.openBusPopup(vId);
          this.highlightSchematicBus(vId);
          this.showToast(t('app.focusBusLive', { id: vId, line: lData?.code || t('timeline.lineFallback') }));
        } else {
          this.showToast(t('app.focusBusNotFound', { id: busId }));
        }
      }, 400);
    }

    if (this.pendingFocusStopId) {
      const rawTarget = this.pendingFocusStopId;
      const targetQuery = rawTarget.toLowerCase().trim();
      this.pendingFocusStopId = null;
      setTimeout(() => {
        const stopObj = (this.allStops || []).find(s => 
          String(s.id || '').toLowerCase() === targetQuery ||
          String(s.code || '').toLowerCase() === targetQuery ||
          String(s.name || '').toLowerCase() === targetQuery ||
          String(s.name || '').toLowerCase().includes(targetQuery) ||
          targetQuery.includes(String(s.name || '').toLowerCase())
        );

        const sId = stopObj ? String(stopObj.id || stopObj.code) : rawTarget;
        const sName = stopObj?.name || rawTarget;
        this.setTargetStop(sId);

        if (stopObj && stopObj.lat && stopObj.lon) {
          this.mapController?.focusTargetStop(stopObj.lat, stopObj.lon);
          this.inspectStop(sId, sName);
        }

        const sBlock = document.querySelector(`.schematic-stop-block [data-stop-id="${sId}"]`);
        if (sBlock) {
          sBlock.scrollIntoView({ behavior: 'smooth', block: 'center' });
        }
      }, 400);
    }

    if (this.pendingSearchQuery) {
      const q = this.pendingSearchQuery;
      this.pendingSearchQuery = null;
      const searchInput = document.getElementById('stop-search-input');
      if (searchInput) {
        searchInput.value = q;
        if (this.stopsViewMode === 'schematic') {
          this.filterSchematicStops(q);
        } else {
          this.filterListStops(q);
        }
      }
    }
  }

  highlightSchematicBus(busId) {
    if (!busId) return;
    const chips = document.querySelectorAll(`.schematic-bus-chip[data-vehicle-id="${busId}"]`);
    if (chips.length > 0) {
      chips.forEach(chip => {
        chip.classList.add('spotlight-active');
        chip.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
      });
      setTimeout(() => {
        chips.forEach(chip => chip.classList.remove('spotlight-active'));
      }, 6000);
    }
  }

  _buildSchematicStopCoords(stops) {
    const coords = [];
    if (!Array.isArray(stops)) return coords;
    for (let i = 0; i < stops.length; i++) {
      const s = stops[i];
      if (!s) continue;
      const lat = parseFloat(s.latitude ?? s.lat ?? (s.coords && s.coords.lat));
      const lon = parseFloat(s.longitude ?? s.lon ?? (s.coords && s.coords.lon));
      if (!Number.isFinite(lat) || !Number.isFinite(lon)) continue;
      coords.push({ idx: i, lat, lon, cosLat: Math.cos(lat * Math.PI / 180) });
    }
    return coords;
  }

  _findClosestSchematicStop(bLat, bLon, stopCoords) {
    let closestIdx = -1;
    let minDistSq = Infinity;
    for (let i = 0; i < stopCoords.length; i++) {
      const entry = stopCoords[i];
      const dLat = (bLat - entry.lat) * 111320;
      const dLon = (bLon - entry.lon) * 111320 * entry.cosLat;
      const distSq = dLat * dLat + dLon * dLon;
      if (distSq < minDistSq) {
        minDistSq = distSq;
        closestIdx = entry.idx;
      }
    }
    return { closestIdx, minDistSq };
  }

  _placeSchematicVehicles(stopCount, activeVehicles, stopCoords, precomputedMatches) {
    const dockedBusesByStop = new Map();
    const transitBusesBySegment = new Map();
    if (!stopCount || !Array.isArray(activeVehicles) || activeVehicles.length === 0) {
      return { dockedBusesByStop, transitBusesBySegment };
    }
    const DOCKED_RADIUS_SQ = 70 * 70;

    for (let i = 0; i < activeVehicles.length; i++) {
      const b = activeVehicles[i];
      let match = precomputedMatches ? precomputedMatches.get(b) : null;
      if (!match) {
        const bLat = parseFloat(b.latitude ?? b.lat);
        const bLon = parseFloat(b.longitude ?? b.lon);
        if (!Number.isFinite(bLat) || !Number.isFinite(bLon)) continue;
        match = this._findClosestSchematicStop(bLat, bLon, stopCoords);
      }
      const { closestIdx, minDistSq } = match;
      if (closestIdx === -1) continue;

      if (minDistSq <= DOCKED_RADIUS_SQ) {
        if (!dockedBusesByStop.has(closestIdx)) dockedBusesByStop.set(closestIdx, []);
        dockedBusesByStop.get(closestIdx).push(b);
      } else {
        const segIdx = (closestIdx < stopCount - 1) ? closestIdx : Math.max(0, closestIdx - 1);
        if (!transitBusesBySegment.has(segIdx)) transitBusesBySegment.set(segIdx, []);
        transitBusesBySegment.get(segIdx).push(b);
      }
    }

    return { dockedBusesByStop, transitBusesBySegment };
  }

  _assignSchematicVehiclesToDirs(dirDescs, allActiveVehicles) {
    const busesByDir = new Map();
    const precomputedMatches = new Map();
    for (let i = 0; i < dirDescs.length; i++) {
      busesByDir.set(dirDescs[i].dirId, []);
    }
    if (dirDescs.length === 0 || !Array.isArray(allActiveVehicles) || allActiveVehicles.length === 0) {
      return { busesByDir, precomputedMatches };
    }

    const firstDirId = dirDescs[0].dirId;
    for (let i = 0; i < allActiveVehicles.length; i++) {
      const b = allActiveVehicles[i];

      // 1. Direct direction ID match
      if (b.direction !== undefined && b.direction !== null && String(b.direction).trim() !== '') {
        const strDir = String(b.direction).trim();
        const matchDir = dirDescs.find(d => d.dirIdTrimmed === strDir);
        if (matchDir) {
          busesByDir.get(matchDir.dirId)?.push(b);
          continue;
        }
      }

      // 2. Destination matching
      if (b.destination) {
        const dest = b.destination.toLowerCase().trim();
        const matchDir = dirDescs.find(d => d.nameLower && (d.nameLower.includes(dest) || dest.includes(d.namePrefix)));
        if (matchDir) {
          busesByDir.get(matchDir.dirId)?.push(b);
          continue;
        }
      }

      // 3. Proximity fallback (squared meter distance; reuses closest stop index)
      const bLat = parseFloat(b.latitude ?? b.lat);
      const bLon = parseFloat(b.longitude ?? b.lon);
      if (Number.isFinite(bLat) && Number.isFinite(bLon)) {
        let bestDirId = firstDirId;
        let bestDistSq = Infinity;
        let bestStopIdx = -1;
        for (let dIdx = 0; dIdx < dirDescs.length; dIdx++) {
          const d = dirDescs[dIdx];
          if (d.stopCoords.length === 0) continue;
          const match = this._findClosestSchematicStop(bLat, bLon, d.stopCoords);
          if (match.minDistSq < bestDistSq) {
            bestDistSq = match.minDistSq;
            bestDirId = d.dirId;
            bestStopIdx = match.closestIdx;
          }
        }
        busesByDir.get(bestDirId)?.push(b);
        if (bestStopIdx !== -1) {
          precomputedMatches.set(b, { closestIdx: bestStopIdx, minDistSq: bestDistSq });
        }
      } else {
        busesByDir.get(firstDirId)?.push(b);
      }
    }

    return { busesByDir, precomputedMatches };
  }

  _renderSchematicActiveCountHtml(count, t) {
    return `${CANONICAL_BUS_ICON_SVG} ${this.esc(t(count === 1 ? 'timeline.activeOne' : 'timeline.activeMany', { n: count }))}`;
  }

  renderSingleSchematicTrack({ stops, dirName, dirId, lineColor, lineCode, activeVehicles, currentTargetId, isHubStop, isBoth, dirIndex, stopCoords, precomputedMatches, placementOut }) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    if (!stops || stops.length === 0) {
      return `
        <div class="schematic-dir-section" id="schematic-group-${dirId}">
          <div class="stops-dir-header" style="border-left-color:${this.esc(lineColor)};">
            <strong class="stops-dir-name">${this.esc(dirName)}</strong>
          </div>
          <div style="text-align:center; padding:1.5rem; color:var(--text-muted); font-size:0.8rem;">${this.esc(t('timeline.noStopsDir'))}</div>
        </div>
      `;
    }

    const coords = stopCoords || this._buildSchematicStopCoords(stops);
    const { dockedBusesByStop, transitBusesBySegment } = this._placeSchematicVehicles(
      stops.length,
      activeVehicles,
      coords,
      precomputedMatches
    );

    const dirIcon = dirIndex === 0 ? '➔' : (dirIndex === 1 ? '⬅' : '⇄');
    const escapedDirId = this.esc(dirId);
    const activeCountHtml = this._renderSchematicActiveCountHtml(activeVehicles.length, t);
    if (placementOut) {
      placementOut.activeCountHtml = activeCountHtml;
    }

    let html = `
      <div class="schematic-dir-section" id="schematic-group-${dirId}">
        <div class="stops-dir-header" style="border-left-color:${this.esc(lineColor)};">
          <div class="stops-dir-header-info">
            <div class="stops-dir-header-title-row">
              <span class="stops-dir-icon">${dirIcon}</span>
              <strong class="stops-dir-name">${this.esc(dirName)}</strong>
              <span class="stops-dir-count-pill">${this.esc(t('stops.count', { n: stops.length }))}</span>
              <span class="schematic-bus-active-count" data-dir-id="${escapedDirId}">${activeCountHtml}</span>
            </div>
          </div>
          ${isBoth ? `
            <button type="button" class="btn-select-dir-view" data-dir-id="${dirId}" title="${this.esc(t('timeline.filterDirTitle'))}">
              <span>${this.esc(t('timeline.filterDir'))}</span>
              <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6"/></svg>
            </button>
          ` : ''}
        </div>

        <div class="schematic-spine-wrapper">
          <div class="schematic-spine-line" style="background:${this.esc(lineColor)};"></div>
    `;

    stops.forEach((s, idx) => {
      const sId = String(s.mouteStopId || s.id || s.code);
      const isTarget = sId === String(currentTargetId);
      const hub = isHubStop(s);
      const isFirst = idx === 0;
      const isLast = idx === stops.length - 1;
      const isTerminus = isFirst || isLast;
      const isCancelled = Boolean(s.isCancelled);

      const dockedBuses = dockedBusesByStop.get(idx) || [];
      const transitBuses = transitBusesBySegment.get(idx) || [];
      const dockedHtml = dockedBuses.length > 0
        ? dockedBuses.map(b => this._renderSchematicBusChip(b, 'docked', t)).join('')
        : '';
      const transitHtml = transitBuses.length > 0
        ? transitBuses.map(b => this._renderSchematicBusChip(b, 'in-transit', t)).join('')
        : '';
      if (placementOut) {
        if (dockedHtml) placementOut.lastDockedHtml.set(idx, dockedHtml);
        if (!isLast && transitHtml) placementOut.lastSegmentHtml.set(idx, transitHtml);
      }

      html += `
        <div class="schematic-stop-block">
          <div class="schematic-station-item ${isTarget ? 'is-target' : ''} ${hub ? 'is-hub' : ''} ${isTerminus ? 'is-terminus' : ''}" data-stop-id="${this.esc(sId)}" data-stop-name="${this.esc(s.name)}" data-dir-id="${dirId}">
            <div class="schematic-node-col" aria-hidden="true">
              <div class="schematic-node-circle ${hub ? 'hub-circle' : ''} ${isTarget ? 'target-circle' : ''} ${isCancelled ? 'cancelled-circle' : ''}" style="border-color:${this.esc(lineColor)};">
                ${hub ? `<span class="schematic-node-hub-icon">${hub.icon}</span>` : `<span class="schematic-node-num">${idx + 1}</span>`}
              </div>
            </div>

            <div class="schematic-content-col">
              <button type="button" class="schematic-station-btn" data-stop-id="${this.esc(sId)}" data-stop-name="${this.esc(s.name)}" data-dir-id="${dirId}">
                <span class="schematic-stop-name-row">
                  <span class="schematic-stop-name ${isCancelled ? 'is-cancelled' : ''}">${this.esc(s.name)}</span>
                  ${isTarget ? `<span class="schematic-target-badge">⭐ ${this.esc(t('stop.selected'))}</span>` : ''}
                  ${isCancelled ? `<span class="schematic-cancelled-badge">${this.esc(t(s.divertedBy ? 'timeline.divertedBadge' : 'timeline.cancelledBadge'))}</span>` : ''}
                </span>

                ${hub ? `
                  <span class="schematic-hub-badge">
                    <span>${hub.icon}</span>
                    <span>${this.esc(hub.label)}</span>
                  </span>
                ` : ''}

                <span class="schematic-stop-meta">
                  <span>#${this.esc(s.code || sId)}</span>
                  ${s.zone ? `<span>• ${this.esc(s.zone)}</span>` : ''}
                </span>
              </button>

              <div class="schematic-docked-buses-container" data-dir-id="${escapedDirId}" data-stop-idx="${idx}">${dockedHtml}</div>
            </div>
          </div>

          ${!isLast ? `
            <div class="schematic-segment-row">
              <div class="schematic-segment-line" style="background:${this.esc(lineColor)};"></div>
              <div class="schematic-segment-buses" data-dir-id="${escapedDirId}" data-stop-idx="${idx}">${transitHtml}</div>
            </div>
          ` : ''}
        </div>
      `;
    });

    html += `
        </div>
      </div>
    `;

    return html;
  }

  _renderSchematicBusChip(b, mode, t) {
    const isInTransit = mode === 'in-transit';
    const modeClass = isInTransit ? 'in-transit' : 'docked';
    const hasDelay = b.delayMins !== undefined && b.delayMins !== null;
    const delayClass = !hasDelay ? 'delay-neutral' : ((b.delayMins > 3) ? 'delay-late' : (b.delayMins > 0 ? 'delay-warning' : 'delay-on-time'));
    const badgeText = hasDelay
      ? (b.delayBadgeText || (b.delayMins > 0 ? `+${b.delayMins} min` : t('timeline.onTime')))
      : (b.isRealTime ? t('map.popup.statusLive') : t('map.popup.statusEstimated'));
    const chipId = b.vehicleRef || b.vehicleId;
    const isHybrid = Boolean(b.isHybrid || b.propulsion === 'hybrid');
    // Only a sourced fact gets a chip (see the fleet registry in app/schedules.go).
    const ecoBadge = b.propulsionBadge || (isHybrid ? t('timeline.hybridEco') : '');
    const busLatAttr = this.esc(window.TransitUtils.formatCoordAttr(window.TransitUtils.pickCoord(b, 'latitude', 'lat')));
    const busLonAttr = this.esc(window.TransitUtils.formatCoordAttr(window.TransitUtils.pickCoord(b, 'longitude', 'lon')));
    const leadingIndicator = isInTransit
      ? '<span class="schematic-transit-arrow">↓</span>'
      : '<span class="schematic-bus-pulse-dot"></span>';
    const speedSpan = isInTransit
      ? `<span class="schematic-bus-speed">${this.esc(b.speedKmh ? `${Math.round(b.speedKmh)} km/h` : t('timeline.inTransit'))}</span>`
      : '';
    return `
      <div class="schematic-bus-chip ${modeClass} ${delayClass}" data-vehicle-id="${this.esc(b.vehicleId)}" data-lat="${busLatAttr}" data-lon="${busLonAttr}">
        <button type="button" class="schematic-bus-chip-main" data-vehicle-id="${this.esc(b.vehicleId)}" data-lat="${busLatAttr}" data-lon="${busLonAttr}" title="${this.esc(t('timeline.centreBusTitle'))}">
          ${leadingIndicator}
          <strong class="schematic-bus-id">#${this.esc(chipId)}</strong>
          ${speedSpan}
          <span class="schematic-bus-badge">${this.esc(badgeText)}</span>
          ${ecoBadge ? `<span class="schematic-bus-eco is-hybrid">${this.esc(ecoBadge)}</span>` : ''}
        </button>
        <button type="button" class="btn-share-bus" data-share-bus="${this.esc(b.vehicleId)}" title="${this.esc(t('timeline.shareTitle', { id: b.vehicleId }))}" aria-label="${this.esc(t('timeline.shareTitle', { id: b.vehicleId }))}">
          <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/></svg>
        </button>
      </div>
    `;
  }

  _renderSchematicHeader({ lineColor, lineData, lineKey, titleText, activeCount, t }) {
    const lineInk = window.TransitUtils?.contrastInk?.(lineColor, lineData?.textColor) || this.getContrastColor?.(lineColor) || '#ffffff';
    return `
      <div class="schematic-header-summary">
        <div style="display:flex; align-items:center; gap:8px; min-width:0;">
          <span class="schematic-line-tag" style="background:${this.esc(lineColor)}; color:${this.esc(lineInk)};">
            ${this.esc(lineData?.code || lineKey || t('timeline.lineFallback'))}
          </span>
          <span class="schematic-dir-title">${this.esc(titleText)}</span>
        </div>
        <span class="schematic-bus-active-count" data-dir-id="__header__">${this._renderSchematicActiveCountHtml(activeCount, t)}</span>
      </div>
    `;
  }

  _renderStopRow(s, i, { currentTargetId, dirId, t }) {
    const id = String(s.mouteStopId || s.id || s.code);
    const escapedId = this.esc(id);
    const isTarget = id === String(currentTargetId);
    const isCancelled = Boolean(s.isCancelled);
    const dirAttr = (dirId !== undefined && dirId !== null && dirId !== '') ? ` data-dir-id="${this.esc(dirId)}"` : '';
    return `
      <div class="stop-row-item ${isTarget ? 'target-stop' : ''} ${isCancelled ? 'cancelled-stop' : ''}" data-stop-id="${escapedId}" data-stop-name="${this.esc(s.name)}"${dirAttr}>
        <button type="button" class="stop-row-main stop-row-left" data-stop-id="${escapedId}" data-stop-name="${this.esc(s.name)}"${dirAttr}>
          <span class="stop-seq-badge ${isCancelled ? 'cancelled' : ''}">#${i + 1}</span>
          <span class="stop-row-text">
            <span class="stop-row-name">
              <span${isCancelled ? ' class="stop-row-name-cancelled"' : ''}>${this.esc(s.name)}</span>
              ${isTarget ? '⭐' : ''}
              ${isCancelled ? '<span class="stop-status-badge cancelled">' + this.esc(t(s.divertedBy ? 'stops.diverted' : 'stops.outOfService')) + '</span>' : ''}
              ${this.stopRestrictionChip(s)}
            </span>
            <span class="stop-row-zone">${this.esc(s.zone || t('stop.fallbackName'))} ${s.code ? `• ${this.esc(t('stops.code', { code: s.code }))}` : ''}</span>
          </span>
        </button>
        <button type="button" class="btn-icon btn-inspect-stop" style="width:34px; height:34px;" title="${this.esc(t('stops.viewArrivals'))}" aria-label="${this.esc(t('stops.viewArrivals'))}" data-stop-id="${escapedId}" data-stop-name="${this.esc(s.name)}">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><polyline points="9 18 15 12 9 6"/></svg>
        </button>
      </div>
    `;
  }

  _buildSchematicTopologyFingerprint({ lang, lineKey, lineData, isBoth, currentTargetId, lineColor, secondaryColor, allDirs, stops }) {
    const lineCode = lineData?.code || '';
    const textColor = lineData?.textColor || '';
    const stopKey = (s) => {
      const id = String(s.mouteStopId || s.id || s.code || '');
      const lat = s.latitude ?? s.lat ?? s.coords?.lat ?? '';
      const lon = s.longitude ?? s.lon ?? s.coords?.lon ?? '';
      return `${id}\x1f${s.name || ''}\x1f${s.code || ''}\x1f${s.zone || ''}\x1f${s.isCancelled ? 1 : 0}\x1f${s.divertedBy || ''}\x1f${lat}\x1f${lon}`;
    };
    const dirsPart = (isBoth && allDirs && allDirs.length > 1)
      ? `both:${allDirs.map((d, idx) => {
          const dirId = String(d.dirId !== undefined ? d.dirId : (d.id !== undefined ? d.id : idx));
          const dStops = d.stops || [];
          return `${dirId}\x1f${d.name || ''}\x1f${dStops.length}\x1f${dStops.map(stopKey).join('\x1e')}`;
        }).join('\x1d')}`
      : `single:${String(lineData?.direction !== undefined ? lineData.direction : (this.activeDirection || '1'))}\x1f${lineData?.directionName || ''}\x1f${stops.length}\x1f${stops.map(stopKey).join('\x1e')}`;

    return `${lang}|${lineKey ?? ''}|${lineCode}|${isBoth ? 1 : 0}|${currentTargetId}|${lineColor}|${secondaryColor}|${textColor}|${dirsPart}`;
  }

  _buildSchematicVehiclesFingerprint(allActiveVehicles) {
    const list = Array.isArray(allActiveVehicles) ? allActiveVehicles : [];
    const vehiclesPart = list.map(b => {
      const lat = b.latitude ?? b.lat ?? '';
      const lon = b.longitude ?? b.lon ?? '';
      return `${b.vehicleId ?? ''}\x1f${b.vehicleRef ?? ''}\x1f${lat}\x1f${lon}\x1f${b.direction ?? ''}\x1f${b.destination ?? ''}\x1f${b.delayMins ?? ''}\x1f${b.delayBadgeText ?? ''}\x1f${b.isRealTime ? 1 : 0}\x1f${b.speedKmh ?? ''}\x1f${b.isHybrid ? 1 : 0}\x1f${b.propulsion ?? ''}\x1f${b.propulsionBadge ?? ''}`;
    }).join('\x1e');

    return `v:${list.length}:${vehiclesPart}`;
  }

  _buildSchematicFingerprint(args) {
    return `${this._buildSchematicTopologyFingerprint(args)}|${this._buildSchematicVehiclesFingerprint(args.allActiveVehicles)}`;
  }

  _captureSchematicPatchState(container, { isBothDirs, dirs, lastHeaderCountHtml }) {
    if (!container || typeof container.querySelectorAll !== 'function') return null;

    let headerCountEl = null;
    const dirCountEls = new Map();
    const countNodes = container.querySelectorAll('.schematic-bus-active-count[data-dir-id]');
    for (let i = 0; i < countNodes.length; i++) {
      const el = countNodes[i];
      const dId = el.getAttribute?.('data-dir-id');
      if (dId === '__header__') {
        headerCountEl = el;
      } else if (dId !== null && dId !== undefined) {
        dirCountEls.set(dId, el);
      }
    }

    const dockedSlotEls = new Map();
    const dockedNodes = container.querySelectorAll('.schematic-docked-buses-container[data-dir-id][data-stop-idx]');
    for (let i = 0; i < dockedNodes.length; i++) {
      const el = dockedNodes[i];
      const dId = el.getAttribute?.('data-dir-id');
      const idx = el.getAttribute?.('data-stop-idx');
      if (dId !== null && idx !== null) {
        dockedSlotEls.set(`${dId}\x1f${idx}`, el);
      }
    }

    const segmentSlotEls = new Map();
    const segNodes = container.querySelectorAll('.schematic-segment-buses[data-dir-id][data-stop-idx]');
    for (let i = 0; i < segNodes.length; i++) {
      const el = segNodes[i];
      const dId = el.getAttribute?.('data-dir-id');
      const idx = el.getAttribute?.('data-stop-idx');
      if (dId !== null && idx !== null) {
        segmentSlotEls.set(`${dId}\x1f${idx}`, el);
      }
    }

    let expectedDocked = 0;
    let expectedSegments = 0;
    for (let i = 0; i < dirs.length; i++) {
      const d = dirs[i];
      if (d.stopCount > 0) {
        if (!dirCountEls.has(d.dirId)) return null;
        expectedDocked += d.stopCount;
        expectedSegments += Math.max(0, d.stopCount - 1);
      }
    }

    if (!headerCountEl || dockedSlotEls.size !== expectedDocked || segmentSlotEls.size !== expectedSegments) {
      return null;
    }

    return {
      isBothDirs,
      dirs,
      headerCountEl,
      dirCountEls,
      dockedSlotEls,
      segmentSlotEls,
      lastHeaderCountHtml
    };
  }

  _isSchematicPatchStateValid(container, state) {
    if (!state || !container || !container.innerHTML) return false;
    const isNodeAttached = (el) => {
      if (!el || el.isConnected === false) return false;
      if (typeof container.contains === 'function') return container.contains(el);
      return true;
    };
    if (!isNodeAttached(state.headerCountEl)) return false;
    for (let i = 0; i < state.dirs.length; i++) {
      const d = state.dirs[i];
      if (d.stopCount > 0 && !isNodeAttached(state.dirCountEls.get(d.dirId))) return false;
    }
    return true;
  }

  _patchSchematicVehiclesInPlace(container, state, allActiveVehicles, t) {
    let busesByDir;
    let precomputedMatches = null;
    if (state.isBothDirs) {
      const assigned = this._assignSchematicVehiclesToDirs(state.dirs, allActiveVehicles);
      busesByDir = assigned.busesByDir;
      precomputedMatches = assigned.precomputedMatches;
    } else {
      busesByDir = new Map();
      if (state.dirs.length > 0) {
        busesByDir.set(state.dirs[0].dirId, allActiveVehicles);
      }
    }

    const nextHeaderHtml = this._renderSchematicActiveCountHtml(allActiveVehicles.length, t);
    if (nextHeaderHtml !== state.lastHeaderCountHtml) {
      state.headerCountEl.innerHTML = nextHeaderHtml;
      state.lastHeaderCountHtml = nextHeaderHtml;
    }

    for (let dIdx = 0; dIdx < state.dirs.length; dIdx++) {
      const d = state.dirs[dIdx];
      if (d.stopCount === 0) continue;

      const dirBuses = busesByDir.get(d.dirId) || [];
      const nextDirCountHtml = this._renderSchematicActiveCountHtml(dirBuses.length, t);
      if (nextDirCountHtml !== d.lastActiveCountHtml) {
        const countEl = state.dirCountEls.get(d.dirId);
        if (!countEl || countEl.isConnected === false) return false;
        countEl.innerHTML = nextDirCountHtml;
        d.lastActiveCountHtml = nextDirCountHtml;
      }

      const { dockedBusesByStop, transitBusesBySegment } = this._placeSchematicVehicles(
        d.stopCount,
        dirBuses,
        d.stopCoords,
        precomputedMatches
      );

      // Clear docked slots that are no longer occupied
      for (const prevIdx of d.lastDockedHtml.keys()) {
        if (!dockedBusesByStop.has(prevIdx)) {
          const slotEl = state.dockedSlotEls.get(`${d.dirId}\x1f${prevIdx}`);
          if (!slotEl || slotEl.isConnected === false) return false;
          slotEl.innerHTML = '';
          d.lastDockedHtml.delete(prevIdx);
        }
      }
      // Update newly occupied or changed docked slots
      for (const [stopIdx, buses] of dockedBusesByStop.entries()) {
        const nextHtml = buses.map(b => this._renderSchematicBusChip(b, 'docked', t)).join('');
        if (d.lastDockedHtml.get(stopIdx) !== nextHtml) {
          const slotEl = state.dockedSlotEls.get(`${d.dirId}\x1f${stopIdx}`);
          if (!slotEl || slotEl.isConnected === false) return false;
          slotEl.innerHTML = nextHtml;
          d.lastDockedHtml.set(stopIdx, nextHtml);
        }
      }

      // Clear segment slots that are no longer occupied
      for (const prevIdx of d.lastSegmentHtml.keys()) {
        if (!transitBusesBySegment.has(prevIdx)) {
          const slotEl = state.segmentSlotEls.get(`${d.dirId}\x1f${prevIdx}`);
          if (!slotEl || slotEl.isConnected === false) return false;
          slotEl.innerHTML = '';
          d.lastSegmentHtml.delete(prevIdx);
        }
      }
      // Update newly occupied or changed segment slots
      for (const [segIdx, buses] of transitBusesBySegment.entries()) {
        if (segIdx >= d.stopCount - 1) continue;
        const nextHtml = buses.map(b => this._renderSchematicBusChip(b, 'in-transit', t)).join('');
        if (d.lastSegmentHtml.get(segIdx) !== nextHtml) {
          const slotEl = state.segmentSlotEls.get(`${d.dirId}\x1f${segIdx}`);
          if (!slotEl || slotEl.isConnected === false) return false;
          slotEl.innerHTML = nextHtml;
          d.lastSegmentHtml.set(segIdx, nextHtml);
        }
      }
    }

    return true;
  }

  _buildStopsListFingerprint({ lang, lineKey, isBoth, currentTargetId, allDirs, stops }) {
    const stopKey = (s) => {
      const id = String(s.mouteStopId || s.id || s.code || '');
      return `${id}\x1f${s.name || ''}\x1f${s.code || ''}\x1f${s.zone || ''}\x1f${s.isCancelled ? 1 : 0}\x1f${s.divertedBy || ''}\x1f${s.boardOnly ? 1 : 0}\x1f${s.alightOnly ? 1 : 0}`;
    };
    const dirsPart = (isBoth && allDirs && allDirs.length > 1)
      ? `both:${allDirs.map(d => {
          const dStops = d.stops || [];
          return `${d.dirId ?? ''}\x1f${d.name || ''}\x1f${dStops.length}\x1f${dStops.map(stopKey).join('\x1e')}`;
        }).join('\x1d')}`
      : `single:${stops.length}\x1f${stops.map(stopKey).join('\x1e')}`;

    return `${lang}|${lineKey ?? ''}|${isBoth ? 1 : 0}|${currentTargetId}|${dirsPart}`;
  }

  renderSchematicThermometer(lineDataOrStops, lineKey) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const container = document.getElementById('stops-schematic-scroll');
    if (!container) return;

    const lang = window.ArriboI18n?.lang || 'ca';
    const isLineDataObject = lineDataOrStops && typeof lineDataOrStops === 'object' && !Array.isArray(lineDataOrStops);
    const lineData = isLineDataObject ? lineDataOrStops : (this.activeLineData || null);
    const isBoth = this.activeDirection === 'both' || lineData?.direction === 'both';
    const currentTargetId = this.targetStopsByLine[lineKey] || this.targetStopsByLine[`${lineKey}_${this.activeDirection}`] || '';
    const lineColor = (lineData?.lineColor || lineData?.color || '#009485');
    const secondaryColor = (lineData?.secondaryColor || '#38bdf8');
    const allActiveVehicles = Array.isArray(this.activeBuses) ? this.activeBuses : (lineData?.activeBuses || []);

    const isHubStop = (s) => {
      const name = (s.name || '').toLowerCase();
      const code = String(s.code || s.id || '');
      if (name.includes('rodalies') || code === '1016' || code === '1015') return { type: 'train', icon: '🚆', label: 'Rodalies Renfe R1/RG1' };
      if (name.includes('hospital') || code === '1001') return { type: 'hospital', icon: '🏥', label: 'Hospital de Mataró' };
      if (name.includes('tereses') || code === '1060') return { type: 'hub', icon: '🏛️', label: t('timeline.hubCentre') };
      if (name.includes('mataró parc') || name.includes('mataro parc')) return { type: 'mall', icon: '🛍️', label: 'Mataró Parc Comercial' };
      if (name.includes('estació d\'autobusos') || name.includes('estacio d\'autobusos')) return { type: 'bus', icon: '🚌', label: t('timeline.hubBusStation') };
      return null;
    };

    // Check if both directions are present
    const allDirs = (isBoth && lineData) ? (
      (lineData.allDirections && lineData.allDirections.length > 1)
        ? lineData.allDirections
        : (lineData.secondaryStops && lineData.secondaryStops.length > 0
            ? [
                { dirId: '0', name: lineData.directionName || t('timeline.dir1'), stops: lineData.stops || [] },
                { dirId: '1', name: t('timeline.dir2'), stops: lineData.secondaryStops || [] }
              ]
            : null)
    ) : null;

    const isBothDirs = Boolean(isBoth && allDirs && allDirs.length > 1);
    const singleStops = isBothDirs ? [] : (Array.isArray(lineDataOrStops) ? lineDataOrStops : (lineData?.stops || this.allStops || []));
    const topoFp = this._buildSchematicTopologyFingerprint({
      lang,
      lineKey,
      lineData,
      isBoth: isBothDirs,
      currentTargetId,
      lineColor,
      secondaryColor,
      allDirs,
      stops: singleStops
    });
    const vehiclesFp = this._buildSchematicVehiclesFingerprint(allActiveVehicles);
    const schematicFp = `${topoFp}|${vehiclesFp}`;

    if (
      container._lastSchematicTopoFp === topoFp &&
      container._lastSchematicVehiclesFp === vehiclesFp &&
      container.innerHTML
    ) {
      return;
    }

    if (container._lastSchematicTopoFp === topoFp && container.innerHTML) {
      if (!isBothDirs && (!singleStops || singleStops.length === 0)) {
        container._lastSchematicVehiclesFp = vehiclesFp;
        container._lastSchematicFp = schematicFp;
        return;
      }
      const patchState = container._schematicState;
      if (
        this._isSchematicPatchStateValid(container, patchState) &&
        this._patchSchematicVehiclesInPlace(container, patchState, allActiveVehicles, t)
      ) {
        container._lastSchematicVehiclesFp = vehiclesFp;
        container._lastSchematicFp = schematicFp;
        return;
      }
    }

    container._lastSchematicTopoFp = topoFp;
    container._lastSchematicVehiclesFp = vehiclesFp;
    container._lastSchematicFp = schematicFp;
    container._schematicState = null;

    if (isBothDirs) {
      const dirDescs = allDirs.map((d, idx) => {
        const dirId = String(d.dirId !== undefined ? d.dirId : (d.id !== undefined ? d.id : idx));
        const dStops = d.stops || [];
        const nameLower = (d.name || '').toLowerCase().trim();
        return {
          dirId,
          dirIdTrimmed: dirId.trim(),
          nameLower,
          namePrefix: nameLower.substring(0, 8),
          stopCount: dStops.length,
          stopCoords: this._buildSchematicStopCoords(dStops),
          lastActiveCountHtml: '',
          lastDockedHtml: new Map(),
          lastSegmentHtml: new Map()
        };
      });

      const { busesByDir, precomputedMatches } = this._assignSchematicVehiclesToDirs(dirDescs, allActiveVehicles);
      const totalStops = allDirs.reduce((acc, d) => acc + (d.stops?.length || 0), 0);
      const lastHeaderCountHtml = this._renderSchematicActiveCountHtml(allActiveVehicles.length, t);

      let html = `
        <div class="schematic-container" style="--schematic-line-color:${this.esc(lineColor)};">
          ${this._renderSchematicHeader({
            lineColor,
            lineData,
            lineKey,
            titleText: t('timeline.bothSummary', { dirs: allDirs.length, stops: totalStops }),
            activeCount: allActiveVehicles.length,
            t
          })}

          <!-- Direction Jump Navigator Bar for Schematic -->
          <div class="stops-directions-nav" style="margin-bottom:0.85rem;">
            <span class="stops-nav-label">${this.esc(t('timeline.goTo'))}</span>
            <div class="stops-nav-buttons">
              ${allDirs.map((d, idx) => {
                const dirId = dirDescs[idx].dirId;
                const dirIcon = idx === 0 ? '➔' : '⬅';
                return `
                  <button type="button" class="btn-dir-jump" data-dir-target="schematic-group-${dirId}" title="${this.esc(t('timeline.jumpTitle', { name: d.name }))}">
                    <span>${dirIcon} ${this.esc(d.name)}</span>
                    <span class="btn-dir-jump-badge">${this.esc(t('stops.count', { n: (d.stops || []).length }))}</span>
                  </button>
                `;
              }).join('')}
            </div>
          </div>
      `;

      allDirs.forEach((d, dIdx) => {
        const desc = dirDescs[dIdx];
        const dirBuses = busesByDir.get(desc.dirId) || [];
        const dirColor = (dIdx === 0) ? lineColor : secondaryColor;
        const placementOut = {
          activeCountHtml: '',
          lastDockedHtml: desc.lastDockedHtml,
          lastSegmentHtml: desc.lastSegmentHtml
        };
        html += this.renderSingleSchematicTrack({
          stops: d.stops || [],
          dirName: d.name,
          dirId: desc.dirId,
          lineColor: dirColor,
          lineCode: lineData?.code || lineKey,
          activeVehicles: dirBuses,
          currentTargetId,
          isHubStop,
          isBoth: true,
          dirIndex: dIdx,
          stopCoords: desc.stopCoords,
          precomputedMatches,
          placementOut
        });
        desc.lastActiveCountHtml = placementOut.activeCountHtml;
      });

      html += `</div>`;
      container.innerHTML = html;
      container._schematicState = this._captureSchematicPatchState(container, {
        isBothDirs: true,
        dirs: dirDescs,
        lastHeaderCountHtml
      });
      const searchVal = document.getElementById('stop-search-input')?.value?.trim();
      if (searchVal) this.filterSchematicStops(searchVal);
      return;
    }

    // Single direction fallback
    const stops = singleStops;
    if (!stops || stops.length === 0) {
      container.innerHTML = `<div style="text-align:center; padding:2rem; color:var(--text-muted);">${this.esc(t('timeline.noStops'))}</div>`;
      return;
    }

    const dirName = lineData?.directionName || t('timeline.routeFallback');
    const dirId = String(lineData?.direction !== undefined ? lineData.direction : (this.activeDirection || '1'));
    const singleDesc = {
      dirId,
      dirIdTrimmed: dirId.trim(),
      nameLower: dirName.toLowerCase().trim(),
      namePrefix: dirName.toLowerCase().trim().substring(0, 8),
      stopCount: stops.length,
      stopCoords: this._buildSchematicStopCoords(stops),
      lastActiveCountHtml: '',
      lastDockedHtml: new Map(),
      lastSegmentHtml: new Map()
    };
    const lastHeaderCountHtml = this._renderSchematicActiveCountHtml(allActiveVehicles.length, t);
    const placementOut = {
      activeCountHtml: '',
      lastDockedHtml: singleDesc.lastDockedHtml,
      lastSegmentHtml: singleDesc.lastSegmentHtml
    };

    let html = `
      <div class="schematic-container" style="--schematic-line-color:${this.esc(lineColor)};">
        ${this._renderSchematicHeader({
          lineColor,
          lineData,
          lineKey,
          titleText: dirName,
          activeCount: allActiveVehicles.length,
          t
        })}
    `;

    html += this.renderSingleSchematicTrack({
      stops,
      dirName,
      dirId,
      lineColor,
      lineCode: lineData?.code || lineKey,
      activeVehicles: allActiveVehicles,
      currentTargetId,
      isHubStop,
      isBoth: false,
      dirIndex: 0,
      stopCoords: singleDesc.stopCoords,
      placementOut
    });
    singleDesc.lastActiveCountHtml = placementOut.activeCountHtml;

    html += `</div>`;
    container.innerHTML = html;
    container._schematicState = this._captureSchematicPatchState(container, {
      isBothDirs: false,
      dirs: [singleDesc],
      lastHeaderCountHtml
    });

    const searchInput = document.getElementById('stop-search-input');
    if (searchInput && searchInput.value) {
      this.filterSchematicStops(searchInput.value.toLowerCase().trim());
    }
  }

  renderStopsBrowser(lineDataOrStops, lineKey) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    this.ensureViewModeControlsExist();

    // Handle either lineData object or flat stops array
    const isLineDataObject = lineDataOrStops && typeof lineDataOrStops === 'object' && !Array.isArray(lineDataOrStops);
    const lineData = isLineDataObject ? lineDataOrStops : null;
    const isBoth = this.activeDirection === 'both' || lineData?.direction === 'both';

    // If "both directions" is active and we have direction definitions
    const allDirs = (isBoth && lineData) ? (
      (lineData.allDirections && lineData.allDirections.length > 1)
        ? lineData.allDirections
        : (lineData.secondaryStops && lineData.secondaryStops.length > 0
            ? [
                { dirId: '1', name: lineData.directionName || t('timeline.dir1'), stops: lineData.stops || [] },
                { dirId: '0', name: t('timeline.dir2'), stops: lineData.secondaryStops || [] }
              ]
            : null)
    ) : null;

    const isBothDirs = Boolean(isBoth && allDirs && allDirs.length > 1);
    const stops = isBothDirs ? [] : (Array.isArray(lineDataOrStops) ? lineDataOrStops : (lineData?.stops || []));

    const totalEl = document.getElementById('stops-total-count');
    if (totalEl) {
      if (isBothDirs) {
        const totalStops = allDirs.reduce((acc, d) => acc + (d.stops?.length || 0), 0);
        totalEl.textContent = `${totalStops} (${allDirs.map(d => d.stops?.length || 0).join(' + ')})`;
      } else {
        totalEl.textContent = stops.length;
      }
    }

    // If schematic view mode is active, refresh only the thermometer
    if (this.stopsViewMode === 'schematic') {
      this.renderSchematicThermometer(lineDataOrStops, lineKey);
      return;
    }

    // Skip hidden list rendering when schedule view is active
    if (this.stopsViewMode === 'schedule') {
      return;
    }

    const container = document.getElementById('stops-list-scroll');
    if (!container) return;

    const lang = window.ArriboI18n?.lang || 'ca';
    const currentTargetId = this.targetStopsByLine[lineKey] || this.targetStopsByLine[`${lineKey}_${this.activeDirection}`] || '';
    const listFp = this._buildStopsListFingerprint({
      lang,
      lineKey,
      isBoth: isBothDirs,
      currentTargetId,
      allDirs,
      stops
    });
    if (container._lastStopsListFp === listFp && container.innerHTML) {
      return;
    }
    container._lastStopsListFp = listFp;

    if (isBothDirs) {
      // Render top direction jump bar + both direction sections stacked one below the other
      let html = `
        <div class="stops-directions-nav" id="stops-directions-nav">
          <span class="stops-nav-label">${this.esc(t('timeline.goTo'))}</span>
          <div class="stops-nav-buttons">
            ${allDirs.map((d, idx) => `
              <button type="button" class="btn-dir-jump" data-dir-target="stops-group-${this.esc(d.dirId)}" title="${this.esc(t('timeline.jumpTitle', { name: d.name }))}">
                <span>${idx === 0 ? '➔' : '⬅'} ${this.esc(d.name)}</span>
                <span class="btn-dir-jump-badge">${d.stops?.length || 0}</span>
              </button>
            `).join('')}
          </div>
        </div>
      `;

      html += allDirs.map((d, dIdx) => {
        const dirStops = d.stops || [];
        const dirIcon = dIdx === 0 ? '➔' : '⬅';
        return `
          <div class="stops-dir-section" id="stops-group-${this.esc(d.dirId)}" data-dir-id="${this.esc(d.dirId)}">
            <div class="stops-dir-header">
              <div class="stops-dir-header-info">
                <div class="stops-dir-header-title-row">
                  <span class="stops-dir-icon">${dirIcon}</span>
                  <strong class="stops-dir-name">${this.esc(d.name)}</strong>
                  <span class="stops-dir-count-pill">${this.esc(t('stops.count', { n: dirStops.length }))}</span>
                </div>
              </div>
              <button type="button" class="btn-select-dir-view" data-dir-id="${this.esc(d.dirId)}" title="${this.esc(t('stops.filterDirTitle'))}">
                <span>${this.esc(t('stops.filterDir'))}</span>
                <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6"/></svg>
              </button>
            </div>
            
            <div class="stops-dir-items-list">
              ${dirStops.map((s, i) => this._renderStopRow(s, i, { currentTargetId, dirId: d.dirId, t })).join('')}
            </div>
          </div>
        `;
      }).join('');

      container.innerHTML = html;
    } else {
      // Single direction mode
      container.innerHTML = stops.map((s, i) => this._renderStopRow(s, i, { currentTargetId, t })).join('');
    }
    const listSearchVal = document.getElementById('stop-search-input')?.value?.trim();
    if (listSearchVal) this.filterListStops?.(listSearchVal);
  }

  setTargetStop(stopId) {
    this._cancelRailStationRequest();
    const routeKey = `${this.activeLineId}_${this.activeDirection}`;
    const rawTarget = String(stopId || '').toLowerCase().trim();
    const foundStop = (this.allStops || []).find(s => 
      String(s.id || s.mouteStopId || s.code || '').toLowerCase() === rawTarget ||
      String(s.name || '').toLowerCase() === rawTarget ||
      String(s.name || '').toLowerCase().includes(rawTarget)
    );
    const resolvedId = foundStop ? String(foundStop.id || foundStop.code) : String(stopId);

    this.targetStopsByLine[routeKey] = resolvedId;
    this.targetStopsByLine[this.activeLineId] = resolvedId;
    localStorage.setItem('bad_amb_target_stops', JSON.stringify(this.targetStopsByLine));

    // Instant SWR Target Card render from client cache if available (<0ms)
    const etaCacheKey = `${routeKey}_${resolvedId}`;
    const cachedEta = this.targetEtaCache.get(etaCacheKey);
    if (cachedEta && (Date.now() - cachedEta.ts < this.TARGET_ETA_TTL_MS)) {
      this.renderTargetCard(cachedEta.data, this.activeLineData);
    } else {
      const stopObj = foundStop || this.allStops.find(s => String(s.id || s.mouteStopId || s.code) === resolvedId);
      if (stopObj) {
        const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
        const destName = this.activeLineData?.directions?.[0]?.name || this.activeLineData?.name || t('common.destination');
        this.renderTargetCardLoading(this.activeLineData, stopObj.name, stopObj.code || stopObj.id, destName);
      }
    }

    this.refreshAllData(false);
  }

  // ==========================================
  // 7. STOP INSPECTION MODAL (UNIVERSAL)
  // ==========================================

  /** Real-time source labels: Mataró's buses come from Avanza's SIRI feed;
   *  a train line's times are the operator's GTFS-RT forecasts, not GPS. */
  rtSourceKey(key) {
    return window.TransitUtils?.isRailLineId?.(this.activeLineId) ? `${key}Rail` : key;
  }

  async inspectStop(stopId, stopName, stopSeq = null, dirId = null) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    this._inspectArgs = [stopId, stopName, stopSeq, dirId];
    this._resolvedStopDirection = dirId ? String(dirId) : null;
    const modal = document.getElementById('stop-modal-backdrop');
    const titleEl = document.getElementById('modal-stop-title');
    const subEl = document.getElementById('modal-stop-subtitle');
    const listEl = document.getElementById('modal-departures-list');
    const countBadge = document.getElementById('modal-departures-count-badge');
    const setTargetBtn = document.getElementById('modal-set-target-btn');
    
    const prevBtn = document.getElementById('modal-prev-stop-btn');
    const prevName = document.getElementById('modal-prev-stop-name');
    const nextBtn = document.getElementById('modal-next-stop-btn');
    const nextName = document.getElementById('modal-next-stop-name');
    const seqBadge = document.getElementById('modal-stop-seq-badge');

    if (!modal) return;

    let stopsList = this.allStops || [];
    let currIndex = -1;

    if (stopSeq !== null && stopSeq !== undefined && Number.isInteger(stopSeq) && stopSeq >= 1 && stopSeq <= stopsList.length) {
      currIndex = stopSeq - 1;
    } else {
      currIndex = stopsList.findIndex(s => String(s.id || s.mouteStopId || s.code) === String(stopId));
    }

    if (currIndex === -1 && this.availableLines) {
      for (const line of this.availableLines) {
        for (const dir of (line.directions || [])) {
          const idx = (dir.stops || []).findIndex(s => String(s.id || s.mouteStopId || s.code) === String(stopId));
          if (idx !== -1) {
            stopsList = dir.stops;
            currIndex = idx;
            // Remember which direction owns this stop so that in 'ambdós'
            // mode the departures fetch targets the correct direction.
            this._resolvedStopDirection = String(dir.dirId || dir.id || '');
            break;
          }
        }
        if (currIndex !== -1) break;
      }
    }

    const totalStops = stopsList.length;
    const currStop = currIndex >= 0 ? stopsList[currIndex] : null;

    const displayName = stopName || currStop?.name || t('stop.fallbackName');
    const displayCode = stopId || currStop?.code || currStop?.id || '--';

    if (titleEl) titleEl.textContent = displayName;
    if (subEl) subEl.textContent = t('inspect.codeId', { code: displayCode });

    // SWR Cache Lookup for Instant 0ms Rendering
    const stopCacheKey = `${this.activeLineId}_${this.activeDirection}_${stopId}`;
    const cachedEntry = this.stopDeparturesCache.get(stopCacheKey);

    if (cachedEntry && cachedEntry.data) {
      // 0ms Instant Optimistic Render from memory cache
      this.renderModalDepartures(cachedEntry.data, stopId, currIndex, stopsList);
    } else {
      if (countBadge) countBadge.innerHTML = '<span class="loading-spinner-inline" style="width:10px;height:10px;border-width:1.5px;"></span>';
      if (listEl) listEl.innerHTML = `<div class="departures-loading-placeholder"><span class="loading-spinner-inline"></span> ${this.esc(t('stop.loadDepartures'))}</div>`;
    }

    if (seqBadge) {
      seqBadge.textContent = currIndex >= 0 ? t('inspect.seq', { n: currIndex + 1, total: totalStops }) : t('stop.fallbackName');
    }

    let prevStop = null;
    let prevSeq = null;
    let nextStop = null;
    let nextSeq = null;

    if (totalStops > 1 && currIndex >= 0) {
      // Find previous distinct stop
      for (let i = 1; i < totalStops; i++) {
        const pIdx = (currIndex - i + totalStops) % totalStops;
        const cand = stopsList[pIdx];
        if (cand && String(cand.id || cand.mouteStopId || cand.code) !== String(stopId)) {
          prevStop = cand;
          prevSeq = pIdx + 1;
          break;
        }
      }

      // Find next distinct stop
      for (let i = 1; i < totalStops; i++) {
        const nIdx = (currIndex + i) % totalStops;
        const cand = stopsList[nIdx];
        if (cand && String(cand.id || cand.mouteStopId || cand.code) !== String(stopId)) {
          nextStop = cand;
          nextSeq = nIdx + 1;
          break;
        }
      }
    }

    if (prevBtn && prevName) {
      if (prevStop) {
        prevBtn.disabled = false;
        prevName.textContent = prevStop.name.length > 14 ? `${prevStop.name.substring(0, 13)}…` : prevStop.name;
        prevBtn.onclick = (e) => {
          e.preventDefault();
          const pId = prevStop.id || prevStop.mouteStopId || prevStop.code;
          this.inspectStop(pId, prevStop.name, prevSeq);
          const prevCoords = window.TransitUtils.parseCoordPair(prevStop.lat, prevStop.lon);
          if (prevCoords) this.mapController.focusTargetStop(prevCoords.lat, prevCoords.lon);
        };
      } else {
        prevBtn.disabled = true;
        prevName.textContent = t('inspect.start');
        prevBtn.onclick = null;
      }
    }

    if (nextBtn && nextName) {
      if (nextStop) {
        nextBtn.disabled = false;
        nextName.textContent = nextStop.name.length > 14 ? `${nextStop.name.substring(0, 13)}…` : nextStop.name;
        nextBtn.onclick = (e) => {
          e.preventDefault();
          const nId = nextStop.id || nextStop.mouteStopId || nextStop.code;
          this.inspectStop(nId, nextStop.name, nextSeq);
          const nextCoords = window.TransitUtils.parseCoordPair(nextStop.lat, nextStop.lon);
          if (nextCoords) this.mapController.focusTargetStop(nextCoords.lat, nextCoords.lon);
        };
      } else {
        nextBtn.disabled = true;
        nextName.textContent = t('inspect.end');
        nextBtn.onclick = null;
      }
    }

    this._openModalBackdrop(modal, null, { onClose: () => this.closeStopModal() });
    this.loadModalHubConnections(currStop, stopId);

    if (setTargetBtn) {
      setTargetBtn.onclick = () => {
        this.setTargetStop(stopId);
        this.closeStopModal();
      };
    }

    const favBtn = document.getElementById('modal-toggle-fav-btn');
    const footerFavBtn = document.getElementById('modal-footer-fav-btn');
    const updateFavBtnState = () => {
      const isFav = this.isFavoriteStop(stopId);
      if (favBtn) {
        favBtn.classList.toggle('is-favorite', isFav);
        const starIcon = favBtn.querySelector('#modal-star-icon') || favBtn.querySelector('.star-icon');
        const starLabel = favBtn.querySelector('#modal-star-label') || favBtn.querySelector('.star-label');
        if (starIcon) starIcon.textContent = isFav ? '⭐' : '☆';
        if (starLabel) starLabel.textContent = t('fav.label');
        favBtn.setAttribute('title', t(isFav ? 'modal.favRemoveTitle' : 'modal.favAddTitle'));
      }
      if (footerFavBtn) {
        footerFavBtn.classList.toggle('is-favorite', isFav);
        const footerIcon = footerFavBtn.querySelector('#modal-footer-fav-icon') || footerFavBtn.querySelector('.fav-action-icon');
        const footerText = footerFavBtn.querySelector('#modal-footer-fav-text');
        if (footerIcon) footerIcon.textContent = isFav ? '⭐' : '☆';
        if (footerText) footerText.textContent = isFav ? t('fav.label') : t('modal.favAddText');
        footerFavBtn.setAttribute('title', t(isFav ? 'modal.favRemoveTitle' : 'modal.favAddTitle'));
      }
    };

    updateFavBtnState();

    const handleFavToggle = (e) => {
      e.preventDefault();
      this.toggleFavoriteStop(stopId, displayName);
      updateFavBtnState();
    };

    if (favBtn) {
      favBtn.onclick = handleFavToggle;
    }
    if (footerFavBtn) {
      footerFavBtn.onclick = handleFavToggle;
    }

    // Silent background fetch / SWR revalidation
    this._inspectStopReq ||= this._createRequest();
    const reqSeq = (this._inspectStopSeq = (this._inspectStopSeq || 0) + 1);
    const reqStopId = String(stopId);
    const reqLineId = this.activeLineId;
    this._activeInspectStopId = reqStopId;

    const isCurrentInspect = () => (
      this._inspectStopSeq === reqSeq &&
      this._activeInspectStopId === reqStopId &&
      modal.classList.contains('active')
    );

    try {
      let fetchDirection = this.activeDirection || '0';
      if (String(fetchDirection) === 'both' && this._resolvedStopDirection) {
        fetchDirection = this._resolvedStopDirection;
      }
      const endpoint = this.activeLineId
        ? `/api/line/${encodeURIComponent(this.activeLineId)}/stop/${encodeURIComponent(stopId)}/departures?direction=${fetchDirection}`
        : `/api/mataro/stop/${encodeURIComponent(stopId)}/departures`;
      const res = await this._inspectStopReq.json(endpoint);

      if (!isCurrentInspect()) return;

      // A rail station whose timetable cannot be read: say so, rather than
      // an error or an empty board, which would read as "no trains".
      if (!(res.success && res.data) && window.TransitUtils?.isRailLineId?.(reqLineId)) {
        if (listEl) listEl.innerHTML = `<p class="rail-departures-note">${this.esc(t('inspect.railError'))}</p>`;
        if (countBadge) countBadge.textContent = '—';
        return;
      }

      if (res.success && res.data) {
        // Save to cache for subsequent 0ms opens (bounded LRU-style, cap 50)
        if (this.stopDeparturesCache.size >= 50) {
          const oldestKey = this.stopDeparturesCache.keys().next().value;
          if (oldestKey !== undefined) this.stopDeparturesCache.delete(oldestKey);
        }
        this.stopDeparturesCache.set(stopCacheKey, { ts: Date.now(), data: res.data });

        // Modal is still open and displaying this exact stop and request generation
        this.renderModalDepartures(res.data, stopId, currIndex, stopsList);
      }
    } catch (e) {
      if (e?.name === 'AbortError') return;
      if (!isCurrentInspect()) return;
      console.error('Stop departures fetch error:', e);
      if (!cachedEntry && listEl) {
        listEl.innerHTML = `<div style="color:var(--danger); font-size:0.85rem;">${this.esc(t('inspect.fetchError'))}</div>`;
      }
    }
  }

  renderModalDepartures(data, stopId, currIndex, stopsList) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const listEl = document.getElementById('modal-departures-list');
    const countBadge = document.getElementById('modal-departures-count-badge');
    const mapsLink = document.getElementById('modal-maps-link');
    if (!listEl) return;

    const deps = data?.departures || [];
    const stopObj = data?.stop || {};

    if (countBadge) countBadge.textContent = t(deps.length === 1 ? 'dep.countOne' : 'dep.count', { n: deps.length });

    if (mapsLink && stopObj.lat && stopObj.lon) {
      mapsLink.href = `https://www.google.com/maps/search/?api=1&query=${stopObj.lat},${stopObj.lon}`;
    }

    if (deps.length === 0) {
      listEl.innerHTML = `<div style="color:var(--text-muted); font-size:0.85rem; padding:0.5rem;">${this.esc(t('modal.none'))}</div>`;
      return;
    }

    const currStop = (currIndex >= 0 && stopsList) ? stopsList[currIndex] : null;
    const stopSeq = currStop?.seq || (currIndex >= 0 ? currIndex + 1 : null);

    listEl.innerHTML = this.buildDepartureRowsHtml(deps, {
      stopSeq,
      stopId,
      showLineBadge: true,
      fallbackLineId: ''
    });

    // Configure Proximity Wake-Up Alarm Button
    const alarmBtn = document.getElementById('modal-proximity-alarm-btn');
    const alarmBtnText = document.getElementById('modal-alarm-btn-text');
    if (alarmBtn && alarmBtnText) {
      const isAlarmActive = this.activeProximityAlarm && this.activeProximityAlarm.stopId === String(stopId);
      alarmBtn.classList.toggle('active', Boolean(isAlarmActive));
      alarmBtnText.textContent = isAlarmActive ? t('modal.alarmOn') : t('modal.alarmOff');
      alarmBtn.onclick = (e) => {
        e.preventDefault();
        this.toggleProximityAlarm({
          id: String(stopId),
          name: currStop?.name || stopObj?.name || t('stop.fallbackName'),
          lat: stopObj?.lat || currStop?.lat,
          lon: stopObj?.lon || currStop?.lon
        });
      };
    }
  }

  // ==========================================
  // 8. LINE EXPLORER MODAL & GLOBAL SEARCH
  // ==========================================

  cancelLinePickerDebounce() {
    if (this.linePickerDebounceTimer) {
      clearTimeout(this.linePickerDebounceTimer);
      this.linePickerDebounceTimer = null;
    }
  }

  openLinePicker() {
    const backdrop = document.getElementById('line-picker-modal-backdrop');
    const input = document.getElementById('line-picker-search-input');
    if (!backdrop) return;
    this.cancelLinePickerDebounce();
    this.linePickerSearch = '';
    if (!this.linePickerExpandedGroups) this.linePickerExpandedGroups = new Set();
    else this.linePickerExpandedGroups.clear();
    if (input) input.value = '';
    const lines = this.pickerLines();
    const ops = this.catalogOperators();
    const groups = this.linesByOperator(lines, ops);
    this.renderLinePickerHeader({ lines, groups });
    this.renderLinePicker({ lines, ops, groups: (this.linePickerFilter || 'all') === 'all' ? groups : null });
    this._openModalBackdrop(backdrop, input, { onClose: () => this.closeLinePicker() });
  }

  /**
   * The picker's heading from the lines it lists. With Mataró's lines only,
   * the Mataró wording stays as it was; once other operators' lines are
   * listed it names them and counts every line, rather than claiming "the
   * 8 lines of Mataró".
   */
  renderLinePickerHeader(precomputed = null) {
    const lines = precomputed?.lines || this.pickerLines();
    const groups = precomputed?.groups || this.linesByOperator(lines);
    const ops = groups.map(g => g.op);
    if (ops.length <= 1) return;
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const set = (id, text) => { const el = document.getElementById(id); if (el) el.textContent = text; };
    set('line-picker-badge', t('picker.allNetworks'));
    set('line-picker-title', t('picker.headerTitle'));
    set('line-picker-subtitle', t('picker.headerSubtitle', { n: lines.length, m: ops.length, ops: ops.map(o => o.name).join(', ') }));
    const input = document.getElementById('line-picker-search-input');
    if (input) input.placeholder = t('picker.headerSearch');
  }

  closeLinePicker() {
    this.cancelLinePickerDebounce();
    this._closeModalBackdrop(document.getElementById('line-picker-modal-backdrop'));
  }

  renderLinePicker(precomputed = null) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const container = document.getElementById('line-picker-container');
    if (!container) return;

    const { q, matches: matchesQuery } = this._buildLineSearchMatcher(this.linePickerSearch);
    const cityFilter = this.linePickerFilter || 'all';
    const GROUP_PREVIEW = 8;
    const expandedGroups = this.linePickerExpandedGroups || (this.linePickerExpandedGroups = new Set());

    let groups;
    if (precomputed?.groups && !q && cityFilter === 'all') {
      groups = precomputed.groups;
    } else {
      const filterFn = (l) => {
        if (cityFilter.startsWith('op:')) {
          if ((l.agencyId || 'mataro') !== cityFilter.slice(3)) return false;
        } else if (cityFilter !== 'all') {
          const matchId = String(l.id).toLowerCase() === cityFilter.toLowerCase() ||
                          String(l.code).toLowerCase() === `l${cityFilter}`.toLowerCase();
          if (!matchId) return false;
        }
        return matchesQuery(l);
      };

      const sourceLines = precomputed?.lines || this.pickerLines();
      const linesToRender = sourceLines.filter(filterFn);

      if (linesToRender.length === 0) {
        container.innerHTML = `
          <div class="empty-state">
            <div class="empty-state-title">${this.esc(t('picker.noLines'))}</div>
            <div class="empty-state-text">${this.esc(t('picker.noLinesHint'))}</div>
          </div>
        `;
        return;
      }

      groups = this.linesByOperator(linesToRender, precomputed?.ops || null);
    }

    if (groups.length === 0) {
      container.innerHTML = `
        <div class="empty-state">
          <div class="empty-state-title">${this.esc(t('picker.noLines'))}</div>
          <div class="empty-state-text">${this.esc(t('picker.noLinesHint'))}</div>
        </div>
      `;
      return;
    }

    // One group per operator, in catalog order; scales to any number of lines.
    container.innerHTML = groups.map(({ op, lines }) => {
      const groupId = `op:${op.id}`;
      const collapsed = cityFilter === 'all' && q.length < 2 && lines.length > GROUP_PREVIEW && !expandedGroups.has(groupId);
      const shown = collapsed ? lines.slice(0, GROUP_PREVIEW) : lines;
      return `
      <div class="line-category-group">
        <div class="line-category-title">
          <span>${this.esc(op.name)} (${lines.length})</span>
        </div>
        <div class="line-grid">
          ${shown.map(l => {
            const openId = l.lineRef || l.id;
            const isActive = String(openId).toLowerCase() === String(this.activeLineId).toLowerCase();
            return `
              <button type="button" class="line-grid-card ${isActive ? 'active' : ''}" data-line-id="${this.esc(openId)}"${isActive ? ' aria-current="true"' : ''}>
                <span class="line-card-left">
                  <span class="line-card-badge"${this.lineAttr(l)}>${this.esc(l.code)}</span>
                  <span class="line-card-details">
                    <span class="line-card-name">${this.esc(l.code)}: ${this.esc(l.name)}</span>
                    <span class="line-card-sub">
                      <span>${this.esc(l.agency || op.name)}</span>
                      <span>•</span>
                      <span>${this.esc(String(l.mode || '').toLowerCase() === 'rail' ? t('common.train') : (l.directions ? t('common.directions', { n: l.directions.length }) : (l.mode || t('common.inService'))))}</span>
                    </span>
                  </span>
                </span>
                <span class="line-card-arrow" aria-hidden="true">➔</span>
              </button>
            `;
          }).join('')}
        </div>
        ${collapsed ? `<button type="button" class="btn btn-secondary btn-sm btn-expand-picker-group" data-group-id="${this.esc(groupId)}">${this.esc(t('landing.showAllLines', { n: lines.length }))}</button>` : ''}
      </div>
    `;
    }).join('');
  }

  setupLinePicker() {
    const pickerContainer = document.getElementById('line-picker-container');
    pickerContainer?.addEventListener('click', (e) => {
      const expandBtn = e.target.closest('.btn-expand-picker-group');
      if (expandBtn) {
        e.preventDefault();
        const gId = expandBtn.getAttribute('data-group-id');
        if (gId) {
          if (!this.linePickerExpandedGroups) this.linePickerExpandedGroups = new Set();
          this.linePickerExpandedGroups.add(gId);
          this.renderLinePicker();
        }
        return;
      }
      const card = e.target.closest('.line-grid-card');
      if (card) {
        e.preventDefault();
        const lineId = card.getAttribute('data-line-id');
        if (lineId) {
          this.closeLinePicker();
          this.switchLine(lineId);
        }
      }
    });

    document.getElementById('open-line-picker-btn')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.openLinePicker();
    });

    document.getElementById('line-selector-current-info')?.addEventListener('click', (e) => {
      if (e.target.closest('a')) {
        return; // Allow clicking links inside (e.g. PDF link) without opening picker
      }
      e.preventDefault();
      this.openLinePicker();
    });

    document.getElementById('line-picker-close-btn')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.closeLinePicker();
    });

    document.getElementById('line-picker-modal-backdrop')?.addEventListener('click', (e) => {
      if (e.target.id === 'line-picker-modal-backdrop') {
        this.closeLinePicker();
      }
    });

    const input = document.getElementById('line-picker-search-input');
    if (input) {
      input.addEventListener('input', () => {
        this.linePickerSearch = input.value;
        this.cancelLinePickerDebounce();
        if (!input.value.trim()) {
          this.renderLinePicker();
          return;
        }
        this.linePickerDebounceTimer = setTimeout(() => {
          this.linePickerDebounceTimer = null;
          this.renderLinePicker();
        }, 120);
      });
    }

    const filterTabsContainer = document.getElementById('line-picker-filter-tabs');
    if (filterTabsContainer) {
      filterTabsContainer.addEventListener('wheel', (e) => {
        if (e.deltaY !== 0) {
          e.preventDefault();
          filterTabsContainer.scrollLeft += e.deltaY;
        }
      }, { passive: false });
    }

    // The dock is rebuilt from the catalog (renderPickerFilterTabs): one delegated listener.
    filterTabsContainer?.addEventListener('click', (e) => {
      const tab = e.target.closest('[data-city]');
      if (!tab) return;
      e.preventDefault();
      this.cancelLinePickerDebounce();
      this.linePickerFilter = tab.getAttribute('data-city') || 'all';
      filterTabsContainer.querySelectorAll('[data-city]').forEach(t => {
        const on = t === tab;
        t.classList.toggle('is-active', on);
        t.setAttribute('aria-pressed', String(on));
      });
      this.renderLinePicker();
    });

    document.addEventListener('keydown', (e) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        this.openLinePicker();
      }
    });
  }

  setupGlobalSearch() {
    const input = document.getElementById('global-search-input');
    const dropdown = document.getElementById('search-results-dropdown');
    if (!input || !dropdown) return;
    this._globalSearchSeq = 0;
    this._landingSearchSeq = this._landingSearchSeq || 0;
    this._globalSearchCombobox = window.TransitUtils?.attachCombobox
      ? window.TransitUtils.attachCombobox({
          input,
          listbox: dropdown,
          optionSelector: '.search-result-item',
          activeClass: 'is-highlighted',
          openClass: 'active',
          selectFirstOnEnter: true,
          onSelect: (item) => this.selectSearchResultItem(item, input)
        })
      : null;

    input.addEventListener('input', () => {
      this.cancelGlobalSearch();
      const q = input.value.trim();
      const seq = ++this._globalSearchSeq;

      if (q.length < 1) {
        this.globalSearchResults = null;
        dropdown.innerHTML = '';
        if (this._globalSearchCombobox) this._globalSearchCombobox.close({ clearStatus: true });
        else dropdown.classList.remove('active');
        return;
      }

      this.searchDebounceTimer = setTimeout(async () => {
        this.searchDebounceTimer = null;
        if (seq !== this._globalSearchSeq || input.value.trim() !== q) return;
        const controller = new AbortController();
        this._globalSearchAbort = controller;
        try {
          const res = await fetch(`/api/search/stops?q=${encodeURIComponent(q)}`, { signal: controller.signal }).then(r => r.json());
          if (seq !== this._globalSearchSeq || input.value.trim() !== q) return;
          if (res.success && Array.isArray(res.results)) {
            this.globalSearchResults = res.results;
            this.renderSearchResults(res.results, dropdown, input, this._globalSearchCombobox);
          }
        } catch (e) {
          if (e && e.name === 'AbortError') return;
          console.error('Search error:', e);
        } finally {
          if (this._globalSearchAbort === controller) this._globalSearchAbort = null;
        }
      }, 180);
    });

    input.addEventListener('focus', () => {
      if (input.value.trim().length >= 1 && this.globalSearchResults) {
        this.renderSearchResults(this.globalSearchResults, dropdown, input, this._globalSearchCombobox);
      }
    });
  }

  selectSearchResultItem(item, input) {
    if (!item) return;
    this.cancelLandingSearch();
    this.cancelGlobalSearch();
    const type = item.getAttribute('data-type');
    const lineId = item.getAttribute('data-line-id');
    if (input) {
      input.value = '';
    }
    const searchInput = document.getElementById('global-search-input');
    if (searchInput) searchInput.value = '';
    const heroInput = document.getElementById('landing-hero-search-input');
    if (heroInput) heroInput.value = '';
    const clearBtn = document.getElementById('btn-landing-search-clear');
    if (clearBtn) clearBtn.style.display = 'none';
    if (this._landingSearchCombobox) this._landingSearchCombobox.close({ clearStatus: true });
    else document.getElementById('landing-search-results-dropdown')?.classList.remove('active');
    if (this._globalSearchCombobox) this._globalSearchCombobox.close({ clearStatus: true });
    else document.getElementById('search-results-dropdown')?.classList.remove('active');
    this.landingSearch = '';
    this.landingSearchResults = null;

    if (type === 'line') {
      this.switchLine(lineId);
      return;
    }

    const stopId = item.getAttribute('data-stop-id');
    const stopName = item.getAttribute('data-name');
    const coords = window.TransitUtils.parseCoordPair(item.getAttribute('data-lat'), item.getAttribute('data-lon'));

    this.switchLine(lineId);
    if (stopId) {
      this.setTargetStop(stopId);
      if (coords) {
        this.mapController.focusTargetStop(coords.lat, coords.lon);
      }
      this.inspectStop(stopId, stopName);
    }
  }

  renderSearchResults(results, dropdown, input, combobox = null) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    let itemsToRender = results;
    if (!this.showTrainsInUI) {
      itemsToRender = results.filter(r => !(r.isTrain || r.mode === 'rail'));
    }

    if (itemsToRender.length === 0) {
      const emptyMsg = t('app.searchNoResults');
      dropdown.innerHTML = `<div class="search-results-empty">${this.esc(emptyMsg)}</div>`;
      if (combobox) combobox.open({ announce: true, emptyMessage: emptyMsg });
      else {
        dropdown.classList.add('active');
        window.TransitUtils?.announceStatus?.(emptyMsg, 'polite');
      }
      return;
    }

    const safeColor = (c) => window.TransitUtils?.safeCssColor?.(c) || '#009485';
    const lines = itemsToRender.filter(r => r.isLine);
    const stops = itemsToRender.filter(r => !r.isLine);

    const renderLineItem = (r) => {
      const color = safeColor(r.lineColor);
      const ink = window.TransitUtils?.contrastInk?.(color) || '#ffffff';
      return `
        <div class="search-result-item line-item" data-type="line" data-line-id="${this.esc(r.lineId)}" style="border-left:3px solid ${this.esc(color)};">
          <div class="search-result-left">
            <span class="search-result-badge" style="background:${this.esc(color)};color:${this.esc(ink)};">${this.esc(r.lineCode)}</span>
            <div class="search-result-info">
              <div class="search-result-name">${this.esc(r.lineName)}</div>
              <div class="search-result-zone">${this.esc(r.zone || r.agency || t('app.searchLineFallback'))}</div>
            </div>
          </div>
          <span class="search-result-action">${this.esc(t('app.searchSwitch'))}</span>
        </div>
      `;
    };

    const stopPinSvg = '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 22s7-6.2 7-12a7 7 0 1 0-14 0c0 5.8 7 12 7 12Z"/><circle cx="12" cy="10" r="2.5"/></svg>';

    const renderStopItem = (r) => {
      const color = safeColor(r.lineColor);
      const ink = window.TransitUtils?.contrastInk?.(color) || '#ffffff';
      const zoneText = String(r.zone || '');
      const lineCode = String(r.lineCode || '').trim();
      const zoneHasCode = lineCode && new RegExp(`(^|[^a-zA-Z0-9])${lineCode.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}([^a-zA-Z0-9]|$)`, 'i').test(zoneText);
      const miniBadge = (lineCode && !zoneHasCode)
        ? `<span class="search-result-mini-badge" style="background:${this.esc(color)};color:${this.esc(ink)};">${this.esc(lineCode)}</span> `
        : '';
      return `
        <div class="search-result-item stop-item" data-type="stop" data-line-id="${this.esc(r.lineId)}" data-stop-id="${this.esc(r.stopId)}" data-name="${this.esc(r.stopName || '')}" data-lat="${this.esc(window.TransitUtils.formatCoordAttr(r.lat))}" data-lon="${this.esc(window.TransitUtils.formatCoordAttr(r.lon))}">
          <div class="search-result-left">
            <span class="search-result-stop-icon" aria-hidden="true">${stopPinSvg}</span>
            <div class="search-result-info">
              <div class="search-result-name">${this.esc(r.stopName)}</div>
              <div class="search-result-zone">${miniBadge}${this.esc(zoneText)}${r.code && !r.isTrain ? ` • ${this.esc(t('app.searchCode', { code: r.code }))}` : ''}</div>
            </div>
          </div>
          <span class="search-result-action">${this.esc(t('app.searchView'))}</span>
        </div>
      `;
    };

    const parts = [];
    if (lines.length > 0) {
      parts.push(`<div class="search-results-section" role="presentation">${this.esc(t('app.searchSectionLines'))} (${lines.length})</div>`);
      parts.push(...lines.map(renderLineItem));
    }
    if (stops.length > 0) {
      parts.push(`<div class="search-results-section" role="presentation">${this.esc(t('app.searchSectionStops'))} (${stops.length})</div>`);
      parts.push(...stops.map(renderStopItem));
    }
    dropdown.innerHTML = parts.join('');

    if (combobox) {
      combobox.open({ announce: true });
    } else {
      dropdown.classList.add('active');
      if (!dropdown._hasItemDelegation) {
        dropdown._hasItemDelegation = true;
        dropdown.addEventListener('click', (e) => {
          const item = e.target.closest('.search-result-item');
          if (item) this.selectSearchResultItem(item, input);
        });
      }
    }
  }

  // ==========================================
  // 9. EVENT LISTENERS & MAP CONTROLS
  // ==========================================

  setupEventListeners() {
    this.setupPageVisibility();

    // The technical telemetry card starts folded: most riders only need the
    // route below it. Each browser remembers whether it was opened.
    const telemetryToggle = document.getElementById('telemetry-toggle');
    if (telemetryToggle) {
      let telemetryOpen = false;
      try { telemetryOpen = localStorage.getItem('arribo_telemetry_open') === '1'; } catch { telemetryOpen = false; }
      this.setTelemetryExpanded(telemetryOpen);
      telemetryToggle.addEventListener('click', () => {
        const open = telemetryToggle.getAttribute('aria-expanded') !== 'true';
        this.setTelemetryExpanded(open);
        try { localStorage.setItem('arribo_telemetry_open', open ? '1' : '0'); } catch { /* storage unavailable: still toggles */ }
      });
    }

    // Delegated handler replacing inline onclick attributes (CSP compliance)
    document.addEventListener('click', (e) => {
      const websiteLink = e.target.closest('.line-website-link');
      if (websiteLink) {
        e.stopPropagation();
        return;
      }
      const lineRow = e.target.closest('[data-open-line]');
      if (lineRow) {
        this.switchLine(lineRow.dataset.openLine);
      }
    });

    // Timeline Horizontal Interaction (Mouse Wheel, Drag-to-Scroll, Arrow Navigation)
    const timelineContainer = document.getElementById('corridor-timeline-container');
    if (timelineContainer) {
      // 1. Mouse wheel horizontal scrolling (translates deltaY to scrollLeft)
      timelineContainer.addEventListener('wheel', (e) => {
        const track = e.target.closest('.corridor-timeline-track');
        if (!track) return;
        if (e.deltaY !== 0 && Math.abs(e.deltaY) >= Math.abs(e.deltaX)) {
          e.preventDefault();
          track.scrollLeft += e.deltaY * 1.2;
        }
      }, { passive: false });

      // 2. Mouse Drag-to-Scroll (Fluid pan)
      let isDragging = false;
      let startX = 0;
      let startScroll = 0;
      let activeTrack = null;

      const onMouseMove = (e) => {
        if (!isDragging || !activeTrack) return;
        const dx = e.pageX - startX;
        if (Math.abs(dx) > 4) {
          this._timelineDragged = true;
          e.preventDefault();
        }
        activeTrack.scrollLeft = startScroll - dx;
      };

      const onMouseUp = () => {
        if (isDragging && activeTrack) {
          activeTrack.classList.remove('is-dragging');
        }
        isDragging = false;
        activeTrack = null;
        window.removeEventListener('mousemove', onMouseMove);
        window.removeEventListener('mouseup', onMouseUp);
        setTimeout(() => { this._timelineDragged = false; }, 60);
      };

      timelineContainer.addEventListener('mousedown', (e) => {
        const track = e.target.closest('.corridor-timeline-track');
        if (!track || e.target.closest('button')) return;
        isDragging = true;
        activeTrack = track;
        startX = e.pageX;
        startScroll = track.scrollLeft;
        this._timelineDragged = false;
        track.classList.add('is-dragging');
        window.addEventListener('mousemove', onMouseMove);
        window.addEventListener('mouseup', onMouseUp);
      });

      // 3. Update arrow button states on scroll
      timelineContainer.addEventListener('scroll', (e) => {
        const track = e.target.closest('.corridor-timeline-track');
        if (track) this.updateTimelineScrollButtons(track);
      }, { capture: true, passive: true });
    }

    // Dynamic Direction buttons delegation
    const dirGroup = document.getElementById('direction-toggle-group');
    if (dirGroup) {
      dirGroup.addEventListener('click', (e) => {
        const btn = e.target.closest('.btn-direction');
        if (!btn) return;
        e.preventDefault();
        const dirId = btn.getAttribute('data-dir-id') || btn.getAttribute('data-direction');
        if (dirId && dirId !== this.activeDirection) {
          this.switchDirection(dirId);
        }
      });
    }

    // Global Event Delegation Dispatcher (AGENTS.md §8 compliant)
    document.addEventListener('click', (e) => {
      // 0. Timeline scroll navigation buttons (< and >)
      const timelineScrollBtn = e.target.closest('.btn-timeline-scroll');
      if (timelineScrollBtn) {
        e.preventDefault();
        const wrapper = timelineScrollBtn.closest('.corridor-timeline-wrapper');
        const track = wrapper?.querySelector('.corridor-timeline-track');
        if (track) {
          const isLeft = timelineScrollBtn.classList.contains('btn-timeline-scroll-left');
          track.scrollBy({ left: isLeft ? -260 : 260, behavior: 'smooth' });
        }
        return;
      }

      // 1. Corridor Steps Timeline delegation
      const step = e.target.closest('.corridor-step');
      if (step) {
        if (this._timelineDragged) {
          return;
        }
        e.preventDefault();
        const targetId = step.getAttribute('data-target-id');
        if (targetId) {
          this.setTargetStop(targetId);
        }
        return;
      }

      // 2. Direction selection action buttons delegation (from Stops Browser, Header Pills, Toolbar & Timeline)
      const dirBtn = e.target.closest('.btn-select-dir-view, .btn-timeline-select-dir, .btn-stops-card-pill, .btn-stops-dir-tab');
      if (dirBtn) {
        e.preventDefault();
        const dirId = dirBtn.getAttribute('data-dir-id');
        if (dirId && dirId !== this.activeDirection) {
          this.switchDirection(dirId);
        }
        return;
      }

      // 3. Direction Jump Navigator Buttons delegation (smooth scroll inside stops browser)
      const jumpBtn = e.target.closest('.btn-dir-jump');
      if (jumpBtn) {
        e.preventDefault();
        const targetId = jumpBtn.getAttribute('data-dir-target');
        if (targetId) {
          const targetEl = document.getElementById(targetId);
          if (targetEl) {
            targetEl.scrollIntoView({ behavior: 'smooth', block: 'start' });
          }
        }
        return;
      }

      // 4. Click departure item to focus bus on map delegation
      const depItem = e.target.closest('.departure-item.clickable-bus-dep');
      if (depItem) {
        e.preventDefault();
        const vId = depItem.getAttribute('data-vehicle-id');
        const lat = parseFloat(depItem.getAttribute('data-bus-lat'));
        const lon = parseFloat(depItem.getAttribute('data-bus-lon'));
        const stopSeq = parseInt(depItem.getAttribute('data-stop-seq'), 10) || null;
        const stopId = depItem.getAttribute('data-stop-id') || null;
        const depIdx = parseInt(depItem.getAttribute('data-dep-index'), 10) || 0;
        const coords = (lat && lon && !isNaN(lat) && !isNaN(lon)) ? { lat, lon } : null;

        this.focusBusOnMap(vId, coords, stopSeq, stopId, depIdx);
        return;
      }
    });

    // Keyboard activation for clickable departure cards
    document.addEventListener('keydown', (e) => {
      if (e.key === 'Enter' || e.key === ' ') {
        if (e.target.closest?.('input, textarea, select, button, a')) return;
        const depItem = e.target.closest?.('.departure-item.clickable-bus-dep');
        if (depItem) {
          e.preventDefault();
          depItem.click();
        }
      }
    });

    // Stops Browser List delegation
    const stopsList = document.getElementById('stops-list-scroll');
    if (stopsList) {
      stopsList.addEventListener('click', (e) => {
        // If clicking a direction action button or jump button, skip
        if (e.target.closest('.btn-select-dir-view') || e.target.closest('.btn-dir-jump')) return;
        
        const row = e.target.closest('.stop-row-item');
        if (!row) return;
        e.preventDefault();
        const stopId = row.getAttribute('data-stop-id');
        const stopName = row.getAttribute('data-stop-name');
        const dirId = row.getAttribute('data-dir-id');
        if (stopId) {
          this.inspectStop(stopId, stopName, null, dirId);
        }
      });
    }

    // Stops View Mode Switcher (List vs Schematic Thermometer)
    const modePills = document.getElementById('stops-view-mode-pills');
    if (modePills) {
      modePills.addEventListener('click', (e) => {
        const btn = e.target.closest('.btn-stops-view-mode');
        if (!btn) return;
        e.preventDefault();
        const mode = btn.getAttribute('data-mode') || 'schematic';
        this.setStopsViewMode(mode);
      });
    }


    // Schematic Thermometer container delegation (AGENTS.md §8 compliant)
    const schematicContainer = document.getElementById('stops-schematic-scroll');
    if (schematicContainer) {
      schematicContainer.addEventListener('click', (e) => {
        // Share bus button clicked
        const shareBtn = e.target.closest('[data-share-bus]');
        if (shareBtn) {
          e.preventDefault();
          e.stopPropagation();
          const busId = shareBtn.getAttribute('data-share-bus');
          this.shareLiveBus(busId);
          return;
        }

        // Bus chip clicked -> focus bus on map
        const busChip = e.target.closest('.schematic-bus-chip');
        if (busChip) {
          e.preventDefault();
          const vId = busChip.getAttribute('data-vehicle-id');
          const coords = window.TransitUtils.parseCoordPair(busChip.getAttribute('data-lat'), busChip.getAttribute('data-lon'));
          if (coords) {
            this.focusBusOnMap(vId, coords);
          }
          return;
        }

        // Station node clicked -> inspect stop departures
        const node = e.target.closest('.schematic-station-item');
        if (node) {
          e.preventDefault();
          const stopId = node.getAttribute('data-stop-id');
          const stopName = node.getAttribute('data-stop-name');
          const dirId = node.getAttribute('data-dir-id');
          if (stopId) {
            this.inspectStop(stopId, stopName, null, dirId);
          }
        }
      });
    }

    // Target Stop Dropdown
    document.getElementById('target-stop-select')?.addEventListener('change', (e) => {
      if (e.target.value) this.setTargetStop(e.target.value);
    });

    // Target Stop Quick Action Buttons
    document.getElementById('btn-target-focus-map')?.addEventListener('click', (e) => {
      e.preventDefault();
      const stopObj = this.getCurrentTargetStop();

      // 1. Smoothly scroll directly down to the interactive map
      const mapCard = document.getElementById('map-card');
      if (mapCard) {
        mapCard.scrollIntoView({ behavior: 'smooth', block: 'start' });
      }

      // 2. Focus and highlight stop on Leaflet map
      if (stopObj && stopObj.lat && stopObj.lon) {
        this.mapController?.focusTargetStop(stopObj.lat, stopObj.lon, stopObj.id || stopObj.code);
      } else if (this.mapController) {
        this.mapController.invalidateSize();
      }
    });

    document.getElementById('btn-target-toggle-fav')?.addEventListener('click', (e) => {
      e.preventDefault();
      const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
      const stopObj = this.getCurrentTargetStop();
      const sId = stopObj?.id || stopObj?.code;
      const sName = stopObj?.name || document.getElementById('target-stop-title')?.textContent || t('stopFeat.stopFallback', { id: sId });
      if (sId) {
        this.toggleFavoriteStop(sId, sName, [this.activeLineId || 'L1']);
        this.updateTargetFavButton(sId);
      }
    });

    // Refresh Button
    document.getElementById('btn-refresh')?.addEventListener('click', (e) => { 
      e.preventDefault(); 
      this.refreshAllData(false); 
    });

    // Sound Alarm Button
    document.getElementById('btn-sound')?.addEventListener('click', (e) => { 
      e.preventDefault(); 
      this.toggleSound(); 
    });

    // Light / Dark Theme Toggle Button
    document.getElementById('btn-theme-toggle')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.toggleTheme();
    });

    // Modal Close Button & Backdrop
    document.getElementById('modal-close-btn')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.closeStopModal();
    });

    document.getElementById('stop-modal-backdrop')?.addEventListener('click', (e) => {
      if (e.target.id === 'stop-modal-backdrop') {
        this.closeStopModal();
      }
    });

    // Filter Stops Browser Input (supporting both Thermometer and List modes)
    const searchInput = document.getElementById('stop-search-input');
    const clearSearchBtn = document.getElementById('btn-clear-stop-search');

    if (searchInput) {
      searchInput.addEventListener('input', (e) => {
        const q = (e.target.value || '').toLowerCase().trim();
        if (this.stopsViewMode === 'schematic') {
          this.filterSchematicStops(q);
        } else {
          this.filterListStops(q);
        }
      });

      searchInput.addEventListener('keydown', (e) => {
        if (e.key === 'Escape') {
          searchInput.value = '';
          if (this.stopsViewMode === 'schematic') {
            this.filterSchematicStops('');
          } else {
            this.filterListStops('');
          }
        }
      });
    }

    if (clearSearchBtn) {
      clearSearchBtn.addEventListener('click', () => {
        if (searchInput) {
          searchInput.value = '';
          searchInput.focus();
          if (this.stopsViewMode === 'schematic') {
            this.filterSchematicStops('');
          } else {
            this.filterListStops('');
          }
        }
      });
    }

    // Back to Landing / Home Navigation via Logo and Buttons
    const logoGroup = document.getElementById('header-logo-group');
    if (logoGroup) {
      logoGroup.addEventListener('click', (e) => {
        e.preventDefault();
        this.navigateToLanding();
      });
      logoGroup.addEventListener('keydown', (e) => {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          this.navigateToLanding();
        }
      });
    }

    document.getElementById('btn-line-schedule')?.addEventListener('click', (e) => {
      e.preventDefault();
      if (this.isMapWidthExpanded()) {
        this.setStopsViewMode('schedule');
        const card = document.querySelector('.stops-browser-card');
        if (card) card.scrollIntoView({ behavior: 'smooth', block: 'start' });
      } else {
        this.loadLineSchedule();
        const card = document.getElementById('line-schedule-card');
        if (card) card.scrollIntoView({ behavior: 'smooth', block: 'start' });
      }
    });
    document.getElementById('btn-back-to-landing')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.navigateToLanding();
    });

    // Footer Quick Links
    document.getElementById('footer-link-home')?.addEventListener('click', (e) => { 
      e.preventDefault(); 
      this.navigateToLanding(); 
    });
    document.getElementById('footer-link-lines')?.addEventListener('click', (e) => { 
      e.preventDefault(); 
      this.navigateToLanding(); 
    });
    document.getElementById('footer-link-incidents')?.addEventListener('click', (e) => { 
      e.preventDefault(); 
      this.openDisruptionsModal(''); 
    });
    document.getElementById('footer-link-journalism')?.addEventListener('click', (e) => { 
      e.preventDefault(); 
      this.openJournalismModal(24); 
    });

    // Window Hashchange & Popstate (Browser Back/Forward Navigation)
    const handleRouteNav = () => {
      this.parseUrlHash();
      if (this.activeLineId) {
        this.showActiveLineView();
        this.updateActiveLineFavButton();
        this.syncSchedulePlacement();
        if (!this.isMapWidthExpanded() || this.stopsViewMode === 'schedule') {
          this.loadLineSchedule();
        }
        this.refreshAllData(true);
      } else {
        this.showLandingView();
        this.renderLandingLines();
      }
    };

    window.addEventListener('hashchange', handleRouteNav);
    window.addEventListener('popstate', handleRouteNav);

    this.setupGlobalSearch();
    this.setupLinePicker();
    this.setupMapResizeControls();
    this.setupWorkspaceCardOrder();
    this.setupDisruptionsModal();
    this.setupPlannerEvents();
    this.setupTrafficEvents();
    this.setupProximityAlarmEvents();
  }

  // ==========================================
  // DISRUPTIONS & SERVICE ALERTS MODAL
  // ==========================================

  closeStopModal() {
    this._inspectStopSeq = (this._inspectStopSeq || 0) + 1;
    this._activeInspectStopId = null;
    this._inspectStopReq?.cancel();
    this._hubConnSeq = (this._hubConnSeq || 0) + 1;
    this._hubConnReq?.cancel();
    this._closeModalBackdrop(document.getElementById('stop-modal-backdrop'));
  }

  async loadModalHubConnections(currStop, stopId) {
    const box = document.getElementById('modal-hub-connections');
    if (!box) {
      this._hubConnSeq = (this._hubConnSeq || 0) + 1;
      this._hubConnReq?.cancel();
      return;
    }
    box.hidden = true;
    box.innerHTML = '';
    const lat = Number(currStop?.lat ?? currStop?.latitude);
    const lon = Number(currStop?.lon ?? currStop?.longitude);
    if (!Number.isFinite(lat) || !Number.isFinite(lon) || (lat === 0 && lon === 0)) {
      this._hubConnSeq = (this._hubConnSeq || 0) + 1;
      this._hubConnReq?.cancel();
      return;
    }
    const reqSeq = (this._hubConnSeq = (this._hubConnSeq || 0) + 1);
    this._hubConnReq ||= this._createRequest();
    const exclude = this.activeLineId ? `&excludeLineId=${encodeURIComponent(this.activeLineId)}` : '';
    try {
      const data = await this._hubConnReq.json(`/api/hub/connections?lat=${lat.toFixed(6)}&lon=${lon.toFixed(6)}&radius=180${exclude}`);
      if (this._hubConnSeq !== reqSeq) return;
      const conns = Array.isArray(data?.connections) ? data.connections : [];
      if (conns.length === 0) return;

      const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
      const heading = document.createElement('div');
      heading.className = 'modal-hub-heading';
      heading.textContent = `⇄ ${t('modal.hubConnections')} (${conns.length})`;
      const pills = document.createElement('div');
      pills.className = 'modal-hub-pills';

      for (const c of conns.slice(0, 12)) {
        const btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'modal-hub-pill';
        const distTxt = Number.isFinite(Number(c.distanceMeters)) ? ` · ${Math.round(Number(c.distanceMeters))} m` : '';
        btn.title = `${c.agency || ''} — ${c.stopName || ''}${distTxt}`;

        const badge = document.createElement('span');
        badge.className = 'modal-hub-pill-code';
        badge.textContent = c.code || c.lineId;
        const bg = c.color || '#0ea5e9';
        badge.style.background = bg;
        badge.style.color = window.TransitUtils?.contrastInk?.(bg, c.textColor) || '#ffffff';

        const meta = document.createElement('span');
        meta.className = 'modal-hub-pill-meta';
        meta.textContent = c.agency || '';

        btn.appendChild(badge);
        btn.appendChild(meta);
        btn.addEventListener('click', () => {
          this.closeStopModal();
          if (c.lineId) {
            this.switchLine(c.lineId, c.stopId || null);
          }
        });
        pills.appendChild(btn);
      }

      box.appendChild(heading);
      box.appendChild(pills);
      box.hidden = false;
    } catch (err) {
      if (err?.name === 'AbortError') return;
      // Non-critical enhancement; ignore network errors.
    }
  }

  setupWorkspaceCardOrder() {
    const grid = document.getElementById('view-explorer-grid');
    const toggleBtn = document.getElementById('btn-reorder-cards');
    const banner = document.getElementById('reorder-mode-banner');
    const doneBtn = document.getElementById('btn-reorder-done');
    const resetBtn = document.getElementById('btn-reorder-reset');
    if (!grid) return;

    const STORAGE_KEY = 'arribo_line_card_order_v2';
    const DEFAULT_ORDER = ['target', 'departures', 'map', 'schedule', 'telemetry', 'stops'];
    const LEFT_IDS = new Set(['target', 'departures', 'stops']);
    const RIGHT_IDS = new Set(['map', 'schedule', 'telemetry']);
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);

    const loadOrder = () => {
      try {
        const raw = JSON.parse(localStorage.getItem(STORAGE_KEY) || 'null');
        if (Array.isArray(raw) && raw.length === DEFAULT_ORDER.length && DEFAULT_ORDER.every(id => raw.includes(id))) {
          return raw;
        }
      } catch {}
      return [...DEFAULT_ORDER];
    };

    let order = loadOrder();
    const cards = Array.from(grid.querySelectorAll('[data-workspace-card]'));
    const cardMap = new Map(cards.map(c => [c.getAttribute('data-workspace-card'), c]));

    const isCardVisible = (id) => {
      const el = cardMap.get(id);
      if (!el || el.hidden) return false;
      const st = window.getComputedStyle(el);
      return st.display !== 'none' && st.visibility !== 'hidden';
    };

    const getGroupFor = (id) => {
      const singleCol = window.matchMedia('(max-width: 1080px)').matches;
      const pool = singleCol ? order : order.filter(x => (LEFT_IDS.has(id) ? LEFT_IDS.has(x) : RIGHT_IDS.has(x)));
      return pool.filter(isCardVisible);
    };

    const applyOrder = () => {
      cards.forEach(card => {
        const id = card.getAttribute('data-workspace-card');
        const idx = order.indexOf(id);
        if (idx >= 0) {
          card.style.order = String(idx + 1);
          const group = getGroupFor(id);
          const gIdx = group.indexOf(id);
          const upBtn = card.querySelector('[data-reorder-dir="up"]');
          const downBtn = card.querySelector('[data-reorder-dir="down"]');
          if (upBtn) upBtn.disabled = gIdx <= 0;
          if (downBtn) downBtn.disabled = gIdx < 0 || gIdx >= group.length - 1;
        }
      });
      this.mapController?.invalidateSize();
    };

    const saveOrder = () => {
      try { localStorage.setItem(STORAGE_KEY, JSON.stringify(order)); } catch {}
    };

    const resetOrder = () => {
      order = [...DEFAULT_ORDER];
      saveOrder();
      applyOrder();
    };

    const labelFor = (id) => {
      const el = cardMap.get(id);
      const heading = el?.querySelector('h2, h3, strong')?.textContent?.trim();
      return heading || id;
    };

    const syncReorderI18n = () => {
      const active = grid.classList.contains('is-reordering');
      if (toggleBtn) {
        const label = toggleBtn.querySelector('span');
        if (label) label.textContent = t(active ? 'line.reorderDone' : 'line.reorderBtn');
      }
      const upLabel = t('line.moveUp');
      const downLabel = t('line.moveDown');
      const resetLabel = t('line.reorderReset');
      cards.forEach(c => {
        const lbl = c.querySelector('.card-reorder-label');
        if (lbl) lbl.textContent = labelFor(c.getAttribute('data-workspace-card'));
        const upBtn = c.querySelector('[data-reorder-dir="up"]');
        if (upBtn) {
          upBtn.setAttribute('title', upLabel);
          upBtn.setAttribute('aria-label', upLabel);
        }
        const downBtn = c.querySelector('[data-reorder-dir="down"]');
        if (downBtn) {
          downBtn.setAttribute('title', downLabel);
          downBtn.setAttribute('aria-label', downLabel);
        }
        const cardResetBtn = c.querySelector('[data-reorder-dir="reset"]');
        if (cardResetBtn) {
          cardResetBtn.setAttribute('title', resetLabel);
          cardResetBtn.setAttribute('aria-label', resetLabel);
        }
      });
    };

    const setWorkspaceReordering = (active) => {
      const isActive = Boolean(active);
      grid.classList.toggle('is-reordering', isActive);
      if (toggleBtn) {
        toggleBtn.classList.toggle('active', isActive);
        toggleBtn.setAttribute('aria-pressed', isActive ? 'true' : 'false');
      }
      if (banner) {
        banner.hidden = !isActive;
      }
      syncReorderI18n();
      if (isActive) {
        const settingsMenu = document.getElementById('header-settings-menu');
        const settingsBtn = document.getElementById('btn-header-settings');
        if (settingsMenu) settingsMenu.hidden = true;
        settingsBtn?.setAttribute?.('aria-expanded', 'false');
        applyOrder();
      }
    };

    this._syncWorkspaceReorderI18n = syncReorderI18n;
    this._setWorkspaceReordering = setWorkspaceReordering;

    cards.forEach(card => {
      const id = card.getAttribute('data-workspace-card');
      if (!id || card.querySelector('.card-reorder-bar')) return;
      const bar = document.createElement('div');
      bar.className = 'card-reorder-bar';
      bar.innerHTML = `
        <span class="card-reorder-label">${this.esc(labelFor(id))}</span>
        <div class="card-reorder-btns">
          <button type="button" class="card-reorder-btn" data-reorder-dir="up" title="${this.esc(t('line.moveUp'))}" aria-label="${this.esc(t('line.moveUp'))}">↑</button>
          <button type="button" class="card-reorder-btn" data-reorder-dir="down" title="${this.esc(t('line.moveDown'))}" aria-label="${this.esc(t('line.moveDown'))}">↓</button>
          <button type="button" class="card-reorder-btn" data-reorder-dir="reset" title="${this.esc(t('line.reorderReset'))}" aria-label="${this.esc(t('line.reorderReset'))}">↺</button>
        </div>
      `;
      bar.addEventListener('click', (e) => {
        const btn = e.target.closest('[data-reorder-dir]');
        if (!btn) return;
        const dir = btn.getAttribute('data-reorder-dir');
        if (dir === 'reset') {
          resetOrder();
          return;
        }
        const group = getGroupFor(id);
        const gIdx = group.indexOf(id);
        const neighborId = dir === 'up' ? group[gIdx - 1] : (dir === 'down' ? group[gIdx + 1] : null);
        if (!neighborId) return;
        const a = order.indexOf(id);
        const b = order.indexOf(neighborId);
        if (a < 0 || b < 0) return;
        [order[a], order[b]] = [order[b], order[a]];
        saveOrder();
        applyOrder();
      });
      card.prepend(bar);
    });

    if (toggleBtn) {
      toggleBtn.addEventListener('click', () => {
        setWorkspaceReordering(!grid.classList.contains('is-reordering'));
      });
    }

    if (doneBtn) {
      doneBtn.addEventListener('click', () => {
        setWorkspaceReordering(false);
      });
    }

    if (resetBtn) {
      resetBtn.addEventListener('click', () => {
        resetOrder();
      });
    }

    document.addEventListener('keydown', (e) => {
      if (e.key !== 'Escape' || e.defaultPrevented) return;
      if (!grid.classList.contains('is-reordering')) return;
      const settingsMenu = document.getElementById('header-settings-menu');
      if (settingsMenu && !settingsMenu.hidden) return;
      if (window.TransitUtils?.ModalFocusManager?.isOpen?.() || document.querySelector?.('.modal-backdrop.active')) return;
      e.preventDefault();
      setWorkspaceReordering(false);
    });

    if (banner) {
      banner.hidden = !grid.classList.contains('is-reordering');
    }

    window.addEventListener('resize', () => {
      if (grid.classList.contains('is-reordering')) applyOrder();
    });

    applyOrder();
  }

  setupDisruptionsModal() {
    const openBtn = document.getElementById('btn-open-incidents');
    const backdrop = document.getElementById('disruptions-modal-backdrop');
    const closeBtn = document.getElementById('disruptions-modal-close-btn');

    openBtn?.addEventListener('click', (e) => {
      e.preventDefault();
      this.openDisruptionsModal('');
    });

    closeBtn?.addEventListener('click', () => {
      this._closeModalBackdrop(backdrop);
    });

    backdrop?.addEventListener('click', (e) => {
      if (e.target === backdrop) {
        this._closeModalBackdrop(backdrop);
      }
    });
  }

  // ==========================================
  // MAP RESIZE CONTROLS
  // ==========================================

  setupMapResizeControls() {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const expandWidthBtn = document.getElementById('btn-map-expand-width');
    const expandLabel = document.getElementById('map-expand-label') || expandWidthBtn?.querySelector('span');
    const mapContainer = document.getElementById('map-container');
    const explorerGrid = document.querySelector('.explorer-grid');
    const resizeBar = document.getElementById('map-resize-bar');
    const decreaseHeightBtn = document.getElementById('btn-map-height-decrease');
    const increaseHeightBtn = document.getElementById('btn-map-height-increase');

    const MIN_HEIGHT = 260;
    const MAX_HEIGHT = 900;
    const DEFAULT_HEIGHT = 480;
    const EXPANDED_HEIGHT = 560;
    const KEY_STEP = 40;
    const PAGE_STEP = 120;
    const BUTTON_STEP = 80;
    const DRAG_THRESHOLD_PX = 4;
    const HEIGHT_PRESETS = [260, 480, 700, 900];

    const clampHeight = (heightPx) => Math.max(MIN_HEIGHT, Math.min(MAX_HEIGHT, Math.round(heightPx)));

    const getCurrentHeight = () => {
      const inline = parseInt(mapContainer?.style?.height, 10);
      if (Number.isFinite(inline) && inline > 0) return clampHeight(inline);
      const measured = Math.round(mapContainer?.getBoundingClientRect?.().height || mapContainer?.offsetHeight || 0);
      if (measured > 0) return clampHeight(measured);
      const ariaNow = parseInt(resizeBar?.getAttribute?.('aria-valuenow'), 10);
      if (Number.isFinite(ariaNow) && ariaNow > 0) return clampHeight(ariaNow);
      return DEFAULT_HEIGHT;
    };

    const syncResizeState = (heightPx) => {
      const clamped = clampHeight(heightPx);
      if (resizeBar) {
        resizeBar.setAttribute('aria-valuenow', String(clamped));
        resizeBar.setAttribute('aria-valuetext', `${clamped} px`);
      }
      if (decreaseHeightBtn) {
        decreaseHeightBtn.disabled = clamped <= MIN_HEIGHT;
      }
      if (increaseHeightBtn) {
        increaseHeightBtn.disabled = clamped >= MAX_HEIGHT;
      }
      return clamped;
    };

    const applyMapHeight = (heightPx) => {
      const clamped = clampHeight(heightPx);
      if (mapContainer) {
        mapContainer.style.height = `${clamped}px`;
        mapContainer.style.minHeight = `${Math.min(MIN_HEIGHT, clamped)}px`;
        mapContainer.style.maxHeight = 'none';
      }
      syncResizeState(clamped);
      this.mapController?.invalidateSize();
      return clamped;
    };

    const animateResize = (durationMs = 400) => {
      const startTime = performance.now();
      const tick = (now) => {
        this.mapController?.invalidateSize();
        if (now - startTime < durationMs) {
          requestAnimationFrame(tick);
        } else {
          this.mapController?.invalidateSize();
        }
      };
      requestAnimationFrame(tick);
    };

    let isExpanded = false;
    // Label and title follow the state and the language (also redrawn on arribo:lang).
    const applyExpandLabels = () => {
      const expanded = explorerGrid ? explorerGrid.classList.contains('expanded-width') : isExpanded;
      if (expandLabel) expandLabel.textContent = expanded ? t('map.normal') : t('map.wide');
      if (expandWidthBtn) expandWidthBtn.title = expanded ? t('map.shrinkTitle') : t('map.expandTitle');
    };
    this._applyMapExpandLabels = applyExpandLabels;
    applyExpandLabels();
    expandWidthBtn?.addEventListener('click', (e) => {
      e.preventDefault();
      isExpanded = !isExpanded;

      const performToggle = () => {
        explorerGrid?.classList.toggle('expanded-width', isExpanded);
        expandWidthBtn.classList.toggle('active', isExpanded);
        this.syncSchedulePlacement();
        applyExpandLabels();
        if (mapContainer) {
          mapContainer.style.height = isExpanded ? `${EXPANDED_HEIGHT}px` : '';
          if (!isExpanded) {
            mapContainer.style.minHeight = '';
            mapContainer.style.maxHeight = '';
          }
        }
        syncResizeState(isExpanded ? EXPANDED_HEIGHT : DEFAULT_HEIGHT);
      };

      if (typeof document.startViewTransition === 'function' && !window.TransitUtils?.prefersReducedMotion?.()) {
        const transition = document.startViewTransition(() => {
          performToggle();
        });
        animateResize(480);
        transition.finished.finally(() => {
          this.mapController?.invalidateSize();
        });
      } else {
        performToggle();
        animateResize(480);
      }
    });

    mapContainer?.addEventListener('transitionend', () => {
      this.mapController?.invalidateSize();
    });

    explorerGrid?.addEventListener('transitionend', () => {
      this.mapController?.invalidateSize();
    });

    if (resizeBar && mapContainer) {
      let isDragging = false;
      let didDrag = false;
      let suppressClick = false;
      let suppressClickTimer = null;
      let startY = 0;
      let startHeight = 0;

      syncResizeState(getCurrentHeight());

      const onStart = (e) => {
        if (e.type === 'mousedown') e.preventDefault();
        isDragging = true;
        didDrag = false;
        startY = (e.touches && e.touches.length > 0) ? e.touches[0].clientY : e.clientY;
        startHeight = getCurrentHeight();
        resizeBar.classList.add('dragging');
        mapContainer.classList.add('is-resizing');
        document.body.style.cursor = 'ns-resize';
        document.body.style.userSelect = 'none';
        window.addEventListener('mousemove', onMove);
        window.addEventListener('touchmove', onMove, { passive: false });
        window.addEventListener('mouseup', onEnd);
        window.addEventListener('touchend', onEnd);
        window.addEventListener('touchcancel', onEnd);
      };

      const onMove = (e) => {
        if (!isDragging) return;
        if (e.cancelable) e.preventDefault();
        const clientY = (e.touches && e.touches.length > 0) ? e.touches[0].clientY : e.clientY;
        if (typeof clientY !== 'number') return;

        const delta = clientY - startY;
        if (Math.abs(delta) >= DRAG_THRESHOLD_PX) {
          didDrag = true;
        }
        if (didDrag) {
          applyMapHeight(startHeight + delta);
        }
      };

      const onEnd = () => {
        if (isDragging) {
          isDragging = false;
          if (didDrag) {
            suppressClick = true;
            if (suppressClickTimer) clearTimeout(suppressClickTimer);
            suppressClickTimer = setTimeout(() => {
              suppressClick = false;
              suppressClickTimer = null;
            }, 0);
          }
          didDrag = false;
          resizeBar.classList.remove('dragging');
          mapContainer.classList.remove('is-resizing');
          document.body.style.cursor = '';
          document.body.style.userSelect = '';
          this.mapController?.invalidateSize();
          window.removeEventListener('mousemove', onMove);
          window.removeEventListener('touchmove', onMove);
          window.removeEventListener('mouseup', onEnd);
          window.removeEventListener('touchend', onEnd);
          window.removeEventListener('touchcancel', onEnd);
        }
      };

      resizeBar.addEventListener('mousedown', onStart);
      resizeBar.addEventListener('touchstart', onStart, { passive: true });

      resizeBar.addEventListener('click', () => {
        if (suppressClick) {
          suppressClick = false;
          if (suppressClickTimer) {
            clearTimeout(suppressClickTimer);
            suppressClickTimer = null;
          }
          return;
        }
        const current = getCurrentHeight();
        const nextPreset = HEIGHT_PRESETS.find((preset) => preset > current) ?? HEIGHT_PRESETS[0];
        applyMapHeight(nextPreset);
      });

      resizeBar.addEventListener('keydown', (e) => {
        const current = getCurrentHeight();
        if (e.key === 'ArrowDown') {
          e.preventDefault();
          applyMapHeight(current + KEY_STEP);
        } else if (e.key === 'ArrowUp') {
          e.preventDefault();
          applyMapHeight(current - KEY_STEP);
        } else if (e.key === 'PageDown') {
          e.preventDefault();
          applyMapHeight(current + PAGE_STEP);
        } else if (e.key === 'PageUp') {
          e.preventDefault();
          applyMapHeight(current - PAGE_STEP);
        } else if (e.key === 'Home') {
          e.preventDefault();
          applyMapHeight(MIN_HEIGHT);
        } else if (e.key === 'End') {
          e.preventDefault();
          applyMapHeight(MAX_HEIGHT);
        }
      });

      decreaseHeightBtn?.addEventListener('click', () => {
        applyMapHeight(getCurrentHeight() - BUTTON_STEP);
      });

      increaseHeightBtn?.addEventListener('click', () => {
        applyMapHeight(getCurrentHeight() + BUTTON_STEP);
      });
    }
  }

  // ==========================================
  // 10. ANIMATION, AUDIO & UTILITIES (LOW-RAM OPTIMIZED)
  // ==========================================

  setupPageVisibility() {
    this.isTabVisible = typeof document !== 'undefined' ? !document.hidden : true;
    document.addEventListener('visibilitychange', () => {
      const wasVisible = this.isTabVisible;
      this.isTabVisible = !document.hidden;

      if (this.isTabVisible && !wasVisible) {
        // User returned to tab: resume animation loop and perform fresh fetch immediately
        this.startAnimationLoop();
        this.setupFleetStream();
        if (this.activeLineId) {
          this.refreshAllData(false);
        } else if (this.networkMap && this.networkMapInView) {
          this.refreshNetworkMap(false);
          this.startNetworkMapTimer();
        }
      } else if (!this.isTabVisible) {
        // User switched to another of their 15 tabs: cancel RAF loop immediately to free up GPU & CPU RAM
        if (this.animFrameId) {
          cancelAnimationFrame(this.animFrameId);
          this.animFrameId = null;
        }
        // Suspend the SSE stream while hidden: the browser reopens it on
        // return with a full fresh snapshot.
        this.closeFleetStream();
        this.stopNetworkMapTimer();
      }
    });
  }

  wakeAnimationLoop() {
    if (this.animFrameId) return;
    this.startAnimationLoop();
  }

  startAnimationLoop() {
    if (this.animFrameId) {
      cancelAnimationFrame(this.animFrameId);
      this.animFrameId = null;
    }

    // The network map animates on the landing page, where activeLineId is null,
    // so it counts as live work for the deep-sleep guard.
    const networkLive = () => Boolean(!this.activeLineId && this.networkMap && this.networkMapInView);

    const step = () => {
      // Deep Sleep: Stop 60fps loop if tab is hidden and neither map has buses
      // to animate (landing page with the network map out of view, or no map).
      if (!this.isTabVisible || (!this.activeLineId && !networkLive())) {
        this.animFrameId = null;
        return;
      }
      const nowSec = Date.now() / 1000;
      let keepAnimating = false;
      if (this.activeLineId && this.mapController) {
        if (this.mapController.stepBusAnimation(nowSec)) {
          keepAnimating = true;
        }
      }
      if (networkLive()) {
        // Same inherited glider maths the single-line map uses; it walks this
        // map's own busMarkersMap, where each entry carries its own line's
        // polyline in `targetPolyline`.
        if (this.networkMap.stepBusAnimation(nowSec)) {
          keepAnimating = true;
        }
      }
      if (keepAnimating) {
        this.animFrameId = requestAnimationFrame(step);
      } else {
        this.animFrameId = null;
      }
    };

    if (this.isTabVisible && (this.activeLineId || networkLive())) {
      this.animFrameId = requestAnimationFrame(step);
    }
  }

  // ==========================================
  // 9c. ALL-LINES NETWORK MAP (LANDING SCREEN)
  // ==========================================

  /**
   * Observes the network-map section and builds the map the first time it
   * scrolls into view. Constructing a second Leaflet map during init() would
   * add tile requests, marker DOM and a ResizeObserver to every landing-page
   * load, most of which the visitor never scrolls far enough to see.
   */
  setupNetworkMapObserver() {
    const section = document.getElementById('landing-network-map-section');
    if (!section) return;

    if (typeof IntersectionObserver === 'undefined') {
      // No observer: build eagerly, but still only while the landing view is up.
      this.networkMapInView = true;
      this.ensureNetworkMap();
      return;
    }

    this.networkMapObserver = new IntersectionObserver((entries) => {
      const entry = entries[entries.length - 1];
      if (!entry) return;
      const inView = entry.isIntersecting;
      if (inView === this.networkMapInView) return;
      this.networkMapInView = inView;
      if (inView) {
        this.ensureNetworkMap();
      } else {
        // Off-screen: stop the poll, keep the built map so returning is instant.
        this.stopNetworkMapTimer();
        if (!this.activeLineId && this.animFrameId) {
          cancelAnimationFrame(this.animFrameId);
          this.animFrameId = null;
        }
      }
    }, { rootMargin: '200px 0px' });
    this.networkMapObserver.observe(section);
  }

  ensureNetworkMap() {
    if (this.networkMap) {
      this.startNetworkMapTimer();
      this.startAnimationLoop();
      return this.networkMap;
    }
    const container = document.getElementById('network-map-container');
    if (!container || typeof window.NetworkMap !== 'function') return null;

    const landingEl = document.getElementById('view-landing');
    if (landingEl?.classList?.contains('active')) {
      document.body?.classList?.add('is-landing-view');
    }

    this.networkMap = new window.NetworkMap('network-map-container');
    this.setupNetworkMapFullscreen();
    // Colours come from the same catalog the single-line map and the landing
    // line cards use, so a line can never be one colour here and another there.
    this.networkMap.setLineCatalog(this.availableLines || []);
    this.networkMap.setOperatorNames(this.catalogOperators());
    this.networkMap.setTrainCatalog(this.catalogAllLines || []);
    this.networkMapUserFilter = this.readNetworkMapFilter();
    this.networkMap.setUserFilter(this.networkMapUserFilter);
    this.loadNetworkRailRoutes();
    // Honour a filter the visitor picked before scrolling the map into view.
    this.networkMap.setLineFilter(this.landingFilter || 'all');
    if (this.currentTheme) this.networkMap.setTheme(this.currentTheme);
    this.renderNetworkTrainToggle();

    // Panning or zooming changes the area the trains are fetched for.
    this.networkTrainsSeq = this.networkTrainsSeq || 0;
    this._suppressNetworkMoveend = false;
    this.networkMap.map?.on('moveend', () => {
      if (this._suppressNetworkMoveend) return;
      clearTimeout(this._networkTrainsTimer);
      this._networkTrainsTimer = setTimeout(() => this.refreshNetworkTrains(), 400);
    });
    this.refreshNetworkMap(true);
    this.startNetworkMapTimer();
    this.startAnimationLoop();
    return this.networkMap;
  }

  /**
   * The homepage map's full-screen button: the Fullscreen API on the map frame
   * (map and legend), or, where an element cannot go full screen (iPhone
   * Safari) or the request is refused, a fixed overlay over the viewport
   * (.is-pseudo-fullscreen). Esc leaves either. Leaflet is told the size
   * changed after every switch.
   */
  setLandingForegroundInert(isInert, focusTarget = null) {
    const inert = Boolean(isInert);
    const containers = [
      document.querySelector('#view-landing .landing-hero-card') || document.querySelector('.landing-hero-card'),
      document.getElementById('landing-discovery-sheet') || document.querySelector('.landing-discovery-sheet'),
      document.querySelector('.app-footer'),
    ].filter(Boolean);
    const activeEl = document.activeElement;
    let focusTrapped = false;
    for (const el of containers) {
      if (inert && activeEl && typeof el.contains === 'function' && el.contains(activeEl)) {
        focusTrapped = true;
      }
      el.inert = inert;
    }
    if (inert && focusTrapped && focusTarget && typeof focusTarget.focus === 'function') {
      focusTarget.focus();
    }
  }

  setupNetworkMapFullscreen() {
    const btn = document.getElementById('network-map-fullscreen');
    const frame = btn?.closest('.network-map-frame');
    if (!btn || !frame || btn.dataset.ready) return;
    btn.dataset.ready = '1';
    const t = (k) => (window.ArriboI18n ? window.ArriboI18n.t(k) : k);
    const native = typeof frame.requestFullscreen === 'function' && document.fullscreenEnabled !== false;
    const isLandingBg = () => Boolean(document.body?.classList?.contains('is-landing-view'));
    const isOn = () => (
      document.fullscreenElement === frame
      || frame.classList.contains('is-pseudo-fullscreen')
      || Boolean(document.body?.classList?.contains('is-map-explore'))
    );
    const syncWheelZoom = () => {
      const wheel = this.networkMap?.map?.scrollWheelZoom;
      if (!wheel) return;
      if (isLandingBg() && !document.body?.classList?.contains('is-map-explore')) {
        if (typeof wheel.disable === 'function') wheel.disable();
      } else if (typeof wheel.enable === 'function') {
        wheel.enable();
      }
    };
    const syncExploreOverlays = () => {
      const landingBg = isLandingBg();
      if (!landingBg && document.body?.classList?.contains('is-map-explore')) {
        document.body.classList.remove('is-map-explore');
      }
      const exploreActive = landingBg && Boolean(document.body?.classList?.contains('is-map-explore'));
      const overlays = [
        document.querySelector?.('.landing-hero-card'),
        document.querySelector?.('.landing-discovery-sheet'),
        document.querySelector?.('.app-footer')
      ];
      const activeEl = document.activeElement;
      const focusWasInOverlay = exploreActive && Boolean(
        activeEl && overlays.some((el) => el && typeof el.contains === 'function' && el.contains(activeEl))
      );
      for (const el of overlays) {
        if (!el) continue;
        try { el.inert = exploreActive; } catch { /* ignore unsupported inert */ }
      }
      if (focusWasInOverlay && typeof btn.focus === 'function') {
        try { btn.focus(); } catch { /* ignore focus errors */ }
      }
      const legend = document.getElementById('network-map-legend');
      if (legend) {
        const legendHidden = landingBg && !exploreActive;
        try { legend.inert = legendHidden; } catch { /* ignore unsupported inert */ }
        if (typeof legend.setAttribute === 'function') {
          legend.setAttribute('aria-hidden', String(legendHidden));
        }
      }
    };
    const sync = () => {
      syncExploreOverlays();
      const on = isOn();
      const key = on ? 'netMap.exitFullscreen' : 'netMap.fullscreen';
      btn.setAttribute('aria-pressed', String(on));
      // The i18n pass re-reads these keys when the language changes.
      btn.dataset.i18nTitle = key;
      btn.dataset.i18nAriaLabel = key;
      btn.title = t(key);
      btn.setAttribute('aria-label', t(key));
      document.body?.classList?.toggle('network-map-fullscreen-open', frame.classList.contains('is-pseudo-fullscreen'));
      this.setLandingForegroundInert(isLandingBg() && Boolean(document.body?.classList?.contains('is-map-explore')), btn);
      syncWheelZoom();
      if (typeof requestAnimationFrame === 'function') {
        requestAnimationFrame(() => this.networkMap?.map?.invalidateSize?.());
      }
    };
    this._syncNetworkMapFullscreen = sync;
    const leavePseudo = () => frame.classList.remove('is-pseudo-fullscreen');
    btn.addEventListener('click', async () => {
      if (isLandingBg()) {
        document.body?.classList?.toggle('is-map-explore');
        if (document.body?.classList?.contains('is-map-explore')) {
          document.body.classList.remove('is-map-collapsed');
        }
        sync();
        return;
      }
      if (isOn()) {
        if (document.fullscreenElement === frame) {
          try { await document.exitFullscreen(); } catch { /* already left */ }
        }
        leavePseudo();
        document.body?.classList?.remove('is-map-explore');
      } else if (native) {
        // Some browsers refuse, or never settle the request (embedded views
        // without fullscreen permission): if the frame is not full screen
        // shortly after asking, the overlay takes over.
        try {
          await Promise.race([
            frame.requestFullscreen({ navigationUI: 'hide' }),
            new Promise((resolve) => setTimeout(resolve, 700)),
          ]);
        } catch { /* refused: overlay below */ }
        if (document.fullscreenElement !== frame) frame.classList.add('is-pseudo-fullscreen');
      } else {
        frame.classList.add('is-pseudo-fullscreen');
      }
      sync();
    });
    document.addEventListener('fullscreenchange', sync);
    document.addEventListener('keydown', (e) => {
      if (e.key === 'Escape') {
        if (e.defaultPrevented
            || window.TransitUtils?.ModalFocusManager?.isOpen?.()
            || window.TransitUtils?.OverlayCoordinator?.hasOpen?.()) return;
        if (document.body?.classList?.contains('is-map-explore')) {
          document.body.classList.remove('is-map-explore');
          sync();
          if (typeof btn.focus === 'function') {
            try { btn.focus(); } catch { /* ignore focus errors */ }
          }
        } else if (frame.classList.contains('is-pseudo-fullscreen')) {
          leavePseudo();
          sync();
          if (typeof btn.focus === 'function') {
            try { btn.focus(); } catch { /* ignore focus errors */ }
          }
        }
      }
    });
    if (typeof window.matchMedia === 'function') {
      const mq = window.matchMedia('(min-width: 960px)');
      if (typeof mq?.addEventListener === 'function') {
        mq.addEventListener('change', () => {
          if (isLandingBg()) {
            if (document.fullscreenElement === frame && typeof document.exitFullscreen === 'function') {
              document.exitFullscreen().catch(() => {});
            }
            leavePseudo();
          }
          sync();
        });
      }
    }
    this.setupLandingMapCollapse?.();
    sync();
  }

  /**
   * On the landing view (desktop & mobile), scrolling down collapses the
   * transparent map window so the search hero card and discovery sheet sit
   * together. Clicking #btn-landing-expand-map separates them again and
   * scrolls back to the top.
   */
  setupLandingMapCollapse() {
    if (this._landingMapCollapseBound) return;
    this._landingMapCollapseBound = true;
    this._scrollingToLandingTop = false;
    this._lastLandingScrollY = typeof window.scrollY === 'number' ? window.scrollY : (window.pageYOffset || 0);

    const onScroll = () => {
      const y = typeof window.scrollY === 'number' ? window.scrollY : (window.pageYOffset || 0);
      const prevY = typeof this._lastLandingScrollY === 'number' ? this._lastLandingScrollY : y;
      this._lastLandingScrollY = y;

      const body = document.body;
      if (!body || !body.classList?.contains('is-landing-view')) {
        this._scrollingToLandingTop = false;
        return;
      }

      if (y <= 0) {
        this._scrollingToLandingTop = false;
      }

      const scrollingDown = y > prevY;
      if (this._scrollingToLandingTop) {
        if (!scrollingDown) return;
        this._scrollingToLandingTop = false;
      }

      if (body.classList.contains('is-map-explore') || body.classList.contains('is-map-collapsed')) return;
      if (scrollingDown && y > 40) {
        body.classList.add('is-map-collapsed');
      }
    };
    const onScrollEnd = () => {
      this._scrollingToLandingTop = false;
      this._lastLandingScrollY = typeof window.scrollY === 'number' ? window.scrollY : (window.pageYOffset || 0);
    };
    if (typeof window.addEventListener === 'function') {
      window.addEventListener('scroll', onScroll, { passive: true });
      window.addEventListener('scrollend', onScrollEnd, { passive: true });
    }

    const expandBtn = document.getElementById('btn-landing-expand-map');
    if (expandBtn) {
      const isFocusableTarget = (el) => {
        if (!el || typeof el.focus !== 'function') return false;
        if (el.disabled || el.hidden || el.inert) return false;
        if (el.getAttribute?.('aria-hidden') === 'true') return false;
        if (typeof window.getComputedStyle === 'function' && typeof Element === 'function' && el instanceof Element) {
          const style = window.getComputedStyle(el);
          if (style.display === 'none' || style.visibility === 'hidden') return false;
        }
        return true;
      };
      const focusNoScroll = (el) => {
        if (!isFocusableTarget(el)) return false;
        try {
          el.focus({ preventScroll: true });
        } catch {
          try {
            el.focus();
          } catch {
            return false;
          }
        }
        return document.activeElement === el;
      };
      expandBtn.addEventListener('click', () => {
        const activeEl = document.activeElement;
        const hadFocus = Boolean(
          activeEl && (
            activeEl === expandBtn
            || (typeof expandBtn.contains === 'function' && expandBtn.contains(activeEl))
          )
        );
        this.scrollToLandingTop();
        if (hadFocus) {
          const fsBtn = document.getElementById('network-map-fullscreen');
          if (!focusNoScroll(fsBtn)) {
            const heroInput = document.getElementById('landing-hero-search-input');
            focusNoScroll(heroInput);
          }
        }
      });
    }

    const fleetPill = document.getElementById('network-map-fleet-pill');
    if (fleetPill && !fleetPill.dataset.ready) {
      fleetPill.dataset.ready = '1';
      const isDesktopViewport = () => (
        typeof window.matchMedia === 'function'
          ? Boolean(window.matchMedia('(min-width: 960px)')?.matches)
          : false
      );
      fleetPill.addEventListener('click', () => {
        if (isDesktopViewport()) return;
        const expanded = fleetPill.classList.toggle('is-expanded');
        fleetPill.setAttribute('aria-expanded', String(expanded));
      });
      if (typeof window.matchMedia === 'function') {
        const desktopMq = window.matchMedia('(min-width: 960px)');
        if (typeof desktopMq?.addEventListener === 'function') {
          desktopMq.addEventListener('change', (e) => {
            const isDesktop = e && typeof e.matches === 'boolean' ? e.matches : Boolean(desktopMq.matches);
            if (isDesktop) {
              fleetPill.classList.remove('is-expanded');
              fleetPill.setAttribute('aria-expanded', 'false');
            }
          });
        }
      }
    }
  }

  /**
   * Fetches all eight lines in parallel. Geometry is drawn once and then left
   * alone; every later pass only refreshes each line's vehicles, which include
   * the timetable ghosts the physical-only SSE stream cannot carry.
   *
   * allSettled, not all: one line failing must not blank the other seven.
   */
  /**
   * /api/trains for the network map's visible area (padded by 30 %), so a
   * visitor looking at Mataró does not download every train in Catalonia
   * every 30 s. Before the map has a size, the whole feed.
   */
  networkTrainsUrl() {
    const map = this.networkMap?.map;
    if (!map) return '/api/trains';
    try {
      const b = map.getBounds().pad(0.3);
      const f = v => Number(v).toFixed(4);
      return `/api/trains?bbox=${f(b.getSouth())},${f(b.getWest())},${f(b.getNorth())},${f(b.getEast())}`;
    } catch {
      return '/api/trains';
    }
  }

  /**
   * /api/moventis (Moventis + AMB Badalona/Barcelona + Sagalés live buses)
   * scoped to the visible map area (padded by 30 %) so panning into Barcelona
   * or Badalona loads live metropolitan buses without overloading Catalonia view.
   */
  networkBusesUrl() {
    const map = this.networkMap?.map;
    if (!map) return '/api/moventis?includeDelays=false';
    try {
      const b = map.getBounds().pad(0.3);
      const f = v => Number(v).toFixed(4);
      return `/api/moventis?includeDelays=false&bbox=${f(b.getSouth())},${f(b.getWest())},${f(b.getNorth())},${f(b.getEast())}`;
    } catch {
      return '/api/moventis?includeDelays=false';
    }
  }

  _fetchNetworkFeedDeduped(url, inflightKey, seq) {
    if (this[inflightKey] && this[inflightKey].url === url) {
      this[inflightKey].seq = Math.max(this[inflightKey].seq, seq);
      return this[inflightKey].promise;
    }
    const req = {
      url,
      seq,
      promise: fetch(url).then(r => (r.ok ? r.json() : null)).catch(() => undefined),
    };
    req.promise.finally(() => {
      if (this[inflightKey] === req) this[inflightKey] = null;
    });
    this[inflightKey] = req;
    return req.promise;
  }

  /** Refetches viewport-scoped trains and regional/metropolitan buses after the map moved. */
  async refreshNetworkTrains() {
    const map = this.networkMap;
    if (!map || !this.isTabVisible) return;
    const seq = ++this.networkTrainsSeq;
    const [trains, mov] = await Promise.all([
      this._fetchNetworkFeedDeduped(this.networkTrainsUrl(), '_networkTrainsInflight', seq),
      this._fetchNetworkFeedDeduped(this.networkBusesUrl(), '_networkBusesInflight', seq),
    ]);
    if (seq !== this.networkTrainsSeq || map !== this.networkMap) return;
    if (trains !== undefined) map.applyTrains(trains);
    if (mov !== undefined) map.applyMoventis(mov);
    this.renderNetworkTrainToggle();
    this.updateNetworkMapBadge();
  }

  async refreshNetworkMap(loadGeometry = false) {
    if (!this.networkMap || !this.isTabVisible) return;
    if (this._isRefreshingNetwork) return;
    this._isRefreshingNetwork = true;

    const seq = ++this.networkMapSeq;
    const map = this.networkMap;
    // Every catalog line (its id is what the backend resolves), not a fixed L1-L8 list.
    const lines = (this.availableLines || [])
      .map(l => String(l.id ?? ''))
      .filter((v, i, a) => v && a.indexOf(v) === i);
    const lineSet = lines.length > 0 ? new Set(lines) : null;
    const matchesCatalog = l => l && (!lineSet || lineSet.has(String(l.id)));

    const startViewportFeeds = () => {
      const trainSeq = ++this.networkTrainsSeq;
      return {
        trainSeq,
        trainsReq: this._fetchNetworkFeedDeduped(this.networkTrainsUrl(), '_networkTrainsInflight', trainSeq),
        movReq: this._fetchNetworkFeedDeduped(this.networkBusesUrl(), '_networkBusesInflight', trainSeq),
      };
    };

    try {
      let viewportFeeds = null;
      let anyGeometry = false;
      let anyVehicles = false;

      if (loadGeometry) {
        // Initial reveal: fetch batched Mataró bus geometry and vehicles in
        // parallel (2 requests instead of 8 /api/line/:id calls). Viewport-scoped
        // trains and regional buses are gated until after initial fitToNetwork so
        // they run once against the settled viewport instead of twice.
        const [busRoutes, vehicleLines] = await Promise.all([
          fetch('/api/network/bus-routes?enc=1')
            .then(r => (r.ok ? r.json() : Promise.reject(new Error(`HTTP ${r.status}`))))
            .then(json => (Array.isArray(json?.lines) ? json.lines : []).filter(matchesCatalog))
            .catch(() => []),
          fetch('/api/network/vehicles')
            .then(r => (r.ok ? r.json() : Promise.reject(new Error(`HTTP ${r.status}`))))
            .then(json => (Array.isArray(json?.lines) ? json.lines : []).filter(matchesCatalog))
            .catch(() => []),
        ]);

        // Stale-response guard: a slow refresh must not overwrite a newer one.
        if (seq !== this.networkMapSeq || map !== this.networkMap) return;

        for (const l of busRoutes) {
          const code = String(l.code || l.id).toUpperCase();
          map.loadLineGeometry(code, l);
          anyGeometry = true;
        }
        for (const l of vehicleLines) {
          const code = String(l.code || l.id).toUpperCase();
          map.applyLineVehicles(code, l.activeBuses || []);
          anyVehicles = true;
        }

        // Badge first, re-frame second. fitToNetwork() is cosmetic, and when it
        // threw, the badge write after it was skipped entirely.
        this.updateNetworkMapBadge();
        if (anyGeometry) {
          this._suppressNetworkMoveend = true;
          try {
            map.fitToNetwork({ animate: false });
          } finally {
            this._suppressNetworkMoveend = false;
            clearTimeout(this._networkTrainsTimer);
          }
        }

        // Fetch viewport-scoped trains & regional buses once against the settled viewport.
        viewportFeeds = startViewportFeeds();
      } else {
        // Background 30 s poll: fetch trains, regional buses, and Mataró vehicles in parallel.
        viewportFeeds = startViewportFeeds();
        const vehicleLines = await fetch('/api/network/vehicles')
          .then(r => (r.ok ? r.json() : Promise.reject(new Error(`HTTP ${r.status}`))))
          .then(json => (Array.isArray(json?.lines) ? json.lines : []).filter(matchesCatalog))
          .catch(() => []);

        if (seq !== this.networkMapSeq || map !== this.networkMap) return;

        for (const l of vehicleLines) {
          const code = String(l.code || l.id).toUpperCase();
          map.applyLineVehicles(code, l.activeBuses || []);
          anyVehicles = true;
        }
      }
      if (anyVehicles) this.wakeAnimationLoop();

      const { trainSeq, trainsReq, movReq } = viewportFeeds;
      const trains = await trainsReq;
      if (seq !== this.networkMapSeq || map !== this.networkMap) return;
      // undefined = network error: keep the last trains (each says how old it is).
      // A pan refetch (refreshNetworkTrains) may have drawn a newer area meanwhile.
      if (trains !== undefined && trainSeq === this.networkTrainsSeq) map.applyTrains(trains);
      const mov = await movReq;
      if (seq !== this.networkMapSeq || map !== this.networkMap) return;
      if (mov !== undefined && trainSeq === this.networkTrainsSeq) map.applyMoventis(mov);
      this.renderNetworkTrainToggle();
      this.updateNetworkMapBadge();
    } finally {
      this._isRefreshingNetwork = false;
    }
  }

  /**
   * Routes the landing filter tabs to the network map.
   *
   * Safe to call before the map exists (the filter tabs sit above it in the
   * page): the map is built lazily on scroll, so an early click is applied when
   * ensureNetworkMap() runs rather than being dropped.
   */
  applyLandingFilterToNetworkMap() {
    const map = this.networkMap;
    if (!map) return;
    map.setLineFilter(this.landingFilter || 'all');
    // Write the badge BEFORE the cosmetic re-frame (see refreshNetworkMap), so a
    // re-frame failure can never leave the badge naming the previous line.
    this.updateNetworkMapBadge();
    // Re-frame on every change: picking L3 out of eight routes should show L3,
    // and "Totes les línies" should pull the whole network back into view.
    map.fitToNetwork();
  }

  updateNetworkMapBadge() {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const badge = document.getElementById('network-map-fleet-badge');
    if (!badge || !this.networkMap) return;
    const { live, estimated, total } = this.networkMap.fleetCounts();
    // Name the line when a filter is on, so the count is unambiguously scoped
    // to what is drawn rather than looking like the whole fleet.
    const scope = this.networkMap.lineFilter && this.networkMap.lineFilter !== 'all'
      ? `${this.networkMap.lineFilter} · `
      : '';
    // Report the real split. Never clamp against a scheduled total: that
    // "fix" is what made a 5-bus fleet read "6 en servei" (see AGENTS.md §3).
    const trains = this.networkMap.trainCounts();
    const trainText = trains.total > 0
      ? ` · ${t(trains.total === 1 ? 'netMap.trainOne' : 'netMap.trainMany', { n: trains.total })}${trains.inView ? t('netMap.inView') : ''}${trains.stale > 0 ? t('netMap.staleCount', { n: trains.stale }) : ''}`
      : '';
    const fullEl = document.getElementById('network-map-fleet-full');
    const compact = document.getElementById('network-map-fleet-compact');
    const pill = document.getElementById('network-map-fleet-pill');
    if (total === 0) {
      const full = `${scope}${t('netMap.noBusesNow')}${trainText}`;
      badge.textContent = full;
      if (fullEl) fullEl.textContent = full;
      if (compact) compact.textContent = `${scope}${t('netMap.noBusesNow')}`;
      if (pill && typeof pill.removeAttribute === 'function') pill.removeAttribute('aria-label');
      return;
    }
    const busText = estimated > 0
      ? t('netMap.busesSplit', { total, live, estimated })
      : t('netMap.busesLive', { total, live });
    const full = scope + busText + trainText;
    badge.textContent = full;
    if (fullEl) fullEl.textContent = full;
    if (compact) {
      const shortBus = String(busText).split(/\s*[·•]\s*/)[0].trim();
      compact.textContent = scope + shortBus;
    }
    if (pill && typeof pill.removeAttribute === 'function') pill.removeAttribute('aria-label');
  }

  readNetworkMapFilter() {
    const raw = window.TransitCookies?.getJSON?.('arribo_netmap_filter', null);
    let hm = Array.isArray(raw?.hm) ? raw.hm.map(String) : null;
    const ho = Array.isArray(raw?.ho) ? raw.ho.map(String) : [];
    const ol = Array.isArray(raw?.ol) ? raw.ol.map(String) : [];
    if (!hm) {
      let legacyOff = false;
      try { legacyOff = localStorage.getItem('arribo_network_trains') === 'off'; } catch {}
      hm = legacyOff ? ['rail'] : [];
    }
    return {
      hiddenModes: new Set(hm),
      hiddenOps: new Set(ho),
      onlyLines: new Set(ol)
    };
  }

  saveNetworkMapFilter(state) {
    const hm = Array.from(state?.hiddenModes || []);
    const ho = Array.from(state?.hiddenOps || []);
    const ol = Array.from(state?.onlyLines || []).slice(0, 30);
    if (hm.length === 0 && ho.length === 0 && ol.length === 0) {
      window.TransitCookies?.remove?.('arribo_netmap_filter');
      try { localStorage.removeItem('arribo_network_trains'); } catch {}
    } else {
      window.TransitCookies?.setJSON?.('arribo_netmap_filter', { hm, ho, ol });
    }
  }

  /**
   * Renders and binds the landing network map filter menu (transport modes,
   * operators, line search/selection, saved via device cookies) alongside the
   * bus-routes toggle.
   */
  renderNetworkTrainToggle() {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const map = this.networkMap;
    this.renderNetworkMapFilter();
    const busBtn = document.getElementById('network-map-bus-routes-toggle');
    const helpBtn = document.getElementById('network-map-bus-routes-help');
    if (busBtn && map) {
      const shown = Boolean(map.allBusRoutesShown);
      busBtn.setAttribute('aria-pressed', String(shown));
      busBtn.classList.toggle('active', shown);
      busBtn.textContent = shown ? t('netMap.hideBusRoutes') : t('netMap.showBusRoutes');
      if (!busBtn.dataset.bound) {
        busBtn.dataset.bound = '1';
        busBtn.addEventListener('click', () => {
          this.networkMap.setAllBusRoutesShown(!this.networkMap.allBusRoutesShown);
          this.renderNetworkTrainToggle();
        });
      }
    }
    if (helpBtn) {
      const tip = t('netMap.busRoutesHelp');
      helpBtn.removeAttribute('title');
      helpBtn.setAttribute('aria-label', tip);
      helpBtn.setAttribute('data-tooltip', tip);
    }
  }

  _cancelNetworkMapFilterSearchTimer() {
    if (this._networkMapFilterSearchTimer) {
      clearTimeout(this._networkMapFilterSearchTimer);
      this._networkMapFilterSearchTimer = null;
    }
  }

  _scheduleNetworkMapFilterSearch() {
    this._cancelNetworkMapFilterSearchTimer();
    this._networkMapFilterSearchTimer = setTimeout(() => {
      this._networkMapFilterSearchTimer = null;
      const menu = document.getElementById('network-map-filter-menu');
      if (menu && menu.hidden) return;
      this.renderNetworkMapFilterBody();
    }, NETWORK_MAP_FILTER_SEARCH_DEBOUNCE_MS);
  }

  updateNetworkMapFilterHeader(stateArg, btnArg, countArg, resetArg) {
    const state = stateArg || this.networkMapUserFilter || this.readNetworkMapFilter();
    const btn = btnArg || document.getElementById('network-map-filter-btn');
    const countEl = countArg || document.getElementById('network-map-filter-count');
    const resetBtn = resetArg || document.getElementById('network-map-filter-reset');
    const activeCount = state.hiddenModes.size + state.hiddenOps.size + state.onlyLines.size;
    btn?.classList?.toggle('active', activeCount > 0);
    if (countEl) {
      countEl.textContent = String(activeCount);
      countEl.hidden = activeCount === 0;
    }
    if (resetBtn) resetBtn.hidden = activeCount === 0;
  }

  /**
   * Syncs existing filter modal checkboxes and chip classes in place when the
   * search query, catalog version, and language are unchanged. Returns true if
   * synced in place, or false when a full body rebuild is required.
   */
  syncNetworkMapFilterCheckboxes(stateArg, modesArg, opsArg, linesArg, modesSecArg, opsSecArg, linesSecArg, emptyArg, searchArg) {
    const modesEl = modesArg || document.getElementById('network-map-filter-modes');
    const opsEl = opsArg || document.getElementById('network-map-filter-ops');
    const linesEl = linesArg || document.getElementById('network-map-filter-lines');
    const modesSec = modesSecArg || document.getElementById('network-map-filter-modes-section');
    const opsSec = opsSecArg || document.getElementById('network-map-filter-ops-section');
    const linesSec = linesSecArg || document.getElementById('network-map-filter-lines-section');
    const emptyEl = emptyArg || document.getElementById('network-map-filter-empty');
    const searchInput = searchArg || document.getElementById('network-map-filter-search');
    if (!modesEl || !opsEl || !linesEl) return false;

    const rendered = this._networkMapFilterRendered;
    if (!rendered) return false;

    const catalog = this.getNetworkMapFilterCatalog();
    const q = String(searchInput?.value || '').trim().toLowerCase();
    const lang = window.ArriboI18n?.lang || '';
    if (rendered.query !== q || rendered.catalogVersion !== catalog.version || rendered.lang !== lang) {
      return false;
    }
    if (!modesEl.hasChildNodes() && !modesSec?.hidden) return false;

    const state = stateArg || this.networkMapUserFilter || this.readNetworkMapFilter();
    for (const key of state.onlyLines) {
      if (catalog.lineKeys.has(key) && !rendered.lineKeys.has(key) && rendered.lineKeys.size < 30) {
        return false;
      }
    }

    const modeInputs = modesEl.querySelectorAll?.('input[data-filter-kind="mode"]') || [];
    for (let i = 0; i < modeInputs.length; i++) {
      const input = modeInputs[i];
      const checked = !state.hiddenModes.has(input.dataset?.filterVal);
      input.checked = checked;
      input.closest?.('.network-map-filter-chip')?.classList?.toggle('is-checked', checked);
    }

    const opInputs = opsEl.querySelectorAll?.('input[data-filter-kind="op"]') || [];
    for (let i = 0; i < opInputs.length; i++) {
      const input = opInputs[i];
      input.checked = !state.hiddenOps.has(input.dataset?.filterVal);
    }

    const lineInputs = linesEl.querySelectorAll?.('input[data-filter-kind="line"]') || [];
    for (let i = 0; i < lineInputs.length; i++) {
      const input = lineInputs[i];
      const val = input.dataset?.filterVal;
      const checked = state.onlyLines.has(val);
      if (!q && !checked) {
        const row = input.closest?.('.network-map-filter-row') || input.parentElement;
        row?.remove?.();
        rendered.lineKeys.delete(val);
      } else {
        input.checked = checked;
      }
    }

    if (!q && state.onlyLines.size === 0) {
      rendered.lineKeys.clear();
      if (linesEl.hasChildNodes?.()) linesEl.innerHTML = '';
      if (linesSec) linesSec.hidden = true;
    }

    if (emptyEl && modesSec && opsSec && linesSec) {
      emptyEl.hidden = !(modesSec.hidden && opsSec.hidden && linesSec.hidden);
    }
    return true;
  }

  renderNetworkMapFilter() {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const wrap = document.getElementById('network-map-filter-wrap');
    const btn = document.getElementById('network-map-filter-btn');
    const countEl = document.getElementById('network-map-filter-count');
    const menu = document.getElementById('network-map-filter-menu');
    const backdrop = document.getElementById('network-map-filter-backdrop');
    const resetBtn = document.getElementById('network-map-filter-reset');
    const closeBtn = document.getElementById('network-map-filter-close');
    const searchInput = document.getElementById('network-map-filter-search');
    const modesEl = document.getElementById('network-map-filter-modes');
    const opsEl = document.getElementById('network-map-filter-ops');
    const linesEl = document.getElementById('network-map-filter-lines');
    const modesSec = document.getElementById('network-map-filter-modes-section');
    const opsSec = document.getElementById('network-map-filter-ops-section');
    const linesSec = document.getElementById('network-map-filter-lines-section');
    const emptyEl = document.getElementById('network-map-filter-empty');
    if (!wrap || !btn || !menu || !modesEl || !opsEl || !linesEl) return;

    if (!this.networkMapUserFilter) {
      this.networkMapUserFilter = this.readNetworkMapFilter();
    }
    const state = this.networkMapUserFilter;
    this.updateNetworkMapFilterHeader(state, btn, countEl, resetBtn);

    if (!wrap.dataset.bound) {
      wrap.dataset.bound = '1';
      btn.addEventListener('click', (e) => {
        e.stopPropagation();
        if (menu.hidden) this.openNetworkMapFilter();
        else this.closeNetworkMapFilter();
      });
      closeBtn?.addEventListener('click', () => this.closeNetworkMapFilter());
      backdrop?.addEventListener('click', () => this.closeNetworkMapFilter());
      resetBtn?.addEventListener('click', () => {
        const currentState = this.networkMapUserFilter || state;
        this._cancelNetworkMapFilterSearchTimer();
        currentState.hiddenModes.clear();
        currentState.hiddenOps.clear();
        currentState.onlyLines.clear();
        if (searchInput) searchInput.value = '';
        this.saveNetworkMapFilter(currentState);
        this.networkMap?.setUserFilter?.(currentState);
        this.updateNetworkMapBadge();
        this.renderNetworkMapFilter();
      });
      searchInput?.addEventListener('input', () => {
        this._scheduleNetworkMapFilterSearch();
      });
      menu.addEventListener('click', (e) => e.stopPropagation());
      const handleFilterChange = (e) => {
        const input = e.target.closest('input[data-filter-kind]');
        if (!input) return;
        const kind = input.dataset.filterKind;
        const val = input.dataset.filterVal;
        if (!val) return;
        const currentState = this.networkMapUserFilter || state;
        if (kind === 'mode') {
          if (input.checked) currentState.hiddenModes.delete(val);
          else currentState.hiddenModes.add(val);
        } else if (kind === 'op') {
          if (input.checked) currentState.hiddenOps.delete(val);
          else currentState.hiddenOps.add(val);
        } else if (kind === 'line') {
          if (input.checked) currentState.onlyLines.add(val);
          else currentState.onlyLines.delete(val);
        }
        this.saveNetworkMapFilter(currentState);
        this.networkMap?.setUserFilter?.(currentState);
        this.updateNetworkMapBadge();
        this.updateNetworkMapFilterHeader(currentState, btn, countEl, resetBtn);
        if (!this.syncNetworkMapFilterCheckboxes(currentState, modesEl, opsEl, linesEl, modesSec, opsSec, linesSec, emptyEl, searchInput)) {
          this.renderNetworkMapFilterBody(undefined, modesEl, opsEl, linesEl, modesSec, opsSec, linesSec, emptyEl, searchInput);
        }
      };
      modesEl.addEventListener('change', handleFilterChange);
      opsEl.addEventListener('change', handleFilterChange);
      linesEl.addEventListener('change', handleFilterChange);
    }

    if (!menu.hidden) {
      if (!this.syncNetworkMapFilterCheckboxes(state, modesEl, opsEl, linesEl, modesSec, opsSec, linesSec, emptyEl, searchInput)) {
        this.renderNetworkMapFilterBody(t, modesEl, opsEl, linesEl, modesSec, opsSec, linesSec, emptyEl, searchInput);
      }
    } else if (!modesEl.hasChildNodes()) {
      this.renderNetworkMapFilterBody(t, modesEl, opsEl, linesEl, modesSec, opsSec, linesSec, emptyEl, searchInput);
    }
  }

  openNetworkMapFilter() {
    const modal = document.getElementById('network-map-filter-modal');
    const menu = document.getElementById('network-map-filter-menu');
    const backdrop = document.getElementById('network-map-filter-backdrop');
    const btn = document.getElementById('network-map-filter-btn');
    const searchInput = document.getElementById('network-map-filter-search');
    if (!menu) return;
    const modalTarget = modal || menu;
    window.TransitUtils?.OverlayCoordinator?.dismissAll?.('network-map-filter');
    if (modal) modal.hidden = false;
    menu.hidden = false;
    if (backdrop) backdrop.hidden = false;
    document.body?.classList?.add('network-map-filter-open');
    btn?.setAttribute?.('aria-expanded', 'true');
    this._cancelNetworkMapFilterSearchTimer();
    this.renderNetworkMapFilterBody();
    this._openModalBackdrop(modalTarget, searchInput, {
      onClose: () => this.closeNetworkMapFilter(),
      fallbackFocus: btn || undefined,
      trigger: btn || undefined
    });
  }

  closeNetworkMapFilter(opts = {}) {
    this._cancelNetworkMapFilterSearchTimer();
    const modal = document.getElementById('network-map-filter-modal');
    const menu = document.getElementById('network-map-filter-menu');
    const backdrop = document.getElementById('network-map-filter-backdrop');
    const btn = document.getElementById('network-map-filter-btn');
    const modalTarget = modal || menu;
    const wasOpen = Boolean(
      (menu && !menu.hidden)
      || (modal && !modal.hidden)
      || document.body?.classList?.contains?.('network-map-filter-open')
      || window.TransitUtils?.ModalFocusManager?.isOpen?.(modalTarget)
    );
    if (menu) menu.hidden = true;
    if (backdrop) backdrop.hidden = true;
    if (modal) modal.hidden = true;
    document.body?.classList?.remove('network-map-filter-open');
    btn?.setAttribute?.('aria-expanded', 'false');
    if (modalTarget && wasOpen) {
      this._closeModalBackdrop(modalTarget, {
        fallbackFocus: btn || undefined,
        restoreFocus: opts.restoreFocus
      });
    }
  }

  renderNetworkMapFilterBody(tArg, modesArg, opsArg, linesArg, modesSecArg, opsSecArg, linesSecArg, emptyArg, searchArg) {
    this._cancelNetworkMapFilterSearchTimer();
    const t = tArg || ((k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k));
    const modesEl = modesArg || document.getElementById('network-map-filter-modes');
    const opsEl = opsArg || document.getElementById('network-map-filter-ops');
    const linesEl = linesArg || document.getElementById('network-map-filter-lines');
    const modesSec = modesSecArg || document.getElementById('network-map-filter-modes-section');
    const opsSec = opsSecArg || document.getElementById('network-map-filter-ops-section');
    const linesSec = linesSecArg || document.getElementById('network-map-filter-lines-section');
    const emptyEl = emptyArg || document.getElementById('network-map-filter-empty');
    const searchInput = searchArg || document.getElementById('network-map-filter-search');
    if (!modesEl || !opsEl || !linesEl) return;

    const state = this.networkMapUserFilter || this.readNetworkMapFilter();
    const q = String(searchInput?.value || '').trim().toLowerCase();
    const catalog = this.getNetworkMapFilterCatalog();

    const modeDefs = [
      { id: 'bus', label: t('netMap.modeBus', null, 'Bus') },
      { id: 'rail', label: t('netMap.modeRail', null, 'Tren') },
      { id: 'metro', label: t('netMap.modeMetro', null, 'Metro') },
      { id: 'tram', label: t('netMap.modeTram', null, 'Tramvia') }
    ].filter(m => !q || m.label.toLowerCase().includes(q) || m.id.includes(q));
    modesSec.hidden = modeDefs.length === 0;
    modesEl.innerHTML = modeDefs.map(m => {
      const checked = !state.hiddenModes.has(m.id);
      return `<label class="network-map-filter-chip${checked ? ' is-checked' : ''}">` +
        `<input type="checkbox" data-filter-kind="mode" data-filter-val="${this.esc(m.id)}"${checked ? ' checked' : ''}>` +
        `<span>${this.esc(m.label)}</span></label>`;
    }).join('');

    const opsList = q
      ? catalog.ops.filter(o => o.nameLower.includes(q) || o.idLower.includes(q))
      : catalog.ops;
    opsSec.hidden = opsList.length === 0;
    opsEl.innerHTML = opsList.map(o => {
      const checked = !state.hiddenOps.has(o.id);
      return `<label class="network-map-filter-row">` +
        `<input type="checkbox" data-filter-kind="op" data-filter-val="${this.esc(o.id)}"${checked ? ' checked' : ''}>` +
        `<span class="network-map-filter-row-name">${this.esc(o.name)}</span></label>`;
    }).join('');

    const showLines = Boolean(q) || state.onlyLines.size > 0;
    const selectedLines = [];
    const matchedUnselected = [];
    if (showLines) {
      const hasOnlyLines = state.onlyLines.size > 0;
      const needUnselected = Boolean(q);
      const onlyLinesTarget = Math.min(state.onlyLines.size, 30);
      for (let i = 0; i < catalog.lines.length; i++) {
        const l = catalog.lines[i];
        if (hasOnlyLines && state.onlyLines.has(l.key)) {
          if (selectedLines.length < 30) {
            selectedLines.push(l);
            if (selectedLines.length === 30) break;
            if (!needUnselected && selectedLines.length === onlyLinesTarget) break;
          }
          continue;
        }
        if (needUnselected && selectedLines.length + matchedUnselected.length < 30) {
          if (
            l.codeLower.includes(q)
            || l.nameLower.includes(q)
            || l.agencyLower.includes(q)
            || l.keyLower.includes(q)
          ) {
            matchedUnselected.push(l);
            if (!hasOnlyLines && matchedUnselected.length === 30) break;
          }
        } else if (!hasOnlyLines || selectedLines.length >= onlyLinesTarget) {
          if (!needUnselected || selectedLines.length + matchedUnselected.length >= 30) break;
        }
      }
    }
    const visibleLines = selectedLines.length >= 30
      ? selectedLines
      : selectedLines.concat(matchedUnselected.slice(0, 30 - selectedLines.length));
    linesSec.hidden = !showLines || visibleLines.length === 0;
    linesEl.innerHTML = visibleLines.map(l => {
      const checked = state.onlyLines.has(l.key);
      return `<label class="network-map-filter-row">` +
        `<input type="checkbox" data-filter-kind="line" data-filter-val="${this.esc(l.key)}"${checked ? ' checked' : ''}>` +
        `<span class="network-map-filter-line-code">${this.esc(l.code)}</span>` +
        `<span class="network-map-filter-row-name">${this.esc(l.name || l.agency)}</span></label>`;
    }).join('');

    this._networkMapFilterRendered = {
      query: q,
      catalogVersion: catalog.version,
      lang: window.ArriboI18n?.lang || '',
      lineKeys: new Set(visibleLines.map(l => l.key))
    };

    if (emptyEl) {
      emptyEl.hidden = !(modesSec.hidden && opsSec.hidden && linesSec.hidden);
    }
  }

  startNetworkMapTimer() {
    if (this.networkMapTimer) return;
    this.networkMapTimer = setInterval(() => {
      if (!this.isTabVisible || !this.networkMapInView || this.activeLineId) return;
      this.refreshNetworkMap(false);
    }, this.networkRefreshSec * 1000);
  }

  stopNetworkMapTimer() {
    if (this.networkMapTimer) {
      clearInterval(this.networkMapTimer);
      this.networkMapTimer = null;
    }
  }

  /** Called when the single-line view takes over the screen. */
  pauseNetworkMap() {
    this.stopNetworkMapTimer();
    // Bump the sequence so an in-flight refresh cannot repaint behind the view.
    this.networkMapSeq++;
    this._isRefreshingNetwork = false;
  }

  /** Called when the landing view is shown again. */
  resumeNetworkMap() {
    if (!this.networkMap || !this.networkMapInView) return;
    this.refreshNetworkMap(false);
    this.startNetworkMapTimer();
    this.startAnimationLoop();
  }

  /**
   * Entry point for the network map's "Obre la línia L<n>" popup button.
   * Strips the prefix exactly like jumpToIncidentStop does, so the URL hash
   * comes out as #l3 and the single-line view opens through its normal path.
   */
  openLineFromNetwork(code) {
    const cleanId = String(code || '').replace(/^L/i, '');
    if (!cleanId) return;
    this.switchLine(cleanId);
  }

  // ==========================================
  // 9b. LIVE FLEET STREAM (SSE) WITH POLLING FALLBACK
  // ==========================================

  setupFleetStream() {
    if (typeof EventSource === 'undefined') return; // older browsers: keep polling
    if (this.fleetSource) return;

    try {
      this.fleetSource = new EventSource('/api/fleet/events');
    } catch {
      this.fleetSource = null;
      return;
    }

    this.fleetSource.addEventListener('fleet', (ev) => {
      let snapshot;
      try {
        snapshot = JSON.parse(ev.data);
      } catch {
        return;
      }
      if (!snapshot || !Array.isArray(snapshot.vehicles)) return;
      this.fleetStreamOk = true;
      this.stopFleetPolling();
      this.applyFleetSnapshot(snapshot);
    });

    this.fleetSource.addEventListener('waiting', () => {
      // Stream is up but the worker has not produced a fleet snapshot yet.
      this.fleetStreamOk = true;
    });

    this.fleetSource.onerror = () => {
      // EventSource auto-reconnects; startAutoRefresh already shortens its cadence
      // to this.pollInterval whenever fleetStreamOk is false (avoid double polling).
      this.fleetStreamOk = false;
      if (!this.pollTimer) this.startFleetPolling();
    };
  }

  closeFleetStream() {
    if (this.fleetSource) {
      try { this.fleetSource.close(); } catch {}
      this.fleetSource = null;
    }
    this.fleetStreamOk = false;
  }

  applyFleetSnapshot(snapshot) {
    if (!this.isTabVisible) return;

    if (snapshot.anomaly !== undefined || snapshot.upstreamCanary !== undefined) {
      const isOutage = snapshot.anomaly === 'no_vehicles_during_service' || Boolean(snapshot.upstreamCanary && !snapshot.upstreamCanary.ok);
      this.renderUpstreamOutageBanner(isOutage);
    }

    // The landing page has no activeLineId, but its network map still wants the
    // live positions — and the stream is already open, so this costs no extra
    // request. The stream is physical-only, so this is a top-up over the ghosts
    // the network map's own per-line REST refresh already established.
    if (this.networkMap && this.networkMapInView && !this.activeLineId) {
      this.networkMap.applyVehicleSnapshot(snapshot.vehicles);
      this.updateNetworkMapBadge();
      this.wakeAnimationLoop();
    }

    const lId = this.activeLineId;
    if (!lId) return;
    // The stream carries Mataró's buses only: merging it into a rail line
    // would drop its trains, which come with the line's REST refresh.
    if (window.TransitUtils?.isRailLineId?.(lId)) return;

    const dir = this.activeDirection;
    const matchesView = v =>
      String(v.lineId) === String(lId) &&
      (dir === 'both' || v.direction === undefined || String(v.direction) === String(dir));
    const buses = snapshot.vehicles.filter(matchesView);

    // The SSE snapshot is physical-only by design (flightRecorder.getAllVehicles()
    // excludes ghosts), so replacing the list would drop every timetable-ghost
    // the 60s REST refresh had drawn. MERGE instead: keep the incoming physical
    // vehicles and carry over existing theoretical/timetable-only entries that
    // are still within their validity window. Direction + lineId filtering is
    // identical for both sets (matchesView), so semantics are unchanged.
    const lineData = this.activeLineData;
    const previous = Array.isArray(lineData?.activeBuses) && lineData.activeBuses.length
      ? lineData.activeBuses
      : (Array.isArray(this.activeBuses) ? this.activeBuses : []);

    const now = Date.now();
    const GHOST_TTL_MS = 150000; // > the 60s REST cadence, a safe staleness backstop
    const isTheoretical = b => Boolean(
      b.isGhostVehicle || b.isTheoretical ||
      (b.vehicleId && String(b.vehicleId).startsWith('EST_'))
    );
    const lastSeenMs = b => {
      const raw = b.lastUpdate || b.lastSeen || b.recordedAt || b.timestamp;
      if (raw === undefined || raw === null || raw === '') return NaN;
      const t = typeof raw === 'number' ? raw : Date.parse(raw);
      return Number.isFinite(t) ? t : NaN;
    };
    const isGhostValid = b => {
      const t = lastSeenMs(b);
      // No parseable timestamp: fall back to the marker hold budget rather than
      // dropping it, so a single malformed stamp cannot strobe the ghost off.
      return !Number.isFinite(t) || (now - t) <= GHOST_TTL_MS;
    };

    const incomingKeys = new Set(buses.map(b => String(b.vehicleId || b.tripId || '')));
    const carriedGhosts = previous.filter(b =>
      b && isTheoretical(b) && matchesView(b) && isGhostValid(b) &&
      !incomingKeys.has(String(b.vehicleId || b.tripId || ''))
    );

    const merged = [...buses, ...carriedGhosts];

    if (lineData && Array.isArray(lineData.activeBuses)) {
      lineData.activeBuses = merged;
    }
    this.activeBuses = merged;

    const lineColor = lineData?.color || '#009485';
    this.mapController?.updateBusMarkers(merged, lineColor, '#38bdf8', this.selectedVehicleId, null, lId);
    this.wakeAnimationLoop();
    this.updateActiveBusesCount(merged.length, lineData);
  }

  startFleetPolling() {
    if (this.fleetPollTimer || !this.activeLineId) return;
    this.fleetPollTimer = setInterval(() => {
      if (!this.isTabVisible) return;
      this.refreshAllData(false, { background: true });
    }, this.pollInterval * 1000);
  }

  stopFleetPolling() {
    if (this.fleetPollTimer) {
      clearInterval(this.fleetPollTimer);
      this.fleetPollTimer = null;
    }
  }

  startAutoRefresh() {
    if (this.pollTimer) clearInterval(this.pollTimer);
    this.pollTimer = setInterval(() => {
      // Inactive Tab Sleep: pause all polling when hidden.
      if (!this.isTabVisible) {
        return;
      }
      // On visible landing view, periodically refresh favorite stop departures in place.
      if (!this.activeLineId) {
        if (this.favoriteStops && this.favoriteStops.length > 0) {
          this._landingFavRefreshElapsed = (this._landingFavRefreshElapsed || 0) + 1;
          if (this._landingFavRefreshElapsed >= (this.landingFavRefreshSec || 60)) {
            this._landingFavRefreshElapsed = 0;
            this.fetchAndRenderFavArrivalsBatch(this.favoriteStops.map(stop => stop.id));
          }
        }
        return;
      }
      // While the SSE fleet stream is delivering snapshots, stretch the REST
      // refresh to a slow static-data cadence; the stream keeps vehicles live.
      const effectiveInterval = this.fleetStreamOk ? this.sseRestRefreshSec : this.pollInterval;
      this.secondsRemaining--;
      if (this.secondsRemaining <= 0) {
        this.secondsRemaining = effectiveInterval;
        this.updateCountdownLabel();
        this.refreshAllData(false, { background: true });
        this.checkUpstreamStatus();
      } else {
        this.updateCountdownLabel();
      }
    }, 1000);
  }

  updateCountdownLabel() {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const label = document.getElementById('countdown-label');
    if (label) {
      label.textContent = t('map.refreshIn', { n: this.secondsRemaining });
    }
  }

  updateActiveBusesCount(count, lData = null) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    // The header counts are bold: the numbers are integers, so they go in as markup.
    const strong = (n) => `<strong>${n}</strong>`;
    const headerEl = document.getElementById('header-active-buses-text');
    const mapEl = document.getElementById('map-bus-counter-tag');

    // Count physical live GPS vs estimated/theoretical buses directly from the active bus list
    const buses = (lData && Array.isArray(lData.activeBuses)) ? lData.activeBuses : (this.activeBuses || []);
    let liveFromBuses = 0;
    let estFromBuses = 0;
    for (const b of buses) {
      if (b.isGhostVehicle || b.isEstimated || (b.vehicleId && String(b.vehicleId).startsWith('EST_'))) {
        estFromBuses++;
      } else {
        liveFromBuses++;
      }
    }

    const live = liveFromBuses;
    const est = estFromBuses;
    const total = live + est;

    if (total > 0) {
      if (live > 0 && est > 0) {
        if (headerEl) headerEl.innerHTML = t('map.hdrMixed', { live: strong(live), est: strong(est), total });
        if (mapEl) mapEl.innerHTML = this.esc(t(est === 1 ? 'map.mixedOne' : 'map.mixedMany', { live, est, total }));
        return;
      } else if (live > 0 && est === 0) {
        if (headerEl) headerEl.innerHTML = t('map.hdrLive', { n: strong(live) });
        if (mapEl) mapEl.innerHTML = this.esc(t(live === 1 ? 'map.liveOne' : 'map.liveMany', { n: live }));
        return;
      } else if (live === 0 && est > 0) {
        const fromPreds = lData?.agencyId === 'moventis' ||
          (Array.isArray(lData?.activeBuses) && lData.activeBuses.some(b => b?.positionSource === 'stop_predictions' || b?.positionSource === 'gps_extrapolated'));
        if (headerEl) headerEl.innerHTML = t(est === 1 ? 'map.hdrEstOne' : 'map.hdrEstMany', { n: strong(est) });
        if (mapEl) mapEl.innerHTML = this.esc(t(fromPreds ? (est === 1 ? 'map.estPredOne' : 'map.estPredMany') : (est === 1 ? 'map.estOne' : 'map.estMany'), { n: est }));
        return;
      }
    }

    // An operator that publishes no bus positions (AMB): say so, not
    // "no buses in service".
    const op = lData?.agencyId ? this.catalogOperators().find(o => o.id === String(lData.agencyId)) : null;
    if (op && op.positions === 'none') {
      const name = op.shortName || op.name;
      if (headerEl) headerEl.textContent = t('map.noPositions', { op: name });
      if (mapEl) mapEl.textContent = t('map.noPositions', { op: name });
      return;
    }
    if (headerEl) {
      headerEl.innerHTML = t('map.hdrNone', { n: strong(0) });
    }
    if (mapEl) {
      mapEl.innerHTML = this.esc(t('map.none'));
    }
  }

  setupAudio() {
    this.updateSoundIcons();
  }

  toggleSound() {
    this.soundEnabled = !this.soundEnabled;
    localStorage.setItem('c10_sound', this.soundEnabled);
    this.updateSoundIcons();
    if (this.soundEnabled) this.playChime();
  }

  updateSoundIcons() {
    const on = document.getElementById('sound-icon-on');
    const off = document.getElementById('sound-icon-off');
    if (on && off) {
      on.style.display = this.soundEnabled ? 'block' : 'none';
      off.style.display = this.soundEnabled ? 'none' : 'block';
    }
  }

  playChime() {
    try {
      if (!this.audioContext) {
        this.audioContext = new (window.AudioContext || window.webkitAudioContext)();
      }
      const ctx = this.audioContext;
      const osc = ctx.createOscillator();
      const gain = ctx.createGain();
      osc.type = 'sine';
      osc.frequency.setValueAtTime(587.33, ctx.currentTime);
      osc.frequency.exponentialRampToValueAtTime(880, ctx.currentTime + 0.3);
      gain.gain.setValueAtTime(0.15, ctx.currentTime);
      gain.gain.exponentialRampToValueAtTime(0.001, ctx.currentTime + 0.4);
      osc.connect(gain);
      gain.connect(ctx.destination);
      osc.start();
      osc.stop(ctx.currentTime + 0.4);
    } catch (e) {
      console.warn('Audio play error:', e);
    }
  }

  checkArrivalAlerts(lineData, activeTargetId) {
    if (!this.soundEnabled) return;
    const buses = lineData.activeBuses || [];
    const approaching = buses.some(b => String(b.toStopId || b.nextStopId) === String(activeTargetId) && b.secondsToNextStop && b.secondsToNextStop <= 180);

    if (approaching && this.lastAlertedTrip !== activeTargetId) {
      this.lastAlertedTrip = activeTargetId;
      this.playChime();
    }
  }

  // ==========================================
  // JOURNEY PLANNER ("COM ANAR-HI")
  // ==========================================

  cancelPlannerRequests() {
    this._plannerRouteSeq = (this._plannerRouteSeq || 0) + 1;
    this._plannerRouteReq?.cancel();
    if (Array.isArray(this._plannerCancelFns)) {
      for (const fn of this._plannerCancelFns) fn();
    }
  }

  closePlannerModal() {
    this.cancelPlannerRequests();
    this._closeModalBackdrop(document.getElementById('planner-modal-backdrop'));
  }

  setupPlannerEvents() {
    const modal = document.getElementById('planner-modal-backdrop');
    const openBtns = [document.getElementById('btn-header-planner'), document.getElementById('btn-hero-planner')];
    const closeBtn = document.getElementById('planner-modal-close-btn');
    const swapBtn = document.getElementById('btn-planner-swap');
    const submitBtn = document.getElementById('btn-planner-submit');
    const originInput = document.getElementById('planner-origin-input');
    const destInput = document.getElementById('planner-dest-input');
    const originGeoBtn = document.getElementById('btn-planner-origin-geo');
    const resultsContainer = document.getElementById('planner-results-container');
    this._plannerCancelFns = [];

    openBtns.forEach(b => {
      if (b && b.tagName !== 'A') {
        b.addEventListener('click', (e) => {
          e.preventDefault();
          this._openModalBackdrop(modal, originInput, { onClose: () => this.closePlannerModal() });
        });
      }
    });

    closeBtn?.addEventListener('click', () => {
      this.closePlannerModal();
    });

    const backToPlannerBtn = document.getElementById('btn-itinerary-back-to-planner');
    const closeItineraryBtn = document.getElementById('btn-itinerary-close');
    const floatingBar = document.getElementById('itinerary-floating-bar');

    backToPlannerBtn?.addEventListener('click', () => {
      this._openModalBackdrop(modal, originInput, { onClose: () => this.closePlannerModal() });
    });

    closeItineraryBtn?.addEventListener('click', () => {
      if (floatingBar) floatingBar.classList.remove('active');
      const busCounter = document.getElementById('map-bus-counter-tag');
      if (busCounter) busCounter.style.display = '';
      const mapTitle = document.getElementById('map-line-title');
      if (mapTitle && this._savedMapTitle) mapTitle.textContent = this._savedMapTitle;
      if (this.mapController && typeof this.mapController.clearItinerary === 'function') {
        this.mapController.clearItinerary();
      }
      this.refreshAllData(false);
    });

    modal?.addEventListener('click', (e) => {
      if (e.target === modal) this.closePlannerModal();
    });

    swapBtn?.addEventListener('click', (e) => {
      e.preventDefault();
      if (Array.isArray(this._plannerCancelFns)) {
        for (const fn of this._plannerCancelFns) fn();
      }
      if (originInput && destInput) {
        const tmp = originInput.value;
        originInput.value = destInput.value;
        destInput.value = tmp;
        const tmpCoords = this._plannerOriginCoords;
        this._plannerOriginCoords = this._plannerDestCoords;
        this._plannerDestCoords = tmpCoords;
        const tmpGps = this._plannerOriginIsGps;
        this._plannerOriginIsGps = this._plannerDestIsGps;
        this._plannerDestIsGps = tmpGps;
      }
    });

    originGeoBtn?.addEventListener('click', (e) => {
      e.preventDefault();
      const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
      if (!navigator.geolocation) {
        alert(t('plannerModal.geoUnsupported'));
        return;
      }
      originGeoBtn.textContent = '⌛ ...';
      navigator.geolocation.getCurrentPosition(
        (pos) => {
          this._plannerOriginCoords = { lat: pos.coords.latitude, lon: pos.coords.longitude };
          this._plannerOriginIsGps = true;
          if (originInput) originInput.value = t('plannerModal.myLocation');
          originGeoBtn.textContent = '📍 GPS';
        },
        () => {
          originGeoBtn.textContent = '📍 GPS';
          alert(t('plannerModal.geoError'));
        },
        { timeout: 8000 }
      );
    });

    submitBtn?.addEventListener('click', async (e) => {
      e.preventDefault();
      const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
      const origin = originInput?.value?.trim();
      const dest = destInput?.value?.trim();
      if (!origin || !dest) {
        alert(t('plannerModal.missingInputs'));
        return;
      }

      if (Array.isArray(this._plannerCancelFns)) {
        for (const fn of this._plannerCancelFns) fn();
      }

      if (resultsContainer) {
        resultsContainer.innerHTML = `<div style="text-align:center; padding:2rem;"><span class="loading-spinner-inline"></span> ${this.esc(t('plannerModal.calculating'))}</div>`;
      }

      const fromQuery = originInput?.dataset?.stopId || origin.replace(/\s*\([^)]*\)$/, '').trim();
      const toQuery = destInput?.dataset?.stopId || dest.replace(/\s*\([^)]*\)$/, '').trim();
      let url = `/api/mataro/plan?from=${encodeURIComponent(fromQuery)}&to=${encodeURIComponent(toQuery)}&fromName=${encodeURIComponent(origin)}&toName=${encodeURIComponent(dest)}`;
      if (originInput?.dataset?.lat && originInput?.dataset?.lon) {
        url += `&fromLat=${originInput.dataset.lat}&fromLon=${originInput.dataset.lon}`;
      } else if (this._plannerOriginCoords && (this._plannerOriginIsGps || origin === t('plannerModal.myLocation'))) {
        url += `&fromLat=${this._plannerOriginCoords.lat}&fromLon=${this._plannerOriginCoords.lon}`;
      }
      if (destInput?.dataset?.lat && destInput?.dataset?.lon) {
        url += `&toLat=${destInput.dataset.lat}&toLon=${destInput.dataset.lon}`;
      } else if (this._plannerDestCoords && (this._plannerDestIsGps || dest === t('plannerModal.myLocation'))) {
        url += `&toLat=${this._plannerDestCoords.lat}&toLon=${this._plannerDestCoords.lon}`;
      }

      this._plannerRouteReq ||= this._createRequest();
      const reqSeq = (this._plannerRouteSeq = (this._plannerRouteSeq || 0) + 1);

      try {
        const res = await this._plannerRouteReq.json(url, { parseErrorBody: true });
        if (this._plannerRouteSeq !== reqSeq || (modal && !modal.classList.contains('active'))) return;

        if (!res.success || !res.itineraries || res.itineraries.length === 0) {
          if (resultsContainer) {
            resultsContainer.innerHTML = `
              <div style="text-align:center; padding:2rem; color:var(--text-secondary);">
                <div style="font-size:1.8rem; margin-bottom:0.4rem;">🔍</div>
                <div style="font-weight:700; color:var(--text-primary); margin-bottom:0.25rem;">${this.esc(t('plannerModal.noRouteTitle'))}</div>
                <div style="font-size:0.85rem; max-width:340px; margin:0 auto;">${this.esc(res.message || res.error || t('plannerModal.noRouteDefault'))}</div>
                <div style="font-size:0.75rem; color:var(--text-muted); margin-top:0.4rem;">${this.esc(t('plannerModal.noRouteTip'))}</div>
              </div>
            `;
          }
          return;
        }

        this.renderPlannerResults(res.itineraries, res.originStop, res.destStop);
      } catch (err) {
        if (err?.name === 'AbortError') return;
        if (this._plannerRouteSeq !== reqSeq || (modal && !modal.classList.contains('active'))) return;

        let errTitle = t('plannerModal.errConnectTitle');
        let errDetail = t('plannerModal.errConnectDetail');

        if (!navigator.onLine) {
          errTitle = t('plannerModal.errOfflineTitle');
          errDetail = t('plannerModal.errOfflineDetail');
        } else if (err.name === 'TypeError' && String(err.message).toLowerCase().includes('fetch')) {
          errTitle = t('plannerModal.errUnavailableTitle');
          errDetail = t('plannerModal.errUnavailableDetail');
        } else if (err.body && (err.body.error || err.body.message)) {
          errDetail = err.body.error || err.body.message;
        } else if (err.status) {
          errDetail = t('plannerModal.httpError', { status: err.status });
        } else if (err.message) {
          errDetail = err.message;
        }

        if (resultsContainer) {
          resultsContainer.innerHTML = `
            <div class="planner-error-card planner-error-card--compact">
              <div class="planner-error-emoji">⚠️</div>
              <div class="planner-error-title">${this.esc(errTitle)}</div>
              <div class="planner-error-desc">${this.esc(errDetail)}</div>
            </div>
          `;
        }
      }
    });

    this.setupPlannerAutocomplete(originInput, 'planner-origin-dropdown', () => {
      this._plannerOriginCoords = null;
      this._plannerOriginIsGps = false;
    });
    this.setupPlannerAutocomplete(destInput, 'planner-dest-dropdown', () => {
      this._plannerDestCoords = null;
      this._plannerDestIsGps = false;
    });
  }

  setupPlannerAutocomplete(inputEl, dropdownId, onSelect) {
    if (!inputEl) return null;
    const dropdown = document.getElementById(dropdownId);
    if (!dropdown) return null;
    let debounceTimer = null;
    const acReq = this._createRequest();
    let acSeq = 0;

    const cancelPending = () => {
      clearTimeout(debounceTimer);
      debounceTimer = null;
      acSeq++;
      acReq.cancel();
    };

    this._plannerCancelFns ||= [];
    this._plannerCancelFns.push(cancelPending);

    const selectItem = (item) => {
      if (!item) return;
      cancelPending();
      const isStreet = item.getAttribute('data-type') === 'street';
      const id = item.getAttribute('data-id');
      const name = item.getAttribute('data-name');
      const direction = item.getAttribute('data-direction');
      const lat = item.getAttribute('data-lat');
      const lon = item.getAttribute('data-lon');
      const nearestId = item.getAttribute('data-nearest-id');

      if (isStreet) {
        const streetCoords = window.TransitUtils.parseCoordPair(lat, lon);
        inputEl.value = name;
        inputEl.dataset.stopId = nearestId || '';
        inputEl.dataset.lat = streetCoords ? String(streetCoords.lat) : '';
        inputEl.dataset.lon = streetCoords ? String(streetCoords.lon) : '';
        delete inputEl.dataset.direction;
      } else {
        const stopCoords = window.TransitUtils.parseCoordPair(lat, lon);
        inputEl.value = direction ? `${name} (${direction})` : name;
        inputEl.dataset.stopId = id;
        inputEl.dataset.direction = direction || '';
        if (stopCoords) {
          inputEl.dataset.lat = String(stopCoords.lat);
          inputEl.dataset.lon = String(stopCoords.lon);
        } else {
          delete inputEl.dataset.lat;
          delete inputEl.dataset.lon;
        }
      }
      if (onSelect) onSelect({ id, name, direction, isStreet, lat, lon });
    };

    const combobox = window.TransitUtils?.attachCombobox
      ? window.TransitUtils.attachCombobox({
          input: inputEl,
          listbox: dropdown,
          optionSelector: '.planner-dropdown-item[data-name]',
          activeClass: 'is-active',
          useDisplayToggle: true,
          selectFirstOnEnter: false,
          onSelect: selectItem
        })
      : null;

    const closeDropdown = (clearStatus = false) => {
      if (combobox) combobox.close({ clearStatus });
      else dropdown.style.display = 'none';
    };

    inputEl.addEventListener('input', () => {
      cancelPending();
      delete inputEl.dataset.stopId;
      delete inputEl.dataset.direction;
      delete inputEl.dataset.lat;
      delete inputEl.dataset.lon;
      const q = inputEl.value.trim().toLowerCase();
      if (!q || q.length < 2) {
        dropdown.innerHTML = '';
        closeDropdown(true);
        return;
      }

      const reqSeq = ++acSeq;
      const reqQuery = q;
      debounceTimer = setTimeout(async () => {
        if (acSeq !== reqSeq || inputEl.value.trim().toLowerCase() !== reqQuery) return;
        const seen = new Set();
        const matches = [];

        const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
        const pois = [
          { name: 'Estació Rodalies Mataró (Renfe)', id: '1016', directionText: t('plannerModal.poiRail') },
          { name: 'Plaça de les Tereses (Centre)', id: '1060', directionText: t('plannerModal.poiCentre') },
          { name: 'Hospital de Mataró', id: '1001', directionText: t('plannerModal.poiHospital') },
          { name: 'Mataró Parc (Centre Comercial)', id: '1002', directionText: t('plannerModal.poiMall') },
          { name: 'TecnoCampus Mataró', id: '1080', directionText: t('plannerModal.poiCampus') },
          { name: 'Parc Central', id: '1015', directionText: 'Parc Central' }
        ];

        for (const poi of pois) {
          if (poi.name.toLowerCase().includes(q)) {
            matches.push({ name: poi.name, id: poi.id, isPoi: true, directionText: poi.directionText });
            seen.add(poi.id);
          }
        }

        try {
          const res = await acReq.json(`/api/search/stops?q=${encodeURIComponent(q)}`);
          if (acSeq !== reqSeq || inputEl.value.trim().toLowerCase() !== reqQuery) return;
          const stops = Array.isArray(res.stops)
            ? res.stops
            : (Array.isArray(res.results)
                ? res.results.filter(r => r.type === 'stop').map(r => ({ id: r.stopId || r.code, name: r.stopName, code: r.code || r.stopId, directionText: r.directionText, lat: r.lat, lon: r.lon }))
                : []);

          for (const s of stops) {
            const sId = String(s.id || s.code || '');
            const sName = String(s.name || s.stopName || '');
            if (!seen.has(sId)) {
              seen.add(sId);
              matches.push({ name: sName, id: sId, directionText: s.directionText || '', lat: s.lat, lon: s.lon, type: 'stop' });
              if (matches.length >= 6) break;
            }
          }

          if (Array.isArray(res.streets)) {
            for (const st of res.streets.slice(0, 4)) {
              matches.push({
                name: st.name,
                id: st.id,
                isStreet: true,
                lat: st.lat,
                lon: st.lon,
                nearestId: st.nearestStop?.id,
                subtitle: st.subtitle,
                cityName: st.cityName,
                type: 'street'
              });
            }
          }
        } catch (err) {
          if (err?.name === 'AbortError') return;
        }

        if (acSeq !== reqSeq || inputEl.value.trim().toLowerCase() !== reqQuery) return;

        if (matches.length === 0) {
          const emptyMsg = t('plan.noStopsOrStreets');
          dropdown.innerHTML = `<div class="planner-dropdown-empty">${this.esc(emptyMsg)}</div>`;
          if (combobox) combobox.open({ announce: true, emptyMessage: emptyMsg });
          else dropdown.style.display = 'block';
          return;
        }

        dropdown.innerHTML = matches.map(m => {
          if (m.isStreet) {
            return `
              <div class="planner-dropdown-item" data-id="${this.esc(m.id)}" data-name="${this.esc(m.name)}" data-type="street" data-lat="${this.esc(window.TransitUtils.formatCoordAttr(m.lat))}" data-lon="${this.esc(window.TransitUtils.formatCoordAttr(m.lon))}" data-nearest-id="${this.esc(m.nearestId || '')}">
                <div class="planner-item-main">
                  <span class="planner-item-title"><span class="planner-item-icon planner-item-icon--street" aria-hidden="true">🛣️</span> <strong>${this.esc(m.name)}</strong></span>
                  <span class="planner-item-sub planner-item-sub--indent">${this.esc(m.subtitle || t('plannerModal.streetIn', { city: m.cityName || 'Mataró' }))}</span>
                </div>
                <span class="planner-item-badge planner-item-badge--street-modal">${this.esc(t('plannerModal.streetBadge'))}</span>
              </div>
            `;
          }
          return `
            <div class="planner-dropdown-item" data-id="${this.esc(m.id)}" data-name="${this.esc(m.name)}" data-direction="${this.esc(m.directionText || '')}" data-lat="${this.esc(window.TransitUtils.formatCoordAttr(m.lat))}" data-lon="${this.esc(window.TransitUtils.formatCoordAttr(m.lon))}">
              <div class="planner-item-main">
                <span class="planner-item-title"><span class="planner-item-icon" aria-hidden="true">${m.isPoi ? '📍' : '🚏'}</span> <strong>${this.esc(m.name)}</strong></span>
                ${m.directionText ? `
                  <span class="planner-item-dir"><span aria-hidden="true">➔</span> ${this.esc(m.directionText)}</span>
                ` : ''}
              </div>
              <span class="planner-item-code-plain">#${this.esc(m.id)}</span>
            </div>
          `;
        }).join('');
        if (combobox) combobox.open({ announce: true });
        else dropdown.style.display = 'block';
      }, 120);
    });

    return combobox;
  }

  renderPlannerResults(itineraries, originStop, destStop) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const container = document.getElementById('planner-results-container');
    if (!container) return;

    this._lastPlannedItineraries = itineraries;
    this._lastPlannerOrigin = originStop;
    this._lastPlannerDest = destStop;

    if (!Array.isArray(itineraries) || itineraries.length === 0) {
      container.innerHTML = `<div style="text-align:center; padding:2rem; color:var(--text-muted);">${this.esc(t('plannerModal.noCombo'))}</div>`;
      return;
    }

    const origName = originStop ? originStop.name : '';
    const destName = destStop ? destStop.name : '';

    container.innerHTML = `
      <div style="display:flex; justify-content:space-between; align-items:center; margin-bottom:10px; padding:0 4px;">
        <span style="font-size:0.8rem; font-weight:700; color:var(--text-muted);">${this.esc(t(itineraries.length === 1 ? 'plannerModal.optionOne' : 'plannerModal.optionMany', { n: itineraries.length }))}</span>
        <a href="/plan?from=${encodeURIComponent(origName)}&to=${encodeURIComponent(destName)}" target="_blank" rel="noopener noreferrer" class="maps-link" style="font-size:0.75rem; text-decoration:none; display:inline-flex; align-items:center; gap:4px;" title="${this.esc(t('plannerModal.fullPageTitle'))}">
          <span>${this.esc(t('plannerModal.fullPage'))}</span>
        </a>
      </div>
    ` + itineraries.map((it, idx) => {
      const isDirect = it.type === 'direct';
      const legs = Array.isArray(it.legs) ? it.legs : [];
      const firstLeg = legs[0];
      const waitMin = Number.isFinite(firstLeg?.nextDepartureMins) 
        ? firstLeg.nextDepartureMins 
        : (Number.isFinite(it.nextDepartureMinutes) 
            ? it.nextDepartureMinutes 
            : (Number.isFinite(it.nextDepartureMins) ? it.nextDepartureMins : null));
      const waitText = Number.isFinite(waitMin) ? t('plannerModal.leavesIn', { min: waitMin }) : '';
      const isWalkApprox = (w) => Boolean(w && (w.isApproximate || w.approximate || w.geometrySource === 'approximate'));

      return `
        <div class="planner-itinerary-card" data-itinerary-idx="${idx}">
          <button type="button" class="planner-itinerary-select-btn" data-itinerary-idx="${idx}" title="${this.esc(t('plannerModal.cardTitle'))}">
            <span class="planner-card-header">
              <span class="planner-total-duration">
                <span>⏱️ ~${it.totalDurationMins} min</span>
                <span style="font-size:0.85rem; font-weight:600; color:var(--text-secondary);">${this.esc(waitText)}</span>
              </span>
              <span class="${isDirect ? 'planner-tag-direct' : 'planner-tag-transfer'}">
                ${this.esc(isDirect ? t('plannerModal.directRoute') : t('plannerModal.oneTransfer'))}
              </span>
            </span>
          </button>

          <div class="planner-legs-flow">
            ${it.walkToFirstStop && it.walkToFirstStop.distanceMeters > 15 ? `
              <div style="display:flex; align-items:center; gap:8px; padding:3px 0 5px 0; color:var(--text-secondary); font-size:0.8rem; border-bottom:1px dashed var(--border-subtle); margin-bottom:5px;">
                <span style="font-size:1rem; line-height:1;">🚶</span>
                <div>
                  <span>${this.esc(t('plan.walkFrom', { name: (it.walkToFirstStop.fromName && !/^\d+$/.test(it.walkToFirstStop.fromName.trim())) ? it.walkToFirstStop.fromName : (origName || t('plan.originFallback')) }))}</span>
                  <span style="font-size:0.75rem; color:var(--text-muted); margin-left:4px;">${this.esc(t(isWalkApprox(it.walkToFirstStop) ? 'plan.walkMetaApprox' : 'plan.walkMeta', { min: it.walkToFirstStop.walkingMinutes, dist: `${it.walkToFirstStop.distanceMeters} m` }))}</span>
                </div>
              </div>
            ` : ''}

            ${legs.map((leg, lIdx) => {
              const destText = leg.destination || (leg.toStop && leg.toStop.name) || '';
              const stopsN = leg.stopCount || leg.stopsCount || 0;
              const legMins = Math.round(leg.travelTimeMins || leg.durationMinutes || 0);
              return `
              ${lIdx > 0 && it.transferWalk && it.transferWalk.distanceMeters > 15 ? `
                <div style="display:flex; align-items:center; gap:8px; padding:3px 0 5px 0; color:var(--text-muted); font-size:0.78rem; margin-bottom:4px;">
                  <span>🔄🚶</span>
                  <span>${this.esc(t(isWalkApprox(it.transferWalk) ? 'plan.transferWalkToApprox' : 'plan.transferWalkTo', { stop: leg.fromStop.name, min: it.transferWalk.walkingMinutes, dist: `${it.transferWalk.distanceMeters} m` }))}</span>
                </div>
              ` : ''}
              <div class="planner-leg-item">
                <div>
                  <div style="display:flex; align-items:center; justify-content:space-between; gap:6px; margin-bottom:2px;">
                    <div style="display:flex; align-items:center; gap:6px;">
                      <span class="planner-leg-badge" style="background:${window.TransitUtils.safeCssColor(leg.lineColor, '#009485')};">
                        ${this.esc(leg.lineCode)}
                      </span>
                      <span style="font-size:0.82rem; font-weight:700; color:var(--text-primary);">
                        ${destText ? this.esc(t('plan.towards', { dest: destText })) : ''}
                      </span>
                    </div>
                    ${leg.departureTime && leg.departureTime !== 'En breu' ? `
                      <span class="planner-status-badge ${leg.isRealTime ? 'is-live' : 'is-scheduled'}">
                        🕐 ${this.esc(leg.departureTime)}${this.esc(leg.isRealTime ? t('plan.legLive') : t('plan.legTimetable'))}
                      </span>
                    ` : ''}
                  </div>
                  <div style="font-size:0.82rem; color:var(--text-secondary); margin-top:2px;">
                    🟢 ${this.esc(t('plan.boardAt', { stop: leg.fromStop.name }))}
                  </div>
                  <div style="font-size:0.82rem; color:var(--text-secondary);">
                    ${lIdx === it.legs.length - 1 ? '🏁' : '🔄'} ${this.esc(t(stopsN === 1 ? 'plan.alightAtOne' : 'plan.alightAtMany', { stop: leg.toStop.name, n: stopsN, min: legMins }))}
                  </div>
                </div>
              </div>
            `;
            }).join('')}

            ${it.walkFromLastStop && it.walkFromLastStop.distanceMeters > 15 ? `
              <div style="display:flex; align-items:center; gap:8px; padding:5px 0 2px 0; color:var(--text-secondary); font-size:0.8rem; border-top:1px dashed var(--border-subtle); margin-top:5px;">
                <span style="font-size:1rem; line-height:1;">🚶</span>
                <div>
                  <span>${this.esc(t('plan.walkTo', { name: (it.walkFromLastStop.toName && !/^\d+$/.test(it.walkFromLastStop.toName.trim())) ? it.walkFromLastStop.toName : (destName || t('plan.destFallback')) }))}</span>
                  <span style="font-size:0.75rem; color:var(--text-muted); margin-left:4px;">${this.esc(t(isWalkApprox(it.walkFromLastStop) ? 'plan.walkMetaApprox' : 'plan.walkMeta', { min: it.walkFromLastStop.walkingMinutes, dist: `${it.walkFromLastStop.distanceMeters} m` }))}</span>
                </div>
              </div>
            ` : ''}
          </div>

          <div style="display:flex; justify-content:space-between; align-items:center; margin-top:0.75rem; border-top:1px solid var(--border-subtle); padding-top:0.6rem;">
            <span style="font-size:0.75rem; color:var(--text-muted); font-weight:600;">${this.esc(t('plannerModal.clickMap'))}</span>
            <button type="button" class="btn-primary btn-view-itinerary-map" data-itinerary-idx="${idx}" style="padding:0.35rem 0.8rem; font-size:0.82rem;">
              <span>${this.esc(t('plannerModal.viewMapBtn'))}</span>
            </button>
          </div>
        </div>
      `;
    }).join('');

    container.querySelectorAll('.planner-itinerary-card').forEach(card => {
      card.addEventListener('click', () => {
        const idx = parseInt(card.getAttribute('data-itinerary-idx'), 10);
        const origName = this._lastPlannerOrigin ? this._lastPlannerOrigin.name : (document.getElementById('planner-origin-input')?.value || '');
        const destName = this._lastPlannerDest ? this._lastPlannerDest.name : (document.getElementById('planner-dest-input')?.value || '');
        // Navigate directly to the dedicated /plan page without confusion!
        window.location.href = `/plan?from=${encodeURIComponent(origName)}&to=${encodeURIComponent(destName)}&itin=${idx}`;
      });
    });
  }



  // ==========================================
  // TRAFFIC CONGESTION HEATMAP
  // ==========================================

  setupTrafficEvents() {
    const trafficBtn = document.getElementById('btn-map-toggle-traffic');
    if (!trafficBtn) return;

    trafficBtn.addEventListener('click', async (e) => {
      e.preventDefault();
      this.isTrafficVisible = !this.isTrafficVisible;
      trafficBtn.classList.toggle('active', this.isTrafficVisible);

      if (!this.isTrafficVisible) {
        this.mapController?.toggleTrafficHeatmap(false);
        return;
      }

      if (this.activeLineId) {
        this.renderDirectionButtons?.(this.activeLineData?.directions, this.activeDirection);
        if (this._scheduleData) this.renderLineSchedule?.();
      }
      if (!this.activeLineId) {
        this.mapController?.toggleTrafficHeatmap(false);
        trafficBtn.classList.remove('active');
        return;
      }

      // Traffic segments are measured from Mataró's buses only.
      if (window.TransitUtils?.isRailLineId?.(this.activeLineId)) {
        trafficBtn.classList.remove('active');
        return;
      }

      const targetLineId = this.activeLineId;
      const targetDir = this.activeDirection || '0';
      this._trafficAbort?.abort();
      this._trafficAbort = new AbortController();
      try {
        const res = await fetch(`/api/mataro/line/${encodeURIComponent(targetLineId)}/traffic?direction=${encodeURIComponent(targetDir)}`, { signal: this._trafficAbort.signal }).then(r => r.json());
        if (!trafficBtn.classList.contains('active') || this.activeLineId !== targetLineId || (this.activeDirection || '0') !== targetDir) return;
        if (res.success && Array.isArray(res.segments)) {
          this.mapController?.toggleTrafficHeatmap(true, res.segments);
        }
      } catch (err) {
        if (err?.name === 'AbortError') return;
        console.warn('Traffic fetch error:', err);
      }
    });
  }

  // ==========================================
  // PROXIMITY & WAKE-UP ALARM
  // ==========================================

  setupProximityAlarmEvents() {
    const dismissBtn = document.getElementById('btn-alarm-dismiss');
    dismissBtn?.addEventListener('click', (e) => {
      e.preventDefault();
      this.dismissProximityAlert();
    });
  }

  toggleProximityAlarm(stop) {
    if (!stop || !stop.id) return;
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const sId = String(stop.id);

    if (this.activeProximityAlarm && this.activeProximityAlarm.stopId === sId) {
      this.clearProximityAlarm();
      const alarmBtn = document.getElementById('modal-proximity-alarm-btn');
      const alarmBtnText = document.getElementById('modal-alarm-btn-text');
      if (alarmBtn) alarmBtn.classList.remove('active');
      if (alarmBtnText) alarmBtnText.textContent = t('modal.alarmOff');
      return;
    }

    // Clear any prior geolocation watch before starting a new stop alarm.
    if (this.activeProximityAlarm || this.alarmWatchId !== null && this.alarmWatchId !== undefined) {
      this.clearProximityAlarm();
    }

    if (typeof Notification !== 'undefined' && Notification.permission !== 'granted' && Notification.permission !== 'denied') {
      Notification.requestPermission();
    }

    this.activeProximityAlarm = {
      stopId: sId,
      stopName: stop.name || t('stop.fallbackName'),
      lat: stop.lat,
      lon: stop.lon
    };

    const alarmBtn = document.getElementById('modal-proximity-alarm-btn');
    const alarmBtnText = document.getElementById('modal-alarm-btn-text');
    if (alarmBtn) alarmBtn.classList.add('active');
    if (alarmBtnText) alarmBtnText.textContent = t('modal.alarmOn');

    if (navigator.geolocation) {
      this.alarmWatchId = navigator.geolocation.watchPosition(
        (pos) => {
          if (!this.activeProximityAlarm) return;
          const userLat = pos.coords.latitude;
          const userLon = pos.coords.longitude;
          if (stop.lat && stop.lon) {
            const dist = this.calculateDistMeters(userLat, userLon, stop.lat, stop.lon);
            if (dist < 350) {
              this.triggerProximityAlert(this.activeProximityAlarm);
            }
          }
        },
        () => {},
        { enableHighAccuracy: true, timeout: 10000, maximumAge: 5000 }
      );
    }
  }

  calculateDistMeters(lat1, lon1, lat2, lon2) {
    const R = 6371000;
    const dLat = (lat2 - lat1) * Math.PI / 180;
    const dLon = (lon2 - lon1) * Math.PI / 180;
    const a = Math.sin(dLat / 2) * Math.sin(dLat / 2) +
              Math.cos(lat1 * Math.PI / 180) * Math.cos(lat2 * Math.PI / 180) *
              Math.sin(dLon / 2) * Math.sin(dLon / 2);
    return R * 2 * Math.atan2(Math.sqrt(a), Math.sqrt(1 - a));
  }

  triggerProximityAlert(stop) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    if (navigator.vibrate) {
      try {
        navigator.vibrate([400, 200, 400, 200, 800, 200, 800]);
      } catch {}
    }

    this.playChime();

    const alertModal = document.getElementById('alarm-alert-backdrop');
    const stopNameEl = document.getElementById('alarm-alert-stop-name');
    const stopLabel = stop.stopName || stop.name || t('alarm.yourStop');
    if (stopNameEl) stopNameEl.textContent = stopLabel;
    if (alertModal) {
      const dismissBtn = document.getElementById('btn-alarm-dismiss');
      this._openModalBackdrop(alertModal, dismissBtn, {
        onClose: () => this.dismissProximityAlert()
      });
    }

    if (typeof Notification !== 'undefined' && Notification.permission === 'granted') {
      try {
        new Notification(t('alarm.notifTitle'), {
          body: t('alarm.notifBody', { stop: stopLabel }),
          icon: '/favicon.ico'
        });
      } catch {}
    }

    this.clearProximityAlarm();
  }

  dismissProximityAlert() {
    const alertModal = document.getElementById('alarm-alert-backdrop');
    if (alertModal) this._closeModalBackdrop(alertModal);
  }

  clearProximityAlarm() {
    if (this.alarmWatchId !== null && navigator.geolocation) {
      navigator.geolocation.clearWatch(this.alarmWatchId);
      this.alarmWatchId = null;
    }
    this.activeProximityAlarm = null;
  }


}

// Instantiate global application
window.addEventListener('DOMContentLoaded', () => {
  window.transitApp = new TransitApp();
  // Provenance only; never blocks or fails the map.
  window.TransitUtils?.showSeasonPill();
});
