/**
 * Observatori incidents loader, row helpers, and view controller.
 */
import { renderDelayIncidentsView } from './obs-incidents-render.js';

export class ObsIncidentsController {
  constructor(app) {
    this.app = app;
  }

  openDelayIncidentsTab(lineCode = 'all', force = false) {
    const app = this.app;
    const incidentsContainer = document.getElementById('journalism-incidents-container');
    const termometreContainer = document.getElementById('journalism-termometre-container');
    const contentContainer = document.getElementById('journalism-content-container');
    const searchBarWrap = document.getElementById('journalism-search-bar-wrap');

    if (searchBarWrap) searchBarWrap.style.display = 'none';
    app.renderLineFilter();
    if (contentContainer) contentContainer.style.display = 'none';
    if (termometreContainer) termometreContainer.style.display = 'none';
    const monthlyContainer = document.getElementById('journalism-monthly-container');
    if (monthlyContainer) monthlyContainer.style.display = 'none';
    if (incidentsContainer) incidentsContainer.style.display = 'block';
    app.showGpsGaps(false);

    const hours = app._currentIncidentHours || 168;
    this.openDelayIncidentsView(lineCode, hours, app._currentIncidentMode || 'top', 0, force);
  }

  async openDelayIncidentsView(lineCode = 'all', hours = 168, viewMode = 'top', retryCount = 0, forceRefresh = false) {
    const app = this.app;
    if (app._incidentRetryTimer) {
      clearTimeout(app._incidentRetryTimer);
      app._incidentRetryTimer = null;
    }
    app._currentIncidentLine = lineCode;
    app._currentIncidentHours = hours;
    app._currentIncidentMode = viewMode;

    const container = document.getElementById('journalism-incidents-container');
    if (!container) return;

    const seq = (app._incidentSeq = (app._incidentSeq || 0) + 1);
    app._incidentAbort?.abort();

    // Cache key intentionally excludes viewMode because all three incident sub-tabs render from the same payload.
    const cacheKey = `${lineCode}:${hours}`;
    if (!forceRefresh && retryCount === 0 && app._incidentCache) {
      const cached = app._incidentCache.get(cacheKey);
      if (cached && (Date.now() - cached.timestamp < 45000)) {
        container.setAttribute('aria-busy', 'false');
        app.lastIncidentData = cached.data;
        app.renderDelayIncidentsView(cached.data, lineCode, hours, viewMode);
        return;
      }
    }

    const cleanLabel = (lineCode === 'all' || lineCode === 'ALL') ? app.t('dades.incWholeNetwork') : lineCode;
    const retryMsg = retryCount > 0 ? app.t('dades.incRetrying') : '';
    container.setAttribute('aria-busy', 'true');
    container.innerHTML = `
      <div style="text-align:center; padding:3rem 1rem; color:var(--text-muted);">
        <span class="loading-spinner-inline" style="width:24px; height:24px; border-width:3px; margin-bottom:0.75rem;"></span>
        <div style="font-weight:700; font-size:0.95rem; color:var(--text-primary); margin-top:0.5rem;">${app.esc(app.t('dades.incLoadingTitle'))}</div>
        <div style="font-size:0.8rem; margin-top:0.25rem;">${app.esc(app.t('dades.incLoadingSub', { target: cleanLabel, retry: retryMsg }))}</div>
      </div>
    `;

    app._incidentAbort = new AbortController();
    let scheduledRetry = false;
    try {
      const cleanLine = encodeURIComponent(lineCode);
      const res = await fetch(`/api/analytics/incidents?line=${cleanLine}&hours=${hours}&limit=30&minDelay=5`, { signal: app._incidentAbort.signal }).then(r => r.json());
      if (seq !== app._incidentSeq) return;
      if (res && res.success) {
        if (app._incidentCache) {
          app._incidentCache.set(cacheKey, { data: res, timestamp: Date.now() });
          if (app._incidentCache.size > 30) {
            app._incidentCache.delete(app._incidentCache.keys().next().value);
          }
        }
        app.lastIncidentData = res;
        app.renderDelayIncidentsView(res, lineCode, hours, viewMode);
      } else {
        if (retryCount === 0) {
          scheduledRetry = true;
          app._incidentRetryTimer = setTimeout(() => {
            app._incidentRetryTimer = null;
            if (seq === app._incidentSeq) this.openDelayIncidentsView(lineCode, hours, viewMode, 1, forceRefresh);
          }, 2000);
          return;
        }
        this.renderIncidentErrorState(container, lineCode, hours, viewMode);
      }
    } catch (err) {
      if (err?.name === 'AbortError' || seq !== app._incidentSeq) return;
      if (retryCount === 0) {
        scheduledRetry = true;
        app._incidentRetryTimer = setTimeout(() => {
          app._incidentRetryTimer = null;
          if (seq === app._incidentSeq) this.openDelayIncidentsView(lineCode, hours, viewMode, 1, forceRefresh);
        }, 2000);
        return;
      }
      this.renderIncidentErrorState(container, lineCode, hours, viewMode);
    } finally {
      if (seq === app._incidentSeq && !scheduledRetry) {
        container.setAttribute('aria-busy', 'false');
      }
    }
  }

  _renderIncidentDataQualityBanner(s) {
    const app = this.app;
    const q = s.dataQuality || {};
    if (!q.totalRawRows && !q.rowsWithoutVehicleId) return '';
    return `
      <div style="background:rgba(251,191,36,0.07); border:1px solid rgba(251,191,36,0.25); border-radius:12px; padding:0.85rem 1rem; margin-bottom:1.25rem;">
        <div style="display:flex; justify-content:space-between; align-items:flex-start; gap:0.75rem; flex-wrap:wrap;">
          <div>
            <div style="font-size:0.78rem; font-weight:800; color:var(--accent-warning);">${app.esc(app.t('dades.dqTitle'))}</div>
            <div style="font-size:0.76rem; color:var(--text-secondary); margin-top:0.2rem; line-height:1.5;">
              ${app.t('dades.dqBody', {
                raw: app.esc(this._fmtCount(s.rawSamplesOverThreshold ?? s.totalRecordedIncidents)),
                worst: s.worstBasis === 'visits' ? app.t('dades.dqWorstVisits') : '',
                listed: s.listedCommercialEpisodes !== undefined ? app.esc(app.t('dades.dqListed', { n: this._fmtCount(s.listedCommercialEpisodes), limit: s.commercialEpisodeLimit })) : ''
              })}
            </div>
            <div style="font-size:0.76rem; color:var(--text-secondary); margin-top:0.35rem; line-height:1.5;">
              ${q.episodesNote ? app.esc(q.episodesNote) : ''}
            </div>
            ${(s.nonRealtimeSampleCount || 0) > 0 ? `
              <div style="font-size:0.76rem; color:var(--text-secondary); margin-top:0.35rem; line-height:1.5;">
                ${app.t('dades.dqNonRt', { n: app.esc(this._fmtCount(s.nonRealtimeSampleCount)), pct: app.esc(s.nonRealtimeSamplePct) })}
              </div>
            ` : ''}
          </div>
          <div style="font-size:0.74rem; color:var(--text-muted); text-align:right;">
            ${app.esc(app.t('dades.dqRawCount', { n: this._fmtCount(q.totalRawRows) }))}<br>
            ${app.esc(app.t('dades.dqNoVeh', { n: this._fmtCount(q.rowsWithoutVehicleId) }))}<br>
            ${app.esc(app.t('dades.dqNoProv', { n: this._fmtCount(q.rowsWithoutProvenance) }))}<br>
            ${app.esc(app.t('dades.dqEpisodes', { n: this._fmtCount(q.distinctEpisodes), gap: q.episodeGapMinutes ? app.t('dades.dqGapMin', { m: q.episodeGapMinutes }) : '' }))}
          </div>
        </div>
      </div>
    `;
  }

  _fmtCount(n) {
    return (Number(n) || 0).toLocaleString(this.app.locale());
  }

  renderIncidentErrorState(container, lineCode, hours, viewMode) {
    const app = this.app;
    container.innerHTML = `
      <div style="background:var(--bg-surface); border:1px solid var(--border-subtle); border-radius:12px; padding:2.5rem 1.5rem; text-align:center; color:var(--text-muted); max-width:540px; margin:2rem auto;">
        <div style="font-size:2rem; margin-bottom:0.6rem;">⏱️</div>
        <div style="font-weight:700; font-size:1.05rem; color:var(--text-primary); margin-bottom:0.4rem;">${app.esc(app.t('dades.incErrTitle', { h: hours }))}</div>
        <p style="font-size:0.82rem; margin:0 0 1.25rem 0; line-height:1.45;">
          ${app.esc(app.t('dades.incErrText'))}
        </p>
        <button type="button" class="btn-primary" id="btn-retry-incidents-tab">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="23 4 23 10 17 10"/><path d="M20.49 15a9 9 0 1 1-2.12-9.36L23 10"/></svg>
          <span>${app.esc(app.t('dades.incErrRetry'))}</span>
        </button>
      </div>
    `;
    document.getElementById('btn-retry-incidents-tab')?.addEventListener('click', (e) => {
      e.preventDefault();
      const cacheKey = `${lineCode}:${hours}`;
      app._incidentCache?.delete(cacheKey);
      this.openDelayIncidentsView(lineCode, hours, viewMode, 0, true);
    });
  }

  _formatIncidentBusBadge(vehicleId) {
    const app = this.app;
    if (!vehicleId) return '';
    const clean = String(vehicleId)
      .replace(/^mataro_\w+_/i, '')
      .replace(/^c10_\w+_/i, '')
      .replace(/^AMB-/i, '')
      .trim();
    if (!clean || clean.toLowerCase() === 'bus') return '';
    return `<span class="bus-id-badge" title="${app.esc(app.t('dades.incVehBadgeTitle', { id: vehicleId }))}">[ #${app.esc(clean)} ]</span>`;
  }

  _renderIncidentRow(inc, index, options = {}) {
    const app = this.app;
    const lColor = app.getLineColor(inc.lineCode);
    const delayColor = options.delayColor || 'var(--accent-scheduled)';
    const gpsTooltipKey = options.gpsTooltipKey || 'dades.incSigTipGps';
    const estTooltipKey = options.estTooltipKey || 'dades.incSigTipEst';
    const signalTooltip = inc.isRealTime ? app.t(gpsTooltipKey) : app.t(estTooltipKey);
    const stopHtml = options.stopHtml !== undefined ? options.stopHtml : app.esc(inc.stopName);
    const contextHtml = options.contextHtml !== undefined
      ? options.contextHtml
      : `<span style="color:var(--text-muted);">${app.esc(inc.trafficTag || '')}</span>`;
    const showActions = options.showActions !== false;
    const actionsHtml = showActions ? `
      <button type="button" class="btn-locate-incident-stop" data-locate-line="${app.esc(inc.lineCode)}" data-locate-stop="${app.esc(inc.stopName)}" data-locate-stop-id="${app.esc(inc.stopId || '')}" title="${app.esc(app.t('dades.incLocateTip'))}">
        <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polygon points="1 6 1 22 8 18 16 22 23 18 23 2 16 6 8 2 1 6"/><line x1="8" y1="2" x2="8" y2="18"/><line x1="16" y1="6" x2="16" y2="22"/></svg>
        <span>${app.esc(app.t('dades.incBtnMap'))}</span>
      </button>
      <button type="button" class="btn-investigate-incident" data-investigate-line="${app.esc(inc.lineCode)}" data-investigate-stop="${app.esc(inc.stopName)}" data-investigate-vehicle="${app.esc(inc.vehicleId || '')}" data-investigate-at="${inc.timestamp || ''}" title="${app.esc(app.t('dades.incBtnInvTip'))}">
        <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="11" cy="11" r="7"/><path d="M21 21l-4.3-4.3"/><line x1="11" y1="8" x2="11" y2="14"/><line x1="8" y1="11" x2="14" y2="11"/></svg>
        <span>${app.esc(app.t('dades.incBtnInv'))}</span>
      </button>
    ` : (options.actionsFallbackHtml || '');

    return `
      <tr>
        <td style="font-weight:700; color:var(--text-muted); text-align:center;">${inc.rank || (index + 1)}</td>
        <td style="font-weight:800; color:${delayColor}; white-space:nowrap;">+${inc.delayMins} min</td>
        <td>
          <div style="display:inline-flex; align-items:center; gap:5px; flex-wrap:wrap;">
            <span style="background:${lColor}; color:${app.chipInk(lColor)}; padding:0.15rem 0.45rem; border-radius:5px; font-weight:800; font-size:0.75rem;">${app.esc(inc.lineCode)}</span>
            ${this._formatIncidentBusBadge(inc.vehicleId)}
          </div>
        </td>
        <td style="font-weight:600; color:var(--text-primary);">
          ${stopHtml}
        </td>
        <td style="color:var(--text-secondary); white-space:nowrap; font-size:0.8rem;">
          ${app.esc(inc.formattedDate || '')}
        </td>
        <td style="white-space:nowrap; font-size:0.78rem;">
          ${contextHtml}
        </td>
        <td style="text-align:center; white-space:nowrap;">
          <span class="signal-badge ${inc.isRealTime ? 'gps' : 'estimated'}" title="${app.esc(signalTooltip)}">
            <span class="dot"></span>
            <span>${app.esc(app.t(inc.isRealTime ? 'dades.sigGps' : 'dades.sigEst'))}</span>
          </span>
        </td>
        <td style="text-align:center; white-space:nowrap;">
          ${actionsHtml}
        </td>
      </tr>
    `;
  }

  _renderInvestigationSection(investigationList, selectedHours, options = {}) {
    const app = this.app;
    const wrapperStyle = options.standalone ? ' style="margin-bottom:1.5rem;"' : '';
    const statusBadgeHtml = `
      <span style="background:rgba(244,63,94,0.15); color:var(--accent-danger); padding:0.2rem 0.5rem; border-radius:6px; font-weight:700; font-size:0.72rem; display:inline-flex; align-items:center; gap:4px;">
        ${app.esc(app.t('dades.incStatusPending'))}
      </span>
    `;
    return `
      <div class="inc-investigation-section" id="section-investigation-incidents"${wrapperStyle}>
        <div style="display:flex; justify-content:space-between; align-items:flex-start; flex-wrap:wrap; gap:0.75rem; margin-bottom:0.85rem;">
          <div>
            <span class="chip chip-plain chip-danger">${app.esc(app.t('dades.incInvBadge'))}</span>
            <h4 style="font-size:1.15rem; font-weight:800; color:var(--text-primary); margin:0.35rem 0 0.2rem 0;">
              ${app.esc(app.t('dades.incInvTitle', { n: investigationList.length }))}
            </h4>
            <p style="font-size:0.78rem; color:var(--text-muted); margin:0; max-width:760px; line-height:1.45;">
              ${app.t('dades.incInvDesc')}
            </p>
          </div>
          ${investigationList.length > 0 ? `
            <button type="button" class="btn-report-action btn-report-investigation" id="btn-copy-investigation-report" title="${app.esc(app.t('dades.incInvCopyTip'))}">
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="9" y="9" width="13" height="13" rx="2" ry="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
              <span>${app.esc(app.t('dades.incInvCopyBtn'))}</span>
            </button>
          ` : ''}
        </div>

        ${investigationList.length === 0 ? `
          <div style="background:var(--bg-surface); border:1px solid var(--border-subtle); border-radius:10px; padding:1.5rem; text-align:center; color:var(--text-muted); font-size:0.85rem;">
            ${app.esc(app.t('dades.incInvEmpty', { h: selectedHours }))}
          </div>
        ` : `
          ${app.renderAccessibleTable({
            className: 'observatori-table',
            caption: app.t('dades.incInvTitle', { n: investigationList.length }),
            columns: [
              { label: '#', style: 'width:45px; text-align:center;' },
              app.t('dades.incColDelaySent'),
              app.t('dades.colLine'),
              app.t('dades.incColStop'),
              app.t('dades.incColDateTime'),
              app.t('dades.incColStatus'),
              { label: app.t('dades.incColSignal'), style: 'text-align:center; cursor:help;', title: app.t('dades.incColSignalTip') },
              { label: app.t('dades.incColMap'), style: 'text-align:center;' }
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
  }

  _renderIncidentDrilldownPanel() {
    const app = this.app;
    return `
      <div id="incident-drilldown-panel" class="drilldown-panel" style="display:none;">
        <div class="drilldown-layout">
          <div class="drilldown-main">
            <div class="drilldown-header">
              <h3 class="drilldown-title" id="incident-drilldown-title" tabindex="-1">${app.esc(app.t('dades.invPanelTitle'))}</h3>
              <button type="button" class="btn-icon drilldown-close-btn" id="btn-close-incident-drilldown" aria-label="${app.esc(app.t('dades.modalCloseAria'))}">&times;</button>
            </div>
            <div id="drilldown-content">${app.esc(app.t('dades.invPanelPrompt'))}</div>
          </div>
          <aside class="drilldown-aside" aria-label="${app.esc(app.t('dades.invAsideAria'))}">
            <h4 class="drilldown-aside-title">${app.esc(app.t('dades.invAsideTitle'))}</h4>
            <div id="drilldown-summary"></div>
          </aside>
        </div>
      </div>
    `;
  }

  renderDelayIncidentsView(data, selectedLine = 'all', selectedHours = 168, activeTab = 'top') {
    return renderDelayIncidentsView(this.app, data, selectedLine, selectedHours, activeTab);
  }
}
