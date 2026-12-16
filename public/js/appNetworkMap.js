// Arribo! — All-lines Catalonia network map controller (lazy-loaded)
(function () {
  'use strict';
  if (typeof TransitApp === 'undefined') return;

  Object.assign(TransitApp.prototype, {
  _networkMapControllerLoaded: true,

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
  },


  setupNetworkMapFullscreen() {
    const btn = document.getElementById('network-map-fullscreen');
    const frame = btn?.closest('.network-map-frame');
    if (!btn || !frame || btn.dataset.ready) return;
    btn.dataset.ready = '1';
    const t = (k) => (window.ArriboI18n ? window.ArriboI18n.t(k) : k);
    const native = typeof frame.requestFullscreen === 'function' && document.fullscreenEnabled !== false;
    const isOn = () => document.fullscreenElement === frame || frame.classList.contains('is-pseudo-fullscreen');
    const sync = () => {
      const on = isOn();
      const key = on ? 'netMap.exitFullscreen' : 'netMap.fullscreen';
      btn.setAttribute('aria-pressed', String(on));
      // The i18n pass re-reads these keys when the language changes.
      btn.dataset.i18nTitle = key;
      btn.dataset.i18nAriaLabel = key;
      btn.title = t(key);
      btn.setAttribute('aria-label', t(key));
      document.body.classList.toggle('network-map-fullscreen-open', frame.classList.contains('is-pseudo-fullscreen'));
      requestAnimationFrame(() => this.networkMap?.map?.invalidateSize());
    };
    const leavePseudo = () => frame.classList.remove('is-pseudo-fullscreen');
    btn.addEventListener('click', async () => {
      if (isOn()) {
        if (document.fullscreenElement === frame) {
          try { await document.exitFullscreen(); } catch { /* already left */ }
        }
        leavePseudo();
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
      if (e.key === 'Escape' && frame.classList.contains('is-pseudo-fullscreen')) {
        leavePseudo();
        sync();
      }
    });
    sync();
  },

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
  },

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
  },

  /** Refetches viewport-scoped trains and regional/metropolitan buses after the map moved. */
  async refreshNetworkTrains() {
    const map = this.networkMap;
    if (!map || !this.isTabVisible) return;
    const seq = ++this.networkTrainsSeq;
    const fetchDeduped = (url, inflightKey) => {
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
    };
    const [trains, mov] = await Promise.all([
      fetchDeduped(this.networkTrainsUrl(), '_networkTrainsInflight'),
      fetchDeduped(this.networkBusesUrl(), '_networkBusesInflight'),
    ]);
    if (seq !== this.networkTrainsSeq || map !== this.networkMap) return;
    if (trains !== undefined) map.applyTrains(trains);
    if (mov !== undefined) map.applyMoventis(mov);
    this.renderNetworkTrainToggle();
    this.updateNetworkMapBadge();
  },

  async refreshNetworkMap(loadGeometry = false) {
    if (!this.networkMap || !this.isTabVisible) return;
    if (this._isRefreshingNetwork) return;
    this._isRefreshingNetwork = true;

    const seq = ++this.networkMapSeq;
    const map = this.networkMap;
    // Every catalog line (its id is what /api/line/:id resolves), not a fixed L1-L8 list.
    const lines = (this.availableLines || [])
      .map(l => String(l.id ?? ''))
      .filter((v, i, a) => v && a.indexOf(v) === i);

    // Rodalies / FGC trains, fetched alongside the bus lines. A failure only
    // leaves the train layer as it was; it never blocks the buses. Reuses an
    // in-flight request (if any) so overlapping refreshes fetch each URL once.
    const trainSeq = ++this.networkTrainsSeq;
    const trainUrl = this.networkTrainsUrl();
    if (this._networkTrainsInflight && this._networkTrainsInflight.url === trainUrl) {
      this._networkTrainsInflight.seq = Math.max(this._networkTrainsInflight.seq, trainSeq);
    } else {
      const req = {
        url: trainUrl,
        seq: trainSeq,
        promise: fetch(trainUrl).then(r => (r.ok ? r.json() : null)).catch(() => undefined),
      };
      req.promise.finally(() => {
        if (this._networkTrainsInflight === req) this._networkTrainsInflight = null;
      });
      this._networkTrainsInflight = req;
    }
    const trainsReq = this._networkTrainsInflight.promise;
    // Regional & metropolitan buses (Moventis + AMB Barcelona/Badalona + Sagalés).
    const busUrl = this.networkBusesUrl();
    if (this._networkBusesInflight && this._networkBusesInflight.url === busUrl) {
      this._networkBusesInflight.seq = Math.max(this._networkBusesInflight.seq, trainSeq);
    } else {
      const req = {
        url: busUrl,
        seq: trainSeq,
        promise: fetch(busUrl).then(r => (r.ok ? r.json() : null)).catch(() => undefined),
      };
      req.promise.finally(() => {
        if (this._networkBusesInflight === req) this._networkBusesInflight = null;
      });
      this._networkBusesInflight = req;
    }
    const movReq = this._networkBusesInflight.promise;

    try {
      // Geometry once (full line views); after that one request for every
      // line's buses (/api/network/vehicles: same activeBuses, no geometry,
      // stops or departures). On failure the buses on the map stay as they were.
      const results = loadGeometry
        ? await Promise.allSettled(
          lines.map(id => fetch(`/api/line/${id}?direction=both&lite=1`)
            .then(r => (r.ok ? r.json() : Promise.reject(new Error(`HTTP ${r.status}`))))
            .then(json => ({ id, data: json?.data }))
            .catch(err => ({ id, error: err }))))
        : await fetch('/api/network/vehicles')
          .then(r => (r.ok ? r.json() : Promise.reject(new Error(`HTTP ${r.status}`))))
          .then(json => (Array.isArray(json?.lines) ? json.lines : [])
            .filter(l => lines.includes(String(l.id)))
            .map(l => ({ status: 'fulfilled', value: { id: String(l.id), data: { code: l.code, activeBuses: l.activeBuses } } })))
          .catch(() => []);

      // Stale-response guard: a slow refresh must not overwrite a newer one.
      if (seq !== this.networkMapSeq || map !== this.networkMap) return;

      let anyGeometry = false;
      for (const result of results) {
        if (result.status !== 'fulfilled' || result.value?.error || !result.value?.data) continue;
        const { id, data } = result.value;
        const code = String(data.code || id).toUpperCase();
        if (loadGeometry) {
          map.loadLineGeometry(code, data);
          anyGeometry = true;
        }
        map.applyLineVehicles(code, data.activeBuses || []);
      }

      const trains = await trainsReq;
      if (seq !== this.networkMapSeq || map !== this.networkMap) return;
      // undefined = network error: keep the last trains (each says how old it is).
      // A pan refetch (refreshNetworkTrains) may have drawn a newer area meanwhile.
      if (trains !== undefined && trainSeq === this.networkTrainsSeq) map.applyTrains(trains);
      const mov = await movReq;
      if (seq !== this.networkMapSeq || map !== this.networkMap) return;
      if (mov !== undefined) map.applyMoventis(mov);
      this.renderNetworkTrainToggle();
      this.updateNetworkMapBadge();

      // Badge first, re-frame second. fitToNetwork() is cosmetic, and when it
      // threw, the badge write after it was skipped entirely — the count then
      // kept the previous line until the next sweep, long after the map had
      // already filtered.
      this.updateNetworkMapBadge();
      if (anyGeometry) map.fitToNetwork();
    } finally {
      this._isRefreshingNetwork = false;
    }
  },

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
  },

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
    if (total === 0) {
      badge.textContent = `${scope}${t('netMap.noBusesNow')}${trainText}`;
      return;
    }
    badge.textContent = scope + (estimated > 0
      ? t('netMap.busesSplit', { total, live, estimated })
      : t('netMap.busesLive', { total, live })) + trainText;
  },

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
  },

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
  },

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
      helpBtn.setAttribute('title', tip);
      helpBtn.setAttribute('aria-label', tip);
      helpBtn.setAttribute('data-tooltip', tip);
    }
  },

  renderNetworkMapFilter() {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const wrap = document.getElementById('network-map-filter-wrap');
    const btn = document.getElementById('network-map-filter-btn');
    const countEl = document.getElementById('network-map-filter-count');
    const menu = document.getElementById('network-map-filter-menu');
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
    const activeCount = state.hiddenModes.size + state.hiddenOps.size + state.onlyLines.size;
    btn.classList.toggle('active', activeCount > 0);
    if (countEl) {
      countEl.textContent = String(activeCount);
      countEl.hidden = activeCount === 0;
    }
    if (resetBtn) resetBtn.hidden = activeCount === 0;

    const closeMenu = () => {
      menu.hidden = true;
      btn.setAttribute('aria-expanded', 'false');
    };
    const openMenu = () => {
      menu.hidden = false;
      btn.setAttribute('aria-expanded', 'true');
      this.renderNetworkMapFilterBody();
      searchInput?.focus();
    };

    if (!wrap.dataset.bound) {
      wrap.dataset.bound = '1';
      btn.addEventListener('click', (e) => {
        e.stopPropagation();
        if (menu.hidden) openMenu();
        else closeMenu();
      });
      closeBtn?.addEventListener('click', closeMenu);
      resetBtn?.addEventListener('click', () => {
        state.hiddenModes.clear();
        state.hiddenOps.clear();
        state.onlyLines.clear();
        if (searchInput) searchInput.value = '';
        this.saveNetworkMapFilter(state);
        this.networkMap?.setUserFilter?.(state);
        this.updateNetworkMapBadge();
        this.renderNetworkMapFilter();
      });
      searchInput?.addEventListener('input', () => {
        this.renderNetworkMapFilterBody();
      });
      menu.addEventListener('click', (e) => e.stopPropagation());
      document.addEventListener('click', (e) => {
        if (!menu.hidden && !wrap.contains(e.target)) closeMenu();
      });
      document.addEventListener('keydown', (e) => {
        if (e.key === 'Escape' && !menu.hidden) {
          closeMenu();
          btn.focus();
        }
      });
      const handleFilterChange = (e) => {
        const input = e.target.closest('input[data-filter-kind]');
        if (!input) return;
        const kind = input.dataset.filterKind;
        const val = input.dataset.filterVal;
        if (!val) return;
        if (kind === 'mode') {
          if (input.checked) state.hiddenModes.delete(val);
          else state.hiddenModes.add(val);
        } else if (kind === 'op') {
          if (input.checked) state.hiddenOps.delete(val);
          else state.hiddenOps.add(val);
        } else if (kind === 'line') {
          if (input.checked) state.onlyLines.add(val);
          else state.onlyLines.delete(val);
        }
        this.saveNetworkMapFilter(state);
        this.networkMap?.setUserFilter?.(state);
        this.updateNetworkMapBadge();
        this.renderNetworkMapFilter();
      };
      modesEl.addEventListener('change', handleFilterChange);
      opsEl.addEventListener('change', handleFilterChange);
      linesEl.addEventListener('change', handleFilterChange);
    }

    if (!menu.hidden || !modesEl.hasChildNodes()) {
      this.renderNetworkMapFilterBody(t, modesEl, opsEl, linesEl, modesSec, opsSec, linesSec, emptyEl, searchInput);
    }
  },

  renderNetworkMapFilterBody(tArg, modesArg, opsArg, linesArg, modesSecArg, opsSecArg, linesSecArg, emptyArg, searchArg) {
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

    const opMap = new Map();
    for (const o of this.catalogOperators()) {
      if (o?.id && !opMap.has(o.id)) opMap.set(o.id, o.shortName || o.name || o.id);
    }
    for (const l of [...(this.availableLines || []), ...(this.catalogAllLines || [])]) {
      const id = String(l?.agencyId || 'mataro');
      if (!opMap.has(id)) opMap.set(id, String(l?.agency || id));
    }
    const opsList = Array.from(opMap.entries())
      .map(([id, name]) => ({ id, name }))
      .filter(o => !q || o.name.toLowerCase().includes(q) || o.id.toLowerCase().includes(q));
    opsSec.hidden = opsList.length === 0;
    opsEl.innerHTML = opsList.map(o => {
      const checked = !state.hiddenOps.has(o.id);
      return `<label class="network-map-filter-row">` +
        `<input type="checkbox" data-filter-kind="op" data-filter-val="${this.esc(o.id)}"${checked ? ' checked' : ''}>` +
        `<span class="network-map-filter-row-name">${this.esc(o.name)}</span></label>`;
    }).join('');

    const allLines = [];
    const seenKeys = new Set();
    for (const l of [...(this.availableLines || []), ...(this.catalogAllLines || [])]) {
      if (!l) continue;
      const agencyId = String(l.agencyId || 'mataro');
      const code = String(l.code || (l.id ? `L${l.id}` : '')).trim();
      if (!code) continue;
      const key = l.lineRef ? String(l.lineRef) : `${agencyId}:${code.toUpperCase()}`;
      if (seenKeys.has(key)) continue;
      seenKeys.add(key);
      allLines.push({
        key,
        code,
        name: String(l.name || ''),
        agency: String(l.agency || opMap.get(agencyId) || agencyId)
      });
    }
    const showLines = Boolean(q) || state.onlyLines.size > 0;
    const matchedLines = showLines
      ? allLines.filter(l => {
          if (state.onlyLines.has(l.key)) return true;
          if (!q) return false;
          return l.code.toLowerCase().includes(q) ||
            l.name.toLowerCase().includes(q) ||
            l.agency.toLowerCase().includes(q) ||
            l.key.toLowerCase().includes(q);
        })
      : [];
    matchedLines.sort((a, b) => {
      const aSel = state.onlyLines.has(a.key) ? 0 : 1;
      const bSel = state.onlyLines.has(b.key) ? 0 : 1;
      if (aSel !== bSel) return aSel - bSel;
      return a.code.localeCompare(b.code, undefined, { numeric: true });
    });
    const visibleLines = matchedLines.slice(0, 30);
    linesSec.hidden = !showLines || visibleLines.length === 0;
    linesEl.innerHTML = visibleLines.map(l => {
      const checked = state.onlyLines.has(l.key);
      return `<label class="network-map-filter-row">` +
        `<input type="checkbox" data-filter-kind="line" data-filter-val="${this.esc(l.key)}"${checked ? ' checked' : ''}>` +
        `<span class="network-map-filter-line-code">${this.esc(l.code)}</span>` +
        `<span class="network-map-filter-row-name">${this.esc(l.name || l.agency)}</span></label>`;
    }).join('');

    if (emptyEl) {
      emptyEl.hidden = !(modesSec.hidden && opsSec.hidden && linesSec.hidden);
    }
  },

  startNetworkMapTimer() {
    if (this.networkMapTimer) return;
    this.networkMapTimer = setInterval(() => {
      if (!this.isTabVisible || !this.networkMapInView || this.activeLineId) return;
      this.refreshNetworkMap(false);
    }, this.networkRefreshSec * 1000);
  },

  stopNetworkMapTimer() {
    if (this.networkMapTimer) {
      clearInterval(this.networkMapTimer);
      this.networkMapTimer = null;
    }
  },

  /** Called when the single-line view takes over the screen. */
  pauseNetworkMap() {
    this.stopNetworkMapTimer();
    // Bump the sequence so an in-flight refresh cannot repaint behind the view.
    this.networkMapSeq++;
    this._isRefreshingNetwork = false;
  },

  /** Called when the landing view is shown again. */
  resumeNetworkMap() {
    if (!this.networkMap || !this.networkMapInView) return;
    this.refreshNetworkMap(false);
    this.startNetworkMapTimer();
    this.startAnimationLoop();
  },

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

  });
})();
