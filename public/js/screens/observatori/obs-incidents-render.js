/**
 * Observatori incidents view renderer (KPIs, top/investigation/trips/anomalies).
 */

function renderAnomaliesAuditSection(app, anomaliesList, selectedHours) {
  return `
    <div style="margin-top:2.5rem; border-top:2px dashed var(--border-subtle); padding-top:1.5rem;">
      <div style="display:flex; justify-content:space-between; align-items:flex-start; flex-wrap:wrap; gap:0.75rem; margin-bottom:0.85rem;">
        <div>
          <div style="display:inline-flex; align-items:center; gap:6px; background:rgba(245, 158, 11, 0.15); color:var(--accent-warning); padding:3px 8px; border-radius:6px; font-size:0.72rem; font-weight:800; text-transform:uppercase; letter-spacing:0.4px;">
            <span>${app.esc(app.t('dades.incAnomBadge'))}</span>
          </div>
          <h4 style="font-size:1.15rem; font-weight:800; color:var(--text-primary); margin:0.35rem 0 0.2rem 0;">
            ${app.esc(app.t('dades.incAnomTitle', { n: anomaliesList.length }))}
          </h4>
          <p style="font-size:0.78rem; color:var(--text-muted); margin:0; max-width:740px; line-height:1.45;">
            ${app.t('dades.incAnomDesc')}
          </p>
        </div>
        ${anomaliesList.length > 0 ? `
          <button type="button" class="btn-report-action btn-report-anomalies btn-copy-anomalies" id="btn-copy-anomalies-report" title="${app.esc(app.t('dades.incAnomCopyTip'))}">
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="9" y="9" width="13" height="13" rx="2" ry="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
            <span>${app.esc(app.t('dades.incAnomCopyBtn'))}</span>
          </button>
        ` : ''}
      </div>

      ${anomaliesList.length === 0 ? `
        <div style="background:var(--bg-surface); border:1px solid var(--border-subtle); border-radius:10px; padding:1.5rem; text-align:center; color:var(--text-muted); font-size:0.85rem;">
          ${app.esc(app.t('dades.incAnomEmpty', { h: selectedHours }))}
        </div>
      ` : `
        ${app.renderAccessibleTable({
          className: 'observatori-table',
          caption: app.t('dades.incAnomTitle', { n: anomaliesList.length }),
          columns: [
            { label: '#', style: 'width:45px; text-align:center;' },
            app.t('dades.incColDelaySent'),
            app.t('dades.colLine'),
            app.t('dades.incColStopPoint'),
            app.t('dades.incColDateTime'),
            app.t('dades.incColDiag'),
            { label: app.t('dades.incColSignal'), style: 'text-align:center; cursor:help;', title: app.t('dades.incColSignalTip') },
            { label: app.t('dades.incColMap'), style: 'text-align:center;' }
          ],
          rowsHtml: anomaliesList.map((inc, i) => {
            const isStartup = inc.anomalyType === 'startup_sae';
            const isRelink = inc.anomalyType === 'trip_relink' || inc.anomalyType === 'deadhead_return' || inc.anomalyType === 'delay_jump' || inc.anomalyType === 'backward_leg';
            const isMaintenance = inc.anomalyType === 'maintenance' || (!isStartup && !isRelink);
            const badgeBg = (isStartup || isRelink) ? 'rgba(245, 158, 11, 0.15)' : 'rgba(147, 51, 234, 0.15)';
            const badgeColor = (isStartup || isRelink) ? 'var(--accent-warning)' : 'var(--accent-regulating)';
            return app._renderIncidentRow(inc, i, {
              delayColor: 'var(--accent-warning)',
              stopHtml: isMaintenance
                ? `<span style="color:var(--text-muted); font-size:0.85rem;" title="${app.esc(app.t('dades.incMaintNoStopTip'))}">—</span>`
                : app.esc(inc.stopName),
              contextHtml: `
                  <span style="background:${badgeBg}; color:${badgeColor}; padding:0.2rem 0.5rem; border-radius:6px; font-weight:700; font-size:0.72rem; display:inline-flex; align-items:center; gap:4px;">
                    ${app.esc(inc.diagnosticBadge || inc.trafficTag || app.t('dades.incAnomFallback'))}
                  </span>
                `,
              gpsTooltipKey: 'dades.incSigTipGpsShort',
              estTooltipKey: 'dades.incSigTipEstShort',
              showActions: !isMaintenance,
              actionsFallbackHtml: `<span style="color:var(--text-muted); font-size:0.85rem;" title="${app.esc(app.t('dades.incMaintNaTip'))}">—</span>`
            });
          }).join(''),
          scrollable: true
        })}
      `}
    </div>
  `;
}

function renderTripsTabSection(app, tripsList) {
  return `
    <div style="background:var(--bg-elevated); border:1px solid var(--border-subtle); border-radius:10px; padding:0.85rem 1rem; margin-bottom:1rem; font-size:0.8rem; line-height:1.5;">
      <div style="display:flex; align-items:flex-start; gap:0.65rem;">
        <div style="flex:1;">
          <div style="font-weight:700; color:var(--text-primary); margin-bottom:0.25rem;">
            ${app.esc(app.t('dades.incTripsHowTitle'))}
          </div>
          <div style="color:var(--text-secondary); margin-bottom:0.6rem;">
            ${app.t('dades.incTripsHowIntro')}
          </div>
          <div style="display:grid; grid-template-columns:repeat(auto-fit, minmax(220px, 1fr)); gap:0.6rem; font-size:0.76rem; color:var(--text-muted);">
            <div style="background:var(--bg-surface); padding:0.55rem 0.75rem; border-radius:6px; border:1px solid var(--border-subtle);">
              <strong style="color:var(--text-primary); display:block; margin-bottom:2px;">${app.esc(app.t('dades.incTripsCard1Title'))}</strong>
              ${app.esc(app.t('dades.incTripsCard1Text'))}
            </div>
            <div style="background:var(--bg-surface); padding:0.55rem 0.75rem; border-radius:6px; border:1px solid var(--border-subtle);">
              <strong style="color:var(--text-primary); display:block; margin-bottom:2px;">${app.esc(app.t('dades.incTripsCard2Title'))}</strong>
              ${app.esc(app.t('dades.incTripsCard2Text'))}
            </div>
            <div style="background:var(--bg-surface); padding:0.55rem 0.75rem; border-radius:6px; border:1px solid var(--border-subtle);">
              <strong style="color:var(--text-primary); display:block; margin-bottom:2px;">${app.esc(app.t('dades.incTripsCard3Title'))}</strong>
              ${app.esc(app.t('dades.incTripsCard3Text'))}
            </div>
          </div>
        </div>
      </div>
    </div>

    ${tripsList.length === 0 ? `
      <div style="background:var(--bg-surface); border:1px solid var(--border-subtle); border-radius:10px; padding:2rem; text-align:center; color:var(--text-muted);">
        ${app.esc(app.t('dades.incTripsEmpty'))}
      </div>
    ` : `
      <div style="display:flex; flex-direction:column; gap:0.75rem;">
        ${tripsList.map(trip => {
          const lColor = app.getLineColor(trip.lineCode);
          const typeBadgeClass = (trip.incidentType === 'maintenance' || trip.incidentType === 'trip_relink')
            ? 'incident-badge-maintenance'
            : (trip.isMovingTraffic ? 'incident-badge-traffic' : 'incident-badge-layover');
          const tripKind = trip.incidentType === 'maintenance'
            ? app.t('dades.incTripMaint')
            : (trip.isMovingTraffic ? app.t('dades.incTripMoving', { n: trip.stopsCount }) : app.t('dades.incTripStopped'));
          const endReasonBadges = {
            end_of_line: `<span class="trajectory-end">${app.esc(app.t('dades.endEndOfLine'))}</span>`,
            recovered: `<span class="trajectory-end is-recovered">${app.esc(app.t('dades.endRecovered'))}</span>`,
            trip_change: `<span class="trajectory-end">${app.esc(app.t('dades.endTripChange'))}</span>`,
            relinked: `<span class="trajectory-end">${app.esc(app.t('dades.endRelinked'))}</span>`,
            deadhead_return: `<span class="trajectory-end">${app.esc(app.t('dades.endDeadhead'))}</span>`,
            backward_leg: `<span class="trajectory-end">${app.esc(app.t('dades.endBackward'))}</span>`,
            signal_lost: `<span class="trajectory-end">${app.esc(app.t('dades.endSignalLost'))}</span>`,
            ongoing: `<span class="trajectory-end">${app.esc(app.t('dades.endOngoing'))}</span>`
          };
          return `
            <div class="trip-card">
              <div style="display:flex; justify-content:space-between; align-items:center; flex-wrap:wrap; gap:0.5rem;">
                <div style="display:flex; align-items:center; gap:0.5rem;">
                  <span style="background:${lColor}; color:${app.chipInk(lColor)}; padding:0.2rem 0.55rem; border-radius:6px; font-weight:800; font-size:0.8rem;">${app.esc(trip.lineCode)}</span>
                  <strong style="color:var(--text-primary); font-size:0.9rem;">${app.esc(app.t('dades.incTripHead', { start: trip.startTime }))}</strong>
                  ${app._formatIncidentBusBadge(trip.vehicleId)}
                  <span style="color:var(--text-muted); font-size:0.78rem;">${app.esc(app.t('dades.incTripDur', { min: trip.durationMinutes || 1 }))}</span>
                </div>
                <div style="display:flex; align-items:center; gap:0.5rem;">
                  <span class="${typeBadgeClass}" style="padding:0.2rem 0.5rem; border-radius:6px; font-size:0.74rem; font-weight:700;">
                    ${app.esc(trip.incidentTypeLabel)}
                  </span>
                  <span style="background:rgba(239,68,68,0.15); color:var(--accent-danger); padding:0.2rem 0.55rem; border-radius:6px; font-size:0.78rem; font-weight:800;">
                    ${app.esc(app.t('dades.incTripMax', { d: trip.maxDelayMins }))}
                  </span>
                </div>
              </div>

              <div class="trip-trajectory-flow">
                <span style="font-weight:700; color:var(--text-muted); margin-right:0.25rem;">${app.esc(app.t('dades.incTripTraj'))}</span>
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
                    ? `${st.stopName} (${app.t(st.isRecovered ? 'dades.matchTripRecovered' : 'dades.matchTripDelay')}: ${app.formatSignedDelay(dMins)})`
                    : st.stopName;
                  return `
                    <span class="stop-step ${st.isRecovered ? 'is-recovered' : ''} ${st.belowThreshold && !st.isRecovered ? 'is-below-threshold' : ''}" title="${app.esc(stopTitle)}">
                      <span class="stop-node ${st.isRecovered ? 'recovered' : (st.belowThreshold ? 'ok' : (dMins >= 10 ? 'critical' : 'delayed'))}"></span>
                      <span class="stop-name">${app.esc(st.stopName)}</span>
                      ${delayBadge}
                    </span>
                    ${sIdx < arr.length - 1 ? '<span class="step-arrow">→</span>' : ''}
                  `;
                }).join('')}${endReasonBadges[trip.endReason] || ''}
              </div>

              ${trip.relink ? `
              <div style="margin-top:0.5rem; font-size:0.76rem; color:var(--accent-warning); line-height:1.45;">
                ${app.esc(app.t('dades.incTripRelinkNote', { stop: trip.relink.stopName, before: trip.relink.delayBefore, after: trip.relink.delayAfter }))}
              </div>` : ''}

              ${trip.backwardLeg ? `
              <div class="trajectory-note">
                ${app.esc(app.t('dades.incTripBackwardNote', { after: app._afterStop(trip.backwardLeg.lastServedStop), steps: trip.backwardLeg.stepsBack, lowest: trip.backwardLeg.lowestStop }))}
              </div>` : ''}

              ${trip.deadhead ? `
              <div style="margin-top:0.5rem; font-size:0.76rem; color:var(--accent-warning); line-height:1.45;">
                ${app.esc(app.t('dades.incTripDeadheadNote', { after: app._afterStop(trip.deadhead.lastServedStop), resume: trip.deadhead.resumeStop, ret: trip.deadhead.returnMinutes, towards: trip.deadhead.towards, opp: trip.deadhead.oppositeTripMinutes }))}
              </div>` : ''}

              <div style="display:flex; justify-content:space-between; align-items:center; margin-top:0.6rem; font-size:0.75rem; color:var(--text-muted); flex-wrap:wrap; gap:0.4rem;">
                <div>
                  <span>${app.esc(app.t('dades.incTripFooter', { tag: trip.trafficTag || '', n: trip.sampleCount, kind: tripKind }))}</span>
                </div>
                ${trip.incidentType !== 'maintenance' ? `
                  <button type="button" class="btn-locate-incident-stop" data-locate-line="${app.esc(trip.lineCode)}" data-locate-stop="${app.esc(trip.firstStop || trip.stopsTraversed[0])}" title="${app.esc(app.t('dades.incLocateTip'))}">
                    <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polygon points="1 6 1 22 8 18 16 22 23 18 23 2 16 6 8 2 1 6"/><line x1="8" y1="2" x2="8" y2="18"/><line x1="16" y1="6" x2="16" y2="22"/></svg>
                    <span>${app.esc(app.t('dades.incViewStop'))}</span>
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

export function renderDelayIncidentsView(app, data, selectedLine = 'all', selectedHours = 168, activeTab = 'top') {
  const container = document.getElementById('journalism-incidents-container');
  if (!container || !data) return;
  app.lastIncidentData = data;

  const s = data.summary || {};
  const topList = data.topIncidents || [];
  const investigationList = data.investigationIncidents || [];
  const anomaliesList = data.telemetryAnomalies || [];
  const tripsList = data.incidentTrips || [];
  const activeLineNorm = String(selectedLine || 'all').toUpperCase();
  const linesCatalog = ['L1', 'L2', 'L3', 'L4', 'L5', 'L6', 'L7', 'L8'];

  const trueMaxDelay = (s.maxDelayMins === null || s.maxDelayMins === undefined
    || !Number.isFinite(Number(s.maxDelayMins))) ? null : Number(s.maxDelayMins);
  const commercialMax = (s.maxCommercialDelayMins === null || s.maxCommercialDelayMins === undefined
    || !Number.isFinite(Number(s.maxCommercialDelayMins)))
    ? null : Number(s.maxCommercialDelayMins);
  const maxFromInvestigation = s.maxDelayIsFromInvestigationTier === true
    || (commercialMax === null && trueMaxDelay !== null && trueMaxDelay >= 25);
  const commercialMaxCaption = commercialMax === null
    ? (trueMaxDelay === null ? app.t('dades.incCommMaxEmpty') : app.t('dades.incCommMaxUnmeasured'))
    : `+${commercialMax} min`;
  const maxDelayValue = trueMaxDelay === null
    ? '—'
    : `${trueMaxDelay > 0 ? '+' : ''}${trueMaxDelay} min`;
  const minThr = s.minDelayThreshold || 5;
  const worstUnit = s.worstBasis === 'visits'
    ? app.t(s.worstStopCount === 1 ? 'dades.incVisitOne' : 'dades.incVisitMany')
    : app.t(s.worstStopCount === 1 ? 'dades.incRawOne' : 'dades.incRawMany');
  const worstStopLabel = s.worstStop || app.t('dades.incNone');

  container.innerHTML = `
    <div style="background:var(--bg-elevated); border:1px solid var(--border-subtle); border-radius:12px; padding:1.1rem; margin-bottom:1.25rem;">
      <div style="display:flex; justify-content:space-between; align-items:flex-start; flex-wrap:wrap; gap:0.75rem;">
        <div>
          <span class="inc-eyebrow">${app.esc(app.t('dades.incEyebrow'))}</span>
          <h3 style="font-size:1.35rem; font-weight:800; color:var(--text-primary); margin:0.2rem 0;">${app.esc(app.t('dades.incTitle'))}</h3>
          <p style="font-size:0.78rem; color:var(--text-muted); margin:0; max-width:740px; line-height:1.45;">
            ${app.esc(app.t('dades.incIntro', { min: minThr }))}
          </p>
        </div>
      </div>

      <div class="incident-filters">
        <div class="incident-filter-row">
          <span class="incident-filter-label">${app.esc(app.t('dades.incFilterPeriod'))}</span>
          <div class="incident-filter-options incident-filter-options--period">
            <button type="button" class="incident-filter-pill ${Number(selectedHours) === 24 ? 'active' : ''}" data-incident-hours="24">${app.esc(app.t('dades.incPeriod24h'))}</button>
            <button type="button" class="incident-filter-pill ${Number(selectedHours) === 48 ? 'active' : ''}" data-incident-hours="48">${app.esc(app.t('dades.incPeriod48h'))}</button>
            <button type="button" class="incident-filter-pill ${Number(selectedHours) === 168 ? 'active' : ''}" data-incident-hours="168">${app.esc(app.t('dades.incPeriod7d'))}</button>
          </div>
        </div>

        <div class="incident-filter-row">
          <span class="incident-filter-label">${app.esc(app.t('dades.incFilterLine'))}</span>
          <div class="incident-filter-options incident-filter-options--lines">
            <button type="button" class="incident-filter-pill ${activeLineNorm === 'ALL' ? 'active' : ''}" data-incident-line="all">${app.esc(app.t('dades.incAllLines'))}</button>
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

    <div class="inc-kpi-grid">
      <div class="kpi">
        <div class="kpi-label">${app.esc(app.t('dades.incKpiMax'))}</div>
        <div class="kpi-value${trueMaxDelay === null ? '' : ' is-bad'}">${maxDelayValue}</div>
        <div class="kpi-note">${app.esc(app.t('dades.incKpiMaxSub', { raw: app._fmtCount(s.rawSamplesOverThreshold ?? s.totalRecordedIncidents), min: minThr, ep: topList.length }))}</div>
        ${maxFromInvestigation ? `
          <div class="kpi-note inc-kpi-note-danger">
            ${app.esc(app.t('dades.incKpiMaxInvNote', { min: minThr }))}
          </div>
        ` : `
          <div class="kpi-note">${app.esc(app.t('dades.incKpiMaxCommNote', { min: minThr, cap: commercialMaxCaption, inv: investigationList.length }))}</div>
        `}
      </div>

      <div class="kpi">
        <div class="kpi-label">${app.esc(app.t('dades.incKpiWorstStop'))}</div>
        <div class="kpi-value is-good inc-kpi-stop" title="${app.esc(worstStopLabel)}">${app.esc(worstStopLabel)}</div>
        <div class="kpi-note">${app.esc(app.t('dades.incKpiWorstStopSub', { n: app._fmtCount(s.worstStopCount || 0), unit: worstUnit, min: minThr }))}</div>
      </div>

      <div class="kpi">
        <div class="kpi-label">${app.esc(app.t('dades.incKpiWorstHour'))}</div>
        <div class="kpi-value is-warn inc-kpi-value-compact">${s.worstHour || '--:00'}</div>
        <div class="kpi-note">${s.worstHourLatePct !== null && s.worstHourLatePct !== undefined ? app.esc(app.t('dades.incKpiWorstHourPct', { pct: s.worstHourLatePct, min: minThr })) : ''}${app.esc(s.worstHourTag || app.t('dades.incRegularSched'))}</div>
      </div>

      <div class="kpi">
        <div class="kpi-label">${app.esc(app.t('dades.incKpiUnusual'))}</div>
        <div class="kpi-value is-bad inc-kpi-value-compact">${app.esc(app.t('dades.incInInvCount', { n: investigationList.length }))}</div>
        <div class="kpi-note">${app.esc(app.t('dades.incAnomaliesCount', { n: anomaliesList.length }))}</div>
      </div>
    </div>

    <div class="incident-view-mode-tabs-container" role="tablist" aria-label="${app.esc(app.t('dades.incTabAria'))}">
      <button type="button" class="incident-view-mode-tab ${activeTab === 'top' ? 'active' : ''}" data-incident-tab="top" role="tab" aria-selected="${activeTab === 'top'}" aria-controls="incident-tab-panel" tabindex="${activeTab === 'top' ? '0' : '-1'}">
        <span><span class="incident-tab-title">${app.esc(app.t('dades.incTabTop'))}</span> <span class="incident-tab-meta">(${minThr}–24 min) (${topList.length})</span></span>
      </button>
      <button type="button" class="incident-view-mode-tab ${activeTab === 'investigation' ? 'active' : ''}" data-incident-tab="investigation" role="tab" aria-selected="${activeTab === 'investigation'}" aria-controls="incident-tab-panel" tabindex="${activeTab === 'investigation' ? '0' : '-1'}">
        <span><span class="incident-tab-title">${app.esc(app.t('dades.incTabInv'))}</span> <span class="incident-tab-meta">(&ge; 25 min) (${investigationList.length})</span></span>
      </button>
      <button type="button" class="incident-view-mode-tab ${activeTab === 'trips' ? 'active' : ''}" data-incident-tab="trips" role="tab" aria-selected="${activeTab === 'trips'}" aria-controls="incident-tab-panel" tabindex="${activeTab === 'trips' ? '0' : '-1'}">
        <span><span class="incident-tab-title">${app.esc(app.t('dades.incTabTrips'))}</span> <span class="incident-tab-meta">(${tripsList.length})</span></span>
      </button>
    </div>

    <div id="incident-tab-panel" role="tabpanel">
    ${activeTab === 'top' ? `
      <div style="display:flex; justify-content:space-between; align-items:center; flex-wrap:wrap; gap:6px; margin-bottom:0.6rem;">
        <div style="font-size:0.78rem; color:var(--text-muted); display:flex; align-items:center; gap:6px;">
          <span>${app.esc(app.t('dades.incTopNote', { min: minThr }))}</span>
        </div>
        ${investigationList.length > 0 ? `
          <div style="font-size:0.75rem; color:var(--accent-danger); font-weight:700;">
            ${app.esc(app.t('dades.incTopMoved', { n: investigationList.length }))}
          </div>
        ` : ''}
      </div>

      ${topList.length === 0 ? `
        <div style="background:var(--bg-surface); border:1px solid var(--border-subtle); border-radius:10px; padding:2rem; text-align:center; color:var(--text-muted);">
          ${app.esc(app.t('dades.incTopEmpty', { min: minThr, h: selectedHours }))}
        </div>
      ` : `
        ${app.renderAccessibleTable({
          className: 'observatori-table',
          caption: app.t('dades.incTabTop'),
          columns: [
            { label: '#', style: 'width:45px; text-align:center;' },
            app.t('dades.incColDelay'),
            app.t('dades.colLine'),
            app.t('dades.incColStop'),
            app.t('dades.incColDateTime'),
            app.t('dades.incColContext'),
            { label: app.t('dades.incColSignal'), style: 'text-align:center; cursor:help;', title: app.t('dades.incColSignalTip') },
            { label: app.t('dades.incColMap'), style: 'text-align:center;' }
          ],
          rowsHtml: topList.map((inc, i) => app._renderIncidentRow(inc, i, {
            delayColor: inc.delayMins >= 20 ? 'var(--accent-danger)' : (inc.delayMins >= 10 ? 'var(--accent-warning)' : 'var(--accent-scheduled)'),
            gpsTooltipKey: 'dades.incSigTipGps',
            estTooltipKey: 'dades.incSigTipEst'
          })).join(''),
          scrollable: true
        })}
      `}

      ${app._renderIncidentDataQualityBanner(s)}
      ${app._renderIncidentDrilldownPanel()}
      ${app._renderInvestigationSection(investigationList, selectedHours)}
      ${renderAnomaliesAuditSection(app, anomaliesList, selectedHours)}
    ` : activeTab === 'investigation' ? `
      ${app._renderInvestigationSection(investigationList, selectedHours, { standalone: true })}
      ${app._renderIncidentDrilldownPanel()}
    ` : renderTripsTabSection(app, tripsList)}
    </div>

    ${app._renderEdgeCaseTable(data)}
  `;
  app.initObservatoriTableScrolls();
}
