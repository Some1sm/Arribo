/**
 * Observatori journalism report loader, accessible table/chart primitives, and ranking section delegates.
 */
import { TransitUtils } from '../../shared/utils.js';
import { renderReportLinesSection, renderReportStopsSection } from './obs-report-tables.js';

export class ObsReportController {
  constructor(app) {
    this.app = app;
  }

  _setStatusMessage(el, msg, isError = false) {
    if (!el) return;
    el.innerHTML = `<div style="text-align:center; padding:3rem; color:${isError ? 'var(--danger)' : 'var(--text-muted)'};">${this.app.esc(msg)}</div>`;
  }

  async loadJournalismReport(hours = 24, force = false) {
    const app = this.app;
    app.currentHours = hours;
    document.dispatchEvent(new CustomEvent('arribo:dades-hours', { detail: { hours } }));
    const contentContainer = document.getElementById('journalism-content-container');
    const termometreContainer = document.getElementById('journalism-termometre-container');
    const incidentsContainer = document.getElementById('journalism-incidents-container');
    const searchBarWrap = document.getElementById('journalism-search-bar-wrap');

    if (searchBarWrap) searchBarWrap.style.display = 'block';
    app.renderLineFilter();
    app.showGpsGaps(true);
    app.setGpsGapPeriod(hours);
    if (contentContainer) contentContainer.style.display = 'block';
    if (termometreContainer) termometreContainer.style.display = 'none';
    if (incidentsContainer) incidentsContainer.style.display = 'none';
    const monthlyContainer = document.getElementById('journalism-monthly-container');
    if (monthlyContainer) monthlyContainer.style.display = 'none';

    const reqSeq = (app._reportSeq = (app._reportSeq || 0) + 1);
    app._reportAbort?.abort();

    const cacheKey = String(hours);
    if (!force && app._journalismCache) {
      const cached = app._journalismCache.get(cacheKey);
      if (cached && (Date.now() - cached.timestamp < 45000)) {
        if (contentContainer) contentContainer.setAttribute('aria-busy', 'false');
        app._journalismStatus = null;
        app.networkReport = cached.networkReport;
        app.moventisData = cached.moventisData;
        app.currentReport = cached.report;
        const renderState = app._makeRenderState(cacheKey);
        if (!app._isSameRenderState(app._renderedJournalism, renderState)) {
          app.renderJournalismReport(cached.report);
          app._renderedJournalism = renderState;
        }
        return;
      }
    }

    if (!app.currentReport || force) {
      if (contentContainer) {
        app._renderedJournalism = null;
        contentContainer.innerHTML = `<div style="text-align:center; padding:3rem; color:var(--text-muted);"><span class="loading-spinner-inline"></span> ${app.esc(app.t('dades.loadingServerReport'))}</div>`;
      }
    }

    app._reportAbort = new AbortController();
    const { signal } = app._reportAbort;
    if (contentContainer) contentContainer.setAttribute('aria-busy', 'true');

    try {
      const [res, net, mov] = await Promise.allSettled([
        fetch(`/api/analytics/journalism?hours=${hours}`, { signal }).then(async r => ({ ok: r.ok !== false, body: await r.json() })),
        // The trains' figures in the same shapes (networkreport.go); optional.
        fetch(`/api/analytics/network?hours=${hours}`, { signal }).then(r => (r.ok ? r.json() : null)),
        // Moventis (scraped predictions, estimated buses + timetable-matched delays): its Dades scope.
        TransitUtils.fetchMoventisSummary
          ? TransitUtils.fetchMoventisSummary(hours, { signal, force })
          : fetch(`/api/moventis?hours=${encodeURIComponent(hours)}&includeVehicles=false`, { signal }).then(r => (r.ok ? r.json() : null))
      ]);
      if (reqSeq !== app._reportSeq) return;
      app.networkReport = net.status === 'fulfilled' && net.value?.success === true ? net.value : null;
      app.moventisData = mov.status === 'fulfilled' ? mov.value : null;

      const journalismOk = res.status === 'fulfilled' && res.value?.ok && res.value?.body?.success === true;
      const journalismData = journalismOk ? (res.value.body.report || res.value.body) : null;

      if (journalismData) {
        app._journalismStatus = null;
        app.currentReport = journalismData;
        app._setBoundedCache(app._journalismCache, cacheKey, {
          report: journalismData,
          networkReport: app.networkReport,
          moventisData: app.moventisData,
          timestamp: Date.now()
        });
        app.renderJournalismReport(journalismData);
        app._renderedJournalism = app._makeRenderState(cacheKey);
      } else {
        app._journalismStatus = { type: 'empty' };
        app._renderedJournalism = null;
        app.clearOperatorComparison();
        this._setStatusMessage(contentContainer, app.t('dades.noReportData'));
      }
    } catch (err) {
      if (err?.name === 'AbortError' || reqSeq !== app._reportSeq) return;
      app._journalismStatus = { type: 'error', err: err.message };
      app._renderedJournalism = null;
      app.clearOperatorComparison();
      this._setStatusMessage(contentContainer, app.t('dades.reportLoadError', { err: err.message }), true);
    } finally {
      if (reqSeq === app._reportSeq && contentContainer) {
        contentContainer.setAttribute('aria-busy', 'false');
      }
    }
  }

  renderSortableHeader(tableKey, colKey, label, className = '') {
    const app = this.app;
    const cur = app.sorts?.[tableKey];
    const isActive = !!(cur && cur.key === colKey);
    const ariaSort = isActive ? (cur.asc ? 'ascending' : 'descending') : 'none';
    const arrow = isActive ? (cur.asc ? '▲' : '▼') : '↕';
    const clsAttr = className ? ` class="${app.esc(className)}"` : '';
    return `<th${clsAttr} scope="col" aria-sort="${ariaSort}"><button type="button" class="observatori-sort-btn" data-sort-table="${app.esc(tableKey)}" data-sort-key="${app.esc(colKey)}"><span>${app.esc(label)}</span><span class="observatori-sort-arrow${isActive ? ' is-active' : ''}" aria-hidden="true">${arrow}</span></button></th>`;
  }

  renderCellButton({ label = '', content = null, className = '', attrs = '', title = '', ariaLabel = '', ariaPressed = undefined } = {}) {
    const app = this.app;
    const cls = className ? `observatori-cell-btn ${className}` : 'observatori-cell-btn';
    const attrsPart = attrs ? ` ${attrs}` : '';
    const titlePart = title ? ` title="${app.esc(title)}"` : '';
    const ariaLabelPart = ariaLabel ? ` aria-label="${app.esc(ariaLabel)}"` : '';
    const ariaPressedPart = ariaPressed !== undefined ? ` aria-pressed="${ariaPressed ? 'true' : 'false'}"` : '';
    const inner = content !== null ? content : app.esc(label);
    return `<button type="button" class="${app.esc(cls)}"${attrsPart}${titlePart}${ariaLabelPart}${ariaPressedPart}>${inner}</button>`;
  }

  renderScrollableTableWrapper({
    content = '',
    label = '',
    className = 'observatori-table-wrapper',
    style = ''
  } = {}) {
    const app = this.app;
    const cls = typeof className === 'string' && className.trim()
      ? className.trim()
      : 'observatori-table-wrapper';
    const rawLabel = typeof label === 'string' ? label.trim() : '';
    let labelAttr = '';
    if (rawLabel) {
      labelAttr = app.esc(rawLabel);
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
    const styleAttr = style ? ` style="${app.esc(style)}"` : '';
    return `<div class="${app.esc(cls)}" tabindex="0" role="region" aria-label="${labelAttr}"${styleAttr}>${content}</div>`;
  }

  renderTableScrollHint() {
    const app = this.app;
    return `<div class="observatori-table-scroll-hint" aria-hidden="true">
      <span class="scroll-hint-icon">↔</span>
      <span>${app.esc(app.t('dades.scrollHint'))}</span>
      <span class="scroll-hint-chevron">›</span>
    </div>`;
  }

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
    const app = this.app;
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
      const clsAttr = spec.className ? ` class="${app.esc(spec.className)}"` : '';
      const styleAttr = spec.style ? ` style="${app.esc(spec.style)}"` : '';
      const titleAttr = spec.title ? ` title="${app.esc(spec.title)}"` : '';
      const inner = spec.srOnly
        ? `<span class="sr-only">${app.esc(labelText)}</span>`
        : app.esc(labelText);
      return `<th${clsAttr} scope="${app.esc(scope)}"${styleAttr}${titleAttr}>${inner}</th>`;
    }).join('');
    const tableClsAttr = className ? ` class="${app.esc(className)}"` : '';
    const capClsAttr = captionClass ? ` class="${app.esc(captionClass)}"` : '';
    const tableHtml = `<table${tableClsAttr}><caption${capClsAttr}>${app.esc(captionText)}</caption><thead><tr>${ths}</tr></thead><tbody>${rowsHtml}</tbody></table>`;
    if (scrollable) {
      return this.renderScrollableTableWrapper({
        label: captionText,
        className: wrapperClass,
        style: wrapperStyle,
        content: tableHtml
      });
    }
    return tableHtml;
  }

  renderHourlyCongestionChart(serviceHours, maxHDelay, loc) {
    const app = this.app;
    const peakVal = serviceHours.reduce((m, h) => Math.max(m, Number(h.avgDelay) || 0), 0);
    const chartSummary = app.t('dades.hourlyChartSummary', {
      hours: serviceHours.length,
      max: peakVal.toLocaleString(loc)
    });
    const safeMax = Math.max(1, Number(maxHDelay) || 2);
    const barsHtml = serviceHours.map(h => {
      const hasSamples = (Number(h.sampleCount) || 0) > 0;
      const dVal = hasSamples ? (Number(h.avgDelay) || 0) : null;
      const pctHeight = hasSamples ? Math.max(6, Math.min(100, Math.round((Math.abs(dVal) / safeMax) * 100))) : 6;
      const tone = !hasSamples ? 'none' : (dVal >= 3.5 ? 'bad' : (dVal >= 1.5 ? 'mid' : 'good'));
      const delayLabel = hasSamples ? app.formatSignedDelay(dVal, 'm') : '-';
      const tooltip = app.t('dades.hourlyBarTip', { win: h.timeWindow, d: app.formatSignedDelay(dVal), pct: h.latePercentage, n: h.sampleCount });
      return `
        <div class="hourly-bar-col" title="${app.esc(tooltip)}">
          <div class="hourly-bar-track">
            <span class="hourly-bar-val">${delayLabel}</span>
            <div class="hourly-bar-fill op-fill-${tone}" data-bar-h="${pctHeight}"></div>
          </div>
          <span class="hourly-bar-label">${app.esc(h.hour)}h</span>
        </div>
      `;
    }).join('');

    const tableRowsHtml = serviceHours.map(h => {
      const hasSamples = (Number(h.sampleCount) || 0) > 0;
      const dVal = hasSamples ? (Number(h.avgDelay) || 0) : null;
      const delayText = hasSamples ? app.formatSignedDelay(dVal) : '—';
      const lateText = hasSamples ? `${h.latePercentage ?? 0}%` : '—';
      const countText = (Number(h.sampleCount) || 0).toLocaleString(loc);
      return `
        <tr>
          <th scope="row">${app.esc(h.timeWindow || `${h.hour}:00`)}</th>
          <td>${app.esc(delayText)}</td>
          <td>${app.esc(lateText)}</td>
          <td>${app.esc(countText)}</td>
        </tr>
      `;
    }).join('');

    return `
      <figure class="hourly-chart-figure">
        <div class="hourly-chart-container" role="img" aria-label="${app.esc(chartSummary)}">
          ${barsHtml}
        </div>
        <figcaption class="sr-only">${app.esc(chartSummary)}</figcaption>
        <details class="hourly-chart-data-details">
          <summary class="hourly-chart-data-summary">${app.esc(app.t('dades.hourlyTableToggle'))}</summary>
          ${this.renderScrollableTableWrapper({
            label: app.t('dades.hourlyChartTitle'),
            content: `
            <table class="observatori-table hourly-chart-data-table">
              <caption class="sr-only">${app.esc(app.t('dades.hourlyChartTitle'))}</caption>
              <thead>
                <tr>
                  <th scope="col">${app.esc(app.t('dades.modalColHour'))}</th>
                  <th scope="col">${app.esc(app.t('dades.colAvgDelay'))}</th>
                  <th scope="col">${app.esc(app.t('dades.peakAffected'))}</th>
                  <th scope="col">${app.esc(app.t('dades.peakTrips'))}</th>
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
  }

  handleJournalismSort(tableKey, columnKey) {
    const app = this.app;
    if (!app.sorts) app.sorts = {};
    const current = app.sorts[tableKey] || { key: null, asc: false };
    if (current.key === columnKey) {
      current.asc = !current.asc;
    } else {
      current.key = columnKey;
      current.asc = columnKey === 'lineCode' || columnKey === 'agency' || columnKey === 'stopName' || columnKey === 'overallRank';
    }
    app.sorts[tableKey] = current;
    if (app.currentReport) {
      app.renderJournalismReport(app.currentReport);
      const sortBtn = document.querySelector(`button[data-sort-table="${tableKey}"][data-sort-key="${columnKey}"]`);
      if (sortBtn && typeof sortBtn.focus === 'function') {
        try { sortBtn.focus({ preventScroll: true }); } catch { sortBtn.focus(); }
      }
    }
  }

  setWorstStopsLimit(limit) {
    const app = this.app;
    app.worstStopsLimit = Number(limit) || 10;
    if (app.currentReport) {
      app.renderJournalismReport(app.currentReport);
    }
  }

  _renderReportLinesSection(mostDelayed, loc) {
    return renderReportLinesSection(this.app, mostDelayed, loc);
  }

  _renderReportStopsSection(params) {
    return renderReportStopsSection(this.app, params);
  }
}
