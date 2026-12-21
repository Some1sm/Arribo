/* global TransitApp, NETWORK_MAP_FILTER_SEARCH_DEBOUNCE_MS */
(() => {
  'use strict';

  function resolveNetworkMapFilterElements(modesArg, opsArg, linesArg, modesSecArg, opsSecArg, linesSecArg, emptyArg, searchArg) {
    const modesEl = modesArg || document.getElementById('network-map-filter-modes');
    const opsEl = opsArg || document.getElementById('network-map-filter-ops');
    const linesEl = linesArg || document.getElementById('network-map-filter-lines');
    const modesSec = modesSecArg || document.getElementById('network-map-filter-modes-section');
    const opsSec = opsSecArg || document.getElementById('network-map-filter-ops-section');
    const linesSec = linesSecArg || document.getElementById('network-map-filter-lines-section');
    const emptyEl = emptyArg || document.getElementById('network-map-filter-empty');
    const searchInput = searchArg || document.getElementById('network-map-filter-search');
    if (!modesEl || !opsEl || !linesEl) return null;
    return { modesEl, opsEl, linesEl, modesSec, opsSec, linesSec, emptyEl, searchInput };
  }

  Object.assign(TransitApp.prototype, {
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

  _fetchNetworkFeedDeduped(url, inflightKey, seq) {
    if (this[inflightKey] && this[inflightKey].url === url) {
      this[inflightKey].seq = Math.max(this[inflightKey].seq, seq);
      return this[inflightKey].promise;
    }
    const reqKey = `${inflightKey}Req`;
    this[reqKey] = this[reqKey] || this._createRequest();
    const req = { url, seq, promise: this[reqKey].json(url).catch(err => (typeof err?.status === 'number' ? null : undefined)) };
    req.promise.finally(() => {
      if (this[inflightKey] === req) this[inflightKey] = null;
    });
    this[inflightKey] = req;
    return req.promise;
  },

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
  },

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
        // Initial reveal: fetch batched Mataró bus geometry and vehicles in parallel.
        this._networkInitialReq = this._networkInitialReq || this._createRequest();
        const settled = await this._networkInitialReq.allSettled(['/api/network/bus-routes?enc=1', '/api/network/vehicles'])
          .catch(err => (err?.name === 'AbortError' ? null : []));
        if (settled === null) return;
        const pickLines = (r) => (r?.status === 'fulfilled' && Array.isArray(r.value?.lines) ? r.value.lines.filter(matchesCatalog) : []);
        const [busRoutes, vehicleLines] = [pickLines(settled[0]), pickLines(settled[1])];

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
        if (!this._networkVehiclesReq) this._networkVehiclesReq = this._createRequest();
        const vehicleLines = await this._networkVehiclesReq.json('/api/network/vehicles')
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
      if (!this.activeLineId && this.favoriteLines?.length > 0) this.renderLandingFavoriteLines?.();
    } finally {
      this._isRefreshingNetwork = false;
    }
  },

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
      ? ` · ${window.TransitUtils.t(trains.total === 1 ? 'netMap.trainOne' : 'netMap.trainMany', { n: trains.total })}${trains.inView ? window.TransitUtils.t('netMap.inView') : ''}${trains.stale > 0 ? window.TransitUtils.t('netMap.staleCount', { n: trains.stale }) : ''}`
      : '';
    const fullEl = document.getElementById('network-map-fleet-full');
    const compact = document.getElementById('network-map-fleet-compact');
    const pill = document.getElementById('network-map-fleet-pill');
    if (total === 0) {
      const full = `${scope}${window.TransitUtils.t('netMap.noBusesNow')}${trainText}`;
      badge.textContent = full;
      if (fullEl) fullEl.textContent = full;
      if (compact) compact.textContent = `${scope}${window.TransitUtils.t('netMap.noBusesNow')}`;
      if (pill && typeof pill.removeAttribute === 'function') pill.removeAttribute('aria-label');
      return;
    }
    const langCode = window.ArriboI18n?.lang || 'ca';
    const loc = langCode === 'en' ? 'en-GB' : (langCode === 'es' ? 'es-ES' : 'ca-ES');
    const fmt = (n) => Number(n || 0).toLocaleString(loc);
    const busText = estimated > 0
      ? window.TransitUtils.t('netMap.busesSplit', { total: fmt(total), live: fmt(live), estimated: fmt(estimated) })
      : window.TransitUtils.t('netMap.busesLive', { total: fmt(total), live: fmt(live) });
    const full = scope + busText + trainText;
    badge.textContent = full;
    if (fullEl) fullEl.textContent = full;
    if (compact) {
      const shortBus = String(busText).split(/\s*[·•]\s*/)[0].trim();
      compact.textContent = scope + shortBus;
    }
    if (pill && typeof pill.removeAttribute === 'function') pill.removeAttribute('aria-label');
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

  renderNetworkTrainToggle() {
    const map = this.networkMap;
    this.renderNetworkMapFilter();
    const busBtn = document.getElementById('network-map-bus-routes-toggle');
    const helpBtn = document.getElementById('network-map-bus-routes-help');
    if (busBtn && map) {
      const shown = Boolean(map.allBusRoutesShown);
      busBtn.setAttribute('aria-pressed', String(shown));
      busBtn.classList.toggle('active', shown);
      busBtn.textContent = shown ? window.TransitUtils.t('netMap.hideBusRoutes') : window.TransitUtils.t('netMap.showBusRoutes');
      if (!busBtn.dataset.bound) {
        busBtn.dataset.bound = '1';
        busBtn.addEventListener('click', () => {
          this.networkMap.setAllBusRoutesShown(!this.networkMap.allBusRoutesShown);
          this.renderNetworkTrainToggle();
        });
      }
    }
    if (helpBtn) {
      const tip = window.TransitUtils.t('netMap.busRoutesHelp');
      helpBtn.removeAttribute('title');
      helpBtn.setAttribute('aria-label', tip);
      window.TransitUtils?.bindAccessibleTooltip?.(helpBtn, document.getElementById('network-map-bus-routes-tooltip'), 'network-map-bus-routes-help', tip);
    }
  },

  _cancelNetworkMapFilterSearchTimer() {
    if (this._networkMapFilterSearchTimer) {
      clearTimeout(this._networkMapFilterSearchTimer);
      this._networkMapFilterSearchTimer = null;
    }
  },

  _scheduleNetworkMapFilterSearch() {
    this._cancelNetworkMapFilterSearchTimer();
    this._networkMapFilterSearchTimer = setTimeout(() => {
      this._networkMapFilterSearchTimer = null;
      const menu = document.getElementById('network-map-filter-menu');
      if (menu && menu.hidden) return;
      this.renderNetworkMapFilterBody();
    }, NETWORK_MAP_FILTER_SEARCH_DEBOUNCE_MS);
  },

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
  },

  syncNetworkMapFilterCheckboxes(stateArg, modesArg, opsArg, linesArg, modesSecArg, opsSecArg, linesSecArg, emptyArg, searchArg) {
    const els = resolveNetworkMapFilterElements(modesArg, opsArg, linesArg, modesSecArg, opsSecArg, linesSecArg, emptyArg, searchArg);
    if (!els) return false;
    const { modesEl, opsEl, linesEl, modesSec, opsSec, linesSec, emptyEl, searchInput } = els;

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

    const lineInputs = Array.from(linesEl.querySelectorAll?.('input[data-filter-kind="line"]') || []);
    const focusedLineIndex = lineInputs.indexOf(document.activeElement);
    const mutateLines = () => {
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
    };
    const lineFallbackTarget = () => {
      const remaining = Array.from(linesEl.querySelectorAll?.('input[data-filter-kind="line"]') || []);
      if (remaining.length > 0) {
        const idx = focusedLineIndex >= 0 ? Math.min(focusedLineIndex, remaining.length - 1) : 0;
        return remaining[idx];
      }
      return searchInput || document.getElementById('network-map-filter-search');
    };
    const mfm = window.TransitUtils?.ModalFocusManager;
    if (typeof mfm?.preserveFocus === 'function') {
      mfm.preserveFocus(linesEl, mutateLines, lineFallbackTarget);
    } else {
      mutateLines();
    }

    if (emptyEl && modesSec && opsSec && linesSec) {
      emptyEl.hidden = !(modesSec.hidden && opsSec.hidden && linesSec.hidden);
    }
    this.syncNetworkMapFilterOpsToggleAll(state, searchInput);
    return true;
  },

  syncNetworkMapFilterOpsToggleAll(state, searchInput) {
    const toggleBtn = document.getElementById('network-map-filter-ops-toggle-all');
    if (!toggleBtn) return;
    const q = String(searchInput?.value || '').trim().toLowerCase();
    const catalog = this.getNetworkMapFilterCatalog();
    const opsList = q ? catalog.ops.filter(o => o.nameLower.includes(q) || o.idLower.includes(q)) : catalog.ops;
    const allSelected = opsList.length > 0 && opsList.every(o => !state.hiddenOps.has(o.id));
    toggleBtn.dataset.action = allSelected ? 'deselect' : 'select';
    toggleBtn.textContent = allSelected
      ? window.TransitUtils.t('netMap.deselectAll', null, 'Desmarca-ho tot')
      : window.TransitUtils.t('netMap.selectAll', null, 'Seleccionar-ho tot');
  },

  renderNetworkMapFilter() {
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
      const opsToggleAllBtn = document.getElementById('network-map-filter-ops-toggle-all');
      opsToggleAllBtn?.addEventListener('click', () => {
        const currentState = this.networkMapUserFilter || state;
        const q = String(searchInput?.value || '').trim().toLowerCase();
        const catalog = this.getNetworkMapFilterCatalog();
        const opsList = q ? catalog.ops.filter(o => o.nameLower.includes(q) || o.idLower.includes(q)) : catalog.ops;
        const allSelected = opsList.length > 0 && opsList.every(o => !currentState.hiddenOps.has(o.id));
        for (const op of opsList) {
          if (allSelected) currentState.hiddenOps.add(op.id);
          else currentState.hiddenOps.delete(op.id);
        }
        this.saveNetworkMapFilter(currentState);
        this.networkMap?.setUserFilter?.(currentState);
        this.updateNetworkMapBadge();
        this.updateNetworkMapFilterHeader(currentState, btn, countEl, resetBtn);
        if (!this.syncNetworkMapFilterCheckboxes(currentState, modesEl, opsEl, linesEl, modesSec, opsSec, linesSec, emptyEl, searchInput)) {
          this.renderNetworkMapFilterBody(undefined, modesEl, opsEl, linesEl, modesSec, opsSec, linesSec, emptyEl, searchInput);
        }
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
        this.renderNetworkMapFilterBody(window.TransitUtils.t, modesEl, opsEl, linesEl, modesSec, opsSec, linesSec, emptyEl, searchInput);
      }
    } else if (!modesEl.hasChildNodes()) {
      this.renderNetworkMapFilterBody(window.TransitUtils.t, modesEl, opsEl, linesEl, modesSec, opsSec, linesSec, emptyEl, searchInput);
    }
  },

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
  },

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
  },

  renderNetworkMapFilterBody(tArg, modesArg, opsArg, linesArg, modesSecArg, opsSecArg, linesSecArg, emptyArg, searchArg) {
    this._cancelNetworkMapFilterSearchTimer();
    const tr = typeof tArg === 'function' ? tArg : window.TransitUtils.t;
    const els = resolveNetworkMapFilterElements(modesArg, opsArg, linesArg, modesSecArg, opsSecArg, linesSecArg, emptyArg, searchArg);
    if (!els) return;
    const { modesEl, opsEl, linesEl, modesSec, opsSec, linesSec, emptyEl, searchInput } = els;

    const state = this.networkMapUserFilter || this.readNetworkMapFilter();
    const q = String(searchInput?.value || '').trim().toLowerCase();
    const catalog = this.getNetworkMapFilterCatalog();

    const modeDefs = [
      { id: 'bus', label: tr('netMap.modeBus', null, 'Bus') },
      { id: 'rail', label: tr('netMap.modeRail', null, 'Tren') },
      { id: 'metro', label: tr('netMap.modeMetro', null, 'Metro') },
      { id: 'tram', label: tr('netMap.modeTram', null, 'Tramvia') }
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
    this.syncNetworkMapFilterOpsToggleAll(state, searchInput);
  }
  });
})();
