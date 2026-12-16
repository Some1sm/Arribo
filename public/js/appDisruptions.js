// Arribo! — Service disruptions & alerts modal (lazy-loaded)
(function () {
  'use strict';
  if (typeof TransitApp === 'undefined') return;

  Object.assign(TransitApp.prototype, {
  _disruptionsModuleLoaded: true,

  async openDisruptionsModal(filterQuery = '') {
    const backdrop = document.getElementById('disruptions-modal-backdrop');
    const container = document.getElementById('disruptions-list-container');
    const searchInput = document.getElementById('disruptions-search-input');
    if (!backdrop || !container) return;

    this._openModalBackdrop(backdrop, searchInput);
    if (searchInput && filterQuery) {
      searchInput.value = filterQuery;
    }

    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const reqId = (this._disruptionsReq = (this._disruptionsReq || 0) + 1);
    this._disruptionsAbort?.abort();
    this._disruptionsAbort = new AbortController();
    try {
      container.innerHTML = `<div style="text-align:center; padding:2rem; color:var(--text-muted);">${this.esc(t('app.disruptionsLoading'))}</div>`;
      const res = await fetch('/api/disruptions', { signal: this._disruptionsAbort.signal }).then(r => r.json());
      if (reqId !== this._disruptionsReq) return;
      const mataroDisruptions = (res.disruptions || []).filter(d => this.isDisruptionActive(d));
      const railAlerts = (this.activeLineId && Array.isArray(this.activeLineData?.railAlerts))
        ? this.activeLineData.railAlerts.map(a => ({
            title: a.header || a.title || '',
            description: a.description || '',
            affectedLines: Array.isArray(a.lines) && a.lines.length ? a.lines.join(', ') : (this.activeLineData?.code || ''),
            affectedCities: this.activeLineData?.agency || '',
            url: a.url || '',
            active: true
          }))
        : [];
      const disruptions = railAlerts.length > 0 ? [...railAlerts, ...mataroDisruptions] : mataroDisruptions;
      this._lastDisruptions = disruptions;

      this.renderDisruptionsList(disruptions, searchInput ? searchInput.value : '');

      if (searchInput) {
        searchInput.oninput = (e) => {
          this.renderDisruptionsList(disruptions, e.target.value);
        };
      }
    } catch(err) {
      if (err?.name === 'AbortError' || reqId !== this._disruptionsReq) return;
      container.innerHTML = `<div style="text-align:center; padding:2rem; color:var(--text-muted);">${this.esc(t('app.disruptionsError', { err: err.message }))}</div>`;
    }
  },

  renderDisruptionsList(disruptions, query = '') {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const container = document.getElementById('disruptions-list-container');
    if (!container) return;

    const q = (query || '').toLowerCase().trim();
    const filtered = disruptions.filter(d => {
      if (!this.isDisruptionActive(d)) return false;
      if (!q) return true;
      return (d.title || '').toLowerCase().includes(q) ||
             (d.affectedLines || '').toLowerCase().includes(q) ||
             (d.affectedCities || '').toLowerCase().includes(q) ||
             (d.description || '').toLowerCase().includes(q);
    });

    if (filtered.length === 0) {
      container.innerHTML = `<div style="text-align:center; padding:2rem; color:var(--text-muted);">${this.esc(t('app.disruptionsEmpty'))}</div>`;
      return;
    }

    container.innerHTML = filtered.map(d => `
      <div class="disruption-item-card">
        <div class="disruption-header-row">
          <span class="disruption-title">⚠️ ${this.esc(this.decodeHtml(d.title))}</span>
          ${d.affectedCities ? `<span class="disruption-tag">📍 ${this.esc(this.decodeHtml(d.affectedCities.trim()))}</span>` : ''}
        </div>
        ${d.affectedLines ? `<div class="disruption-lines-badge">${CANONICAL_BUS_ICON_SVG} ${this.esc(this.decodeHtml(d.affectedLines))}</div>` : ''}
        ${d.affectedStops ? `<div style="font-size:0.75rem; color:var(--text-muted); margin-bottom:0.4rem;">🚏 ${this.esc(this.decodeHtml(d.affectedStops))}</div>` : ''}
        <div class="disruption-body-text">${this.esc(this.decodeHtml(d.description))}</div>
      </div>
    `).join('');
  },

  // ==========================================
  // 1.5 JOURNALISM & HISTORICAL DELAY ANALYTICS
  // ==========================================

  openJournalismModal(hours = 24, initialFilter = null, agencyId = null) {
    const params = new URLSearchParams();
    if (hours && Number(hours) !== 24) params.set('h', String(hours));
    if (agencyId && agencyId !== 'mataro') {
      params.set('xarxa', String(agencyId));
    }
    if (initialFilter) params.set('q', String(initialFilter));
    const qs = params.toString() ? '?' + params.toString() : '';
    window.location.href = `/dades${qs}`;
  },


  setupDisruptionsModal() {
    const backdrop = document.getElementById('disruptions-modal-backdrop');
    const closeBtn = document.getElementById('disruptions-modal-close-btn');

    closeBtn?.addEventListener('click', () => {
      this._closeModalBackdrop(backdrop);
    });

    backdrop?.addEventListener('click', (e) => {
      if (e.target === backdrop) {
        this._closeModalBackdrop(backdrop);
      }
    });
  }

  });
})();
