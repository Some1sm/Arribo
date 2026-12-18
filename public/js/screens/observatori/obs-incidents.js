/**
 * Observatori incidents loader, KPIs, top/investigation/trips views.
 */
(() => {
  'use strict';

  Object.assign(globalThis.ObservatoriApp.prototype, {
    openDelayIncidentsTab(lineCode = 'all', force = false) {
      const incidentsContainer = document.getElementById('journalism-incidents-container');
      const termometreContainer = document.getElementById('journalism-termometre-container');
      const contentContainer = document.getElementById('journalism-content-container');
      const searchBarWrap = document.getElementById('journalism-search-bar-wrap');

      if (searchBarWrap) searchBarWrap.style.display = 'none';
      this.renderLineFilter();
      if (contentContainer) contentContainer.style.display = 'none';
      if (termometreContainer) termometreContainer.style.display = 'none';
      const monthlyContainer = document.getElementById('journalism-monthly-container');
      if (monthlyContainer) monthlyContainer.style.display = 'none';
      if (incidentsContainer) incidentsContainer.style.display = 'block';
      this.showGpsGaps(false);

      const hours = this._currentIncidentHours || 168;
      this.openDelayIncidentsView(lineCode, hours, this._currentIncidentMode || 'top', 0, force);
    },

    async openDelayIncidentsView(lineCode = 'all', hours = 168, viewMode = 'top', retryCount = 0, forceRefresh = false) {
      if (this._incidentRetryTimer) {
        clearTimeout(this._incidentRetryTimer);
        this._incidentRetryTimer = null;
      }
      this._currentIncidentLine = lineCode;
      this._currentIncidentHours = hours;
      this._currentIncidentMode = viewMode;

      const container = document.getElementById('journalism-incidents-container');
      if (!container) return;

      const seq = (this._incidentSeq = (this._incidentSeq || 0) + 1);
      this._incidentAbort?.abort();

      // Cache key intentionally excludes viewMode because all three incident sub-tabs render from the same payload.
      const cacheKey = `${lineCode}:${hours}`;
      if (!forceRefresh && retryCount === 0 && this._incidentCache) {
        const cached = this._incidentCache.get(cacheKey);
        if (cached && (Date.now() - cached.timestamp < 45000)) {
          container.setAttribute('aria-busy', 'false');
          this.lastIncidentData = cached.data;
          this.renderDelayIncidentsView(cached.data, lineCode, hours, viewMode);
          return;
        }
      }

      const cleanLabel = (lineCode === 'all' || lineCode === 'ALL') ? this.t('dades.incWholeNetwork') : lineCode;
      const retryMsg = retryCount > 0 ? this.t('dades.incRetrying') : '';
      container.setAttribute('aria-busy', 'true');
      container.innerHTML = `
        <div class="inc-loading-box">
          <span class="loading-spinner-inline inc-loading-spinner"></span>
          <div class="inc-loading-title">${this.esc(this.t('dades.incLoadingTitle'))}</div>
          <div class="inc-loading-sub">${this.esc(this.t('dades.incLoadingSub', { target: cleanLabel, retry: retryMsg }))}</div>
        </div>
      `;

      this._incidentAbort = new AbortController();
      let scheduledRetry = false;
      const handleLoadFailure = () => {
        if (retryCount === 0) {
          scheduledRetry = true;
          this._incidentRetryTimer = setTimeout(() => {
            this._incidentRetryTimer = null;
            if (seq === this._incidentSeq) this.openDelayIncidentsView(lineCode, hours, viewMode, 1, forceRefresh);
          }, 2000);
          return;
        }
        this.renderIncidentErrorState(container, lineCode, hours, viewMode);
      };
      try {
        const cleanLine = encodeURIComponent(lineCode);
        const res = await fetch(`/api/analytics/incidents?line=${cleanLine}&hours=${hours}&limit=30&minDelay=5`, { signal: this._incidentAbort.signal }).then(r => r.json());
        if (seq !== this._incidentSeq) return;
        if (res && res.success) {
          if (this._incidentCache) {
            this._incidentCache.set(cacheKey, { data: res, timestamp: Date.now() });
            if (this._incidentCache.size > 30) {
              this._incidentCache.delete(this._incidentCache.keys().next().value);
            }
          }
          this.lastIncidentData = res;
          this.renderDelayIncidentsView(res, lineCode, hours, viewMode);
        } else {
          handleLoadFailure();
        }
      } catch (err) {
        if (err?.name === 'AbortError' || seq !== this._incidentSeq) return;
        handleLoadFailure();
      } finally {
        if (seq === this._incidentSeq && !scheduledRetry) {
          container.setAttribute('aria-busy', 'false');
        }
      }
    },

    _renderIncidentDataQualityBanner(s) {
      const q = s.dataQuality || {};
      if (!q.totalRawRows && !q.rowsWithoutVehicleId) return '';
      return `
        <div class="inc-dq-banner">
          <div class="inc-dq-layout">
            <div>
              <div class="inc-dq-title">${this.esc(this.t('dades.dqTitle'))}</div>
              <div class="inc-dq-body">
                ${this.t('dades.dqBody', {
                  raw: this.esc(this._fmtCount(s.rawSamplesOverThreshold ?? s.totalRecordedIncidents)),
                  worst: s.worstBasis === 'visits' ? this.t('dades.dqWorstVisits') : '',
                  listed: s.listedCommercialEpisodes !== undefined ? this.esc(this.t('dades.dqListed', { n: this._fmtCount(s.listedCommercialEpisodes), limit: s.commercialEpisodeLimit })) : ''
                })}
              </div>
              <div class="inc-dq-note">
                ${q.episodesNote ? this.esc(q.episodesNote) : ''}
              </div>
              ${(s.nonRealtimeSampleCount || 0) > 0 ? `
                <div class="inc-dq-note">
                  ${this.t('dades.dqNonRt', { n: this.esc(this._fmtCount(s.nonRealtimeSampleCount)), pct: this.esc(s.nonRealtimeSamplePct) })}
                </div>
              ` : ''}
            </div>
            <div class="inc-dq-meta">
              ${this.esc(this.t('dades.dqRawCount', { n: this._fmtCount(q.totalRawRows) }))}<br>
              ${this.esc(this.t('dades.dqNoVeh', { n: this._fmtCount(q.rowsWithoutVehicleId) }))}<br>
              ${this.esc(this.t('dades.dqNoProv', { n: this._fmtCount(q.rowsWithoutProvenance) }))}<br>
              ${this.esc(this.t('dades.dqEpisodes', { n: this._fmtCount(q.distinctEpisodes), gap: q.episodeGapMinutes ? this.t('dades.dqGapMin', { m: q.episodeGapMinutes }) : '' }))}
            </div>
          </div>
        </div>
      `;
    },

    _fmtCount(n) {
      return (Number(n) || 0).toLocaleString(this.locale());
    },

    renderIncidentErrorState(container, lineCode, hours, viewMode) {
      container.innerHTML = `
        <div class="inc-error-card">
          <div class="inc-error-icon">⏱️</div>
          <div class="inc-error-title">${this.esc(this.t('dades.incErrTitle', { h: hours }))}</div>
          <p class="inc-error-text">
            ${this.esc(this.t('dades.incErrText'))}
          </p>
          <button type="button" class="btn-primary" id="btn-retry-incidents-tab">
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="23 4 23 10 17 10"/><path d="M20.49 15a9 9 0 1 1-2.12-9.36L23 10"/></svg>
            <span>${this.esc(this.t('dades.incErrRetry'))}</span>
          </button>
        </div>
      `;
      document.getElementById('btn-retry-incidents-tab')?.addEventListener('click', (e) => {
        e.preventDefault();
        const cacheKey = `${lineCode}:${hours}`;
        this._incidentCache?.delete(cacheKey);
        this.openDelayIncidentsView(lineCode, hours, viewMode, 0, true);
      });
    },

    _formatIncidentBusBadge(vehicleId) {
      if (!vehicleId) return '';
      const clean = String(vehicleId)
        .replace(/^mataro_\w+_/i, '')
        .replace(/^c10_\w+_/i, '')
        .replace(/^AMB-/i, '')
        .trim();
      if (!clean || clean.toLowerCase() === 'bus') return '';
      return `<span class="bus-id-badge" title="${this.esc(this.t('dades.incVehBadgeTitle', { id: vehicleId }))}">[ #${this.esc(clean)} ]</span>`;
    },

    _renderIncidentDrilldownPanel() {
      return `
        <div id="incident-drilldown-panel" class="drilldown-panel u-hidden">
          <div class="drilldown-layout">
            <div class="drilldown-main">
              <div class="drilldown-header">
                <h3 class="drilldown-title" id="incident-drilldown-title" tabindex="-1">${this.esc(this.t('dades.invPanelTitle'))}</h3>
                <button type="button" class="btn-icon drilldown-close-btn" id="btn-close-incident-drilldown" aria-label="${this.esc(this.t('dades.modalCloseAria'))}">&times;</button>
              </div>
              <div id="drilldown-content">${this.esc(this.t('dades.invPanelPrompt'))}</div>
            </div>
            <aside class="drilldown-aside" aria-label="${this.esc(this.t('dades.invAsideAria'))}">
              <h4 class="drilldown-aside-title">${this.esc(this.t('dades.invAsideAria'))}</h4>
              <div id="drilldown-summary"></div>
            </aside>
          </div>
        </div>
      `;
    },

    renderDelayIncidentsView(data, selectedLine = 'all', selectedHours = 168, activeTab = 'top') {
      const container = document.getElementById('journalism-incidents-container');
      if (!container || !data) return;
      this.lastIncidentData = data;

      const s = data.summary || {};
      const topList = data.topIncidents || [];
      const investigationList = data.investigationIncidents || [];
      const anomaliesList = data.telemetryAnomalies || [];
      const tripsList = data.incidentTrips || [];

      const tabPanelHtml = activeTab === 'top'
        ? this._renderIncidentTopTab(s, topList, investigationList, anomaliesList, selectedHours)
        : activeTab === 'investigation'
          ? `${this._renderInvestigationSection(investigationList, selectedHours, { standalone: true })}${this._renderIncidentDrilldownPanel()}`
          : this._renderIncidentTripsTab(tripsList);

      container.innerHTML = `
        ${this._renderIncidentHeaderAndKpis(s, topList, investigationList, anomaliesList, tripsList, selectedLine, selectedHours, activeTab)}

        <!-- View Content Partition -->
        <div id="incident-tab-panel" role="tabpanel">
          ${tabPanelHtml}
        </div>

        ${this._renderEdgeCaseTable(data)}
      `;
      this.initObservatoriTableScrolls();
    }
  });
})();
