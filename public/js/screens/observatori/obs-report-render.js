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
            <div style="display:flex; align-items:center; gap:0.4rem; color:var(--text-primary);">
              <span>⚡</span>
              <span><strong>${this.esc(this.t('dades.cacheTitle'))}</strong>${this.t('dades.cacheDesc', { time: this.esc(compiledTime) })}</span>
            </div>
            <div style="display:flex; align-items:center; gap:0.6rem;">
              <span class="dades-cache-instant">${this.esc(this.t('dades.cacheInstant'))}</span>
            </div>
          </div>
        ` : ''}

        <!-- KPI Stats Grid -->
        <div style="display:grid; grid-template-columns:repeat(auto-fit, minmax(200px, 1fr)); gap:0.85rem; margin-bottom:1.5rem;">
          <div style="background:var(--bg-elevated); border:1px solid var(--border-subtle); border-radius:12px; padding:1rem;">
            <div style="font-size:0.75rem; color:var(--text-muted); text-transform:uppercase;">${this.esc(this.t('dades.kpiVisits'))}</div>
            <div style="font-size:1.75rem; font-weight:700; color:var(--brand-primary); margin-top:0.25rem;">${(kpiSummary ? kpiSummary.totalVisits : (s.totalRecordedArrivals || 0)).toLocaleString(loc)}</div>
            <div style="font-size:0.72rem; color:var(--text-muted);">${kpiSummary ? this.esc(this.t('dades.allKpiOps', { n: kpiSummary.activeOps, h: this.currentHours })) : `${this.esc(this.t('dades.kpiMonitoredLines', { n: s.monitoredLinesCount || 0 }))}${s.hoursAnalyzed ? this.esc(this.t('dades.kpiLastHours', { h: s.hoursAnalyzed })) : ''}${s.totalSamples ? this.esc(this.t('dades.kpiIndivSamples', { n: s.totalSamples.toLocaleString(loc) })) : ''}`}</div>
          </div>

          <div style="background:var(--bg-elevated); border:1px solid var(--border-subtle); border-radius:12px; padding:1rem;">
            <div style="font-size:0.75rem; color:var(--text-muted); text-transform:uppercase;">${this.esc(this.t('dades.kpiPunctuality'))}</div>
            ${(() => {
              const pVal = kpiSummary ? kpiSummary.measuredPunctPct : s.networkPunctualityPct;
              return `<div style="font-size:1.75rem; font-weight:700; color:${pVal === null || pVal === undefined ? 'var(--text-muted)' : (pVal >= 85 ? 'var(--accent-live)' : 'var(--accent-warning)')}; margin-top:0.25rem;">${pVal === null || pVal === undefined ? '—' : `${Number(pVal).toLocaleString(loc)}%`}</div>
            <div style="font-size:0.72rem; color:var(--text-muted);">${kpiSummary ? this.esc(this.t('dades.allKpiMeasuredSub', { n: kpiSummary.measuredOpsCount })) : (s.networkPunctualityPct === null || s.networkPunctualityPct === undefined ? this.esc(this.t('dades.kpiNoVisits')) : this.esc(this.t('dades.kpiPunctBreakdown', { onTime: Number(s.networkPunctualityPct).toLocaleString(loc), early: Number(s.earlyPct || 0).toLocaleString(loc), late: Number(s.latePct || 0).toLocaleString(loc) })))}</div>`;
            })()}
          </div>

          <div style="background:var(--bg-elevated); border:1px solid var(--border-subtle); border-radius:12px; padding:1rem;">
            <div style="font-size:0.75rem; color:var(--text-muted); text-transform:uppercase;">${this.esc(this.t('dades.kpiAvgDelay'))}</div>
            ${(() => {
              const dVal = kpiSummary ? kpiSummary.measuredAvgDelay : s.networkAvgDelay;
              return `<div style="font-size:1.75rem; font-weight:700; color:var(--accent-scheduled); margin-top:0.25rem;">${dVal === null || dVal === undefined ? '—' : `${Number(dVal) > 0 ? '+' : ''}${dVal} min`}</div>
            <div style="font-size:0.72rem; color:var(--text-muted);">${kpiSummary ? this.esc(this.t('dades.allKpiMeasuredSub', { n: kpiSummary.measuredOpsCount })) : this.esc(this.t('dades.kpiAvgDelaySub'))}</div>`;
            })()}
          </div>

          <div style="background:var(--bg-elevated); border:1px solid var(--border-subtle); border-radius:12px; padding:1rem;">
            <div style="font-size:0.75rem; color:var(--text-muted); text-transform:uppercase;">${this.esc(this.t(kpiSummary ? 'dades.allKpiCancelled' : 'dades.kpiMaxDelay'))}</div>
            <div style="font-size:1.75rem; font-weight:700; color:var(--accent-danger); margin-top:0.25rem;">${kpiSummary ? kpiSummary.totalCancelled.toLocaleString(loc) : (s.networkMaxDelay === null || s.networkMaxDelay === undefined ? '—' : `${Number(s.networkMaxDelay) > 0 ? '+' : ''}${s.networkMaxDelay} min`)}</div>
            <div style="font-size:0.72rem; color:var(--text-muted);">${kpiSummary ? this.esc(this.t('dades.allKpiCancelledSub')) : (s.networkMaxDelay === null || s.networkMaxDelay === undefined ? this.esc(this.t('dades.kpiMaxDelayEmpty')) : this.esc(this.t('dades.kpiMaxDelaySub')))}</div>
          </div>
        </div>

        ${healthStripHtml}

        <!-- Sampling honesty: extrapolated rows are part of the KPIs above -->
        ${(() => {
          if (isAllScope) return '';
          const sb = s.samplingBreakdown;
          if (!sb || !sb.totalSamples || !(sb.nonRealtimeSamples > 0)) return '';
          return `
          <div style="background:rgba(56,189,248,0.06); border:1px solid rgba(56,189,248,0.22); border-radius:10px; padding:0.7rem 0.95rem; margin-bottom:1.25rem; font-size:0.76rem; color:var(--text-secondary); line-height:1.5;">
            <strong style="color:var(--accent-scheduled);">${this.esc(this.t('dades.samplingTitle'))}</strong>
            ${this.t('dades.samplingText', {
              total: this.esc(sb.totalSamples.toLocaleString(loc)),
              nonRt: this.esc(sb.nonRealtimeSamples.toLocaleString(loc)),
              pct: this.esc(sb.nonRealtimePct)
            })}
          </div>`;
        })()}

        <!-- Operator delay vs. Arribo's own passing time, on the operator's trip -->
        ${(() => {
          if (isAllScope) return '';
          const comp = s.delayMeasurementComparison;
          // A report cached by an older build lacks the operator_trip fields; skip the panel until it is regenerated.
          if (!comp || !comp.hasData || !comp.comparedVisits || comp.method !== 'operator_trip') return '';
          const signed = v => (v === null || v === undefined ? '—' : `${v > 0 ? '+' : ''}${Number(v).toLocaleString(loc)} min`);
          const pctStr = v => (v === null || v === undefined ? '—' : `${Number(v).toLocaleString(loc)}%`);
          const tone = v => (v === null || v === undefined ? 'var(--text-muted)' : v >= 75 ? 'var(--accent-live)' : v >= 60 ? 'var(--accent-warning)' : 'var(--accent-danger)');
          const chipTone = v => (v === null || v === undefined ? 'chip-neutral' : v >= 75 ? 'chip-live' : v >= 60 ? 'chip-estimated' : 'chip-danger');
          const num = v => (Number(v) || 0).toLocaleString(loc);
          const lines = (Array.isArray(comp.byLine) ? comp.byLine : []).filter(onLine);
          const hours = (Array.isArray(comp.byHour) ? comp.byHour : []).filter(h => h.comparedVisits >= 20);
          return `
          <div class="dades-contrast-panel">
            <div style="display:flex; align-items:center; justify-content:space-between; flex-wrap:wrap; gap:0.5rem; margin-bottom:0.35rem;">
              <strong class="dades-contrast-title">${this.esc(this.t('dades.contrastTitle'))}</strong>
              <span class="chip chip-plain ${chipTone(comp.agreementPct)}">
                ${this.esc(this.t('dades.contrastAgree', { pct: pctStr(comp.agreementPct) }))}
              </span>
            </div>
            ${netOps.length ? `<p class="dades-bus-only-note">${this.esc(this.t('dades.contrastBusOnly'))}</p>` : ''}
            <div>
              ${this.t('dades.contrastBody', {
                visits: this.esc(num(comp.comparedVisits)),
                opAvg: this.esc(signed(comp.operatorAvgDelay)),
                measAvg: this.esc(signed(comp.measuredAvgDelay)),
                bias: this.esc(signed(comp.biasMins))
              })}
            </div>
            <div style="margin-top:0.35rem;">
              <strong>${this.esc(this.t('dades.contrastTripConf', { pct: pctStr(comp.tripConfirmedPct) }))}</strong>
              ${this.esc(this.t('dades.contrastTripConfRest', { conf: num(comp.tripConfirmedVisits), checked: num(comp.tripCheckedVisits) }))}
            </div>
            ${lines.length ? this.renderScrollableTableWrapper({
              label: this.t('dades.contrastTitle'),
              style: 'margin-top:0.6rem;',
              content: `
              <table class="observatori-table">
                <caption class="sr-only">${this.esc(this.t('dades.contrastTitle'))}</caption>
                <thead>
                  <tr>
                    <th class="sticky-col" scope="col">${this.esc(this.t('dades.contrastColLine'))}</th>
                    <th scope="col">${this.esc(this.t('dades.contrastColVisits'))}</th>
                    <th scope="col">${this.esc(this.t('dades.contrastColAgree'))}</th>
                    <th scope="col">${this.esc(this.t('dades.contrastColBias'))}</th>
                    <th scope="col">${this.esc(this.t('dades.contrastColConfirmed'))}</th>
                  </tr>
                </thead>
                <tbody>
                  ${lines.map(l => {
                    const colour = this.getLineColor(l.lineCode);
                    return `
                  <tr>
                    <td class="sticky-col"><span class="observatori-line-badge" style="background:${colour}; color:${this.chipInk(colour)};">${this.esc(l.lineCode)}</span></td>
                    <td>${num(l.comparedVisits)}</td>
                    <td style="font-weight:700; color:${tone(l.agreementPct)};">${pctStr(l.agreementPct)}</td>
                    <td>${signed(l.biasMins)}</td>
                    <td>${pctStr(l.tripConfirmedPct)}</td>
                  </tr>`;
                  }).join('')}
                </tbody>
              </table>`
            }) : ''}
            ${hours.length ? `
            <div style="margin-top:0.6rem;">
              <div style="font-weight:600; color:var(--text-primary); margin-bottom:0.3rem;">${this.esc(this.t('dades.contrastByHour'))}</div>
              <div style="display:flex; flex-wrap:wrap; gap:0.35rem;">
                ${hours.map(h => `
                <span title="${this.esc(this.t('dades.contrastVisitsTip', { n: num(h.comparedVisits) }))}" style="font-family:var(--font-mono); font-size:0.72rem; padding:0.15rem 0.45rem; border-radius:6px; background:var(--bg-elevated); border:1px solid var(--border-subtle); color:${tone(h.agreementPct)};">
                  ${this.esc(h.hour)}h ${pctStr(h.agreementPct)}
                </span>`).join('')}
              </div>
            </div>` : ''}
          </div>`;
        })()}

        <!-- Hourly Delay Distribution & School Congestion Profile -->
        ${(() => {
          const hourly = report.hourlyDelays || [];
          const peakHours = report.peakHours || [];
          const hourlyNetOp = isAllScope && this.hourlyOp !== 'mataro'
            ? netOps.find(o => o.agencyId === this.hourlyOp && (o.hourlyDelays || []).some(h => h.visitCount > 0))
            : null;
          if (!report.railOp && !hourlyNetOp && hourly.length === 0 && peakHours.length === 0) return '';

          const hourlySelectHtml = isAllScope ? (() => {
            const opts = [['mataro', 'Mataró Bus'], ...netOps.filter(o => (o.hourlyDelays || []).some(h => h.visitCount > 0)).map(o => [o.agencyId, o.shortName || o.agency])];
            const cur = hourlyNetOp ? hourlyNetOp.agencyId : 'mataro';
            return `<select id="dades-hourly-op-select" class="dades-hourly-select" aria-label="${this.esc(this.t('dades.hourlySelectAria'))}">${opts.map(([id, label]) => `<option value="${this.esc(id)}"${id === cur ? ' selected' : ''}>${this.esc(label)}</option>`).join('')}</select>`;
          })() : '';

          const serviceOrder = hr => (hr + 20) % 24;
          const parsedHourly = hourly
            .map(h => {
              const raw = String(h?.hour ?? '').trim();
              const n = /^\d+$/.test(raw) ? parseInt(raw, 10) : NaN;
              return Number.isInteger(n) && n >= 0 && n <= 23 ? { h, n } : null;
            })
            .filter(Boolean)
            .sort((a, b) => serviceOrder(a.n) - serviceOrder(b.n));
          const firstActiveIdx = parsedHourly.findIndex(item => (Number(item.h.sampleCount) || 0) > 0);
          let lastActiveIdx = -1;
          for (let i = parsedHourly.length - 1; i >= 0; i--) {
            if ((Number(parsedHourly[i].h.sampleCount) || 0) > 0) {
              lastActiveIdx = i;
              break;
            }
          }
          const serviceHours = firstActiveIdx !== -1
            ? parsedHourly.slice(firstActiveIdx, lastActiveIdx + 1).map(item => item.h)
            : parsedHourly.filter(item => item.n >= 6 && item.n <= 23).map(item => item.h);
          const maxHDelay = Math.max(2, ...serviceHours.map(h => Math.abs(Number(h.avgDelay) || 0)));

          return `
          <div class="hourly-delays-section" style="margin-bottom:1.5rem;">
            ${(report.railOp || hourlyNetOp) ? `
              ${hourlySelectHtml ? `<div class="dades-hourly-controls">${hourlySelectHtml}</div>` : ''}
              ${this.renderRailHourly(report.railOp || hourlyNetOp, true)}
            ` : `<div class="hourly-chart-header">
              <div class="dades-hourly-controls">
                <h3 class="hourly-chart-title">
                  <span>${this.esc(this.t('dades.hourlyTitle'))}</span>
                </h3>
                ${hourlySelectHtml}
              </div>
              <div class="hourly-chart-legend">
                <div class="hourly-legend-item">
                  <span class="hourly-legend-dot op-fill-good" aria-hidden="true"></span>
                  <span>${this.esc(this.t('dades.hourlyLegendOnTime'))}</span>
                </div>
                <div class="hourly-legend-item">
                  <span class="hourly-legend-dot op-fill-mid" aria-hidden="true"></span>
                  <span>${this.esc(this.t('dades.hourlyLegendMod'))}</span>
                </div>
                <div class="hourly-legend-item">
                  <span class="hourly-legend-dot op-fill-bad" aria-hidden="true"></span>
                  <span>${this.esc(this.t('dades.hourlyLegendCrit'))}</span>
                </div>
              </div>
            </div>

            <!-- Congestion Bar Chart -->
            ${this.renderHourlyCongestionChart(serviceHours, maxHDelay, loc)}

            `}
            <!-- Peak Hours Ranking & Critical Bottlenecks -->
            ${!isAllScope && peakHours.length > 0 ? `
              <div style="font-size:0.85rem; font-weight:700; color:var(--text-secondary); margin-top:0.75rem;">
                ${this.esc(this.t('dades.peakHoursHeading'))}
              </div>
              <div class="peak-hours-grid" style="margin-top:0.5rem;">
                ${peakHours.slice(0, 3).map((ph, idx) => {
                  return `
                  <div class="peak-hour-card">
                    <div class="peak-hour-header">
                      <div class="peak-hour-time">
                        <span>${this.esc(ph.timeWindow)}</span>
                        <span style="font-size:0.7rem; color:var(--brand-primary); font-weight:700;">#${idx + 1}</span>
                      </div>
                    </div>

                    <div class="peak-hour-metrics">
                      <div class="peak-hour-stat">
                        <span class="stat-label">${this.esc(this.t('dades.peakAvgDelay'))}</span>
                        <strong class="stat-val ${ph.avgDelay >= (ph.severeFrom ?? 3) ? 'severe' : 'warning'}">${this.formatSignedDelay(ph.avgDelay)}</strong>
                      </div>
                      <div class="peak-hour-stat">
                        <span class="stat-label">${this.esc(this.t('dades.peakAffected'))}</span>
                        <strong class="stat-val">${ph.latePercentage}%</strong>
                      </div>
                      <div class="peak-hour-stat">
                        <span class="stat-label">${this.esc(this.t('dades.peakTrips'))}</span>
                        <strong class="stat-val">${(ph.sampleCount || 0).toLocaleString(loc)}</strong>
                      </div>
                    </div>

                    ${ph.worstStopsDuringHour && ph.worstStopsDuringHour.length > 0 ? `
                      <div class="peak-hour-bottlenecks">
                        <span class="bottlenecks-title">${this.esc(this.t('dades.peakBottlenecks'))}</span>
                        <div class="bottlenecks-list">
                          ${ph.worstStopsDuringHour.map(bs => `
                            <div class="bottleneck-item">
                              <span class="bottleneck-stop" title="${this.esc(bs.stopName)}">${this.esc(bs.stopName)}</span>
                              <span class="bottleneck-line"${bs.agencyId && bs.agencyId !== 'mataro' ? ` data-line="${this.esc(`${bs.agencyId}:${bs.lineCode}`)}"` : ''}>${this.esc(bs.lineCode)}</span>
                              <span class="bottleneck-delay">${this.formatSignedDelay(bs.avgDelay, 'm')}</span>
                            </div>
                          `).join('')}
                        </div>
                      </div>
                    ` : ''}
                  </div>
                `;
                }).join('')}
              </div>
            ` : ''}
          </div>
          `;
        })()}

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
        <div class="observatori-table-container" style="margin-bottom:1.5rem;">
          <div class="observatori-table-header-row">
            <h3 class="observatori-table-title">
              <span style="display:flex; align-items:center; gap:0.4rem;">${this.esc(this.t('dades.opCompTitle') || 'Comparativa per Empresa Operadora')}</span>
            </h3>
            <span class="observatori-table-subtitle">${this.esc(this.t('dades.clickToSort'))}</span>
          </div>
          ${agencies.length === 0 ? `<div style="color:var(--text-muted); font-size:0.85rem; padding:0.8rem; background:var(--bg-elevated); border-radius:8px;">${this.esc(this.t('dades.opCompEmpty'))}</div>` : `
            ${this.renderTableScrollHint()}
            ${this.renderScrollableTableWrapper({
              label: this.t('dades.opCompTitle') || 'Comparativa per Empresa Operadora',
              content: `
              <table class="observatori-table">
              <caption class="sr-only">${this.esc(this.t('dades.opCompTitle') || 'Comparativa per Empresa Operadora')}</caption>
              <thead>
                <tr>
                  ${this.renderSortableHeader('agencies', 'agency', this.t('dades.colCompany'), 'sticky-col')}
                  ${this.renderSortableHeader('agencies', 'linesCount', this.t('dades.colLinesCount'), 'observatori-col-desktop')}
                  ${this.renderSortableHeader('agencies', 'totalSamples', this.t('dades.colVisits'), 'observatori-col-desktop')}
                  ${this.renderSortableHeader('agencies', 'avgDelay', this.t('dades.colAvgDelay'))}
                  ${this.renderSortableHeader('agencies', 'onTimePct', this.t('dades.colPunctualityIndex'))}
                </tr>
              </thead>
              <tbody>
                ${agencies.map(a => {
                  const aAvg = this.formatSignedDelay(a.avgDelay);
                  const onTime = a.onTimePct !== undefined && a.onTimePct !== null ? Number(a.onTimePct) : null;
                  const tier = a.tier || 'measured';
                  const tierChipCls = tier === 'predicted' ? 'chip-estimated' : (tier === 'timetable' ? 'chip-scheduled' : 'chip-live');
                  const scopeTarget = a.agencyId || 'mataro';
                  const jumpTitle = this.t('dades.opJumpTitle', { op: a.agency });
                  const opCellContent = `${this.esc(a.agency)} <span class="chip chip-plain ${tierChipCls} op-inline-chip" data-tier="${this.esc(tier)}">${this.esc(this.t(`tier.${tier}`))}</span>${netOps.length ? `<span class="dades-op-rule">${this.esc(this.t('dades.opRule', { n: a.onTimeMaxMins }))}</span>` : ''}<span class="dades-op-jump-arrow" aria-hidden="true">→</span>`;
                  return `
                  <tr class="dades-op-row-clickable" data-jump-scope="${this.esc(scopeTarget)}" title="${this.esc(jumpTitle)}">
                    <td class="sticky-col" style="font-weight:700; color:var(--text-primary);">${this.renderCellButton({
                      content: opCellContent,
                      className: 'dades-op-jump-btn',
                      attrs: `data-jump-scope="${this.esc(scopeTarget)}"`,
                      title: jumpTitle,
                      ariaLabel: jumpTitle
                    })}</td>
                    <td class="observatori-col-desktop" style="color:var(--text-muted); text-align:center;">${a.linesCount || 0}</td>
                    <td class="observatori-col-desktop" style="color:var(--text-muted);">${(a.totalVisits || a.totalSamples || 0).toLocaleString(loc)}</td>
                    <td style="font-weight:700; color:${this.delayColor(a.avgDelay, a.onTimeMaxMins ?? 3)}; white-space:nowrap;">${aAvg}</td>
                    <td style="white-space:nowrap;">
                      <span style="font-weight:700; color:${onTime === null ? 'var(--text-muted)' : (onTime >= 85 ? 'var(--accent-live)' : 'var(--accent-warning)')};">${onTime === null ? '—' : `${onTime.toLocaleString(loc)}%`}</span>
                      <span style="font-size:0.7rem; color:var(--text-muted); margin-left:0.3rem;">${this.esc(this.t('dades.opOnTimeWord'))}${a.earlyPct ? this.esc(this.t('dades.opEarlyPart', { n: Number(a.earlyPct).toLocaleString(loc) })) : ''}${a.latePct ? this.esc(this.t('dades.opLatePart', { n: Number(a.latePct).toLocaleString(loc) })) : ''}</span>
                    </td>
                  </tr>
                `;}).join('')}
              </tbody>
            </table>`
            })}
        `}
        </div>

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
