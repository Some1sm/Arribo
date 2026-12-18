/**
 * Observatori journalism report line and stop ranking section builders.
 */
(() => {
  'use strict';

  Object.assign(globalThis.ObservatoriApp.prototype, {
    _renderReportLinesSection(mostDelayed, loc) {
      const linesLimit = this.linesLimit || 15;
      const totalLines = mostDelayed.length;
      const displayedLines = mostDelayed.slice(0, linesLimit);
      const hasMoreLines = totalLines > linesLimit;
      return `
    <div class="observatori-table-container">
      <div class="observatori-table-header-row">
        <h3 class="observatori-table-title">
          <span>${this.esc(this.t('dades.linesTitle'))}</span>
          <span class="observatori-table-subtitle">${this.esc(this.t('dades.showingOf', { shown: displayedLines.length, total: totalLines }))}</span>
        </h3>
        <div class="observatori-filter-toolbar">
          ${totalLines > 15 ? `
          <div class="observatori-filter-group">
            <button type="button" class="observatori-pill-btn ${linesLimit === 15 ? 'active' : ''}" data-lines-limit="15">${this.esc(this.t('dades.topN', { n: 15 }))}</button>
            <button type="button" class="observatori-pill-btn ${linesLimit === 30 ? 'active' : ''}" data-lines-limit="30">${this.esc(this.t('dades.topN', { n: 30 }))}</button>
            <button type="button" class="observatori-pill-btn ${linesLimit >= 9999 ? 'active' : ''}" data-lines-limit="9999">${this.esc(this.t('dades.allCount', { n: totalLines }))}</button>
          </div>` : ''}
          <span class="observatori-table-subtitle">${this.esc(this.t('dades.clickToSort'))}</span>
        </div>
      </div>
      ${totalLines === 0 ? `<div class="observatori-empty-box">${this.esc(this.t('dades.linesEmpty'))}</div>` : `
        ${this.renderTableScrollHint()}
        ${this.renderScrollableTableWrapper({
          label: this.t('dades.linesTitle'),
          content: `
          <table class="observatori-table">
            <caption class="sr-only">${this.esc(this.t('dades.linesTitle'))}</caption>
            <thead>
              <tr>
                ${this.renderSortableHeader('mostDelayed', 'lineCode', this.t('dades.contrastColLine'), 'sticky-col')}
                ${this.renderSortableHeader('mostDelayed', 'avgDelay', this.t('dades.peakAvgDelay'))}
                ${this.renderSortableHeader('mostDelayed', 'onTimePercentage', this.t('dades.colOnTimePct'))}
                ${this.renderSortableHeader('mostDelayed', 'maxDelay', this.t('dades.colMaxDelay'), 'observatori-col-desktop')}
                ${this.renderSortableHeader('mostDelayed', 'sampleCount', this.t('dades.colVisits'), 'observatori-col-desktop')}
                ${this.renderSortableHeader('mostDelayed', 'agency', this.t('dades.gpsAgencyAria'), 'observatori-col-desktop')}
              </tr>
            </thead>
            <tbody>
              ${displayedLines.map((l, i) => {
                const avgStr = this.formatSignedDelay(l.avgDelay);
                const maxStr = this.formatSignedDelay(l.maxDelay);
                const onTime = l.onTimePercentage !== null && l.onTimePercentage !== undefined && Number.isFinite(Number(l.onTimePercentage))
                  ? Number(l.onTimePercentage)
                  : null;
                const isL95 = (l.lineCode || '').toUpperCase() === 'L95';
                return `
                <tr>
                  <td class="sticky-col observatori-cell-primary-bold">
                    <div class="observatori-line-cell">
                      <span class="observatori-rank-num">#${i + 1}</span>
                      <span class="observatori-line-badge"${l.agencyId && l.agencyId !== 'mataro' ? ` data-line="${this.esc(`${l.agencyId}:${l.lineCode}`)}"` : ''}>${this.esc(l.lineCode)}</span>
                      <span class="observatori-line-name" title="${this.esc(l.name)}">${this.esc(l.name)}</span>
                    </div>
                  </td>
                  <td class="observatori-cell-delay" style="color:${this.delayColor(l.avgDelay, l.onTimeMaxMins ?? 3)};">
                    ${avgStr}
                  </td>
                  <td class="u-nowrap${onTime === null ? ' observatori-cell-null' : ''}">
                    ${onTime === null ? '—' : `<div class="observatori-punct-cell">
                      <div class="observatori-punct-row">
                        <span class="observatori-punct-val ${onTime >= 85 ? 'u-text-live' : 'u-text-warning'}">${onTime.toLocaleString(loc)}%</span>
                        <div class="observatori-punct-track">
                          <div class="observatori-punct-fill ${onTime >= 85 ? 'is-good' : 'is-warn'}" style="width:${onTime}%;"></div>
                        </div>
                      </div>
                      <div class="observatori-punct-sub">
                        ${this.esc(this.t('dades.kpiPunctBreakdown', { onTime: onTime.toLocaleString(loc), early: (Number(l.earlyPercentage) || 0).toLocaleString(loc), late: (Number(l.latePercentage) || 0).toLocaleString(loc) }))}
                      </div>
                    </div>`}
                  </td>
                  <td class="observatori-col-desktop observatori-cell-muted-nowrap">${maxStr}</td>
                  <td class="observatori-col-desktop observatori-cell-muted">${(l.sampleCount || 0).toLocaleString(loc)}</td>
                  <td class="observatori-col-desktop observatori-cell-operator">
                    ${this.esc(l.agency || 'Mataró Bus')}
                    ${isL95 ? `<span class="observatori-l95-note">${this.esc(this.t('dades.l95Note'))}</span>` : ''}
                  </td>
                </tr>
              `;}).join('')}
            </tbody>
          </table>`
        })}
        ${hasMoreLines ? `
        <div class="dades-table-more-bar">
          <button type="button" class="btn-primary observatori-action-btn" data-lines-limit="${linesLimit + 25}">${this.esc(this.t('dades.showMore25', { shown: displayedLines.length, total: totalLines }))}</button>
          <button type="button" class="btn-secondary observatori-action-btn" data-lines-limit="9999">${this.esc(this.t('dades.allCount', { n: totalLines }))}</button>
        </div>` : ''}
      `}
    </div>`;
    },

    _renderReportStopsSection({ worstStops, isAllStopsMode, matchingPunctualCount, matchingTotalCount, matchingBottleneckCount, filterText, lineFilter }) {
      const worstLimit = this.worstStopsLimit || 10;
      const totalWorst = worstStops.length;
      const displayedWorstStops = worstStops.slice(0, worstLimit);
      const hasMoreWorst = totalWorst > worstLimit;
      const isGroupedByLine = !!this.groupByLine;

      let stopNoticeHtml = '';
      if (!isAllStopsMode && matchingPunctualCount > 0) {
        const lineNotice = (filterText || lineFilter) ? this.t('dades.stopsNoticeLine') : this.t('dades.stopsNoticeNet');
        stopNoticeHtml = `
          <div class="observatori-filter-notice">
            <div class="observatori-filter-notice-body">
              <div>
                ${this.t('dades.stopsNoticeBottlenecks')}
                <span class="observatori-filter-notice-sub">${this.t('dades.stopsNoticePunctual', { n: matchingPunctualCount, scope: this.esc(lineNotice) })}</span>
              </div>
            </div>
            <button type="button" class="observatori-action-btn btn-secondary btn-sm" data-toggle-stop-mode="all">
              <span>${this.esc(this.t('dades.stopsViewAllBtn', { n: matchingTotalCount }))}</span>
            </button>
          </div>
        `;
      } else if (isAllStopsMode) {
        stopNoticeHtml = `
          <div class="observatori-filter-notice is-all">
            <div class="observatori-filter-notice-body">
              <div>
                ${this.t('dades.stopsNoticeAll', { n: worstStops.length })}
                <span class="observatori-filter-notice-sub">${this.esc(this.t('dades.stopsNoticeAllCount', { n: matchingBottleneckCount }))}</span>
              </div>
            </div>
            <button type="button" class="observatori-action-btn btn-secondary btn-sm" data-toggle-stop-mode="bottlenecks">
              <span>${this.esc(this.t('dades.stopsOnlyBottlenecksBtn', { n: matchingBottleneckCount }))}</span>
            </button>
          </div>
        `;
      }

      const renderStopRow = (st) => {
        const sAvg = Number(st.avgDelay) || 0;
        const sAvgStr = sAvg > 0 ? `+${st.avgDelay} min` : (sAvg < 0 ? `${st.avgDelay} min` : '0.0 min');
        const sMaxStr = Number(st.maxDelay) > 0 ? `+${st.maxDelay} min` : `${st.maxDelay || 0} min`;
        const lColor = this.getLineColor(st.lineCode, st.agencyId);
        const badgeTextColor = this.chipInk(lColor);
        const isSevereStop = sAvg >= 1.5 || (st.severeLatePct || 0) >= 20;
        const avgDelayClass = sAvg >= 1.5 ? 'u-text-danger' : (sAvg >= 0.8 ? 'u-text-warning' : 'u-text-live');
        return `
        <tr>
          <td class="sticky-col observatori-cell-primary">
            <div class="observatori-stop-cell">
              <span class="observatori-rank-num ${isSevereStop && st.overallRank <= 3 ? 'rank-' + st.overallRank : ''}" title="${this.esc(this.t('dades.rankTitle', { n: st.overallRank }))}">#${st.overallRank}</span>
              <span class="observatori-stop-name" title="${this.esc(st.stopName)}">${this.esc(st.stopName)}</span>
              <span class="observatori-mobile-only observatori-mobile-line-badge" style="background:${lColor}; color:${badgeTextColor};">${this.esc(st.lineCode)}</span>
            </div>
          </td>
          <td class="observatori-col-desktop observatori-cell-center-bold">
            <span class="observatori-line-badge observatori-line-badge-compact" style="background:${lColor}; color:${badgeTextColor};">${this.esc(st.lineCode)}</span>
          </td>
          <td class="observatori-col-desktop observatori-cell-muted-nowrap">${this.esc(st.agency)}</td>
          <td class="observatori-cell-delay ${avgDelayClass}">${sAvgStr}</td>
          <td class="observatori-cell-center-nowrap">
            ${st.severeLatePct > 0 ? `
              <span class="observatori-rate-pill ${st.severeLatePct >= 30 ? 'is-severe' : (st.severeLatePct >= 20 ? 'is-warn' : 'is-mild')}">${st.severeLatePct}%</span>
            ` : '<span class="observatori-rate-zero">0%</span>'}
          </td>
          <td class="u-nowrap">
            ${st.criticalHour && st.criticalHour !== '--' && Number(st.criticalHourAvgDelay) >= 1.5 ? `
              <div class="bottleneck-hour-badge" title="${this.esc(this.t('dades.criticalHourTip', { d: st.criticalHourAvgDelay }))}">
                <span class="badge-time">${this.esc(st.criticalHour)}</span>
                <span class="badge-delay">(${this.formatSignedDelay(st.criticalHourAvgDelay, 'm')})</span>
              </div>
            ` : (isSevereStop ? `<span class="observatori-stop-uniform">${this.esc(this.t('dades.stopsUniform'))}</span>` : `<span class="observatori-stop-punctual">${this.esc(this.t('dades.stopsPunctual'))}</span>`)}
          </td>
          <td class="observatori-col-desktop observatori-cell-muted-nowrap">${sMaxStr}</td>
        </tr>
      `;};

      let tableBodyHtml = '';
      if (!isGroupedByLine) {
        tableBodyHtml = displayedWorstStops.map(st => renderStopRow(st)).join('');
      } else {
        const lineGroups = new Map();
        for (const st of displayedWorstStops) {
          // Grouped per operator and line: codes repeat across operators.
          const lCode = `${st.agencyId || 'mataro'}|${st.lineCode || this.t('dades.stopsOther')}`;
          if (!lineGroups.has(lCode)) {
            lineGroups.set(lCode, []);
          }
          lineGroups.get(lCode).push(st);
        }

        // Mataró's lines first, then each operator's; numeric within one.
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
          const lColor = this.getLineColor(lineCode, groupAgency);
          const badgeTextColor = this.chipInk(lColor);
          const lineMatch = (this.availableLines || []).find(l => (l.agencyId || 'mataro') === groupAgency && String(l.code || l.id).toUpperCase() === String(lineCode).toUpperCase());
          const lineTitle = lineMatch?.name || this.t('dades.lineNameFallback', { code: lineCode });
          const lineAvg = (lineStops.reduce((sum, st) => sum + (Number(st.avgDelay) || 0), 0) / lineStops.length).toFixed(1);
          const slowestStop = lineStops.reduce((prev, curr) => (prev.overallRank < curr.overallRank ? prev : curr), lineStops[0]);

          return `
            <tr class="observatori-group-header-row">
              <td colspan="7">
                <div class="observatori-group-header-content">
                  <div class="observatori-group-header-left">
                    <span class="observatori-line-badge" style="background:${lColor}; color:${badgeTextColor};">${this.esc(lineCode)}</span>
                    <span class="observatori-group-title">${this.esc(lineTitle)}</span>
                    <span class="observatori-group-count">(${lineStops.length} ${this.esc(this.t(lineStops.length === 1 ? 'dades.stopOne' : 'dades.stopMany'))})</span>
                  </div>
                  <div class="observatori-group-header-right">
                    <span>${this.esc(this.t('dades.groupAvgDelay'))} <strong class="${Number(lineAvg) >= 3 ? 'u-text-danger' : 'u-text-warning'}">${this.formatSignedDelay(lineAvg, ' min', { fixed: 1 })}</strong></span>
                    <span class="observatori-group-slowest">${this.esc(this.t('dades.groupSlowest'))} <strong class="u-text-brand">#${slowestStop.overallRank}</strong> (${this.esc(slowestStop.stopName)})</span>
                  </div>
                </div>
              </td>
            </tr>
            ${lineStops.map(st => renderStopRow(st)).join('')}
          `;
        }).join('');
      }

      return `
      <div class="observatori-table-container">
        ${stopNoticeHtml}
        <div class="observatori-table-header-row">
          <h3 class="observatori-table-title">
            <span>${this.esc(this.t(isAllStopsMode ? 'dades.stopsTitleAll' : 'dades.stopsTitleBottlenecks'))}</span>
            <span class="observatori-table-subtitle">${this.esc(this.t('dades.showingOf', { shown: displayedWorstStops.length, total: totalWorst }))}</span>
          </h3>
          <div class="observatori-filter-toolbar">
            <div class="observatori-mode-toggle-group">
              <button type="button" class="observatori-pill-btn ${!isAllStopsMode ? 'active' : ''}" data-toggle-stop-mode="bottlenecks" title="${this.esc(this.t('dades.btnBottlenecksTitle'))}">${this.esc(this.t('dades.btnBottlenecks'))}</button>
              <button type="button" class="observatori-pill-btn ${isAllStopsMode ? 'active' : ''}" data-toggle-stop-mode="all" title="${this.esc(this.t('dades.btnAllStopsTitle'))}">${this.esc(this.t('dades.btnAllStops'))}</button>
            </div>
            <label class="observatori-group-toggle" title="${this.esc(this.t('dades.groupByLineTitle'))}">
              <input type="checkbox" id="observatori-group-by-line" ${isGroupedByLine ? 'checked' : ''}>
              <span>${this.esc(this.t('dades.groupByLine'))}</span>
            </label>
            <div class="observatori-filter-group" aria-label="${this.esc(this.t('dades.stopsFilterAria'))}">
              <span class="observatori-filter-label">${this.esc(this.t('dades.filterLabel'))}</span>
              <button type="button" class="observatori-pill-btn ${worstLimit === 10 ? 'active' : ''}" data-worst-limit="10">${this.esc(this.t('dades.topN', { n: 10 }))}</button>
              <button type="button" class="observatori-pill-btn ${worstLimit === 25 ? 'active' : ''}" data-worst-limit="25">${this.esc(this.t('dades.topN', { n: 25 }))}</button>
              <button type="button" class="observatori-pill-btn ${worstLimit >= 9999 ? 'active' : ''}" data-worst-limit="9999">${this.esc(this.t('dades.allCount', { n: totalWorst }))}</button>
            </div>
          </div>
        </div>
        ${totalWorst === 0 ? `<div class="observatori-empty-box">${this.esc(this.t(isAllStopsMode ? 'dades.stopsEmptyAll' : 'dades.stopsEmptyBottlenecks'))}</div>` : `
          ${this.renderTableScrollHint()}
          ${this.renderScrollableTableWrapper({
            label: this.t(isAllStopsMode ? 'dades.stopsTitleAll' : 'dades.stopsTitleBottlenecks'),
            content: `
            <table class="observatori-table">
              <caption class="sr-only">${this.esc(this.t(isAllStopsMode ? 'dades.stopsTitleAll' : 'dades.stopsTitleBottlenecks'))}</caption>
              <thead>
                <tr>
                  ${this.renderSortableHeader('worstStops', 'overallRank', this.t(isAllStopsMode ? 'dades.colRankStop' : 'dades.colRankStopBottleneck'), 'sticky-col')}
                  ${this.renderSortableHeader('worstStops', 'lineCode', this.t('dades.contrastColLine'), 'observatori-col-desktop')}
                  ${this.renderSortableHeader('worstStops', 'agency', this.t('dades.gpsAgencyAria'), 'observatori-col-desktop')}
                  ${this.renderSortableHeader('worstStops', 'avgDelay', this.t('dades.peakAvgDelay'))}
                  ${this.renderSortableHeader('worstStops', 'severeLatePct', this.t('dades.colSeverePct'))}
                  ${this.renderSortableHeader('worstStops', 'criticalHourAvgDelay', this.t('dades.colCriticalHour'))}
                  ${this.renderSortableHeader('worstStops', 'maxDelay', this.t('dades.colMaxShort'), 'observatori-col-desktop')}
                </tr>
              </thead>
              <tbody>
                ${tableBodyHtml}
              </tbody>
            </table>`
          })}
          ${hasMoreWorst ? `
            <div class="dades-table-more-bar-attached">
              <button type="button" class="btn-primary observatori-action-btn" data-worst-limit="${worstLimit + 15}">
                ${this.esc(this.t('dades.showMore15', { shown: displayedWorstStops.length, total: totalWorst }))}
              </button>
              <button type="button" class="btn-secondary observatori-action-btn" data-worst-limit="9999">
                ${this.esc(this.t('dades.allCount', { n: totalWorst }))}
              </button>
            </div>
          ` : ''}
        `}
        ${this.renderStopHeatmap(displayedWorstStops)}
      </div>
      `;
    }
  });
})();
