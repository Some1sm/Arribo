/**
 * Observatori GPS signal-loss map initialization, fetching, and filter controls.
 */
(() => {
  'use strict';

  Object.assign(globalThis.ObservatoriApp.prototype, {
    /**
     * "On perden el GPS" belongs to the punctuality report (24 h / 48 h /
     * 7 dies), not to the Termòmetre, Top Incidents or monthly tabs. It sits
     * below the delays and above the operator comparison, which hides with it.
     */
    isGpsGapSupportedAgency(agency) {
      return ['mataro', 'moventis', 'amb', 'sagales', 'renfe_rodalies', 'fgc'].includes(agency || 'mataro');
    },

    showGpsGaps(show) {
      const operators = document.getElementById('journalism-operators-container');
      if (operators) operators.style.display = show ? '' : 'none';
      const section = document.getElementById('gps-gaps-section');
      if (!section) return;
      const locked = typeof this.gpsGapScopeAgency === 'function' ? this.gpsGapScopeAgency() : null;
      const visible = Boolean(show) && (!locked || typeof this.isGpsGapSupportedAgency !== 'function' || this.isGpsGapSupportedAgency(locked));
      section.style.display = visible ? '' : 'none';
      // Leaflet measured the map while it was hidden: size it again.
      if (visible && this.gpsGapMap) this.gpsGapMap.invalidateSize({ pan: false });
    },

    /**
     * The map has no period buttons of its own: it follows the report's
     * 24 h / 48 h / 7 dies tab (1, 2 or 7 days). A change reloads it only once
     * it has been loaded; before that the first load picks the period up.
     */
    setGpsGapPeriod(hours) {
      const days = Math.min(30, Math.max(1, Math.round((Number(hours) || 24) / 24)));
      if (days === this.gpsGapDays) return;
      this.gpsGapDays = days;
      this.gpsGapVehicle = '';
      if (this._gpsGapReq) this.loadGpsGaps();
    },

    gpsGapScopeAgency() {
      try {
        const x = new URLSearchParams(window.location.search).get('xarxa') || '';
        if (x && x !== 'all') return x;
      } catch { /* ignore */ }
      return null;
    },

    syncGpsGapScope() {
      const locked = this.gpsGapScopeAgency();
      const section = document.getElementById('gps-gaps-section');
      if (locked && !this.isGpsGapSupportedAgency(locked)) {
        this.gpsGapAgency = locked;
        this.gpsGapLine = 'all';
        this.gpsGapVehicle = '';
        this.gpsGapHide = '';
        this._gpsGapReq = (this._gpsGapReq || 0) + 1; // cancel any in-flight fetch for the previous agency
        this.clearGpsGapSelection();
        this.renderGpsGaps({ agency: locked, gaps: [], cells: [], fleet: [], summary: {} });
        if (section) section.style.display = 'none';
        return;
      }
      const target = locked || (this.isGpsGapSupportedAgency(this.gpsGapAgency) ? this.gpsGapAgency : 'mataro') || 'mataro';
      const agencyChanged = this.gpsGapAgency !== target;
      this.gpsGapAgency = target;
      if (section && this.currentTab === 'journalism') {
        section.style.display = '';
        if (this.gpsGapMap) this.gpsGapMap.invalidateSize({ pan: false });
      }
      if (agencyChanged) {
        this.gpsGapLine = 'all';
        this.gpsGapVehicle = '';
        this.gpsGapHide = '';
        if (this.gpsGapAgency !== 'moventis') this.gpsGapMode = 'gps';
        this.clearGpsGapSelection();
        this.renderGpsGaps({ agency: target, gaps: [], cells: [], fleet: [], summary: {} });
      }
      if (this._gpsGapReq && (agencyChanged || !this._gpsGapData)) {
        this.loadGpsGaps();
      } else if (this._gpsGapData) {
        this.syncGpsGapControls(this._gpsGapData);
      }
    },

    initGpsGaps() {
      const section = document.getElementById('gps-gaps-section');
      if (!section) return;
      this.gpsGapDays = Math.min(30, Math.max(1, Math.round((Number(this.currentHours) || 24) / 24)));
      this.gpsGapAgency = this.gpsGapScopeAgency() || 'mataro';
      this.gpsGapMode = 'gps';
      this.gpsGapLine = 'all';
      this.gpsGapVehicle = '';
      this.gpsGapHide = '';
      this.gpsGapMin = 1;
      this.gpsGapMarkers = [];
      section.addEventListener('click', (e) => {
        const agencyBtn = e.target.closest('[data-gps-agency]');
        const modeBtn = e.target.closest('[data-gps-mode]');
        const lineBtn = e.target.closest('[data-gps-line]');
        const item = e.target.closest('[data-gps-cell]');
        const busBtn = e.target.closest('[data-gps-bus]');
        const hideBtn = e.target.closest('[data-gps-hide]');
        if (e.target.closest('[data-gps-close]')) {
          this.clearGpsGapSelection();
        } else if (e.target.closest('[data-gps-retry]')) {
          this.loadGpsGaps();
        } else if (agencyBtn) {
          const nextAgency = agencyBtn.dataset.gpsAgency || 'mataro';
          if (nextAgency !== this.gpsGapAgency) {
            this.gpsGapAgency = nextAgency;
            this.gpsGapLine = 'all';
            this.gpsGapVehicle = '';
            this.gpsGapHide = '';
            if (nextAgency !== 'moventis') this.gpsGapMode = 'gps';
            this.loadGpsGaps();
          }
        } else if (modeBtn) {
          const nextMode = modeBtn.dataset.gpsMode === 'stop' ? 'stop' : 'gps';
          if (nextMode !== this.gpsGapMode) {
            this.gpsGapMode = nextMode;
            this.gpsGapVehicle = '';
            this.loadGpsGaps();
          }
        } else if (hideBtn) {
          // The map without the buses the ranking flags, to see the places alone.
          this.gpsGapHide = hideBtn.dataset.gpsHide || '';
          this.gpsGapVehicle = '';
          section.querySelectorAll('[data-gps-hide]').forEach(b => b.classList.toggle('active', b === hideBtn));
          this.loadGpsGaps();
        } else if (e.target.closest('[data-gps-bus-clear]') || busBtn) {
          // One bus's losses on the map; the same bus again (or its chip) shows all.
          const id = busBtn ? busBtn.dataset.gpsBus : '';
          this.gpsGapVehicle = id && id !== this.gpsGapVehicle ? id : '';
          this.loadGpsGaps();
          if (this.gpsGapVehicle) document.getElementById('gps-gaps-map')?.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
        } else if (lineBtn) {
          this.gpsGapLine = lineBtn.dataset.gpsLine || 'all';
          this.gpsGapVehicle = '';
          section.querySelectorAll('[data-gps-line]').forEach(b => b.classList.toggle('active', b === lineBtn));
          this.loadGpsGaps();
        } else if (item) {
          this.focusGpsGapCell(Number(item.dataset.gpsCell));
        }
      });
      // Minimum losses at one spot: filters the loaded answer, no new request.
      // Dragging coalesces onto animation frames; letting go refits without a full redraw.
      const minInput = document.getElementById('gps-gaps-min');
      if (minInput) {
        minInput.addEventListener('input', () => {
          this.gpsGapMin = Number(minInput.value) || 1;
          if (this._gpsGapMinRaf !== null && this._gpsGapMinRaf !== undefined) {
            if (typeof cancelAnimationFrame === 'function') cancelAnimationFrame(this._gpsGapMinRaf);
            this._gpsGapMinRaf = null;
          }
          if (!this._gpsGapData) return;
          const run = () => {
            this._gpsGapMinRaf = null;
            if (this._gpsGapData) this.renderGpsGaps(this._gpsGapData, { fit: false });
          };
          this._gpsGapMinRaf = typeof requestAnimationFrame === 'function' ? requestAnimationFrame(run) : (run(), null);
        });
        minInput.addEventListener('change', () => {
          if (this._gpsGapMinRaf !== null && this._gpsGapMinRaf !== undefined) {
            if (typeof cancelAnimationFrame === 'function') cancelAnimationFrame(this._gpsGapMinRaf);
            this._gpsGapMinRaf = null;
          }
          this.gpsGapMin = Number(minInput.value) || 1;
          if (!this._gpsGapData) return;
          if (this._gpsGapAppliedMin !== this.gpsGapMin) {
            this.renderGpsGaps(this._gpsGapData, { fit: false });
          }
          if (this.gpsGapMap && this.gpsGapCells && this.gpsGapCells.length) {
            this.gpsGapMap.fitBounds(this.gpsGapCells.map(c => [c.lat, c.lon]), { padding: [30, 30], maxZoom: 16 });
          }
        });
      }
      // The map and its tiles load only once the section is about to be seen.
      if ('IntersectionObserver' in window) {
        const io = new IntersectionObserver((entries) => {
          if (entries.some(en => en.isIntersecting)) {
            io.disconnect();
            this.loadGpsGaps();
          }
        }, { rootMargin: '200px' });
        io.observe(section);
      } else {
        this.loadGpsGaps();
      }
    },

    async loadGpsGaps() {
      const reqId = (this._gpsGapReq = (this._gpsGapReq || 0) + 1);
      clearTimeout(this._gpsGapRetry);
      const summary = document.getElementById('gps-gaps-summary');
      const agency = this.gpsGapAgency || 'mataro';
      const agencyQ = agency && agency !== 'mataro' ? `&agency=${encodeURIComponent(agency)}` : '';
      const modeQ = agency === 'moventis' && this.gpsGapMode === 'stop' ? '&mode=stop' : '';
      const bus = this.gpsGapVehicle ? `&vehicle=${encodeURIComponent(this.gpsGapVehicle)}` : (this.gpsGapHide && agency === 'mataro' ? `&hide=${encodeURIComponent(this.gpsGapHide)}` : '');
      const url = `/api/analytics/gps-gaps?days=${this.gpsGapDays}&line=${encodeURIComponent(this.gpsGapLine)}${agencyQ}${modeQ}${bus}`;
      // A choice seen in the last minute (the server caches as long) is redrawn
      // without asking again: going back and forth between buses costs nothing.
      if (!this.gpsGapResponses) this.gpsGapResponses = new Map();
      const leafletReady = this.ensureLeafletLoaded();
      const seen = this.gpsGapResponses.get(url);
      if (seen && Date.now() - seen.at < 60000) {
        await leafletReady;
        if (reqId !== this._gpsGapReq) return;
        this.renderGpsGaps(seen.data);
        return;
      }
      if (summary) summary.textContent = this.t('dades.gpsLoading');
      this._gpsGapReqHandle?.cancel();
      // Quick clicks send one request, for the last choice.
      await new Promise(resolve => setTimeout(resolve, 200));
      if (reqId !== this._gpsGapReq) return;
      if (!this._gpsGapReqHandle) this._gpsGapReqHandle = new window.TransitRequest();
      let data = null;
      let retryAfter = 0;
      let unsupported = false;
      try {
        const res = await this._gpsGapReqHandle.json(url);
        data = res && res.success ? res : null;
      } catch (err) {
        if (err?.name === 'AbortError' || reqId !== this._gpsGapReq) return;
        if (err?.status === 429) retryAfter = Math.min(60, Math.max(1, Number(err.headers?.get?.('Retry-After')) || 10));
        if (err?.status === 400 || err?.status === 404) unsupported = true;
        data = null;
      }
      await leafletReady;
      if (reqId !== this._gpsGapReq) return; // a newer filter choice superseded this one
      if (data) {
        this.gpsGapResponses.set(url, { data, at: Date.now() });
        if (this.gpsGapResponses.size > 24) this.gpsGapResponses.delete(this.gpsGapResponses.keys().next().value);
        this.renderGpsGaps(data);
        return;
      }
      if (unsupported) {
        this.renderGpsGaps({ agency, gaps: [], cells: [], fleet: [], summary: {} });
        return;
      }
      // A refused or failed request keeps what is on screen (the map, the list
      // and the buses to click), says so, and tries again.
      if (!this._gpsGapShown) this.renderGpsGaps(null);
      const kept = this._gpsGapShown ? this.t('dades.gpsKeptPrev') : '';
      if (summary) {
        summary.innerHTML = retryAfter
          ? this.esc(this.t('dades.gpsRateLimited', { s: retryAfter, kept }))
          : `${this.esc(this.t('dades.gpsLoadError', { kept }))} <button type="button" class="observatori-pill-btn gps-bus-clear" data-gps-retry>${this.esc(this.t('dades.gpsRetry'))}</button>`;
      }
      if (retryAfter) {
        this._gpsGapRetry = setTimeout(() => {
          if (reqId === this._gpsGapReq) this.loadGpsGaps();
        }, retryAfter * 1000);
      }
    },

    gpsGapTileUrl() {
      return window.TransitUtils.getTileLayerUrl();
    },

    ensureLeafletLoaded() {
      if (typeof L !== 'undefined') return Promise.resolve();
      if (this._leafletPromise) return this._leafletPromise;
      if (typeof document === 'undefined' || !document.head) return Promise.resolve();
      const cssHref = 'https://unpkg.com/leaflet@1.9.4/dist/leaflet.css';
      if (!document.querySelector(`link[href="${cssHref}"]`)) {
        const link = document.createElement('link');
        link.rel = 'stylesheet';
        link.href = cssHref;
        link.integrity = 'sha256-p4NxAoJBhIIN+hmNHrzRCf9tD/miZyoHS5obTRR9BMY=';
        link.crossOrigin = '';
        document.head.appendChild(link);
      }
      this._leafletPromise = new Promise((resolve) => {
        const jsSrc = 'https://unpkg.com/leaflet@1.9.4/dist/leaflet.js';
        const existing = document.querySelector(`script[src="${jsSrc}"]`);
        if (existing) {
          existing.addEventListener('load', () => resolve(), { once: true });
          existing.addEventListener('error', () => resolve(), { once: true });
          return;
        }
        const script = document.createElement('script');
        script.src = jsSrc;
        script.integrity = 'sha256-20nQCchB9co0qIjJZRGuk2/Z9VM+kNiyxNV1lvTlZBo=';
        script.crossOrigin = '';
        script.onload = () => resolve();
        script.onerror = () => resolve();
        document.head.appendChild(script);
      });
      return this._leafletPromise;
    },

    ensureGpsGapMap() {
      if (this.gpsGapMap) return this.gpsGapMap;
      const el = document.getElementById('gps-gaps-map');
      if (!el) return null;
      if (typeof L === 'undefined') {
        this.ensureLeafletLoaded();
        return null;
      }
      const area = window.TransitUtils?.serviceArea?.();
      const map = L.map(el, { preferCanvas: true }).setView(area?.center || [41.5405, 2.4445], area?.zoom || 14);
      this.gpsGapTiles = L.tileLayer(this.gpsGapTileUrl(), {
        attribution: '&copy; <a href="https://carto.com/">CARTO</a> &copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a>',
        subdomains: 'abcd',
        maxZoom: 19
      }).addTo(map);
      this.gpsGapLayer = L.layerGroup().addTo(map);
      this.gpsGapPathLayer = L.layerGroup().addTo(map);
      this.gpsGapPathCache = new Map();
      this.gpsGapPassCache = new Map();
      // A click on the map background clears the selected hotspot.
      map.on('click', () => this.clearGpsGapSelection());
      this._gpsGapThemeObserver?.disconnect();
      this._gpsGapThemeObserver = new MutationObserver(() => {
        this._gpsGapRingCache = null;
        this.gpsGapTiles.setUrl(this.gpsGapTileUrl());
        const sel = this.gpsGapSelected;
        if (sel !== null && sel !== undefined && this.gpsGapMarkers?.[sel] && this.gpsGapCells?.[sel]) {
          this.gpsGapMarkers[sel].setStyle(this.gpsGapMarkerStyle(this.gpsGapCells[sel], true));
        }
      });
      this._gpsGapThemeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
      this.gpsGapMap = map;
      return map;
    },

    lineChip(code) {
      const ag = this.gpsGapAgency || 'mataro';
      if (ag !== 'mataro') {
        return `<span class="line-chip" data-line="${this.esc(`${ag}:${code}`)}">${this.esc(code)}</span>`;
      }
      const n = /^L([1-8])$/.exec(String(code || '').toUpperCase());
      return n
        ? `<span class="line-chip line-chip-${n[1]}">L${n[1]}</span>`
        : `<span class="line-chip">${this.esc(code)}</span>`;
    },

    isGpsGapRailAgency(agency = this.gpsGapAgency) {
      return agency === 'renfe_rodalies' || agency === 'fgc';
    },

    syncGpsGapControls(data) {
      const agency = (data && data.agency) || this.gpsGapAgency || 'mataro';
      const mode = (data && data.signalMode) || this.gpsGapMode || 'gps';
      const isRail = this.isGpsGapRailAgency(agency);
      const agencies = Array.isArray(data?.availableAgencies) ? data.availableAgencies : [];
      const locked = this.gpsGapScopeAgency();

      const agWrap = document.getElementById('gps-gaps-agency');
      if (agWrap) {
        if (!locked && agencies.length > 1) {
          agWrap.hidden = false;
          agWrap.innerHTML = agencies.map(a => `<button type="button" class="observatori-pill-btn${a.id === agency ? ' active' : ''}" data-gps-agency="${this.esc(a.id)}">${this.esc(a.name)}</button>`).join('');
        } else {
          agWrap.hidden = true;
        }
      }

      const activeAgencyMeta = agencies.find(a => a.id === agency);
      const supportsStop = Boolean(activeAgencyMeta?.supportsStopMode || agency === 'moventis');
      const modeWrap = document.getElementById('gps-gaps-mode');
      if (modeWrap) {
        modeWrap.hidden = !supportsStop;
        modeWrap.querySelectorAll('[data-gps-mode]').forEach(b => {
          b.classList.toggle('active', b.dataset.gpsMode === (supportsStop ? mode : 'gps'));
        });
      }

      const title = document.getElementById('gps-gaps-title');
      if (title) title.textContent = this.t(isRail ? 'dades.gpsTitleRail' : 'dades.gpsTitle');
      const subtitle = document.getElementById('gps-gaps-subtitle');
      if (subtitle) {
        subtitle.textContent = this.t(supportsStop && mode === 'stop' ? 'dades.gpsStopSubtitle' : (isRail ? 'dades.gpsSubtitleRail' : 'dades.gpsSubtitle'));
      }
      const legRec = document.getElementById('gps-gaps-legend-recurrent');
      if (legRec) legRec.textContent = this.t(isRail ? 'dades.gpsLegendRecurrentRail' : 'dades.gpsLegendRecurrent');
      const busTitle = document.getElementById('gps-gaps-buses-title');
      if (busTitle) busTitle.textContent = this.t(isRail ? 'dades.gpsTrainsTitle' : 'dades.gpsBusesTitle');
      const busIntro = document.getElementById('gps-gaps-buses-intro');
      if (busIntro) busIntro.textContent = this.t(isRail ? 'dades.gpsTrainsIntro' : 'dades.gpsBusesIntro');

      const hideWrap = document.getElementById('gps-gaps-hide');
      if (hideWrap) {
        hideWrap.hidden = agency !== 'mataro';
      }

      const linesWrap = document.getElementById('gps-gaps-lines');
      if (linesWrap) {
        const isMataro = agency === 'mataro';
        linesWrap.classList.toggle('is-dynamic-lines', !isMataro);
        const rawLines = isMataro
          ? ['L1', 'L2', 'L3', 'L4', 'L5', 'L6', 'L7', 'L8']
          : (Array.isArray(data?.lines) ? data.lines.slice(0, 18) : []);
        const curLine = String(this.gpsGapLine || 'all');
        const pills = [`<button type="button" class="observatori-pill-btn${curLine === 'all' ? ' active' : ''}" data-gps-line="all">${this.esc(this.t('dades.gpsAllLines'))}</button>`]
          .concat(rawLines.map(c => `<button type="button" class="observatori-pill-btn${curLine.toUpperCase() === String(c).toUpperCase() ? ' active' : ''}" data-gps-line="${this.esc(c)}">${this.esc(c)}</button>`));
        linesWrap.innerHTML = pills.join('');
      }
    },

    /**
     * A selected hotspot (its circle or its row) shows its detail beside the
     * map, never over it, and the streets its buses drove without GPS (cut
     * from each line's route by the server). A click on the map background or
     * the detail's close button clears both.
     */
    gpsGapRingColor() {
      const key = document.documentElement.getAttribute('data-theme') || '';
      if (!this._gpsGapRingCache || this._gpsGapRingCache.key !== key) {
        this._gpsGapRingCache = {
          key,
          color: getComputedStyle(document.documentElement).getPropertyValue('--text-primary').trim()
        };
      }
      return this._gpsGapRingCache.color;
    },

    gpsGapMarkerStyle(c, selected) {
      const colour = c.recurrent ? '#f43f5e' : '#f59e0b';
      if (!selected) {
        return { color: colour, weight: 2, fillColor: colour, fillOpacity: c.recurrent ? 0.5 : 0.28 };
      }
      const ring = this.gpsGapRingColor() || colour;
      return { color: ring, weight: 3, fillColor: colour, fillOpacity: 0.75 };
    }
  });
})();
