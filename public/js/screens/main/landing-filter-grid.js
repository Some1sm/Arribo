/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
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

  renderLandingLines() {

    const container = document.getElementById('landing-lines-container');
    if (!container) return;

    // NOTE: the L1…L8 filter tabs deliberately do NOT narrow this list. They
    // drive the network map (applyLandingFilterToNetworkMap); the card grid is
    // the full catalogue: Mataró's lines and every train line the line view
    // can open (pickerLines), grouped by operator.
    const { q, matches: filterFn } = this._buildLineSearchMatcher(this.landingSearch);

    const linesToRender = this.pickerLines().filter(filterFn);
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
                      <span>${this.esc(s.zone || 'Mataró Urbà')}${s.code && !s.isTrain ? ` • ${this.esc(window.TransitUtils.t('landing.codeLabel', { code: s.code }))}` : ''}</span>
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
  });
})();
