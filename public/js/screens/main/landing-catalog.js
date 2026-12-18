/* global TransitApp, NETWORK_MAP_FILTER_COLLATOR */
(() => {
  'use strict';

  function buildCatalogOperatorsCache(app, availOps, availLines) {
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
    app._cachedCatalogOperators = ops;
    app._cachedOpsAvailRef = availOps;
    app._cachedOpsAvailLen = availOps ? availOps.length : -1;
    app._cachedOpsLinesRef = availLines;
    app._cachedOpsLinesLen = availLines ? availLines.length : -1;
    return ops;
  }

  Object.assign(TransitApp.prototype, {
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
    this._cachedCatalogOperators = null;
    this._cachedPickerLines = null;
    this.catalogOperators();
    const picker = this.pickerLines();
    const searchIndex = new WeakMap();
    for (const l of picker) {
      if (l && typeof l === 'object' && !searchIndex.has(l)) {
        searchIndex.set(l, this._computeLineSearchKeys(l));
      }
    }
    this._lineSearchIndex = searchIndex;
    this._ensureCatalogLineMaps(true);
    this._ensureAvailableLineMap(true);
  },

  _ensureCatalogLineMaps(force = false) {
    const catalogAll = Array.isArray(this.catalogAllLines) ? this.catalogAllLines : null;
    const len = catalogAll ? catalogAll.length : -1;
    if (!force && this._catalogLineById && this._gencatBusByCode && this._catalogMapsRef === catalogAll && this._catalogMapsLen === len) return;
    const catalogLineById = new Map();
    const gencatBusByCode = new Map();
    for (const l of catalogAll || []) {
      if (!l) continue;
      const ref = String(l.lineRef || '').toLowerCase();
      if (ref && !catalogLineById.has(ref)) catalogLineById.set(ref, l);
      if (l.agencyId === 'gencat_bus') {
        const code = String(l.code || '').toLowerCase();
        gencatBusByCode.set(code, gencatBusByCode.has(code) ? null : l);
      }
    }
    this._catalogLineById = catalogLineById;
    this._gencatBusByCode = gencatBusByCode;
    this._catalogMapsRef = catalogAll;
    this._catalogMapsLen = len;
  },

  _ensureAvailableLineMap(force = false) {
    const availLines = Array.isArray(this.availableLines) ? this.availableLines : null;
    const len = availLines ? availLines.length : -1;
    if (!force && this._availableLineByKey && this._availableMapRef === availLines && this._availableMapLen === len) return;
    const availableLineByKey = new Map();
    for (let i = 0; i < (availLines ? availLines.length : 0); i++) {
      const l = availLines[i];
      if (!l) continue;
      const idKey = `id:${String(l.id).toLowerCase()}`;
      if (!availableLineByKey.has(idKey)) availableLineByKey.set(idKey, { line: l, idx: i });
      const codeKey = `code:${String(l.code || '').toLowerCase()}`;
      if (!availableLineByKey.has(codeKey)) availableLineByKey.set(codeKey, { line: l, idx: i });
    }
    this._availableLineByKey = availableLineByKey;
    this._availableMapRef = availLines;
    this._availableMapLen = len;
  },

  catalogOperators() {
    const availOps = Array.isArray(this.availableOperators) ? this.availableOperators : null;
    const availLines = Array.isArray(this.availableLines) ? this.availableLines : null;
    if (this._cachedCatalogOperators && this._cachedOpsAvailRef === availOps && this._cachedOpsAvailLen === (availOps ? availOps.length : -1) && this._cachedOpsLinesRef === availLines && this._cachedOpsLinesLen === (availLines ? availLines.length : -1)) {
      return this._cachedCatalogOperators;
    }
    return buildCatalogOperatorsCache(this, availOps, availLines);
  },

  invalidateNetworkMapFilterCatalog() { this._networkMapFilterCatalog = null; },

  getNetworkMapFilterCatalog() {
    const { availableLines, catalogAllLines, availableOperators, _networkMapFilterCatalog: cached } = this;
    if (cached && cached.availableLines === availableLines && cached.catalogAllLines === catalogAllLines && cached.availableOperators === availableOperators) return cached;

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
    if (!window.TransitUtils?.isRailLineId?.(lineId)) return undefined;
    this._ensureCatalogLineMaps();
    const want = String(lineId).toLowerCase();
    const exact = this._catalogLineById.get(want);
    if (exact) return exact;
    if (want.startsWith('gencat_bus:')) {
      const legacyCode = want.slice('gencat_bus:'.length);
      const match = this._gencatBusByCode.get(legacyCode);
      if (match) return match;
    }
    return undefined;
  },

  catalogLine(lineId) {
    const rail = this.railCatalogLine(lineId);
    if (rail) return rail;
    this._ensureAvailableLineMap();
    const raw = String(lineId ?? '').toLowerCase();
    const want = raw.replace(/^l/, '');
    const byId = this._availableLineByKey.get(`id:${want}`);
    const byCode = this._availableLineByKey.get(`code:${raw}`);
    if (byId && byCode) return byId.idx <= byCode.idx ? byId.line : byCode.line;
    return (byId || byCode)?.line;
  },

  lineAttr(line) {
    return line ? ` data-line="${this.esc(window.TransitUtils?.lineKey?.(line) ?? '')}"` : '';
  },

  renderLandingHeader() {
    // Header pill: every line the app follows (Mataró's and the train lines).
    const countEl = document.getElementById('header-lines-count');
    if (countEl) countEl.textContent = window.ArriboI18n ? window.ArriboI18n.t('header.linesCount', { n: this.pickerLines().length }) : `${this.pickerLines().length} línies`;
    const ops = this.catalogOperators();
    this.renderLandingFeatures(ops);
    window.TransitUtils?.renderFooterSources?.(ops);
    if (ops.length <= 1) return;
    const short = o => o.shortName || o.name;
    const set = (id, text) => { const el = document.getElementById(id); if (el) el.textContent = text; };
    // Several operators: a count that stays true as operators are added; the
    // feature cards below say what kind of live data each one has.
    const eyebrowOps = ops.slice(0, 4).map(short).join(' · ') + (ops.length > 4 ? ` +${ops.length - 4}` : '');
    set('landing-hero-eyebrow', window.TransitUtils.t('hero.eyebrow.multi', { ops: eyebrowOps }));
    const hasRail = ops.some(o => o.mode && o.mode !== 'bus');
    set('landing-hero-title', window.TransitUtils.t(hasRail ? 'hero.title.trains' : 'hero.title.lines'));
    const openableCount = this.pickerLines().length;
    set('landing-hero-subtitle', window.TransitUtils.t('hero.subtitle.multi', { n: openableCount || this.catalogLineTotal(ops), ops: ops.length }));
    set('header-city-pill', window.TransitUtils.t('header.pill.multi'));
    if (!this.activeLineId) {
      document.title = window.TransitUtils.t(hasRail ? 'title.trains' : 'title.lines');
    }
  },

  catalogLineTotal(ops) {
    const counted = ops.reduce((n, o) => n + (o.lineCount || 0), 0);
    return counted || (this.catalogAllLines || this.availableLines || []).length;
  },

  renderLandingFeatures(ops) {
    const i18n = window.ArriboI18n;
    const list = names => (i18n ? i18n.list(names) : names.join(', '));
    const short = o => o.shortName || o.name;
    const set = (id, text) => { const el = document.getElementById(id); if (el) el.textContent = text; };
    if (!ops.length) return;
    const names = ops.map(short);
    const shown = names.length > 6 ? [...names.slice(0, 5), window.TransitUtils.t('feat.lines.more', { n: names.length - 5 })] : names;
    set('feat-lines-title', window.TransitUtils.t('feat.lines.title', { n: this.catalogLineTotal(ops) }));
    set('feat-lines-desc', window.TransitUtils.t('feat.lines.desc', { n: ops.length, ops: list(shown) }));
    const of = kind => ops.filter(o => (o.realtime || (o.id === 'mataro' ? 'gps' : '')) === kind).map(short);
    const parts = [];
    for (const kind of ['gps', 'positions', 'estimated', 'predicted']) {
      const k = of(kind);
      if (k.length) parts.push(window.TransitUtils.t(`feat.rt.${kind}`, { ops: list(k) }));
    }
    set('feat-rt-title', window.TransitUtils.t('feat.rt.title'));
    set('feat-rt-desc', parts.join('. ') + (parts.length ? '.' : ''));
    const ttOnly = of('timetable');
    set('feat-tt-title', window.TransitUtils.t('feat.tt.title'));
    set('feat-tt-desc', window.TransitUtils.t('feat.tt.desc') + (ttOnly.length ? ' ' + window.TransitUtils.t('feat.tt.only', { ops: list(ttOnly) }) : ''));
    set('feat-alerts-title', window.TransitUtils.t('feat.alerts.title'));
    set('feat-alerts-desc', window.TransitUtils.t('feat.alerts.desc'));
  },

  applyCatalog() {
    this._rebuildCatalogCaches();
    this.invalidateNetworkMapFilterCatalog();
    this.renderLandingHeader();
    window.TransitUtils?.applyLineColors?.(this.catalogAllLines || this.availableLines || []);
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
  }
  });
})();
