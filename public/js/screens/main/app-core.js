/* exported CANONICAL_BUS_ICON_SVG, NETWORK_MAP_FILTER_COLLATOR, NETWORK_MAP_FILTER_SEARCH_DEBOUNCE_MS */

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
    this._landingSearchReq = null; // Active TransitRequest for landing hero stop search
    this._globalSearchReq = null; // Active TransitRequest for global stop search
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

/* global TransitApp */
(() => {
  'use strict';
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
      pillsDiv.setAttribute('data-i18n-aria-label', 'line.viewModeAria');
      pillsDiv.setAttribute('aria-label', 'Mode de visualització de parades');
      pillsDiv.innerHTML = `
        <button type="button" class="btn-map-control btn-stops-view-mode ${this.stopsViewMode === 'schematic' ? 'active' : ''}" id="btn-stops-mode-schematic" data-mode="schematic" role="tab" aria-selected="${this.stopsViewMode === 'schematic'}" data-i18n-title="line.modeSchematicTitle" title="Veure termòmetre esquemàtic estil metro amb posició de busos en viu">
          <span data-i18n="line.modeSchematic">🚇 Termòmetre</span>
        </button>
        <button type="button" class="btn-map-control btn-stops-view-mode ${this.stopsViewMode === 'list' ? 'active' : ''}" id="btn-stops-mode-list" data-mode="list" role="tab" aria-selected="${this.stopsViewMode === 'list'}" data-i18n-title="line.modeListTitle" title="Veure llista detallada de parades">
          <span data-i18n="line.modeList">📋 Llista</span>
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
      window.ArriboI18n?.apply?.(pillsDiv);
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
  },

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
  },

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
  },

  toggleTheme() {
    this.setTheme(this.currentTheme === 'dark' ? 'light' : 'dark');
  },

  updateThemeButton() {
    const btn = document.getElementById('btn-theme-toggle');
    if (btn) {
      const key = this.currentTheme === 'dark' ? 'index.themeToLight' : 'index.themeToDark';
      const label = window.TransitUtils?.t ? window.TransitUtils.t(key) : key;
      if (label !== key) {
        btn.setAttribute('aria-label', label);
        btn.setAttribute('title', label);
      }
    }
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
    if (dirParam) { this.pendingDirection = String(dirParam).trim(); this.activeDirection = this.pendingDirection; }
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
  },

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
  },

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
  },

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
  },

  formatLineTitle(lineData, fallbackId) {
    const code = String(lineData?.code || lineData?.id || fallbackId || '').trim();
    const name = String(lineData?.name || '').trim();
    if (!name || (code && name.toLowerCase() === code.toLowerCase())) return code;
    if (!code || name.toLowerCase().startsWith(code.toLowerCase())) return name;
    return `${code} — ${name}`;
  },

  updateDocumentTitle(lineData) {
    const t = window.TransitUtils?.t || ((k, _v, fb) => fb || k);
    if (this.activeLineId) {
      const info = lineData || this.catalogLine?.(this.activeLineId) || null;
      const line = this.formatLineTitle(info, this.activeLineId);
      if (line) {
        const next = t('title.activeLine', { line }, `${line} | Temps real | Arribo!`);
        if (next && next !== 'title.activeLine') document.title = next;
        return;
      }
    }
    const ops = this.catalogOperators?.() || [];
    const key = ops.some(o => o.mode && o.mode !== 'bus') ? 'title.trains' : 'title.lines';
    const next = t(key, undefined, 'Arribo! | Transport públic en temps real');
    if (next && next !== key) document.title = next;
  },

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
    if (landingView) { landingView.classList.add('active'); landingView.removeAttribute('style'); }
    if (activeLineView) { activeLineView.classList.remove('active'); activeLineView.removeAttribute('style'); }
    this.exitActiveLineDesktop ? this.exitActiveLineDesktop() : document.body?.classList?.add('is-landing-view');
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
      modeBadge.textContent = window.TransitUtils?.t ? window.TransitUtils.t('dep.realtime') : 'Temps Real';
      modeBadge.className = 'header-mode-badge universal';
    }
    if (subtitle) subtitle.textContent = window.TransitUtils?.t ? window.TransitUtils.t('header.subtitleSingle') : 'Mataró Bus Urbà en directe';

    this.updateDocumentTitle?.();
    this._landingFavRefreshElapsed = 0;
    this.renderLandingHeader();
    this.renderLandingFavoriteLines();
    this.renderLandingFavorites();
    this.updateHeaderFavoritesBadge();

    this.resumeNetworkMap();
    if (typeof requestAnimationFrame === 'function') requestAnimationFrame(() => this.networkMap?.map?.invalidateSize?.());
  },

  showActiveLineView() {
    this.ensureViewModeControlsExist();
    const landingView = document.getElementById('view-landing');
    const activeLineView = document.getElementById('view-active-line');
    if (landingView) { landingView.classList.remove('active'); landingView.removeAttribute('style'); }
    if (activeLineView) { activeLineView.classList.add('active'); activeLineView.removeAttribute('style'); }
    this.enterActiveLineDesktop ? this.enterActiveLineDesktop() : document.body?.classList?.remove('is-landing-view', 'is-map-explore', 'is-map-collapsed');
    this._scrollingToLandingTop = false;
    this.closeNetworkMapFilter?.({ restoreFocus: false });
    window.TransitUtils?.OverlayCoordinator?.dismissAll?.();
    this._syncNetworkMapFullscreen?.();
    this.setLandingForegroundInert(false);
    this.syncLandingMapInert?.();
    this.updateDocumentTitle?.();

    // The landing map is now off-screen; stop its poll and drop it out of the
    // animation loop so only the single-line map is doing per-frame work.
    this.pauseNetworkMap();

    if (this.mapController) {
      this.mapController.invalidateSize();
      setTimeout(() => { this.mapController?.invalidateSize(); this.mapController?.fitRouteBounds(); }, 100);
      setTimeout(() => { this.mapController?.invalidateSize(); this.mapController?.fitRouteBounds(); }, 350);
    }
  },

  _preferredScrollBehavior() {
    return window.TransitUtils?.prefersReducedMotion?.() ? 'auto' : 'smooth';
  },

  scrollToLandingTop() {
    document.body?.classList?.remove('is-map-collapsed');
    this.syncLandingMapInert?.();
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
  },

  navigateToLanding() {
    this.activeLineId = null;
    if (window.location.hash) {
      window.history.pushState(null, '', window.location.pathname);
    }
    this.showLandingView();
    this.renderLandingLines();
    this.scrollToLandingTop();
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
      if (!this._linesSyncReq) this._linesSyncReq = this._createRequest();
      const json = await this._linesSyncReq.json('/api/lines', { timeoutMs: 4000 });
      if (json && json.success && Array.isArray(json.lines) && json.lines.length > 0) {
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
    } catch (e) {
      if (e?.name === 'AbortError') return;
      console.warn('[TransitApp] /api/lines background sync notice:', e.message);
    }
  },

  switchLine(lineId, direction = null) {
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
      const stopName = activeStop?.name || window.TransitUtils.t('stop.selected');
      const stopCode = activeStop?.code || activeStop?.id || '...';
      const activeDirObj = (lineObj?.directions || []).find(d => String(d.dirId ?? d.id) === String(this.activeDirection)) || lineObj?.directions?.[0];
      const destName = activeDirObj?.name || lineObj?.name || window.TransitUtils.t('common.destination');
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
  },

  switchDirection(dirId, opts = {}) {
    if (!dirId || dirId === this.activeDirection) return;
    const prevStop = this.getCurrentTargetStop?.() || this.currentTargetStop || null;
    if (this.activeDirection !== 'both') this._lastSingleDir = this.activeDirection;
    if (!opts.auto) this._autoPickActiveDirLine = null;
    this.activeDirection = String(dirId);
    this._cancelRailStationRequest();
    if (this.activeDirection !== 'both') {
      this._scheduleDir = this.activeDirection;
      if (this._scheduleData) { this._scheduleStopId = ''; this.loadLineSchedule ? this.loadLineSchedule() : this.renderLineSchedule(); }
    }
    this.selectedVehicleId = null;
    this.mapController?.clearVehicleTrail();
    const dirButtons = document.querySelectorAll('.btn-direction, .btn-stops-dir-tab');
    dirButtons.forEach(btn => {
      const isMatch = String(btn.getAttribute('data-dir-id') || btn.getAttribute('data-direction')) === String(dirId);
      btn.classList.toggle('active', isMatch);
      btn.classList.toggle('loading', isMatch);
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
            if (!last || String(last.id || last.mouteStopId || last.code) !== String(s.id || s.mouteStopId || s.code)) merged.push(s);
          }
        }
        this.allStops = merged.map((s, idx) => ({ ...s, seq: idx + 1 }));
      } else {
        this.allStops = cached.stops || [];
      }
      const matchedOpp = window.TransitUtils?.findOppositeStop?.(prevStop, this.allStops) || null;
      const savedStopId = this.targetStopsByLine[routeKey] || null;
      const isSavedValid = savedStopId && this.allStops.some(s => String(s.id || s.mouteStopId || s.code) === String(savedStopId));
      const activeTargetId = matchedOpp ? String(matchedOpp.id || matchedOpp.mouteStopId || matchedOpp.code)
        : (isSavedValid ? savedStopId : (this.allStops[0]?.id || this.allStops[0]?.mouteStopId || this.allStops[0]?.code || null));
      if (matchedOpp && activeTargetId) {
        this.targetStopsByLine[routeKey] = activeTargetId;
        this.targetStopsByLine[lId] = activeTargetId;
        try { localStorage.setItem('bad_amb_target_stops', JSON.stringify(this.targetStopsByLine)); } catch {}
        this.currentTargetStop = matchedOpp;
      }
      this._pendingOppositeStop = null;
      this.syncLineHash?.(lId, this.activeDirection, activeTargetId);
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
      this.mapController.renderStops(cached.stops || [], activeTargetId, (s) => this.inspectStop(s.id || s.mouteStopId, s.name), true, lineColor, coords, secondaryCoords, secondaryStops, secondaryColor, lId, this.activeDirection, cached.geometryEstimated === undefined ? null : { estimated: Boolean(cached.geometryEstimated), source: String(cached.geometrySource || '') });
      this.renderMapDirectionLegend(cached, isBoth, lineColor, secondaryColor);
    } else {
      this._pendingOppositeStop = prevStop ? { lineId: lId, dir: this.activeDirection, stop: prevStop } : null;
      this.syncLineHash?.(lId, this.activeDirection, this.targetStopsByLine[routeKey] || null);
      if (this.activeLineData) {
        const etaMins = document.getElementById('target-countdown');
        if (etaMins) etaMins.innerHTML = '<span class="loading-spinner-inline loading-spinner-inline--lg loading-spinner-inline--gap-sm"></span>';
      }
    }
    const refreshPromise = this.refreshAllData(true);
    const expectedSeq = this.activeRequestSeq;
    refreshPromise.finally(() => {
      if (this.activeRequestSeq === expectedSeq) {
        document.querySelectorAll('.btn-direction.loading, .btn-stops-dir-tab.loading').forEach(b => b.classList.remove('loading'));
      }
    });
  },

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

    legend.hidden = false;
    legend.replaceChildren();

    const labelEl = document.createElement('span');
    labelEl.className = 'map-dir-legend-label';
    labelEl.textContent = window.TransitUtils.t('map.dirLegendLabel');
    legend.appendChild(labelEl);

    const items = [
      {
        name: dirs[0]?.name || window.TransitUtils.t('app.dirN', { id: 1 }),
        color: primaryColor || 'var(--c10-primary)'
      },
      {
        name: dirs[1]?.name || window.TransitUtils.t('app.dirN', { id: 2 }),
        color: secondaryColor || 'var(--brand)'
      }
    ];

    const itemsWrap = Object.assign(document.createElement('div'), { className: 'map-dir-legend-items' });
    for (const item of items) {
      const chip = document.createElement('span');
      chip.className = 'map-dir-legend-item';
      const dot = document.createElement('span');
      dot.className = 'map-dir-legend-dot';
      dot.setAttribute('aria-hidden', 'true');
      dot.style.setProperty('--dir-dot-color', item.color);
      const text = document.createElement('span');
      text.textContent = item.name;
      chip.append(dot, text);
      itemsWrap.appendChild(chip);
    }
    legend.appendChild(itemsWrap);
  },

  getContrastColor(hex, preferredHex = null) {
    if (window.TransitUtils && typeof window.TransitUtils.contrastInk === 'function') {
      return window.TransitUtils.contrastInk(hex, preferredHex);
    }
    return '#ffffff';
  }
  });
})();

if (typeof window !== 'undefined') window.TransitApp = TransitApp;
