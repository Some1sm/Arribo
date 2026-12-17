/**
 * Observatori journalism report loader, accessible table/chart primitives, and ranking section builders.
 */
(() => {
  'use strict';

  Object.assign(globalThis.ObservatoriApp.prototype, {
    _setStatusMessage(el, msg, isError = false) {
      if (!el) return;
      el.innerHTML = `<div style="text-align:center; padding:3rem; color:${isError ? 'var(--danger)' : 'var(--text-muted)'};">${this.esc(msg)}</div>`;
    },

    async loadJournalismReport(hours = 24, force = false) {
      this.currentHours = hours;
      document.dispatchEvent(new CustomEvent('arribo:dades-hours', { detail: { hours } }));
      const contentContainer = document.getElementById('journalism-content-container');
      const termometreContainer = document.getElementById('journalism-termometre-container');
      const incidentsContainer = document.getElementById('journalism-incidents-container');
      const searchBarWrap = document.getElementById('journalism-search-bar-wrap');

      if (searchBarWrap) searchBarWrap.style.display = 'block';
      this.renderLineFilter();
      this.showGpsGaps(true);
      this.setGpsGapPeriod(hours);
      if (contentContainer) contentContainer.style.display = 'block';
      if (termometreContainer) termometreContainer.style.display = 'none';
      if (incidentsContainer) incidentsContainer.style.display = 'none';
      const monthlyContainer = document.getElementById('journalism-monthly-container');
      if (monthlyContainer) monthlyContainer.style.display = 'none';

      const reqSeq = (this._reportSeq = (this._reportSeq || 0) + 1);
      this._reportAbort?.abort();

      const cacheKey = String(hours);
      if (!force && this._journalismCache) {
        const cached = this._journalismCache.get(cacheKey);
        if (cached && (Date.now() - cached.timestamp < 45000)) {
          if (contentContainer) contentContainer.setAttribute('aria-busy', 'false');
          this._journalismStatus = null;
          this.networkReport = cached.networkReport;
          this.moventisData = cached.moventisData;
          this.currentReport = cached.report;
          const renderState = this._makeRenderState(cacheKey);
          if (!this._isSameRenderState(this._renderedJournalism, renderState)) {
            this.renderJournalismReport(cached.report);
            this._renderedJournalism = renderState;
          }
          return;
        }
      }

      if (!this.currentReport || force) {
        if (contentContainer) {
          this._renderedJournalism = null;
          contentContainer.innerHTML = `<div style="text-align:center; padding:3rem; color:var(--text-muted);"><span class="loading-spinner-inline"></span> ${this.esc(this.t('dades.loadingServerReport'))}</div>`;
        }
      }

      this._reportAbort = new AbortController();
      const { signal } = this._reportAbort;
      if (contentContainer) contentContainer.setAttribute('aria-busy', 'true');

      try {
        const [res, net, mov] = await Promise.allSettled([
          fetch(`/api/analytics/journalism?hours=${hours}`, { signal }).then(async r => ({ ok: r.ok !== false, body: await r.json() })),
          // The trains' figures in the same shapes (networkreport.go); optional.
          fetch(`/api/analytics/network?hours=${hours}`, { signal }).then(r => (r.ok ? r.json() : null)),
          // Moventis (scraped predictions, estimated buses + timetable-matched delays): its Dades scope.
          window.TransitUtils?.fetchMoventisSummary
            ? window.TransitUtils.fetchMoventisSummary(hours, { signal, force })
            : fetch(`/api/moventis?hours=${encodeURIComponent(hours)}&includeVehicles=false`, { signal }).then(r => (r.ok ? r.json() : null))
        ]);
        if (reqSeq !== this._reportSeq) return;
        this.networkReport = net.status === 'fulfilled' && net.value?.success === true ? net.value : null;
        this.moventisData = mov.status === 'fulfilled' ? mov.value : null;

        const journalismOk = res.status === 'fulfilled' && res.value?.ok && res.value?.body?.success === true;
        const journalismData = journalismOk ? (res.value.body.report || res.value.body) : null;

        if (journalismData) {
          this._journalismStatus = null;
          this.currentReport = journalismData;
          this._setBoundedCache(this._journalismCache, cacheKey, {
            report: journalismData,
            networkReport: this.networkReport,
            moventisData: this.moventisData,
            timestamp: Date.now()
          });
          this.renderJournalismReport(journalismData);
          this._renderedJournalism = this._makeRenderState(cacheKey);
        } else {
          this._journalismStatus = { type: 'empty' };
          this._renderedJournalism = null;
          this.clearOperatorComparison();
          this._setStatusMessage(contentContainer, this.t('dades.noReportData'));
        }
      } catch (err) {
        if (err?.name === 'AbortError' || reqSeq !== this._reportSeq) return;
        this._journalismStatus = { type: 'error', err: err.message };
        this._renderedJournalism = null;
        this.clearOperatorComparison();
        this._setStatusMessage(contentContainer, this.t('dades.reportLoadError', { err: err.message }), true);
      } finally {
        if (reqSeq === this._reportSeq && contentContainer) {
          contentContainer.setAttribute('aria-busy', 'false');
        }
      }
    },

    renderSortableHeader(tableKey, colKey, label, className = '') {
      const cur = this.sorts?.[tableKey];
      const isActive = !!(cur && cur.key === colKey);
      const ariaSort = isActive ? (cur.asc ? 'ascending' : 'descending') : 'none';
      const arrow = isActive ? (cur.asc ? '▲' : '▼') : '↕';
      const clsAttr = className ? ` class="${this.esc(className)}"` : '';
      return `<th${clsAttr} scope="col" aria-sort="${ariaSort}"><button type="button" class="observatori-sort-btn" data-sort-table="${this.esc(tableKey)}" data-sort-key="${this.esc(colKey)}"><span>${this.esc(label)}</span><span class="observatori-sort-arrow${isActive ? ' is-active' : ''}" aria-hidden="true">${arrow}</span></button></th>`;
    },

    renderCellButton({ label = '', content = null, className = '', attrs = '', title = '', ariaLabel = '', ariaPressed = undefined } = {}) {
      const cls = className ? `observatori-cell-btn ${className}` : 'observatori-cell-btn';
      const attrsPart = attrs ? ` ${attrs}` : '';
      const titlePart = title ? ` title="${this.esc(title)}"` : '';
      const ariaLabelPart = ariaLabel ? ` aria-label="${this.esc(ariaLabel)}"` : '';
      const ariaPressedPart = ariaPressed !== undefined ? ` aria-pressed="${ariaPressed ? 'true' : 'false'}"` : '';
      const inner = content !== null ? content : this.esc(label);
      return `<button type="button" class="${this.esc(cls)}"${attrsPart}${titlePart}${ariaLabelPart}${ariaPressedPart}>${inner}</button>`;
    },

    renderScrollableTableWrapper({
      content = '',
      label = '',
      className = 'observatori-table-wrapper',
      style = ''
    } = {}) {
      const cls = typeof className === 'string' && className.trim()
        ? className.trim()
        : 'observatori-table-wrapper';
      const rawLabel = typeof label === 'string' ? label.trim() : '';
      let labelAttr = '';
      if (rawLabel) {
        labelAttr = this.esc(rawLabel);
      } else if (typeof content === 'string') {
        const capMatch = content.match(/<caption\b[^>]*>([\s\S]*?)<\/caption>/i);
        if (capMatch) {
          const capText = capMatch[1].replace(/<[^>]+>/g, '').trim();
          if (capText) labelAttr = capText.replace(/"/g, '&quot;');
        }
      }
      if (!labelAttr) {
        throw new Error('renderScrollableTableWrapper requires a non-empty label or table <caption>');
      }
      const styleAttr = style ? ` style="${this.esc(style)}"` : '';
      return `<div class="${this.esc(cls)}" tabindex="0" role="region" aria-label="${labelAttr}"${styleAttr}>${content}</div>`;
    },

    renderTableScrollHint() {
      return `<div class="observatori-table-scroll-hint" aria-hidden="true">
        <span class="scroll-hint-icon">↔</span>
        <span>${this.esc(this.t('dades.scrollHint'))}</span>
        <span class="scroll-hint-chevron">›</span>
      </div>`;
    },

    renderAccessibleTable({
      caption,
      captionClass = 'sr-only',
      className = 'observatori-table',
      columns = [],
      rowsHtml = '',
      scrollable = false,
      wrapperClass = 'observatori-table-wrapper',
      wrapperStyle = ''
    } = {}) {
      const captionText = typeof caption === 'string' ? caption.trim() : '';
      if (!captionText) {
        throw new Error('renderAccessibleTable requires a non-empty caption');
      }
      if (!Array.isArray(columns) || columns.length === 0) {
        throw new Error('renderAccessibleTable requires at least one column');
      }
      const ths = columns.map((col, idx) => {
        const spec = typeof col === 'string' ? { label: col } : (col || {});
        const labelText = typeof spec.label === 'string' ? spec.label.trim() : '';
        if (!labelText) {
          throw new Error(`renderAccessibleTable column ${idx} requires a non-empty label`);
        }
        const scope = spec.scope || 'col';
        const clsAttr = spec.className ? ` class="${this.esc(spec.className)}"` : '';
        const styleAttr = spec.style ? ` style="${this.esc(spec.style)}"` : '';
        const titleAttr = spec.title ? ` title="${this.esc(spec.title)}"` : '';
        const inner = spec.srOnly
          ? `<span class="sr-only">${this.esc(labelText)}</span>`
          : this.esc(labelText);
        return `<th${clsAttr} scope="${this.esc(scope)}"${styleAttr}${titleAttr}>${inner}</th>`;
      }).join('');
      const tableClsAttr = className ? ` class="${this.esc(className)}"` : '';
      const capClsAttr = captionClass ? ` class="${this.esc(captionClass)}"` : '';
      const tableHtml = `<table${tableClsAttr}><caption${capClsAttr}>${this.esc(captionText)}</caption><thead><tr>${ths}</tr></thead><tbody>${rowsHtml}</tbody></table>`;
      if (scrollable) {
        return this.renderScrollableTableWrapper({
          label: captionText,
          className: wrapperClass,
          style: wrapperStyle,
          content: tableHtml
        });
      }
      return tableHtml;
    },

    renderHourlyCongestionChart(serviceHours, maxHDelay, loc) {
      const peakVal = serviceHours.reduce((m, h) => Math.max(m, Number(h.avgDelay) || 0), 0);
      const chartSummary = this.t('dades.hourlyChartSummary', {
        hours: serviceHours.length,
        max: peakVal.toLocaleString(loc)
      });
      const safeMax = Math.max(1, Number(maxHDelay) || 2);
      const barsHtml = serviceHours.map(h => {
        const hasSamples = (Number(h.sampleCount) || 0) > 0;
        const dVal = hasSamples ? (Number(h.avgDelay) || 0) : null;
        const pctHeight = hasSamples ? Math.max(6, Math.min(100, Math.round((Math.abs(dVal) / safeMax) * 100))) : 6;
        const tone = !hasSamples ? 'none' : (dVal >= 3.5 ? 'bad' : (dVal >= 1.5 ? 'mid' : 'good'));
        const delayLabel = hasSamples ? this.formatSignedDelay(dVal, 'm') : '-';
        const tooltip = this.t('dades.hourlyBarTip', { win: h.timeWindow, d: this.formatSignedDelay(dVal), pct: h.latePercentage, n: h.sampleCount });
        return `
          <div class="hourly-bar-col" title="${this.esc(tooltip)}">
            <div class="hourly-bar-track">
              <span class="hourly-bar-val">${delayLabel}</span>
              <div class="hourly-bar-fill op-fill-${tone}" data-bar-h="${pctHeight}"></div>
            </div>
            <span class="hourly-bar-label">${this.esc(h.hour)}h</span>
          </div>
        `;
      }).join('');

      const tableRowsHtml = serviceHours.map(h => {
        const hasSamples = (Number(h.sampleCount) || 0) > 0;
        const dVal = hasSamples ? (Number(h.avgDelay) || 0) : null;
        const delayText = hasSamples ? this.formatSignedDelay(dVal) : '—';
        const lateText = hasSamples ? `${h.latePercentage ?? 0}%` : '—';
        const countText = (Number(h.sampleCount) || 0).toLocaleString(loc);
        return `
          <tr>
            <th scope="row">${this.esc(h.timeWindow || `${h.hour}:00`)}</th>
            <td>${this.esc(delayText)}</td>
            <td>${this.esc(lateText)}</td>
            <td>${this.esc(countText)}</td>
          </tr>
        `;
      }).join('');

      return `
        <figure class="hourly-chart-figure">
          <div class="hourly-chart-container" role="img" aria-label="${this.esc(chartSummary)}">
            ${barsHtml}
          </div>
          <figcaption class="sr-only">${this.esc(chartSummary)}</figcaption>
          <details class="hourly-chart-data-details">
            <summary class="hourly-chart-data-summary">${this.esc(this.t('dades.hourlyTableToggle'))}</summary>
            ${this.renderScrollableTableWrapper({
              label: this.t('dades.hourlyChartTitle'),
              content: `
              <table class="observatori-table hourly-chart-data-table">
                <caption class="sr-only">${this.esc(this.t('dades.hourlyChartTitle'))}</caption>
                <thead>
                  <tr>
                    <th scope="col">${this.esc(this.t('dades.modalColHour'))}</th>
                    <th scope="col">${this.esc(this.t('dades.colAvgDelay'))}</th>
                    <th scope="col">${this.esc(this.t('dades.peakAffected'))}</th>
                    <th scope="col">${this.esc(this.t('dades.peakTrips'))}</th>
                  </tr>
                </thead>
                <tbody>
                  ${tableRowsHtml}
                </tbody>
              </table>`
            })}
          </details>
        </figure>
      `;
    },

    handleJournalismSort(tableKey, columnKey) {
      if (!this.sorts) this.sorts = {};
      const current = this.sorts[tableKey] || { key: null, asc: false };
      if (current.key === columnKey) {
        current.asc = !current.asc;
      } else {
        current.key = columnKey;
        current.asc = columnKey === 'lineCode' || columnKey === 'agency' || columnKey === 'stopName' || columnKey === 'overallRank';
      }
      this.sorts[tableKey] = current;
      if (this.currentReport) {
        this.renderJournalismReport(this.currentReport);
        const sortBtn = document.querySelector(`button[data-sort-table="${tableKey}"][data-sort-key="${columnKey}"]`);
        if (sortBtn && typeof sortBtn.focus === 'function') {
          try { sortBtn.focus({ preventScroll: true }); } catch { sortBtn.focus(); }
        }
      }
    },

    setWorstStopsLimit(limit) {
      this.worstStopsLimit = Number(limit) || 10;
      if (this.currentReport) {
        this.renderJournalismReport(this.currentReport);
      }
    },

    _renderReportLinesSection(mostDelayed, loc) {
      const linesLimit = this.linesLimit || 15;
      const totalLines = mostDelayed.length;
      const displayedLines = mostDelayed.slice(0, linesLimit);
      const hasMoreLines = totalLines > linesLimit;
      return `
    <div class="observatori-table-container" style="margin-bottom:1.5rem;">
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
      ${totalLines === 0 ? `<div style="color:var(--text-muted); font-size:0.85rem; padding:0.8rem; background:var(--bg-elevated); border-radius:8px;">${this.esc(this.t('dades.linesEmpty'))}</div>` : `
        ${this.renderTableScrollHint()}
        ${this.renderScrollableTableWrapper({
          label: this.t('dades.linesTitle'),
          content: `
          <table class="observatori-table">
            <caption class="sr-only">${this.esc(this.t('dades.linesTitle'))}</caption>
            <thead>
              <tr>
                ${this.renderSortableHeader('mostDelayed', 'lineCode', this.t('dades.colLine'), 'sticky-col')}
                ${this.renderSortableHeader('mostDelayed', 'avgDelay', this.t('dades.colAvgDelay'))}
                ${this.renderSortableHeader('mostDelayed', 'onTimePercentage', this.t('dades.colOnTimePct'))}
                ${this.renderSortableHeader('mostDelayed', 'maxDelay', this.t('dades.colMaxDelay'), 'observatori-col-desktop')}
                ${this.renderSortableHeader('mostDelayed', 'sampleCount', this.t('dades.colVisits'), 'observatori-col-desktop')}
                ${this.renderSortableHeader('mostDelayed', 'agency', this.t('dades.colOperator'), 'observatori-col-desktop')}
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
                  <td class="sticky-col" style="font-weight:700; color:var(--text-primary);">
                    <div class="observatori-line-cell">
                      <span class="observatori-rank-num">#${i + 1}</span>
                      <span class="observatori-line-badge"${l.agencyId && l.agencyId !== 'mataro' ? ` data-line="${this.esc(`${l.agencyId}:${l.lineCode}`)}"` : ''}>${this.esc(l.lineCode)}</span>
                      <span class="observatori-line-name" title="${this.esc(l.name)}">${this.esc(l.name)}</span>
                    </div>
                  </td>
                  <td style="font-weight:700; color:${this.delayColor(l.avgDelay, l.onTimeMaxMins ?? 3)}; white-space:nowrap;">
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
                        ${this.esc(this.t('dades.kpiPunctBreakdown', { onTime: onTime.toLocaleString(loc), early: (Number(l.earlyPercentage) || 0).toLocaleString(loc), late: (Number(l.latePercentage) || 0).toLocaleString(loc) }))}
                      </div>
                    </div>`}
                  </td>
                  <td class="observatori-col-desktop" style="color:var(--text-muted); white-space:nowrap;">${maxStr}</td>
                  <td class="observatori-col-desktop" style="color:var(--text-muted);">${(l.sampleCount || 0).toLocaleString(loc)}</td>
                  <td class="observatori-col-desktop" style="color:var(--text-muted); font-size:0.75rem;">
                    ${this.esc(l.agency || 'Mataró Bus')}
                    ${isL95 ? `<span style="color:var(--accent-scheduled); font-size:0.7rem; display:block;">${this.esc(this.t('dades.l95Note'))}</span>` : ''}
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
          <div class="observatori-filter-notice" style="display:flex; justify-content:space-between; align-items:center; flex-wrap:wrap; gap:0.6rem; background:rgba(0,148,133,0.08); border:1px solid rgba(0,148,133,0.25); border-radius:10px; padding:0.65rem 0.95rem; margin-bottom:1rem; font-size:0.8rem;">
            <div style="display:flex; align-items:center; gap:0.55rem; color:var(--text-primary);">
              <span style="font-size:1.15rem; flex-shrink:0;">ℹ️</span>
              <div>
                ${this.t('dades.stopsNoticeBottlenecks')}
                <span style="color:var(--text-muted); margin-left:0.25rem;">${this.t('dades.stopsNoticePunctual', { n: matchingPunctualCount, scope: this.esc(lineNotice) })}</span>
              </div>
            </div>
            <button type="button" class="observatori-action-btn btn-secondary btn-sm" data-toggle-stop-mode="all">
              <span>🔓</span>
              <span>${this.esc(this.t('dades.stopsViewAllBtn', { n: matchingTotalCount }))}</span>
            </button>
          </div>
        `;
      } else if (isAllStopsMode) {
        stopNoticeHtml = `
          <div class="observatori-filter-notice" style="display:flex; justify-content:space-between; align-items:center; flex-wrap:wrap; gap:0.6rem; background:rgba(2,132,199,0.08); border:1px solid rgba(56,189,248,0.25); border-radius:10px; padding:0.65rem 0.95rem; margin-bottom:1rem; font-size:0.8rem;">
            <div style="display:flex; align-items:center; gap:0.55rem; color:var(--text-primary);">
              <span style="font-size:1.15rem; flex-shrink:0;">📋</span>
              <div>
                ${this.t('dades.stopsNoticeAll', { n: worstStops.length })}
                <span style="color:var(--text-muted); margin-left:0.25rem;">${this.esc(this.t('dades.stopsNoticeAllCount', { n: matchingBottleneckCount }))}</span>
              </div>
            </div>
            <button type="button" class="observatori-action-btn btn-secondary btn-sm" data-toggle-stop-mode="bottlenecks">
              <span>⚠️</span>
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
        const avgDelayColor = sAvg >= 1.5 ? 'var(--accent-danger)' : (sAvg >= 0.8 ? 'var(--accent-warning)' : 'var(--accent-live)');
        return `
        <tr>
          <td class="sticky-col" style="font-weight:600; color:var(--text-primary);">
            <div class="observatori-stop-cell">
              <span class="observatori-rank-num ${isSevereStop && st.overallRank <= 3 ? 'rank-' + st.overallRank : ''}" title="${this.esc(this.t('dades.rankTitle', { n: st.overallRank }))}">#${st.overallRank}</span>
              <span class="observatori-stop-name" title="${this.esc(st.stopName)}">${this.esc(st.stopName)}</span>
              <span class="observatori-mobile-only" style="background:${lColor}; color:${badgeTextColor}; padding:0.1rem 0.35rem; border-radius:4px; font-size:0.7rem; font-weight:800; margin-left:0.25rem;">${this.esc(st.lineCode)}</span>
            </div>
          </td>
          <td class="observatori-col-desktop" style="font-weight:700; white-space:nowrap; text-align:center;">
            <span class="observatori-line-badge" style="background:${lColor}; color:${badgeTextColor}; font-size:0.72rem; padding:0.12rem 0.45rem; border-radius:4px;">${this.esc(st.lineCode)}</span>
          </td>
          <td class="observatori-col-desktop" style="color:var(--text-muted); white-space:nowrap;">${this.esc(st.agency)}</td>
          <td style="font-weight:700; color:${avgDelayColor}; white-space:nowrap;">${sAvgStr}</td>
          <td style="white-space:nowrap; text-align:center;">
            ${st.severeLatePct > 0 ? `
              <span class="observatori-rate-pill ${st.severeLatePct >= 30 ? 'is-severe' : (st.severeLatePct >= 20 ? 'is-warn' : 'is-mild')}">${st.severeLatePct}%</span>
            ` : '<span style="color:var(--accent-live); font-weight:600; font-size:0.75rem;">0%</span>'}
          </td>
          <td style="white-space:nowrap;">
            ${st.criticalHour && st.criticalHour !== '--' && Number(st.criticalHourAvgDelay) >= 1.5 ? `
              <div class="bottleneck-hour-badge" title="${this.esc(this.t('dades.criticalHourTip', { d: st.criticalHourAvgDelay }))}">
                <span class="badge-time">${this.esc(st.criticalHour)}</span>
                <span class="badge-delay">(${this.formatSignedDelay(st.criticalHourAvgDelay, 'm')})</span>
              </div>
            ` : (isSevereStop ? `<span style="color:var(--text-muted); font-size:0.75rem;">${this.esc(this.t('dades.stopsUniform'))}</span>` : `<span style="color:var(--accent-live); font-size:0.75rem; font-weight:600;">${this.esc(this.t('dades.stopsPunctual'))}</span>`)}
          </td>
          <td class="observatori-col-desktop" style="color:var(--text-muted); white-space:nowrap;">${sMaxStr}</td>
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
                    <span class="observatori-line-badge" style="background:${lColor}; color:${badgeTextColor}; font-weight:800; font-size:0.75rem; padding:0.15rem 0.45rem; border-radius:4px;">${this.esc(lineCode)}</span>
                    <span style="font-weight:700; color:var(--text-primary); font-size:0.83rem;">${this.esc(lineTitle)}</span>
                    <span style="font-size:0.72rem; color:var(--text-muted); font-weight:500;">(${lineStops.length} ${this.esc(this.t(lineStops.length === 1 ? 'dades.stopOne' : 'dades.stopMany'))})</span>
                  </div>
                  <div class="observatori-group-header-right">
                    <span>${this.esc(this.t('dades.groupAvgDelay'))} <strong style="color:${Number(lineAvg) >= 3 ? 'var(--accent-danger)' : 'var(--accent-warning)'};">${this.formatSignedDelay(lineAvg, ' min', { fixed: 1 })}</strong></span>
                    <span style="border-left:1px solid var(--border-subtle); padding-left:0.6rem;">${this.esc(this.t('dades.groupSlowest'))} <strong style="color:var(--brand-primary);">#${slowestStop.overallRank}</strong> (${this.esc(slowestStop.stopName)})</span>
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
        ${totalWorst === 0 ? `<div style="color:var(--text-muted); font-size:0.85rem; padding:0.8rem; background:var(--bg-elevated); border-radius:8px;">${this.esc(this.t(isAllStopsMode ? 'dades.stopsEmptyAll' : 'dades.stopsEmptyBottlenecks'))}</div>` : `
          ${this.renderTableScrollHint()}
          ${this.renderScrollableTableWrapper({
            label: this.t(isAllStopsMode ? 'dades.stopsTitleAll' : 'dades.stopsTitleBottlenecks'),
            content: `
            <table class="observatori-table">
              <caption class="sr-only">${this.esc(this.t(isAllStopsMode ? 'dades.stopsTitleAll' : 'dades.stopsTitleBottlenecks'))}</caption>
              <thead>
                <tr>
                  ${this.renderSortableHeader('worstStops', 'overallRank', this.t(isAllStopsMode ? 'dades.colRankStop' : 'dades.colRankStopBottleneck'), 'sticky-col')}
                  ${this.renderSortableHeader('worstStops', 'lineCode', this.t('dades.colLine'), 'observatori-col-desktop')}
                  ${this.renderSortableHeader('worstStops', 'agency', this.t('dades.colOperator'), 'observatori-col-desktop')}
                  ${this.renderSortableHeader('worstStops', 'avgDelay', this.t('dades.colAvgDelay'))}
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
            <div style="display:flex; justify-content:center; align-items:center; gap:0.6rem; padding:0.75rem; background:var(--bg-elevated); border-top:1px solid var(--border-subtle); border-radius:0 0 10px 10px;">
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
