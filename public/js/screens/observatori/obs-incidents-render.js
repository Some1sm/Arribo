/**
 * Observatori delay incidents view renderers (rows, KPIs, top/investigation/anomalies/trips tabs).
 */
(() => {
  'use strict';

  Object.assign(globalThis.ObservatoriApp.prototype, {
    _renderIncidentRow(inc, index, options = {}) {
      const lColor = this.getLineColor(inc.lineCode);
      const delayColor = options.delayColor || 'var(--accent-scheduled)';
      const gpsTooltipKey = options.gpsTooltipKey || 'dades.incSigTipGps';
      const estTooltipKey = options.estTooltipKey || 'dades.incSigTipEst';
      const signalTooltip = inc.isRealTime ? this.t(gpsTooltipKey) : this.t(estTooltipKey);
      const stopHtml = options.stopHtml !== undefined ? options.stopHtml : this.esc(inc.stopName);
      const contextHtml = options.contextHtml !== undefined
        ? options.contextHtml
        : `<span class="u-text-muted">${this.esc(inc.trafficTag || '')}</span>`;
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
          <td class="inc-cell-rank">${inc.rank || (index + 1)}</td>
          <td class="inc-cell-delay" style="color:${delayColor};">+${inc.delayMins} min</td>
          <td>
            <div class="inc-line-wrap">
              <span class="inc-line-badge" style="background:${lColor}; color:${this.chipInk(lColor)};">${this.esc(inc.lineCode)}</span>
              ${this._formatIncidentBusBadge(inc.vehicleId)}
            </div>
          </td>
          <td class="inc-cell-stop">${stopHtml}</td>
          <td class="inc-cell-date">${this.esc(inc.formattedDate || '')}</td>
          <td class="inc-cell-context">${contextHtml}</td>
          <td class="inc-cell-center">
            <span class="signal-badge ${inc.isRealTime ? 'gps' : 'estimated'}" title="${this.esc(signalTooltip)}">
              <span class="dot"></span>
              <span>${this.esc(this.t(inc.isRealTime ? 'dades.viewSignalCompact' : 'dades.sigEst'))}</span>
            </span>
          </td>
          <td class="inc-cell-center">${actionsHtml}</td>
        </tr>
      `;
    },

    _renderInvestigationSection(investigationList, selectedHours, options = {}) {
      const wrapperClass = options.standalone ? 'inc-investigation-section inc-investigation-section--standalone' : 'inc-investigation-section';
      const statusBadgeHtml = `<span class="inc-status-pending">${this.esc(this.t('dades.incStatusPending'))}</span>`;
      return `
        <div class="${wrapperClass}" id="section-investigation-incidents">
          <div class="inc-section-head">
            <div>
              <span class="chip chip-plain chip-danger">${this.esc(this.t('dades.incInvBadge'))}</span>
              <h4 class="inc-section-title">${this.esc(this.t('dades.incInvTitle', { n: investigationList.length }))}</h4>
              <p class="inc-section-desc">${this.t('dades.incInvDesc')}</p>
            </div>
            ${investigationList.length > 0 ? `
              <button type="button" class="btn-report-action btn-report-investigation" id="btn-copy-investigation-report" title="${this.esc(this.t('dades.incInvCopyTip'))}">
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="9" y="9" width="13" height="13" rx="2" ry="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
                <span>${this.esc(this.t('dades.incInvCopyBtn'))}</span>
              </button>
            ` : ''}
          </div>

          ${investigationList.length === 0 ? `
            <div class="inc-empty-box">
              ${this.esc(this.t('dades.incInvEmpty', { h: selectedHours }))}
            </div>
          ` : `
            ${this.renderAccessibleTable({
              className: 'observatori-table',
              caption: this.t('dades.incInvTitle', { n: investigationList.length }),
              columns: [
                { label: '#', className: 'inc-col-rank' },
                this.t('dades.incColDelaySent'),
                this.t('dades.contrastColLine'),
                this.t('dades.incColStop'),
                this.t('dades.incColDateTime'),
                this.t('dades.incColStatus'),
                { label: this.t('dades.invColSignal'), className: 'inc-col-signal', title: this.t('dades.incColSignalTip') },
                { label: this.t('dades.incColMap'), className: 'inc-col-center' }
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

    _renderIncidentHeaderAndKpis(s, topList, investigationList, anomaliesList, tripsList, selectedLine, selectedHours, activeTab) {
      const activeLineNorm = String(selectedLine || 'all').toUpperCase();
      const linesCatalog = ['L1', 'L2', 'L3', 'L4', 'L5', 'L6', 'L7', 'L8'];

      // Headline maximum is the true maximum over the whole window. An empty
      // window or investigation-only tier leaves commercialMax null (never 0).
      const trueMaxDelay = (s.maxDelayMins === null || s.maxDelayMins === undefined
        || !Number.isFinite(Number(s.maxDelayMins))) ? null : Number(s.maxDelayMins);
      const commercialMax = (s.maxCommercialDelayMins === null || s.maxCommercialDelayMins === undefined
        || !Number.isFinite(Number(s.maxCommercialDelayMins)))
        ? null : Number(s.maxCommercialDelayMins);
      const maxFromInvestigation = s.maxDelayIsFromInvestigationTier === true
        || (commercialMax === null && trueMaxDelay !== null && trueMaxDelay >= 25);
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

      return `
        <div class="inc-header-card">
          <div class="inc-header-top">
            <div>
              <span class="inc-eyebrow">${this.esc(this.t('dades.incEyebrow'))}</span>
              <h3 class="inc-header-title">${this.esc(this.t('dades.incTitle'))}</h3>
              <p class="inc-header-intro">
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
      `;
    },

    _renderIncidentTopTab(s, topList, investigationList, anomaliesList, selectedHours) {
      const minThr = s.minDelayThreshold || 5;
      return `
        <!-- Table 1: Top Delays Table (Peak per Trip 0-24m) -->
        <div class="inc-top-bar">
          <div class="inc-top-note">
            <span>${this.esc(this.t('dades.incTopNote', { min: minThr }))}</span>
          </div>
          ${investigationList.length > 0 ? `
            <div class="inc-top-moved">
              ${this.esc(this.t('dades.incTopMoved', { n: investigationList.length }))}
            </div>
          ` : ''}
        </div>

        ${topList.length === 0 ? `
          <div class="inc-empty-box-lg">
            ${this.esc(this.t('dades.incTopEmpty', { min: minThr, h: selectedHours }))}
          </div>
        ` : `
          ${this.renderAccessibleTable({
            className: 'observatori-table',
            caption: this.t('dades.incTabTop'),
            columns: [
              { label: '#', className: 'inc-col-rank' },
              this.t('dades.invColDelay'),
              this.t('dades.contrastColLine'),
              this.t('dades.incColStop'),
              this.t('dades.incColDateTime'),
              this.t('dades.incColContext'),
              { label: this.t('dades.invColSignal'), className: 'inc-col-signal', title: this.t('dades.incColSignalTip') },
              { label: this.t('dades.incColMap'), className: 'inc-col-center' }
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
        ${this._renderIncidentAnomaliesSection(anomaliesList, selectedHours)}
      `;
    },

    _renderIncidentAnomaliesSection(anomaliesList, selectedHours) {
      return `
        <div class="inc-anomalies-section">
          <div class="inc-section-head">
            <div>
              <div class="inc-anomalies-badge"><span>${this.esc(this.t('dades.incAnomBadge'))}</span></div>
              <h4 class="inc-section-title">${this.esc(this.t('dades.incAnomTitle', { n: anomaliesList.length }))}</h4>
              <p class="inc-header-intro">${this.t('dades.incAnomDesc')}</p>
            </div>
            ${anomaliesList.length > 0 ? `
              <button type="button" class="btn-report-action btn-report-anomalies btn-copy-anomalies" id="btn-copy-anomalies-report" title="${this.esc(this.t('dades.incAnomCopyTip'))}">
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="9" y="9" width="13" height="13" rx="2" ry="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
                <span>${this.esc(this.t('dades.incAnomCopyBtn'))}</span>
              </button>
            ` : ''}
          </div>

          ${anomaliesList.length === 0 ? `
            <div class="inc-empty-box">
              ${this.esc(this.t('dades.incAnomEmpty', { h: selectedHours }))}
            </div>
          ` : `
            ${this.renderAccessibleTable({
              className: 'observatori-table',
              caption: this.t('dades.incAnomTitle', { n: anomaliesList.length }),
              columns: [
                { label: '#', className: 'inc-col-rank' },
                this.t('dades.incColDelaySent'),
                this.t('dades.contrastColLine'),
                this.t('dades.incColStopPoint'),
                this.t('dades.incColDateTime'),
                this.t('dades.incColDiag'),
                { label: this.t('dades.invColSignal'), className: 'inc-col-signal', title: this.t('dades.incColSignalTip') },
                { label: this.t('dades.incColMap'), className: 'inc-col-center' }
              ],
              rowsHtml: anomaliesList.map((inc, i) => {
                const isStartup = inc.anomalyType === 'startup_sae';
                const isRelink = inc.anomalyType === 'trip_relink' || inc.anomalyType === 'deadhead_return' || inc.anomalyType === 'delay_jump' || inc.anomalyType === 'backward_leg';
                const isMaintenance = inc.anomalyType === 'maintenance' || (!isStartup && !isRelink);
                const diagBadgeMod = (isStartup || isRelink) ? 'inc-diag-badge--warn' : 'inc-diag-badge--reg';
                return this._renderIncidentRow(inc, i, {
                  delayColor: 'var(--accent-warning)',
                  stopHtml: isMaintenance
                    ? `<span class="inc-maint-dash" title="${this.esc(this.t('dades.incMaintNoStopTip'))}">—</span>`
                    : this.esc(inc.stopName),
                  contextHtml: `
                      <span class="inc-diag-badge ${diagBadgeMod}">
                        ${this.esc(inc.diagnosticBadge || inc.trafficTag || this.t('dades.incAnomFallback'))}
                      </span>
                    `,
                  gpsTooltipKey: 'dades.incSigTipGpsShort',
                  estTooltipKey: 'dades.incSigTipEstShort',
                  showActions: !isMaintenance,
                  actionsFallbackHtml: `<span class="inc-maint-dash" title="${this.esc(this.t('dades.incMaintNaTip'))}">—</span>`
                });
              }).join(''),
              scrollable: true
            })}
          `}
        </div>
      `;
    },

    _renderIncidentTripsTab(tripsList) {
      return `
        <!-- Mode 2: Clustered Trips & Trajectories -->
        <div class="inc-trips-explainer">
          <div class="inc-trips-explainer-row">
            <div class="inc-trips-explainer-body">
              <div class="inc-trips-explainer-title">
                ${this.esc(this.t('dades.incTripsHowTitle'))}
              </div>
              <div class="inc-trips-explainer-intro">
                ${this.t('dades.incTripsHowIntro')}
              </div>
              <div class="inc-trips-cards-grid">
                <div class="inc-trips-card">
                  <strong class="inc-trips-card-title">${this.esc(this.t('dades.incTripsCard1Title'))}</strong>
                  ${this.esc(this.t('dades.incTripsCard1Text'))}
                </div>
                <div class="inc-trips-card">
                  <strong class="inc-trips-card-title">${this.esc(this.t('dades.incTripsCard2Title'))}</strong>
                  ${this.esc(this.t('dades.incTripsCard2Text'))}
                </div>
                <div class="inc-trips-card">
                  <strong class="inc-trips-card-title">${this.esc(this.t('dades.incTripsCard3Title'))}</strong>
                  ${this.esc(this.t('dades.incTripsCard3Text'))}
                </div>
              </div>
            </div>
          </div>
        </div>

        ${tripsList.length === 0 ? `
          <div class="inc-empty-box-lg">
            ${this.esc(this.t('dades.incTripsEmpty'))}
          </div>
        ` : `
          <div class="inc-trips-list">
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
                  <div class="inc-trip-header">
                    <div class="inc-trip-header-group">
                      <span class="inc-trip-line-badge" style="background:${lColor}; color:${this.chipInk(lColor)};">${this.esc(trip.lineCode)}</span>
                      <strong class="inc-trip-head-title">${this.esc(this.t('dades.incTripHead', { start: trip.startTime }))}</strong>
                      ${this._formatIncidentBusBadge(trip.vehicleId)}
                      <span class="inc-trip-dur">${this.esc(this.t('dades.incTripDur', { min: trip.durationMinutes || 1 }))}</span>
                    </div>
                    <div class="inc-trip-header-group">
                      <span class="${typeBadgeClass} inc-trip-type-badge">
                        ${this.esc(trip.incidentTypeLabel)}
                      </span>
                      <span class="inc-trip-max-badge">
                        ${this.esc(this.t('dades.incTripMax', { d: trip.maxDelayMins }))}
                      </span>
                    </div>
                  </div>

                  <!-- Trajectory flow -->
                  <div class="trip-trajectory-flow">
                    <span class="inc-trip-traj-label">${this.esc(this.t('dades.incTripTraj'))}</span>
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
                  <div class="inc-trip-warn-note">
                    ${this.esc(this.t('dades.incTripRelinkNote', { stop: trip.relink.stopName, before: trip.relink.delayBefore, after: trip.relink.delayAfter }))}
                  </div>` : ''}

                  ${trip.backwardLeg ? `
                  <div class="trajectory-note">
                    ${this.esc(this.t('dades.incTripBackwardNote', { after: this._afterStop(trip.backwardLeg.lastServedStop), steps: trip.backwardLeg.stepsBack, lowest: trip.backwardLeg.lowestStop }))}
                  </div>` : ''}

                  ${trip.deadhead ? `
                  <div class="inc-trip-warn-note">
                    ${this.esc(this.t('dades.incTripDeadheadNote', { after: this._afterStop(trip.deadhead.lastServedStop), resume: trip.deadhead.resumeStop, ret: trip.deadhead.returnMinutes, towards: trip.deadhead.towards, opp: trip.deadhead.oppositeTripMinutes }))}
                  </div>` : ''}

                  <!-- Context and action footer -->
                  <div class="inc-trip-footer">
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
      `;
    }
  });
})();
