/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
  cancelLandingSearch() {
    clearTimeout(this.landingSearchDebounceTimer);
    this.landingSearchDebounceTimer = null;
    clearTimeout(this.landingCatalogDebounceTimer);
    this.landingCatalogDebounceTimer = null;
    if (this._landingSearchAbort) {
      this._landingSearchAbort.abort();
      this._landingSearchAbort = null;
    }
  },

  cancelGlobalSearch() {
    clearTimeout(this.searchDebounceTimer);
    this.searchDebounceTimer = null;
    if (this._globalSearchAbort) {
      this._globalSearchAbort.abort();
      this._globalSearchAbort = null;
    }
  },

  getLandingStopResultsKey(results) {
    if (!Array.isArray(results)) return '';
    let stops = results.filter(r => !r.isLine && (r.type === 'stop' || r.stopId));
    if (!this.showTrainsInUI) {
      stops = stops.filter(r => !(r.isTrain || r.mode === 'rail'));
    }
    return stops.map(s => `${s.stopId || s.code || ''}:${s.lineId || ''}:${s.stopName || s.name || ''}`).join('|');
  },

  _buildLineSearchMatcher(rawQuery) {
    const q = this._foldSearchText((rawQuery || '').trim());
    const qCompact = q.replace(/[^a-z0-9]/g, '');
    const index = this._lineSearchIndex;
    const matches = (l) => {
      if (!q) return true;
      let keys = index && l && typeof l === 'object' ? index.get(l) : null;
      if (!keys) {
        keys = this._computeLineSearchKeys(l);
      }
      return keys.code.includes(q)
        || (qCompact && keys.codeCompact.includes(qCompact))
        || keys.name.includes(q)
        || keys.agency.includes(q)
        || ('linia ' + keys.code).includes(q);
    };
    return { q, matches };
  },

  setupGlobalSearch() {
    const input = document.getElementById('global-search-input');
    const dropdown = document.getElementById('search-results-dropdown');
    if (!input || !dropdown) return;
    this._globalSearchSeq = 0;
    this._landingSearchSeq = this._landingSearchSeq || 0;
    this._globalSearchCombobox = window.TransitUtils?.attachCombobox
      ? window.TransitUtils.attachCombobox({
          input,
          listbox: dropdown,
          optionSelector: '.search-result-item',
          activeClass: 'is-highlighted',
          openClass: 'active',
          selectFirstOnEnter: true,
          onSelect: (item) => this.selectSearchResultItem(item, input)
        })
      : null;

    input.addEventListener('input', () => {
      this.cancelGlobalSearch();
      const q = input.value.trim();
      const seq = ++this._globalSearchSeq;

      if (q.length < 1) {
        this.globalSearchResults = null;
        dropdown.innerHTML = '';
        if (this._globalSearchCombobox) this._globalSearchCombobox.close({ clearStatus: true });
        else dropdown.classList.remove('active');
        return;
      }

      this.searchDebounceTimer = setTimeout(async () => {
        this.searchDebounceTimer = null;
        if (seq !== this._globalSearchSeq || input.value.trim() !== q) return;
        const controller = new AbortController();
        this._globalSearchAbort = controller;
        try {
          const res = await fetch(`/api/search/stops?q=${encodeURIComponent(q)}`, { signal: controller.signal }).then(r => r.json());
          if (seq !== this._globalSearchSeq || input.value.trim() !== q) return;
          if (res.success && Array.isArray(res.results)) {
            this.globalSearchResults = res.results;
            this.renderSearchResults(res.results, dropdown, input, this._globalSearchCombobox);
          }
        } catch (e) {
          if (e && e.name === 'AbortError') return;
          console.error('Search error:', e);
        } finally {
          if (this._globalSearchAbort === controller) this._globalSearchAbort = null;
        }
      }, 180);
    });

    input.addEventListener('focus', () => {
      if (input.value.trim().length >= 1 && this.globalSearchResults) {
        this.renderSearchResults(this.globalSearchResults, dropdown, input, this._globalSearchCombobox);
      }
    });
  },

  selectSearchResultItem(item, input) {
    if (!item) return;
    this.cancelLandingSearch();
    this.cancelGlobalSearch();
    const type = item.getAttribute('data-type');
    const lineId = item.getAttribute('data-line-id');
    if (input) {
      input.value = '';
    }
    const searchInput = document.getElementById('global-search-input');
    if (searchInput) searchInput.value = '';
    const heroInput = document.getElementById('landing-hero-search-input');
    if (heroInput) heroInput.value = '';
    const clearBtn = document.getElementById('btn-landing-search-clear');
    if (clearBtn) clearBtn.style.display = 'none';
    if (this._landingSearchCombobox) this._landingSearchCombobox.close({ clearStatus: true });
    else document.getElementById('landing-search-results-dropdown')?.classList.remove('active');
    if (this._globalSearchCombobox) this._globalSearchCombobox.close({ clearStatus: true });
    else document.getElementById('search-results-dropdown')?.classList.remove('active');
    this.landingSearch = '';
    this.landingSearchResults = null;
    this.landingGroupLimits?.clear();

    if (type === 'line') {
      this.switchLine(lineId);
      return;
    }

    const stopId = item.getAttribute('data-stop-id');
    const stopName = item.getAttribute('data-name');
    const coords = window.TransitUtils.parseCoordPair(item.getAttribute('data-lat'), item.getAttribute('data-lon'));

    this.switchLine(lineId);
    if (stopId) {
      this.setTargetStop(stopId);
      if (coords) {
        this.mapController.focusTargetStop(coords.lat, coords.lon);
      }
      this.inspectStop(stopId, stopName);
    }
  },

  renderSearchResults(results, dropdown, input, combobox = null) {
    let itemsToRender = results;
    if (!this.showTrainsInUI) {
      itemsToRender = results.filter(r => !(r.isTrain || r.mode === 'rail'));
    }

    if (itemsToRender.length === 0) {
      const emptyMsg = window.TransitUtils.t('app.searchNoResults');
      dropdown.innerHTML = `<div class="search-results-empty">${this.esc(emptyMsg)}</div>`;
      if (combobox) combobox.open({ announce: true, emptyMessage: emptyMsg });
      else {
        dropdown.classList.add('active');
        window.TransitUtils?.announceStatus?.(emptyMsg, 'polite');
      }
      return;
    }

    const safeColor = (c) => window.TransitUtils?.safeCssColor?.(c) || '#009485';
    const lines = itemsToRender.filter(r => r.isLine);
    const stops = itemsToRender.filter(r => !r.isLine);

    const renderLineItem = (r) => {
      const color = safeColor(r.lineColor);
      const ink = window.TransitUtils?.contrastInk?.(color) || '#ffffff';
      return `
        <div class="search-result-item line-item" data-type="line" data-line-id="${this.esc(r.lineId)}" style="border-left:3px solid ${this.esc(color)};">
          <div class="search-result-left">
            <span class="search-result-badge" style="background:${this.esc(color)};color:${this.esc(ink)};">${this.esc(r.lineCode)}</span>
            <div class="search-result-info">
              <div class="search-result-name">${this.esc(r.lineName)}</div>
              <div class="search-result-zone">${this.esc(r.zone || r.agency || window.TransitUtils.t('app.searchLineFallback'))}</div>
            </div>
          </div>
          <span class="search-result-action">${this.esc(window.TransitUtils.t('app.searchSwitch'))}</span>
        </div>
      `;
    };

    const stopPinSvg = '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 22s7-6.2 7-12a7 7 0 1 0-14 0c0 5.8 7 12 7 12Z"/><circle cx="12" cy="10" r="2.5"/></svg>';

    const renderStopItem = (r) => {
      const color = safeColor(r.lineColor);
      const ink = window.TransitUtils?.contrastInk?.(color) || '#ffffff';
      const zoneText = String(r.zone || '');
      const lineCode = String(r.lineCode || '').trim();
      const zoneHasCode = lineCode && new RegExp(`(^|[^a-zA-Z0-9])${lineCode.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}([^a-zA-Z0-9]|$)`, 'i').test(zoneText);
      const miniBadge = (lineCode && !zoneHasCode)
        ? `<span class="search-result-mini-badge" style="background:${this.esc(color)};color:${this.esc(ink)};">${this.esc(lineCode)}</span> `
        : '';
      return `
        <div class="search-result-item stop-item" data-type="stop" data-line-id="${this.esc(r.lineId)}" data-stop-id="${this.esc(r.stopId)}" data-name="${this.esc(r.stopName || '')}" data-lat="${this.esc(window.TransitUtils.formatCoordAttr(r.lat))}" data-lon="${this.esc(window.TransitUtils.formatCoordAttr(r.lon))}">
          <div class="search-result-left">
            <span class="search-result-stop-icon" aria-hidden="true">${stopPinSvg}</span>
            <div class="search-result-info">
              <div class="search-result-name">${this.esc(r.stopName)}</div>
              <div class="search-result-zone">${miniBadge}${this.esc(zoneText)}${r.code && !r.isTrain ? ` • ${this.esc(window.TransitUtils.t('app.searchCode', { code: r.code }))}` : ''}</div>
            </div>
          </div>
          <span class="search-result-action">${this.esc(window.TransitUtils.t('app.searchView'))}</span>
        </div>
      `;
    };

    const parts = [];
    if (lines.length > 0) {
      parts.push(`<div class="search-results-section" role="presentation">${this.esc(window.TransitUtils.t('app.searchSectionLines'))} (${lines.length})</div>`);
      parts.push(...lines.map(renderLineItem));
    }
    if (stops.length > 0) {
      parts.push(`<div class="search-results-section" role="presentation">${this.esc(window.TransitUtils.t('app.searchSectionStops'))} (${stops.length})</div>`);
      parts.push(...stops.map(renderStopItem));
    }
    dropdown.innerHTML = parts.join('');

    if (combobox) {
      combobox.open({ announce: true });
    } else {
      dropdown.classList.add('active');
      if (!dropdown._hasItemDelegation) {
        dropdown._hasItemDelegation = true;
        dropdown.addEventListener('click', (e) => {
          const item = e.target.closest('.search-result-item');
          if (item) this.selectSearchResultItem(item, input);
        });
      }
    }
  }
  });
})();
