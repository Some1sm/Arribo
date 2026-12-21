/**
 * Observatori delegated event bindings and DOMContentLoaded bootstrap.
 */
(() => {
  'use strict';

  Object.assign(globalThis.ObservatoriApp.prototype, {
    bindEvents() {
      document.addEventListener('arribo:lang', () => this.onLangChange());
      // The Moventis scope follows the scraper's state (every minute while shown).
      if (this._moventisTimer) clearInterval(this._moventisTimer);
      this._moventisTimer = setInterval(async () => {
        if (this._moventisInFlight || document.hidden || document.body.dataset.dadesScope !== 'est') return;
        this._moventisInFlight = true;
        if (!this._moventisReq) this._moventisReq = new window.TransitRequest();
        try {
          const h = this.currentHours || 24;
          const m = await this._moventisReq.json(`/api/moventis?hours=${encodeURIComponent(h)}&includeVehicles=false`)
            .catch(() => null);
          if (!m || document.body.dataset.dadesScope !== 'est') return;
          this.moventisData = m;
          const cachedEntry = this._journalismCache?.get(String(h));
          if (cachedEntry) {
            cachedEntry.moventisData = m;
          }
          this.renderMovHealth(m);
          if (this.currentTab === 'journalism') {
            if (this.currentReport) {
              this.renderJournalismReport(this.currentReport);
            } else {
              const container = document.getElementById('journalism-content-container');
              if (container) this.renderMoventisScope(container, m);
            }
          } else if (this._renderedJournalism && this._renderedJournalism.key === String(h)) {
            this._renderedJournalism = null;
          }
        } finally {
          this._moventisInFlight = false;
        }
      }, 60000);
      window.addEventListener('pagehide', () => {
        this._moventisReq?.cancel();
        if (this._moventisTimer) {
          clearInterval(this._moventisTimer);
          this._moventisTimer = null;
        }
        if (this._incidentRetryTimer) {
          clearTimeout(this._incidentRetryTimer);
          this._incidentRetryTimer = null;
        }
      });
      document.addEventListener('arribo:scope', (e) => this.onScopeChange(e));

      // Refresh Button
      document.getElementById('btn-observatori-refresh')?.addEventListener('click', (e) => {
        e.preventDefault();
        this._clearReportCaches();
        this.loadActiveTab(true);
        this.fetchDataHealth();
      });

      // View tabs (Overview, Lines & Stops, GPS & Health, Termòmetre, Incidents, Monthly)
      document.querySelectorAll('#dades-view-tabs button').forEach(btn => {
        btn.addEventListener('click', (e) => {
          e.preventDefault();
          const v = btn.getAttribute('data-view') || btn.getAttribute('data-tab') || 'overview';
          this.setView(v);
        });
      });

      // Timeframe pills (24h, 48h, 7 dies)
      document.querySelectorAll('#journalism-timeframe-tabs button').forEach(btn => {
        btn.addEventListener('click', (e) => {
          e.preventDefault();
          const hours = parseInt(btn.getAttribute('data-hours') || '24', 10);
          this.currentHours = hours;
          if (this.currentTab !== 'journalism') {
            this.currentTab = 'journalism';
            this.currentView = 'overview';
          }
          this.syncToolbarUi();
          this.updateUrl();
          this.loadJournalismReport(this.currentHours);
        });
      });

      // Line pills (exact line filter, alongside the text search)
      document.getElementById('journalism-line-filter')?.addEventListener('click', (e) => {
        const pill = e.target.closest('[data-line-code]');
        if (!pill) return;
        this.lineCode = pill.getAttribute('data-line-code') || '';
        this.updateUrl();
        this.renderLineFilter();
        if (this.currentReport && this.currentTab === 'journalism') {
          this.renderJournalismReport(this.currentReport);
        }
      });

      // Search input (debounced to avoid full innerHTML rebuild on every keystroke)
      const searchInput = document.getElementById('journalism-search-input');
      searchInput?.addEventListener('input', (e) => {
        this.filterText = e.target.value;
        clearTimeout(this._searchDebounce);
        this._searchDebounce = setTimeout(() => {
          this.updateUrl();
          if (this.currentReport && this.currentTab === 'journalism') {
            this.renderJournalismReport(this.currentReport);
          }
        }, 200);
      });

      // Event delegation for table sorting and pagination
      const mainContainer = document.querySelector('.observatori-page-container');
      mainContainer?.addEventListener('click', (e) => {
        // Scope notice: return to Mataró Bus or dismiss
        if (e.target.closest('[data-scope-return-bus]')) {
          e.preventDefault();
          document.dispatchEvent(new CustomEvent('arribo:set-scope', { detail: { scope: 'mataro' } }));
          return;
        }
        if (e.target.closest('[data-scope-notice-dismiss]')) {
          e.preventDefault();
          this._clearScopeNotice?.();
          return;
        }

        // Jump to an operator's scope from Comparison table, Health Strip, or Scorecard
        const jumpScopeEl = e.target.closest('[data-jump-scope]');
        if (jumpScopeEl) {
          e.preventDefault();
          const targetScope = jumpScopeEl.getAttribute('data-jump-scope');
          if (targetScope) {
            if (this.currentView === 'signal') this.setView('overview');
            document.dispatchEvent(new CustomEvent('arribo:set-scope', { detail: { scope: targetScope } }));
            window.scrollTo({ top: 0, behavior: 'smooth' });
          }
          return;
        }

        // Lines table pagination
        const linesLimitBtn = e.target.closest('[data-lines-limit]');
        if (linesLimitBtn) {
          e.preventDefault();
          this.linesLimit = parseInt(linesLimitBtn.getAttribute('data-lines-limit') || '15', 10);
          if (this.currentReport && this.currentTab === 'journalism') {
            this.renderJournalismReport(this.currentReport);
          }
          return;
        }

        // Tier filter in Rankings (measured only vs all incl. predicted)
        const tierBtn = e.target.closest('[data-ranking-tier]');
        if (tierBtn) {
          e.preventDefault();
          const nextTier = tierBtn.getAttribute('data-ranking-tier');
          if (nextTier === 'measured' || nextTier === 'all') {
            this.rankingTierFilter = nextTier;
            if (this.currentReport && this.currentTab === 'journalism') {
              this.renderJournalismReport(this.currentReport);
            }
          }
          return;
        }

        // Min-visits noise filter toggle in Rankings
        const minVisBtn = e.target.closest('[data-toggle-min-visits]');
        if (minVisBtn) {
          e.preventDefault();
          this.minVisitsOnly = minVisBtn.getAttribute('data-toggle-min-visits') === '1';
          if (this.currentReport && this.currentTab === 'journalism') {
            this.renderJournalismReport(this.currentReport);
          }
          return;
        }

        // Sorting
        const sortBtn = e.target.closest('button[data-sort-table][data-sort-key]');
        if (sortBtn) {
          e.preventDefault();
          const tableKey = sortBtn.getAttribute('data-sort-table');
          const colKey = sortBtn.getAttribute('data-sort-key');
          this.handleJournalismSort(tableKey, colKey);
          return;
        }

        // Worst stops limits
        const limitBtn = e.target.closest('[data-worst-limit]');
        if (limitBtn) {
          e.preventDefault();
          const limit = parseInt(limitBtn.getAttribute('data-worst-limit') || '10', 10);
          this.setWorstStopsLimit(limit);
          return;
        }

        // Stop filter mode toggle (bottlenecks vs all)
        const stopModeBtn = e.target.closest('[data-toggle-stop-mode]');
        if (stopModeBtn) {
          e.preventDefault();
          const mode = stopModeBtn.getAttribute('data-toggle-stop-mode');
          if (mode === 'all' || mode === 'bottlenecks') {
            this.stopFilterMode = mode;
            this.updateUrl();
            if (this.currentReport && this.currentTab === 'journalism') {
              this.renderJournalismReport(this.currentReport);
            }
          }
          return;
        }

        // Incident pills: hours
        const hoursPill = e.target.closest('[data-incident-hours]');
        if (hoursPill) {
          e.preventDefault();
          const h = parseInt(hoursPill.dataset.incidentHours, 10) || 168;
          this.openDelayIncidentsView(this._currentIncidentLine || 'all', h, this._currentIncidentMode || 'top');
          return;
        }

        // Incident pills: line
        const linePill = e.target.closest('[data-incident-line]');
        if (linePill) {
          e.preventDefault();
          const line = linePill.dataset.incidentLine;
          this.openDelayIncidentsView(line, this._currentIncidentHours || 168, this._currentIncidentMode || 'top');
          return;
        }

        // Incident mode tabs (top vs investigation vs trips)
        const tabBtn = e.target.closest('[data-incident-tab]');
        if (tabBtn) {
          e.preventDefault();
          const mode = tabBtn.dataset.incidentTab;
          this._currentIncidentMode = mode;
          if (this.lastIncidentData) {
            this.switchIncidentSubTab(mode);
          } else {
            this.openDelayIncidentsView(this._currentIncidentLine || 'all', this._currentIncidentHours || 168, mode);
          }
          return;
        }

        // Locate stop on main map
        const locateBtn = e.target.closest('[data-locate-stop]');
        if (locateBtn) {
          e.preventDefault();
          const stopName = locateBtn.dataset.locateStop;
          const stopId = locateBtn.dataset.locateStopId;
          const lineCode = locateBtn.dataset.locateLine;
          const targetStop = stopId || stopName;
          window.location.href = this.buildLocateStopUrl(lineCode, targetStop);
          return;
        }

        // Investigate incident: open forensic drill-down panel
        const investigateBtn = e.target.closest('[data-investigate-stop]');
        if (investigateBtn) {
          e.preventDefault();
          const line = investigateBtn.dataset.investigateLine;
          const stop = investigateBtn.dataset.investigateStop;
          const vehicle = investigateBtn.dataset.investigateVehicle || '';
          const at = investigateBtn.dataset.investigateAt ? Number(investigateBtn.dataset.investigateAt) : undefined;
          this.openIncidentDrilldown(line, stop, at, vehicle);
          return;
        }

        // Copy anomalies report to clipboard
        const copyBtn = e.target.closest('#btn-copy-anomalies-report');
        if (copyBtn) {
          e.preventDefault();
          this.copyAnomaliesReport();
          return;
        }

        // Copy the edge-case debug table as tab-separated text
        const copyEdgeBtn = e.target.closest('#btn-copy-edge-cases');
        if (copyEdgeBtn) {
          e.preventDefault();
          this.copyEdgeCases();
          return;
        }

        // Copy investigation report to clipboard
        const copyInvBtn = e.target.closest('#btn-copy-investigation-report');
        if (copyInvBtn) {
          e.preventDefault();
          this.copyInvestigationReport();
          return;
        }

        // Stop Heatmap: mobile toggle to expand/collapse the sticky stop-name column horizontally
        const expandColBtn = e.target.closest('.stop-heatmap button.stop-heat-col-expand');
        if (expandColBtn) {
          e.preventDefault();
          const table = expandColBtn.closest('.stop-heatmap');
          if (table) {
            const expanded = table.classList.toggle('is-col-expanded');
            const expandLabel = this.t('dades.heatColExpand');
            const collapseLabel = this.t('dades.heatColCollapse');
            const controlsId = table.id || expandColBtn.getAttribute('aria-controls') || '';
            if (window.__ArriboShared?.syncDisclosureButton) {
              window.__ArriboShared.syncDisclosureButton(expandColBtn, {
                expanded,
                expandLabel,
                collapseLabel,
                controlsId
              });
            } else {
              const label = expanded ? collapseLabel : expandLabel;
              expandColBtn.setAttribute('aria-expanded', String(expanded));
              expandColBtn.setAttribute('aria-label', label);
              expandColBtn.setAttribute('title', label);
              if (controlsId) expandColBtn.setAttribute('aria-controls', controlsId);
            }
          }
          return;
        }

        // Stop Heatmap: click cell button to open stop drilldown menu with that hour highlighted
        const heatCellBtn = e.target.closest('.stop-heatmap button.stop-heat-cell-btn[data-stop-idx][data-hour]');
        if (heatCellBtn) {
          e.preventDefault();
          const stopIdx = parseInt(heatCellBtn.dataset.stopIdx, 10);
          const hour = parseInt(heatCellBtn.dataset.hour, 10);
          this.openStopHourlyDrilldown(stopIdx, hour);
          return;
        }

        // Stop Heatmap: click stop row header button to open stop drilldown menu
        const stopHeaderBtn = e.target.closest('.stop-heatmap button.stop-heat-row-btn[data-stop-idx]');
        if (stopHeaderBtn) {
          e.preventDefault();
          const stopIdx = parseInt(stopHeaderBtn.dataset.stopIdx, 10);
          this.openStopHourlyDrilldown(stopIdx, null);
          return;
        }

        // Stop Heatmap: click column header button to open hourly summary ranking
        const colHeaderBtn = e.target.closest('.stop-heatmap button.stop-heat-col-btn[data-hour]');
        if (colHeaderBtn) {
          e.preventDefault();
          const hour = parseInt(colHeaderBtn.dataset.hour, 10);
          this.openHourSummaryDrilldown(hour);
          return;
        }

        // Close incident forensic drill-down panel
        if (e.target.closest('#btn-close-incident-drilldown')) {
          e.preventDefault();
          this.closeIncidentDrilldown();
          return;
        }
      });

      // Delegated clicks inside the hoisted stop/hour drilldown modal
      const drilldownBackdrop = document.getElementById('stop-drilldown-modal-backdrop');
      drilldownBackdrop?.addEventListener('click', (e) => {
        if (e.target === drilldownBackdrop || e.target.closest('#stop-drilldown-close-btn')) {
          e.preventDefault();
          this.closeStopHourlyDrilldown();
          return;
        }

        // Inside drilldown modal: click another hour button to switch highlight
        const selectHourBtn = e.target.closest('button[data-select-drilldown-hour]');
        if (selectHourBtn) {
          e.preventDefault();
          const h = parseInt(selectHourBtn.dataset.selectDrilldownHour, 10);
          if (this._activeDrilldownStopIdx !== undefined && this._activeDrilldownStopIdx !== null) {
            this.openStopHourlyDrilldown(this._activeDrilldownStopIdx, h);
          }
          return;
        }

        // Inside hour summary modal: click a stop button to switch to that stop's detail
        const switchStopBtn = e.target.closest('button[data-switch-stop-idx]');
        if (switchStopBtn) {
          e.preventDefault();
          const stopIdx = parseInt(switchStopBtn.dataset.switchStopIdx, 10);
          const h = parseInt(switchStopBtn.dataset.switchHour, 10);
          this.openStopHourlyDrilldown(stopIdx, h);
        }
      });

      // Checkbox toggle: group stops by line & hourly operator selector
      mainContainer?.addEventListener('change', (e) => {
        const target = e.target;
        if (target && target.id === 'observatori-group-by-line') {
          this.groupByLine = !!target.checked;
          this.updateUrl();
          if (this.currentReport && this.currentTab === 'journalism') {
            this.renderJournalismReport(this.currentReport);
          }
        } else if (target && target.id === 'dades-hourly-op-select') {
          this.hourlyOp = target.value || 'mataro';
          if (this.currentReport && this.currentTab === 'journalism') {
            this.renderJournalismReport(this.currentReport);
          }
        }
      });

      // Close inline incident forensic drill-down panel on Escape
      document.addEventListener('keydown', (e) => {
        if (e.key !== 'Escape' || e.defaultPrevented) return;
        if (window.TransitUtils?.ModalFocusManager?.isOpen?.()) return;
        const incPanel = document.getElementById('incident-drilldown-panel');
        if (this.isIncidentDrilldownOpen(incPanel)) {
          e.preventDefault?.();
          this.closeIncidentDrilldown();
        }
      });

      // Keyboard support for ARIA tablists (sort headers, heatmap cells and drilldown
      // triggers use native <button type="button"> controls with built-in Enter/Space)
      mainContainer?.addEventListener('keydown', (e) => {
        if (e.key === 'ArrowLeft' || e.key === 'ArrowRight' || e.key === 'Home' || e.key === 'End') {
          this._handleTablistKeydown(e);
        }
      });
    },

    buildLocateStopUrl(lineCode, targetStop) {
      const rawLine = String(lineCode || '').trim();
      const base = `/?line=${encodeURIComponent(rawLine)}&stop=${encodeURIComponent(String(targetStop || ''))}`;
      const mataroMatch = /^L?(\d+)$/i.exec(rawLine);
      return mataroMatch ? `${base}#l${mataroMatch[1]}` : base;
    },

    isIncidentDrilldownOpen(panel = document.getElementById('incident-drilldown-panel')) {
      return Boolean(panel && !panel.hidden && !panel.classList?.contains('u-hidden') && panel.style.display !== 'none');
    },

    _focusActiveIncidentSubTab() {
      const container = document.getElementById('journalism-incidents-container');
      const activeTab = container?.querySelector?.('.incident-view-mode-tab.active, .incident-view-mode-tab[aria-selected="true"]')
        || document.querySelector?.('.incident-view-mode-tab.active, .incident-view-mode-tab[aria-selected="true"]');
      if (activeTab && typeof activeTab.focus === 'function') {
        activeTab.focus();
        return activeTab;
      }
      return null;
    },

    _rerenderIncidentsOnLangChange() {
      const prevPanel = document.getElementById('incident-drilldown-panel');
      const activeEl = document.activeElement;
      const wasInDrilldown = Boolean(prevPanel && activeEl && typeof prevPanel.contains === 'function' && prevPanel.contains(activeEl));
      const focusedId = wasInDrilldown && activeEl?.id ? activeEl.id : null;

      this.renderDelayIncidentsView(
        this.lastIncidentData,
        this._currentIncidentLine || 'all',
        this._currentIncidentHours || 168,
        this._currentIncidentMode || 'top'
      );

      if (this._lastIncidentInspect) {
        this._renderIncidentDrilldown(
          this._lastIncidentInspect.data,
          this._lastIncidentInspect.lineCode,
          this._lastIncidentInspect.stopName,
          false
        );
        if (wasInDrilldown) {
          const target = (focusedId && document.getElementById(focusedId))
            || document.getElementById('incident-drilldown-title');
          if (target && typeof target.focus === 'function') {
            target.focus({ preventScroll: true });
          } else {
            this._focusActiveIncidentSubTab();
          }
        }
      } else if (wasInDrilldown) {
        this._focusActiveIncidentSubTab();
      }
    }
  });

  // Instantiate standalone Observatori application on DOM load
  window.addEventListener('DOMContentLoaded', () => {
    window.observatoriApp = new globalThis.ObservatoriApp();
    // Provenance only; never blocks or fails the page.
    window.TransitUtils?.showSeasonPill?.();
  });
})();
