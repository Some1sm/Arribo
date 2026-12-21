/* global TransitApp, CANONICAL_BUS_ICON_SVG */
(() => {
  'use strict';
  const PREPARED = Symbol('preparedDisruption');
  const PREPARED_LIST = Symbol('preparedDisruptionList');
  const CACHE_TTL_MS = 60000;
  const RAIL_AGENCIES = new Set(['renfe_rodalies', 'fgc', 'tmb_metro', 'tram']);

  function normAgency(raw) {
    const s = String(raw || '').trim().toLowerCase();
    return s === 'rodalies' || s === 'renfe' ? 'renfe_rodalies' : (s === 'mataro_bus' || s === 'matarobus' ? 'mataro' : s);
  }

  function normCode(agencyId, raw) {
    const s = String(raw || '').trim().toUpperCase();
    return agencyId === 'mataro' ? s.replace(/^L(?=[1-8]$)/, '') : s;
  }

  function parseTarget(lineId, meta) {
    const raw = String(lineId || '').trim();
    if (!raw) return null;
    const i = raw.indexOf(':');
    const agencyId = normAgency(i > 0 ? (meta?.agencyId || raw.slice(0, i)) : (meta?.agencyId || 'mataro'));
    const code = normCode(agencyId, i > 0 ? (raw.slice(i + 1) || meta?.code) : (meta?.code || raw));
    return agencyId && code ? { agencyId, code } : null;
  }

  function extractMeta(d) {
    let agencyId = normAgency(d?.agencyId);
    if (!agencyId) {
      const c = String(d?.affectedCities || d?.agency || '').toLowerCase();
      agencyId = /matar[oó]|avanza/.test(c) ? 'mataro' : (/rodalies|renfe/.test(c) ? 'renfe_rodalies' : (/\bfgc\b|ferrocarrils/.test(c) ? 'fgc' : (/\btram\b/.test(c) ? 'tram' : (/metro|\btmb\b/.test(c) ? 'tmb_metro' : (/moventis/.test(c) ? 'moventis' : (/sagal[eé]s/.test(c) ? 'sagales' : (/\bamb\b/.test(c) ? 'amb' : '')))))));
      if (!agencyId && Array.isArray(d?.linesAffected) && d.linesAffected.length && d.linesAffected.every(x => /^L?[1-8]$/i.test(String(x || '').trim()))) agencyId = 'mataro';
    }
    const rawLines = Array.isArray(d?.linesAffected) && d.linesAffected.length
      ? d.linesAffected
      : (typeof d?.affectedLines === 'string' && d.affectedLines && !/informaci[oó]n?\s+general/i.test(d.affectedLines) ? d.affectedLines.replace(/…$/, '').split(/,\s*/) : []);
    const lineCodes = new Set();
    for (const item of rawLines) {
      const n = normCode(agencyId, item);
      if (n) lineCodes.add(n);
    }
    return { agencyId, lineCodes };
  }

  function matchesTarget(meta, target) {
    if (!meta || !target || !meta.agencyId || meta.agencyId !== target.agencyId) return false;
    if (meta.lineCodes.has(target.code)) return true;
    if (target.agencyId === 'moventis') {
      const compact = target.code.replace(/[^A-Z0-9]/g, '');
      for (const c of meta.lineCodes) if (c.replace(/[^A-Z0-9]/g, '') === compact) return true;
    }
    return false;
  }

  function getContextTarget(app, lineIdOverride) {
    const lId = lineIdOverride !== undefined ? lineIdOverride : app.activeLineId;
    if (!lId) return null;
    const meta = String(lId) === String(app.activeLineId) && app.activeLineData ? app.activeLineData : (app.catalogLine?.(lId) || app.railCatalogLine?.(lId));
    return parseTarget(lId, meta);
  }

  function getFavTargets(app) {
    const targets = [], seen = new Set();
    for (const f of (app.favoriteLines || [])) {
      const t = f?.id ? parseTarget(f.id, f) : null;
      if (t && !seen.has(`${t.agencyId}:${t.code}`)) { seen.add(`${t.agencyId}:${t.code}`); targets.push(t); }
    }
    return targets;
  }

  function matchOne(d, target) {
    return Boolean(d && target && matchesTarget(d[PREPARED]?.meta || extractMeta(d), target));
  }

  function matchFavs(d, favs) {
    return Boolean(d && favs?.length && favs.some(t => matchesTarget(d[PREPARED]?.meta || extractMeta(d), t)));
  }

  function countScopes(app, prepared, currentTarget) {
    const favs = getFavTargets(app);
    let current = 0, favorites = 0;
    for (const d of prepared) {
      if (currentTarget && matchOne(d, currentTarget)) current++;
      if (favs.length && matchFavs(d, favs)) favorites++;
    }
    return { current, favorites, all: prepared.length };
  }

  Object.assign(TransitApp.prototype, {
    _clearDisruptionsSearchDebounce() {
      if (this._disruptionsSearchTimer) { clearTimeout(this._disruptionsSearchTimer); this._disruptionsSearchTimer = null; }
    },

    _bindDisruptionsScopeTabs() {
      const tablist = document.getElementById('disruptions-scope-tabs');
      if (!tablist || tablist._bound) return;
      tablist._bound = true;
      tablist.addEventListener('click', (e) => {
        const btn = e.target?.closest?.('.disruptions-scope-tab');
        if (btn && !btn.hidden) { e.preventDefault(); this.setDisruptionsScope(btn.getAttribute('data-scope') || 'all'); }
      });
      tablist.addEventListener('keydown', (e) => {
        const tabs = Array.from(tablist.querySelectorAll('.disruptions-scope-tab')).filter(b => !b.hidden);
        const idx = tabs.indexOf(e.target?.closest?.('.disruptions-scope-tab'));
        const next = idx < 0 || tabs.length < 2 ? -1 : ({ ArrowRight: (idx + 1) % tabs.length, ArrowLeft: (idx - 1 + tabs.length) % tabs.length, Home: 0, End: tabs.length - 1 }[e.key] ?? -1);
        if (next < 0) return;
        e.preventDefault();
        tabs[next].focus();
        this.setDisruptionsScope(tabs[next].getAttribute('data-scope') || 'all');
      });
    },

    _prepareDisruptions(disruptions) {
      if (!Array.isArray(disruptions) || !disruptions.length) return [];
      if (disruptions[PREPARED_LIST]) return disruptions;
      const prepared = [];
      for (const d of disruptions) {
        if (!d) continue;
        if (d[PREPARED]) { prepared.push(d); continue; }
        if (!this.isDisruptionActive(d)) continue;
        const title = this.decodeHtml(d.title);
        const affectedCities = d.affectedCities ? this.decodeHtml(String(d.affectedCities).trim()) : '';
        const affectedLines = d.affectedLines ? this.decodeHtml(d.affectedLines) : '';
        const affectedStops = d.affectedStops ? this.decodeHtml(d.affectedStops) : '';
        const description = this.decodeHtml(d.description);
        const meta = extractMeta(d);
        const searchLines = Array.isArray(d.linesAffected) && d.linesAffected.length ? d.linesAffected.join(' ') : affectedLines;
        const searchText = [title, affectedLines, searchLines, affectedCities, description].join('\0').toLowerCase();
        const isRail = d.mode === 'rail' || d.mode === 'metro' || d.mode === 'tram' || RAIL_AGENCIES.has(meta.agencyId) || /\b(rodalies|renfe|fgc|tram|metro)\b/i.test(`${affectedCities} ${title}`);
        const iconSvg = isRail ? '<svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="4" y="3" width="16" height="16" rx="2"/><path d="M4 11h16M12 3v8m-4 8-2 3m10 0-2-3"/></svg>' : CANONICAL_BUS_ICON_SVG;
        const opLabel = affectedCities || (meta.agencyId === 'mataro' || /^L[1-8]\b/i.test(affectedLines) ? 'Mataró Bus' : '');
        const langAttr = /\b(circulaci[oó]n|ferroviaria|tramo|mediante|servicios de la l[ií]nea|hasta nuevo aviso)\b/i.test(`${title} ${description}`) ? ' lang="es"' : '';
        const isInfo = String(d.severity || '').toLowerCase() === 'info';
        const cardHtml = `<div class="${isInfo ? 'disruption-item-card is-info' : 'disruption-item-card'}">`
          + `<div class="disruption-header-row"><span class="disruption-title"${langAttr}>${isInfo ? 'ℹ️' : '⚠️'} ${this.esc(title)}</span>${opLabel ? `<span class="disruption-tag">${this.esc(opLabel)}</span>` : ''}</div>`
          + `${d.affectedLines ? `<div class="disruption-lines-badge">${iconSvg} ${this.esc(affectedLines)}</div>` : ''}${d.affectedStops ? `<div class="disruption-affected-stops">🚏 ${this.esc(affectedStops)}</div>` : ''}`
          + `<div class="disruption-body-text"${langAttr}>${this.esc(description)}</div></div>`;
        prepared.push({ ...d, [PREPARED]: { searchText, cardHtml, meta } });
      }
      prepared[PREPARED_LIST] = true;
      return prepared;
    },

    updateHeaderIncidentsBadge(count = this._activeIncidentsCount) {
      if (typeof count === 'number' && Number.isFinite(count)) this._activeIncidentsCount = Math.max(0, Math.round(count));
      const n = Number.isFinite(this._activeIncidentsCount) ? this._activeIncidentsCount : 0;
      const chipCount = document.getElementById('incidents-count-text');
      if (chipCount) chipCount.textContent = n > 0 ? window.TransitUtils.t('banner.noticesCount', { n }, `Avisos (${n})`) : window.TransitUtils.t('banner.notices', null, 'Avisos');
      document.getElementById('btn-open-incidents')?.classList?.toggle?.('has-alerts', n > 0);
    },

    async refreshIncidentsBadge({ force = false } = {}) {
      if (!force && this._disruptionsCache && (Date.now() - this._disruptionsCache.at) < CACHE_TTL_MS) {
        this.updateHeaderIncidentsBadge(this._disruptionsCache.prepared.length);
        return this._disruptionsCache.prepared;
      }
      if (this._incidentsBadgePromise && !force) return this._incidentsBadgePromise;
      const req = this._disruptionsBadgeReq || (this._disruptionsBadgeReq = this._createRequest());
      const p = req.json('/api/disruptions').then((res) => {
        const prepared = this._prepareDisruptions(Array.isArray(res?.disruptions) ? res.disruptions : []);
        this._disruptionsCache = { at: Date.now(), prepared };
        this.updateHeaderIncidentsBadge(prepared.length);
        return prepared;
      }).catch(() => null).finally(() => { if (this._incidentsBadgePromise === p) this._incidentsBadgePromise = null; });
      this._incidentsBadgePromise = p;
      return p;
    },

    renderDisruptionsScopeTabs(prepared = this._lastDisruptions || []) {
      if (!document.getElementById('disruptions-scope-tabs')) return;
      const currentTarget = this._disruptionsContextTarget || null;
      const counts = countScopes(this, prepared, currentTarget);
      const activeScope = this._disruptionsScope || 'all';
      for (const [id, scope, key, fb, count, hidden] of [
        ['disruptions-tab-current', 'current', 'disruptions.tabCurrent', 'Línia actual', counts.current, !currentTarget],
        ['disruptions-tab-favorites', 'favorites', 'disruptions.tabFavorites', 'Preferides', counts.favorites, false],
        ['disruptions-tab-all', 'all', 'disruptions.tabAll', 'Tots', counts.all, false]
      ]) {
        const btn = document.getElementById(id);
        if (!btn) continue;
        btn.hidden = hidden;
        const selected = activeScope === scope && !hidden;
        btn.classList?.toggle?.('active', selected);
        btn.setAttribute('aria-selected', String(selected));
        btn.setAttribute('tabindex', selected ? '0' : '-1');
        btn.innerHTML = `<span>${this.esc(window.TransitUtils.t(key, null, fb))}</span><span class="disruptions-scope-count">${count}</span>`;
      }
    },

    setDisruptionsScope(scope) {
      const allowed = scope === 'current' || scope === 'favorites' || scope === 'all' ? scope : 'all';
      this._disruptionsScope = (allowed === 'current' && !this._disruptionsContextTarget) ? 'all' : allowed;
      const prepared = Array.isArray(this._lastDisruptions) ? this._lastDisruptions : [];
      this.renderDisruptionsScopeTabs(prepared);
      this.renderDisruptionsList(prepared, document.getElementById('disruptions-search-input')?.value || '');
    },

    async openDisruptionsModal(filterQuery = '', opts = null) {
      const options = (filterQuery && typeof filterQuery === 'object') ? filterQuery : (opts && typeof opts === 'object' ? opts : {});
      const query = (filterQuery && typeof filterQuery === 'object') ? String(options.query || '') : String(filterQuery || '');
      const backdrop = document.getElementById('disruptions-modal-backdrop');
      const container = document.getElementById('disruptions-list-container');
      const searchInput = document.getElementById('disruptions-search-input');
      if (!backdrop || !container) return;

      this._disruptionsContextTarget = getContextTarget(this, options.lineId !== undefined ? options.lineId : this.activeLineId);
      const hasTabs = Boolean(document.getElementById('disruptions-scope-tabs'));
      const explicitScope = options.scope === 'current' || options.scope === 'favorites' || options.scope === 'all' ? options.scope : null;

      this._clearDisruptionsSearchDebounce();
      this._openModalBackdrop(backdrop, searchInput);
      if (searchInput && query) searchInput.value = query;

      const reqId = (this._disruptionsReq = (this._disruptionsReq || 0) + 1);
      if (!this._disruptionsReqHandle) this._disruptionsReqHandle = this._createRequest();
      try {
        this._lastRenderedDisruptionCards = null;
        container.innerHTML = `<div class="u-state-box">${this.esc(window.TransitUtils.t('app.disruptionsLoading'))}</div>`;
        const res = await this._disruptionsReqHandle.json('/api/disruptions');
        if (reqId !== this._disruptionsReq) return;
        const apiDisruptions = res.disruptions || [];
        const activeTarget = getContextTarget(this, this.activeLineId);
        const railAlerts = (this.activeLineId && Array.isArray(this.activeLineData?.railAlerts))
          ? this.activeLineData.railAlerts.map(a => {
              const lines = Array.isArray(a.lines) && a.lines.length ? a.lines : (this.activeLineData?.code ? [this.activeLineData.code] : (activeTarget?.code ? [activeTarget.code] : []));
              return { title: a.header || a.title || '', description: a.description || '', agencyId: a.agencyId || activeTarget?.agencyId || '', linesAffected: lines, affectedLines: lines.join(', '), affectedCities: this.activeLineData?.agency || '', severity: a.severity || 'warning', url: a.url || '', active: true };
            })
          : [];
        const seenKeys = new Set(railAlerts.map(a => `${a.title}|${a.description}`));
        const merged = [...railAlerts];
        for (const d of apiDisruptions) {
          const k = `${d.title || ''}|${d.description || ''}`;
          if (!seenKeys.has(k)) { seenKeys.add(k); merged.push(d); }
        }
        const disruptions = this._prepareDisruptions(merged);
        this._lastDisruptions = disruptions;
        this._disruptionsCache = { at: Date.now(), prepared: disruptions };
        this.updateHeaderIncidentsBadge(disruptions.length);

        const counts = countScopes(this, disruptions, this._disruptionsContextTarget);
        this._disruptionsScope = explicitScope
          ? ((explicitScope === 'current' && !this._disruptionsContextTarget) ? 'all' : explicitScope)
          : (hasTabs ? (this._disruptionsContextTarget ? 'current' : (counts.favorites > 0 ? 'favorites' : 'all')) : 'all');
        this.renderDisruptionsScopeTabs(disruptions);
        this.renderDisruptionsList(disruptions, searchInput ? searchInput.value : '');

        if (searchInput) {
          searchInput.oninput = (e) => {
            const val = e.target.value;
            this._clearDisruptionsSearchDebounce();
            if (!String(val || '').trim()) { this.renderDisruptionsList(disruptions, val); return; }
            this._disruptionsSearchTimer = setTimeout(() => {
              this._disruptionsSearchTimer = null;
              if (reqId !== this._disruptionsReq || !backdrop.classList.contains('active')) return;
              this.renderDisruptionsList(disruptions, val);
            }, 120);
          };
        }
      } catch (err) {
        if (err?.name === 'AbortError' || reqId !== this._disruptionsReq) return;
        this._lastRenderedDisruptionCards = null;
        container.innerHTML = `<div class="u-state-box">${this.esc(window.TransitUtils.t('app.disruptionsError', { err: err.message }))}</div>`;
      }
    },

    renderDisruptionsList(disruptions, query = '') {
      const container = document.getElementById('disruptions-list-container');
      if (!container) return;
      const prepared = this._prepareDisruptions(disruptions);
      const scope = this._disruptionsScope || 'all';
      let scoped = prepared, favTargets = null;
      if (scope === 'current' && this._disruptionsContextTarget) scoped = prepared.filter(d => matchOne(d, this._disruptionsContextTarget));
      else if (scope === 'favorites') { favTargets = getFavTargets(this); scoped = favTargets.length ? prepared.filter(d => matchFavs(d, favTargets)) : []; }
      const q = (query || '').toLowerCase().trim();
      const filtered = q ? scoped.filter(d => d[PREPARED].searchText.includes(q)) : scoped;

      if (!filtered.length) {
        this._lastRenderedDisruptionCards = null;
        this._lastRenderedDisruptionsContainer = container;
        const emptyKey = !q && scope === 'current' ? 'disruptions.emptyCurrent'
          : (!q && scope === 'favorites' ? (favTargets?.length === 0 ? 'disruptions.emptyNoFavorites' : 'disruptions.emptyFavorites') : 'app.disruptionsEmpty');
        container.innerHTML = `<div class="u-state-box">${this.esc(window.TransitUtils.t(emptyKey))}</div>`;
        return;
      }
      const prev = this._lastRenderedDisruptionCards;
      if (this._lastRenderedDisruptionsContainer === container && Array.isArray(prev) && prev.length === filtered.length && filtered.every((d, i) => d[PREPARED].cardHtml === prev[i])) return;
      const cardHtmls = filtered.map(d => d[PREPARED].cardHtml);
      container.innerHTML = cardHtmls.join('');
      this._lastRenderedDisruptionCards = cardHtmls;
      this._lastRenderedDisruptionsContainer = container;
    }
  });
})();
