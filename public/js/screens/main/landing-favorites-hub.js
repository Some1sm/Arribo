/* global TransitApp */
(() => {
  'use strict';

  const VALID_ALIAS_TYPES = new Set(['home', 'work', 'custom']);
  const LANDING_DISRUPTIONS_TTL_MS = 5 * 60 * 1000;

  function normalizeLineToken(raw) {
    const s = String(raw ?? '').trim();
    if (!s) return '';
    if (s.includes(':')) return s;
    const m = /^L?(\d+)$/i.exec(s);
    return m ? m[1] : s;
  }

  function canonicalFavLineKey(raw) {
    const s = String(raw ?? '').trim();
    if (!s) return '';
    if (s.includes(':')) return s.toLowerCase();
    const m = /^L?(\d+)$/i.exec(s);
    return m ? `mataro:l${m[1]}` : s.toLowerCase();
  }

  function addUniqueLine(target, seen, raw) {
    const val = (typeof raw === 'object' && raw !== null)
      ? (raw.lineRef || raw.id || raw.code || '')
      : (raw ?? '');
    const norm = normalizeLineToken(val);
    if (!norm) return;
    const key = canonicalFavLineKey(norm);
    if (seen.has(key)) return;
    seen.add(key);
    target.push(norm);
  }

  function stopMatchesId(stop, sId) {
    if (!stop || !sId) return false;
    return String(stop.id ?? '').trim() === sId
      || String(stop.code ?? '').trim() === sId
      || String(stop.mouteStopId ?? '').trim() === sId;
  }

  function lineHasStop(line, sId) {
    if (!line || !sId) return false;
    if (Array.isArray(line.stops) && line.stops.some(st => stopMatchesId(st, sId))) return true;
    if (Array.isArray(line.directions)) {
      for (const dir of line.directions) {
        if (Array.isArray(dir?.stops) && dir.stops.some(st => stopMatchesId(st, sId))) return true;
      }
    }
    return false;
  }

  function disruptionMatchesLine(d, lineId, code, agencyId) {
    if (!d) return false;
    const idLow = String(lineId || '').trim().toLowerCase();
    const codeRaw = String(code || '').trim();
    const codeUp = codeRaw.toUpperCase();
    const numOnly = /^L?(\d+)$/i.exec(codeUp)?.[1] || (/^L?(\d+)$/i.exec(idLow)?.[1] || '');
    const mataroCode = numOnly && (!agencyId || agencyId === 'mataro') ? `L${numOnly}` : '';

    if (Array.isArray(d.linesAffected) && d.linesAffected.length > 0) {
      for (const item of d.linesAffected) {
        const s = String(item || '').trim();
        const low = s.toLowerCase();
        if (low === idLow || s.toUpperCase() === codeUp || (numOnly && (s === numOnly || s.toUpperCase() === mataroCode))) {
          return true;
        }
      }
      return false;
    }

    const affected = String(d.affectedLines || '').trim();
    if (!affected) return false;
    const tokens = affected.split(/[,;/\s]+/).map(t => t.trim()).filter(Boolean);
    for (const tok of tokens) {
      const tokUp = tok.toUpperCase();
      if (tok.toLowerCase() === idLow || (codeUp && tokUp === codeUp) || (mataroCode && tokUp === mataroCode)) {
        if (!agencyId || agencyId === 'mataro' || !d.affectedCities) return true;
        const agLow = String(agencyId).toLowerCase();
        const citiesLow = String(d.affectedCities).toLowerCase();
        if (citiesLow.includes(agLow) || (agLow === 'rodalies' && citiesLow.includes('renfe'))) return true;
      }
    }
    return false;
  }

  Object.assign(TransitApp.prototype, {
    normalizeFavoriteStopRecord(stop, fallbackIdx = 0) {
      if (!stop || !stop.id) return null;
      const out = {
        id: String(stop.id).trim(),
        code: String(stop.code || stop.id).trim(),
        name: String(stop.name || '').trim() || window.TransitUtils.t('stopFeat.stopFallback', { id: String(stop.id).trim() }),
        lines: Array.isArray(stop.lines) ? stop.lines : [],
        addedAt: Number.isFinite(Number(stop.addedAt)) ? Number(stop.addedAt) : Date.now()
      };
      const rawType = String(stop.aliasType || '').trim().toLowerCase();
      const rawAlias = String(stop.alias || '').trim().slice(0, 32);
      if (VALID_ALIAS_TYPES.has(rawType)) { out.aliasType = rawType; if (rawAlias) out.alias = rawAlias; }
      else if (rawAlias) { out.aliasType = 'custom'; out.alias = rawAlias; }
      if (stop.order !== undefined && stop.order !== null && Number.isFinite(Number(stop.order))) out.order = Number(stop.order);
      else out._origIdx = fallbackIdx;
      return out;
    },

    sortNormalizedFavoriteStops(stops) {
      if (!Array.isArray(stops) || stops.length <= 1 || !stops.some(s => Number.isFinite(s?.order))) return stops || [];
      return stops.map((s, idx) => ({ s, idx })).sort((a, b) => {
        const ao = Number.isFinite(a.s.order) ? a.s.order : Number.MAX_SAFE_INTEGER;
        const bo = Number.isFinite(b.s.order) ? b.s.order : Number.MAX_SAFE_INTEGER;
        return ao !== bo ? ao - bo : a.idx - b.idx;
      }).map(({ s }) => { delete s._origIdx; return s; });
    },

    consumePendingFavAlias() {
      const pending = this._pendingFavAlias;
      this._pendingFavAlias = null;
      if (!pending || !VALID_ALIAS_TYPES.has(pending.aliasType)) return null;
      const alias = String(pending.alias || '').trim().slice(0, 32);
      return { aliasType: pending.aliasType, ...(alias ? { alias } : {}) };
    },

    setFavoriteStopAlias(stopId, { alias = '', aliasType = '' } = {}) {
      const sId = String(stopId || '').trim();
      if (!sId || !Array.isArray(this.favoriteStops)) return false;
      const stop = this.favoriteStops.find(s => String(s.id).trim() === sId || String(s.code).trim() === sId);
      if (!stop) return false;
      const cleanType = String(aliasType || '').trim().toLowerCase();
      const cleanAlias = String(alias || '').trim().slice(0, 32);
      if (!cleanType && !cleanAlias) { delete stop.alias; delete stop.aliasType; }
      else if (VALID_ALIAS_TYPES.has(cleanType)) { stop.aliasType = cleanType; if (cleanAlias) stop.alias = cleanAlias; else delete stop.alias; }
      else { stop.aliasType = 'custom'; stop.alias = cleanAlias; }
      this._editingFavAliasStopId = null;
      this.saveFavoriteStops();
      this.renderLandingFavorites({ reuseCache: true });
      return true;
    },

    moveFavoriteStop(stopId, delta) {
      const sId = String(stopId || '').trim();
      if (!sId || !Array.isArray(this.favoriteStops) || this.favoriteStops.length < 2) return false;
      const idx = this.favoriteStops.findIndex(s => String(s.id).trim() === sId || String(s.code).trim() === sId);
      const nextIdx = idx + (delta < 0 ? -1 : 1);
      if (idx < 0 || nextIdx < 0 || nextIdx >= this.favoriteStops.length) return false;
      const [item] = this.favoriteStops.splice(idx, 1);
      this.favoriteStops.splice(nextIdx, 0, item);
      this.favoriteStops.forEach((s, i) => { s.order = i; });
      this.saveFavoriteStops();
      this.renderLandingFavorites({ reuseCache: true });
      const card = document.querySelector(`#landing-favorites-grid .landing-fav-card[data-stop-id="${sId.replace(/"/g, '\\"')}"]`);
      const dir = delta < 0 ? 'up' : 'down';
      const opp = delta < 0 ? 'down' : 'up';
      const btn = card?.querySelector(`[data-fav-move="${dir}"]:not([disabled])`) || card?.querySelector(`[data-fav-move="${opp}"]:not([disabled])`);
      btn?.focus?.();
      window.TransitUtils?.announceStatus?.(
        window.TransitUtils.t('fav.movedStatus', { stop: this.getFavStopAliasLabel(item) || item.name, pos: nextIdx + 1, total: this.favoriteStops.length }),
        'polite'
      );
      return true;
    },

    getFavStopAliasLabel(stop) {
      if (!stop) return '';
      if (stop.alias) return String(stop.alias);
      if (stop.aliasType === 'home') return window.TransitUtils.t('fav.aliasHome');
      if (stop.aliasType === 'work') return window.TransitUtils.t('fav.aliasWork');
      return '';
    },

    resolveStopServingLines(stopId, extraLines = []) {
      const sId = String(stopId || '').trim();
      const lines = [];
      const seen = new Set();
      for (const l of (Array.isArray(extraLines) ? extraLines : [extraLines])) {
        addUniqueLine(lines, seen, l);
      }
      if (!sId) return lines;

      const scanCatalog = (list) => {
        if (!Array.isArray(list)) return;
        for (const line of list) {
          if (lineHasStop(line, sId)) addUniqueLine(lines, seen, line);
        }
      };
      scanCatalog(this.availableLines);
      scanCatalog(this.catalogAllLines);

      if (this.lineCache && typeof this.lineCache.values === 'function') {
        for (const cached of this.lineCache.values()) {
          if (lineHasStop(cached, sId)) addUniqueLine(lines, seen, cached.lineRef || cached.lineId || cached.id || cached.code);
        }
      }

      for (const near of (this.currentNearbyStops || [])) {
        if (stopMatchesId(near, sId)) {
          for (const l of (near.lines || [])) addUniqueLine(lines, seen, l);
          if (near.lineId) addUniqueLine(lines, seen, near.lineId);
        }
      }

      for (const list of [this.landingSearchResults, this.globalSearchResults]) {
        if (!Array.isArray(list)) continue;
        for (const r of list) {
          if (r && !r.isLine && (String(r.stopId || '').trim() === sId || String(r.code || '').trim() === sId)) {
            for (const l of (r.lines || [])) addUniqueLine(lines, seen, l);
            if (r.lineId) addUniqueLine(lines, seen, r.lineId);
          }
        }
      }

      return lines;
    },

    backfillFavoriteStopLines() {
      if (!Array.isArray(this.favoriteStops) || this.favoriteStops.length === 0) return false;
      let changed = false;
      for (const stop of this.favoriteStops) {
        if (!stop || !stop.id) continue;
        const prev = Array.isArray(stop.lines) ? stop.lines : [];
        const merged = this.resolveStopServingLines(stop.id, prev);
        if (merged.length > prev.length) {
          stop.lines = merged;
          changed = true;
        }
      }
      if (changed) this.saveFavoriteStops();
      return changed;
    },

    renderFavoritesOnboardingCard() {
      const pendingType = this._pendingFavAlias?.aliasType || '';
      const t = window.TransitUtils.t;
      const pendingHint = pendingType
        ? `<div class="fav-onboard-pending" role="status">${this.esc(t(pendingType === 'home' ? 'fav.onboardPendingHome' : 'fav.onboardPendingWork'))}</div>`
        : '';
      return `<div class="landing-fav-empty-card" id="landing-favorites-empty">
        <div class="fav-onboard-copy">
          <h3 class="fav-onboard-title">${this.esc(t('fav.onboardTitle'))}</h3>
          <p class="fav-onboard-subtitle">${this.esc(t('fav.onboardSubtitle'))}</p>${pendingHint}
        </div>
        <div class="fav-onboard-actions">
          <button type="button" class="btn-fav-onboard ${pendingType === 'home' ? 'is-selected' : ''}" data-fav-onboard="home"><span aria-hidden="true">🏠</span><span>${this.esc(t('fav.onboardHome'))}</span></button>
          <button type="button" class="btn-fav-onboard ${pendingType === 'work' ? 'is-selected' : ''}" data-fav-onboard="work"><span aria-hidden="true">💼</span><span>${this.esc(t('fav.onboardWork'))}</span></button>
          <button type="button" class="btn-fav-onboard btn-fav-onboard--subtle" data-fav-onboard="search"><span>${this.esc(t('fav.onboardSearch'))}</span></button>
          <button type="button" class="btn-fav-onboard btn-fav-onboard--subtle" data-fav-onboard="nearby"><span>${this.esc(t('fav.onboardNearby'))}</span></button>
        </div>
      </div>`;
    },

    renderFavStopAliasBadge(stop) {
      const label = this.getFavStopAliasLabel(stop);
      if (!label) return '';
      const icon = stop.aliasType === 'home' ? '🏠' : (stop.aliasType === 'work' ? '💼' : '🏷️');
      const cls = stop.aliasType === 'home' ? 'is-home' : (stop.aliasType === 'work' ? 'is-work' : 'is-custom');
      return `<span class="fav-alias-pill ${cls}"><span aria-hidden="true">${icon}</span><span>${this.esc(label)}</span></span>`;
    },

    renderFavStopAliasEditor(stop) {
      if (this._editingFavAliasStopId !== String(stop.id)) return '';
      const t = window.TransitUtils.t;
      const curVal = stop.aliasType === 'custom' ? (stop.alias || '') : (stop.alias || '');
      return `
        <div class="landing-fav-alias-editor" data-alias-editor-for="${this.esc(stop.id)}">
          <div class="fav-alias-presets">
            <button type="button" class="btn-fav-alias-preset ${stop.aliasType === 'home' ? 'is-active' : ''}" data-alias-preset="home" data-stop-id="${this.esc(stop.id)}">🏠 ${this.esc(t('fav.aliasHome'))}</button>
            <button type="button" class="btn-fav-alias-preset ${stop.aliasType === 'work' ? 'is-active' : ''}" data-alias-preset="work" data-stop-id="${this.esc(stop.id)}">💼 ${this.esc(t('fav.aliasWork'))}</button>
            ${(stop.alias || stop.aliasType) ? `<button type="button" class="btn-fav-alias-preset" data-alias-preset="clear" data-stop-id="${this.esc(stop.id)}">${this.esc(t('fav.aliasClear'))}</button>` : ''}
          </div>
          <div class="fav-alias-custom-row">
            <input type="text" class="landing-fav-alias-input" maxlength="32" value="${this.esc(curVal)}" placeholder="${this.esc(t('fav.aliasPlaceholder'))}" aria-label="${this.esc(t('fav.aliasInputAria'))}" data-stop-id="${this.esc(stop.id)}">
            <button type="button" class="btn-fav-alias-save" data-alias-save="${this.esc(stop.id)}">${this.esc(t('fav.aliasSave'))}</button>
            <button type="button" class="btn-fav-alias-cancel" data-alias-cancel="${this.esc(stop.id)}">${this.esc(t('common.close'))}</button>
          </div>
        </div>
      `;
    },

    getFavoriteLineLiveCount(fav, liveMeta) {
      const openId = String(liveMeta?.lineRef || fav?.id || '').trim();
      const code = String(liveMeta?.code || fav?.code || '').trim();
      const agencyId = String(liveMeta?.agencyId || fav?.agencyId || 'mataro').trim().toLowerCase();
      if (!openId && !code) return null;

      // 1. Mataró buses from networkMap or last SSE fleet snapshot
      if (!openId.includes(':') || agencyId === 'mataro') {
        const num = /^L?(\d+)$/i.exec(code)?.[1] || /^L?(\d+)$/i.exec(openId)?.[1];
        const canon = num ? `L${num}` : code.toUpperCase();
        const fromMap = this.networkMap?.busesByLine?.get?.(canon);
        if (Array.isArray(fromMap)) return fromMap.length;
        if (Array.isArray(this._lastFleetVehicles)) {
          return this._lastFleetVehicles.filter(v => {
            const vc = String(v?.lineCode || '').toUpperCase();
            const vid = String(v?.lineId || '').trim();
            return vc === canon || (num && vid === num);
          }).length;
        }
        return null;
      }

      // 2. Trains / Metro / TRAM from networkMap.trainFeed
      const keyLow = `${agencyId}:${code}`.toLowerCase();
      const openLow = openId.toLowerCase();
      const trains = this.networkMap?.trainFeed?.trains;
      if (Array.isArray(trains)) {
        const mode = String(liveMeta?.mode || fav?.mode || '').toLowerCase();
        const isRailOp = ['rodalies', 'fgc', 'tram', 'tmb'].includes(agencyId) || ['rail', 'metro', 'tram'].includes(mode);
        if (isRailOp) {
          let count = 0;
          for (const tr of trains) {
            const tk = `${String(tr?.agencyId || '').toLowerCase()}:${String(tr?.lineCode || '').toLowerCase()}`;
            if (tk === keyLow || tk === openLow) count++;
          }
          return count;
        }
      }

      // 3. Regional / metropolitan buses from networkMap.movFeed
      const movs = this.networkMap?.movFeed?.vehicles;
      if (Array.isArray(movs)) {
        let count = 0;
        for (const b of movs) {
          const bk = String(b?.lineRef || `${b?.agencyId || ''}:${b?.lineCode || ''}`).toLowerCase();
          if (bk === openLow || bk === keyLow) count++;
        }
        return count;
      }

      return null;
    },

    getFavoriteLineDisruptionsCount(fav, liveMeta) {
      const list = Array.isArray(this._lastDisruptions) ? this._lastDisruptions : [];
      if (list.length === 0) return 0;
      const openId = String(liveMeta?.lineRef || fav?.id || '').trim();
      const code = String(liveMeta?.code || fav?.code || '').trim();
      const agencyId = String(liveMeta?.agencyId || fav?.agencyId || 'mataro').trim().toLowerCase();
      let count = 0;
      for (const d of list) {
        if (this.isDisruptionActive && !this.isDisruptionActive(d)) continue;
        if (disruptionMatchesLine(d, openId, code, agencyId)) count++;
      }
      return count;
    },

    async ensureLandingDisruptions() {
      if (!Array.isArray(this.favoriteLines) || this.favoriteLines.length === 0) return;
      const now = Date.now();
      if (this._landingDisruptionsLoadedAt && (now - this._landingDisruptionsLoadedAt) < LANDING_DISRUPTIONS_TTL_MS) return;
      if (this._landingDisruptionsInflight) return;
      this._landingDisruptionsInflight = true;
      try {
        this._landingDisruptionsReq ||= this._createRequest?.();
        if (!this._landingDisruptionsReq) return;
        const res = await this._landingDisruptionsReq.json('/api/disruptions');
        const raw = Array.isArray(res?.disruptions) ? res.disruptions : [];
        this._lastDisruptions = this._prepareDisruptions ? this._prepareDisruptions(raw) : raw;
        this._landingDisruptionsLoadedAt = Date.now();
        if (!this.activeLineId) this.renderLandingFavoriteLines?.();
      } catch {
        // Degrade cleanly when offline or unavailable.
      } finally {
        this._landingDisruptionsInflight = false;
      }
    },

    syncStopFavButtons() {
      const t = window.TransitUtils.t;
      for (const btn of document.querySelectorAll('.btn-stop-card-fav[data-fav-stop-id], .btn-search-fav[data-fav-stop-id]')) {
        const stopId = btn.getAttribute('data-fav-stop-id');
        const isFav = this.isFavoriteStop(stopId);
        const label = t(isFav ? 'modal.favRemoveTitle' : 'modal.favAddTitle');
        btn.classList.toggle('is-favorite', isFav);
        btn.setAttribute('aria-pressed', String(isFav));
        btn.setAttribute('title', label);
        btn.setAttribute('aria-label', label);
        btn.textContent = isFav ? '★' : '☆';
      }
    },

    renderSearchFavButton(type, r) {
      const t = window.TransitUtils.t;
      const hasFavApi = Boolean(window.TransitStopFeatures);
      if (type === 'line') {
        const lid = String(r.lineId || '').trim();
        if (!lid) return '';
        const isFav = hasFavApi ? this.isFavoriteLine(lid) : false;
        const label = t(isFav ? 'line.favRemoveTitle' : 'line.favAddTitle');
        return `<button type="button" class="btn-search-fav ${isFav ? 'is-favorite' : ''}" data-combobox-ignore="true" data-fav-line-id="${this.esc(lid)}" aria-pressed="${isFav}" title="${this.esc(label)}" aria-label="${this.esc(label)}">${isFav ? '★' : '☆'}</button>`;
      }
      const sid = String(r.stopId || '').trim();
      if (!sid) return '';
      const isFav = hasFavApi ? this.isFavoriteStop(sid) : false;
      const label = t(isFav ? 'modal.favRemoveTitle' : 'modal.favAddTitle');
      const lines = this.resolveStopServingLines(sid, [...(r.lines || []), r.lineId]);
      return `<button type="button" class="btn-search-fav ${isFav ? 'is-favorite' : ''}" data-combobox-ignore="true" data-fav-stop-id="${this.esc(sid)}" data-fav-stop-name="${this.esc(r.stopName || '')}" data-fav-stop-lines="${this.esc(lines.join(','))}" aria-pressed="${isFav}" title="${this.esc(label)}" aria-label="${this.esc(label)}">${isFav ? '★' : '☆'}</button>`;
    },

    handleSearchFavToggle(btn) {
      if (!btn) return false;
      const lineId = btn.getAttribute('data-fav-line-id');
      if (lineId) {
        this.toggleFavoriteLine(lineId);
        const isFav = this.isFavoriteLine(lineId);
        const label = window.TransitUtils.t(isFav ? 'line.favRemoveTitle' : 'line.favAddTitle');
        btn.classList.toggle('is-favorite', isFav);
        btn.setAttribute('aria-pressed', String(isFav));
        btn.setAttribute('title', label);
        btn.setAttribute('aria-label', label);
        btn.textContent = isFav ? '★' : '☆';
        return true;
      }
      const stopId = btn.getAttribute('data-fav-stop-id');
      if (stopId) {
        const stopName = btn.getAttribute('data-fav-stop-name') || '';
        const rawLines = (btn.getAttribute('data-fav-stop-lines') || '').split(',').filter(Boolean);
        const lines = this.resolveStopServingLines(stopId, rawLines);
        this.toggleFavoriteStop(stopId, stopName, lines);
        this.syncStopFavButtons();
        return true;
      }
      return false;
    },

    handleFavoritesGridAction(e) {
      const onboardBtn = e.target.closest('[data-fav-onboard]');
      if (onboardBtn) {
        e.preventDefault(); e.stopPropagation();
        const mode = onboardBtn.getAttribute('data-fav-onboard');
        if (mode === 'nearby') { this.handleNearbyStopsRequest(); return true; }
        if (mode === 'home' || mode === 'work') {
          this._pendingFavAlias = { aliasType: mode };
          this.renderLandingFavorites({ reuseCache: true });
        }
        const heroInput = document.getElementById('landing-hero-search-input');
        if (heroInput) {
          heroInput.scrollIntoView?.({ behavior: this._preferredScrollBehavior?.() || 'smooth', block: 'center' });
          heroInput.focus?.();
        }
        return true;
      }

      const moveBtn = e.target.closest('[data-fav-move]');
      if (moveBtn) {
        e.preventDefault(); e.stopPropagation();
        this.moveFavoriteStop(moveBtn.getAttribute('data-stop-id'), moveBtn.getAttribute('data-fav-move') === 'up' ? -1 : 1);
        return true;
      }

      const aliasToggle = e.target.closest('.btn-fav-alias-toggle');
      if (aliasToggle) {
        e.preventDefault(); e.stopPropagation();
        const stopId = aliasToggle.getAttribute('data-stop-id');
        this._editingFavAliasStopId = this._editingFavAliasStopId === stopId ? null : stopId;
        this.renderLandingFavorites({ reuseCache: true });
        if (this._editingFavAliasStopId) {
          document.querySelector(`#landing-favorites-grid .landing-fav-alias-input[data-stop-id="${stopId.replace(/"/g, '\\"')}"]`)?.focus?.();
        }
        return true;
      }

      const presetBtn = e.target.closest('[data-alias-preset]');
      if (presetBtn) {
        e.preventDefault(); e.stopPropagation();
        const stopId = presetBtn.getAttribute('data-stop-id');
        const preset = presetBtn.getAttribute('data-alias-preset');
        this.setFavoriteStopAlias(stopId, preset === 'clear' ? { alias: '', aliasType: '' } : { aliasType: preset, alias: '' });
        return true;
      }

      const saveBtn = e.target.closest('[data-alias-save]');
      if (saveBtn) {
        e.preventDefault(); e.stopPropagation();
        const stopId = saveBtn.getAttribute('data-alias-save');
        const val = String(saveBtn.closest('.landing-fav-alias-editor')?.querySelector('.landing-fav-alias-input')?.value || '').trim();
        this.setFavoriteStopAlias(stopId, val ? { alias: val, aliasType: 'custom' } : { alias: '', aliasType: '' });
        return true;
      }

      const cancelBtn = e.target.closest('[data-alias-cancel]');
      if (cancelBtn) {
        e.preventDefault(); e.stopPropagation();
        this._editingFavAliasStopId = null;
        this.renderLandingFavorites({ reuseCache: true });
        return true;
      }

      if (e.target.closest('.landing-fav-alias-editor')) { e.stopPropagation(); return true; }
      return false;
    }
  });
})();
