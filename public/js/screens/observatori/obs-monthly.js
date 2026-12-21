/**
 * Observatori monthly Ajuntament report.
 */
(() => {
  'use strict';

  Object.assign(globalThis.ObservatoriApp.prototype, {
    async loadMonthlyReport(month = null, force = false) {
      this.currentTab = 'monthly';
      const contentContainer = document.getElementById('journalism-content-container');
      const termometreContainer = document.getElementById('journalism-termometre-container');
      const incidentsContainer = document.getElementById('journalism-incidents-container');
      const monthlyContainer = document.getElementById('journalism-monthly-container');
      const searchBarWrap = document.getElementById('journalism-search-bar-wrap');

      if (searchBarWrap) searchBarWrap.style.display = 'none';
      this.renderLineFilter();
      if (contentContainer) contentContainer.style.display = 'none';
      if (termometreContainer) termometreContainer.style.display = 'none';
      if (incidentsContainer) incidentsContainer.style.display = 'none';
      if (monthlyContainer) {
        monthlyContainer.style.display = 'block';
        this.showGpsGaps(false);
      }

      const reqSeq = (this._monthlySeq = (this._monthlySeq || 0) + 1);
      this._monthlyReq?.cancel();

      const qMonth = month || this._currentMonthlyMonth || '';
      const lookupKey = qMonth || this._defaultMonthlyKey || '';
      if (!force && lookupKey && this._monthlyCache) {
        const cached = this._monthlyCache.get(lookupKey);
        if (cached && (Date.now() - cached.timestamp < 300000)) {
          if (monthlyContainer) monthlyContainer.setAttribute('aria-busy', 'false');
          this._monthlyData = cached.data;
          const resolvedMonth = cached.data.month || lookupKey;
          this._currentMonthlyMonth = resolvedMonth;
          const renderState = this._makeRenderState(resolvedMonth);
          if (!this._isSameRenderState(this._renderedMonthly, renderState)) {
            this.renderMonthlyReport(cached.data);
            this._renderedMonthly = renderState;
          }
          return;
        }
      }

      if (monthlyContainer && (!this._monthlyData || force || (month && month !== this._currentMonthlyMonth))) {
        this._renderedMonthly = null;
        monthlyContainer.innerHTML = `<div class="u-state-box-lg"><span class="loading-spinner-inline"></span> ${this.esc(this.t('dades.mLoading'))}</div>`;
      }

      if (!this._monthlyReq) this._monthlyReq = new window.TransitRequest();
      const timeoutMs = Number.isFinite(this._monthlyTimeoutMs) && this._monthlyTimeoutMs > 0
        ? this._monthlyTimeoutMs
        : 15000;
      if (monthlyContainer) monthlyContainer.setAttribute('aria-busy', 'true');
      try {
        const url = qMonth ? `/api/analytics/report/monthly?month=${encodeURIComponent(qMonth)}` : '/api/analytics/report/monthly';
        const res = await this._monthlyReq.json(url, { timeoutMs, parseErrorBody: true });
        if (reqSeq !== this._monthlySeq) return;
        if (res && res.success === true && !res.error) {
          const resolvedKey = res.month || qMonth || 'default';
          if (!qMonth && res.month) {
            this._defaultMonthlyKey = res.month;
          }
          this._setBoundedCache(this._monthlyCache, resolvedKey, { data: res, timestamp: Date.now() });
          this._monthlyData = res;
          this._currentMonthlyMonth = res.month;
          this.renderMonthlyReport(res);
          this._renderedMonthly = this._makeRenderState(resolvedKey);
        } else {
          this._renderedMonthly = null;
          if (monthlyContainer) {
            const errDetail = res?.error || this.t('dades.mUnavailable');
            this.renderMonthlyErrorState(monthlyContainer, this.t('dades.mLoadError', { err: errDetail }), qMonth);
          }
        }
      } catch (e) {
        if (reqSeq !== this._monthlySeq || e?.name === 'AbortError') return;
        this._renderedMonthly = null;
        if (monthlyContainer) {
          let msg;
          if (e?.name === 'TimeoutError') {
            msg = this.t('dades.mTimeoutError');
          } else if (typeof e?.status === 'number') {
            const errDetail = e.body?.error || e.message || `HTTP ${e.status}`;
            msg = this.t('dades.mLoadError', { err: errDetail });
          } else {
            msg = this.t('dades.mConnError', { err: e?.message || this.t('dades.mUnavailable') });
          }
          this.renderMonthlyErrorState(monthlyContainer, msg, qMonth);
        }
      } finally {
        if (reqSeq === this._monthlySeq && monthlyContainer) {
          monthlyContainer.setAttribute('aria-busy', 'false');
        }
      }
    },

    renderMonthlyErrorState(container, message, month) {
      if (!container) return;
      container.innerHTML = `
        <div class="monthly-error-state" role="alert">
          <div class="monthly-error-msg">${this.esc(message)}</div>
          <button type="button" class="btn-primary monthly-retry-btn" id="btn-retry-monthly-report">
            <span>${this.esc(this.t('dades.mRetryBtn'))}</span>
          </button>
        </div>
      `;
      document.getElementById('btn-retry-monthly-report')?.addEventListener('click', () => {
        this.loadMonthlyReport(month || null, true);
      });
    },

    renderMonthlyReport(data) {
      const monthlyContainer = document.getElementById('journalism-monthly-container');
      if (!monthlyContainer) return;
      this._renderedMonthly = this._makeRenderState(String(data?.month || this._currentMonthlyMonth || ''));

      const s = data.summary || {};
      const lines = data.linesPunctuality || [];
      const hourly = data.hourlyPunctuality || [];
      const worst = data.worstStops || [];
      const cov = data.dataCoverage || {};
      const loc = this.locale();
      const lang = this.lang();
      const U = window.TransitUtils;
      const fmtInt = (v, empty = '--') => (U?.formatInt ? U.formatInt(v, { lang, empty }) : (v == null ? empty : Number(v).toLocaleString(loc)));
      const fmtPct = (v, empty = '--') => (U?.formatPct ? U.formatPct(v, { dec: true, lang, empty }) : (v == null ? empty : `${v}%`));
      const fmtDelay = (v, empty = '—') => (U?.formatSignedDelay ? this.formatSignedDelay(v, ' min', { dec: true, lang, empty }) : (v == null ? empty : `${v} min`));

      const genDate = data.generationTimestamp
        ? new Date(data.generationTimestamp).toLocaleString(loc, { timeZone: 'Europe/Madrid' })
        : '--';

      const linesRows = lines.map(l => {
        const m = /^L([1-8])$/i.exec(String(l.lineCode || '').trim());
        const badgeHtml = m
          ? `<span class="line-badge line-${m[1]}">${this.esc(l.lineCode)}</span>`
          : `<span class="line-badge"${l.agencyId ? ` data-line="${this.esc(`${l.agencyId}:${l.lineCode}`)}"` : ''}>${this.esc(l.lineCode)}</span>`;
        return `
          <tr>
            <td>${badgeHtml}</td>
            <td class="monthly-cell-num">${fmtInt(l.visitCount)}</td>
            <td class="monthly-cell-on-time">${fmtPct(l.onTimePct)}</td>
            <td class="monthly-cell-early">${fmtPct(l.earlyPct)}</td>
            <td class="monthly-cell-late">${fmtPct(l.latePct)}</td>
            <td class="monthly-cell-severe">${fmtPct(l.severeLatePct)}</td>
            <td class="monthly-cell-num">${fmtDelay(l.avgDelayMins)}</td>
            <td class="monthly-cell-num">${fmtDelay(l.maxDelayMins)}</td>
          </tr>
        `;
      }).join('');

      const hourlyRows = hourly.map(h => {
        return `
          <tr>
            <td><strong>${this.esc(h.hourLabel)}</strong></td>
            <td class="monthly-cell-num">${fmtInt(h.visitCount)}</td>
            <td class="monthly-cell-on-time">${fmtPct(h.onTimePct)}</td>
            <td class="monthly-cell-early">${fmtPct(h.earlyPct)}</td>
            <td class="monthly-cell-late">${fmtPct(h.latePct)}</td>
            <td class="monthly-cell-severe">${fmtPct(h.severeLatePct)}</td>
            <td class="monthly-cell-num">${fmtDelay(h.avgDelayMins)}</td>
          </tr>
        `;
      }).join('');

      const worstRows = worst.length > 0 ? worst.map((w, idx) => {
        return `
          <tr>
            <td class="monthly-cell-center">${idx + 1}</td>
            <td><strong>${this.esc(w.stopName)}</strong></td>
            <td><span class="monthly-stop-lines">${this.esc(w.linesServed || '')}</span></td>
            <td class="monthly-cell-num">${fmtInt(w.visitCount)}</td>
            <td class="monthly-cell-on-time">${fmtPct(w.onTimePct)}</td>
            <td class="monthly-cell-late">${fmtPct(w.latePct)}</td>
            <td class="monthly-cell-severe">${fmtPct(w.severeLatePct)}</td>
            <td class="monthly-cell-severe-bold">${fmtDelay(w.avgDelayMins)}</td>
          </tr>
        `;
      }).join('') : `<tr><td colspan="8" class="monthly-empty-cell">${this.esc(this.t('dades.mWorstEmpty'))}</td></tr>`;

      monthlyContainer.innerHTML = `
        <div class="monthly-report-wrapper">
          <div class="monthly-report-header">
            <div class="monthly-report-title">
              <div class="monthly-eyebrow">
                ${this.esc(this.t('dades.mEyebrow'))}
              </div>
              <h2>${this.esc(this.t('dades.mTitle'))}</h2>
              <div class="monthly-report-meta">
                <span><strong>${this.esc(this.t('dades.mMetaMonth'))}</strong> ${this.esc(data.month)}</span>
                <span><strong>${this.esc(this.t('dades.mMetaVersion'))}</strong> <code>${this.esc(data.dataVersion || 'v3.0')}</code></span>
                <span><strong>${this.esc(this.t('dades.mMetaGenerated'))}</strong> ${this.esc(genDate)}</span>
                <span><strong>${this.esc(this.t('dades.mMetaBasis'))}</strong> ${this.esc(this.t('dades.mMetaBasisVal', { basis: s.basis || 'stop_visits' }))}</span>
              </div>
            </div>
            <div class="monthly-report-controls">
              <label for="monthly-report-month-input" class="monthly-controls-label">${this.esc(this.t('dades.mSelectMonth'))}</label>
              <input type="month" id="monthly-report-month-input" class="monthly-report-month-input" value="${this.esc(data.month)}">
              <button type="button" class="btn-print-report" id="btn-print-monthly-report" title="${this.esc(this.t('dades.mPrintTip'))}">
                <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="6 9 6 2 18 2 18 9"></polyline><path d="M6 18H4a2 2 0 0 1-2-2v-5a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2v5a2 2 0 0 1-2 2h-2"></path><rect x="6" y="14" width="12" height="8"></rect></svg>
                <span>${this.esc(this.t('dades.mPrintBtn'))}</span>
              </button>
            </div>
          </div>

          <!-- Global KPIs -->
          <h3 class="monthly-section-heading monthly-section-heading-first">${this.esc(this.t('dades.mSec1'))}</h3>
          <div class="monthly-kpi-grid">
            <div class="monthly-kpi-card">
              <div class="kpi-val">${fmtInt(s.totalVisits ?? 0, '0')}</div>
              <div class="kpi-lbl">${this.esc(this.t(s.basis === 'delay_logs' ? 'dades.mKpiSamplesFallback' : 'dades.mKpiVisits'))}</div>
            </div>
            <div class="monthly-kpi-card">
              <div class="kpi-val is-on-time">${fmtPct(s.onTimePct)}</div>
              <div class="kpi-lbl">${this.esc(this.t('dades.mKpiPunctuality'))}</div>
            </div>
            <div class="monthly-kpi-card">
              <div class="kpi-val is-early">${fmtPct(s.earlyPct)}</div>
              <div class="kpi-lbl">${this.esc(this.t('dades.mKpiEarly'))}</div>
            </div>
            <div class="monthly-kpi-card">
              <div class="kpi-val is-late">${fmtPct(s.latePct)}</div>
              <div class="kpi-lbl">${this.esc(this.t('dades.mKpiLate'))}</div>
            </div>
            <div class="monthly-kpi-card">
              <div class="kpi-val is-severe">${fmtPct(s.severeLatePct)}</div>
              <div class="kpi-lbl">${this.esc(this.t('dades.mKpiSevere'))}</div>
            </div>
            <div class="monthly-kpi-card">
              <div class="kpi-val">${fmtPct(cov.coveragePct)}</div>
              <div class="kpi-lbl">${this.esc(this.t('dades.mKpiCoverage', { active: cov.activeFeedHours || 0, sched: cov.scheduledServiceHours || 0 }))}</div>
            </div>
          </div>

          <!-- Per Line Breakdown -->
          <h3 class="monthly-section-heading">${this.esc(this.t('dades.mSec2'))}</h3>
          ${this.renderAccessibleTable({
            className: 'monthly-report-table',
            caption: this.t('dades.mSec2'),
            columns: [
              this.t('dades.contrastColLine'),
              { label: this.t('dades.contrastColVisits'), className: 'monthly-cell-num' },
              { label: this.t('dades.mColOnTime'), className: 'monthly-cell-num' },
              { label: this.t('dades.mColEarly'), className: 'monthly-cell-num' },
              { label: this.t('dades.mColLate'), className: 'monthly-cell-num' },
              { label: this.t('dades.mColSevere'), className: 'monthly-cell-num' },
              { label: this.t('dades.peakAvgDelay'), className: 'monthly-cell-num' },
              { label: this.t('dades.colMaxDelay'), className: 'monthly-cell-num' }
            ],
            rowsHtml: linesRows,
            scrollable: true
          })}

          <!-- Per Hour Breakdown -->
          <h3 class="monthly-section-heading">${this.esc(this.t('dades.mSec3'))}</h3>
          ${this.renderAccessibleTable({
            className: 'monthly-report-table',
            caption: this.t('dades.mSec3'),
            columns: [
              this.t('dades.modalHourRange'),
              { label: this.t('dades.contrastColVisits'), className: 'monthly-cell-num' },
              { label: this.t('dades.mColOnTime'), className: 'monthly-cell-num' },
              { label: this.t('dades.mColEarly'), className: 'monthly-cell-num' },
              { label: this.t('dades.mColLate'), className: 'monthly-cell-num' },
              { label: this.t('dades.mColSevere'), className: 'monthly-cell-num' },
              { label: this.t('dades.peakAvgDelay'), className: 'monthly-cell-num' }
            ],
            rowsHtml: hourlyRows,
            scrollable: true
          })}

          <!-- Worst Stops (>= 50 visits) -->
          <h3 class="monthly-section-heading">${this.esc(this.t('dades.mSec4'))}</h3>
          ${this.renderAccessibleTable({
            className: 'monthly-report-table',
            caption: this.t('dades.mSec4'),
            columns: [
              { label: '#', className: 'monthly-cell-center' },
              this.t('dades.invColStop'),
              this.t('dades.viewRankingsCompact'),
              { label: this.t('dades.contrastColVisits'), className: 'monthly-cell-num' },
              { label: this.t('dades.mColOnTime'), className: 'monthly-cell-num' },
              { label: this.t('dades.mColLate'), className: 'monthly-cell-num' },
              { label: this.t('dades.mColSevere'), className: 'monthly-cell-num' },
              { label: this.t('dades.peakAvgDelay'), className: 'monthly-cell-num' }
            ],
            rowsHtml: worstRows,
            scrollable: true
          })}

          <!-- Methodology & Audit Invariants -->
          <div class="monthly-methodology-box">
            <strong class="monthly-methodology-title">${this.esc(this.t('dades.mMethTitle'))}</strong>
            <p class="monthly-methodology-text">
              ${this.esc(data.methodology)}
            </p>
          </div>
        </div>
      `;

      this.initObservatoriTableScrolls();

      // Bind controls
      document.getElementById('monthly-report-month-input')?.addEventListener('change', (e) => {
        const newMonth = e.target.value;
        if (newMonth && /^\d{4}-\d{2}$/.test(newMonth)) {
          this._currentMonthlyMonth = newMonth;
          this.updateUrl();
          this.loadMonthlyReport(newMonth);
        }
      });

      document.getElementById('btn-print-monthly-report')?.addEventListener('click', () => {
        window.print();
      });
    }
  });
})();
