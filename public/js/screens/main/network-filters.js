/* global TransitApp */
(() => {
  'use strict';

  const KNOWN_MODES = ['bus', 'rail', 'metro', 'tram'];

  function migrateLegacyFilterCookie(raw) {
    if (!raw || typeof raw !== 'object') return null;
    if (!Array.isArray(raw.hm) && !Array.isArray(raw.ho) && !Array.isArray(raw.ol)) return null;
    const onlyLines = Array.isArray(raw.ol) ? raw.ol.map(v => String(v || '').trim()).filter(Boolean) : [];
    if (onlyLines.length > 0) {
      const first = onlyLines[0];
      const mataroMatch = /^mataro:L?(\d+)$/i.exec(first);
      return mataroMatch ? mataroMatch[1] : first;
    }
    const hiddenModes = new Set(Array.isArray(raw.hm) ? raw.hm.map(v => String(v || '').trim()) : []);
    if (hiddenModes.size > 0) {
      const remaining = KNOWN_MODES.filter(m => !hiddenModes.has(m));
      if (remaining.length === 1) return `mode:${remaining[0]}`;
    }
    return 'all';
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
    if (typeof raw === 'string') {
      const clean = raw.trim();
      return clean || 'all';
    }
    if (raw && typeof raw === 'object') {
      if (raw.v === 2 && typeof raw.f === 'string') {
        const clean = raw.f.trim();
        return clean || 'all';
      }
      const migrated = migrateLegacyFilterCookie(raw);
      if (migrated !== null) {
        this.saveNetworkMapFilter(migrated);
        return migrated;
      }
      // Unknown/malformed object payload: clear to avoid stuck filter state.
      window.TransitCookies?.remove?.('arribo_netmap_filter');
      return 'all';
    }
    try {
      if (localStorage.getItem('arribo_network_trains') === 'off') {
        this.saveNetworkMapFilter('mode:bus');
        localStorage.removeItem('arribo_network_trains');
        return 'mode:bus';
      }
    } catch {}
    return 'all';
  },

  saveNetworkMapFilter(filter) {
    const value = String(filter || 'all').trim() || 'all';
    if (value === 'all') {
      window.TransitCookies?.remove?.('arribo_netmap_filter');
      try { localStorage.removeItem('arribo_network_trains'); } catch {}
    } else {
      window.TransitCookies?.setJSON?.('arribo_netmap_filter', { v: 2, f: value });
    }
  },

  renderNetworkTrainToggle() {
    const map = this.networkMap;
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
  }
  });
})();
