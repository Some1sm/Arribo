/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
  syncLandingLineFavButtons() {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    for (const btn of document.querySelectorAll('#landing-lines-container .btn-line-card-fav[data-fav-line-id]')) {
      const id = btn.getAttribute('data-fav-line-id');
      const isFav = this.isFavoriteLine(id);
      const label = t(isFav ? 'line.favRemoveTitle' : 'line.favAddTitle');
      btn.classList.toggle('is-favorite', isFav);
      btn.setAttribute('aria-pressed', String(isFav));
      btn.setAttribute('title', label);
      btn.setAttribute('aria-label', label);
      btn.textContent = isFav ? '★' : '☆';
    }
  },

  updateActiveLineFavButton() {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const btn = document.getElementById('btn-active-line-fav');
    const icon = document.getElementById('active-line-star-icon');
    const label = document.getElementById('active-line-star-label');
    if (!btn) return;
    const isFav = this.isFavoriteLine(this.activeLineId);
    const tip = t(isFav ? 'line.favRemoveTitle' : 'line.favAddTitle');
    btn.classList.toggle('is-favorite', isFav);
    btn.setAttribute('aria-pressed', String(isFav));
    btn.setAttribute('title', tip);
    btn.setAttribute('aria-label', tip);
    if (icon) icon.textContent = isFav ? '★' : '☆';
    if (label) label.textContent = t('fav.label');
  },

  renderLandingFavoriteLines() {
    const section = document.getElementById('landing-favorite-lines-section');
    const grid = document.getElementById('landing-favorite-lines-grid');
    const badge = document.getElementById('fav-lines-count-badge');
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    if (!section || !grid) return;

    if (!this.favoriteLines || this.favoriteLines.length === 0) {
      section.hidden = true;
      grid.innerHTML = '';
      if (badge) badge.textContent = t('landing.favLinesCountZero');
      return;
    }

    section.hidden = false;
    if (badge) {
      badge.textContent = t(this.favoriteLines.length === 1 ? 'landing.linesOne' : 'landing.linesMany', { n: this.favoriteLines.length });
    }

    grid.innerHTML = this.favoriteLines.map(fav => {
      const liveMeta = this.catalogLine?.(fav.id) || this.railCatalogLine?.(fav.id) || fav;
      const openId = liveMeta.lineRef || fav.id;
      const code = liveMeta.code || fav.code || fav.id;
      const name = liveMeta.name || fav.name || code;
      const agency = liveMeta.agency || fav.agency || '';
      const sub = liveMeta.mode || (liveMeta.directions ? t('common.directions', { n: liveMeta.directions.length }) : '');
      return `
        <div class="landing-line-card landing-fav-line-card" data-line-id="${this.esc(openId)}">
          <button type="button" class="landing-line-card-main" data-line-id="${this.esc(openId)}" title="${this.esc(t('landing.followLine', { code }))}">
            <span class="landing-line-badge"${this.lineAttr(liveMeta)}>${this.esc(code)}</span>
            <span class="landing-line-info">
              <span class="landing-line-title">${this.esc(name)}</span>
              <span class="landing-line-operator">
                ${agency ? `<span>${this.esc(agency)}</span>` : ''}
                ${agency && sub ? '<span>•</span>' : ''}
                ${sub ? `<span>${this.esc(sub)}</span>` : ''}
              </span>
            </span>
          </button>
          <button type="button" class="btn-fav-remove btn-fav-line-remove" data-fav-line-id="${this.esc(fav.id)}" title="${this.esc(t('landing.favRemove'))}" aria-label="${this.esc(t('landing.favRemove'))}">&times;</button>
          <span class="landing-line-arrow" aria-hidden="true">
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6"/></svg>
          </span>
        </div>
      `;
    }).join('');
  },

  renderLandingFavorites({ reuseCache = false, fetchMissing = false } = {}) {
    const section = document.getElementById('landing-favorites-section');
    const grid = document.getElementById('landing-favorites-grid');
    const badge = document.getElementById('fav-stops-count-badge');
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    if (!section || !grid) return;

    if (!this.favoriteStops || this.favoriteStops.length === 0) {
      if (this._favArrivalsCache) this._favArrivalsCache.clear();
      this.cancelFavArrivalBatchRequests();
      if (this._favArrivalReqs) {
        for (const req of this._favArrivalReqs.values()) req.cancel();
        this._favArrivalReqs.clear();
      }
      if (this._favArrivalSeqs) this._favArrivalSeqs.clear();
      section.style.display = 'none';
      return;
    }

    const activeFavIds = new Set(this.favoriteStops.map(s => String(s.id)));
    if (this._favArrivalsCache) {
      for (const cachedId of this._favArrivalsCache.keys()) {
        if (!activeFavIds.has(cachedId)) this._favArrivalsCache.delete(cachedId);
      }
    }
    if (this._favArrivalReqs) {
      for (const [stopKey, req] of this._favArrivalReqs.entries()) {
        if (!activeFavIds.has(stopKey)) {
          req.cancel();
          this._favArrivalReqs.delete(stopKey);
          this._favArrivalSeqs?.delete(stopKey);
        }
      }
    }

    section.style.display = 'block';
    if (badge) badge.textContent = t(this.favoriteStops.length === 1 ? 'landing.stopsOne' : 'landing.stopsMany', { n: this.favoriteStops.length });

    grid.innerHTML = this.favoriteStops.map(stop => {
      const linePills = (stop.lines && stop.lines.length > 0)
        ? stop.lines.map(l => {
          const rawId = String((typeof l === 'object' && l !== null) ? (l.id || l.code || '') : (l ?? ''));
          const meta = this.catalogLine?.(rawId) || this.railCatalogLine?.(rawId) || (typeof l === 'object' ? l : null);
          const rawCode = (meta?.code || (typeof l === 'object' ? l?.code : '') || rawId);
          const displayCode = String(rawCode).includes(':') ? String(rawCode).split(':').pop() : String(rawCode);
          return `<span class="line-badge landing-fav-line-badge"${this.lineAttr(meta || { id: rawId })}>${this.esc(displayCode)}</span>`;
        }).join('')
        : '<span class="line-badge landing-fav-line-badge">L1..L8</span>';

      return `
        <div class="landing-fav-card" data-stop-id="${this.esc(stop.id)}" data-stop-name="${this.esc(stop.name)}">
          <div class="landing-fav-card-header">
            <button type="button" class="landing-fav-card-main" data-stop-id="${this.esc(stop.id)}" data-stop-name="${this.esc(stop.name)}">
              <span class="landing-fav-title">${this.esc(stop.name)}</span>
              <span class="landing-fav-code">${this.esc(t('landing.favCode', { code: stop.code || stop.id }))}</span>
            </button>
            <button type="button" class="btn-fav-remove" data-stop-id="${this.esc(stop.id)}" title="${this.esc(t('landing.favRemove'))}" aria-label="${this.esc(t('landing.favRemove'))}">&times;</button>
          </div>
          <div class="landing-fav-lines">${linePills}</div>
          <div class="landing-fav-arrivals" id="fav-arrivals-${this.esc(stop.id)}">
            <div style="font-size:0.75rem; color:var(--text-muted); display:flex; align-items:center; gap:4px;">
              <span class="loading-spinner-inline" style="width:10px;height:10px;border-width:1.5px;"></span> ${this.esc(t('landing.favLoading'))}
            </div>
          </div>
        </div>
      `;
    }).join('');

    if (reuseCache) {
      const missingIds = [];
      for (const stop of this.favoriteStops) {
        const stopId = String(stop.id);
        const cached = this._favArrivalsCache?.get(stopId);
        if (cached) {
          this.renderFavArrivals(stop.id, cached);
        } else {
          missingIds.push(stopId);
        }
      }
      if (fetchMissing && missingIds.length > 0) {
        this.fetchAndRenderFavArrivalsBatch(missingIds);
      } else if (missingIds.length === 0) {
        this.cancelFavArrivalBatchRequests();
      }
    } else {
      this.fetchAndRenderFavArrivalsBatch(this.favoriteStops.map(stop => stop.id));
    }
  },

  renderFavArrivals(stopId, cached) {
    const t = (k, v) => (window.ArriboI18n ? window.ArriboI18n.t(k, v) : k);
    const el = document.getElementById(`fav-arrivals-${stopId}`);
    if (!el || !cached) return;

    if (cached.status === 'error') {
      el.innerHTML = `<div style="font-size:0.75rem; color:var(--text-muted);">${this.esc(t('fav.fallback'))}</div>`;
      return;
    }

    const deps = cached.departures || [];
    if (deps.length === 0) {
      el.innerHTML = `<div style="font-size:0.75rem; color:var(--text-muted);">${this.esc(t('fav.none'))}</div>`;
      return;
    }

    const topDeps = deps.slice(0, 2);
    el.innerHTML = topDeps.map(d => {
      const lineCode = d.lineId ? `L${String(d.lineId).replace(/^L/i, '')}` : 'Bus';
      const lineObj = this.availableLines?.find(l => String(l.id) === String(d.lineId) || String(l.code) === lineCode);
      const lineColor = lineObj?.color || d.lineColor || '#0ea5e9';
      const lineTextColor = lineObj?.textColor || d.lineTextColor || d.textColor || null;
      const contrastColor = window.TransitUtils?.contrastInk
        ? window.TransitUtils.contrastInk(lineColor, lineTextColor)
        : this.getContrastColor(lineColor, lineTextColor);

      const minsAway = d.minutesAway !== undefined && d.minutesAway !== null ? d.minutesAway : null;
      const minsText = minsAway !== null
        ? (minsAway <= 0 ? t('common.now') : (minsAway === 1 ? '1 min' : `${minsAway} min`))
        : (d.departureTime || '--:--');

      // Clean delay badge without duplicated emojis or wrapping
      let delayBadge = '';
      if (d.isRealTime) {
        const rawText = String(d.delayBadgeText || '').replace(/^[🟢⏱️⚠️]\s*/, '').trim();
        if (rawText.toLowerCase().includes('regulaci') || (d.delayBadgeText && d.delayBadgeText.includes('⏱️'))) {
          delayBadge = `<span class="fav-status-badge status-regulation">${this.esc(t('fav.regulation'))}</span>`;
        } else if (rawText.toLowerCase().includes('retard') || (d.delayMinutes && d.delayMinutes > 3)) {
          delayBadge = `<span class="fav-status-badge status-delay">+${d.delayMinutes || 4}m</span>`;
        } else if (d.delayMinutes && d.delayMinutes > 0) {
          delayBadge = `<span class="fav-status-badge status-ontime">+${d.delayMinutes}m</span>`;
        } else {
          delayBadge = `<span class="fav-status-badge status-ontime">${this.esc(t('dep.onTime'))}</span>`;
        }
      } else {
        delayBadge = `<span class="fav-status-badge status-scheduled">${this.esc(t('fav.scheduled'))}</span>`;
      }

      const cleanDest = (d.destination || t('common.destination')).replace(/^Cap a\s+/i, '').trim();

      return `
        <div class="landing-fav-arrival-pill">
          <div class="fav-arrival-route">
            <span class="fav-line-chip" style="background:${this.esc(lineColor)}; color:${this.esc(contrastColor)};">${this.esc(lineCode)}</span>
            <span class="fav-dest-text" title="${this.esc(cleanDest)}">${this.esc(cleanDest)}</span>
          </div>
          ${delayBadge}
          <span class="fav-countdown-badge ${minsAway !== null && minsAway <= 1 ? 'countdown-now' : ''}">${this.esc(minsText)}</span>
        </div>
      `;
    }).join('');
  },

  cancelFavArrivalBatchRequests() {
    this._favArrivalBatchSeq = (this._favArrivalBatchSeq || 0) + 1;
    if (this._favArrivalBatchReqs) {
      for (const req of this._favArrivalBatchReqs.values()) req.cancel();
      this._favArrivalBatchReqs.clear();
    }
  },

  async fetchAndRenderFavArrivalsBatch(stopIds, { cancelExisting = true } = {}) {
    const uniqueIds = [];
    const seen = new Set();
    for (const rawId of stopIds || []) {
      const id = String(rawId ?? '').trim();
      if (!id || seen.has(id)) continue;
      if (!document.getElementById(`fav-arrivals-${id}`)) continue;
      seen.add(id);
      uniqueIds.push(id);
    }

    if (cancelExisting) {
      this.cancelFavArrivalBatchRequests();
    } else {
      this._favArrivalBatchSeq = (this._favArrivalBatchSeq || 0) + 1;
    }

    if (uniqueIds.length === 0) return;

    if (!this._favArrivalsCache) this._favArrivalsCache = new Map();
    this._favArrivalBatchReqs ||= new Map();

    const batchSeq = this._favArrivalBatchSeq;
    const batchSize = 50;
    const chunks = [];
    for (let i = 0; i < uniqueIds.length; i += batchSize) {
      chunks.push(uniqueIds.slice(i, i + batchSize));
    }

    await Promise.all(chunks.map(async (chunk, chunkIdx) => {
      const reqKey = `${batchSeq}:${chunkIdx}`;
      const req = this._createRequest();
      this._favArrivalBatchReqs.set(reqKey, req);
      try {
        const res = await req.json(`/api/mataro/stops/departures?stopIds=${encodeURIComponent(chunk.join(','))}`);
        if (this._favArrivalBatchSeq !== batchSeq) return;
        const activeFavIds = new Set((this.favoriteStops || []).map(s => String(s.id)));
        const batchData = res?.data && typeof res.data === 'object' ? res.data : {};
        for (const stopId of chunk) {
          if (!activeFavIds.has(stopId)) continue;
          const stopData = batchData[stopId];
          const entry = (!stopData || stopData.error)
            ? { status: 'error', departures: [] }
            : { status: 'ok', departures: stopData.departures || [] };
          this._favArrivalsCache.set(stopId, entry);
          this.renderFavArrivals(stopId, entry);
        }
      } catch (err) {
        if (err?.name === 'AbortError') return;
        if (this._favArrivalBatchSeq !== batchSeq) return;
        const activeFavIds = new Set((this.favoriteStops || []).map(s => String(s.id)));
        for (const stopId of chunk) {
          if (!activeFavIds.has(stopId)) continue;
          const entry = { status: 'error', departures: [] };
          this._favArrivalsCache.set(stopId, entry);
          this.renderFavArrivals(stopId, entry);
        }
      } finally {
        if (this._favArrivalBatchReqs?.get(reqKey) === req) {
          this._favArrivalBatchReqs.delete(reqKey);
        }
      }
    }));
  },

  async fetchAndRenderFavArrivals(stopId) {
    const key = String(stopId);
    if (!document.getElementById(`fav-arrivals-${key}`)) return;
    if (!this._favArrivalsCache) this._favArrivalsCache = new Map();

    this._favArrivalReqs ||= new Map();
    this._favArrivalSeqs ||= new Map();
    let req = this._favArrivalReqs.get(key);
    if (!req) {
      req = this._createRequest();
      this._favArrivalReqs.set(key, req);
    }
    const reqSeq = (this._favArrivalSeqs.get(key) || 0) + 1;
    this._favArrivalSeqs.set(key, reqSeq);

    try {
      const res = await req.json(`/api/mataro/stop/${encodeURIComponent(stopId)}/departures`);
      if (this._favArrivalSeqs.get(key) !== reqSeq) return;
      const deps = res?.data?.departures || [];
      const entry = { status: 'ok', departures: deps };
      this._favArrivalsCache.set(key, entry);
      this.renderFavArrivals(stopId, entry);
    } catch (err) {
      if (err?.name === 'AbortError') return;
      if (this._favArrivalSeqs.get(key) !== reqSeq) return;
      const entry = { status: 'error', departures: [] };
      this._favArrivalsCache.set(key, entry);
      this.renderFavArrivals(stopId, entry);
    }
  }
  });
})();
