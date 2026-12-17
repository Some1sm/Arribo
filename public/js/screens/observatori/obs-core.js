/**
 * Arribo! Mataró — Observatori core orchestrator, state store, and URL/toolbar sync.
 */
import { ArriboI18n } from '../../i18n/i18n.js';
import { TransitPwa } from '../../shared/pwa.js';
import { ensureScreenStore } from '../../shared/screenStore.js';
import { TransitUtils } from '../../shared/utils.js';
import { ObsAdaptersController } from './obs-adapters.js';
import { ObsBindingsController } from './obs-bindings.js';
import { ObsDrilldownController } from './obs-drilldown.js';
import {
  afterStop,
  delayColor,
  formatSignedDelay,
  isSameRenderState,
  parseEpochMs,
  sanitizeColor,
  setBoundedCache
} from './obs-format.js';
import { ObsGpsGapsController } from './obs-gps-gaps.js';
import {
  clearGpsGapSelection,
  gpsGapDetailHtml,
  selectGpsGapCell,
  showGpsGapPasses,
  showGpsGapPaths
} from './obs-gps-gaps-detail.js';
import {
  fmtGapDuration,
  focusGpsGapCell,
  renderGpsGapBuses,
  renderGpsGaps,
  syncGpsGapMin
} from './obs-gps-gaps-render.js';
import { ObsHealthController } from './obs-health.js';
import { ObsHeatmapController } from './obs-heatmap.js';
import { ObsIncidentsController } from './obs-incidents.js';
import { ObsIncidentsExportController } from './obs-incidents-export.js';
import { ObsMonthlyController } from './obs-monthly.js';
import { ObsReportController } from './obs-report.js';
import { renderJournalismReport } from './obs-report-render.js';
import { OBS_STATE_KEYS, createObsStore } from './obs-store.js';
import { ObsTermometreController } from './obs-termometre.js';

export class ObservatoriApp {
  constructor() {
    this._ensureStore();
    this.init();
  }

  _ensureStore() {
    return ensureScreenStore(this, createObsStore, OBS_STATE_KEYS);
  }

  get store() { return this._ensureStore(); }
  _bindings() { return (this._bindingsCtrl ||= new ObsBindingsController(this)); }
  _health() { return (this._healthCtrl ||= new ObsHealthController(this)); }
  _adapters() { return (this._adaptersCtrl ||= new ObsAdaptersController(this)); }
  _monthly() { return (this._monthlyCtrl ||= new ObsMonthlyController(this)); }
  _gpsGaps() { return (this._gpsGapsCtrl ||= new ObsGpsGapsController(this)); }
  _heatmap() { return (this._heatmapCtrl ||= new ObsHeatmapController(this)); }
  _termometre() { return (this._termometreCtrl ||= new ObsTermometreController(this)); }
  _incidentsExport() { return (this._incidentsExportCtrl ||= new ObsIncidentsExportController(this)); }
  _incidents() { return (this._incidentsCtrl ||= new ObsIncidentsController(this)); }
  _drilldown() { return (this._drilldownCtrl ||= new ObsDrilldownController(this)); }
  _report() { return (this._reportCtrl ||= new ObsReportController(this)); }

  esc(str) { return TransitUtils.esc(str); }
  sanitizeColor(c, fallback = 'var(--brand-primary)') { return sanitizeColor(c, fallback); }
  t(key, vars) { return ArriboI18n ? ArriboI18n.t(key, vars) : key; }
  lang() { return (ArriboI18n && ArriboI18n.lang) || 'ca'; }
  locale() { const l = this.lang(); return l === 'en' ? 'en-GB' : (l === 'es' ? 'es-ES' : 'ca-ES'); }
  dec(x) { return this.lang() === 'en' ? String(x) : String(x).replace('.', ','); }
  formatSignedDelay(val, unit = ' min', opts = {}) { return formatSignedDelay(val, unit, opts, (v) => this.dec(v)); }
  delayColor(val, onTimeMaxMins = 3) { return delayColor(val, onTimeMaxMins); }
  parseEpochMs(v) { return parseEpochMs(v); }
  _afterStop(name) { return afterStop(name, this.lang()); }

  init() {
    TransitPwa?.init?.();
    this.initTheme();
    this.initUrlState();
    this.bindEvents();
    this.loadActiveTab();
    this.fetchLinesMetadata();
    this.fetchDataHealth();
    this.initGpsGaps();
  }

  initTheme() {
    if (typeof TransitUtils?.initThemeToggle === 'function') {
      TransitUtils.initThemeToggle('#btn-page-theme-toggle');
      return;
    }
    const savedTheme = TransitUtils?.getStoredTheme
      ? TransitUtils.getStoredTheme()
      : (localStorage.getItem('arribo_theme') || 'dark');
    document.documentElement.setAttribute('data-theme', savedTheme);
    const themeBtn = document.getElementById('btn-page-theme-toggle');
    themeBtn?.addEventListener('click', () => {
      const current = document.documentElement.getAttribute('data-theme') || 'dark';
      const next = current === 'dark' ? 'light' : 'dark';
      document.documentElement.setAttribute('data-theme', next);
      if (TransitUtils?.setStoredTheme) TransitUtils.setStoredTheme(next);
      else localStorage.setItem('arribo_theme', next);
    });
  }

  initUrlState() {
    const params = new URLSearchParams(window.location.search);
    const h = parseInt(params.get('h') || '', 10);
    if ([24, 48, 168].includes(h)) this.currentHours = h;

    const tab = params.get('tab');
    if (tab === 'termometre' || tab === 'incidents' || tab === 'monthly') {
      this.currentTab = tab;
      this.currentView = tab;
    } else {
      const view = params.get('view');
      this.currentView = (view === 'overview' || view === 'rankings' || view === 'signal') ? view : 'overview';
    }
    const month = params.get('month');
    if (month && /^\d{4}-\d{2}$/.test(month)) this._currentMonthlyMonth = month;

    const linia = params.get('linia');
    if (linia && /^[A-Za-z0-9]{1,6}$/.test(linia)) this.lineCode = linia.toUpperCase();

    const q = params.get('q');
    if (q) {
      this.filterText = q;
      const input = document.getElementById('journalism-search-input');
      if (input) input.value = q;
    }
    if (params.get('grouped') === '1') this.groupByLine = true;
    const stopsMode = params.get('stops');
    if (stopsMode === 'all' || stopsMode === 'bottlenecks') this.stopFilterMode = stopsMode;
    this.syncToolbarUi();
  }

  syncToolbarUi() {
    document.body.dataset.dadesView = this.currentView || 'overview';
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
      if (this._incidentRetryTimer) { clearTimeout(this._incidentRetryTimer); this._incidentRetryTimer = null; }
      this._incidentAbort?.abort();
    }
    if (view !== 'monthly') {
      if (this._monthlyTimeout) { clearTimeout(this._monthlyTimeout); this._monthlyTimeout = null; }
      this._monthlyAbort?.abort();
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
    if (wasNonReport) this.loadJournalismReport(this.currentHours);
    if (view === 'signal') {
      if (!this._gpsGapReq) this.loadGpsGaps();
      requestAnimationFrame(() => { try { this.gpsGapMap?.invalidateSize?.(); } catch { /* ignore */ } });
    }
  }

  isLineFilterActive() {
    const scope = document.body?.dataset?.dadesScope;
    return !scope || scope === 'bus';
  }

  _activeScopeKey(detail) {
    const dadesScope = detail?.dadesScope !== undefined ? String(detail.dadesScope || '') : String(document.body?.dataset?.dadesScope || '');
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
    if (document.body.dataset.dadesScope !== 'est') this._moventisAbort?.abort();
    const active = this.isLineFilterActive();
    if (this._lastLineFilterActive !== active) {
      this._lastLineFilterActive = active;
      this.renderLineFilter();
      this.updateUrl();
    }
    if (document.body.dataset.dadesScope !== 'bus' && document.body.dataset.dadesScope && this.currentTab !== 'journalism') {
      this.setView('overview');
      return;
    }
    this.syncGpsGapScope();
    const nextScopeKey = this._activeScopeKey(e?.detail);
    if (this.currentReport && this.currentTab === 'journalism') {
      if (this._lastRenderedScope !== nextScopeKey) this.renderJournalismReport(this.currentReport);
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
      if (this._currentIncidentLine && this._currentIncidentLine !== 'all') params.set('line', this._currentIncidentLine);
    } else if (this.currentTab === 'monthly') {
      params.set('tab', 'monthly');
      if (this._currentMonthlyMonth) params.set('month', this._currentMonthlyMonth);
    } else {
      if (this.currentView && this.currentView !== 'overview') params.set('view', this.currentView);
      if (this.currentHours !== 24) params.set('h', String(this.currentHours));
    }
    if (this.filterText && this.currentTab === 'journalism') params.set('q', this.filterText);
    if (this.lineCode && this.isLineFilterActive() && this.currentTab === 'journalism') params.set('linia', this.lineCode);
    if (this.groupByLine && this.currentTab === 'journalism') params.set('grouped', '1');
    if (this.stopFilterMode && this.stopFilterMode !== 'bottlenecks' && this.currentTab === 'journalism') params.set('stops', this.stopFilterMode);
    const newUrl = `${window.location.pathname}${params.toString() ? '?' + params.toString() : ''}`;
    window.history.replaceState({}, '', newUrl);
  }

  renderLineFilter() {
    const dock = document.getElementById('journalism-line-filter');
    if (!dock) return;
    const lines = (this.availableLines || []).filter(l => l && l.trackable !== false && l.code);
    dock.hidden = lines.length < 2 || this.currentTab !== 'journalism';
    if (dock.hidden) return;
    if (this.lineCode && !lines.some(l => String(l.code).toUpperCase() === this.lineCode)) this.lineCode = '';
    const items = [{ code: '', label: this.t('dades.allLines') }, ...lines.map(l => ({ code: String(l.code).toUpperCase(), label: String(l.code) }))];
    dock.innerHTML = items.map(i => {
      const on = i.code === this.lineCode;
      return `<button type="button" class="pill${on ? ' is-active' : ''}" aria-pressed="${on}" data-line-code="${this.esc(i.code)}">${this.esc(i.label)}</button>`;
    }).join('');
  }

  async fetchLinesMetadata() {
    try {
      const res = TransitUtils?.fetchLines
        ? await TransitUtils.fetchLines()
        : await fetch('/api/lines').then(r => (r.ok ? r.json() : null));
      if (res && res.success && Array.isArray(res.lines)) {
        this.availableLines = res.lines;
        TransitUtils?.applyLineColors?.(res.lines);
        this.renderLineFilter();
      }
    } catch { /* Non-critical fallback */ }
  }

  onLangChange() {
    this.renderLineFilter();
    if (this._lastDataHealth !== undefined) this.renderDataHealth(this._lastDataHealth);
    if (this._gpsGapData !== undefined) {
      const prevCell = (this.gpsGapSelected !== null && this.gpsGapSelected !== undefined && Array.isArray(this.gpsGapCells))
        ? this.gpsGapCells[this.gpsGapSelected] : null;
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
      } else if (this._journalismStatus) {
        const contentContainer = document.getElementById('journalism-content-container');
        if (this._journalismStatus.type === 'empty') this._setStatusMessage(contentContainer, this.t('dades.noReportData'));
        else if (this._journalismStatus.type === 'error') this._setStatusMessage(contentContainer, this.t('dades.reportLoadError', { err: this._journalismStatus.err }), true);
      }
    } else if (this.currentTab === 'termometre') {
      if (this.termometreData) this.renderTermometreScorecard(this.termometreData);
    } else if (this.currentTab === 'incidents') {
      if (this.lastIncidentData) {
        this.renderDelayIncidentsView(this.lastIncidentData, this._currentIncidentLine || 'all', this._currentIncidentHours || 168, this._currentIncidentMode || 'top');
        if (this._lastIncidentInspect) this._renderIncidentDrilldown(this._lastIncidentInspect.data, this._lastIncidentInspect.lineCode, this._lastIncidentInspect.stopName, false);
      }
    } else if (this.currentTab === 'monthly') {
      if (this._monthlyData) this.renderMonthlyReport(this._monthlyData);
    }
  }

  _setBoundedCache(cache, key, entry, maxEntries = 30) { setBoundedCache(cache, key, entry, maxEntries); }
  _clearReportCaches() { this._incidentCache?.clear(); this._journalismCache?.clear(); this._termometreCache?.clear(); this._monthlyCache?.clear(); this._defaultMonthlyKey = null; }
  _makeRenderState(key) { return { key: String(key), scope: this._activeScopeKey(), lang: this.lang() }; }
  _isSameRenderState(a, b) { return isSameRenderState(a, b); }

  loadActiveTab(force = false) {
    if (force) this._clearReportCaches();
    if (this.currentTab === 'termometre') this.loadTermometre(24, force);
    else if (this.currentTab === 'incidents') this.openDelayIncidentsTab(this._currentIncidentLine || 'all', force);
    else if (this.currentTab === 'monthly') this.loadMonthlyReport(this._currentMonthlyMonth, force);
    else this.loadJournalismReport(this.currentHours, force);
  }

  // Controller delegations
  bindEvents() { return this._bindings().bindEvents(); }
  fetchDataHealth() { return this._health().fetchDataHealth(); }
  buildHealthItem(t, c, b, d) { return this._health().buildHealthItem(t, c, b, d); }
  renderHealthPanel(items, opts) { return this._health().renderHealthPanel(items, opts); }
  renderDataHealth(data) { return this._health().renderDataHealth(data); }
  renderMovHealth(m) { return this._health().renderMovHealth(m); }
  renderRailHealth(op) { return this._health().renderRailHealth(op); }
  networkOpsInScope() { return this._adapters().networkOpsInScope(); }
  renderRailHourly(op, inner, selectHtml) { return this._adapters().renderRailHourly(op, inner, selectHtml); }
  railOpInScope() { return this._adapters().railOpInScope(); }
  railReportFor(op) { return this._adapters().railReportFor(op); }
  updateScopeHeader(op) { return this._adapters().updateScopeHeader(op); }
  moventisReportFor(m) { return this._adapters().moventisReportFor(m); }
  renderMoventisExtras(m) { return this._adapters().renderMoventisExtras(m); }
  renderMoventisLinesTableHtml(m) { return this._adapters().renderMoventisLinesTableHtml(m); }
  renderMoventisScope(container, m) { return this._adapters().renderMoventisScope(container, m); }
  clearOperatorComparison() { return this._adapters().clearOperatorComparison(); }
  loadMonthlyReport(month, force) { return this._monthly().loadMonthlyReport(month, force); }
  renderMonthlyErrorState(container, msg, month) { return this._monthly().renderMonthlyErrorState(container, msg, month); }
  renderMonthlyReport(data) { return this._monthly().renderMonthlyReport(data); }
  isGpsGapSupportedAgency(agency) { return this._gpsGaps().isGpsGapSupportedAgency(agency); }
  showGpsGaps(show) { return this._gpsGaps().showGpsGaps(show); }
  setGpsGapPeriod(hours) { return this._gpsGaps().setGpsGapPeriod(hours); }
  gpsGapScopeAgency() { return this._gpsGaps().gpsGapScopeAgency(); }
  syncGpsGapScope() { return this._gpsGaps().syncGpsGapScope(); }
  initGpsGaps() { return this._gpsGaps().initGpsGaps(); }
  loadGpsGaps() { return this._gpsGaps().loadGpsGaps(); }
  gpsGapTileUrl() { return this._gpsGaps().gpsGapTileUrl(); }
  ensureLeafletLoaded() { return this._gpsGaps().ensureLeafletLoaded(); }
  ensureGpsGapMap() { return this._gpsGaps().ensureGpsGapMap(); }
  lineChip(code) { return this._gpsGaps().lineChip(code); }
  isGpsGapRailAgency(agency) { return this._gpsGaps().isGpsGapRailAgency(agency); }
  syncGpsGapControls(data) { return this._gpsGaps().syncGpsGapControls(data); }
  gpsGapRingColor() { return this._gpsGaps().gpsGapRingColor(); }
  gpsGapMarkerStyle(c, selected) { return this._gpsGaps().gpsGapMarkerStyle(c, selected); }
  renderGpsGapBuses(data) { return renderGpsGapBuses(this, data); }
  fmtGapDuration(sec) { return fmtGapDuration(sec); }
  syncGpsGapMin(cells) { return syncGpsGapMin(this, cells); }
  renderGpsGaps(data, opts) { return renderGpsGaps(this, data, opts); }
  focusGpsGapCell(i) { return focusGpsGapCell(this, i); }
  clearGpsGapSelection() { return clearGpsGapSelection(this); }
  selectGpsGapCell(i) { return selectGpsGapCell(this, i); }
  gpsGapDetailHtml(c) { return gpsGapDetailHtml(this, c); }
  showGpsGapPasses(cell, detail) { return showGpsGapPasses(this, cell, detail); }
  showGpsGapPaths(cell, detail) { return showGpsGapPaths(this, cell, detail); }
  getLineColor(code, agencyId) { return this._heatmap().getLineColor(code, agencyId); }
  chipInk(lineColour) { return this._heatmap().chipInk(lineColour); }
  renderStopHeatmap(stops) { return this._heatmap().renderStopHeatmap(stops); }
  _renderDrilldownMetricCells(b, opts) { return this._heatmap()._renderDrilldownMetricCells(b, opts); }
  _openDrilldownModal(opts) { return this._heatmap()._openDrilldownModal(opts); }
  openStopHourlyDrilldown(stopIdx, selectedHour) { return this._heatmap().openStopHourlyDrilldown(stopIdx, selectedHour); }
  openHourSummaryDrilldown(hour) { return this._heatmap().openHourSummaryDrilldown(hour); }
  _handleModalTabTrap(e) { return this._heatmap()._handleModalTabTrap(e); }
  _handleTablistKeydown(e) { return this._heatmap()._handleTablistKeydown(e); }
  closeStopHourlyDrilldown() { return this._heatmap().closeStopHourlyDrilldown(); }
  initObservatoriTableScrolls() { return this._heatmap().initObservatoriTableScrolls(); }
  loadTermometre(hours, force) { return this._termometre().loadTermometre(hours, force); }
  renderTermometreScorecard(t) { return this._termometre().renderTermometreScorecard(t); }
  _renderTermometreNoData(container, t) { return this._termometre()._renderTermometreNoData(container, t); }
  _stampOf(ts) { return this._incidentsExport()._stampOf(ts); }
  _edgeCaseKinds() { return this._incidentsExport()._edgeCaseKinds(); }
  _edgeCaseDetail(c) { return this._incidentsExport()._edgeCaseDetail(c); }
  _edgeCaseSignal(c) { return this._incidentsExport()._edgeCaseSignal(c); }
  _edgeCaseGps(c, keptHours) { return this._incidentsExport()._edgeCaseGps(c, keptHours); }
  _renderEdgeCaseTable(data) { return this._incidentsExport()._renderEdgeCaseTable(data); }
  copyEdgeCases() { return this._incidentsExport().copyEdgeCases(); }
  copyAnomaliesReport() { return this._incidentsExport().copyAnomaliesReport(); }
  copyInvestigationReport() { return this._incidentsExport().copyInvestigationReport(); }
  openDelayIncidentsTab(lineCode, force) { return this._incidents().openDelayIncidentsTab(lineCode, force); }
  openDelayIncidentsView(lineCode, hours, viewMode, retryCount, forceRefresh) { return this._incidents().openDelayIncidentsView(lineCode, hours, viewMode, retryCount, forceRefresh); }
  _renderIncidentDataQualityBanner(s) { return this._incidents()._renderIncidentDataQualityBanner(s); }
  _fmtCount(n) { return this._incidents()._fmtCount(n); }
  renderIncidentErrorState(c, l, h, m) { return this._incidents().renderIncidentErrorState(c, l, h, m); }
  _formatIncidentBusBadge(vehicleId) { return this._incidents()._formatIncidentBusBadge(vehicleId); }
  _renderIncidentRow(inc, index, opts) { return this._incidents()._renderIncidentRow(inc, index, opts); }
  _renderInvestigationSection(list, h, opts) { return this._incidents()._renderInvestigationSection(list, h, opts); }
  _renderIncidentDrilldownPanel() { return this._incidents()._renderIncidentDrilldownPanel(); }
  renderDelayIncidentsView(data, l, h, tab) { return this._incidents().renderDelayIncidentsView(data, l, h, tab); }
  closeIncidentDrilldown() { return this._drilldown().closeIncidentDrilldown(); }
  openIncidentDrilldown(l, s, at, v) { return this._drilldown().openIncidentDrilldown(l, s, at, v); }
  _renderIncidentDrilldown(data, l, s, scroll) { return this._drilldown()._renderIncidentDrilldown(data, l, s, scroll); }
  _matchIncidentTrip(ep) { return this._drilldown()._matchIncidentTrip(ep); }
  _clockOf(ts) { return this._drilldown()._clockOf(ts); }
  _trajectoryOutcome(t) { return this._drilldown()._trajectoryOutcome(t); }
  _shortTurnNote(trip, firstStop) { return this._drilldown()._shortTurnNote(trip, firstStop); }
  _timesProvenanceLabel(p) { return this._drilldown()._timesProvenanceLabel(p); }
  _setStatusMessage(el, msg, isError) { return this._report()._setStatusMessage(el, msg, isError); }
  loadJournalismReport(hours, force) { return this._report().loadJournalismReport(hours, force); }
  renderSortableHeader(tk, ck, lbl, cls) { return this._report().renderSortableHeader(tk, ck, lbl, cls); }
  renderCellButton(opts) { return this._report().renderCellButton(opts); }
  renderScrollableTableWrapper(opts) { return this._report().renderScrollableTableWrapper(opts); }
  renderTableScrollHint() { return this._report().renderTableScrollHint(); }
  renderAccessibleTable(opts) { return this._report().renderAccessibleTable(opts); }
  renderHourlyCongestionChart(sh, max, loc) { return this._report().renderHourlyCongestionChart(sh, max, loc); }
  handleJournalismSort(tk, ck) { return this._report().handleJournalismSort(tk, ck); }
  setWorstStopsLimit(limit) { return this._report().setWorstStopsLimit(limit); }
  _renderReportLinesSection(md, loc) { return this._report()._renderReportLinesSection(md, loc); }
  _renderReportStopsSection(params) { return this._report()._renderReportStopsSection(params); }
  renderJournalismReport(report) { return renderJournalismReport(this, report); }
}
