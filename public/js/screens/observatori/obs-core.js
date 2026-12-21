/* Arribo! Mataró — Observatori core controller, state, formatting, and URL/toolbar sync. */
'use strict';

class ObservatoriApp {
  constructor() {
    this.currentHours = 24;
    this.currentTab = 'journalism'; // 'journalism' | 'termometre' | 'incidents' | 'monthly'
    this.currentView = 'overview'; // 'overview' | 'rankings' | 'signal' | 'termometre' | 'incidents' | 'monthly'
    this.filterText = '';
    this.lineCode = ''; // exact line filter for Mataró's reports (?linia=), set by the line pills
    this.sorts = {
      mostDelayed: { key: 'avgDelay', asc: false },
      worstStops: { key: 'avgDelay', asc: false },
      agencies: { key: 'totalSamples', asc: false }
    };
    this.linesLimit = 15;
    this.rankingTierFilter = 'measured'; // 'measured' | 'all' (in All scope)
    this.minVisitsOnly = true;
    this.hourlyOp = 'mataro';
    this.worstStopsLimit = 10;
    this.groupByLine = false;
    this.stopFilterMode = 'bottlenecks'; // 'bottlenecks' | 'all'
    this.currentReport = null;
    this.termometreData = null;
    this.lastIncidentData = null;
    this._incidentCache = new Map();
    this._journalismCache = new Map();
    this._termometreCache = new Map();
    this._monthlyCache = new Map();
    this._defaultMonthlyKey = null;
    this._renderedJournalism = this._renderedTermometre = this._renderedMonthly = null;
    this._termometreStatus = this._incidentsStatus = this._monthlyStatus = null;
    this._currentIncidentLine = 'all';
    this._currentIncidentHours = 168;
    this._currentIncidentMode = 'top';
    this.availableLines = [];

    this.init();
  }

  esc(str) {
    return window.TransitUtils.esc(str);
  }

  sanitizeColor(c, fallback = 'var(--brand-primary)') {
    if (typeof c !== 'string') return fallback;
    const trimmed = c.trim();
    if (/^#[0-9a-f]{3,8}$/i.test(trimmed) || /^var\(--[a-z0-9-]+\)$/i.test(trimmed)) {
      return trimmed;
    }
    return fallback;
  }

  t(key, vars) {
    return window.ArriboI18n ? window.ArriboI18n.t(key, vars) : key;
  }

  lang() {
    return (window.ArriboI18n && window.ArriboI18n.lang) || 'ca';
  }

  locale() {
    const l = this.lang();
    return l === 'en' ? 'en-GB' : (l === 'es' ? 'es-ES' : 'ca-ES');
  }

  dec(x) {
    return this.lang() === 'en' ? String(x) : String(x).replace('.', ',');
  }

  formatSignedDelay(val, unit = ' min', opts = {}) {
    const o = opts || {};
    return window.TransitUtils.formatSignedDelay(val, unit, {
      ...o,
      lang: o.lang || this.lang()
    });
  }

  delayColor(val, onTimeMaxMins = 3) {
    if (val === null || val === undefined || val === '') return 'var(--text-muted)';
    const n = Number(val);
    if (!Number.isFinite(n)) return 'var(--text-muted)';
    const maxOnTime = Number.isFinite(Number(onTimeMaxMins)) ? Number(onTimeMaxMins) : 3;
    if (n < -1) return 'var(--punct-early)';
    if (n <= maxOnTime) return 'var(--accent-live)';
    return 'var(--accent-danger)';
  }

  parseEpochMs(v) {
    if (v === null || v === undefined || v === '') return null;
    if (typeof v === 'number') return Number.isFinite(v) && v > 0 ? v : null;
    const n = Number(v);
    if (Number.isFinite(n) && n > 0) return n;
    const ms = Date.parse(String(v));
    return Number.isFinite(ms) && ms > 0 ? ms : null;
  }

  _afterStop(name) {
    const escaped = this.esc(name);
    const l = this.lang();
    if (l === 'en') return escaped;
    if (l === 'es') return `de ${escaped}`;
    return /^[aeiouàèéíïòóúüh]/i.test(String(name || '')) ? `d'${escaped}` : `de ${escaped}`;
  }

  init() {
    window.TransitPwa?.init?.();
    this.initTheme();
    this.initUrlState();
    this.bindEvents();
    this.loadActiveTab();
    this.fetchLinesMetadata();
    this.fetchDataHealth();
    this.initGpsGaps();
  }

  initTheme() {
    if (typeof window.TransitUtils?.initThemeToggle === 'function') {
      window.TransitUtils.initThemeToggle('#btn-page-theme-toggle');
      return;
    }
    const savedTheme = window.TransitUtils?.getStoredTheme
      ? window.TransitUtils.getStoredTheme()
      : (localStorage.getItem('arribo_theme') || 'dark');
    document.documentElement.setAttribute('data-theme', savedTheme);
    const themeBtn = document.getElementById('btn-page-theme-toggle');
    themeBtn?.addEventListener('click', () => {
      const current = document.documentElement.getAttribute('data-theme') || 'dark';
      const next = current === 'dark' ? 'light' : 'dark';
      document.documentElement.setAttribute('data-theme', next);
      if (window.TransitUtils?.setStoredTheme) {
        window.TransitUtils.setStoredTheme(next);
      } else {
        localStorage.setItem('arribo_theme', next);
      }
    });
  }

  initUrlState() {
    const params = new URLSearchParams(window.location.search);
    const h = parseInt(params.get('h') || '', 10);
    if ([24, 48, 168].includes(h)) {
      this.currentHours = h;
    }

    const tab = params.get('tab');
    if (tab === 'termometre' || tab === 'incidents' || tab === 'monthly') {
      this.currentTab = tab;
      this.currentView = tab;
    } else {
      const view = params.get('view');
      if (view === 'overview' || view === 'rankings' || view === 'signal') {
        this.currentView = view;
      } else {
        this.currentView = 'overview';
      }
    }
    const month = params.get('month');
    if (month && /^\d{4}-\d{2}$/.test(month)) {
      this._currentMonthlyMonth = month;
    }

    const linia = params.get('linia');
    if (linia && /^[A-Za-z0-9]{1,6}$/.test(linia)) this.lineCode = linia.toUpperCase();

    const q = params.get('q');
    if (q) {
      this.filterText = q;
      const input = document.getElementById('journalism-search-input');
      if (input) input.value = q;
    }

    if (params.get('grouped') === '1') {
      this.groupByLine = true;
    }

    const stopsMode = params.get('stops');
    if (stopsMode === 'all' || stopsMode === 'bottlenecks') {
      this.stopFilterMode = stopsMode;
    }

    this.syncToolbarUi();
  }

  syncToolbarUi() {
    const nextView = this.currentView || 'overview';
    if (document.body.dataset.dadesView !== nextView) {
      document.body.dataset.dadesView = nextView;
      if (typeof CustomEvent === 'function') document.dispatchEvent?.(new CustomEvent('arribo:dades-view', { detail: { view: nextView } }));
    }
    document.body.classList.toggle('dades-monthly-active', this.currentView === 'monthly');
    document.querySelectorAll('#dades-view-tabs button').forEach(btn => {
      const v = btn.getAttribute('data-view') || btn.getAttribute('data-tab');
      const isActive = v === this.currentView;
      btn.classList.toggle('active', isActive);
      btn.classList.toggle('is-active', isActive);
      btn.setAttribute('aria-selected', isActive ? 'true' : 'false');
      btn.setAttribute('tabindex', isActive ? '0' : '-1');
    });
    document.querySelectorAll('#journalism-timeframe-tabs button').forEach(btn => {
      const dataHours = parseInt(btn.getAttribute('data-hours') || '0', 10);
      const isActive = dataHours === this.currentHours;
      btn.classList.toggle('active', isActive);
      btn.classList.toggle('is-active', isActive);
      btn.setAttribute('aria-pressed', isActive ? 'true' : 'false');
    });
    const contentPanel = document.getElementById?.('journalism-content-container');
    if (contentPanel && (this.currentView === 'overview' || this.currentView === 'rankings')) {
      contentPanel.setAttribute('aria-labelledby', this.currentView === 'rankings' ? 'tab-dades-rankings' : 'tab-dades-overview');
    }
    this.syncCsvExportLinks();
  }

  announceTabChange(view) {
    const statusEl = document.getElementById?.('dades-tab-status');
    if (!statusEl) return;
    const activeTab = document.querySelector?.(`#dades-view-tabs button[data-view="${view}"], #dades-view-tabs button[data-tab="${view}"]`);
    const label = activeTab?.querySelector?.('.tab-text-full')?.textContent?.trim()
      || activeTab?.textContent?.trim()
      || view;
    statusEl.textContent = label;
  }

  syncCsvExportLinks() {
    const hours = encodeURIComponent(this.currentHours || 24);
    document.querySelectorAll('.btn-csv-export').forEach(link => {
      const raw = link.getAttribute('data-base-href') || link.getAttribute('href') || '';
      if (!raw) return;
      const base = raw.split('?')[0];
      if (!link.getAttribute('data-base-href')) link.setAttribute('data-base-href', base);
      link.setAttribute('href', `${base}?hours=${hours}`);
    });
  }

  setView(view) {
    if (view !== 'incidents') {
      if (this._incidentRetryTimer) {
        clearTimeout(this._incidentRetryTimer);
        this._incidentRetryTimer = null;
      }
      this._incidentReq?.cancel();
    }
    if (view !== 'monthly') {
      this._monthlyReq?.cancel();
    }
    this.currentView = view;
    this.announceTabChange(view);
    if (view === 'termometre' || view === 'incidents' || view === 'monthly') {
      this.currentTab = view;
      this.syncToolbarUi();
      this.updateUrl();
      if (view === 'termometre') this.loadTermometre(24);
      else if (view === 'incidents') this.openDelayIncidentsTab('all');
      else if (view === 'monthly') this.loadMonthlyReport(this._currentMonthlyMonth);
      return;
    }
    const wasNonReport = this.currentTab !== 'journalism';
    this.currentTab = 'journalism';
    this.syncToolbarUi();
    this.updateUrl();
    if (wasNonReport) {
      this.loadJournalismReport(this.currentHours);
    }
    if (view === 'signal') {
      if (!this._gpsGapReq) this.loadGpsGaps();
      requestAnimationFrame(() => {
        try { this.gpsGapMap?.invalidateSize?.(); } catch { /* ignore */ }
      });
    }
  }

  isLineFilterActive() {
    const scope = document.body?.dataset?.dadesScope;
    return !scope || scope === 'bus';
  }

  _activeScopeKey(detail) {
    const dadesScope = detail?.dadesScope !== undefined
      ? String(detail.dadesScope || '')
      : String(document.body?.dataset?.dadesScope || '');
    if (dadesScope === 'all') return 'all|all';
    if (dadesScope === 'bus') return 'bus|mataro';
    if (dadesScope === 'est') return 'est|moventis';
    if (dadesScope === 'rail') {
      let scope = detail?.scope !== undefined ? String(detail.scope || '') : '';
      if (!scope) {
        try { scope = new URLSearchParams(window.location.search).get('xarxa') || ''; } catch { /* ignore */ }
      }
      return `rail|${scope}`;
    }
    return `${dadesScope}|`;
  }

  onScopeChange(e) {
    if (document.body.dataset.dadesScope !== 'est') {
      this._moventisReq?.cancel();
    }
    const active = this.isLineFilterActive();
    if (this._lastLineFilterActive !== active) {
      this._lastLineFilterActive = active;
      this.renderLineFilter();
      this.updateUrl();
    }
    // Non-Mataró scopes don't have Mataró-only reports (Termòmetre, Incidents, Monthly).
    if (document.body.dataset.dadesScope !== 'bus' && document.body.dataset.dadesScope && this.currentTab !== 'journalism') {
      this.setView('overview');
      return;
    }
    // Sync the GPS/signal-loss section with the active network scope.
    this.syncGpsGapScope();
    // Any scope change re-renders the report: under "Tot" it lists the trains beside Mataró.
    const nextScopeKey = this._activeScopeKey(e?.detail);
    if (this.currentReport && this.currentTab === 'journalism') {
      if (this._lastRenderedScope !== nextScopeKey) {
        this.renderJournalismReport(this.currentReport);
      }
    } else if (this._lastDataHealth !== undefined) {
      this.renderDataHealth(this._lastDataHealth);
    }
  }

  updateUrl() {
    const params = new URLSearchParams();
    try {
      const xarxa = new URLSearchParams(window.location.search).get('xarxa');
      if (xarxa) params.set('xarxa', xarxa);
    } catch { /* ignore */ }
    if (this.currentTab === 'termometre') {
      params.set('tab', 'termometre');
    } else if (this.currentTab === 'incidents') {
      params.set('tab', 'incidents');
      if (this._currentIncidentLine && this._currentIncidentLine !== 'all') {
        params.set('line', this._currentIncidentLine);
      }
    } else if (this.currentTab === 'monthly') {
      params.set('tab', 'monthly');
      if (this._currentMonthlyMonth) {
        params.set('month', this._currentMonthlyMonth);
      }
    } else {
      if (this.currentView && this.currentView !== 'overview') {
        params.set('view', this.currentView);
      }
      if (this.currentHours !== 24) {
        params.set('h', String(this.currentHours));
      }
    }

    if (this.filterText && this.currentTab === 'journalism') {
      params.set('q', this.filterText);
    }

    if (this.lineCode && this.isLineFilterActive() && this.currentTab === 'journalism') {
      params.set('linia', this.lineCode);
    }

    if (this.groupByLine && this.currentTab === 'journalism') {
      params.set('grouped', '1');
    }

    if (this.stopFilterMode && this.stopFilterMode !== 'bottlenecks' && this.currentTab === 'journalism') {
      params.set('stops', this.stopFilterMode);
    }

    const newUrl = `${window.location.pathname}${params.toString() ? '?' + params.toString() : ''}`;
    window.history.replaceState({}, '', newUrl);
  }

  /**
   * The line pills above Mataró's report: "Totes" plus one per trackable
   * catalog line (a SegmentedControl). Hidden with fewer than two lines.
   */
  renderLineFilter() {
    const dock = document.getElementById('journalism-line-filter');
    if (!dock) return;
    const lines = (this.availableLines || []).filter(l => l && l.trackable !== false && l.code);
    dock.hidden = lines.length < 2 || this.currentTab !== 'journalism';
    if (dock.hidden) return;
    if (this.lineCode && !lines.some(l => String(l.code).toUpperCase() === this.lineCode)) this.lineCode = '';
    const items = [{ code: '', label: this.t('dades.gpsAllLines') }, ...lines.map(l => ({ code: String(l.code).toUpperCase(), label: String(l.code) }))];
    dock.innerHTML = items.map(i => {
      const on = i.code === this.lineCode;
      return `<button type="button" class="pill${on ? ' is-active' : ''}" aria-pressed="${on}" data-line-code="${this.esc(i.code)}">${this.esc(i.label)}</button>`;
    }).join('');
  }

  async fetchLinesMetadata() {
    try {
      let res;
      if (window.TransitUtils?.fetchLines) {
        res = await window.TransitUtils.fetchLines();
      } else {
        if (!this._linesMetaReq) this._linesMetaReq = new window.TransitRequest();
        res = await this._linesMetaReq.json('/api/lines');
      }
      if (res && res.success && Array.isArray(res.lines)) {
        this.availableLines = res.lines;
        window.TransitUtils?.applyLineColors?.(res.lines);
        this.renderLineFilter();
      }
    } catch {
      // Non-critical fallback
    }
  }

  onLangChange() {
    this.renderLineFilter();
    const dadesScope = document.body?.dataset?.dadesScope;
    this.updateScopeHeader?.(dadesScope === 'est' ? { agency: 'Moventis', tier: 'predicted', method: 'stop_predictions' } : (this.railOpInScope?.() || null));
    if (this._lastDataHealth !== undefined) this.renderDataHealth(this._lastDataHealth);
    if (this._gpsGapData !== undefined) {
      const prevCell = (this.gpsGapSelected !== null && this.gpsGapSelected !== undefined && Array.isArray(this.gpsGapCells))
        ? this.gpsGapCells[this.gpsGapSelected]
        : null;
      this.renderGpsGaps(this._gpsGapData, { fit: false, forceBuses: true });
      if (prevCell && Array.isArray(this.gpsGapCells)) {
        const idx = this.gpsGapCells.findIndex(c => c.lat === prevCell.lat && c.lon === prevCell.lon && c.stopName === prevCell.stopName);
        if (idx >= 0) this.selectGpsGapCell(idx);
      }
    }
    if (this.currentTab === 'journalism') {
      if (this.currentReport) {
        const modalState = this._activeModal ? { ...this._activeModal } : null;
        this.renderJournalismReport(this.currentReport);
        if (modalState) {
          if (modalState.type === 'stop') this.openStopHourlyDrilldown(modalState.stopIdx, modalState.hour);
          else if (modalState.type === 'hour') this.openHourSummaryDrilldown(modalState.hour);
        }
      } else if (dadesScope === 'est' && this.moventisData) {
        const contentContainer = document.getElementById('journalism-content-container');
        if (contentContainer) this.renderMoventisScope?.(contentContainer, this.moventisData);
      } else if (this._journalismStatus) {
        const contentContainer = document.getElementById('journalism-content-container');
        if (this._journalismStatus.type === 'empty') this._setStatusMessage(contentContainer, this.t('dades.noReportData'));
        else if (this._journalismStatus.type === 'error') this._setStatusMessage(contentContainer, this.t('dades.reportLoadError', { err: this._journalismStatus.err }), true);
      }
    } else if (this.currentTab === 'termometre') {
      if (this._termometreStatus) this._renderTermometreErrorState?.(document.getElementById('journalism-termometre-container'), this._termometreStatus.key);
      else if (this.termometreData) this.renderTermometreScorecard(this.termometreData);
    } else if (this.currentTab === 'incidents') {
      if (this._incidentsStatus) {
        const s = this._incidentsStatus;
        this.renderIncidentErrorState?.(document.getElementById('journalism-incidents-container'), s.lineCode, s.hours, s.viewMode);
      } else if (this.lastIncidentData) {
        this.renderDelayIncidentsView(this.lastIncidentData, this._currentIncidentLine || 'all', this._currentIncidentHours || 168, this._currentIncidentMode || 'top');
        if (this._lastIncidentInspect) this._renderIncidentDrilldown(this._lastIncidentInspect.data, this._lastIncidentInspect.lineCode, this._lastIncidentInspect.stopName, false);
      }
    } else if (this.currentTab === 'monthly') {
      if (this._monthlyStatus) this.renderMonthlyErrorState?.(document.getElementById('journalism-monthly-container'), this._formatMonthlyErrorMessage?.(this._monthlyStatus), this._monthlyStatus.month);
      else if (this._monthlyData) this.renderMonthlyReport(this._monthlyData);
    }
  }

  _setBoundedCache(cache, key, entry, maxEntries = 30) {
    if (!cache) return;
    if (cache.has(key)) cache.delete(key);
    cache.set(key, entry);
    if (cache.size > maxEntries) {
      cache.delete(cache.keys().next().value);
    }
  }

  _clearReportCaches() {
    this._incidentCache?.clear();
    this._journalismCache?.clear();
    this._termometreCache?.clear();
    this._monthlyCache?.clear();
    this._defaultMonthlyKey = null;
  }

  _makeRenderState(key) {
    return {
      key: String(key),
      scope: this._activeScopeKey(),
      lang: this.lang()
    };
  }

  _isSameRenderState(a, b) {
    return !!(a && b && a.key === b.key && a.scope === b.scope && a.lang === b.lang);
  }

  loadActiveTab(force = false) {
    if (force) {
      this._clearReportCaches();
    }
    if (this.currentTab === 'termometre') {
      this.loadTermometre(24, force);
    } else if (this.currentTab === 'incidents') {
      this.openDelayIncidentsTab(this._currentIncidentLine || 'all', force);
    } else if (this.currentTab === 'monthly') {
      this.loadMonthlyReport(this._currentMonthlyMonth, force);
    } else {
      this.loadJournalismReport(this.currentHours, force);
    }
  }
}

globalThis.ObservatoriApp = ObservatoriApp;
if (typeof window !== 'undefined') window.ObservatoriApp = ObservatoriApp;
