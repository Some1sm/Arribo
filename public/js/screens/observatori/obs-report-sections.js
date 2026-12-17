/**
 * Observatori journalism report section builders (KPIs, contrast, hourly, operators).
 */

export function buildAllScopeKpiSummary(agencies) {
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
}

export function renderHealthStrip(app, agencies, netOps, loc) {
  const pills = agencies.map(a => {
    const id = a.agencyId || 'mataro';
    const pct = a.onTimePct !== null && a.onTimePct !== undefined ? Number(a.onTimePct) : null;
    const dotCls = pct === null ? '' : (pct >= 80 ? '' : (pct >= 60 ? ' is-warn' : ' is-bad'));
    const shortLabel = id === 'mataro' ? 'Mataró Bus' : (netOps.find(o => o.agencyId === id)?.shortName || a.agency);
    const meta = pct !== null ? `${pct.toLocaleString(loc)}%` : `${(a.totalVisits || a.totalSamples || 0).toLocaleString(loc)}`;
    return `<button type="button" class="dades-health-pill" data-jump-scope="${app.esc(id)}" title="${app.esc(app.t('dades.opJumpTitle', { op: a.agency }))}"><span class="dades-health-dot${dotCls}" aria-hidden="true"></span><span>${app.esc(shortLabel)}</span><span class="dades-health-pill-meta">${app.esc(meta)}</span></button>`;
  }).join('');
  return `<section class="dades-health-strip" aria-label="${app.esc(app.t('dades.healthStripTitle'))}">
    <div class="dades-health-strip-head">
      <span class="dades-health-strip-title">${app.esc(app.t('dades.healthStripTitle'))}</span>
      <span class="dades-health-strip-hint">${app.esc(app.t('dades.healthStripHint'))}</span>
    </div>
    <div class="dades-health-pills">${pills}</div>
  </section>`;
}

export function renderReportKpiGrid(app, s, kpiSummary, loc) {
  const pVal = kpiSummary ? kpiSummary.measuredPunctPct : s.networkPunctualityPct;
  const dVal = kpiSummary ? kpiSummary.measuredAvgDelay : s.networkAvgDelay;
  return `
    <div style="display:grid; grid-template-columns:repeat(auto-fit, minmax(200px, 1fr)); gap:0.85rem; margin-bottom:1.5rem;">
      <div style="background:var(--bg-elevated); border:1px solid var(--border-subtle); border-radius:12px; padding:1rem;">
        <div style="font-size:0.75rem; color:var(--text-muted); text-transform:uppercase;">${app.esc(app.t('dades.kpiVisits'))}</div>
        <div style="font-size:1.75rem; font-weight:700; color:var(--brand-primary); margin-top:0.25rem;">${(kpiSummary ? kpiSummary.totalVisits : (s.totalRecordedArrivals || 0)).toLocaleString(loc)}</div>
        <div style="font-size:0.72rem; color:var(--text-muted);">${kpiSummary ? app.esc(app.t('dades.allKpiOps', { n: kpiSummary.activeOps, h: app.currentHours })) : `${app.esc(app.t('dades.kpiMonitoredLines', { n: s.monitoredLinesCount || 0 }))}${s.hoursAnalyzed ? app.esc(app.t('dades.kpiLastHours', { h: s.hoursAnalyzed })) : ''}${s.totalSamples ? app.esc(app.t('dades.kpiIndivSamples', { n: s.totalSamples.toLocaleString(loc) })) : ''}`}</div>
      </div>

      <div style="background:var(--bg-elevated); border:1px solid var(--border-subtle); border-radius:12px; padding:1rem;">
        <div style="font-size:0.75rem; color:var(--text-muted); text-transform:uppercase;">${app.esc(app.t('dades.kpiPunctuality'))}</div>
        <div style="font-size:1.75rem; font-weight:700; color:${pVal === null || pVal === undefined ? 'var(--text-muted)' : (pVal >= 85 ? 'var(--accent-live)' : 'var(--accent-warning)')}; margin-top:0.25rem;">${pVal === null || pVal === undefined ? '—' : `${Number(pVal).toLocaleString(loc)}%`}</div>
        <div style="font-size:0.72rem; color:var(--text-muted);">${kpiSummary ? app.esc(app.t('dades.allKpiMeasuredSub', { n: kpiSummary.measuredOpsCount })) : (s.networkPunctualityPct === null || s.networkPunctualityPct === undefined ? app.esc(app.t('dades.kpiNoVisits')) : app.esc(app.t('dades.kpiPunctBreakdown', { onTime: Number(s.networkPunctualityPct).toLocaleString(loc), early: Number(s.earlyPct || 0).toLocaleString(loc), late: Number(s.latePct || 0).toLocaleString(loc) })))}</div>
      </div>

      <div style="background:var(--bg-elevated); border:1px solid var(--border-subtle); border-radius:12px; padding:1rem;">
        <div style="font-size:0.75rem; color:var(--text-muted); text-transform:uppercase;">${app.esc(app.t('dades.kpiAvgDelay'))}</div>
        <div style="font-size:1.75rem; font-weight:700; color:var(--accent-scheduled); margin-top:0.25rem;">${dVal === null || dVal === undefined ? '—' : `${Number(dVal) > 0 ? '+' : ''}${dVal} min`}</div>
        <div style="font-size:0.72rem; color:var(--text-muted);">${kpiSummary ? app.esc(app.t('dades.allKpiMeasuredSub', { n: kpiSummary.measuredOpsCount })) : app.esc(app.t('dades.kpiAvgDelaySub'))}</div>
      </div>

      <div style="background:var(--bg-elevated); border:1px solid var(--border-subtle); border-radius:12px; padding:1rem;">
        <div style="font-size:0.75rem; color:var(--text-muted); text-transform:uppercase;">${app.esc(app.t(kpiSummary ? 'dades.allKpiCancelled' : 'dades.kpiMaxDelay'))}</div>
        <div style="font-size:1.75rem; font-weight:700; color:var(--accent-danger); margin-top:0.25rem;">${kpiSummary ? kpiSummary.totalCancelled.toLocaleString(loc) : (s.networkMaxDelay === null || s.networkMaxDelay === undefined ? '—' : `${Number(s.networkMaxDelay) > 0 ? '+' : ''}${s.networkMaxDelay} min`)}</div>
        <div style="font-size:0.72rem; color:var(--text-muted);">${kpiSummary ? app.esc(app.t('dades.allKpiCancelledSub')) : (s.networkMaxDelay === null || s.networkMaxDelay === undefined ? app.esc(app.t('dades.kpiMaxDelayEmpty')) : app.esc(app.t('dades.kpiMaxDelaySub')))}</div>
      </div>
    </div>`;
}

export function renderSamplingHonesty(app, s, isAllScope, loc) {
  if (isAllScope) return '';
  const sb = s.samplingBreakdown;
  if (!sb || !sb.totalSamples || !(sb.nonRealtimeSamples > 0)) return '';
  return `
  <div style="background:rgba(56,189,248,0.06); border:1px solid rgba(56,189,248,0.22); border-radius:10px; padding:0.7rem 0.95rem; margin-bottom:1.25rem; font-size:0.76rem; color:var(--text-secondary); line-height:1.5;">
    <strong style="color:var(--accent-scheduled);">${app.esc(app.t('dades.samplingTitle'))}</strong>
    ${app.t('dades.samplingText', {
      total: app.esc(sb.totalSamples.toLocaleString(loc)),
      nonRt: app.esc(sb.nonRealtimeSamples.toLocaleString(loc)),
      pct: app.esc(sb.nonRealtimePct)
    })}
  </div>`;
}

export function renderContrastPanel(app, s, isAllScope, netOps, onLine, loc) {
  if (isAllScope) return '';
  const comp = s.delayMeasurementComparison;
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
      <strong class="dades-contrast-title">${app.esc(app.t('dades.contrastTitle'))}</strong>
      <span class="chip chip-plain ${chipTone(comp.agreementPct)}">
        ${app.esc(app.t('dades.contrastAgree', { pct: pctStr(comp.agreementPct) }))}
      </span>
    </div>
    ${netOps.length ? `<p class="dades-bus-only-note">${app.esc(app.t('dades.contrastBusOnly'))}</p>` : ''}
    <div>
      ${app.t('dades.contrastBody', {
        visits: app.esc(num(comp.comparedVisits)),
        opAvg: app.esc(signed(comp.operatorAvgDelay)),
        measAvg: app.esc(signed(comp.measuredAvgDelay)),
        bias: app.esc(signed(comp.biasMins))
      })}
    </div>
    <div style="margin-top:0.35rem;">
      <strong>${app.esc(app.t('dades.contrastTripConf', { pct: pctStr(comp.tripConfirmedPct) }))}</strong>
      ${app.esc(app.t('dades.contrastTripConfRest', { conf: num(comp.tripConfirmedVisits), checked: num(comp.tripCheckedVisits) }))}
    </div>
    ${lines.length ? app.renderScrollableTableWrapper({
      label: app.t('dades.contrastTitle'),
      style: 'margin-top:0.6rem;',
      content: `
      <table class="observatori-table">
        <caption class="sr-only">${app.esc(app.t('dades.contrastTitle'))}</caption>
        <thead>
          <tr>
            <th class="sticky-col" scope="col">${app.esc(app.t('dades.contrastColLine'))}</th>
            <th scope="col">${app.esc(app.t('dades.contrastColVisits'))}</th>
            <th scope="col">${app.esc(app.t('dades.contrastColAgree'))}</th>
            <th scope="col">${app.esc(app.t('dades.contrastColBias'))}</th>
            <th scope="col">${app.esc(app.t('dades.contrastColConfirmed'))}</th>
          </tr>
        </thead>
        <tbody>
          ${lines.map(l => {
            const colour = app.getLineColor(l.lineCode);
            return `
          <tr>
            <td class="sticky-col"><span class="observatori-line-badge" style="background:${colour}; color:${app.chipInk(colour)};">${app.esc(l.lineCode)}</span></td>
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
      <div style="font-weight:600; color:var(--text-primary); margin-bottom:0.3rem;">${app.esc(app.t('dades.contrastByHour'))}</div>
      <div style="display:flex; flex-wrap:wrap; gap:0.35rem;">
        ${hours.map(h => `
        <span title="${app.esc(app.t('dades.contrastVisitsTip', { n: num(h.comparedVisits) }))}" style="font-family:var(--font-mono); font-size:0.72rem; padding:0.15rem 0.45rem; border-radius:6px; background:var(--bg-elevated); border:1px solid var(--border-subtle); color:${tone(h.agreementPct)};">
          ${app.esc(h.hour)}h ${pctStr(h.agreementPct)}
        </span>`).join('')}
      </div>
    </div>` : ''}
  </div>`;
}

export function renderHourlySection(app, report, isAllScope, netOps, loc) {
  const hourly = report.hourlyDelays || [];
  const peakHours = report.peakHours || [];
  const hourlyNetOp = isAllScope && app.hourlyOp !== 'mataro'
    ? netOps.find(o => o.agencyId === app.hourlyOp && (o.hourlyDelays || []).some(h => h.visitCount > 0))
    : null;
  if (!report.railOp && !hourlyNetOp && hourly.length === 0 && peakHours.length === 0) return '';

  const hourlySelectHtml = isAllScope ? (() => {
    const opts = [['mataro', 'Mataró Bus'], ...netOps.filter(o => (o.hourlyDelays || []).some(h => h.visitCount > 0)).map(o => [o.agencyId, o.shortName || o.agency])];
    const cur = hourlyNetOp ? hourlyNetOp.agencyId : 'mataro';
    return `<select id="dades-hourly-op-select" class="dades-hourly-select" aria-label="${app.esc(app.t('dades.hourlySelectAria'))}">${opts.map(([id, label]) => `<option value="${app.esc(id)}"${id === cur ? ' selected' : ''}>${app.esc(label)}</option>`).join('')}</select>`;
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
      ${app.renderRailHourly(report.railOp || hourlyNetOp, true, hourlySelectHtml)}
    ` : `<div class="hourly-chart-header">
      <div class="dades-hourly-controls">
        <h3 class="hourly-chart-title">
          <span>${app.esc(app.t('dades.hourlyTitle'))}</span>
        </h3>
        ${hourlySelectHtml}
      </div>
      <div class="hourly-chart-legend">
        <div class="hourly-legend-item">
          <span class="hourly-legend-dot op-fill-good" aria-hidden="true"></span>
          <span>${app.esc(app.t('dades.hourlyLegendOnTime'))}</span>
        </div>
        <div class="hourly-legend-item">
          <span class="hourly-legend-dot op-fill-mid" aria-hidden="true"></span>
          <span>${app.esc(app.t('dades.hourlyLegendMod'))}</span>
        </div>
        <div class="hourly-legend-item">
          <span class="hourly-legend-dot op-fill-bad" aria-hidden="true"></span>
          <span>${app.esc(app.t('dades.hourlyLegendCrit'))}</span>
        </div>
      </div>
    </div>

    ${app.renderHourlyCongestionChart(serviceHours, maxHDelay, loc)}
    `}
    ${!isAllScope && peakHours.length > 0 ? `
      <div style="font-size:0.85rem; font-weight:700; color:var(--text-secondary); margin-top:0.75rem;">
        ${app.esc(app.t('dades.peakHoursHeading'))}
      </div>
      <div class="peak-hours-grid" style="margin-top:0.5rem;">
        ${peakHours.slice(0, 3).map((ph, idx) => `
          <div class="peak-hour-card">
            <div class="peak-hour-header">
              <div class="peak-hour-time">
                <span>${app.esc(ph.timeWindow)}</span>
                <span style="font-size:0.7rem; color:var(--brand-primary); font-weight:700;">#${idx + 1}</span>
              </div>
            </div>

            <div class="peak-hour-metrics">
              <div class="peak-hour-stat">
                <span class="stat-label">${app.esc(app.t('dades.peakAvgDelay'))}</span>
                <strong class="stat-val ${ph.avgDelay >= (ph.severeFrom ?? 3) ? 'severe' : 'warning'}">${app.formatSignedDelay(ph.avgDelay)}</strong>
              </div>
              <div class="peak-hour-stat">
                <span class="stat-label">${app.esc(app.t('dades.peakAffected'))}</span>
                <strong class="stat-val">${ph.latePercentage}%</strong>
              </div>
              <div class="peak-hour-stat">
                <span class="stat-label">${app.esc(app.t('dades.peakTrips'))}</span>
                <strong class="stat-val">${(ph.sampleCount || 0).toLocaleString(loc)}</strong>
              </div>
            </div>

            ${ph.worstStopsDuringHour && ph.worstStopsDuringHour.length > 0 ? `
              <div class="peak-hour-bottlenecks">
                <span class="bottlenecks-title">${app.esc(app.t('dades.peakBottlenecks'))}</span>
                <div class="bottlenecks-list">
                  ${ph.worstStopsDuringHour.map(bs => `
                    <div class="bottleneck-item">
                      <span class="bottleneck-stop" title="${app.esc(bs.stopName)}">${app.esc(bs.stopName)}</span>
                      <span class="bottleneck-line"${bs.agencyId && bs.agencyId !== 'mataro' ? ` data-line="${app.esc(`${bs.agencyId}:${bs.lineCode}`)}"` : ''}>${app.esc(bs.lineCode)}</span>
                      <span class="bottleneck-delay">${app.formatSignedDelay(bs.avgDelay, 'm')}</span>
                    </div>
                  `).join('')}
                </div>
              </div>
            ` : ''}
          </div>
        `).join('')}
      </div>
    ` : ''}
  </div>`;
}

export function renderOperatorsComparisonSection(app, agencies, netOps, loc) {
  return `
    <div class="observatori-table-container" style="margin-bottom:1.5rem;">
      <div class="observatori-table-header-row">
        <h3 class="observatori-table-title">
          <span style="display:flex; align-items:center; gap:0.4rem;">${app.esc(app.t('dades.opCompTitle') || 'Comparativa per Empresa Operadora')}</span>
        </h3>
        <span class="observatori-table-subtitle">${app.esc(app.t('dades.clickToSort'))}</span>
      </div>
      ${agencies.length === 0 ? `<div style="color:var(--text-muted); font-size:0.85rem; padding:0.8rem; background:var(--bg-elevated); border-radius:8px;">${app.esc(app.t('dades.opCompEmpty'))}</div>` : `
        ${app.renderTableScrollHint()}
        ${app.renderScrollableTableWrapper({
          label: app.t('dades.opCompTitle') || 'Comparativa per Empresa Operadora',
          content: `
          <table class="observatori-table">
          <caption class="sr-only">${app.esc(app.t('dades.opCompTitle') || 'Comparativa per Empresa Operadora')}</caption>
          <thead>
            <tr>
              ${app.renderSortableHeader('agencies', 'agency', app.t('dades.colCompany'), 'sticky-col')}
              ${app.renderSortableHeader('agencies', 'linesCount', app.t('dades.colLinesCount'), 'observatori-col-desktop')}
              ${app.renderSortableHeader('agencies', 'totalSamples', app.t('dades.colVisits'), 'observatori-col-desktop')}
              ${app.renderSortableHeader('agencies', 'avgDelay', app.t('dades.colAvgDelay'))}
              ${app.renderSortableHeader('agencies', 'onTimePct', app.t('dades.colPunctualityIndex'))}
            </tr>
          </thead>
          <tbody>
            ${agencies.map(a => {
              const aAvg = app.formatSignedDelay(a.avgDelay);
              const onTime = a.onTimePct !== undefined && a.onTimePct !== null ? Number(a.onTimePct) : null;
              const tier = a.tier || 'measured';
              const tierChipCls = tier === 'predicted' ? 'chip-estimated' : (tier === 'timetable' ? 'chip-scheduled' : 'chip-live');
              const scopeTarget = a.agencyId || 'mataro';
              const jumpTitle = app.t('dades.opJumpTitle', { op: a.agency });
              const opCellContent = `${app.esc(a.agency)} <span class="chip chip-plain ${tierChipCls} op-inline-chip" data-tier="${app.esc(tier)}">${app.esc(app.t(`tier.${tier}`))}</span>${netOps.length ? `<span class="dades-op-rule">${app.esc(app.t('dades.opRule', { n: a.onTimeMaxMins }))}</span>` : ''}<span class="dades-op-jump-arrow" aria-hidden="true">→</span>`;
              return `
              <tr class="dades-op-row-clickable" data-jump-scope="${app.esc(scopeTarget)}" title="${app.esc(jumpTitle)}">
                <td class="sticky-col" style="font-weight:700; color:var(--text-primary);">${app.renderCellButton({
                  content: opCellContent,
                  className: 'dades-op-jump-btn',
                  attrs: `data-jump-scope="${app.esc(scopeTarget)}"`,
                  title: jumpTitle,
                  ariaLabel: jumpTitle
                })}</td>
                <td class="observatori-col-desktop" style="color:var(--text-muted); text-align:center;">${a.linesCount || 0}</td>
                <td class="observatori-col-desktop" style="color:var(--text-muted);">${(a.totalVisits || a.totalSamples || 0).toLocaleString(loc)}</td>
                <td style="font-weight:700; color:${app.delayColor(a.avgDelay, a.onTimeMaxMins ?? 3)}; white-space:nowrap;">${aAvg}</td>
                <td style="white-space:nowrap;">
                  <span style="font-weight:700; color:${onTime === null ? 'var(--text-muted)' : (onTime >= 85 ? 'var(--accent-live)' : 'var(--accent-warning)')};">${onTime === null ? '—' : `${onTime.toLocaleString(loc)}%`}</span>
                  <span style="font-size:0.7rem; color:var(--text-muted); margin-left:0.3rem;">${app.esc(app.t('dades.opOnTimeWord'))}${a.earlyPct ? app.esc(app.t('dades.opEarlyPart', { n: Number(a.earlyPct).toLocaleString(loc) })) : ''}${a.latePct ? app.esc(app.t('dades.opLatePart', { n: Number(a.latePct).toLocaleString(loc) })) : ''}</span>
                </td>
              </tr>
            `;
            }).join('')}
          </tbody>
        </table>`
        })}
    `}
    </div>`;
}
