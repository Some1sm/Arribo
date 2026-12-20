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
    const id = this._foldSearchText(l.id == null ? '' : String(l.id));
    return { code, codeCompact: code.replace(/[^a-z0-9]/g, ''), id, idCompact: id.replace(/[^a-z0-9]/g, ''), name: this._foldSearchText(l.name), agency: this._foldSearchText(l.agency) };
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
    const loc = { en: 'en-GB', es: 'es-ES' }[window.ArriboI18n?.lang] || 'ca-ES';
    const pickerCountFmt = this.pickerLines().length.toLocaleString(loc);
    if (countEl) countEl.textContent = window.ArriboI18n ? window.ArriboI18n.t('header.linesCount', { n: pickerCountFmt }) : `${pickerCountFmt} línies`;
    const ops = this.catalogOperators();
    this.renderLandingFeatures(ops);
    window.TransitUtils?.renderFooterSources?.(ops);
    if (!this.activeLineId) this.updateDocumentTitle?.();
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
      this._railRoutesReq = this._railRoutesReq || this._createRequest();
      const json = await this._railRoutesReq.json('/api/network/rail-routes?enc=1', { headers: { Accept: 'application/json' } });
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

  landingFilterOpKey(filter) {
    const f = String(filter || 'all');
    if (f === 'all' || f.startsWith('mode:') || f.startsWith('op:')) return f;
    const i = f.indexOf(':');
    return i > 0 ? `op:${f.slice(0, i)}` : 'op:mataro';
  },

  renderLandingOpLinePillsHtml(lineItems) {
    const pill = i => {
      const on = i.value === this.landingFilter;
      return `<button type="button" class="pill${on ? ' is-active' : ''}" aria-pressed="${on}" data-filter="${this.esc(i.value)}" title="${this.esc(i.line?.name || i.label)}">${this.esc(i.label)}</button>`;
    };
    const q = (this.landingOpLineQuery || '').trim().toLowerCase();
    const filtered = q
      ? lineItems.filter(i => i.label.toLowerCase().includes(q) || String(i.line?.name || '').toLowerCase().includes(q))
      : lineItems;
    if (filtered.length === 0) {
      return `<span class="landing-op-empty">${this.esc(window.TransitUtils.t('filter.noMatchingLines', null, 'Cap línia trobada'))}</span>`;
    }
    const COLLAPSE_MAX = 24;
    const expanded = Boolean(this.landingOpLinesExpanded) || Boolean(q) || filtered.length <= COLLAPSE_MAX;
    let shown = expanded ? filtered : filtered.slice(0, COLLAPSE_MAX);
    if (!expanded && this.landingFilter && !shown.some(i => i.value === this.landingFilter)) {
      const activeItem = filtered.find(i => i.value === this.landingFilter);
      if (activeItem) shown = [activeItem, ...shown.filter(x => x !== activeItem).slice(0, COLLAPSE_MAX - 1)];
    }
    let html = shown.map(pill).join('');
    if (!q && filtered.length > COLLAPSE_MAX) {
      const remaining = filtered.length - shown.length;
      const label = expanded
        ? window.TransitUtils.t('filter.showFewerLines', null, 'Mostra menys')
        : window.TransitUtils.t('filter.showAllLines', { n: remaining }, `+${remaining} més`);
      html += `<button type="button" class="pill landing-op-more-btn" data-op-lines-toggle="1">${this.esc(label)}</button>`;
    }
    return html;
  },

  updateLandingOpLinePills() {
    const host = document.querySelector('#landing-filter-tabs .landing-op-subdock-pills');
    if (!host || !Array.isArray(this._landingOpLineItems)) return;
    host.innerHTML = this.renderLandingOpLinePillsHtml(this._landingOpLineItems);
  },

  syncLandingOpRowOverflow(dock = document.getElementById('landing-filter-tabs')) {
    if (!dock) return;
    const wrap = dock.querySelector?.('.landing-op-row-wrap');
    const row = wrap?.querySelector?.('.landing-op-row');
    if (!wrap || !row) return;
    const pills = typeof row.querySelectorAll === 'function' ? Array.from(row.querySelectorAll('.pill')) : [];
    if (!pills.length) return;

    const clearPill = (pill) => {
      pill.inert = false;
      pill.removeAttribute?.('tabindex');
      pill.removeAttribute?.('aria-hidden');
      pill.classList?.remove?.('is-clipped');
    };

    const isCollapsedWithToggle = Boolean(
      wrap.classList?.contains?.('has-toggle') && !wrap.classList?.contains?.('is-expanded')
    );
    if (!isCollapsedWithToggle || typeof row.getBoundingClientRect !== 'function') {
      pills.forEach(clearPill);
      return;
    }

    const rowRect = row.getBoundingClientRect();
    if (!rowRect || !(rowRect.width > 0)) {
      pills.forEach(clearPill);
      return;
    }

    const activeEl = document.activeElement;
    let clippedActivePill = false;
    for (const pill of pills) {
      const rect = typeof pill.getBoundingClientRect === 'function' ? pill.getBoundingClientRect() : null;
      const isOverflowing = Boolean(rect && rect.width > 0 && rect.right > rowRect.right + 1);
      if (isOverflowing) {
        if (activeEl && (activeEl === pill || pill.contains?.(activeEl))) {
          clippedActivePill = true;
        }
        pill.inert = true;
        pill.setAttribute?.('tabindex', '-1');
        pill.setAttribute?.('aria-hidden', 'true');
        pill.classList?.add?.('is-clipped');
      } else {
        clearPill(pill);
      }
    }

    if (clippedActivePill) {
      const toggleBtn = dock.querySelector?.('[data-op-row-toggle]');
      if (toggleBtn && typeof toggleBtn.focus === 'function') {
        try {
          toggleBtn.focus({ preventScroll: true });
        } catch {
          try { toggleBtn.focus(); } catch { /* ignore focus errors */ }
        }
      }
    }
  },

  renderLandingFilterTabs({ focusToggle = false } = {}) {
    const dock = document.getElementById('landing-filter-tabs');
    if (!dock) return;
    const activeEl = document.activeElement;
    const activeInsideDock = Boolean(
      activeEl && typeof dock.contains === 'function' && dock.contains(activeEl)
    );
    const hadRowToggleFocus = Boolean(
      activeInsideDock && (
        activeEl.getAttribute?.('data-op-row-toggle') !== null
        || activeEl.closest?.('[data-op-row-toggle]')
      )
    );
    const hadLinesToggleFocus = Boolean(
      activeInsideDock && !hadRowToggleFocus && (
        activeEl.getAttribute?.('data-op-lines-toggle') !== null
        || activeEl.closest?.('[data-op-lines-toggle]')
      )
    );
    const activeFilterEl = activeInsideDock && !hadRowToggleFocus && !hadLinesToggleFocus
      ? (activeEl.getAttribute?.('data-filter') !== null ? activeEl : activeEl.closest?.('[data-filter]'))
      : null;
    const prevFilterValue = activeFilterEl?.getAttribute?.('data-filter') ?? null;
    const lines = this.pickerLines();
    const ops = this.catalogOperators().filter(o => lines.some(l => (l.agencyId || 'mataro') === o.id));
    const value = l => String(l.lineRef || l.id);
    const modeOf = l => l.mode || (l.agencyId === 'renfe_rodalies' || l.agencyId === 'fgc' ? 'rail' : 'bus');
    const items = [{ value: 'all', label: window.TransitUtils.t('filter.allLines', { n: lines.length }, `Totes les línies (${lines.length})`) }];
    const modeDefs = [
      { id: 'rail', label: window.TransitUtils.t('filter.modeRail', null, '🚆 Tren') },
      { id: 'metro', label: window.TransitUtils.t('filter.modeMetro', null, '🚇 Metro') },
      { id: 'tram', label: window.TransitUtils.t('filter.modeTram', null, '🚊 Tramvia') },
      { id: 'bus', label: window.TransitUtils.t('filter.modeBus', null, '🚌 Bus') }
    ];
    for (const m of modeDefs) {
      if (lines.some(l => modeOf(l) === m.id)) {
        items.push({ value: `mode:${m.id}`, label: m.label });
      }
    }
    let lineItems = [];
    if (ops.length > 1) {
      ops.forEach(o => items.push({ value: `op:${o.id}`, label: o.shortName || o.name }));
      // The operator or mode picked (directly or through one of its lines) shows its lines too.
      const f = this.landingFilter || 'all';
      if (f.startsWith('mode:')) {
        const pickedMode = f.slice(5);
        if (pickedMode !== 'bus') {
          lineItems = lines.filter(l => modeOf(l) === pickedMode).map(l => ({ value: value(l), label: l.code || String(l.id), line: l }));
        }
      } else {
        const picked = f.startsWith('op:') ? f.slice(3)
          : (lines.find(l => value(l) === f)?.agencyId || (lines.some(l => value(l) === f) ? 'mataro' : null));
        if (picked) lineItems = lines.filter(l => (l.agencyId || 'mataro') === picked).map(l => ({ value: value(l), label: l.code || String(l.id), line: l }));
      }
    } else {
      lineItems = lines.map(l => ({ value: value(l), label: l.code || String(l.id), line: l }));
    }
    lineItems.sort((a, b) => a.label.localeCompare(b.label, undefined, { numeric: true, sensitivity: 'base' }));
    this._landingOpLineItems = lineItems;
    const all = [...items, ...lineItems];
    if (!all.some(i => i.value === this.landingFilter)) this.landingFilter = 'all';
    const pill = i => {
      const on = i.value === this.landingFilter;
      return `<button type="button" class="pill${on ? ' is-active' : ''}" aria-pressed="${on}" data-filter="${this.esc(i.value)}">${this.esc(i.label)}</button>`;
    };
    const showSearch = lineItems.length > 24;
    const subDock = lineItems.length
      ? `<div class="landing-op-subdock${this.landingOpLinesExpanded ? ' is-expanded' : ''}">` +
          (showSearch
            ? `<div class="landing-op-subdock-bar"><input type="search" class="landing-op-filter-input" data-op-line-filter="1" value="${this.esc(this.landingOpLineQuery || '')}" placeholder="${this.esc(window.TransitUtils.t('filter.searchLines', { n: lineItems.length }, `Filtrar línies (${lineItems.length})…`))}" aria-label="${this.esc(window.TransitUtils.t('filter.searchLines', { n: lineItems.length }, `Filtrar línies (${lineItems.length})…`))}"></div>`
            : '') +
          `<div class="landing-op-subdock-pills">${this.renderLandingOpLinePillsHtml(lineItems)}</div>` +
        '</div>'
      : '';
    const opRowExpanded = Boolean(this.landingOpRowExpanded);
    const hasRowToggle = items.length > 6;
    const expandLabel = opRowExpanded
      ? window.TransitUtils.t('filter.lessOperators', null, 'Mostra menys operadors')
      : window.TransitUtils.t('filter.moreOperators', null, 'Mostra tots els operadors');
    const rowToggleHtml = hasRowToggle
      ? `<button type="button" class="pill landing-op-row-toggle" data-op-row-toggle="1" aria-expanded="${opRowExpanded}" aria-label="${this.esc(expandLabel)}" title="${this.esc(expandLabel)}"><svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9"/></svg></button>`
      : '';
    dock.innerHTML = `<div class="landing-op-row-wrap${opRowExpanded ? ' is-expanded' : ''}${hasRowToggle ? ' has-toggle' : ''}"><div class="landing-op-row">${items.map(pill).join('')}</div>${rowToggleHtml}</div>${subDock}`;
    const overlayOpen = Boolean(hasRowToggle && opRowExpanded);
    dock.classList?.toggle?.('is-op-expanded', overlayOpen);
    document.querySelector?.('.landing-hero-card')?.classList?.toggle?.('is-op-expanded', overlayOpen);
    this.syncLandingOpRowOverflow(dock);

    const focusEl = (el) => {
      if (!el || typeof el.focus !== 'function') return;
      try {
        el.focus({ preventScroll: true });
      } catch {
        try { el.focus(); } catch { /* ignore focus errors */ }
      }
    };
    if (focusToggle || hadRowToggleFocus) {
      focusEl(dock.querySelector?.('[data-op-row-toggle]'));
    } else if (hadLinesToggleFocus) {
      focusEl(dock.querySelector?.('[data-op-lines-toggle]'));
    } else if (prevFilterValue !== null) {
      const pills = typeof dock.querySelectorAll === 'function' ? Array.from(dock.querySelectorAll('[data-filter]')) : [];
      const matchingPill = pills.find((el) => el.getAttribute?.('data-filter') === prevFilterValue);
      if (matchingPill && !matchingPill.inert && !matchingPill.classList?.contains?.('is-clipped')) {
        focusEl(matchingPill);
      } else {
        focusEl(dock.querySelector?.('[data-op-row-toggle]'));
      }
    }

    if (!this._opRowOutsideBound && typeof document.addEventListener === 'function') {
      this._opRowOutsideBound = true;
      window.TransitUtils?.OverlayCoordinator?.register?.('landing-op-row', {
        isOpen: () => Boolean(this.landingOpRowExpanded),
        close: () => {
          if (!this.landingOpRowExpanded) return;
          this.landingOpRowExpanded = false;
          this.renderLandingFilterTabs();
        }
      });
      document.addEventListener('click', (ev) => {
        if (!this.landingOpRowExpanded) return;
        const filterEl = document.getElementById('landing-filter-tabs');
        if (filterEl && typeof filterEl.contains === 'function' && !filterEl.contains(ev.target)) {
          this.landingOpRowExpanded = false;
          this.renderLandingFilterTabs();
        }
      });
      document.addEventListener('keydown', (ev) => {
        if (ev.key === 'Escape' && this.landingOpRowExpanded) {
          if (ev.defaultPrevented || window.TransitUtils?.ModalFocusManager?.isOpen?.()) return;
          ev.preventDefault?.();
          if (typeof ev.stopPropagation === 'function') ev.stopPropagation();
          this.landingOpRowExpanded = false;
          this.renderLandingFilterTabs({ focusToggle: true });
        }
      });
    }
    if (!this._opRowResizeBound && typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
      this._opRowResizeBound = true;
      window.addEventListener('resize', () => {
        this.syncLandingOpRowOverflow();
      });
    }
  },

  renderPickerFilterTabs() {
    const dock = document.getElementById('line-picker-filter-tabs');
    if (!dock) return;
    const lines = this.pickerLines();
    const ops = this.catalogOperators().filter(o => lines.some(l => (l.agencyId || 'mataro') === o.id));
    const items = [{ value: 'all', label: window.TransitUtils.t('picker.allLines') }];
    if (ops.length > 1) ops.forEach(o => items.push({ value: `op:${o.id}`, label: o.name }));
    else lines.forEach(l => items.push({ value: String(l.id), label: l.code || String(l.id) }));
    if (!items.some(i => i.value === (this.linePickerFilter || 'all'))) this.linePickerFilter = 'all';
    const current = this.linePickerFilter || 'all';
    const expanded = Boolean(this.linePickerOpRowExpanded);
    const hasToggle = items.length > 6;
    const pill = i => { const on = i.value === current; return `<button type="button" class="pill${on ? ' is-active' : ''}" aria-pressed="${on}" data-city="${this.esc(i.value)}">${this.esc(i.label)}</button>`; };
    const lbl = window.TransitUtils.t(expanded ? 'filter.lessOperators' : 'filter.moreOperators', null, expanded ? 'Mostra menys operadors' : 'Mostra tots els operadors');
    const toggle = hasToggle ? `<button type="button" class="pill landing-op-row-toggle" data-picker-op-toggle="1" aria-expanded="${expanded}" aria-label="${this.esc(lbl)}" title="${this.esc(lbl)}"><svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9"/></svg></button>` : '';
    dock.innerHTML = `<div class="landing-op-row-wrap${expanded ? ' is-expanded' : ''}${hasToggle ? ' has-toggle' : ''}"><div class="landing-op-row">${items.map(pill).join('')}</div>${toggle}</div>`;
    dock.classList?.toggle?.('is-op-expanded', Boolean(hasToggle && expanded));
    this.syncLandingOpRowOverflow?.(dock);
  },

  renderLandingLines() {

    const container = document.getElementById('landing-lines-container');
    if (!container) return;

    // Narrow the card grid by both the active filter pill (operator/mode/line) and the search box.
    const { q, matches: filterFn } = this._buildLineSearchMatcher(this.landingSearch);
    const f = this.landingFilter || 'all';
    const modeOf = l => l.mode || (l.agencyId === 'renfe_rodalies' || l.agencyId === 'fgc' ? 'rail' : 'bus');
    const matchTab = l => f === 'all' || (f.startsWith('mode:') ? modeOf(l) === f.slice(5) : (f.startsWith('op:') ? (l.agencyId || 'mataro') === f.slice(3) : String(l.lineRef || l.id) === f));
    const linesToRender = this.pickerLines().filter(l => matchTab(l) && filterFn(l));
    // Renfe's route names keep their file's padding ("Molins de Rei -Maçanet").
    const lineName = (l) => (l.lineRef ? String(l.name || '').replace(/\s+-\s*|\s*-\s+/g, ' – ') : l.name);
    const GROUP_PREVIEW = 8;
    const GROUP_BATCH_SIZE = 40;
    const expandedGroups = this.expandedGroups || (this.expandedGroups = new Set());
    const groupLimits = this.landingGroupLimits || (this.landingGroupLimits = new Map());
    if (this._lastLandingRenderQuery !== q) {
      groupLimits.clear();
      this._lastLandingRenderQuery = q;
    }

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
          <div class="empty-state-title">${this.esc(window.TransitUtils.t('landing.noResults'))}</div>
          <div class="empty-state-text">${this.esc(window.TransitUtils.t('landing.noResultsHint', { q: this.landingSearch }))}</div>
        </div>
      `;
      return;
    }

    let html = '';
    // One group per operator, in catalog order.
    for (const { op, lines } of this.linesByOperator(linesToRender)) {
      const groupId = `op:${op.id}`;
      const collapsed = q.length < 2 && !expandedGroups.has(groupId) && lines.length > GROUP_PREVIEW;
      const limit = collapsed ? GROUP_PREVIEW : (groupLimits.get(groupId) || GROUP_BATCH_SIZE);
      const shown = lines.length > limit ? lines.slice(0, limit) : lines;
      const remaining = lines.length - shown.length;
      const expandLabel = collapsed && lines.length <= GROUP_BATCH_SIZE ? window.TransitUtils.t('landing.showAllLines', { n: lines.length }) : window.TransitUtils.t('landing.showMoreLines', { n: remaining });
      html += `
        <div class="landing-group-section">
          <div class="landing-group-header">
            <h2>${this.esc(op.name)}</h2>
            <span class="landing-group-badge">${this.esc(window.TransitUtils.t(lines.length === 1 ? 'landing.linesOne' : 'landing.linesMany', { n: lines.length }))}</span>
          </div>
          <div class="landing-lines-grid">
            ${shown.map(l => {
              // Train lines open by their lineRef ("renfe_rodalies:R1"), as in the line picker.
              const openId = l.lineRef || l.id;
              const isFav = this.isFavoriteLine(openId);
              const favTitle = window.TransitUtils.t(isFav ? 'line.favRemoveTitle' : 'line.favAddTitle');
              const dirCount = l.lineRef ? (l.mode || window.TransitUtils.t('common.train')) : (l.directions ? window.TransitUtils.t('common.directions', { n: l.directions.length }) : window.TransitUtils.t('common.inService'));
              return `
                <div class="landing-line-card" data-line-id="${this.esc(openId)}">
                  <button type="button" class="landing-line-card-main" data-line-id="${this.esc(openId)}" title="${this.esc(window.TransitUtils.t('landing.followLine', { code: l.code }))}">
                    <span class="landing-line-badge"${this.lineAttr(l)}>${this.esc(l.code)}</span>
                    <span class="landing-line-info">
                      <span class="landing-line-title">${this.esc(String(lineName(l) || '').replace(/\bSant Vicenc\b/g, 'Sant Vicenç').replace(/\bCircuït\b/g, 'Circuit').replace(/\s+-(?=\S)/g, ' – '))}</span>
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
          ${remaining > 0 ? `<button type="button" class="btn btn-secondary btn-sm btn-expand-landing-group" data-group-id="${this.esc(groupId)}">${this.esc(expandLabel)}</button>` : ''}
        </div>
      `;
    }

    if (stopsToRender.length > 0) {
      html += `
        <div class="landing-group-section">
          <div class="landing-group-header">
            <h2>${this.esc(window.TransitUtils.t('landing.stopsFound'))}</h2>
            <span class="landing-group-badge">${this.esc(window.TransitUtils.t(stopsToRender.length === 1 ? 'landing.stopsOne' : 'landing.stopsMany', { n: stopsToRender.length }))}</span>
          </div>
          <div class="landing-lines-grid">
            ${stopsToRender.map(s => {
              return `
                <button type="button" class="landing-line-card landing-stop-card" data-stop-id="${this.esc(s.stopId || s.code)}" data-stop-name="${this.esc(s.stopName || s.name)}" data-line-id="${this.esc(s.lineId || '1')}" data-lat="${this.esc(window.TransitUtils.formatCoordAttr(s.lat))}" data-lon="${this.esc(window.TransitUtils.formatCoordAttr(s.lon))}" title="${this.esc(window.TransitUtils.t('landing.seeArrivals', { stop: s.stopName || s.name }))}">
                  <span class="landing-line-badge"${this.lineAttr(this.catalogLine(s.lineId || s.lineCode))}>${this.esc(s.lineCode || 'Bus')}</span>
                  <span class="landing-line-info">
                    <span class="landing-line-title">${this.esc(s.stopName || s.name)}</span>
                    <span class="landing-line-operator">
                      <span>${this.esc(s.zone || window.TransitUtils.t('landing.defaultZone'))}${s.code && !s.isTrain ? ` • ${this.esc(window.TransitUtils.t('landing.codeLabel', { code: s.code }))}` : ''}</span>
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
  },

  renderLinePickerHeader(precomputed = null) {
    const lines = precomputed?.lines || this.pickerLines();
    const groups = precomputed?.groups || this.linesByOperator(lines);
    const ops = groups.map(g => g.op);
    if (ops.length <= 1) return;
    const set = (id, text) => { const el = document.getElementById(id); if (el) el.textContent = text; };
    set('line-picker-badge', window.TransitUtils.t('picker.allNetworks'));
    set('line-picker-title', window.TransitUtils.t('picker.headerTitle'));
    set('line-picker-subtitle', window.TransitUtils.t('picker.headerSubtitle', { n: lines.length, m: ops.length, ops: ops.map(o => o.name).join(', ') }));
    const input = document.getElementById('line-picker-search-input');
    if (input) input.placeholder = window.TransitUtils.t('picker.headerSearch');
  },

  closeLinePicker() {
    this.cancelLinePickerDebounce();
    this._closeModalBackdrop(document.getElementById('line-picker-modal-backdrop'));
  },

  renderLinePicker(precomputed = null) {
    const container = document.getElementById('line-picker-container');
    if (!container) return;

    const { q, matches: matchesQuery } = this._buildLineSearchMatcher(this.linePickerSearch);
    const cityFilter = this.linePickerFilter || 'all';
    const GROUP_PREVIEW = 8;
    const expandedGroups = this.linePickerExpandedGroups || (this.linePickerExpandedGroups = new Set());

    let groups;
    if (precomputed?.groups && !q && cityFilter === 'all') {
      groups = precomputed.groups;
    } else {
      const filterFn = (l) => {
        if (cityFilter.startsWith('op:')) {
          if ((l.agencyId || 'mataro') !== cityFilter.slice(3)) return false;
        } else if (cityFilter !== 'all') {
          const matchId = String(l.id).toLowerCase() === cityFilter.toLowerCase() ||
                          String(l.code).toLowerCase() === `l${cityFilter}`.toLowerCase();
          if (!matchId) return false;
        }
        return matchesQuery(l);
      };

      const sourceLines = precomputed?.lines || this.pickerLines();
      const linesToRender = sourceLines.filter(filterFn);

      if (linesToRender.length === 0) {
        container.innerHTML = `
          <div class="empty-state">
            <div class="empty-state-title">${this.esc(window.TransitUtils.t('picker.noLines'))}</div>
            <div class="empty-state-text">${this.esc(window.TransitUtils.t('picker.noLinesHint'))}</div>
          </div>
        `;
        return;
      }

      groups = this.linesByOperator(linesToRender, precomputed?.ops || null);
    }

    if (groups.length === 0) {
      container.innerHTML = `
        <div class="empty-state">
          <div class="empty-state-title">${this.esc(window.TransitUtils.t('picker.noLines'))}</div>
          <div class="empty-state-text">${this.esc(window.TransitUtils.t('picker.noLinesHint'))}</div>
        </div>
      `;
      return;
    }

    // One group per operator, in catalog order; scales to any number of lines.
    container.innerHTML = groups.map(({ op, lines }) => {
      const groupId = `op:${op.id}`;
      const collapsed = cityFilter === 'all' && q.length < 2 && lines.length > GROUP_PREVIEW && !expandedGroups.has(groupId);
      const shown = collapsed ? lines.slice(0, GROUP_PREVIEW) : lines;
      return `
      <div class="line-category-group" data-group-id="${this.esc(groupId)}">
        <div class="line-category-title">
          <span>${this.esc(op.name)} (${lines.length})</span>
        </div>
        <div class="line-grid">
          ${shown.map(l => {
            const openId = l.lineRef || l.id;
            const isActive = String(openId).toLowerCase() === String(this.activeLineId).toLowerCase();
            return `
              <button type="button" class="line-grid-card ${isActive ? 'active' : ''}" data-line-id="${this.esc(openId)}"${isActive ? ' aria-current="true"' : ''}>
                <span class="line-card-left">
                  <span class="line-card-badge"${this.lineAttr(l)}>${this.esc(l.code)}</span>
                  <span class="line-card-details">
                    <span class="line-card-name">${this.esc(l.code)}: ${this.esc(l.name)}</span>
                    <span class="line-card-sub">
                      <span>${this.esc(l.agency || op.name)}</span>
                      <span>•</span>
                      <span>${this.esc(String(l.mode || '').toLowerCase() === 'rail' ? window.TransitUtils.t('common.train') : (l.directions ? window.TransitUtils.t('common.directions', { n: l.directions.length }) : (l.mode || window.TransitUtils.t('common.inService'))))}</span>
                    </span>
                  </span>
                </span>
                <span class="line-card-arrow" aria-hidden="true">➔</span>
              </button>
            `;
          }).join('')}
        </div>
        ${collapsed ? `<button type="button" class="btn btn-secondary btn-sm btn-expand-picker-group" data-group-id="${this.esc(groupId)}">${this.esc(window.TransitUtils.t('landing.showAllLines', { n: lines.length }))}</button>` : ''}
      </div>
    `;
    }).join('');
  },

  setupLinePicker() {
    const pickerContainer = document.getElementById('line-picker-container');
    pickerContainer?.addEventListener('click', (e) => {
      const expandBtn = e.target.closest('.btn-expand-picker-group');
      if (expandBtn) {
        e.preventDefault();
        const gId = expandBtn.getAttribute('data-group-id');
        if (gId) {
          if (!this.linePickerExpandedGroups) this.linePickerExpandedGroups = new Set();
          this.linePickerExpandedGroups.add(gId);
          const GROUP_PREVIEW = 8;
          const mutate = () => this.renderLinePicker();
          const fallbackTarget = () => {
            const groupEl = Array.from(pickerContainer.querySelectorAll?.('.line-category-group') || [])
              .find(el => el.getAttribute?.('data-group-id') === gId);
            const groupCards = groupEl ? Array.from(groupEl.querySelectorAll?.('.line-grid-card') || []) : [];
            return groupCards[GROUP_PREVIEW]
              || groupCards[0]
              || pickerContainer.querySelector?.('.line-grid-card')
              || document.getElementById('line-picker-search-input');
          };
          const mfm = window.TransitUtils?.ModalFocusManager;
          if (typeof mfm?.preserveFocus === 'function') {
            mfm.preserveFocus(pickerContainer, mutate, fallbackTarget);
          } else {
            mutate();
          }
        }
        return;
      }
      const card = e.target.closest('.line-grid-card');
      if (card) {
        e.preventDefault();
        const lineId = card.getAttribute('data-line-id');
        if (lineId) {
          this.closeLinePicker();
          this.switchLine(lineId);
        }
      }
    });

    document.getElementById('open-line-picker-btn')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.openLinePicker();
    });

    document.getElementById('line-selector-current-info')?.addEventListener('click', (e) => {
      if (e.target.closest('a')) {
        return; // Allow clicking links inside (e.g. PDF link) without opening picker
      }
      e.preventDefault();
      this.openLinePicker();
    });

    document.getElementById('line-picker-close-btn')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.closeLinePicker();
    });

    document.getElementById('line-picker-modal-backdrop')?.addEventListener('click', (e) => {
      if (e.target.id === 'line-picker-modal-backdrop') {
        this.closeLinePicker();
      }
    });

    const input = document.getElementById('line-picker-search-input');
    if (input) {
      input.addEventListener('input', () => {
        this.linePickerSearch = input.value;
        this.cancelLinePickerDebounce();
        if (!input.value.trim()) {
          this.renderLinePicker();
          return;
        }
        this.linePickerDebounceTimer = setTimeout(() => {
          this.linePickerDebounceTimer = null;
          this.renderLinePicker();
        }, 120);
      });
    }

    const filterTabsContainer = document.getElementById('line-picker-filter-tabs');
    if (filterTabsContainer) {
      filterTabsContainer.addEventListener('wheel', (e) => {
        if (e.deltaY !== 0) {
          e.preventDefault();
          filterTabsContainer.scrollLeft += e.deltaY;
        }
      }, { passive: false });
    }

    // The dock is rebuilt from the catalog (renderPickerFilterTabs): one delegated listener.
    filterTabsContainer?.addEventListener('click', (e) => {
      if (e.target.closest('[data-picker-op-toggle]')) { e.preventDefault(); this.linePickerOpRowExpanded = !this.linePickerOpRowExpanded; this.renderPickerFilterTabs(); return; }
      const tab = e.target.closest('[data-city]');
      if (!tab) return;
      e.preventDefault();
      this.cancelLinePickerDebounce();
      this.linePickerFilter = tab.getAttribute('data-city') || 'all';
      const wasExp = Boolean(this.linePickerOpRowExpanded);
      this.linePickerOpRowExpanded = false;
      if (wasExp) this.renderPickerFilterTabs(); else filterTabsContainer.querySelectorAll('[data-city]').forEach(t => { const on = t === tab; t.classList.toggle('is-active', on); t.setAttribute('aria-pressed', String(on)); });
      this.renderLinePicker();
    });

    document.addEventListener('keydown', (e) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        this.openLinePicker();
      }
    });
  }
  });
})();
