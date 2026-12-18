(() => {
  'use strict';

  const CANONICAL_BUS_ICON_SVG = '<svg class="canonical-bus-icon" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4.7 17.5H3.4A1.4 1.4 0 0 1 2 16.1V6.4A1.4 1.4 0 0 1 3.4 5H17.5A4.5 4.5 0 0 1 22 9.5v6.6a1.4 1.4 0 0 1-1.4 1.4h-1.3"/><path d="M9.3 17.5h5.4"/><path d="M2 11.6h20"/><path d="M7.5 5v6.6M12.5 5v6.6M17.6 5.2v6.4"/><circle cx="7" cy="17.5" r="2.3"/><circle cx="17" cy="17.5" r="2.3"/></svg>';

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
  }

  Object.assign(TransitApp.prototype, {
  registerServiceWorker() {
    window.TransitPwa?.init();
  },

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
  },

  loadFavoriteStops(...args) { return window.TransitStopFeatures.loadFavoriteStops.apply(this, args); },

  saveFavoriteStops(...args) { return window.TransitStopFeatures.saveFavoriteStops.apply(this, args); },

  isFavoriteStop(...args) { return window.TransitStopFeatures.isFavoriteStop.apply(this, args); },

  toggleFavoriteStop(...args) { return window.TransitStopFeatures.toggleFavoriteStop.apply(this, args); },

  updateHeaderFavoritesBadge(...args) { return window.TransitStopFeatures.updateHeaderFavoritesBadge.apply(this, args); },

  loadFavoriteLines(...args) { return window.TransitStopFeatures.loadFavoriteLines.apply(this, args); },

  saveFavoriteLines(...args) { return window.TransitStopFeatures.saveFavoriteLines.apply(this, args); },

  resolveFavoriteLineKey(...args) { return window.TransitStopFeatures.resolveFavoriteLineKey.apply(this, args); },

  isFavoriteLine(...args) { return window.TransitStopFeatures.isFavoriteLine.apply(this, args); },

  toggleFavoriteLine(...args) { return window.TransitStopFeatures.toggleFavoriteLine.apply(this, args); },

  setLineCache(key, data) {
    if (this.lineCache.has(key)) {
      this.lineCache.delete(key);
    } else if (this.lineCache.size >= 8) {
      // Evict oldest cached route topology
      const oldestKey = this.lineCache.keys().next().value;
      this.lineCache.delete(oldestKey);
    }
    this.lineCache.set(key, data);
  },

  setTargetEtaCache(key, data) {
    if (this.targetEtaCache.has(key)) {
      this.targetEtaCache.delete(key);
    } else if (this.targetEtaCache.size >= 32) {
      const oldestKey = this.targetEtaCache.keys().next().value;
      this.targetEtaCache.delete(oldestKey);
    }
    this.targetEtaCache.set(key, { ts: Date.now(), data });
  },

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
  },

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
  },

  getContrastColor(hex, preferredHex = null) {
    if (window.TransitUtils && typeof window.TransitUtils.contrastInk === 'function') {
      return window.TransitUtils.contrastInk(hex, preferredHex);
    }
    return '#ffffff';
  }
  });

  globalThis.TransitApp = TransitApp;
  globalThis.CANONICAL_BUS_ICON_SVG = CANONICAL_BUS_ICON_SVG;
  globalThis.NETWORK_MAP_FILTER_COLLATOR = NETWORK_MAP_FILTER_COLLATOR;
  globalThis.NETWORK_MAP_FILTER_SEARCH_DEBOUNCE_MS = NETWORK_MAP_FILTER_SEARCH_DEBOUNCE_MS;
  if (typeof window !== 'undefined') {
    window.TransitApp = TransitApp;
    window.CANONICAL_BUS_ICON_SVG = CANONICAL_BUS_ICON_SVG;
    window.NETWORK_MAP_FILTER_COLLATOR = NETWORK_MAP_FILTER_COLLATOR;
    window.NETWORK_MAP_FILTER_SEARCH_DEBOUNCE_MS = NETWORK_MAP_FILTER_SEARCH_DEBOUNCE_MS;
  }
})();
