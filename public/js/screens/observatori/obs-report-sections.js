/**
 * Observatori journalism report section builders (delay comparison, hourly/peak, and operators).
 */
(() => {
  'use strict';

  Object.assign(globalThis.ObservatoriApp.prototype, {
    _renderReportDelayComparisonSection({ isAllScope, summary, netOps, onLine, loc }) {
      if (isAllScope) return '';
      const comp = summary.delayMeasurementComparison;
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
            <div class="dades-contrast-header">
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
            <div class="dades-contrast-conf">
              <strong>${this.esc(this.t('dades.contrastTripConf', { pct: pctStr(comp.tripConfirmedPct) }))}</strong>
              ${this.esc(this.t('dades.contrastTripConfRest', { conf: num(comp.tripConfirmedVisits), checked: num(comp.tripCheckedVisits) }))}
            </div>
            ${lines.length ? this.renderScrollableTableWrapper({
              label: this.t('dades.contrastTitle'),
              className: 'observatori-table-wrapper dades-contrast-table-wrap',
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
                    <td class="u-fw-700" style="color:${tone(l.agreementPct)};">${pctStr(l.agreementPct)}</td>
                    <td>${signed(l.biasMins)}</td>
                    <td>${pctStr(l.tripConfirmedPct)}</td>
                  </tr>`;
                  }).join('')}
                </tbody>
              </table>`
            }) : ''}
            ${hours.length ? `
            <div class="dades-contrast-hours">
              <div class="dades-contrast-hours-title">${this.esc(this.t('dades.contrastByHour'))}</div>
              <div class="dades-contrast-hours-list">
                ${hours.map(h => `
                <span class="dades-contrast-hour-pill" title="${this.esc(this.t('dades.contrastVisitsTip', { n: num(h.comparedVisits) }))}" style="color:${tone(h.agreementPct)};">
                  ${this.esc(h.hour)}h ${pctStr(h.agreementPct)}
                </span>`).join('')}
              </div>
            </div>` : ''}
          </div>`;
    },

    _renderReportHourlySection({ report, isAllScope, netOps, loc }) {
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
          <div class="hourly-delays-section">
            ${(report.railOp || hourlyNetOp) ? `
              ${this.renderRailHourly(report.railOp || hourlyNetOp, true, hourlySelectHtml)}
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
              <div class="peak-hours-heading">
                ${this.esc(this.t('dades.peakHoursHeading'))}
              </div>
              <div class="peak-hours-grid peak-hours-grid-tight">
                ${peakHours.slice(0, 3).map((ph, idx) => {
                  return `
                  <div class="peak-hour-card">
                    <div class="peak-hour-header">
                      <div class="peak-hour-time">
                        <span>${this.esc(ph.timeWindow)}</span>
                        <span class="peak-hour-rank">#${idx + 1}</span>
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
    },

    _renderReportOperatorsSection({ agencies, netOps, loc, title }) {
      const opCompTitle = title || this.t('dades.opCompTitle') || 'Comparativa per Empresa Operadora';
      return `
        <div class="observatori-table-container">
          <div class="observatori-table-header-row">
            <h3 class="observatori-table-title">
              <span class="observatori-table-title-inner">${this.esc(opCompTitle)}</span>
            </h3>
            <span class="observatori-table-subtitle">${this.esc(this.t('dades.clickToSort'))}</span>
          </div>
          ${agencies.length === 0 ? `<div class="observatori-empty-box">${this.esc(this.t('dades.opCompEmpty'))}</div>` : `
            ${this.renderTableScrollHint()}
            ${this.renderScrollableTableWrapper({
              label: opCompTitle,
              content: `
              <table class="observatori-table">
              <caption class="sr-only">${this.esc(opCompTitle)}</caption>
              <thead>
                <tr>
                  ${this.renderSortableHeader('agencies', 'agency', this.t('dades.colCompany'), 'sticky-col')}
                  ${this.renderSortableHeader('agencies', 'linesCount', this.t('dades.viewRankingsCompact'), 'observatori-col-desktop')}
                  ${this.renderSortableHeader('agencies', 'totalSamples', this.t('dades.colVisits'), 'observatori-col-desktop')}
                  ${this.renderSortableHeader('agencies', 'avgDelay', this.t('dades.peakAvgDelay'))}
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
                    <td class="sticky-col">${this.renderCellButton({
                      content: opCellContent,
                      className: 'dades-op-jump-btn',
                      attrs: `data-jump-scope="${this.esc(scopeTarget)}"`,
                      title: jumpTitle,
                      ariaLabel: jumpTitle
                    })}</td>
                    <td class="observatori-col-desktop observatori-cell-muted-center">${a.linesCount || 0}</td>
                    <td class="observatori-col-desktop observatori-cell-muted">${(a.totalVisits || a.totalSamples || 0).toLocaleString(loc)}</td>
                    <td class="observatori-cell-delay" style="color:${this.delayColor(a.avgDelay, a.onTimeMaxMins ?? 3)};">${aAvg}</td>
                    <td class="u-nowrap">
                      <span class="u-fw-700 ${onTime === null ? 'u-text-muted' : (onTime >= 85 ? 'u-text-live' : 'u-text-warning')}">${onTime === null ? '—' : `${onTime.toLocaleString(loc)}%`}</span>
                      <span class="observatori-op-punct-meta">${this.esc(this.t('dades.opOnTimeWord'))}${a.earlyPct ? this.esc(this.t('dades.opEarlyPart', { n: Number(a.earlyPct).toLocaleString(loc) })) : ''}${a.latePct ? this.esc(this.t('dades.opLatePart', { n: Number(a.latePct).toLocaleString(loc) })) : ''}</span>
                    </td>
                  </tr>
                `;}).join('')}
              </tbody>
            </table>`
            })}
        `}
        </div>`;
    }
  });
})();
