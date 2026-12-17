/**
 * Observatori delegated DOM event bindings controller.
 */

export class ObsBindingsController {
  constructor(app) {
    this.app = app;
  }

  bindEvents() {
    const app = this.app;
    document.addEventListener('arribo:lang', () => app.onLangChange());
    if (app._moventisTimer) clearInterval(app._moventisTimer);
    app._moventisTimer = setInterval(async () => {
      if (app._moventisInFlight || document.hidden || document.body.dataset.dadesScope !== 'est') return;
      app._moventisInFlight = true;
      app._moventisAbort?.abort();
      app._moventisAbort = new AbortController();
      try {
        const h = app.currentHours || 24;
        const m = await fetch(`/api/moventis?hours=${encodeURIComponent(h)}&includeVehicles=false`, { signal: app._moventisAbort.signal })
          .then(r => (r.ok ? r.json() : null))
          .catch(() => null);
        if (!m || document.body.dataset.dadesScope !== 'est') return;
        app.moventisData = m;
        const cachedEntry = app._journalismCache?.get(String(h));
        if (cachedEntry) {
          cachedEntry.moventisData = m;
        }
        app.renderMovHealth(m);
        if (app.currentTab === 'journalism') {
          if (app.currentReport) {
            app.renderJournalismReport(app.currentReport);
          } else {
            const container = document.getElementById('journalism-content-container');
            if (container) app.renderMoventisScope(container, m);
          }
        } else if (app._renderedJournalism && app._renderedJournalism.key === String(h)) {
          app._renderedJournalism = null;
        }
      } finally {
        app._moventisInFlight = false;
      }
    }, 60000);
    window.addEventListener('pagehide', () => {
      app._moventisAbort?.abort();
      if (app._moventisTimer) {
        clearInterval(app._moventisTimer);
        app._moventisTimer = null;
      }
      if (app._incidentRetryTimer) {
        clearTimeout(app._incidentRetryTimer);
        app._incidentRetryTimer = null;
      }
    });
    document.addEventListener('arribo:scope', (e) => app.onScopeChange(e));

    document.getElementById('btn-observatori-refresh')?.addEventListener('click', (e) => {
      e.preventDefault();
      app._clearReportCaches();
      app.loadActiveTab(true);
      app.fetchDataHealth();
    });

    document.querySelectorAll('#dades-view-tabs button').forEach(btn => {
      btn.addEventListener('click', (e) => {
        e.preventDefault();
        const v = btn.getAttribute('data-view') || btn.getAttribute('data-tab') || 'overview';
        app.setView(v);
      });
    });

    document.querySelectorAll('#journalism-timeframe-tabs button').forEach(btn => {
      btn.addEventListener('click', (e) => {
        e.preventDefault();
        const hours = parseInt(btn.getAttribute('data-hours') || '24', 10);
        app.currentHours = hours;
        if (app.currentTab !== 'journalism') {
          app.currentTab = 'journalism';
          app.currentView = 'overview';
        }
        app.syncToolbarUi();
        app.updateUrl();
        app.loadJournalismReport(app.currentHours);
      });
    });

    document.getElementById('journalism-line-filter')?.addEventListener('click', (e) => {
      const pill = e.target.closest('[data-line-code]');
      if (!pill) return;
      app.lineCode = pill.getAttribute('data-line-code') || '';
      app.updateUrl();
      app.renderLineFilter();
      if (app.currentReport && app.currentTab === 'journalism') {
        app.renderJournalismReport(app.currentReport);
      }
    });

    const searchInput = document.getElementById('journalism-search-input');
    searchInput?.addEventListener('input', (e) => {
      app.filterText = e.target.value;
      clearTimeout(app._searchDebounce);
      app._searchDebounce = setTimeout(() => {
        app.updateUrl();
        if (app.currentReport && app.currentTab === 'journalism') {
          app.renderJournalismReport(app.currentReport);
        }
      }, 200);
    });

    const mainContainer = document.querySelector('.observatori-page-container');
    mainContainer?.addEventListener('click', (e) => this._handleMainClick(e));

    mainContainer?.addEventListener('change', (e) => {
      const target = e.target;
      if (target && target.id === 'observatori-group-by-line') {
        app.groupByLine = !!target.checked;
        app.updateUrl();
        if (app.currentReport && app.currentTab === 'journalism') {
          app.renderJournalismReport(app.currentReport);
        }
      } else if (target && target.id === 'dades-hourly-op-select') {
        app.hourlyOp = target.value || 'mataro';
        if (app.currentReport && app.currentTab === 'journalism') {
          app.renderJournalismReport(app.currentReport);
        }
      }
    });

    document.addEventListener('keydown', (e) => {
      if (e.key === 'Tab' && app._activeModal) {
        app._handleModalTabTrap(e);
        return;
      }
      if (e.key === 'Escape') {
        if (app._activeModal) {
          app.closeStopHourlyDrilldown();
          return;
        }
        const incPanel = document.getElementById('incident-drilldown-panel');
        if (incPanel && incPanel.style.display !== 'none') {
          app.closeIncidentDrilldown();
        }
      }
    });

    document.addEventListener('click', (e) => {
      if (e.target.id === 'stop-drilldown-modal-backdrop') {
        e.preventDefault();
        app.closeStopHourlyDrilldown();
      }
    });

    mainContainer?.addEventListener('keydown', (e) => {
      if (e.key === 'ArrowLeft' || e.key === 'ArrowRight' || e.key === 'Home' || e.key === 'End') {
        app._handleTablistKeydown(e);
      }
    });
  }

  _handleMainClick(e) {
    const app = this.app;

    const jumpScopeEl = e.target.closest('[data-jump-scope]');
    if (jumpScopeEl) {
      e.preventDefault();
      const targetScope = jumpScopeEl.getAttribute('data-jump-scope');
      if (targetScope) {
        if (app.currentView === 'signal') app.setView('overview');
        document.dispatchEvent(new CustomEvent('arribo:set-scope', { detail: { scope: targetScope } }));
        window.scrollTo({ top: 0, behavior: 'smooth' });
      }
      return;
    }

    const linesLimitBtn = e.target.closest('[data-lines-limit]');
    if (linesLimitBtn) {
      e.preventDefault();
      app.linesLimit = parseInt(linesLimitBtn.getAttribute('data-lines-limit') || '15', 10);
      if (app.currentReport && app.currentTab === 'journalism') {
        app.renderJournalismReport(app.currentReport);
      }
      return;
    }

    const tierBtn = e.target.closest('[data-ranking-tier]');
    if (tierBtn) {
      e.preventDefault();
      const nextTier = tierBtn.getAttribute('data-ranking-tier');
      if (nextTier === 'measured' || nextTier === 'all') {
        app.rankingTierFilter = nextTier;
        if (app.currentReport && app.currentTab === 'journalism') {
          app.renderJournalismReport(app.currentReport);
        }
      }
      return;
    }

    const minVisBtn = e.target.closest('[data-toggle-min-visits]');
    if (minVisBtn) {
      e.preventDefault();
      app.minVisitsOnly = minVisBtn.getAttribute('data-toggle-min-visits') === '1';
      if (app.currentReport && app.currentTab === 'journalism') {
        app.renderJournalismReport(app.currentReport);
      }
      return;
    }

    const sortBtn = e.target.closest('button[data-sort-table][data-sort-key]');
    if (sortBtn) {
      e.preventDefault();
      const tableKey = sortBtn.getAttribute('data-sort-table');
      const colKey = sortBtn.getAttribute('data-sort-key');
      app.handleJournalismSort(tableKey, colKey);
      return;
    }

    const limitBtn = e.target.closest('[data-worst-limit]');
    if (limitBtn) {
      e.preventDefault();
      const limit = parseInt(limitBtn.getAttribute('data-worst-limit') || '10', 10);
      app.setWorstStopsLimit(limit);
      return;
    }

    const stopModeBtn = e.target.closest('[data-toggle-stop-mode]');
    if (stopModeBtn) {
      e.preventDefault();
      const mode = stopModeBtn.getAttribute('data-toggle-stop-mode');
      if (mode === 'all' || mode === 'bottlenecks') {
        app.stopFilterMode = mode;
        app.updateUrl();
        if (app.currentReport && app.currentTab === 'journalism') {
          app.renderJournalismReport(app.currentReport);
        }
      }
      return;
    }

    const hoursPill = e.target.closest('[data-incident-hours]');
    if (hoursPill) {
      e.preventDefault();
      const h = parseInt(hoursPill.dataset.incidentHours, 10) || 168;
      app.openDelayIncidentsView(app._currentIncidentLine || 'all', h, app._currentIncidentMode || 'top');
      return;
    }

    const linePill = e.target.closest('[data-incident-line]');
    if (linePill) {
      e.preventDefault();
      const line = linePill.dataset.incidentLine;
      app.openDelayIncidentsView(line, app._currentIncidentHours || 168, app._currentIncidentMode || 'top');
      return;
    }

    const tabBtn = e.target.closest('[data-incident-tab]');
    if (tabBtn) {
      e.preventDefault();
      const mode = tabBtn.dataset.incidentTab;
      app._currentIncidentMode = mode;
      if (app.lastIncidentData) {
        app.renderDelayIncidentsView(app.lastIncidentData, app._currentIncidentLine || 'all', app._currentIncidentHours || 168, mode);
      } else {
        app.openDelayIncidentsView(app._currentIncidentLine || 'all', app._currentIncidentHours || 168, mode);
      }
      return;
    }

    const locateBtn = e.target.closest('[data-locate-stop]');
    if (locateBtn) {
      e.preventDefault();
      const stopName = locateBtn.dataset.locateStop;
      const stopId = locateBtn.dataset.locateStopId;
      const lineCode = locateBtn.dataset.locateLine;
      const cleanLine = String(lineCode || '').toLowerCase().replace(/^l/, '');
      const targetStop = stopId || stopName;
      window.location.href = `/?line=${encodeURIComponent(lineCode)}&stop=${encodeURIComponent(targetStop)}#l${cleanLine}`;
      return;
    }

    const investigateBtn = e.target.closest('[data-investigate-stop]');
    if (investigateBtn) {
      e.preventDefault();
      const line = investigateBtn.dataset.investigateLine;
      const stop = investigateBtn.dataset.investigateStop;
      const vehicle = investigateBtn.dataset.investigateVehicle || '';
      const at = investigateBtn.dataset.investigateAt ? Number(investigateBtn.dataset.investigateAt) : undefined;
      app.openIncidentDrilldown(line, stop, at, vehicle);
      return;
    }

    if (e.target.closest('#btn-copy-anomalies-report')) {
      e.preventDefault();
      app.copyAnomaliesReport();
      return;
    }

    if (e.target.closest('#btn-copy-edge-cases')) {
      e.preventDefault();
      app.copyEdgeCases();
      return;
    }

    if (e.target.closest('#btn-copy-investigation-report')) {
      e.preventDefault();
      app.copyInvestigationReport();
      return;
    }

    const expandColBtn = e.target.closest('.stop-heatmap button.stop-heat-col-expand');
    if (expandColBtn) {
      e.preventDefault();
      const table = expandColBtn.closest('.stop-heatmap');
      if (table) {
        const expanded = table.classList.toggle('is-col-expanded');
        expandColBtn.setAttribute('aria-expanded', String(expanded));
      }
      return;
    }

    const heatCellBtn = e.target.closest('.stop-heatmap button.stop-heat-cell-btn[data-stop-idx][data-hour]');
    if (heatCellBtn) {
      e.preventDefault();
      const stopIdx = parseInt(heatCellBtn.dataset.stopIdx, 10);
      const hour = parseInt(heatCellBtn.dataset.hour, 10);
      app.openStopHourlyDrilldown(stopIdx, hour);
      return;
    }

    const stopHeaderBtn = e.target.closest('.stop-heatmap button.stop-heat-row-btn[data-stop-idx]');
    if (stopHeaderBtn) {
      e.preventDefault();
      const stopIdx = parseInt(stopHeaderBtn.dataset.stopIdx, 10);
      app.openStopHourlyDrilldown(stopIdx, null);
      return;
    }

    const colHeaderBtn = e.target.closest('.stop-heatmap button.stop-heat-col-btn[data-hour]');
    if (colHeaderBtn) {
      e.preventDefault();
      const hour = parseInt(colHeaderBtn.dataset.hour, 10);
      app.openHourSummaryDrilldown(hour);
      return;
    }

    const selectHourBtn = e.target.closest('button[data-select-drilldown-hour]');
    if (selectHourBtn) {
      e.preventDefault();
      const h = parseInt(selectHourBtn.dataset.selectDrilldownHour, 10);
      if (app._activeDrilldownStopIdx !== undefined && app._activeDrilldownStopIdx !== null) {
        app.openStopHourlyDrilldown(app._activeDrilldownStopIdx, h);
      }
      return;
    }

    const switchStopBtn = e.target.closest('button[data-switch-stop-idx]');
    if (switchStopBtn) {
      e.preventDefault();
      const stopIdx = parseInt(switchStopBtn.dataset.switchStopIdx, 10);
      const h = parseInt(switchStopBtn.dataset.switchHour, 10);
      app.openStopHourlyDrilldown(stopIdx, h);
      return;
    }

    if (e.target.closest('#btn-close-incident-drilldown')) {
      e.preventDefault();
      app.closeIncidentDrilldown();
      return;
    }

    if (e.target.closest('#stop-drilldown-close-btn') || e.target.id === 'stop-drilldown-modal-backdrop') {
      e.preventDefault();
      app.closeStopHourlyDrilldown();
    }
  }
}
