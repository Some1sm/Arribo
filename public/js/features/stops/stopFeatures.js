(function (global) {
  'use strict';

  function getFavoriteLineIdSet(ctx) {
    const favs = ctx.favoriteLines;
    if (!Array.isArray(favs) || favs.length === 0) {
      ctx._favLineIdSet = null;
      ctx._favLineIdSetRef = favs || null;
      ctx._favLineIdSetLen = 0;
      return null;
    }
    if (
      ctx._favLineIdSet
      && ctx._favLineIdSetRef === favs
      && ctx._favLineIdSetLen === favs.length
    ) {
      return ctx._favLineIdSet;
    }
    const set = new Set();
    for (let i = 0; i < favs.length; i++) {
      const l = favs[i];
      if (!l) continue;
      set.add(String(l.id || '').trim().toLowerCase());
    }
    ctx._favLineIdSet = set;
    ctx._favLineIdSetRef = favs;
    ctx._favLineIdSetLen = favs.length;
    return set;
  }

  global.TransitStopFeatures = Object.assign(global.TransitStopFeatures || {}, {
  loadFavoriteStops() {
    try {
      const raw = localStorage.getItem('arribo_mataro_fav_stops');
      const parsed = raw ? JSON.parse(raw) : [];
      return Array.isArray(parsed) ? parsed.filter(stop => stop && stop.id).slice(0, 100) : [];
    } catch {
      return [];
    }
  },

  saveFavoriteStops() {
    try {
      localStorage.setItem('arribo_mataro_fav_stops', JSON.stringify(this.favoriteStops));
    } catch {}
    this.updateHeaderFavoritesBadge();
    this.updateTargetFavButton?.();
  },

  isFavoriteStop(stopId) {
    if (!stopId) return false;
    const sId = String(stopId).trim();
    return this.favoriteStops.some(s => String(s.id).trim() === sId || String(s.code).trim() === sId);
  },

  toggleFavoriteStop(stopId, stopName = '', lines = []) {
    if (!stopId) return;
    const sId = String(stopId).trim();
    const idx = this.favoriteStops.findIndex(s => String(s.id).trim() === sId || String(s.code).trim() === sId);

    const removed = idx >= 0;
    if (removed) {
      this.favoriteStops.splice(idx, 1);
    } else {
      this.favoriteStops.push({
        id: sId,
        code: sId,
        name: stopName || (global.ArriboI18n ? global.ArriboI18n.t('stopFeat.stopFallback', { id: sId }) : `Parada ${sId}`),
        lines: lines || [],
        addedAt: Date.now()
      });
    }

    this.saveFavoriteStops();
    this.renderLandingFavorites(removed ? { reuseCache: true } : { reuseCache: true, fetchMissing: true });
  },

  updateHeaderFavoritesBadge() {
    const btn = document.getElementById('btn-header-favorites');
    const badge = document.getElementById('header-favs-count-text');
    const count = (this.favoriteStops?.length || 0) + (this.favoriteLines?.length || 0);
    if (btn) {
      btn.hidden = count === 0;
    }
    if (badge) {
      badge.textContent = count > 0 ? global.TransitUtils.t('stopFeat.favCount', { n: count }, `Preferides (${count})`) : global.TransitUtils.t('stopFeat.favLabel', null, 'Preferides');
    }
  },

  loadFavoriteLines() {
    try {
      const raw = localStorage.getItem('arribo_mataro_fav_lines');
      const parsed = raw ? JSON.parse(raw) : [];
      return Array.isArray(parsed) ? parsed.filter(l => l && l.id).slice(0, 50) : [];
    } catch {
      return [];
    }
  },

  saveFavoriteLines() {
    this._favLineIdSet = null;
    try {
      localStorage.setItem('arribo_mataro_fav_lines', JSON.stringify(this.favoriteLines || []));
    } catch {}
    this.updateHeaderFavoritesBadge();
    this.updateActiveLineFavButton?.();
  },

  resolveFavoriteLineKey(lineId) {
    const raw = String(lineId || '').trim();
    if (!raw) return '';
    const meta = this.catalogLine?.(raw) || this.railCatalogLine?.(raw);
    if (meta?.lineRef) return String(meta.lineRef).trim();
    if (meta?.id !== undefined && meta?.id !== null && String(meta.id).trim()) return String(meta.id).trim();
    return raw;
  },

  isFavoriteLine(lineId) {
    if (!lineId || !Array.isArray(this.favoriteLines) || this.favoriteLines.length === 0) return false;
    const favSet = getFavoriteLineIdSet(this);
    if (!favSet || favSet.size === 0) return false;
    const raw = String(lineId).trim().toLowerCase();
    if (favSet.has(raw)) return true;
    const key = this.resolveFavoriteLineKey(lineId).toLowerCase();
    return favSet.has(key);
  },

  toggleFavoriteLine(lineId, meta = null) {
    if (!lineId) return;
    if (!Array.isArray(this.favoriteLines)) this.favoriteLines = [];
    const key = this.resolveFavoriteLineKey(lineId);
    const keyLow = key.toLowerCase();
    const rawLow = String(lineId).trim().toLowerCase();
    const idx = this.favoriteLines.findIndex(l => {
      const lid = String(l.id || '').trim().toLowerCase();
      return lid === keyLow || lid === rawLow;
    });

    if (idx >= 0) {
      this.favoriteLines.splice(idx, 1);
    } else {
      const lineMeta = meta || this.catalogLine?.(key) || this.railCatalogLine?.(key) || this.catalogLine?.(lineId) || this.activeLineData || {};
      this.favoriteLines.push({
        id: key,
        code: String(lineMeta.code || key),
        name: String(lineMeta.name || lineMeta.code || key),
        agency: String(lineMeta.agency || ''),
        agencyId: String(lineMeta.agencyId || 'mataro'),
        mode: String(lineMeta.mode || ''),
        color: String(lineMeta.color || ''),
        textColor: String(lineMeta.textColor || ''),
        addedAt: Date.now()
      });
    }

    this.saveFavoriteLines();
    this.renderLandingFavoriteLines?.();
    this.syncLandingLineFavButtons?.();
  },

  async loadNearbyStops(lat, lon, label, radius = 800) {
    const fmtRadius = global.TransitStopFeatures.formatZoneRadius;
    const rad = Math.max(100, Math.min(10000, Math.round(Number(radius) || 800)));
    const baseLabel = label || global.TransitUtils.t('stopFeat.nearbyDefault', null, 'A prop');
    const resolvedLabel = `${baseLabel} · ${fmtRadius(rad)}`;
    const section = document.getElementById('landing-nearby-section');
    const titleEl = document.getElementById('nearby-zone-title');
    const grid = document.getElementById('landing-nearby-grid');
    if (!section || !grid) return;

    this.activeNearbyZone = { lat, lon, radius: rad, baseLabel, label: resolvedLabel };
    if (titleEl) titleEl.textContent = resolvedLabel;
    section.style.display = 'block';
    section.scrollIntoView({ behavior: 'smooth', block: 'start' });

    grid.innerHTML = `
      <div class="u-grid-span-full u-state-box">
        <span class="loading-spinner-inline loading-spinner-inline--md"></span>
        <div>${this.esc(window.TransitUtils.t('stopFeat.loadingNearby', null, 'Cercant parades properes i horaris en directe...'))}</div>
      </div>
    `;

    this.nearbyRequest ||= new window.TransitRequest();
    try {
      const res = await this.nearbyRequest.json(`/api/stops/nearby?lat=${lat}&lon=${lon}&radius=${rad}&limit=24`);
      const stops = res?.stops || [];

      if (stops.length === 0) {
        grid.innerHTML = `
          <div class="nearby-empty-card">
            <div class="nearby-empty-icon">🚏</div>
            <div class="nearby-empty-title">${this.esc(window.TransitUtils.t('stopFeat.noneNearbyTitle', { r: fmtRadius(rad) }, `Cap parada dins de ${fmtRadius(rad)}`))}</div>
            <div class="nearby-empty-hint">${this.esc(window.TransitUtils.t('stopFeat.noneNearbyHint', null, 'Amplia el radi o tria un altre punt al mapa per consultar les parades.'))}</div>
          </div>
        `;
        return;
      }

      this.currentNearbyStops = stops;
      const uniqueLines = new Map();
      for (const s of stops) {
        for (const l of (s.lines || [])) {
          const lid = l.id || l.code || String(l);
          if (!uniqueLines.has(lid)) {
            uniqueLines.set(lid, {
              id: lid,
              code: l.code || lid,
              color: l.color || null,
              textColor: l.textColor || null
            });
          }
        }
      }
      const summaryHtml = uniqueLines.size > 0
        ? `<div class="nearby-lines-summary">
            <span class="nearby-lines-summary-label">${this.esc(global.TransitUtils.t('zones.linesInArea', { n: uniqueLines.size }, `${uniqueLines.size} línies a l'àrea:`))}</span>
            <div class="nearby-lines-summary-pills">${Array.from(uniqueLines.values()).map(l => {
              const bg = l.color || 'var(--action)';
              const fg = l.color && window.TransitUtils?.contrastInk
                ? window.TransitUtils.contrastInk(l.color, l.textColor)
                : 'var(--on-action)';
              return `<button type="button" class="line-badge-sm nearby-line-jump" data-nearby-line-id="${this.esc(l.id)}" style="background:${this.esc(bg)}; color:${this.esc(fg)};">${this.esc(l.code)}</button>`;
            }).join('')}</div>
          </div>`
        : '';

      grid.innerHTML = summaryHtml + stops.map(s => {
        const linePills = (s.lines && s.lines.length > 0)
          ? s.lines.map(l => {
              const bg = l.color || 'var(--action)';
              const fg = l.color && window.TransitUtils?.contrastInk
                ? window.TransitUtils.contrastInk(l.color, l.textColor)
                : 'var(--on-action)';
              const lid = l.id || l.code || String(l);
              return `<button type="button" class="line-badge-sm nearby-line-jump" data-nearby-line-id="${this.esc(lid)}" style="background:${this.esc(bg)}; color:${this.esc(fg)};">${this.esc(l.code || l.id || l)}</button>`;
            }).join('')
          : '<span class="line-badge-sm line-badge-sm--default">Bus</span>';

        const arrivalsHtml = (s.departures && s.departures.length > 0)
          ? s.departures.map(d => {
              const lineCode = d.lineId ? `L${String(d.lineId).replace(/^L/i, '')}` : 'Bus';
              const minsAway = d.minutesAway !== undefined && d.minutesAway !== null ? d.minutesAway : null;
              const minsText = minsAway !== null
                ? (minsAway <= 0 ? global.TransitUtils.t('common.now', null, 'Ara') : (minsAway === 1 ? '1 min' : `${minsAway} min`))
                : (d.departureTime || '--:--');

              return `
                <div class="landing-fav-arrival-pill">
                  <span><strong>${this.esc(lineCode)}</strong> ${this.esc(window.TransitUtils.t('stopFeat.towards', null, 'cap a'))} ${this.esc((d.destination || window.TransitUtils.t('common.destination', null, 'Destí')).replace(/^Cap a\s+/i, ''))}</span>
                  <strong class="${minsAway !== null && minsAway <= 3 ? 'u-text-live' : 'u-text-primary'}">${this.esc(minsText)}</strong>
                </div>
              `;
            }).join('')
          : `<div class="u-text-xs u-text-muted">${this.esc(window.TransitUtils.t('stopFeat.clickFull', null, 'Fes clic per veure sortides completes'))}</div>`;

        const agencyTag = s.agency ? `<span class="nearby-agency-tag">${this.esc(s.agency)}</span>` : '';
        const distLabel = s.distanceMeters >= 1000 ? `${(s.distanceMeters / 1000).toFixed(1)} km` : `${s.distanceMeters} m`;

        return `
          <div class="landing-nearby-card" data-stop-id="${this.esc(s.id)}" data-stop-name="${this.esc(s.name)}" ${s.lineId ? `data-line-id="${this.esc(s.lineId)}"` : ''}>
            <div class="landing-nearby-card-header">
              <button type="button" class="landing-nearby-card-main" data-stop-id="${this.esc(s.id)}" data-stop-name="${this.esc(s.name)}" ${s.lineId ? `data-line-id="${this.esc(s.lineId)}"` : ''}>
                <span class="landing-nearby-title">${this.esc(s.name)}</span>
                <span class="landing-nearby-code">${agencyTag}<span>${this.esc(global.TransitUtils.t('stopFeat.code', { code: s.code || s.id }, `Codi #${s.code || s.id}`))}</span></span>
              </button>
              <span class="nearby-dist-badge">🚶 ${this.esc(distLabel)} • ${this.esc(s.walkingMinutes)} min</span>
            </div>
            <div class="landing-nearby-lines">${linePills}</div>
            <div class="landing-fav-arrivals">${arrivalsHtml}</div>
          </div>
        `;
      }).join('');
    } catch (err) {
      if (err.name === 'AbortError') return;
      console.error('Nearby stops fetch error:', err);
      grid.innerHTML = `<div class="nearby-error-msg">${this.esc(window.TransitUtils.t('stopFeat.nearbyError', null, 'Error en carregar les parades properes.'))}</div>`;
    }
  }
  });
})(window);
