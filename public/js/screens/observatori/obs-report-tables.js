/**
 * Observatori journalism report ranking tables (lines and stops sections).
 */

export function renderReportLinesSection(app, mostDelayed, loc) {
  const linesLimit = app.linesLimit || 15;
  const totalLines = mostDelayed.length;
  const displayedLines = mostDelayed.slice(0, linesLimit);
  const hasMoreLines = totalLines > linesLimit;
  return `
    <div class="observatori-table-container" style="margin-bottom:1.5rem;">
      <div class="observatori-table-header-row">
        <h3 class="observatori-table-title">
          <span>${app.esc(app.t('dades.linesTitle'))}</span>
          <span class="observatori-table-subtitle">${app.esc(app.t('dades.showingOf', { shown: displayedLines.length, total: totalLines }))}</span>
        </h3>
        <div class="observatori-filter-toolbar">
          ${totalLines > 15 ? `
          <div class="observatori-filter-group">
            <button type="button" class="observatori-pill-btn ${linesLimit === 15 ? 'active' : ''}" data-lines-limit="15">${app.esc(app.t('dades.topN', { n: 15 }))}</button>
            <button type="button" class="observatori-pill-btn ${linesLimit === 30 ? 'active' : ''}" data-lines-limit="30">${app.esc(app.t('dades.topN', { n: 30 }))}</button>
            <button type="button" class="observatori-pill-btn ${linesLimit >= 9999 ? 'active' : ''}" data-lines-limit="9999">${app.esc(app.t('dades.allCount', { n: totalLines }))}</button>
          </div>` : ''}
          <span class="observatori-table-subtitle">${app.esc(app.t('dades.clickToSort'))}</span>
        </div>
      </div>
      ${totalLines === 0 ? `<div style="color:var(--text-muted); font-size:0.85rem; padding:0.8rem; background:var(--bg-elevated); border-radius:8px;">${app.esc(app.t('dades.linesEmpty'))}</div>` : `
        ${app.renderTableScrollHint()}
        ${app.renderScrollableTableWrapper({
          label: app.t('dades.linesTitle'),
          content: `
          <table class="observatori-table">
            <caption class="sr-only">${app.esc(app.t('dades.linesTitle'))}</caption>
            <thead>
              <tr>
                ${app.renderSortableHeader('mostDelayed', 'lineCode', app.t('dades.colLine'), 'sticky-col')}
                ${app.renderSortableHeader('mostDelayed', 'avgDelay', app.t('dades.colAvgDelay'))}
                ${app.renderSortableHeader('mostDelayed', 'onTimePercentage', app.t('dades.colOnTimePct'))}
                ${app.renderSortableHeader('mostDelayed', 'maxDelay', app.t('dades.colMaxDelay'), 'observatori-col-desktop')}
                ${app.renderSortableHeader('mostDelayed', 'sampleCount', app.t('dades.colVisits'), 'observatori-col-desktop')}
                ${app.renderSortableHeader('mostDelayed', 'agency', app.t('dades.colOperator'), 'observatori-col-desktop')}
              </tr>
            </thead>
            <tbody>
              ${displayedLines.map((l, i) => {
                const avgStr = app.formatSignedDelay(l.avgDelay);
                const maxStr = app.formatSignedDelay(l.maxDelay);
                const onTime = l.onTimePercentage !== null && l.onTimePercentage !== undefined && Number.isFinite(Number(l.onTimePercentage))
                  ? Number(l.onTimePercentage)
                  : null;
                const isL95 = (l.lineCode || '').toUpperCase() === 'L95';
                return `
                <tr>
                  <td class="sticky-col" style="font-weight:700; color:var(--text-primary);">
                    <div class="observatori-line-cell">
                      <span class="observatori-rank-num">#${i + 1}</span>
                      <span class="observatori-line-badge"${l.agencyId && l.agencyId !== 'mataro' ? ` data-line="${app.esc(`${l.agencyId}:${l.lineCode}`)}"` : ''}>${app.esc(l.lineCode)}</span>
                      <span class="observatori-line-name" title="${app.esc(l.name)}">${app.esc(l.name)}</span>
                    </div>
                  </td>
                  <td style="font-weight:700; color:${app.delayColor(l.avgDelay, l.onTimeMaxMins ?? 3)}; white-space:nowrap;">
                    ${avgStr}
                  </td>
                  <td style="white-space:nowrap;${onTime === null ? ' color:var(--text-muted); font-weight:600;' : ''}">
                    ${onTime === null ? '—' : `<div style="display:flex; flex-direction:column; gap:0.2rem;">
                      <div style="display:flex; align-items:center; gap:0.4rem;">
                        <span style="font-weight:600; color:${onTime >= 85 ? 'var(--accent-live)' : 'var(--accent-warning)'}; min-width:34px;">${onTime.toLocaleString(loc)}%</span>
                        <div style="flex:1; max-width:60px; height:5px; background:var(--bg-main); border-radius:3px; overflow:hidden;">
                          <div style="width:${onTime}%; height:100%; background:${onTime >= 85 ? 'var(--accent-live)' : 'var(--accent-warning)'};"></div>
                        </div>
                      </div>
                      <div style="font-size:0.68rem; color:var(--text-muted);">
                        ${app.esc(app.t('dades.kpiPunctBreakdown', { onTime: onTime.toLocaleString(loc), early: (Number(l.earlyPercentage) || 0).toLocaleString(loc), late: (Number(l.latePercentage) || 0).toLocaleString(loc) }))}
                      </div>
                    </div>`}
                  </td>
                  <td class="observatori-col-desktop" style="color:var(--text-muted); white-space:nowrap;">${maxStr}</td>
                  <td class="observatori-col-desktop" style="color:var(--text-muted);">${(l.sampleCount || 0).toLocaleString(loc)}</td>
                  <td class="observatori-col-desktop" style="color:var(--text-muted); font-size:0.75rem;">
                    ${app.esc(l.agency || 'Mataró Bus')}
                    ${isL95 ? `<span style="color:var(--accent-scheduled); font-size:0.7rem; display:block;">${app.esc(app.t('dades.l95Note'))}</span>` : ''}
                  </td>
                </tr>
              `;
              }).join('')}
            </tbody>
          </table>`
        })}
        ${hasMoreLines ? `
        <div class="dades-table-more-bar">
          <button type="button" class="btn-primary observatori-action-btn" data-lines-limit="${linesLimit + 25}">${app.esc(app.t('dades.showMore25', { shown: displayedLines.length, total: totalLines }))}</button>
          <button type="button" class="btn-secondary observatori-action-btn" data-lines-limit="9999">${app.esc(app.t('dades.allCount', { n: totalLines }))}</button>
        </div>` : ''}
      `}
    </div>`;
}

export function renderReportStopsSection(app, { worstStops, isAllStopsMode, matchingPunctualCount, matchingTotalCount, matchingBottleneckCount, filterText, lineFilter }) {
  const worstLimit = app.worstStopsLimit || 10;
  const totalWorst = worstStops.length;
  const displayedWorstStops = worstStops.slice(0, worstLimit);
  const hasMoreWorst = totalWorst > worstLimit;
  const isGroupedByLine = !!app.groupByLine;

  let stopNoticeHtml = '';
  if (!isAllStopsMode && matchingPunctualCount > 0) {
    const lineNotice = (filterText || lineFilter) ? app.t('dades.stopsNoticeLine') : app.t('dades.stopsNoticeNet');
    stopNoticeHtml = `
      <div class="observatori-filter-notice" style="display:flex; justify-content:space-between; align-items:center; flex-wrap:wrap; gap:0.6rem; background:rgba(0,148,133,0.08); border:1px solid rgba(0,148,133,0.25); border-radius:10px; padding:0.65rem 0.95rem; margin-bottom:1rem; font-size:0.8rem;">
        <div style="display:flex; align-items:center; gap:0.55rem; color:var(--text-primary);">
          <div>
            ${app.t('dades.stopsNoticeBottlenecks')}
            <span style="color:var(--text-muted); margin-left:0.25rem;">${app.t('dades.stopsNoticePunctual', { n: matchingPunctualCount, scope: app.esc(lineNotice) })}</span>
          </div>
        </div>
        <button type="button" class="observatori-action-btn btn-secondary btn-sm" data-toggle-stop-mode="all">
          <span>${app.esc(app.t('dades.stopsViewAllBtn', { n: matchingTotalCount }))}</span>
        </button>
      </div>
    `;
  } else if (isAllStopsMode) {
    stopNoticeHtml = `
      <div class="observatori-filter-notice" style="display:flex; justify-content:space-between; align-items:center; flex-wrap:wrap; gap:0.6rem; background:rgba(2,132,199,0.08); border:1px solid rgba(56,189,248,0.25); border-radius:10px; padding:0.65rem 0.95rem; margin-bottom:1rem; font-size:0.8rem;">
        <div style="display:flex; align-items:center; gap:0.55rem; color:var(--text-primary);">
          <div>
            ${app.t('dades.stopsNoticeAll', { n: worstStops.length })}
            <span style="color:var(--text-muted); margin-left:0.25rem;">${app.esc(app.t('dades.stopsNoticeAllCount', { n: matchingBottleneckCount }))}</span>
          </div>
        </div>
        <button type="button" class="observatori-action-btn btn-secondary btn-sm" data-toggle-stop-mode="bottlenecks">
          <span>${app.esc(app.t('dades.stopsOnlyBottlenecksBtn', { n: matchingBottleneckCount }))}</span>
        </button>
      </div>
    `;
  }

  const renderStopRow = (st) => {
    const sAvg = Number(st.avgDelay) || 0;
    const sAvgStr = sAvg > 0 ? `+${st.avgDelay} min` : (sAvg < 0 ? `${st.avgDelay} min` : '0.0 min');
    const sMaxStr = Number(st.maxDelay) > 0 ? `+${st.maxDelay} min` : `${st.maxDelay || 0} min`;
    const lColor = app.getLineColor(st.lineCode, st.agencyId);
    const badgeTextColor = app.chipInk(lColor);
    const isSevereStop = sAvg >= 1.5 || (st.severeLatePct || 0) >= 20;
    const avgDelayColor = sAvg >= 1.5 ? 'var(--accent-danger)' : (sAvg >= 0.8 ? 'var(--accent-warning)' : 'var(--accent-live)');
    return `
    <tr>
      <td class="sticky-col" style="font-weight:600; color:var(--text-primary);">
        <div class="observatori-stop-cell">
          <span class="observatori-rank-num ${isSevereStop && st.overallRank <= 3 ? 'rank-' + st.overallRank : ''}" title="${app.esc(app.t('dades.rankTitle', { n: st.overallRank }))}">#${st.overallRank}</span>
          <span class="observatori-stop-name" title="${app.esc(st.stopName)}">${app.esc(st.stopName)}</span>
          <span class="observatori-mobile-only" style="background:${lColor}; color:${badgeTextColor}; padding:0.1rem 0.35rem; border-radius:4px; font-size:0.7rem; font-weight:800; margin-left:0.25rem;">${app.esc(st.lineCode)}</span>
        </div>
      </td>
      <td class="observatori-col-desktop" style="font-weight:700; white-space:nowrap; text-align:center;">
        <span class="observatori-line-badge" style="background:${lColor}; color:${badgeTextColor}; font-size:0.72rem; padding:0.12rem 0.45rem; border-radius:4px;">${app.esc(st.lineCode)}</span>
      </td>
      <td class="observatori-col-desktop" style="color:var(--text-muted); white-space:nowrap;">${app.esc(st.agency)}</td>
      <td style="font-weight:700; color:${avgDelayColor}; white-space:nowrap;">${sAvgStr}</td>
      <td style="white-space:nowrap; text-align:center;">
        ${st.severeLatePct > 0 ? `
          <span class="observatori-rate-pill ${st.severeLatePct >= 30 ? 'is-severe' : (st.severeLatePct >= 20 ? 'is-warn' : 'is-mild')}">${st.severeLatePct}%</span>
        ` : '<span style="color:var(--accent-live); font-weight:600; font-size:0.75rem;">0%</span>'}
      </td>
      <td style="white-space:nowrap;">
        ${st.criticalHour && st.criticalHour !== '--' && Number(st.criticalHourAvgDelay) >= 1.5 ? `
          <div class="bottleneck-hour-badge" title="${app.esc(app.t('dades.criticalHourTip', { d: st.criticalHourAvgDelay }))}">
            <span class="badge-time">${app.esc(st.criticalHour)}</span>
            <span class="badge-delay">(${app.formatSignedDelay(st.criticalHourAvgDelay, 'm')})</span>
          </div>
        ` : (isSevereStop ? `<span style="color:var(--text-muted); font-size:0.75rem;">${app.esc(app.t('dades.stopsUniform'))}</span>` : `<span style="color:var(--accent-live); font-size:0.75rem; font-weight:600;">${app.esc(app.t('dades.stopsPunctual'))}</span>`)}
      </td>
      <td class="observatori-col-desktop" style="color:var(--text-muted); white-space:nowrap;">${sMaxStr}</td>
    </tr>
  `;
  };

  let tableBodyHtml = '';
  if (!isGroupedByLine) {
    tableBodyHtml = displayedWorstStops.map(st => renderStopRow(st)).join('');
  } else {
    const lineGroups = new Map();
    for (const st of displayedWorstStops) {
      const lCode = `${st.agencyId || 'mataro'}|${st.lineCode || app.t('dades.stopsOther')}`;
      if (!lineGroups.has(lCode)) {
        lineGroups.set(lCode, []);
      }
      lineGroups.get(lCode).push(st);
    }

    const sortedLineCodes = Array.from(lineGroups.keys()).sort((ka, kb) => {
      const [agA, a] = ka.split('|');
      const [agB, b] = kb.split('|');
      if (agA !== agB) return agA === 'mataro' ? -1 : (agB === 'mataro' ? 1 : agA.localeCompare(agB));
      const numA = parseInt(a.replace(/\D/g, ''), 10);
      const numB = parseInt(b.replace(/\D/g, ''), 10);
      if (!isNaN(numA) && !isNaN(numB) && numA !== numB) return numA - numB;
      return a.localeCompare(b);
    });

    tableBodyHtml = sortedLineCodes.map(groupKey => {
      const lineStops = lineGroups.get(groupKey);
      const [groupAgency, lineCode] = groupKey.split('|');
      const lColor = app.getLineColor(lineCode, groupAgency);
      const badgeTextColor = app.chipInk(lColor);
      const lineMatch = (app.availableLines || []).find(l => (l.agencyId || 'mataro') === groupAgency && String(l.code || l.id).toUpperCase() === String(lineCode).toUpperCase());
      const lineTitle = lineMatch?.name || app.t('dades.lineNameFallback', { code: lineCode });
      const lineAvg = (lineStops.reduce((sum, st) => sum + (Number(st.avgDelay) || 0), 0) / lineStops.length).toFixed(1);
      const slowestStop = lineStops.reduce((prev, curr) => (prev.overallRank < curr.overallRank ? prev : curr), lineStops[0]);

      return `
        <tr class="observatori-group-header-row">
          <td colspan="7">
            <div class="observatori-group-header-content">
              <div class="observatori-group-header-left">
                <span class="observatori-line-badge" style="background:${lColor}; color:${badgeTextColor}; font-weight:800; font-size:0.75rem; padding:0.15rem 0.45rem; border-radius:4px;">${app.esc(lineCode)}</span>
                <span style="font-weight:700; color:var(--text-primary); font-size:0.83rem;">${app.esc(lineTitle)}</span>
                <span style="font-size:0.72rem; color:var(--text-muted); font-weight:500;">(${lineStops.length} ${app.esc(app.t(lineStops.length === 1 ? 'dades.stopOne' : 'dades.stopMany'))})</span>
              </div>
              <div class="observatori-group-header-right">
                <span>${app.esc(app.t('dades.groupAvgDelay'))} <strong style="color:${Number(lineAvg) >= 3 ? 'var(--accent-danger)' : 'var(--accent-warning)'};">${app.formatSignedDelay(lineAvg, ' min', { fixed: 1 })}</strong></span>
                <span style="border-left:1px solid var(--border-subtle); padding-left:0.6rem;">${app.esc(app.t('dades.groupSlowest'))} <strong style="color:var(--brand-primary);">#${slowestStop.overallRank}</strong> (${app.esc(slowestStop.stopName)})</span>
              </div>
            </div>
          </td>
        </tr>
        ${lineStops.map(st => renderStopRow(st)).join('')}
      `;
    }).join('');
  }

  return `
  <div class="observatori-table-container" style="margin-bottom:1.5rem;">
    ${stopNoticeHtml}
    <div class="observatori-table-header-row">
      <h3 class="observatori-table-title">
        <span>${app.esc(app.t(isAllStopsMode ? 'dades.stopsTitleAll' : 'dades.stopsTitleBottlenecks'))}</span>
        <span class="observatori-table-subtitle">${app.esc(app.t('dades.showingOf', { shown: displayedWorstStops.length, total: totalWorst }))}</span>
      </h3>
      <div class="observatori-filter-toolbar">
        <div class="observatori-mode-toggle-group">
          <button type="button" class="observatori-pill-btn ${!isAllStopsMode ? 'active' : ''}" data-toggle-stop-mode="bottlenecks" title="${app.esc(app.t('dades.btnBottlenecksTitle'))}">${app.esc(app.t('dades.btnBottlenecks'))}</button>
          <button type="button" class="observatori-pill-btn ${isAllStopsMode ? 'active' : ''}" data-toggle-stop-mode="all" title="${app.esc(app.t('dades.btnAllStopsTitle'))}">${app.esc(app.t('dades.btnAllStops'))}</button>
        </div>
        <label class="observatori-group-toggle" title="${app.esc(app.t('dades.groupByLineTitle'))}">
          <input type="checkbox" id="observatori-group-by-line" ${isGroupedByLine ? 'checked' : ''}>
          <span>${app.esc(app.t('dades.groupByLine'))}</span>
        </label>
        <div class="observatori-filter-group" aria-label="${app.esc(app.t('dades.stopsFilterAria'))}">
          <span class="observatori-filter-label">${app.esc(app.t('dades.filterLabel'))}</span>
          <button type="button" class="observatori-pill-btn ${worstLimit === 10 ? 'active' : ''}" data-worst-limit="10">${app.esc(app.t('dades.topN', { n: 10 }))}</button>
          <button type="button" class="observatori-pill-btn ${worstLimit === 25 ? 'active' : ''}" data-worst-limit="25">${app.esc(app.t('dades.topN', { n: 25 }))}</button>
          <button type="button" class="observatori-pill-btn ${worstLimit >= 9999 ? 'active' : ''}" data-worst-limit="9999">${app.esc(app.t('dades.allCount', { n: totalWorst }))}</button>
        </div>
      </div>
    </div>
    ${totalWorst === 0 ? `<div style="color:var(--text-muted); font-size:0.85rem; padding:0.8rem; background:var(--bg-elevated); border-radius:8px;">${app.esc(app.t(isAllStopsMode ? 'dades.stopsEmptyAll' : 'dades.stopsEmptyBottlenecks'))}</div>` : `
      ${app.renderTableScrollHint()}
      ${app.renderScrollableTableWrapper({
        label: app.t(isAllStopsMode ? 'dades.stopsTitleAll' : 'dades.stopsTitleBottlenecks'),
        content: `
        <table class="observatori-table">
          <caption class="sr-only">${app.esc(app.t(isAllStopsMode ? 'dades.stopsTitleAll' : 'dades.stopsTitleBottlenecks'))}</caption>
          <thead>
            <tr>
              ${app.renderSortableHeader('worstStops', 'overallRank', app.t(isAllStopsMode ? 'dades.colRankStop' : 'dades.colRankStopBottleneck'), 'sticky-col')}
              ${app.renderSortableHeader('worstStops', 'lineCode', app.t('dades.colLine'), 'observatori-col-desktop')}
              ${app.renderSortableHeader('worstStops', 'agency', app.t('dades.colOperator'), 'observatori-col-desktop')}
              ${app.renderSortableHeader('worstStops', 'avgDelay', app.t('dades.colAvgDelay'))}
              ${app.renderSortableHeader('worstStops', 'severeLatePct', app.t('dades.colSeverePct'))}
              ${app.renderSortableHeader('worstStops', 'criticalHourAvgDelay', app.t('dades.colCriticalHour'))}
              ${app.renderSortableHeader('worstStops', 'maxDelay', app.t('dades.colMaxShort'), 'observatori-col-desktop')}
            </tr>
          </thead>
          <tbody>
            ${tableBodyHtml}
          </tbody>
        </table>`
      })}
      ${hasMoreWorst ? `
        <div style="display:flex; justify-content:center; align-items:center; gap:0.6rem; padding:0.75rem; background:var(--bg-elevated); border-top:1px solid var(--border-subtle); border-radius:0 0 10px 10px;">
          <button type="button" class="btn-primary observatori-action-btn" data-worst-limit="${worstLimit + 15}">
            ${app.esc(app.t('dades.showMore15', { shown: displayedWorstStops.length, total: totalWorst }))}
          </button>
          <button type="button" class="btn-secondary observatori-action-btn" data-worst-limit="9999">
            ${app.esc(app.t('dades.allCount', { n: totalWorst }))}
          </button>
        </div>
      ` : ''}
    `}
    ${app.renderStopHeatmap(displayedWorstStops)}
  </div>
  `;
}
