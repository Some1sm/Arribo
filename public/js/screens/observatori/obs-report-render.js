/**
 * Observatori journalism report main renderer.
 */
(() => {
  'use strict';

  Object.assign(globalThis.ObservatoriApp.prototype, {
    renderJournalismReport(report) {
      const container = document.getElementById('journalism-content-container');
      if (!container) return;
      this._lastRenderedScope = this._activeScopeKey();
      this._renderedJournalism = this._makeRenderState(String(this.currentHours || 24));

      if (!report.isRail && document.body.dataset.dadesScope === 'est') {
        this.currentReport = report;
        this.updateScopeHeader({ agency: 'Moventis', tier: 'predicted', method: 'stop_predictions' });
        this.renderMovHealth(this.moventisData);
        this._railHealthShown = true;
        if (this.moventisData?.delays?.summary?.observations > 0) {
          report = this.moventisReportFor(this.moventisData);
        } else {
          this.renderMoventisScope(container, this.moventisData);
          return;
        }
      }
      if (!report.isRail) {
        this.currentReport = report;
        const railOp = this.railOpInScope();
        this.updateScopeHeader(railOp);
        if (railOp) {
          report = this.railReportFor(railOp);
          this.renderRailHealth(railOp);
        } else if (document.body.dataset.dadesScope === 'rail') {
          // A train scope without its figures (the request failed): say so,
          // never show Mataró's report under a train operator's name.
          this._setStatusMessage(container, this.t('dades.railNoData'), true);
          return;
        } else if (this._railHealthShown) {
          if (this._lastDataHealth !== undefined) this.renderDataHealth(this._lastDataHealth);
        }
        this._railHealthShown = !!railOp;
      }
      const loc = this.locale();
      const filterText = (this.filterText || '').trim().toLowerCase();
      const norm = (str) => String(str || '').toLowerCase().replace(/[^a-z0-9]/g, '');
      const cleanFilter = norm(filterText);
      // Exact line from the line pills, applied only while the Mataró Bus line selector is active.
      const lineFilter = this.isLineFilterActive() ? (this.lineCode || '').toUpperCase() : '';
      const onLine = x => !lineFilter || String(x?.lineCode || '').toUpperCase() === lineFilter;

      const s = report.summary || {};
      const isAllStopsMode = this.stopFilterMode === 'all';
      // Network scope "Tot": the blocks below list every operator, Mataró's
      // report plus the trains' figures in the same shapes, each row naming
      // its operator (each keeps its own on-time rule).
      const netOps = this.networkOpsInScope();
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

      const minVisitThreshold = this.currentHours >= 168 ? 25 : 10;
      const passAllScopeFilters = (item, visitField) => {
        if (!isAllScope) return true;
        const tier = item.tier || tierByAgency.get(item.agencyId || 'mataro') || 'measured';
        if (this.rankingTierFilter === 'measured' && tier !== 'measured') return false;
        if (this.minVisitsOnly && (Number(item[visitField]) || 0) < minVisitThreshold) return false;
        return true;
      };

      // Calculate full matching stops vs bottleneck matching stops for contextual notice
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

      // Aggregate Catalonia-wide KPIs when viewing All scope so top cards match the active scope
      const kpiSummary = (() => {
        if (!isAllScope) return null;
        let totalVisits = 0;
        let onTimeVisits = 0;
        let delayVisits = 0;
        let measuredOnTimeWeighted = 0;
        let measuredDelayWeighted = 0;
        let measuredOpsCount = 0;
        let totalCancelled = 0;
        for (const a of agencies) {
          const v = Number(a.totalVisits || a.totalSamples) || 0;
          totalVisits += v;
          if (typeof a.cancelled === 'number') totalCancelled += a.cancelled;
          if ((a.tier || 'measured') === 'measured' && v > 0) {
            measuredOpsCount++;
            if (a.onTimePct !== null && a.onTimePct !== undefined && Number.isFinite(Number(a.onTimePct))) {
              onTimeVisits += v;
              measuredOnTimeWeighted += Number(a.onTimePct) * v;
            }
            if (a.avgDelay !== null && a.avgDelay !== undefined && Number.isFinite(Number(a.avgDelay))) {
              delayVisits += v;
              measuredDelayWeighted += Number(a.avgDelay) * v;
            }
          }
        }
        return {
          totalVisits,
          activeOps: agencies.length,
          measuredOpsCount,
          measuredPunctPct: onTimeVisits > 0 ? Math.round((measuredOnTimeWeighted / onTimeVisits) * 10) / 10 : null,
          measuredAvgDelay: delayVisits > 0 ? Math.round((measuredDelayWeighted / delayVisits) * 10) / 10 : null,
          totalCancelled
        };
      })();

      // Compact 1-row Catalonia live feed health strip for All-scope Overview
      const healthStripHtml = (() => {
        if (!isAllScope) return '';
        const pills = agencies.map(a => {
          const id = a.agencyId || 'mataro';
          const pct = a.onTimePct !== null && a.onTimePct !== undefined ? Number(a.onTimePct) : null;
          const dotCls = pct === null ? '' : (pct >= 80 ? '' : (pct >= 60 ? ' is-warn' : ' is-bad'));
          const shortLabel = id === 'mataro' ? 'Mataró Bus' : (netOps.find(o => o.agencyId === id)?.shortName || a.agency);
          const meta = pct !== null ? `${pct.toLocaleString(loc)}%` : `${(a.totalVisits || a.totalSamples || 0).toLocaleString(loc)}`;
          return `<button type="button" class="dades-health-pill" data-jump-scope="${this.esc(id)}" title="${this.esc(this.t('dades.opJumpTitle', { op: a.agency }))}"><span class="dades-health-dot${dotCls}" aria-hidden="true"></span><span>${this.esc(shortLabel)}</span><span class="dades-health-pill-meta">${this.esc(meta)}</span></button>`;
        }).join('');
        return `<section class="dades-health-strip" aria-label="${this.esc(this.t('dades.healthStripTitle'))}">
          <div class="dades-health-strip-head">
            <span class="dades-health-strip-title">${this.esc(this.t('dades.healthStripTitle'))}</span>
            <span class="dades-health-strip-hint">${this.esc(this.t('dades.healthStripHint'))}</span>
          </div>
          <div class="dades-health-pills">${pills}</div>
        </section>`;
      })();

      // Filter by search text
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

      // Sort list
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

      mostDelayed = applySort(mostDelayed, this.sorts.mostDelayed);
      worstStops = applySort(worstStops, this.sorts.worstStops);
      agencies = applySort(agencies, this.sorts.agencies);

      const compiledTime = report.meta?.generatedAt
        ? new Date(report.meta.generatedAt).toLocaleTimeString(loc, { hour: '2-digit', minute: '2-digit' })
        : '';

      let html = `
        <div class="dades-blk-overview">
        ${report.isMoventis ? `<p class="dades-rail-scope-note">${this.esc(this.t('dades.movScopeNote'))}</p>` : (report.isRail ? `<p class="dades-rail-scope-note">${this.esc(this.t('dades.railScopeNote', { op: report.railOp.shortName || report.railOp.agency }))}</p>` : '')}
        <!-- Pre-generated Cache Banner -->
        ${report.meta?.generatedAt ? `
          <div class="dades-cache-banner">
            <span>${this.esc(this.t('dades.cacheTitle'))} · <strong>${this.esc(compiledTime)}</strong></span>
          </div>
        ` : ''}

        <!-- KPI Stats Grid -->
        <div class="dades-kpi-grid">
          <div class="dades-kpi-card">
            <div class="dades-kpi-label">${this.esc(this.t('dades.kpiVisits'))}</div>
            <div class="dades-kpi-value u-text-brand">${(kpiSummary ? kpiSummary.totalVisits : (s.totalRecordedArrivals || 0)).toLocaleString(loc)}</div>
            <div class="dades-kpi-sub">${kpiSummary ? this.esc(this.t('dades.allKpiOps', { n: kpiSummary.activeOps, h: this.currentHours })) : `${this.esc(this.t('dades.kpiMonitoredLines', { n: s.monitoredLinesCount || 0 }))}${s.hoursAnalyzed ? this.esc(this.t('dades.kpiLastHours', { h: s.hoursAnalyzed })) : ''}${s.totalSamples ? this.esc(this.t('dades.kpiIndivSamples', { n: s.totalSamples.toLocaleString(loc) })) : ''}`}</div>
          </div>

          <div class="dades-kpi-card">
            <div class="dades-kpi-label">${this.esc(this.t('dades.kpiPunctuality'))}</div>
            ${(() => {
              const pVal = kpiSummary ? kpiSummary.measuredPunctPct : s.networkPunctualityPct;
              const pToneCls = pVal === null || pVal === undefined ? 'u-text-muted' : (pVal >= 85 ? 'u-text-live' : 'u-text-warning');
              return `<div class="dades-kpi-value ${pToneCls}">${pVal === null || pVal === undefined ? '—' : `${Number(pVal).toLocaleString(loc)}%`}</div>
            <div class="dades-kpi-sub">${kpiSummary ? this.esc(this.t('dades.allKpiMeasuredSub', { n: kpiSummary.measuredOpsCount })) : (s.networkPunctualityPct === null || s.networkPunctualityPct === undefined ? this.esc(this.t('dades.kpiNoVisits')) : this.esc(this.t('dades.kpiPunctBreakdown', { onTime: Number(s.networkPunctualityPct).toLocaleString(loc), early: Number(s.earlyPct || 0).toLocaleString(loc), late: Number(s.latePct || 0).toLocaleString(loc) })))}</div>`;
            })()}
          </div>

          <div class="dades-kpi-card">
            <div class="dades-kpi-label">${this.esc(this.t('dades.kpiAvgDelay'))}</div>
            ${(() => {
              const dVal = kpiSummary ? kpiSummary.measuredAvgDelay : s.networkAvgDelay;
              return `<div class="dades-kpi-value u-text-scheduled">${dVal === null || dVal === undefined ? '—' : `${Number(dVal) > 0 ? '+' : ''}${dVal} min`}</div>
            <div class="dades-kpi-sub">${kpiSummary ? this.esc(this.t('dades.allKpiMeasuredSub', { n: kpiSummary.measuredOpsCount })) : this.esc(this.t('dades.kpiAvgDelaySub'))}</div>`;
            })()}
          </div>

          <div class="dades-kpi-card">
            <div class="dades-kpi-label">${this.esc(this.t(kpiSummary ? 'dades.allKpiCancelled' : 'dades.kpiMaxDelay'))}</div>
            <div class="dades-kpi-value u-text-danger">${kpiSummary ? kpiSummary.totalCancelled.toLocaleString(loc) : (s.networkMaxDelay === null || s.networkMaxDelay === undefined ? '—' : `${Number(s.networkMaxDelay) > 0 ? '+' : ''}${s.networkMaxDelay} min`)}</div>
            <div class="dades-kpi-sub">${kpiSummary ? this.esc(this.t('dades.allKpiCancelledSub')) : (s.networkMaxDelay === null || s.networkMaxDelay === undefined ? this.esc(this.t('dades.kpiMaxDelayEmpty')) : this.esc(this.t('dades.kpiMaxDelaySub')))}</div>
          </div>
        </div>

        ${healthStripHtml}

        <!-- Sampling honesty: extrapolated rows are part of the KPIs above -->
        ${(() => {
          if (isAllScope) return '';
          const sb = s.samplingBreakdown;
          if (!sb || !sb.totalSamples || !(sb.nonRealtimeSamples > 0)) return '';
          return `
          <div class="dades-sampling-notice">
            <strong class="dades-sampling-title">${this.esc(this.t('dades.samplingTitle'))}</strong>
            ${this.t('dades.samplingText', {
              total: this.esc(sb.totalSamples.toLocaleString(loc)),
              nonRt: this.esc(sb.nonRealtimeSamples.toLocaleString(loc)),
              pct: this.esc(sb.nonRealtimePct)
            })}
          </div>`;
        })()}

        <!-- Operator delay vs. Arribo's own passing time, on the operator's trip -->
        ${this._renderReportDelayComparisonSection({ isAllScope, summary: s, netOps, onLine, loc })}

        <!-- Hourly Delay Distribution & School Congestion Profile -->
        ${this._renderReportHourlySection({ report, isAllScope, netOps, loc })}

        </div>
        <div class="dades-blk-rankings">
        ${isAllScope ? `
        <div class="dades-rankings-bar">
          <div class="dades-rankings-bar-group">
            <div class="observatori-mode-toggle-group">
              <button type="button" class="observatori-pill-btn ${this.rankingTierFilter === 'measured' ? 'active' : ''}" data-ranking-tier="measured">${this.esc(this.t('dades.tierFilterMeasured'))}</button>
              <button type="button" class="observatori-pill-btn ${this.rankingTierFilter === 'all' ? 'active' : ''}" data-ranking-tier="all">${this.esc(this.t('dades.tierFilterAll'))}</button>
            </div>
          </div>
          <div class="dades-rankings-bar-group">
            <div class="observatori-mode-toggle-group">
              <button type="button" class="observatori-pill-btn ${this.minVisitsOnly ? 'active' : ''}" data-toggle-min-visits="1">${this.esc(this.t('dades.minVisitsOn', { n: minVisitThreshold }))}</button>
              <button type="button" class="observatori-pill-btn ${!this.minVisitsOnly ? 'active' : ''}" data-toggle-min-visits="0">${this.esc(this.t('dades.minVisitsOff'))}</button>
            </div>
          </div>
        </div>
        ` : ''}

        <!-- Ranking: Lines with Most Delays -->
        ${this._renderReportLinesSection(mostDelayed, loc)}

        <!-- Ranking: Bottleneck Stops & Stop Heatmap -->
        ${this._renderReportStopsSection({ worstStops, isAllStopsMode, matchingPunctualCount, matchingTotalCount, matchingBottleneckCount, filterText, lineFilter })}
        </div>

        <!-- Ranking: Operators Performance -->
        ${this._renderReportOperatorsSection({
          agencies,
          netOps,
          loc,
          title: this.t('dades.opCompTitle') || 'Comparativa per Empresa Operadora'
        })}

      `;

      // The operator comparison goes below the GPS map, in its own container.
      const operatorsAt = html.indexOf('<!-- Ranking: Operators Performance -->');
      const operators = document.getElementById('journalism-operators-container');
      if (operators && operatorsAt >= 0) {
        operators.innerHTML = html.slice(operatorsAt);
        html = html.slice(0, operatorsAt);
      }
      if (report.isMoventis) {
        html += this.renderMoventisExtras(this.moventisData);
      }
      container.innerHTML = html;
      container.querySelectorAll('[data-bar-h]').forEach(el => { el.style.height = `${el.dataset.barH}%`; });
      this.initObservatoriTableScrolls();
    }
  });
})();
