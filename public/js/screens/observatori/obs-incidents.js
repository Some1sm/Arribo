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
        <div style="text-align:center; padding:3rem 1rem; color:var(--text-muted);">
          <span class="loading-spinner-inline" style="width:24px; height:24px; border-width:3px; margin-bottom:0.75rem;"></span>
          <div style="font-weight:700; font-size:0.95rem; color:var(--text-primary); margin-top:0.5rem;">${this.esc(this.t('dades.incLoadingTitle'))}</div>
          <div style="font-size:0.8rem; margin-top:0.25rem;">${this.esc(this.t('dades.incLoadingSub', { target: cleanLabel, retry: retryMsg }))}</div>
        </div>
      `;

      this._incidentAbort = new AbortController();
      let scheduledRetry = false;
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
          if (retryCount === 0) {
            scheduledRetry = true;
            this._incidentRetryTimer = setTimeout(() => {
              this._incidentRetryTimer = null;
              if (seq === this._incidentSeq) this.openDelayIncidentsView(lineCode, hours, viewMode, 1, forceRefresh);
            }, 2000);
            return;
          }
          this.renderIncidentErrorState(container, lineCode, hours, viewMode);
        }
      } catch (err) {
        if (err?.name === 'AbortError' || seq !== this._incidentSeq) return;
        if (retryCount === 0) {
          scheduledRetry = true;
          this._incidentRetryTimer = setTimeout(() => {
            this._incidentRetryTimer = null;
            if (seq === this._incidentSeq) this.openDelayIncidentsView(lineCode, hours, viewMode, 1, forceRefresh);
          }, 2000);
          return;
        }
        this.renderIncidentErrorState(container, lineCode, hours, viewMode);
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
        <div style="background:rgba(251,191,36,0.07); border:1px solid rgba(251,191,36,0.25); border-radius:12px; padding:0.85rem 1rem; margin-bottom:1.25rem;">
          <div style="display:flex; justify-content:space-between; align-items:flex-start; gap:0.75rem; flex-wrap:wrap;">
            <div>
              <div style="font-size:0.78rem; font-weight:800; color:var(--accent-warning);">${this.esc(this.t('dades.dqTitle'))}</div>
              <div style="font-size:0.76rem; color:var(--text-secondary); margin-top:0.2rem; line-height:1.5;">
                ${this.t('dades.dqBody', {
                  raw: this.esc(this._fmtCount(s.rawSamplesOverThreshold ?? s.totalRecordedIncidents)),
                  worst: s.worstBasis === 'visits' ? this.t('dades.dqWorstVisits') : '',
                  listed: s.listedCommercialEpisodes !== undefined ? this.esc(this.t('dades.dqListed', { n: this._fmtCount(s.listedCommercialEpisodes), limit: s.commercialEpisodeLimit })) : ''
                })}
              </div>
              <div style="font-size:0.76rem; color:var(--text-secondary); margin-top:0.35rem; line-height:1.5;">
                ${q.episodesNote ? this.esc(q.episodesNote) : ''}
              </div>
              ${(s.nonRealtimeSampleCount || 0) > 0 ? `
                <div style="font-size:0.76rem; color:var(--text-secondary); margin-top:0.35rem; line-height:1.5;">
                  ${this.t('dades.dqNonRt', { n: this.esc(this._fmtCount(s.nonRealtimeSampleCount)), pct: this.esc(s.nonRealtimeSamplePct) })}
                </div>
              ` : ''}
            </div>
            <div style="font-size:0.74rem; color:var(--text-muted); text-align:right;">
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
        <div style="background:var(--bg-surface); border:1px solid var(--border-subtle); border-radius:12px; padding:2.5rem 1.5rem; text-align:center; color:var(--text-muted); max-width:540px; margin:2rem auto;">
          <div style="font-size:2rem; margin-bottom:0.6rem;">⏱️</div>
          <div style="font-weight:700; font-size:1.05rem; color:var(--text-primary); margin-bottom:0.4rem;">${this.esc(this.t('dades.incErrTitle', { h: hours }))}</div>
          <p style="font-size:0.82rem; margin:0 0 1.25rem 0; line-height:1.45;">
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

    _renderIncidentRow(inc, index, options = {}) {
      const lColor = this.getLineColor(inc.lineCode);
      const delayColor = options.delayColor || 'var(--accent-scheduled)';
      const gpsTooltipKey = options.gpsTooltipKey || 'dades.incSigTipGps';
      const estTooltipKey = options.estTooltipKey || 'dades.incSigTipEst';
      const signalTooltip = inc.isRealTime ? this.t(gpsTooltipKey) : this.t(estTooltipKey);
      const stopHtml = options.stopHtml !== undefined ? options.stopHtml : this.esc(inc.stopName);
      const contextHtml = options.contextHtml !== undefined
        ? options.contextHtml
        : `<span style="color:var(--text-muted);">${this.esc(inc.trafficTag || '')}</span>`;
      const showActions = options.showActions !== false;
      const actionsHtml = showActions ? `
        <button type="button" class="btn-locate-incident-stop" data-locate-line="${this.esc(inc.lineCode)}" data-locate-stop="${this.esc(inc.stopName)}" data-locate-stop-id="${this.esc(inc.stopId || '')}" title="${this.esc(this.t('dades.incLocateTip'))}">
          <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polygon points="1 6 1 22 8 18 16 22 23 18 23 2 16 6 8 2 1 6"/><line x1="8" y1="2" x2="8" y2="18"/><line x1="16" y1="6" x2="16" y2="22"/></svg>
          <span>${this.esc(this.t('dades.incColMap'))}</span>
        </button>
        <button type="button" class="btn-investigate-incident" data-investigate-line="${this.esc(inc.lineCode)}" data-investigate-stop="${this.esc(inc.stopName)}" data-investigate-vehicle="${this.esc(inc.vehicleId || '')}" data-investigate-at="${inc.timestamp || ''}" title="${this.esc(this.t('dades.incBtnInvTip'))}">
          <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="11" cy="11" r="7"/><path d="M21 21l-4.3-4.3"/><line x1="11" y1="8" x2="11" y2="14"/><line x1="8" y1="11" x2="14" y2="11"/></svg>
          <span>${this.esc(this.t('dades.incBtnInv'))}</span>
        </button>
      ` : (options.actionsFallbackHtml || '');

      return `
        <tr>
          <td style="font-weight:700; color:var(--text-muted); text-align:center;">${inc.rank || (index + 1)}</td>
          <td style="font-weight:800; color:${delayColor}; white-space:nowrap;">+${inc.delayMins} min</td>
          <td>
            <div style="display:inline-flex; align-items:center; gap:5px; flex-wrap:wrap;">
              <span style="background:${lColor}; color:${this.chipInk(lColor)}; padding:0.15rem 0.45rem; border-radius:5px; font-weight:800; font-size:0.75rem;">${this.esc(inc.lineCode)}</span>
              ${this._formatIncidentBusBadge(inc.vehicleId)}
            </div>
          </td>
          <td style="font-weight:600; color:var(--text-primary);">
            ${stopHtml}
          </td>
          <td style="color:var(--text-secondary); white-space:nowrap; font-size:0.8rem;">
            ${this.esc(inc.formattedDate || '')}
          </td>
          <td style="white-space:nowrap; font-size:0.78rem;">
            ${contextHtml}
          </td>
          <td style="text-align:center; white-space:nowrap;">
            <span class="signal-badge ${inc.isRealTime ? 'gps' : 'estimated'}" title="${this.esc(signalTooltip)}">
              <span class="dot"></span>
              <span>${this.esc(this.t(inc.isRealTime ? 'dades.viewSignalCompact' : 'dades.sigEst'))}</span>
            </span>
          </td>
          <td style="text-align:center; white-space:nowrap;">
            ${actionsHtml}
          </td>
        </tr>
      `;
    },

    _renderInvestigationSection(investigationList, selectedHours, options = {}) {
      const wrapperStyle = options.standalone ? ' style="margin-bottom:1.5rem;"' : '';
      const statusBadgeHtml = `
        <span style="background:rgba(244,63,94,0.15); color:var(--accent-danger); padding:0.2rem 0.5rem; border-radius:6px; font-weight:700; font-size:0.72rem; display:inline-flex; align-items:center; gap:4px;">
          ${this.esc(this.t('dades.incStatusPending'))}
        </span>
      `;
      return `
        <div class="inc-investigation-section" id="section-investigation-incidents"${wrapperStyle}>
          <div style="display:flex; justify-content:space-between; align-items:flex-start; flex-wrap:wrap; gap:0.75rem; margin-bottom:0.85rem;">
            <div>
              <span class="chip chip-plain chip-danger">${this.esc(this.t('dades.incInvBadge'))}</span>
              <h4 style="font-size:1.15rem; font-weight:800; color:var(--text-primary); margin:0.35rem 0 0.2rem 0;">
                ${this.esc(this.t('dades.incInvTitle', { n: investigationList.length }))}
              </h4>
              <p style="font-size:0.78rem; color:var(--text-muted); margin:0; max-width:760px; line-height:1.45;">
                ${this.t('dades.incInvDesc')}
              </p>
            </div>
            ${investigationList.length > 0 ? `
              <button type="button" class="btn-report-action btn-report-investigation" id="btn-copy-investigation-report" title="${this.esc(this.t('dades.incInvCopyTip'))}">
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="9" y="9" width="13" height="13" rx="2" ry="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
                <span>${this.esc(this.t('dades.incInvCopyBtn'))}</span>
              </button>
            ` : ''}
          </div>

          ${investigationList.length === 0 ? `
            <div style="background:var(--bg-surface); border:1px solid var(--border-subtle); border-radius:10px; padding:1.5rem; text-align:center; color:var(--text-muted); font-size:0.85rem;">
              ${this.esc(this.t('dades.incInvEmpty', { h: selectedHours }))}
            </div>
          ` : `
            ${this.renderAccessibleTable({
              className: 'observatori-table',
              caption: this.t('dades.incInvTitle', { n: investigationList.length }),
              columns: [
                { label: '#', style: 'width:45px; text-align:center;' },
                this.t('dades.incColDelaySent'),
                this.t('dades.contrastColLine'),
                this.t('dades.incColStop'),
                this.t('dades.incColDateTime'),
                this.t('dades.incColStatus'),
                { label: this.t('dades.invColSignal'), style: 'text-align:center; cursor:help;', title: this.t('dades.incColSignalTip') },
                { label: this.t('dades.incColMap'), style: 'text-align:center;' }
              ],
              rowsHtml: investigationList.map((inc, i) => this._renderIncidentRow(inc, i, {
                delayColor: 'var(--accent-danger)',
                contextHtml: statusBadgeHtml,
                gpsTooltipKey: 'dades.incSigTipGps',
                estTooltipKey: 'dades.incSigTipEstShort'
              })).join(''),
              scrollable: true
            })}
          `}
        </div>
      `;
    },

    _renderIncidentDrilldownPanel() {
      return `
        <div id="incident-drilldown-panel" class="drilldown-panel" style="display:none;">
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
      const activeLineNorm = String(selectedLine || 'all').toUpperCase();
      const linesCatalog = ['L1', 'L2', 'L3', 'L4', 'L5', 'L6', 'L7', 'L8'];

      // The headline maximum is the true maximum over the whole window. The
      // commercial tier is only delays < 25 min, so when every recorded delay sits
      // in the investigation tier the commercial figure is UNKNOWN (null) — it must
      // not be coerced to 0, which used to render "+0 min" as the maximum service
      // delay while real 30-minute delays were on screen.
      // An empty window reports null, and null is not zero. `Number(null) || 0`
      // turned "no delays recorded" into a headline of "0 min" - a claim that the
      // worst service delay in the window was zero minutes, which is exactly the
      // fabricated-confidence reading this panel exists to eliminate.
      const trueMaxDelay = (s.maxDelayMins === null || s.maxDelayMins === undefined
        || !Number.isFinite(Number(s.maxDelayMins))) ? null : Number(s.maxDelayMins);
      const commercialMax = (s.maxCommercialDelayMins === null || s.maxCommercialDelayMins === undefined
        || !Number.isFinite(Number(s.maxCommercialDelayMins)))
        ? null : Number(s.maxCommercialDelayMins);
      const maxFromInvestigation = s.maxDelayIsFromInvestigationTier === true
        || (commercialMax === null && trueMaxDelay !== null && trueMaxDelay >= 25);
      // A window can hold only mid-range delays: then the commercial max is
      // measured, the investigation tier is empty, and maxFromInvestigation is
      // false. It can also hold no delays at all. Either way the "else" caption
      // must not interpolate a null into "+null min".
      const commercialMaxCaption = commercialMax === null
        ? (trueMaxDelay === null ? this.t('dades.incCommMaxEmpty') : this.t('dades.incCommMaxUnmeasured'))
        : `+${commercialMax} min`;
      const maxDelayValue = trueMaxDelay === null
        ? '—'
        : `${trueMaxDelay > 0 ? '+' : ''}${trueMaxDelay} min`;
      const minThr = s.minDelayThreshold || 5;
      const worstUnit = s.worstBasis === 'visits'
        ? this.t(s.worstStopCount === 1 ? 'dades.incVisitOne' : 'dades.incVisitMany')
        : this.t(s.worstStopCount === 1 ? 'dades.incRawOne' : 'dades.incRawMany');
      const worstStopLabel = s.worstStop || this.t('dades.incNone');

      container.innerHTML = `
        <div style="background:var(--bg-elevated); border:1px solid var(--border-subtle); border-radius:12px; padding:1.1rem; margin-bottom:1.25rem;">
          <div style="display:flex; justify-content:space-between; align-items:flex-start; flex-wrap:wrap; gap:0.75rem;">
            <div>
              <span class="inc-eyebrow">${this.esc(this.t('dades.incEyebrow'))}</span>
              <h3 style="font-size:1.35rem; font-weight:800; color:var(--text-primary); margin:0.2rem 0;">${this.esc(this.t('dades.incTitle'))}</h3>
              <p style="font-size:0.78rem; color:var(--text-muted); margin:0; max-width:740px; line-height:1.45;">
                ${this.esc(this.t('dades.incIntro', { min: minThr }))}
              </p>
            </div>
          </div>

          <!-- Filter Controls Row -->
          <div class="incident-filters">
            <!-- Timeframe selector -->
            <div class="incident-filter-row">
              <span class="incident-filter-label">${this.esc(this.t('dades.incFilterPeriod'))}</span>
              <div class="incident-filter-options incident-filter-options--period">
                <button type="button" class="incident-filter-pill ${Number(selectedHours) === 24 ? 'active' : ''}" data-incident-hours="24">${this.esc(this.t('dades.incPeriod24h'))}</button>
                <button type="button" class="incident-filter-pill ${Number(selectedHours) === 48 ? 'active' : ''}" data-incident-hours="48">${this.esc(this.t('dades.incPeriod48h'))}</button>
                <button type="button" class="incident-filter-pill ${Number(selectedHours) === 168 ? 'active' : ''}" data-incident-hours="168">${this.esc(this.t('dades.incPeriod7d'))}</button>
              </div>
            </div>

            <!-- Line selector -->
            <div class="incident-filter-row">
              <span class="incident-filter-label">${this.esc(this.t('dades.incFilterLine'))}</span>
              <div class="incident-filter-options incident-filter-options--lines">
                <button type="button" class="incident-filter-pill ${activeLineNorm === 'ALL' ? 'active' : ''}" data-incident-line="all">${this.esc(this.t('dades.incAllLines'))}</button>
                ${linesCatalog.map(lCode => {
                  const isActive = activeLineNorm === lCode;
                  const n = /^L([1-8])$/.exec(lCode);
                  return `
                    <button type="button" class="incident-filter-pill ${isActive ? 'active' : ''}" data-incident-line="${lCode}">
                      <span class="line-dot${n ? ` line-dot-${n[1]}` : ''}"></span>
                      <span>${lCode}</span>
                    </button>
                  `;
                }).join('')}
              </div>
            </div>
          </div>
        </div>

        <!-- KPI Summary Cards -->
        <div class="inc-kpi-grid">
          <div class="kpi">
            <div class="kpi-label">${this.esc(this.t('dades.incKpiMax'))}</div>
            <div class="kpi-value${trueMaxDelay === null ? '' : ' is-bad'}">${maxDelayValue}</div>
            <div class="kpi-note">${this.esc(this.t('dades.incKpiMaxSub', { raw: this._fmtCount(s.rawSamplesOverThreshold ?? s.totalRecordedIncidents), min: minThr, ep: topList.length }))}</div>
            ${maxFromInvestigation ? `
              <div class="kpi-note inc-kpi-note-danger">
                ${this.esc(this.t('dades.incKpiMaxInvNote', { min: minThr }))}
              </div>
            ` : `
              <div class="kpi-note">${this.esc(this.t('dades.incKpiMaxCommNote', { min: minThr, cap: commercialMaxCaption, inv: investigationList.length }))}</div>
            `}
          </div>

          <div class="kpi">
            <div class="kpi-label">${this.esc(this.t('dades.incKpiWorstStop'))}</div>
            <div class="kpi-value is-good inc-kpi-stop" title="${this.esc(worstStopLabel)}">${this.esc(worstStopLabel)}</div>
            <div class="kpi-note">${this.esc(this.t('dades.incKpiWorstStopSub', { n: this._fmtCount(s.worstStopCount || 0), unit: worstUnit, min: minThr }))}</div>
          </div>

          <div class="kpi">
            <div class="kpi-label">${this.esc(this.t('dades.incKpiWorstHour'))}</div>
            <div class="kpi-value is-warn inc-kpi-value-compact">${s.worstHour || '--:00'}</div>
            <div class="kpi-note">${s.worstHourLatePct !== null && s.worstHourLatePct !== undefined ? this.esc(this.t('dades.incKpiWorstHourPct', { pct: s.worstHourLatePct, min: minThr })) : ''}${this.esc(s.worstHourTag || this.t('dades.incRegularSched'))}</div>
          </div>

          <div class="kpi">
            <div class="kpi-label">${this.esc(this.t('dades.incKpiUnusual'))}</div>
            <div class="kpi-value is-bad inc-kpi-value-compact">${this.esc(this.t('dades.incInInvCount', { n: investigationList.length }))}</div>
            <div class="kpi-note">${this.esc(this.t('dades.incAnomaliesCount', { n: anomaliesList.length }))}</div>
          </div>
        </div>

        <!-- Sub-Tab Mode Switcher -->
        <div class="incident-view-mode-tabs-container" role="tablist" aria-label="${this.esc(this.t('dades.incTabAria'))}">
          <button type="button" class="incident-view-mode-tab ${activeTab === 'top' ? 'active' : ''}" data-incident-tab="top" role="tab" aria-selected="${activeTab === 'top'}" aria-controls="incident-tab-panel" tabindex="${activeTab === 'top' ? '0' : '-1'}">
            <span><span class="incident-tab-title">${this.esc(this.t('dades.incTabTop'))}</span> <span class="incident-tab-meta">(${minThr}–24 min) (${topList.length})</span></span>
          </button>
          <button type="button" class="incident-view-mode-tab ${activeTab === 'investigation' ? 'active' : ''}" data-incident-tab="investigation" role="tab" aria-selected="${activeTab === 'investigation'}" aria-controls="incident-tab-panel" tabindex="${activeTab === 'investigation' ? '0' : '-1'}">
            <span><span class="incident-tab-title">${this.esc(this.t('dades.incKpiUnusual'))}</span> <span class="incident-tab-meta">(&ge; 25 min) (${investigationList.length})</span></span>
          </button>
          <button type="button" class="incident-view-mode-tab ${activeTab === 'trips' ? 'active' : ''}" data-incident-tab="trips" role="tab" aria-selected="${activeTab === 'trips'}" aria-controls="incident-tab-panel" tabindex="${activeTab === 'trips' ? '0' : '-1'}">
            <span><span class="incident-tab-title">${this.esc(this.t('dades.incTabTrips'))}</span> <span class="incident-tab-meta">(${tripsList.length})</span></span>
          </button>
        </div>

        <!-- View Content Partition -->
        <div id="incident-tab-panel" role="tabpanel">
        ${activeTab === 'top' ? `
          <!-- Table 1: Top Delays Table (Peak per Trip 0-24m) -->
          <div style="display:flex; justify-content:space-between; align-items:center; flex-wrap:wrap; gap:6px; margin-bottom:0.6rem;">
            <div style="font-size:0.78rem; color:var(--text-muted); display:flex; align-items:center; gap:6px;">
              <span>${this.esc(this.t('dades.incTopNote', { min: minThr }))}</span>
            </div>
            ${investigationList.length > 0 ? `
              <div style="font-size:0.75rem; color:var(--accent-danger); font-weight:700;">
                ${this.esc(this.t('dades.incTopMoved', { n: investigationList.length }))}
              </div>
            ` : ''}
          </div>

          ${topList.length === 0 ? `
            <div style="background:var(--bg-surface); border:1px solid var(--border-subtle); border-radius:10px; padding:2rem; text-align:center; color:var(--text-muted);">
              ${this.esc(this.t('dades.incTopEmpty', { min: minThr, h: selectedHours }))}
            </div>
          ` : `
            ${this.renderAccessibleTable({
              className: 'observatori-table',
              caption: this.t('dades.incTabTop'),
              columns: [
                { label: '#', style: 'width:45px; text-align:center;' },
                this.t('dades.invColDelay'),
                this.t('dades.contrastColLine'),
                this.t('dades.incColStop'),
                this.t('dades.incColDateTime'),
                this.t('dades.incColContext'),
                { label: this.t('dades.invColSignal'), style: 'text-align:center; cursor:help;', title: this.t('dades.incColSignalTip') },
                { label: this.t('dades.incColMap'), style: 'text-align:center;' }
              ],
              rowsHtml: topList.map((inc, i) => this._renderIncidentRow(inc, i, {
                delayColor: inc.delayMins >= 20 ? 'var(--accent-danger)' : (inc.delayMins >= 10 ? 'var(--accent-warning)' : 'var(--accent-scheduled)'),
                gpsTooltipKey: 'dades.incSigTipGps',
                estTooltipKey: 'dades.incSigTipEst'
              })).join(''),
              scrollable: true
            })}
          `}

          <!-- Data-quality banner: what the "Top incidents" numbers actually count -->
          ${this._renderIncidentDataQualityBanner(s)}

          <!-- Forensic drill-down panel (populated on click) -->
          ${this._renderIncidentDrilldownPanel()}

          <!-- Table 2: Dedicated Table for Non-Normal Schedules Under Investigation (>= 25 min) -->
          ${this._renderInvestigationSection(investigationList, selectedHours)}

          <!-- Table 3: Anomaly & SAE Desync Audit Table for Operator/Municipality -->
          <div style="margin-top:2.5rem; border-top:2px dashed var(--border-subtle); padding-top:1.5rem;">
            <div style="display:flex; justify-content:space-between; align-items:flex-start; flex-wrap:wrap; gap:0.75rem; margin-bottom:0.85rem;">
              <div>
                <div style="display:inline-flex; align-items:center; gap:6px; background:rgba(245, 158, 11, 0.15); color:var(--accent-warning); padding:3px 8px; border-radius:6px; font-size:0.72rem; font-weight:800; text-transform:uppercase; letter-spacing:0.4px;">
                  <span>${this.esc(this.t('dades.incAnomBadge'))}</span>
                </div>
                <h4 style="font-size:1.15rem; font-weight:800; color:var(--text-primary); margin:0.35rem 0 0.2rem 0;">
                  ${this.esc(this.t('dades.incAnomTitle', { n: anomaliesList.length }))}
                </h4>
                <p style="font-size:0.78rem; color:var(--text-muted); margin:0; max-width:740px; line-height:1.45;">
                  ${this.t('dades.incAnomDesc')}
                </p>
              </div>
              ${anomaliesList.length > 0 ? `
                <button type="button" class="btn-report-action btn-report-anomalies btn-copy-anomalies" id="btn-copy-anomalies-report" title="${this.esc(this.t('dades.incAnomCopyTip'))}">
                  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="9" y="9" width="13" height="13" rx="2" ry="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
                  <span>${this.esc(this.t('dades.incAnomCopyBtn'))}</span>
                </button>
              ` : ''}
            </div>

            ${anomaliesList.length === 0 ? `
              <div style="background:var(--bg-surface); border:1px solid var(--border-subtle); border-radius:10px; padding:1.5rem; text-align:center; color:var(--text-muted); font-size:0.85rem;">
                ${this.esc(this.t('dades.incAnomEmpty', { h: selectedHours }))}
              </div>
            ` : `
              ${this.renderAccessibleTable({
                className: 'observatori-table',
                caption: this.t('dades.incAnomTitle', { n: anomaliesList.length }),
                columns: [
                  { label: '#', style: 'width:45px; text-align:center;' },
                  this.t('dades.incColDelaySent'),
                  this.t('dades.contrastColLine'),
                  this.t('dades.incColStopPoint'),
                  this.t('dades.incColDateTime'),
                  this.t('dades.incColDiag'),
                  { label: this.t('dades.invColSignal'), style: 'text-align:center; cursor:help;', title: this.t('dades.incColSignalTip') },
                  { label: this.t('dades.incColMap'), style: 'text-align:center;' }
                ],
                rowsHtml: anomaliesList.map((inc, i) => {
                  const isStartup = inc.anomalyType === 'startup_sae';
                  const isRelink = inc.anomalyType === 'trip_relink' || inc.anomalyType === 'deadhead_return' || inc.anomalyType === 'delay_jump' || inc.anomalyType === 'backward_leg';
                  const isMaintenance = inc.anomalyType === 'maintenance' || (!isStartup && !isRelink);
                  const badgeBg = (isStartup || isRelink) ? 'rgba(245, 158, 11, 0.15)' : 'rgba(147, 51, 234, 0.15)';
                  const badgeColor = (isStartup || isRelink) ? 'var(--accent-warning)' : 'var(--accent-regulating)';
                  return this._renderIncidentRow(inc, i, {
                    delayColor: 'var(--accent-warning)',
                    stopHtml: isMaintenance
                      ? `<span style="color:var(--text-muted); font-size:0.85rem;" title="${this.esc(this.t('dades.incMaintNoStopTip'))}">—</span>`
                      : this.esc(inc.stopName),
                    contextHtml: `
                        <span style="background:${badgeBg}; color:${badgeColor}; padding:0.2rem 0.5rem; border-radius:6px; font-weight:700; font-size:0.72rem; display:inline-flex; align-items:center; gap:4px;">
                          ${this.esc(inc.diagnosticBadge || inc.trafficTag || this.t('dades.incAnomFallback'))}
                        </span>
                      `,
                    gpsTooltipKey: 'dades.incSigTipGpsShort',
                    estTooltipKey: 'dades.incSigTipEstShort',
                    showActions: !isMaintenance,
                    actionsFallbackHtml: `<span style="color:var(--text-muted); font-size:0.85rem;" title="${this.esc(this.t('dades.incMaintNaTip'))}">—</span>`
                  });
                }).join(''),
                scrollable: true
              })}
            `}
          </div>
        ` : activeTab === 'investigation' ? `
          <!-- Mode: Standalone Investigation Table Focus -->
          ${this._renderInvestigationSection(investigationList, selectedHours, { standalone: true })}

          <!-- Forensic drill-down panel for this tab (populated by the Investigar buttons) -->
          ${this._renderIncidentDrilldownPanel()}
        ` : `
          <!-- Mode 2: Clustered Trips & Trajectories -->
          <div style="background:var(--bg-elevated); border:1px solid var(--border-subtle); border-radius:10px; padding:0.85rem 1rem; margin-bottom:1rem; font-size:0.8rem; line-height:1.5;">
            <div style="display:flex; align-items:flex-start; gap:0.65rem;">
              <div style="flex:1;">
                <div style="font-weight:700; color:var(--text-primary); margin-bottom:0.25rem;">
                  ${this.esc(this.t('dades.incTripsHowTitle'))}
                </div>
                <div style="color:var(--text-secondary); margin-bottom:0.6rem;">
                  ${this.t('dades.incTripsHowIntro')}
                </div>
                <div style="display:grid; grid-template-columns:repeat(auto-fit, minmax(220px, 1fr)); gap:0.6rem; font-size:0.76rem; color:var(--text-muted);">
                  <div style="background:var(--bg-surface); padding:0.55rem 0.75rem; border-radius:6px; border:1px solid var(--border-subtle);">
                    <strong style="color:var(--text-primary); display:block; margin-bottom:2px;">${this.esc(this.t('dades.incTripsCard1Title'))}</strong>
                    ${this.esc(this.t('dades.incTripsCard1Text'))}
                  </div>
                  <div style="background:var(--bg-surface); padding:0.55rem 0.75rem; border-radius:6px; border:1px solid var(--border-subtle);">
                    <strong style="color:var(--text-primary); display:block; margin-bottom:2px;">${this.esc(this.t('dades.incTripsCard2Title'))}</strong>
                    ${this.esc(this.t('dades.incTripsCard2Text'))}
                  </div>
                  <div style="background:var(--bg-surface); padding:0.55rem 0.75rem; border-radius:6px; border:1px solid var(--border-subtle);">
                    <strong style="color:var(--text-primary); display:block; margin-bottom:2px;">${this.esc(this.t('dades.incTripsCard3Title'))}</strong>
                    ${this.esc(this.t('dades.incTripsCard3Text'))}
                  </div>
                </div>
              </div>
            </div>
          </div>

          ${tripsList.length === 0 ? `
            <div style="background:var(--bg-surface); border:1px solid var(--border-subtle); border-radius:10px; padding:2rem; text-align:center; color:var(--text-muted);">
              ${this.esc(this.t('dades.incTripsEmpty'))}
            </div>
          ` : `
            <div style="display:flex; flex-direction:column; gap:0.75rem;">
              ${tripsList.map(trip => {
                const lColor = this.getLineColor(trip.lineCode);
                const typeBadgeClass = (trip.incidentType === 'maintenance' || trip.incidentType === 'trip_relink')
                  ? 'incident-badge-maintenance'
                  : (trip.isMovingTraffic ? 'incident-badge-traffic' : 'incident-badge-layover');
                const tripKind = trip.incidentType === 'maintenance'
                  ? this.t('dades.incTripMaint')
                  : (trip.isMovingTraffic ? this.t('dades.incTripMoving', { n: trip.stopsCount }) : this.t('dades.incTripStopped'));
                const endReasonBadges = {
                  end_of_line: `<span class="trajectory-end">${this.esc(this.t('dades.endEndOfLine'))}</span>`,
                  recovered: `<span class="trajectory-end is-recovered">${this.esc(this.t('dades.endRecovered'))}</span>`,
                  trip_change: `<span class="trajectory-end">${this.esc(this.t('dades.endTripChange'))}</span>`,
                  relinked: `<span class="trajectory-end">${this.esc(this.t('dades.endRelinked'))}</span>`,
                  deadhead_return: `<span class="trajectory-end">${this.esc(this.t('dades.endDeadhead'))}</span>`,
                  backward_leg: `<span class="trajectory-end">${this.esc(this.t('dades.endBackward'))}</span>`,
                  signal_lost: `<span class="trajectory-end">${this.esc(this.t('dades.endSignalLost'))}</span>`,
                  ongoing: `<span class="trajectory-end">${this.esc(this.t('dades.endOngoing'))}</span>`
                };
                return `
                  <div class="trip-card">
                    <div style="display:flex; justify-content:space-between; align-items:center; flex-wrap:wrap; gap:0.5rem;">
                      <div style="display:flex; align-items:center; gap:0.5rem;">
                        <span style="background:${lColor}; color:${this.chipInk(lColor)}; padding:0.2rem 0.55rem; border-radius:6px; font-weight:800; font-size:0.8rem;">${this.esc(trip.lineCode)}</span>
                        <strong style="color:var(--text-primary); font-size:0.9rem;">${this.esc(this.t('dades.incTripHead', { start: trip.startTime }))}</strong>
                        ${this._formatIncidentBusBadge(trip.vehicleId)}
                        <span style="color:var(--text-muted); font-size:0.78rem;">${this.esc(this.t('dades.incTripDur', { min: trip.durationMinutes || 1 }))}</span>
                      </div>
                      <div style="display:flex; align-items:center; gap:0.5rem;">
                        <span class="${typeBadgeClass}" style="padding:0.2rem 0.5rem; border-radius:6px; font-size:0.74rem; font-weight:700;">
                          ${this.esc(trip.incidentTypeLabel)}
                        </span>
                        <span style="background:rgba(239,68,68,0.15); color:var(--accent-danger); padding:0.2rem 0.55rem; border-radius:6px; font-size:0.78rem; font-weight:800;">
                          ${this.esc(this.t('dades.incTripMax', { d: trip.maxDelayMins }))}
                        </span>
                      </div>
                    </div>

                    <!-- Trajectory flow -->
                    <div class="trip-trajectory-flow">
                      <span style="font-weight:700; color:var(--text-muted); margin-right:0.25rem;">${this.esc(this.t('dades.incTripTraj'))}</span>
                      ${(trip.stopProgression && trip.stopProgression.length > 0
                        ? trip.stopProgression
                        : (trip.stopsTraversed || []).map(stName => ({ stopName: stName, delayMins: null, isRecovered: false }))
                      ).map((st, sIdx, arr) => {
                        const dMins = st.delayMins;
                        let delayBadge = '';
                        if (dMins != null) {
                          const delayText = st.isRecovered
                            ? `${dMins > 0 ? `+${dMins}` : dMins}m ✓`
                            : `${dMins > 0 ? `+${dMins}` : dMins}m`;
                          const chipClass = st.isRecovered ? 'delay-low' : (st.belowThreshold ? 'delay-ok' : (dMins >= 10 ? 'delay-high' : 'delay-mid'));
                          delayBadge = `<span class="delay-chip ${chipClass}">${delayText}</span>`;
                        }
                        const stopTitle = dMins != null
                          ? `${st.stopName} (${this.t(st.isRecovered ? 'dades.dhConnRecoveredBadge' : 'dades.invColDelay')}: ${this.formatSignedDelay(dMins)})`
                          : st.stopName;
                        return `
                          <span class="stop-step ${st.isRecovered ? 'is-recovered' : ''} ${st.belowThreshold && !st.isRecovered ? 'is-below-threshold' : ''}" title="${this.esc(stopTitle)}">
                            <span class="stop-node ${st.isRecovered ? 'recovered' : (st.belowThreshold ? 'ok' : (dMins >= 10 ? 'critical' : 'delayed'))}"></span>
                            <span class="stop-name">${this.esc(st.stopName)}</span>
                            ${delayBadge}
                          </span>
                          ${sIdx < arr.length - 1 ? '<span class="step-arrow">→</span>' : ''}
                        `;
                      }).join('')}${endReasonBadges[trip.endReason] || ''}
                    </div>

                    ${trip.relink ? `
                    <div style="margin-top:0.5rem; font-size:0.76rem; color:var(--accent-warning); line-height:1.45;">
                      ${this.esc(this.t('dades.incTripRelinkNote', { stop: trip.relink.stopName, before: trip.relink.delayBefore, after: trip.relink.delayAfter }))}
                    </div>` : ''}

                    ${trip.backwardLeg ? `
                    <div class="trajectory-note">
                      ${this.esc(this.t('dades.incTripBackwardNote', { after: this._afterStop(trip.backwardLeg.lastServedStop), steps: trip.backwardLeg.stepsBack, lowest: trip.backwardLeg.lowestStop }))}
                    </div>` : ''}

                    ${trip.deadhead ? `
                    <div style="margin-top:0.5rem; font-size:0.76rem; color:var(--accent-warning); line-height:1.45;">
                      ${this.esc(this.t('dades.incTripDeadheadNote', { after: this._afterStop(trip.deadhead.lastServedStop), resume: trip.deadhead.resumeStop, ret: trip.deadhead.returnMinutes, towards: trip.deadhead.towards, opp: trip.deadhead.oppositeTripMinutes }))}
                    </div>` : ''}

                    <!-- Context and action footer -->
                    <div style="display:flex; justify-content:space-between; align-items:center; margin-top:0.6rem; font-size:0.75rem; color:var(--text-muted); flex-wrap:wrap; gap:0.4rem;">
                      <div>
                        <span>${this.esc(this.t('dades.incTripFooter', { tag: trip.trafficTag || '', n: trip.sampleCount, kind: tripKind }))}</span>
                      </div>
                      ${trip.incidentType !== 'maintenance' ? `
                        <button type="button" class="btn-locate-incident-stop" data-locate-line="${this.esc(trip.lineCode)}" data-locate-stop="${this.esc(trip.firstStop || trip.stopsTraversed[0])}" title="${this.esc(this.t('dades.incLocateTip'))}">
                          <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polygon points="1 6 1 22 8 18 16 22 23 18 23 2 16 6 8 2 1 6"/><line x1="8" y1="2" x2="8" y2="18"/><line x1="16" y1="6" x2="16" y2="22"/></svg>
                          <span>${this.esc(this.t('dades.incViewStop'))}</span>
                        </button>
                      ` : ''}
                    </div>
                  </div>
                `;
              }).join('')}
            </div>
          `}
        `}
        </div>

        ${this._renderEdgeCaseTable(data)}
      `;
      this.initObservatoriTableScrolls();
    }
  });
})();
