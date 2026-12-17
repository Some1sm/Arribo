import { ArriboI18n } from '../../i18n/i18n.js';
import { TransitUtils } from '../../shared/utils.js';

const NETWORK_MAP_FILTER_COLLATOR = typeof Intl !== 'undefined' && typeof Intl.Collator === 'function'
  ? new Intl.Collator(undefined, { numeric: true })
  : null;

export const landingCatalogMethods = {
  _foldSearchText(s) {
    return String(s || '').normalize('NFD').replace(/[\u0300-\u036f]/g, '').toLowerCase();
  },

  _computeLineSearchKeys(l) {
    const code = this._foldSearchText(l.code || String(l.id));
    return {
      code,
      codeCompact: code.replace(/[^a-z0-9]/g, ''),
      name: this._foldSearchText(l.name),
      agency: this._foldSearchText(l.agency)
    };
  },

  _rebuildCatalogCaches() {
    const availOps = Array.isArray(this.availableOperators) ? this.availableOperators : null;
    const availLines = Array.isArray(this.availableLines) ? this.availableLines : null;
    const catalogAll = Array.isArray(this.catalogAllLines) ? this.catalogAllLines : null;

    const ops = availOps
      ? availOps.map(o => ({ id: String(o.id), name: o.name || String(o.id), shortName: o.shortName || o.name || String(o.id), mode: o.mode || '', positions: o.positions || '', realtime: o.realtime || '', lineCount: Number(o.lineCount) || 0, attribution: typeof o.attribution === 'string' ? o.attribution : '' }))
      : [];
    const seenOpIds = new Set(ops.map(o => o.id));
    for (const l of availLines || []) {
      const id = l.agencyId || 'mataro';
      if (!seenOpIds.has(id)) {
        seenOpIds.add(id);
        ops.push({ id, name: l.agency || id, mode: l.mode || '' });
      }
    }
    this._cachedCatalogOperators = ops;
    this._cachedOpsAvailRef = availOps;
    this._cachedOpsAvailLen = availOps ? availOps.length : -1;
    this._cachedOpsLinesRef = availLines;
    this._cachedOpsLinesLen = availLines ? availLines.length : -1;

    const rail = (catalogAll || []).filter(l => l && l.lineRef && l.openable);
    const picker = [...(availLines || []), ...rail];
    this._cachedPickerLines = picker;
    this._cachedPickerAvailRef = availLines;
    this._cachedPickerAvailLen = availLines ? availLines.length : -1;
    this._cachedPickerCatalogRef = catalogAll;
    this._cachedPickerCatalogLen = catalogAll ? catalogAll.length : -1;

    const searchIndex = new WeakMap();
    for (const l of picker) {
      if (l && typeof l === 'object' && !searchIndex.has(l)) {
        searchIndex.set(l, this._computeLineSearchKeys(l));
      }
    }
    this._lineSearchIndex = searchIndex;
  },

  catalogOperators() {
    const availOps = Array.isArray(this.availableOperators) ? this.availableOperators : null;
    const availLines = Array.isArray(this.availableLines) ? this.availableLines : null;
    if (
      this._cachedCatalogOperators &&
      this._cachedOpsAvailRef === availOps &&
      this._cachedOpsAvailLen === (availOps ? availOps.length : -1) &&
      this._cachedOpsLinesRef === availLines &&
      this._cachedOpsLinesLen === (availLines ? availLines.length : -1)
    ) {
      return this._cachedCatalogOperators;
    }
    const ops = availOps
      ? availOps.map(o => ({ id: String(o.id), name: o.name || String(o.id), shortName: o.shortName || o.name || String(o.id), mode: o.mode || '', positions: o.positions || '', realtime: o.realtime || '', lineCount: Number(o.lineCount) || 0, attribution: typeof o.attribution === 'string' ? o.attribution : '' }))
      : [];
    const seenOpIds = new Set(ops.map(o => o.id));
    for (const l of availLines || []) {
      const id = l.agencyId || 'mataro';
      if (!seenOpIds.has(id)) {
        seenOpIds.add(id);
        ops.push({ id, name: l.agency || id, mode: l.mode || '' });
      }
    }
    this._cachedCatalogOperators = ops;
    this._cachedOpsAvailRef = availOps;
    this._cachedOpsAvailLen = availOps ? availOps.length : -1;
    this._cachedOpsLinesRef = availLines;
    this._cachedOpsLinesLen = availLines ? availLines.length : -1;
    return ops;
  },

  invalidateNetworkMapFilterCatalog() {
    this._networkMapFilterCatalog = null;
  },

  getNetworkMapFilterCatalog() {
    const availableLines = this.availableLines;
    const catalogAllLines = this.catalogAllLines;
    const availableOperators = this.availableOperators;
    const cached = this._networkMapFilterCatalog;
    if (
      cached
      && cached.availableLines === availableLines
      && cached.catalogAllLines === catalogAllLines
      && cached.availableOperators === availableOperators
    ) {
      return cached;
    }

    const opMap = new Map();
    for (const o of this.catalogOperators()) {
      if (o?.id && !opMap.has(o.id)) opMap.set(o.id, o.shortName || o.name || o.id);
    }

    const lines = [];
    const seenKeys = new Set();
    const sources = [availableLines, catalogAllLines];
    for (let s = 0; s < sources.length; s++) {
      const list = sources[s];
      if (!Array.isArray(list)) continue;
      for (let i = 0; i < list.length; i++) {
        const l = list[i];
        if (!l) continue;
        const agencyId = String(l.agencyId || 'mataro');
        if (!opMap.has(agencyId)) opMap.set(agencyId, String(l.agency || agencyId));
        const code = String(l.code || (l.id ? `L${l.id}` : '')).trim();
        if (!code) continue;
        const key = l.lineRef ? String(l.lineRef) : `${agencyId}:${code.toUpperCase()}`;
        if (seenKeys.has(key)) continue;
        seenKeys.add(key);
        const name = String(l.name || '');
        const agency = String(l.agency || opMap.get(agencyId) || agencyId);
        lines.push({
          key,
          code,
          name,
          agency,
          codeLower: code.toLowerCase(),
          nameLower: name.toLowerCase(),
          agencyLower: agency.toLowerCase(),
          keyLower: key.toLowerCase()
        });
      }
    }

    const ops = Array.from(opMap.entries(), ([id, name]) => ({
      id,
      name,
      idLower: id.toLowerCase(),
      nameLower: name.toLowerCase()
    }));

    if (NETWORK_MAP_FILTER_COLLATOR) {
      lines.sort((a, b) => NETWORK_MAP_FILTER_COLLATOR.compare(a.code, b.code));
    } else {
      lines.sort((a, b) => a.code.localeCompare(b.code, undefined, { numeric: true }));
    }

    const version = (this._networkMapFilterCatalogVersion || 0) + 1;
    this._networkMapFilterCatalogVersion = version;
    const index = {
      version,
      availableLines,
      catalogAllLines,
      availableOperators,
      ops,
      lines,
      lineKeys: seenKeys
    };
    this._networkMapFilterCatalog = index;
    return index;
  },

  linesByOperator(lines, ops = null) {
    const operators = Array.isArray(ops) ? ops : this.catalogOperators();
    if (!Array.isArray(lines) || lines.length === 0 || operators.length === 0) return [];
    const buckets = new Map();
    for (const l of lines) {
      const id = l.agencyId || 'mataro';
      let bucket = buckets.get(id);
      if (!bucket) {
        bucket = [];
        buckets.set(id, bucket);
      }
      bucket.push(l);
    }
    const groups = [];
    for (const op of operators) {
      const bucket = buckets.get(op.id);
      if (bucket && bucket.length > 0) {
        groups.push({ op, lines: bucket });
      }
    }
    return groups;
  },

  pickerLines() {
    const availLines = Array.isArray(this.availableLines) ? this.availableLines : null;
    const catalogAll = Array.isArray(this.catalogAllLines) ? this.catalogAllLines : null;
    if (
      this._cachedPickerLines &&
      this._cachedPickerAvailRef === availLines &&
      this._cachedPickerAvailLen === (availLines ? availLines.length : -1) &&
      this._cachedPickerCatalogRef === catalogAll &&
      this._cachedPickerCatalogLen === (catalogAll ? catalogAll.length : -1)
    ) {
      return this._cachedPickerLines;
    }
    const rail = (catalogAll || []).filter(l => l && l.lineRef && l.openable);
    const picker = [...(availLines || []), ...rail];
    this._cachedPickerLines = picker;
    this._cachedPickerAvailRef = availLines;
    this._cachedPickerAvailLen = availLines ? availLines.length : -1;
    this._cachedPickerCatalogRef = catalogAll;
    this._cachedPickerCatalogLen = catalogAll ? catalogAll.length : -1;
    return picker;
  },

  railCatalogLine(lineId) {
    if (!TransitUtils?.isRailLineId?.(lineId)) return undefined;
    const want = String(lineId).toLowerCase();
    const lines = this.catalogAllLines || [];
    const exact = lines.find(l => String(l.lineRef || '').toLowerCase() === want);
    if (exact) return exact;
    if (want.startsWith('gencat_bus:')) {
      const legacyCode = want.slice('gencat_bus:'.length);
      const matches = lines.filter(l => l && l.agencyId === 'gencat_bus' && String(l.code || '').toLowerCase() === legacyCode);
      if (matches.length === 1) return matches[0];
    }
    return undefined;
  },

  catalogLine(lineId) {
    const rail = this.railCatalogLine(lineId);
    if (rail) return rail;
    const want = String(lineId ?? '').replace(/^L/i, '').toLowerCase();
    return (this.availableLines || []).find(l => String(l.id).toLowerCase() === want || String(l.code || '').toLowerCase() === String(lineId ?? '').toLowerCase());
  },

  lineAttr(line) {
    return line ? ` data-line="${this.esc(TransitUtils?.lineKey?.(line) ?? '')}"` : '';
  },

  renderLandingHeader() {
    const countEl = document.getElementById('header-lines-count');
    if (countEl) countEl.textContent = ArriboI18n ? ArriboI18n.t('header.linesCount', { n: this.pickerLines().length }) : `${this.pickerLines().length} línies`;
    const ops = this.catalogOperators();
    this.renderLandingFeatures(ops);
    TransitUtils?.renderFooterSources?.(ops);
    if (ops.length <= 1) return;
    const short = o => o.shortName || o.name;
    const t = (key, vars) => (ArriboI18n ? ArriboI18n.t(key, vars) : key);
    const set = (id, text) => { const el = document.getElementById(id); if (el) el.textContent = text; };
    const eyebrowOps = ops.slice(0, 4).map(short).join(' · ') + (ops.length > 4 ? ` +${ops.length - 4}` : '');
    set('landing-hero-eyebrow', t('hero.eyebrow.multi', { ops: eyebrowOps }));
    const hasRail = ops.some(o => o.mode && o.mode !== 'bus');
    set('landing-hero-title', t(hasRail ? 'hero.title.trains' : 'hero.title.lines'));
    const openableCount = this.pickerLines().length;
    set('landing-hero-subtitle', t('hero.subtitle.multi', { n: openableCount || this.catalogLineTotal(ops), ops: ops.length }));
    set('header-city-pill', t('header.pill.multi'));
    if (!this.activeLineId) {
      document.title = t(hasRail ? 'title.trains' : 'title.lines');
    }
  },

  catalogLineTotal(ops) {
    const counted = ops.reduce((n, o) => n + (o.lineCount || 0), 0);
    return counted || (this.catalogAllLines || this.availableLines || []).length;
  },

  renderLandingFeatures(ops) {
    const t = (key, vars) => (ArriboI18n ? ArriboI18n.t(key, vars) : key);
    const list = names => (ArriboI18n ? ArriboI18n.list(names) : names.join(', '));
    const short = o => o.shortName || o.name;
    const set = (id, text) => { const el = document.getElementById(id); if (el) el.textContent = text; };
    if (!ops.length) return;
    const names = ops.map(short);
    const shown = names.length > 6 ? [...names.slice(0, 5), t('feat.lines.more', { n: names.length - 5 })] : names;
    set('feat-lines-title', t('feat.lines.title', { n: this.catalogLineTotal(ops) }));
    set('feat-lines-desc', t('feat.lines.desc', { n: ops.length, ops: list(shown) }));
    const of = kind => ops.filter(o => (o.realtime || (o.id === 'mataro' ? 'gps' : '')) === kind).map(short);
    const parts = [];
    for (const kind of ['gps', 'positions', 'estimated', 'predicted']) {
      const k = of(kind);
      if (k.length) parts.push(t(`feat.rt.${kind}`, { ops: list(k) }));
    }
    set('feat-rt-title', t('feat.rt.title'));
    set('feat-rt-desc', parts.join('. ') + (parts.length ? '.' : ''));
    const ttOnly = of('timetable');
    set('feat-tt-title', t('feat.tt.title'));
    set('feat-tt-desc', t('feat.tt.desc') + (ttOnly.length ? ' ' + t('feat.tt.only', { ops: list(ttOnly) }) : ''));
    set('feat-alerts-title', t('feat.alerts.title'));
    set('feat-alerts-desc', t('feat.alerts.desc'));
  },

  applyCatalog() {
    this._rebuildCatalogCaches();
    this.invalidateNetworkMapFilterCatalog();
    this.renderLandingHeader();
    TransitUtils?.applyLineColors?.(this.catalogAllLines || this.availableLines || []);
    this.networkMap?.setTrainCatalog?.(this.catalogAllLines || []);
    this.renderLandingFilterTabs();
    this.renderPickerFilterTabs();
    this.loadNetworkRailRoutes();
    const filterMenu = typeof document !== 'undefined' ? document.getElementById('network-map-filter-menu') : null;
    if (filterMenu && !filterMenu.hidden) {
      this.renderNetworkMapFilterBody();
    }
  },

  async loadNetworkRailRoutes() {
    if (!this.networkMap || this._railRoutesLoaded || this._railRoutesLoading) return;
    this._railRoutesLoading = true;
    try {
      const res = await fetch('/api/network/rail-routes?enc=1', { headers: { Accept: 'application/json' } });
      const json = res.ok ? await res.json() : null;
      if (json?.success && Array.isArray(json.lines) && json.lines.length) {
        this.networkMap?.setRailRoutes?.(json.lines);
        this._railRoutesLoaded = true;
      }
    } catch {
      // Cosmetic: the map works without the paths.
    } finally {
      this._railRoutesLoading = false;
    }
  },

  renderLandingLines() {
    const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);

    const container = document.getElementById('landing-lines-container');
    if (!container) return;

    const { q, matches: filterFn } = this._buildLineSearchMatcher(this.landingSearch);

    const linesToRender = this.pickerLines().filter(filterFn);
    const lineName = (l) => (l.lineRef ? String(l.name || '').replace(/\s+-\s*|\s*-\s+/g, ' – ') : l.name);
    const GROUP_PREVIEW = 8;

    let stopsToRender = [];
    if (q && Array.isArray(this.landingSearchResults)) {
      stopsToRender = this.landingSearchResults.filter(r => !r.isLine && (r.type === 'stop' || r.stopId));
      if (!this.showTrainsInUI) {
        stopsToRender = stopsToRender.filter(r => !(r.isTrain || r.mode === 'rail'));
      }
    }

    if (linesToRender.length === 0 && stopsToRender.length === 0) {
      container.innerHTML = `
        <div class="empty-state">
          <div class="empty-state-title">${this.esc(t('landing.noResults'))}</div>
          <div class="empty-state-text">${this.esc(t('landing.noResultsHint', { q: this.landingSearch }))}</div>
        </div>
      `;
      return;
    }

    let html = '';
    for (const { op, lines } of this.linesByOperator(linesToRender)) {
      const groupId = `op:${op.id}`;
      const collapsed = q.length < 2 && lines.length > GROUP_PREVIEW && !this.expandedGroups.has(groupId);
      const shown = collapsed ? lines.slice(0, GROUP_PREVIEW) : lines;
      html += `
        <div class="landing-group-section">
          <div class="landing-group-header">
            <h2>${this.esc(op.name)}</h2>
            <span class="landing-group-badge">${this.esc(t(lines.length === 1 ? 'landing.linesOne' : 'landing.linesMany', { n: lines.length }))}</span>
          </div>
          <div class="landing-lines-grid">
            ${shown.map(l => {
              const openId = l.lineRef || l.id;
              const isFav = this.isFavoriteLine(openId);
              const favTitle = t(isFav ? 'line.favRemoveTitle' : 'line.favAddTitle');
              const dirCount = l.lineRef ? (l.mode || t('common.train')) : (l.directions ? t('common.directions', { n: l.directions.length }) : t('common.inService'));
              return `
                <div class="landing-line-card" data-line-id="${this.esc(openId)}">
                  <button type="button" class="landing-line-card-main" data-line-id="${this.esc(openId)}" title="${this.esc(t('landing.followLine', { code: l.code }))}">
                    <span class="landing-line-badge"${this.lineAttr(l)}>${this.esc(l.code)}</span>
                    <span class="landing-line-info">
                      <span class="landing-line-title">${this.esc(lineName(l))}</span>
                      <span class="landing-line-operator">
                        <span>${this.esc(l.agency || op.name)}</span>
                        <span>•</span>
                        <span>${this.esc(dirCount)}</span>
                      </span>
                    </span>
                  </button>
                  <button type="button" class="btn-line-card-fav${isFav ? ' is-favorite' : ''}" data-fav-line-id="${this.esc(openId)}" aria-pressed="${isFav}" title="${this.esc(favTitle)}" aria-label="${this.esc(favTitle)}">${isFav ? '★' : '☆'}</button>
                  <span class="landing-line-arrow" aria-hidden="true">
                    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6"/></svg>
                  </span>
                </div>
              `;
            }).join('')}
          </div>
          ${collapsed ? `<button type="button" class="btn btn-secondary btn-sm btn-expand-landing-group" data-group-id="${this.esc(groupId)}">${this.esc(t('landing.showAllLines', { n: lines.length }))}</button>` : ''}
        </div>
      `;
    }

    if (stopsToRender.length > 0) {
      html += `
        <div class="landing-group-section">
          <div class="landing-group-header">
            <h2>${this.esc(t('landing.stopsFound'))}</h2>
            <span class="landing-group-badge">${this.esc(t(stopsToRender.length === 1 ? 'landing.stopsOne' : 'landing.stopsMany', { n: stopsToRender.length }))}</span>
          </div>
          <div class="landing-lines-grid">
            ${stopsToRender.map(s => {
              return `
                <button type="button" class="landing-line-card landing-stop-card" data-stop-id="${this.esc(s.stopId || s.code)}" data-stop-name="${this.esc(s.stopName || s.name)}" data-line-id="${this.esc(s.lineId || '1')}" data-lat="${this.esc(TransitUtils.formatCoordAttr(s.lat))}" data-lon="${this.esc(TransitUtils.formatCoordAttr(s.lon))}" title="${this.esc(t('landing.seeArrivals', { stop: s.stopName || s.name }))}">
                  <span class="landing-line-badge"${this.lineAttr(this.catalogLine(s.lineId || s.lineCode))}>${this.esc(s.lineCode || 'Bus')}</span>
                  <span class="landing-line-info">
                    <span class="landing-line-title">${this.esc(s.stopName || s.name)}</span>
                    <span class="landing-line-operator">
                      <span>${this.esc(s.zone || 'Mataró Urbà')}${s.code && !s.isTrain ? ` • ${this.esc(t('landing.codeLabel', { code: s.code }))}` : ''}</span>
                      ${s.directionText ? `<span>• ${this.esc(s.directionText)}</span>` : ''}
                    </span>
                  </span>
                  <span class="landing-line-arrow" aria-hidden="true">
                    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><polyline points="9 18 15 12 9 6"/></svg>
                  </span>
                </button>
              `;
            }).join('')}
          </div>
        </div>
      `;
    }

    container.innerHTML = html;
  }
};
