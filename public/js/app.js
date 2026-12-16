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

// Read cross-file by public/js/appLineView.js via the shared classic-script global scope.
// eslint-disable-next-line no-unused-vars
const CANONICAL_BUS_ICON_SVG = '<svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" style="vertical-align:-1.5px; margin-right:3px; display:inline-block;"><path d="M4.7 17.5H3.4A1.4 1.4 0 0 1 2 16.1V6.4A1.4 1.4 0 0 1 3.4 5H17.5A4.5 4.5 0 0 1 22 9.5v6.6a1.4 1.4 0 0 1-1.4 1.4h-1.3"/><path d="M9.3 17.5h5.4"/><path d="M2 11.6h20"/><path d="M7.5 5v6.6M12.5 5v6.6M17.6 5.2v6.4"/><circle cx="7" cy="17.5" r="2.3"/><circle cx="17" cy="17.5" r="2.3"/></svg>';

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
      const label = t(this.currentTheme === 'dark' ? 'index.themeToLight' : 'index.themeToDark');
      btn.setAttribute('aria-label', label);
      btn.setAttribute('title', label);
    }
  }

  async init() {
    console.log('🚀 Initializing Arribo! Multi-Line Universal Engine...');

    try {
      // 1. Start fetching catalog immediately while wiring UI, observer & SSE in parallel
      //    (Single-line TransitMap & Leaflet are deferred until a line is opened.)
      const linesPromise = this.fetchLines();

      // 2. Setup DOM Listeners, Landing Page & Controls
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

      // 3. Initial Route or Landing View Routing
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
          const loaded = await this.ensureLineViewLoaded();
          if (loaded) {
            this.showActiveLineView();
            this.updateActiveLineFavButton();
            this.updateHeaderFavoritesBadge();
            this.syncSchedulePlacement();
            if (!this.isMapWidthExpanded() || this.stopsViewMode === 'schedule') {
              this.loadLineSchedule();
            }
            await this.refreshAllData(true);
          }
        }
      } else {
        this.showLandingView();
        this.renderLandingLines();
      }

      // 4. Start Polling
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

  /**
   * Popup for a line ID that doesn't exist (bad URL hash). Offers a button
   * back to the full line catalog.
   */
  showLineNotFoundModal(lineId) {
    if (document.getElementById('line-not-found-overlay')) return;
    const overlay = document.createElement('div');
    overlay.id = 'line-not-found-overlay';
    overlay.style.cssText = 'position:fixed;inset:0;z-index:10000;display:flex;align-items:center;justify-content:center;background:rgba(0,0,0,0.6);backdrop-filter:blur(4px);';
    const lang = (navigator.language || 'ca').startsWith('es') ? 'es' : 'ca';
    const texts = lang === 'es'
      ? { title: 'Línea no encontrada', body: `La línea «${lineId}» no existe o ya no está disponible.`, btn: 'Ver todas las líneas' }
      : { title: 'Línia no trobada', body: `La línia «${lineId}» no existeix o ja no està disponible.`, btn: 'Veure totes les línies' };
    overlay.innerHTML = `
      <div role="dialog" aria-modal="true" style="max-width:420px;width:calc(100% - 40px);padding:28px;border-radius:16px;text-align:center;background:var(--bg-card, #1a1d24);border:1px solid var(--border-subtle, rgba(255,255,255,0.1));box-shadow:0 20px 60px rgba(0,0,0,0.5);">
        <div style="font-size:40px;margin-bottom:12px;">🚏</div>
        <h2 style="margin:0 0 8px;font-size:20px;color:var(--text-primary, #fff);">${this.esc(texts.title)}</h2>
        <p style="margin:0 0 20px;color:var(--text-secondary, #9aa0aa);font-size:14px;line-height:1.5;">${this.esc(texts.body)}</p>
        <button id="line-not-found-back" style="padding:10px 22px;border:none;border-radius:10px;cursor:pointer;font-weight:600;font-size:14px;background:var(--accent, #3b82f6);color:#fff;">${texts.btn}</button>
      </div>`;
    document.body.appendChild(overlay);
    const closeDialog = () => {
      document.removeEventListener('keydown', onEscape);
      overlay.remove();
    };
    const onEscape = (e) => {
      if (e.key === 'Escape') closeDialog();
    };
    overlay.querySelector('#line-not-found-back').addEventListener('click', () => {
      closeDialog();
      window.location.hash = '';
      history.replaceState(null, '', window.location.pathname);
      this.showLandingView();
      this.renderLandingLines();
    });
    document.addEventListener('keydown', onEscape);
    overlay.querySelector('#line-not-found-back').focus();
  }

  showLandingView() {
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
  }

  navigateToLanding() {
    this.activeLineId = null;
    if (window.location.hash) {
      window.history.pushState(null, '', window.location.pathname);
    }
    this.showLandingView();
    this.renderLandingLines();
    window.scrollTo({ top: 0, behavior: 'smooth' });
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
      this.updateHeaderFavoritesBadge?.();
      this.renderLandingFavoriteLines?.();
      this.renderLandingFavorites?.();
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
          this.renderRouteTimeline(lData, targetId);
          this.setStopsViewMode(this.stopsViewMode || 'schematic');
          this.renderStopsBrowser(lData, this.activeLineId);
          this.renderMapDirectionLegend(lData, String(this.activeDirection) === 'both', lData.color, lData.secondaryColor);
        }
      }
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
        const lat = parseFloat(stopCard.getAttribute('data-lat'));
        const lon = parseFloat(stopCard.getAttribute('data-lon'));
        if (dropdown) dropdown.classList.remove('active');
        this.switchLine(lineId);
        if (stopId) {
          this.setTargetStop(stopId);
          if (lat && lon) {
            this.mapController.focusTargetStop(lat, lon);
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

  /** The catalog's operators in order: the server's list (/api/lines
   *  "operators"), plus any operator a line names that the list lacks. */
  catalogOperators() {
    const ops = Array.isArray(this.availableOperators)
      ? this.availableOperators.map(o => ({ id: String(o.id), name: o.name || String(o.id), shortName: o.shortName || o.name || String(o.id), mode: o.mode || '', positions: o.positions || '', realtime: o.realtime || '', lineCount: Number(o.lineCount) || 0, attribution: typeof o.attribution === 'string' ? o.attribution : '' }))
      : [];
    for (const l of this.availableLines || []) {
      const id = l.agencyId || 'mataro';
      if (!ops.some(o => o.id === id)) ops.push({ id, name: l.agency || id, mode: l.mode || '' });
    }
    return ops;
  }

  /** Lines grouped under their operator, operators in catalog order, empty groups dropped. */
  linesByOperator(lines) {
    return this.catalogOperators()
      .map(op => ({ op, lines: lines.filter(l => (l.agencyId || 'mataro') === op.id) }))
      .filter(g => g.lines.length > 0);
  }

  /** Lines the line picker lists: the trackable lines plus every rail line
   *  the line view can open (catalog `openable`), which open by lineRef. */
  pickerLines() {
    const rail = (this.catalogAllLines || []).filter(l => l && l.lineRef && l.openable);
    return [...(this.availableLines || []), ...rail];
  }

  /** The catalog entry of a rail line ("fgc:L6", any case), or undefined. */
  railCatalogLine(lineId) {
    if (!window.TransitUtils?.isRailLineId?.(lineId)) return undefined;
    const want = String(lineId).toLowerCase();
    return (this.catalogAllLines || []).find(l => String(l.lineRef || '').toLowerCase() === want);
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
    this.renderLandingHeader();
    window.TransitUtils?.applyLineColors?.(this.catalogAllLines || this.availableLines || []);
    this.networkMap?.setTrainCatalog?.(this.catalogAllLines || []);
    this.renderLandingFilterTabs();
    this.renderPickerFilterTabs();
    this.loadNetworkRailRoutes();
  }

  /**
   * Draws the train lines' paths on the network map, once per page: they
   * only change when a timetable is re-imported. An empty answer (timetables
   * still loading at server start) is tried again on the next catalog.
   */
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
  renderLandingFilterTabs() {
    const dock = document.getElementById('landing-filter-tabs');
    if (!dock) return;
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
    dock.innerHTML = `<div class="landing-op-row">${items.map(pill).join('')}</div>${subDock}`;
  }

  /** The line picker's filter dock, built like the landing one. */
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

  renderLandingLines() {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);

    const container = document.getElementById('landing-lines-container');
    if (!container) return;

    const fold = (s) => String(s || '').normalize('NFD').replace(/[\u0300-\u036f]/g, '').toLowerCase();
    const q = fold((this.landingSearch || '').trim());
    const qCompact = q.replace(/[^a-z0-9]/g, '');

    // NOTE: the L1…L8 filter tabs deliberately do NOT narrow this list. They
    // drive the network map (applyLandingFilterToNetworkMap); the card grid is
    // the full catalogue: Mataró's lines and every train line the line view
    // can open (pickerLines), grouped by operator.
    const filterFn = (l) => {
      if (!q) return true;
      const code = fold(l.code || String(l.id));
      const codeCompact = code.replace(/[^a-z0-9]/g, '');
      const name = fold(l.name);
      const agency = fold(l.agency);
      return code.includes(q) || (qCompact && codeCompact.includes(qCompact)) || name.includes(q) || agency.includes(q) || ('linia ' + code).includes(q);
    };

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
                <button type="button" class="landing-line-card landing-stop-card" data-stop-id="${this.esc(s.stopId || s.code)}" data-stop-name="${this.esc(s.stopName || s.name)}" data-line-id="${this.esc(s.lineId || '1')}" data-lat="${this.esc(s.lat || '')}" data-lon="${this.esc(s.lon || '')}" title="${this.esc(t('landing.seeArrivals', { stop: s.stopName || s.name }))}">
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
      const code = liveMeta.code || fav.code || fav.id;
      const name = liveMeta.name || fav.name || code;
      const agency = liveMeta.agency || fav.agency || '';
      const sub = liveMeta.mode || (liveMeta.directions ? t('common.directions', { n: liveMeta.directions.length }) : '');
      return `
        <div class="landing-line-card landing-fav-line-card" data-line-id="${this.esc(fav.id)}">
          <button type="button" class="landing-line-card-main" data-line-id="${this.esc(fav.id)}" title="${this.esc(t('landing.followLine', { code }))}">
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

  renderLandingFavorites() {
    const section = document.getElementById('landing-favorites-section');
    const grid = document.getElementById('landing-favorites-grid');
    const badge = document.getElementById('fav-stops-count-badge');
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    if (!section || !grid) return;

    if (!this.favoriteStops || this.favoriteStops.length === 0) {
      section.style.display = 'none';
      return;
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

    for (const stop of this.favoriteStops) {
      this.fetchAndRenderFavArrivals(stop.id);
    }
  }

  async fetchAndRenderFavArrivals(stopId) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const el = document.getElementById(`fav-arrivals-${stopId}`);
    if (!el) return;

    try {
      const res = await fetch(`/api/mataro/stop/${stopId}/departures`).then(r => (r.ok ? r.json() : null));
      const deps = res?.data?.departures || [];

      if (!document.getElementById(`fav-arrivals-${stopId}`)) return;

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
    } catch {
      if (document.getElementById(`fav-arrivals-${stopId}`)) {
        el.innerHTML = `<div style="font-size:0.75rem; color:var(--text-muted);">${this.esc(t('fav.fallback'))}</div>`;
      }
    }
  }

  handleNearbyStopsRequest(...args) { return window.TransitStopFeatures.handleNearbyStopsRequest.apply(this, args); }

  openZonePicker(...args) { return window.TransitStopFeatures.openZonePicker.apply(this, args); }

  closeZonePicker(...args) { return window.TransitStopFeatures.closeZonePicker.apply(this, args); }

  loadNearbyStops(...args) { return window.TransitStopFeatures.loadNearbyStops.apply(this, args); }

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
    if (typeof window !== 'undefined' && window.TransitUtils && typeof window.TransitUtils.esc === 'function') {
      return window.TransitUtils.esc(value);
    }
    if (value === null || value === undefined) return '';
    return String(value)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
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
        fallbackFocus: opts.fallbackFocus
      });
      return;
    }
    backdrop.classList.add('active');
    const target = focusEl || backdrop.querySelector('.modal-close-btn, [tabindex], button, input, a');
    if (target && typeof target.focus === 'function') {
      requestAnimationFrame(() => target.focus());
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

  rtSourceKey(key) {
    return window.TransitUtils?.isRailLineId?.(this.activeLineId) ? `${key}Rail` : key;
  }

  // ==========================================
  // 8. LINE EXPLORER MODAL & GLOBAL SEARCH
  // ==========================================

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
    const lat = parseFloat(item.getAttribute('data-lat'));
    const lon = parseFloat(item.getAttribute('data-lon'));

    this.switchLine(lineId);
    if (stopId) {
      this.setTargetStop(stopId);
      if (lat && lon) {
        this.mapController.focusTargetStop(lat, lon);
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
        <div class="search-result-item stop-item" data-type="stop" data-line-id="${this.esc(r.lineId)}" data-stop-id="${this.esc(r.stopId)}" data-name="${this.esc(r.stopName || '')}" data-lat="${this.esc(r.lat || '')}" data-lon="${this.esc(r.lon || '')}">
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

    // Telemetry toggle is wired lazily by appLineView._initLineViewControls().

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
          const lat = parseFloat(busChip.getAttribute('data-lat'));
          const lon = parseFloat(busChip.getAttribute('data-lon'));
          if (lat && lon && !isNaN(lat) && !isNaN(lon)) {
            this.focusBusOnMap(vId, { lat, lon });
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
    const handleRouteNav = async () => {
      this.parseUrlHash();
      if (this.activeLineId) {
        const loaded = await this.ensureLineViewLoaded();
        if (!loaded || !this.activeLineId) return;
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

    // Lazy modal & feature triggers (scripts + CSS load on first interaction)
    document.getElementById('open-line-picker-btn')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.openLinePicker();
    });
    document.getElementById('line-selector-current-info')?.addEventListener('click', (e) => {
      if (e.target.closest('a')) return;
      e.preventDefault();
      this.openLinePicker();
    });
    document.addEventListener('keydown', (e) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        this.openLinePicker();
      }
    });
    document.getElementById('btn-open-incidents')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.openDisruptionsModal('');
    });
    [document.getElementById('btn-header-planner'), document.getElementById('btn-hero-planner')].forEach(b => {
      if (b && b.tagName !== 'A') {
        b.addEventListener('click', (e) => {
          e.preventDefault();
          this.openInlinePlannerModal();
        });
      }
    });
    document.getElementById('btn-itinerary-back-to-planner')?.addEventListener('click', () => {
      this.openInlinePlannerModal();
    });

    this.setupGlobalSearch();
  }

  // ==========================================
  // DISRUPTIONS & SERVICE ALERTS MODAL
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
      if (this.mapController) {
        this.mapController.stepBusAnimation(nowSec);
      }
      if (networkLive()) {
        // Same inherited glider maths the single-line map uses; it walks this
        // map's own busMarkersMap, where each entry carries its own line's
        // polyline in `targetPolyline`.
        this.networkMap.stepBusAnimation(nowSec);
      }
      this.animFrameId = requestAnimationFrame(step);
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

  async ensureNetworkMap() {
    if (this.networkMap) {
      this.startNetworkMapTimer?.();
      this.startAnimationLoop();
      return this.networkMap;
    }
    const container = document.getElementById('network-map-container');
    if (!container) return null;

    if ((typeof window.NetworkMap !== 'function' || !this._networkMapControllerLoaded) && window.TransitAssets) {
      await window.TransitAssets.ensureNetworkMap();
    }
    if (this.networkMap) {
      this.startNetworkMapTimer?.();
      this.startAnimationLoop();
      return this.networkMap;
    }
    if (!this.networkMapInView || this.activeLineId) return null;
    if (typeof window.NetworkMap !== 'function') return null;

    this.networkMap = new window.NetworkMap('network-map-container');
    this.setupNetworkMapFullscreen?.();
    // Colours come from the same catalog the single-line map and the landing
    // line cards use, so a line can never be one colour here and another there.
    this.networkMap.setLineCatalog(this.availableLines || []);
    this.networkMap.setOperatorNames(this.catalogOperators());
    this.networkMap.setTrainCatalog(this.catalogAllLines || []);
    this.networkMapUserFilter = this.readNetworkMapFilter?.();
    if (this.networkMapUserFilter) this.networkMap.setUserFilter(this.networkMapUserFilter);
    this.loadNetworkRailRoutes?.();
    // Honour a filter the visitor picked before scrolling the map into view.
    this.networkMap.setLineFilter(this.landingFilter || 'all');
    if (this.currentTheme) this.networkMap.setTheme(this.currentTheme);
    this.renderNetworkTrainToggle?.();

    // Panning or zooming changes the area the trains are fetched for.
    this.networkTrainsSeq = this.networkTrainsSeq || 0;
    this.networkMap.map?.on('moveend', () => {
      clearTimeout(this._networkTrainsTimer);
      this._networkTrainsTimer = setTimeout(() => this.refreshNetworkTrains?.(), 400);
    });
    this.refreshNetworkMap?.(true);
    this.startNetworkMapTimer?.();
    this.startAnimationLoop();
    return this.networkMap;
  }

  // Safe no-op fallbacks before appNetworkMap.js is loaded (overridden on load)
  loadNetworkRailRoutes() {}
  applyLandingFilterToNetworkMap() {}
  stopNetworkMapTimer() {
    if (this.networkMapTimer) {
      clearInterval(this.networkMapTimer);
      this.networkMapTimer = null;
    }
  }
  pauseNetworkMap() { this.stopNetworkMapTimer(); }
  resumeNetworkMap() {
    if (this.networkMapInView && !this.activeLineId) {
      this.ensureNetworkMap();
    }
  }

  // ==========================================
  // ON-DEMAND FEATURE MODULE LOADERS
  // ==========================================

  async ensureLineMap() {
    if (this.mapController) return this.mapController;
    if (typeof TransitMap !== 'function' && window.TransitAssets) {
      await window.TransitAssets.ensureLineMap();
    }
    if (typeof TransitMap === 'function' && !this.mapController) {
      this.mapController = new TransitMap('map-container');
      this.mapController.setTheme(this.currentTheme);
    }
    return this.mapController;
  }

  async ensureLineViewLoaded() {
    if (!this._lineViewModuleLoaded && window.TransitAssets) {
      await window.TransitAssets.ensureLineView();
    }
    if (this._lineViewModuleLoaded && !this._lineViewInitialized) {
      this._lineViewInitialized = true;
      this._initLineViewControls?.();
    }
    await this.ensureLineMap();
    return Boolean(this._lineViewModuleLoaded);
  }

  async switchLine(lineId, direction = null) {
    const ok = await this.ensureLineViewLoaded();
    if (!ok || !this._lineViewModuleLoaded) return;
    return this.switchLine(lineId, direction);
  }

  async refreshAllData(shouldFitBounds = false) {
    if (!this.activeLineId) return;
    const ok = await this.ensureLineViewLoaded();
    if (!ok || !this._lineViewModuleLoaded) return;
    return this.refreshAllData(shouldFitBounds);
  }

  async inspectStop(stopId, stopName, stopSeq = null, dirId = null) {
    if (!this._stopModalModuleLoaded && window.TransitAssets) {
      await window.TransitAssets.ensureStopModal();
    }
    if (!this._stopModalModuleLoaded) return;
    return this.inspectStop(stopId, stopName, stopSeq, dirId);
  }

  closeStopModal() {
    this._closeModalBackdrop(document.getElementById('stop-modal-backdrop'));
  }

  async openLinePicker() {
    if (!this._linePickerModuleLoaded && window.TransitAssets) {
      await window.TransitAssets.ensureLinePicker();
    }
    if (!this._linePickerModuleLoaded) return;
    if (!this._linePickerInitialized) {
      this._linePickerInitialized = true;
      this.setupLinePicker?.();
    }
    return this.openLinePicker();
  }

  renderPickerFilterTabs() {}
  renderLinePickerHeader() {}
  renderLinePicker() {}

  async openDisruptionsModal(filterQuery = '') {
    if (!this._disruptionsModuleLoaded && window.TransitAssets) {
      await window.TransitAssets.ensureDisruptionsModal();
    }
    if (!this._disruptionsModuleLoaded) return;
    if (!this._disruptionsInitialized) {
      this._disruptionsInitialized = true;
      this.setupDisruptionsModal?.();
    }
    return this.openDisruptionsModal(filterQuery);
  }

  async openInlinePlannerModal() {
    if (!this._plannerModuleLoaded && window.TransitAssets) {
      await window.TransitAssets.ensureInlinePlanner();
    }
    if (!this._plannerModuleLoaded) return;
    if (!this._plannerInitialized) {
      this._plannerInitialized = true;
      this.setupPlannerEvents?.();
    }
    const modal = document.getElementById('planner-modal-backdrop');
    const originInput = document.getElementById('planner-origin-input');
    this._openModalBackdrop(modal, originInput);
  }

  /**
   * The homepage map's full-screen button: the Fullscreen API on the map frame
   * (map and legend), or, where an element cannot go full screen (iPhone
   * Safari) or the request is refused, a fixed overlay over the viewport
   * (.is-pseudo-fullscreen). Esc leaves either. Leaflet is told the size
   * changed after every switch.
   */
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
    this.updateActiveBusesCount(merged.length, lineData);
  }

  startFleetPolling() {
    if (this.fleetPollTimer || !this.activeLineId) return;
    this.fleetPollTimer = setInterval(() => {
      if (!this.isTabVisible) return;
      this.refreshAllData(false);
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
            for (const stop of this.favoriteStops) {
              this.fetchAndRenderFavArrivals(stop.id);
            }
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
        this.refreshAllData(false);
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


}

// Instantiate global application
window.addEventListener('DOMContentLoaded', () => {
  window.transitApp = new TransitApp();
  // Provenance only; never blocks or fails the map.
  window.TransitUtils?.showSeasonPill();
});
