/**
 * Observatori journalism report loader, accessible table/chart primitives, and sort mutators.
 */
(() => {
  'use strict';

  Object.assign(globalThis.ObservatoriApp.prototype, {
    _setStatusMessage(el, msg, isError = false) {
      if (!el) return;
      el.innerHTML = `<div class="u-state-box-lg${isError ? ' u-state-box-error' : ''}">${this.esc(msg)}</div>`;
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
          contentContainer.innerHTML = `<div class="u-state-box-lg"><span class="loading-spinner-inline"></span> ${this.esc(this.t('dades.loadingServerReport'))}</div>`;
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
                    <th scope="col">${this.esc(this.t('dades.peakAvgDelay'))}</th>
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
    }
  });
})();
