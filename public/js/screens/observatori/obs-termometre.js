/**
 * Observatori Termòmetre scorecard and infographic.
 */
(() => {
  'use strict';

  Object.assign(globalThis.ObservatoriApp.prototype, {
    async loadTermometre(hours = 24, force = false) {
      const termometreContainer = document.getElementById('journalism-termometre-container');
      const contentContainer = document.getElementById('journalism-content-container');
      const incidentsContainer = document.getElementById('journalism-incidents-container');
      const searchBarWrap = document.getElementById('journalism-search-bar-wrap');

      if (searchBarWrap) searchBarWrap.style.display = 'none';
      this.renderLineFilter();
      if (contentContainer) contentContainer.style.display = 'none';
      if (incidentsContainer) incidentsContainer.style.display = 'none';
      const monthlyContainer = document.getElementById('journalism-monthly-container');
      if (monthlyContainer) monthlyContainer.style.display = 'none';
      if (termometreContainer) {
        termometreContainer.style.display = 'block';
        this.showGpsGaps(false);
      }

      const reqSeq = (this._termometreSeq = (this._termometreSeq || 0) + 1);
      this._termometreAbort?.abort();

      const cacheKey = String(hours);
      if (!force && this._termometreCache) {
        const cached = this._termometreCache.get(cacheKey);
        if (cached && (Date.now() - cached.timestamp < 45000)) {
          if (termometreContainer) termometreContainer.setAttribute('aria-busy', 'false');
          this.termometreData = cached.data;
          this._termometreHours = hours;
          const renderState = this._makeRenderState(cacheKey);
          if (!this._isSameRenderState(this._renderedTermometre, renderState)) {
            this.renderTermometreScorecard(cached.data);
            this._renderedTermometre = renderState;
          }
          return;
        }
      }

      if (termometreContainer && (!this.termometreData || force)) {
        this._renderedTermometre = null;
        termometreContainer.innerHTML = `<div style="text-align:center; padding:3rem;"><span class="loading-spinner-inline"></span> ${this.esc(this.t('dades.termLoading'))}</div>`;
      }

      this._termometreAbort = new AbortController();
      if (termometreContainer) termometreContainer.setAttribute('aria-busy', 'true');
      try {
        const rawRes = await fetch(`/api/analytics/termometre?hours=${hours}`, { signal: this._termometreAbort.signal });
        const res = await rawRes.json();
        if (reqSeq !== this._termometreSeq) return;
        if (rawRes.ok !== false && res && res.success === true && res.termometre) {
          this._setBoundedCache(this._termometreCache, cacheKey, { data: res.termometre, timestamp: Date.now() });
          this.termometreData = res.termometre;
          this._termometreHours = hours;
          this.renderTermometreScorecard(res.termometre);
          this._renderedTermometre = this._makeRenderState(cacheKey);
        } else {
          this._renderedTermometre = null;
          if (termometreContainer) {
            termometreContainer.innerHTML = `<div style="color:var(--danger); text-align:center; padding:2rem;">${this.esc(this.t('dades.termGenError'))}</div>`;
          }
        }
      } catch (err) {
        if (err?.name === 'AbortError' || reqSeq !== this._termometreSeq) return;
        this._renderedTermometre = null;
        if (termometreContainer) {
          termometreContainer.innerHTML = `<div style="color:var(--danger); text-align:center; padding:2rem;">${this.esc(this.t('dades.termConnError'))}</div>`;
        }
      } finally {
        if (reqSeq === this._termometreSeq && termometreContainer) {
          termometreContainer.setAttribute('aria-busy', 'false');
        }
      }
    },

    renderTermometreScorecard(t) {
      const container = document.getElementById('journalism-termometre-container');
      if (!container || !t) return;
      this._renderedTermometre = this._makeRenderState(String(this._termometreHours || 24));

      // An empty window is NOT a perfect score. The API sends explicit nulls and
      // noData:true; the old renderer substituted its own placeholder scorecard
      // (grade "A", L1 at 95%, "Pl. Tereses", 08:00-09:00 peak) and the share and
      // PNG exporters published those invented numbers as real measurements.
      // A payload that grades a scorecard while analysing zero trips is
      // self-contradictory, so it is treated as no-data too — that also covers a
      // report cache written before this contract existed.
      if (t.noData || t.grade === null || t.grade === undefined || (t.totalTripsAnalyzed || 0) === 0) {
        this._renderTermometreNoData(container, t);
        return;
      }

      // Two forms of the same grade colour, deliberately. gradeColorCss drives
      // the in-page badge and must follow the theme (the old hexes were 1.8-2.1:1
      // on the light surface). gradeColorSvg feeds the downloadable SVG further
      // down, which is a standalone dark-navy image where CSS custom properties
      // do not resolve — a var() there would paint as black/nothing.
      const loc = this.locale();
      const isGradeA = t.grade && t.grade.startsWith('A');
      const isGradeB = t.grade && t.grade.startsWith('B');
      const isGradeC = t.grade && t.grade.startsWith('C');
      const gradeColorCss = isGradeA ? 'var(--accent-live)' : (isGradeB ? 'var(--accent-scheduled)' : (isGradeC ? 'var(--accent-warning)' : 'var(--accent-danger)'));
      const gradeColor = isGradeA ? '#10b981' : (isGradeB ? '#38bdf8' : (isGradeC ? '#f59e0b' : '#ef4444'));
      // A missing sub-value stays missing. Each `—` below means "not measured",
      // which is different from a measured 0.
      const pct = (v) => (v === null || v === undefined ? '—' : `${this.dec(v)}%`);
      const mins = (v) => this.formatSignedDelay(v, ' min', { dec: true });
      const championPct = t.championLine && t.championLine.onTimePct !== null && t.championLine.onTimePct !== undefined
        ? `${this.dec(t.championLine.onTimePct)}%` : '—';
      const visitsFmt = (t.totalTripsAnalyzed || 0).toLocaleString(loc);

      container.innerHTML = `
        <div class="termometre-scorecard" id="termometre-card-root">
          <div class="termometre-header">
            <div>
              <span style="font-size:0.75rem; font-weight:800; color:var(--accent-scheduled); text-transform:uppercase; letter-spacing:0.5px;">${this.esc(this.t('dades.termEyebrow'))}</span>
              <h3 style="font-size:1.35rem; font-weight:800; color:var(--text-primary); margin:0.2rem 0;">${this.esc(this.t('dades.termTitle'))}</h3>
              <span style="font-size:0.78rem; color:var(--text-muted);">${this.esc(this.t('dades.termSubtitle'))}</span>
            </div>
            <div class="termometre-grade-badge" style="border-color:${gradeColorCss}; background:rgba(16,185,129,0.12);">
              <div>
                <div style="font-size:0.65rem; font-weight:800; color:var(--text-muted); text-transform:uppercase;">${this.esc(this.t('dades.termGradeLabel'))}</div>
                <div class="termometre-grade-letter" style="color:${gradeColorCss};">${this.esc(t.grade)}</div>
              </div>
            </div>
          </div>

          <div class="termometre-metrics-grid">
            <div class="termometre-metric-tile" style="border-left:3px solid var(--accent-live);">
              <span class="termometre-metric-label">${this.esc(this.t('dades.termChampLabel'))}</span>
              <span class="termometre-metric-val" style="color:var(--accent-live);">
                ${t.championLine ? this.esc(t.championLine.code) : '—'} (${championPct} ${this.esc(this.t('dades.termPunctualWord'))})
              </span>
              <span style="font-size:0.72rem; color:var(--text-muted);">${this.esc(this.t('dades.termAvgDelayLabel', { val: t.championLine ? mins(t.championLine.avgDelay) : '—' }))}</span>
            </div>

            <div class="termometre-metric-tile" style="border-left:3px solid var(--accent-danger);">
              <span class="termometre-metric-label">${this.esc(this.t('dades.termWorstLabel'))}</span>
              <span class="termometre-metric-val" style="color:var(--accent-danger); font-size:1rem;">
                ${t.worstBottleneck ? this.esc(t.worstBottleneck.stopName) : '—'}
              </span>
              <span style="font-size:0.72rem; color:var(--text-muted);">${t.worstBottleneck ? this.esc(t.worstBottleneck.lineCode || '') : ''} • ${this.esc(this.t('dades.termAvgDelaySuffix', { val: t.worstBottleneck ? mins(t.worstBottleneck.avgDelay) : '—' }))}</span>
            </div>

            <div class="termometre-metric-tile" style="border-left:3px solid var(--accent-warning);">
              <span class="termometre-metric-label">${this.esc(this.t('dades.termPeakLabel'))}</span>
              <span class="termometre-metric-val" style="color:var(--accent-warning);">
                ${t.peakHour ? this.esc(t.peakHour) : '—'}
              </span>
              <span style="font-size:0.72rem; color:var(--text-muted);">${this.esc(this.t('dades.termPeakNetSuffix', { val: t.peakHour ? mins(t.peakHourDelay) : '—' }))}</span>
            </div>

            <div class="termometre-metric-tile" style="border-left:3px solid var(--accent-scheduled);">
              <span class="termometre-metric-label">${this.esc(this.t('dades.termGlobalLabel'))}</span>
              <span class="termometre-metric-val" style="color:var(--accent-scheduled);">
                ${pct(t.punctualityPct)}
              </span>
              <span style="font-size:0.72rem; color:var(--text-muted);">${this.esc(this.t('dades.termVisitsLabel', { n: visitsFmt }))}</span>
            </div>
          </div>

          <div class="termometre-actions-row">
            <div style="font-size:0.75rem; color:var(--text-muted);">
              ${this.esc(this.t('dades.termLastHours', { h: t.timeframeHours || 24 }))}
            </div>
            <div style="display:flex; gap:0.5rem; flex-wrap:wrap;">
              <button type="button" class="btn-primary btn-termometre-action" id="btn-termometre-share">
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="9" y="9" width="13" height="13" rx="2" ry="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
                <span>${this.esc(this.t('dades.termShareBtn'))}</span>
              </button>
              <button type="button" class="btn-secondary btn-termometre-action" id="btn-termometre-download">
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><line x1="12" y1="15" x2="12" y2="3"/></svg>
                <span>${this.esc(this.t('dades.termDownloadBtn'))}</span>
              </button>
            </div>
          </div>
        </div>
      `;

      document.getElementById('btn-termometre-share')?.addEventListener('click', (e) => {
        e.preventDefault();
        const shareText = this.t('dades.termShareText', {
          h: t.timeframeHours || 24,
          grade: t.grade,
          pct: pct(t.punctualityPct),
          champ: t.championLine ? t.championLine.code : '—',
          champPct: championPct,
          worst: t.worstBottleneck ? t.worstBottleneck.stopName : '—',
          worstDelay: t.worstBottleneck ? mins(t.worstBottleneck.avgDelay) : '—',
          peak: t.peakHour || '—',
          visits: visitsFmt
        });

        const shareBtn = e.currentTarget;
        const showCopied = () => {
          const span = shareBtn?.querySelector('span');
          if (!span) return;
          const orig = span.textContent;
          span.textContent = '✓';
          setTimeout(() => { span.textContent = orig; }, 1800);
        };
        if (navigator.clipboard?.writeText) {
          navigator.clipboard.writeText(shareText).then(showCopied).catch(() => {
            prompt(this.t('dades.termSharePrompt'), shareText);
          });
        } else {
          prompt(this.t('dades.termSharePrompt'), shareText);
        }
      });

      document.getElementById('btn-termometre-download')?.addEventListener('click', (e) => {
        e.preventDefault();
        const svg = `
  <svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 800 420" width="800" height="420" style="background:#0f172a; font-family:sans-serif;">
    <rect width="800" height="420" fill="#0f172a" rx="16"/>
    <text x="40" y="50" fill="#38bdf8" font-size="14" font-weight="bold" letter-spacing="1">${this.esc(this.t('dades.termSvgEyebrow'))}</text>
    <text x="40" y="85" fill="#ffffff" font-size="26" font-weight="bold">${this.esc(this.t('dades.termSvgTitle'))}</text>
    <text x="40" y="110" fill="#94a3b8" font-size="13">${this.esc(this.t('dades.termSvgSub', { h: t.timeframeHours || 24 }))}</text>

    <rect x="660" y="35" width="95" height="75" rx="10" fill="#1e293b" stroke="${gradeColor}" stroke-width="2"/>
    <text x="707" y="58" fill="#94a3b8" font-size="11" text-anchor="middle" font-weight="bold">${this.esc(this.t('dades.termSvgGrade'))}</text>
    <text x="707" y="96" fill="${gradeColor}" font-size="34" text-anchor="middle" font-weight="bold">${this.esc(t.grade)}</text>

    <rect x="40" y="140" width="345" height="100" rx="10" fill="#1e293b" stroke="#10b981" stroke-width="1.5"/>
    <text x="60" y="170" fill="#10b981" font-size="13" font-weight="bold">${this.esc(this.t('dades.termSvgChamp'))}</text>
    <text x="60" y="202" fill="#ffffff" font-size="20" font-weight="bold">${t.championLine ? this.esc(t.championLine.code) : '—'} (${championPct} ${this.esc(this.t('dades.termPunctualWord'))})</text>
    <text x="60" y="225" fill="#94a3b8" font-size="12">${this.esc(this.t('dades.termAvgDelayLabel', { val: t.championLine ? mins(t.championLine.avgDelay) : '—' }))}</text>

    <rect x="415" y="140" width="345" height="100" rx="10" fill="#1e293b" stroke="#ef4444" stroke-width="1.5"/>
    <text x="435" y="170" fill="#ef4444" font-size="13" font-weight="bold">${this.esc(this.t('dades.termSvgWorst'))}</text>
    <text x="435" y="202" fill="#ffffff" font-size="18" font-weight="bold">${t.worstBottleneck ? this.esc(t.worstBottleneck.stopName) : '—'}</text>
    <text x="435" y="225" fill="#94a3b8" font-size="12">${t.worstBottleneck ? this.esc(t.worstBottleneck.lineCode || '') : ''} • ${this.esc(this.t('dades.termAvgDelaySuffix', { val: t.worstBottleneck ? mins(t.worstBottleneck.avgDelay) : '—' }))}</text>

    <rect x="40" y="260" width="345" height="100" rx="10" fill="#1e293b" stroke="#f59e0b" stroke-width="1.5"/>
    <text x="60" y="290" fill="#f59e0b" font-size="13" font-weight="bold">${this.esc(this.t('dades.termSvgPeak'))}</text>
    <text x="60" y="322" fill="#ffffff" font-size="20" font-weight="bold">${t.peakHour ? this.esc(t.peakHour) : '—'}</text>
    <text x="60" y="345" fill="#94a3b8" font-size="12">${this.esc(this.t('dades.termPeakNetSuffix', { val: t.peakHour ? mins(t.peakHourDelay) : '—' }))}</text>

    <rect x="415" y="260" width="345" height="100" rx="10" fill="#1e293b" stroke="#38bdf8" stroke-width="1.5"/>
    <text x="435" y="290" fill="#38bdf8" font-size="13" font-weight="bold">${this.esc(this.t('dades.termSvgGlobal'))}</text>
    <text x="435" y="322" fill="#ffffff" font-size="20" font-weight="bold">${pct(t.punctualityPct)} (${this.esc(this.t('dades.termSvgSamples', { n: visitsFmt }))})</text>
    <text x="435" y="345" fill="#94a3b8" font-size="12">${this.esc(this.t('dades.termSvgNetAvg', { val: mins(t.networkAvgDelay) }))}</text>

    <text x="40" y="395" fill="#64748b" font-size="12">${this.esc(this.t('dades.termSvgFooter'))}</text>
  </svg>`;
        const blob = new Blob([svg], { type: 'image/svg+xml' });
        const url = URL.createObjectURL(blob);
        const a = document.createElement('a');
        a.href = url;
        a.download = `termometre-bus-mataro-${t.timeframeHours || 24}h.svg`;
        a.click();
        URL.revokeObjectURL(url);
      });
    },

    /**
     * Honest empty state: no grade, no invented champion line, no invented
     * bottleneck, no invented peak hour, and the share/PNG buttons are withheld
     * because there is nothing true to export.
     */
    _renderTermometreNoData(container, t) {
      const hours = (t && t.timeframeHours) || 24;
      container.innerHTML = `
        <div class="termometre-scorecard" id="termometre-card-root">
          <div class="termometre-header">
            <div>
              <span style="font-size:0.75rem; font-weight:800; color:var(--accent-scheduled); text-transform:uppercase; letter-spacing:0.5px;">${this.esc(this.t('dades.termEyebrow'))}</span>
              <h3 style="font-size:1.35rem; font-weight:800; color:var(--text-primary); margin:0.2rem 0;">${this.esc(this.t('dades.termTitle'))}</h3>
              <span style="font-size:0.78rem; color:var(--text-muted);">${this.esc(this.t('dades.termLastHours', { h: hours }))}</span>
            </div>
            <div class="termometre-grade-badge" style="border-color:var(--border-subtle); background:rgba(148,163,184,0.08);">
              <div>
                <div style="font-size:0.65rem; font-weight:800; color:var(--text-muted); text-transform:uppercase;">${this.esc(this.t('dades.termGradeLabel'))}</div>
                <div class="termometre-grade-letter" style="color:var(--text-muted);">—</div>
              </div>
            </div>
          </div>

          <div style="margin:1.25rem 0; padding:1rem 1.1rem; background:rgba(251,191,36,0.07); border:1px solid rgba(251,191,36,0.25); border-radius:10px; font-size:0.82rem; line-height:1.5; color:var(--text-secondary);">
            <strong style="color:var(--accent-warning);">${this.esc(this.t('dades.termNoDataTitle'))}</strong>
            ${this.esc(this.t('dades.termNoDataText'))}
          </div>

          <div class="termometre-metrics-grid">
            <div class="termometre-metric-tile" style="border-left:3px solid var(--border-subtle);">
              <span class="termometre-metric-label">${this.esc(this.t('dades.termChampLabel'))}</span>
              <span class="termometre-metric-val" style="color:var(--text-muted);">—</span>
              <span style="font-size:0.72rem; color:var(--text-muted);">${this.esc(this.t('dades.termNoSamples'))}</span>
            </div>
            <div class="termometre-metric-tile" style="border-left:3px solid var(--border-subtle);">
              <span class="termometre-metric-label">${this.esc(this.t('dades.termWorstLabel'))}</span>
              <span class="termometre-metric-val" style="color:var(--text-muted); font-size:1rem;">—</span>
              <span style="font-size:0.72rem; color:var(--text-muted);">${this.esc(this.t('dades.termNoSamples'))}</span>
            </div>
            <div class="termometre-metric-tile" style="border-left:3px solid var(--border-subtle);">
              <span class="termometre-metric-label">${this.esc(this.t('dades.termPeakLabel'))}</span>
              <span class="termometre-metric-val" style="color:var(--text-muted);">—</span>
              <span style="font-size:0.72rem; color:var(--text-muted);">${this.esc(this.t('dades.termNoSamples'))}</span>
            </div>
            <div class="termometre-metric-tile" style="border-left:3px solid var(--border-subtle);">
              <span class="termometre-metric-label">${this.esc(this.t('dades.termGlobalLabel'))}</span>
              <span class="termometre-metric-val" style="color:var(--text-muted);">—</span>
              <span style="font-size:0.72rem; color:var(--text-muted);">${this.esc(this.t('dades.termZeroVisits'))}</span>
            </div>
          </div>
        </div>
      `;
    }
  });
})();
