import { ArriboI18n } from '../../i18n/i18n.js';
import { TransitUtils } from '../../shared/utils.js';

export const landingFiltersMethods = {
  landingFilterOpKey(filter) {
    const f = String(filter || 'all');
    if (f === 'all' || f.startsWith('mode:') || f.startsWith('op:')) return f;
    const i = f.indexOf(':');
    return i > 0 ? `op:${f.slice(0, i)}` : 'op:mataro';
  },

  renderLandingOpLinePillsHtml(lineItems) {
    const t = (k, v, fb) => (ArriboI18n ? ArriboI18n.t(k, v) : fb);
    const pill = i => {
      const on = i.value === this.landingFilter;
      return `<button type="button" class="pill${on ? ' is-active' : ''}" aria-pressed="${on}" data-filter="${this.esc(i.value)}" title="${this.esc(i.line?.name || i.label)}">${this.esc(i.label)}</button>`;
    };
    const q = (this.landingOpLineQuery || '').trim().toLowerCase();
    const filtered = q
      ? lineItems.filter(i => i.label.toLowerCase().includes(q) || String(i.line?.name || '').toLowerCase().includes(q))
      : lineItems;
    if (filtered.length === 0) {
      return `<span class="landing-op-empty">${this.esc(t('filter.noMatchingLines', null, 'Cap línia trobada'))}</span>`;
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
        ? t('filter.showFewerLines', null, 'Mostra menys')
        : t('filter.showAllLines', { n: remaining }, `+${remaining} més`);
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
    const t = (k, v, fb) => (ArriboI18n ? ArriboI18n.t(k, v) : fb);
    const lines = this.pickerLines();
    const ops = this.catalogOperators().filter(o => lines.some(l => (l.agencyId || 'mataro') === o.id));
    const value = l => String(l.lineRef || l.id);
    const modeOf = l => l.mode || (l.agencyId === 'renfe_rodalies' || l.agencyId === 'fgc' ? 'rail' : 'bus');
    const items = [{ value: 'all', label: t('filter.allLines', { n: lines.length }, `Totes les línies (${lines.length})`) }];
    const modeDefs = [
      { id: 'rail', label: t('filter.modeRail', null, '🚆 Tren') },
      { id: 'metro', label: t('filter.modeMetro', null, '🚇 Metro') },
      { id: 'tram', label: t('filter.modeTram', null, '🚊 Tramvia') },
      { id: 'bus', label: t('filter.modeBus', null, '🚌 Bus') }
    ];
    for (const m of modeDefs) {
      if (lines.some(l => modeOf(l) === m.id)) {
        items.push({ value: `mode:${m.id}`, label: m.label });
      }
    }
    let lineItems = [];
    if (ops.length > 1) {
      ops.forEach(o => items.push({ value: `op:${o.id}`, label: o.shortName || o.name }));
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
            ? `<div class="landing-op-subdock-bar"><input type="search" class="landing-op-filter-input" data-op-line-filter="1" value="${this.esc(this.landingOpLineQuery || '')}" placeholder="${this.esc(t('filter.searchLines', { n: lineItems.length }, `Filtrar línies (${lineItems.length})…`))}" aria-label="${this.esc(t('filter.searchLines', { n: lineItems.length }, `Filtrar línies (${lineItems.length})…`))}"></div>`
            : '') +
          `<div class="landing-op-subdock-pills">${this.renderLandingOpLinePillsHtml(lineItems)}</div>` +
        '</div>'
      : '';
    const opRowExpanded = Boolean(this.landingOpRowExpanded);
    const hasRowToggle = items.length > 6;
    const expandLabel = opRowExpanded
      ? t('filter.lessOperators', null, 'Mostra menys operadors')
      : t('filter.moreOperators', null, 'Mostra tots els operadors');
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
      TransitUtils?.OverlayCoordinator?.register?.('landing-op-row', {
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
          if (ev.defaultPrevented || TransitUtils?.ModalFocus?.isOpen?.()) return;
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
  }
};
