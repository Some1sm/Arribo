/**
 * Observatori journalism report main renderer.
 */
import {
  buildAllScopeKpiSummary,
  renderContrastPanel,
  renderHealthStrip,
  renderHourlySection,
  renderOperatorsComparisonSection,
  renderReportKpiGrid,
  renderSamplingHonesty
} from './obs-report-sections.js';

export function renderJournalismReport(app, report) {
  const container = document.getElementById('journalism-content-container');
  if (!container) return;
  app._lastRenderedScope = app._activeScopeKey();
  app._renderedJournalism = app._makeRenderState(String(app.currentHours || 24));

  if (!report.isRail && document.body.dataset.dadesScope === 'est') {
    app.currentReport = report;
    app.updateScopeHeader({ agency: 'Moventis', tier: 'predicted', method: 'stop_predictions' });
    app.renderMovHealth(app.moventisData);
    app._railHealthShown = true;
    if (app.moventisData?.delays?.summary?.observations > 0) {
      report = app.moventisReportFor(app.moventisData);
    } else {
      app.renderMoventisScope(container, app.moventisData);
      return;
    }
  }
  if (!report.isRail) {
    app.currentReport = report;
    const railOp = app.railOpInScope();
    app.updateScopeHeader(railOp);
    if (railOp) {
      report = app.railReportFor(railOp);
      app.renderRailHealth(railOp);
    } else if (document.body.dataset.dadesScope === 'rail') {
      // A train scope without its figures (the request failed): say so,
      // never show Mataró's report under a train operator's name.
      app._setStatusMessage(container, app.t('dades.railNoData'), true);
      return;
    } else if (app._railHealthShown) {
      if (app._lastDataHealth !== undefined) app.renderDataHealth(app._lastDataHealth);
    }
    app._railHealthShown = !!railOp;
  }
  const loc = app.locale();
  const filterText = (app.filterText || '').trim().toLowerCase();
  const norm = (str) => String(str || '').toLowerCase().replace(/[^a-z0-9]/g, '');
  const cleanFilter = norm(filterText);
  // Exact line from the line pills, applied only while the Mataró Bus line selector is active.
  const lineFilter = app.isLineFilterActive() ? (app.lineCode || '').toUpperCase() : '';
  const onLine = x => !lineFilter || String(x?.lineCode || '').toUpperCase() === lineFilter;

  const s = report.summary || {};
  const isAllStopsMode = app.stopFilterMode === 'all';
  const netOps = app.networkOpsInScope();
  const isAllScope = document.body.dataset.dadesScope === 'all' && netOps.length > 0;
  const byDelay = (a, b) => (Number(b.avgDelay) || 0) - (Number(a.avgDelay) || 0);
  const tierByAgency = new Map([['mataro', 'measured']]);
  netOps.forEach(o => tierByAgency.set(o.agencyId, o.tier || 'measured'));
  const railStops = netOps.flatMap(o => (o.allStopDelays || []).map(st => ({ ...st, tier: o.tier || 'measured', onTimeMaxMins: st.onTimeMaxMins ?? o.onTimeMaxMins ?? 3 })));
  const busAllStops = ((report.allStopDelays && report.allStopDelays.length > 0)
    ? report.allStopDelays
    : (report.rankingWorstStops || [])).map(st => ({ ...st, agencyId: st.agencyId || 'mataro', tier: 'measured', onTimeMaxMins: st.onTimeMaxMins ?? report.railOp?.onTimeMaxMins ?? 3 }));
  const allStopsSource = netOps.length ? [...busAllStops, ...railStops].sort(byDelay) : busAllStops;
  const busBottlenecks = ((report.rankingWorstStops && report.rankingWorstStops.length > 0)
    ? report.rankingWorstStops
    : busAllStops.filter(st => st.isBottleneck)).map(st => ({ ...st, agencyId: st.agencyId || 'mataro', tier: 'measured', onTimeMaxMins: st.onTimeMaxMins ?? report.railOp?.onTimeMaxMins ?? 3 }));
  const bottlenecksSource = netOps.length ? [...busBottlenecks, ...railStops.filter(st => st.isBottleneck)].sort(byDelay) : busBottlenecks;

  const minVisitThreshold = app.currentHours >= 168 ? 25 : 10;
  const passAllScopeFilters = (item, visitField) => {
    if (!isAllScope) return true;
    const tier = item.tier || tierByAgency.get(item.agencyId || 'mataro') || 'measured';
    if (app.rankingTierFilter === 'measured' && tier !== 'measured') return false;
    if (app.minVisitsOnly && (Number(item[visitField]) || 0) < minVisitThreshold) return false;
    return true;
  };

  let matchingAllStops = allStopsSource.filter(st => (st.arrivalCount || 0) > 0 && passAllScopeFilters(st, 'arrivalCount'));
  if (filterText) {
    matchingAllStops = matchingAllStops.filter(st =>
      (st.stopName && (st.stopName.toLowerCase().includes(filterText) || norm(st.stopName).includes(cleanFilter))) ||
      (st.lineCode && (st.lineCode.toLowerCase().includes(filterText) || norm(st.lineCode).includes(cleanFilter))) ||
      (st.agency && (st.agency.toLowerCase().includes(filterText) || norm(st.agency).includes(cleanFilter)))
    );
  }
  matchingAllStops = matchingAllStops.filter(onLine);
  const matchingTotalCount = matchingAllStops.length;
  const matchingBottleneckCount = matchingAllStops.filter(st => st.isBottleneck).length;
  const matchingPunctualCount = Math.max(0, matchingTotalCount - matchingBottleneckCount);

  const activeStopsSource = isAllStopsMode ? allStopsSource : bottlenecksSource;

  let mostDelayed = [
    ...(report.rankingMostDelayed || []).map(l => ({ ...l, agencyId: l.agencyId || 'mataro', tier: 'measured', onTimeMaxMins: l.onTimeMaxMins ?? report.railOp?.onTimeMaxMins ?? 3 })),
    ...netOps.flatMap(o => (o.rankingMostDelayed || []).map(l => ({ ...l, name: l.name || o.agency, agencyId: l.agencyId || o.agencyId, tier: o.tier || 'measured', onTimeMaxMins: l.onTimeMaxMins ?? o.onTimeMaxMins ?? 3 })))
  ].filter(l => ((l.sampleCount || 0) > 0 || (l.avgDelay || 0) > 0) && passAllScopeFilters(l, 'sampleCount'));
  if (netOps.length) mostDelayed.sort(byDelay);
  let worstStops = [...activeStopsSource]
    .filter(st => (st.arrivalCount || 0) > 0 && passAllScopeFilters(st, 'arrivalCount'))
    .map((st, idx) => ({ ...st, overallRank: idx + 1 }));
  let agencies = [...(report.agencyStats || []).map(a => ({ onTimeMaxMins: 3, tier: 'measured', agencyId: 'mataro', ...a })),
    ...netOps.map(o => ({ ...o.agencyStats, agencyId: o.agencyId, onTimeMaxMins: o.onTimeMaxMins, tier: o.tier }))]
    .filter(a => (a.totalSamples || 0) > 0);

  const kpiSummary = isAllScope ? buildAllScopeKpiSummary(agencies) : null;
  const healthStripHtml = isAllScope ? renderHealthStrip(app, agencies, netOps, loc) : '';

  if (filterText) {
    mostDelayed = mostDelayed.filter(l =>
      (l.lineCode && (l.lineCode.toLowerCase().includes(filterText) || norm(l.lineCode).includes(cleanFilter))) ||
      (l.agency && (l.agency.toLowerCase().includes(filterText) || norm(l.agency).includes(cleanFilter))) ||
      (l.name && (l.name.toLowerCase().includes(filterText) || norm(l.name).includes(cleanFilter)))
    );
    worstStops = worstStops.filter(st =>
      (st.stopName && (st.stopName.toLowerCase().includes(filterText) || norm(st.stopName).includes(cleanFilter))) ||
      (st.lineCode && (st.lineCode.toLowerCase().includes(filterText) || norm(st.lineCode).includes(cleanFilter))) ||
      (st.agency && (st.agency.toLowerCase().includes(filterText) || norm(st.agency).includes(cleanFilter)))
    );
    agencies = agencies.filter(a =>
      (a.agency && (a.agency.toLowerCase().includes(filterText) || norm(a.agency).includes(cleanFilter)))
    );
  }
  if (lineFilter) {
    mostDelayed = mostDelayed.filter(onLine);
    worstStops = worstStops.filter(onLine);
  }

  const applySort = (list, sortConfig) => {
    if (!sortConfig || !sortConfig.key) return list;
    const { key, asc } = sortConfig;
    return list.sort((a, b) => {
      let valA = a[key];
      let valB = b[key];
      if (typeof valA === 'string') {
        return asc ? valA.localeCompare(valB) : valB.localeCompare(valA);
      }
      valA = Number(valA) || 0;
      valB = Number(valB) || 0;
      return asc ? valA - valB : valB - valA;
    });
  };

  mostDelayed = applySort(mostDelayed, app.sorts.mostDelayed);
  worstStops = applySort(worstStops, app.sorts.worstStops);
  agencies = applySort(agencies, app.sorts.agencies);

  const compiledTime = report.meta?.generatedAt
    ? new Date(report.meta.generatedAt).toLocaleTimeString(loc, { hour: '2-digit', minute: '2-digit' })
    : '';

  let html = `
    <div class="dades-blk-overview">
    ${report.isMoventis ? `<p class="dades-rail-scope-note">${app.esc(app.t('dades.movScopeNote'))}</p>` : (report.isRail ? `<p class="dades-rail-scope-note">${app.esc(app.t('dades.railScopeNote', { op: report.railOp.shortName || report.railOp.agency }))}</p>` : '')}
    <!-- Pre-generated Cache Banner -->
    ${report.meta?.generatedAt ? `
      <div class="dades-cache-banner">
        <span>${app.esc(app.t('dades.cacheTitle'))} · <strong>${app.esc(compiledTime)}</strong></span>
      </div>
    ` : ''}

    <!-- KPI Stats Grid -->
    ${renderReportKpiGrid(app, s, kpiSummary, loc)}

    ${healthStripHtml}

    <!-- Sampling honesty: extrapolated rows are part of the KPIs above -->
    ${renderSamplingHonesty(app, s, isAllScope, loc)}

    <!-- Operator delay vs. Arribo's own passing time, on the operator's trip -->
    ${renderContrastPanel(app, s, isAllScope, netOps, onLine, loc)}

    <!-- Hourly Delay Distribution & School Congestion Profile -->
    ${renderHourlySection(app, report, isAllScope, netOps, loc)}

    </div>
    <div class="dades-blk-rankings">
    ${isAllScope ? `
    <div class="dades-rankings-bar">
      <div class="dades-rankings-bar-group">
        <div class="observatori-mode-toggle-group">
          <button type="button" class="observatori-pill-btn ${app.rankingTierFilter === 'measured' ? 'active' : ''}" data-ranking-tier="measured">${app.esc(app.t('dades.tierFilterMeasured'))}</button>
          <button type="button" class="observatori-pill-btn ${app.rankingTierFilter === 'all' ? 'active' : ''}" data-ranking-tier="all">${app.esc(app.t('dades.tierFilterAll'))}</button>
        </div>
      </div>
      <div class="dades-rankings-bar-group">
        <div class="observatori-mode-toggle-group">
          <button type="button" class="observatori-pill-btn ${app.minVisitsOnly ? 'active' : ''}" data-toggle-min-visits="1">${app.esc(app.t('dades.minVisitsOn', { n: minVisitThreshold }))}</button>
          <button type="button" class="observatori-pill-btn ${!app.minVisitsOnly ? 'active' : ''}" data-toggle-min-visits="0">${app.esc(app.t('dades.minVisitsOff'))}</button>
        </div>
      </div>
    </div>
    ` : ''}

    <!-- Ranking: Lines with Most Delays -->
    ${app._renderReportLinesSection(mostDelayed, loc)}

    <!-- Ranking: Bottleneck Stops & Stop Heatmap -->
    ${app._renderReportStopsSection({ worstStops, isAllStopsMode, matchingPunctualCount, matchingTotalCount, matchingBottleneckCount, filterText, lineFilter })}
    </div>

    <!-- Ranking: Operators Performance -->
    ${renderOperatorsComparisonSection(app, agencies, netOps, loc)}
  `;

  // The operator comparison goes below the GPS map, in its own container.
  const operatorsAt = html.indexOf('<!-- Ranking: Operators Performance -->');
  const operators = document.getElementById('journalism-operators-container');
  if (operators && operatorsAt >= 0) {
    operators.innerHTML = html.slice(operatorsAt);
    html = html.slice(0, operatorsAt);
  }
  if (report.isMoventis) {
    html += app.renderMoventisExtras(app.moventisData);
  }
  container.innerHTML = html;
  container.querySelectorAll('[data-bar-h]').forEach(el => { el.style.height = `${el.dataset.barH}%`; });
  app.initObservatoriTableScrolls();
}
