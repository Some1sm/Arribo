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
      if (this._monthlyTimeout) {
        clearTimeout(this._monthlyTimeout);
        this._monthlyTimeout = null;
      }
      this._monthlyAbort?.abort();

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
        monthlyContainer.innerHTML = `<div style="text-align:center; padding:3rem; color:var(--text-muted);"><span class="loading-spinner-inline"></span> ${this.esc(this.t('dades.mLoading'))}</div>`;
      }

      const controller = new AbortController();
      this._monthlyAbort = controller;
      const timeoutMs = Number.isFinite(this._monthlyTimeoutMs) && this._monthlyTimeoutMs > 0
        ? this._monthlyTimeoutMs
        : 15000;
      let timedOut = false;
      this._monthlyTimeout = setTimeout(() => {
        timedOut = true;
        controller.abort();
      }, timeoutMs);
      if (monthlyContainer) monthlyContainer.setAttribute('aria-busy', 'true');
      try {
        const url = qMonth ? `/api/analytics/report/monthly?month=${encodeURIComponent(qMonth)}` : '/api/analytics/report/monthly';
        const rawRes = await fetch(url, { signal: controller.signal });
        let res = null;
        try {
          res = await rawRes.json();
        } catch {
          res = null;
        }
        if (reqSeq !== this._monthlySeq) return;
        if (rawRes.ok !== false && res && res.success === true && !res.error) {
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
            const errDetail = res?.error || (rawRes && rawRes.ok === false ? `HTTP ${rawRes.status}` : this.t('dades.mUnavailable'));
            this.renderMonthlyErrorState(monthlyContainer, this.t('dades.mLoadError', { err: errDetail }), qMonth);
          }
        }
      } catch (e) {
        if (reqSeq !== this._monthlySeq) return;
        if (e?.name === 'AbortError' && !timedOut) return;
        this._renderedMonthly = null;
        if (monthlyContainer) {
          const msg = timedOut
            ? this.t('dades.mTimeoutError')
            : this.t('dades.mConnError', { err: e?.message || this.t('dades.mUnavailable') });
          this.renderMonthlyErrorState(monthlyContainer, msg, qMonth);
        }
      } finally {
        if (this._monthlyAbort === controller) {
          if (this._monthlyTimeout) {
            clearTimeout(this._monthlyTimeout);
            this._monthlyTimeout = null;
          }
          this._monthlyAbort = null;
        }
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
            <td style="text-align:right;">${l.visitCount.toLocaleString(loc)}</td>
            <td style="text-align:right; font-weight:bold; color:var(--color-on-time, #2e7d32);">${l.onTimePct}%</td>
            <td style="text-align:right; color:var(--color-early, #1976d2);">${l.earlyPct}%</td>
            <td style="text-align:right; color:var(--color-late, #f57c00);">${l.latePct}%</td>
            <td style="text-align:right; color:var(--color-severe, #d32f2f);">${l.severeLatePct}%</td>
            <td style="text-align:right;">${l.avgDelayMins > 0 ? '+' : ''}${l.avgDelayMins} m</td>
            <td style="text-align:right;">${l.maxDelayMins} m</td>
          </tr>
        `;
      }).join('');

      const hourlyRows = hourly.map(h => {
        return `
          <tr>
            <td><strong>${this.esc(h.hourLabel)}</strong></td>
            <td style="text-align:right;">${h.visitCount.toLocaleString(loc)}</td>
            <td style="text-align:right; font-weight:bold; color:var(--color-on-time, #2e7d32);">${h.onTimePct}%</td>
            <td style="text-align:right; color:var(--color-early, #1976d2);">${h.earlyPct}%</td>
            <td style="text-align:right; color:var(--color-late, #f57c00);">${h.latePct}%</td>
            <td style="text-align:right; color:var(--color-severe, #d32f2f);">${h.severeLatePct}%</td>
            <td style="text-align:right;">${h.avgDelayMins > 0 ? '+' : ''}${h.avgDelayMins} m</td>
          </tr>
        `;
      }).join('');

      const worstRows = worst.length > 0 ? worst.map((w, idx) => {
        return `
          <tr>
            <td style="text-align:center;">${idx + 1}</td>
            <td><strong>${this.esc(w.stopName)}</strong></td>
            <td><span style="font-size:0.8rem; color:var(--text-secondary);">${this.esc(w.linesServed || '')}</span></td>
            <td style="text-align:right;">${w.visitCount.toLocaleString(loc)}</td>
            <td style="text-align:right; font-weight:bold; color:var(--color-on-time, #2e7d32);">${w.onTimePct}%</td>
            <td style="text-align:right; color:var(--color-late, #f57c00);">${w.latePct}%</td>
            <td style="text-align:right; color:var(--color-severe, #d32f2f);">${w.severeLatePct}%</td>
            <td style="text-align:right; font-weight:bold; color:var(--color-severe, #d32f2f);">${w.avgDelayMins > 0 ? '+' : ''}${w.avgDelayMins} m</td>
          </tr>
        `;
      }).join('') : `<tr><td colspan="8" style="text-align:center; padding:1rem; color:var(--text-muted); font-style:italic;">${this.esc(this.t('dades.mWorstEmpty'))}</td></tr>`;

      monthlyContainer.innerHTML = `
        <div class="monthly-report-wrapper">
          <div class="monthly-report-header">
            <div class="monthly-report-title">
              <div style="font-size:0.75rem; text-transform:uppercase; letter-spacing:0.05em; color:var(--brand-primary); font-weight:700; margin-bottom:0.25rem;">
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
              <label for="monthly-report-month-input" class="monthly-controls-label" style="font-size:0.8rem; color:var(--text-secondary);">${this.esc(this.t('dades.mSelectMonth'))}</label>
              <input type="month" id="monthly-report-month-input" class="monthly-report-month-input" value="${this.esc(data.month)}">
              <button type="button" class="btn-print-report" id="btn-print-monthly-report" title="${this.esc(this.t('dades.mPrintTip'))}">
                <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="6 9 6 2 18 2 18 9"></polyline><path d="M6 18H4a2 2 0 0 1-2-2v-5a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2v5a2 2 0 0 1-2 2h-2"></path><rect x="6" y="14" width="12" height="8"></rect></svg>
                <span>${this.esc(this.t('dades.mPrintBtn'))}</span>
              </button>
            </div>
          </div>

          <!-- Global KPIs -->
          <h3 style="margin:1rem 0 0.5rem 0; font-size:0.95rem; color:var(--text-primary);">${this.esc(this.t('dades.mSec1'))}</h3>
          <div class="monthly-kpi-grid">
            <div class="monthly-kpi-card">
              <div class="kpi-val">${(s.totalVisits || 0).toLocaleString(loc)}</div>
              <div class="kpi-lbl">${this.esc(this.t(s.basis === 'delay_logs' ? 'dades.mKpiSamplesFallback' : 'dades.mKpiVisits'))}</div>
            </div>
            <div class="monthly-kpi-card">
              <div class="kpi-val" style="color:var(--color-on-time, #2e7d32);">${s.onTimePct ?? '--'}%</div>
              <div class="kpi-lbl">${this.esc(this.t('dades.mKpiPunctuality'))}</div>
            </div>
            <div class="monthly-kpi-card">
              <div class="kpi-val" style="color:var(--color-early, #1976d2);">${s.earlyPct ?? '--'}%</div>
              <div class="kpi-lbl">${this.esc(this.t('dades.mKpiEarly'))}</div>
            </div>
            <div class="monthly-kpi-card">
              <div class="kpi-val" style="color:var(--color-late, #f57c00);">${s.latePct ?? '--'}%</div>
              <div class="kpi-lbl">${this.esc(this.t('dades.mKpiLate'))}</div>
            </div>
            <div class="monthly-kpi-card">
              <div class="kpi-val" style="color:var(--color-severe, #d32f2f);">${s.severeLatePct ?? '--'}%</div>
              <div class="kpi-lbl">${this.esc(this.t('dades.mKpiSevere'))}</div>
            </div>
            <div class="monthly-kpi-card">
              <div class="kpi-val">${cov.coveragePct ?? '--'}%</div>
              <div class="kpi-lbl">${this.esc(this.t('dades.mKpiCoverage', { active: cov.activeFeedHours || 0, sched: cov.scheduledServiceHours || 0 }))}</div>
            </div>
          </div>

          <!-- Per Line Breakdown -->
          <h3 style="margin:1.5rem 0 0.5rem 0; font-size:0.95rem; color:var(--text-primary);">${this.esc(this.t('dades.mSec2'))}</h3>
          ${this.renderAccessibleTable({
            className: 'monthly-report-table',
            caption: this.t('dades.mSec2'),
            columns: [
              this.t('dades.contrastColLine'),
              { label: this.t('dades.contrastColVisits'), style: 'text-align:right;' },
              { label: this.t('dades.mColOnTime'), style: 'text-align:right;' },
              { label: this.t('dades.mColEarly'), style: 'text-align:right;' },
              { label: this.t('dades.mColLate'), style: 'text-align:right;' },
              { label: this.t('dades.mColSevere'), style: 'text-align:right;' },
              { label: this.t('dades.peakAvgDelay'), style: 'text-align:right;' },
              { label: this.t('dades.colMaxDelay'), style: 'text-align:right;' }
            ],
            rowsHtml: linesRows,
            scrollable: true
          })}

          <!-- Per Hour Breakdown -->
          <h3 style="margin:1.5rem 0 0.5rem 0; font-size:0.95rem; color:var(--text-primary);">${this.esc(this.t('dades.mSec3'))}</h3>
          ${this.renderAccessibleTable({
            className: 'monthly-report-table',
            caption: this.t('dades.mSec3'),
            columns: [
              this.t('dades.modalHourRange'),
              { label: this.t('dades.contrastColVisits'), style: 'text-align:right;' },
              { label: this.t('dades.mColOnTime'), style: 'text-align:right;' },
              { label: this.t('dades.mColEarly'), style: 'text-align:right;' },
              { label: this.t('dades.mColLate'), style: 'text-align:right;' },
              { label: this.t('dades.mColSevere'), style: 'text-align:right;' },
              { label: this.t('dades.peakAvgDelay'), style: 'text-align:right;' }
            ],
            rowsHtml: hourlyRows,
            scrollable: true
          })}

          <!-- Worst Stops (>= 50 visits) -->
          <h3 style="margin:1.5rem 0 0.5rem 0; font-size:0.95rem; color:var(--text-primary);">${this.esc(this.t('dades.mSec4'))}</h3>
          ${this.renderAccessibleTable({
            className: 'monthly-report-table',
            caption: this.t('dades.mSec4'),
            columns: [
              { label: '#', style: 'text-align:center;' },
              this.t('dades.invColStop'),
              this.t('dades.viewRankingsCompact'),
              { label: this.t('dades.contrastColVisits'), style: 'text-align:right;' },
              { label: this.t('dades.mColOnTime'), style: 'text-align:right;' },
              { label: this.t('dades.mColLate'), style: 'text-align:right;' },
              { label: this.t('dades.mColSevere'), style: 'text-align:right;' },
              { label: this.t('dades.peakAvgDelay'), style: 'text-align:right;' }
            ],
            rowsHtml: worstRows,
            scrollable: true
          })}

          <!-- Methodology & Audit Invariants -->
          <div class="monthly-methodology-box">
            <strong style="display:block; margin-bottom:0.35rem; color:var(--text-primary);">${this.esc(this.t('dades.mMethTitle'))}</strong>
            <p style="margin:0; line-height:1.5; color:var(--text-secondary); font-size:0.82rem;">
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
