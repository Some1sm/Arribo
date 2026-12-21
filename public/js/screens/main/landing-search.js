/* global TransitApp */
(() => {
  'use strict';
  Object.assign(TransitApp.prototype, {
  setupLandingControls() {
    const heroInput = document.getElementById('landing-hero-search-input');
    const clearBtn = document.getElementById('btn-landing-search-clear');
    const filterDock = document.getElementById('landing-filter-tabs');
    // Language change (public/js/i18n/i18n.js): redraw the texts built from the catalog.
    document.addEventListener('arribo:lang', () => {
      this.updateDocumentTitle?.(this.activeLineData);
      this.updateThemeButton();
      this.updateHeaderFavoritesBadge?.();
      this.renderLandingFavoriteLines?.();
      this.renderLandingFavorites?.({ reuseCache: true });
      window.TransitStopFeatures?.renderNearbyStops?.call(this);
      window.TransitStopFeatures?.renderZonePreviewPill?.call(this);
      this.updateActiveLineFavButton?.();
      this.renderLandingFilterTabs();
      this.renderLandingHeader();
      this.renderLandingLines();
      this.renderPickerFilterTabs();
      this.renderLinePickerHeader();
      this.renderLinePicker();
      if (this.networkMap) {
        this.updateNetworkMapBadge();
        this.renderNetworkTrainToggle();
        this.networkMap.renderTrains?.();
        for (const code of this.networkMap.busesByLine?.keys?.() || []) this.networkMap.redrawLineBuses(code);
        this.wakeAnimationLoop();
      }
      const chipCount = document.getElementById('incidents-count-text');
      if (chipCount) chipCount.textContent = window.TransitUtils.t('banner.notices');
      if (this.activeLineId) {
        this.renderDirectionButtons?.(this.activeLineData?.directions, this.activeDirection);
        if (this._scheduleData) this.renderLineSchedule?.();
      }
      const disruptionsModal = document.getElementById('disruptions-modal-backdrop');
      if (disruptionsModal?.classList.contains('active') && Array.isArray(this._lastDisruptions)) {
        const q = document.getElementById('disruptions-search-input')?.value || '';
        this.renderDisruptionsList(this._lastDisruptions, q);
      }
      this._syncLineNotFoundModal?.();
      // Line view: redraw from the data already in memory (no refetch).
      if (this.activeLineId) {
        this.renderDirectionButtons([], this.activeDirection);
        if (this.currentTargetStopData) this.renderTargetCard(this.currentTargetStopData, this.currentTargetLineData);
        if (this._lastCockpitLineData) this.renderTelemetryCockpit(this._lastCockpitLineData, this._lastCockpitTargetData);
        this.updateTargetFavButton();
        this.updateCountdownLabel();
        if (this.refreshLineDesktopI18n) this.refreshLineDesktopI18n(); else this._applyMapExpandLabels?.();
        const telemetryToggle = document.getElementById('telemetry-toggle');
        if (telemetryToggle) this.setTelemetryExpanded(telemetryToggle.getAttribute('aria-expanded') === 'true');
        const lData = this.activeLineData;
        if (lData) {
          this.updateHeaderBrand(lData);
          this.renderLineBanner(lData);
          this.renderDisruptionsBanner(lData);
          this.renderRailPanel(lData);
          this.updateActiveBusesCount((this.activeBuses || []).length, lData);
          // The timeline updates in place while the route key is unchanged:
          // clear it so the texts are rebuilt in the new language.
          const savedStopId = this.targetStopsByLine[`${this.activeLineId}_${this.activeDirection}`] || null;
          const stops = this.allStops || [];
          const targetId = savedStopId && stops.some(s => String(s.id || s.mouteStopId || s.code) === String(savedStopId))
            ? savedStopId
            : (stops[0]?.id || stops[0]?.mouteStopId || stops[0]?.code || null);
          const timeline = document.getElementById('corridor-timeline-container');
          if (timeline) delete timeline.dataset.routeKey;
          this.populateSelect('target-stop-select', lData, targetId);
          this.renderRouteTimeline(lData, targetId);
          this.setStopsViewMode(this.stopsViewMode || 'schematic');
          this.renderStopsBrowser(lData, this.activeLineId);
          this.renderMapDirectionLegend(lData, String(this.activeDirection) === 'both', lData.color, lData.secondaryColor);
        }
      }
      this._syncWorkspaceReorderI18n?.();
      // An open stop window is redrawn from the departures cache (works from both line view and landing).
      const stopModal = document.getElementById('stop-modal-backdrop');
      if (stopModal?.classList.contains('active') && this._inspectArgs) this.inspectStop(...this._inspectArgs);
    });
    const container = document.getElementById('landing-lines-container');
    const favLinesGrid = document.getElementById('landing-favorite-lines-grid');
    const favGrid = document.getElementById('landing-favorites-grid');
    const nearbyGrid = document.getElementById('landing-nearby-grid');
    const dropdown = document.getElementById('landing-search-results-dropdown');
    this._landingSearchCombobox = (heroInput && dropdown && window.TransitUtils?.attachCombobox)
      ? window.TransitUtils.attachCombobox({
          input: heroInput,
          listbox: dropdown,
          optionSelector: '.search-result-item',
          activeClass: 'is-highlighted',
          openClass: 'active',
          selectFirstOnEnter: true,
          onSelect: (item) => this.selectSearchResultItem(item, heroInput)
        })
      : null;

    heroInput?.addEventListener('input', (e) => {
      const rawVal = e.target.value;
      const q = rawVal.trim();
      if (clearBtn) clearBtn.style.display = rawVal ? 'inline-flex' : 'none';
      this.cancelLandingSearch();
      const seq = ++this._landingSearchSeq;

      if (q.length < 1) {
        if (dropdown) {
          dropdown.innerHTML = '';
          if (this._landingSearchCombobox) this._landingSearchCombobox.close({ clearStatus: true });
          else dropdown.classList.remove('active');
        }
        this.landingSearch = '';
        this.landingSearchResults = null;
        this.landingGroupLimits?.clear();
        this.renderLandingLines();
        return;
      }

      if (this.landingSearch !== q) {
        this.landingGroupLimits?.clear();
      }
      this.landingSearch = q;
      this.landingCatalogDebounceTimer = setTimeout(() => {
        this.landingCatalogDebounceTimer = null;
        if (seq === this._landingSearchSeq) this.renderLandingLines();
      }, 120);

      this.landingSearchDebounceTimer = setTimeout(async () => {
        this.landingSearchDebounceTimer = null;
        if (seq !== this._landingSearchSeq || heroInput.value.trim() !== q) return;
        if (!this._landingSearchReq) this._landingSearchReq = this._createRequest();
        const prevStopsKey = this.getLandingStopResultsKey(this.landingSearchResults);
        let stopsChanged = false;
        try {
          const res = await this._landingSearchReq.json(`/api/search/stops?q=${encodeURIComponent(q)}`);
          if (seq !== this._landingSearchSeq || heroInput.value.trim() !== q) return;
          if (res.success && Array.isArray(res.results)) {
            this.landingSearchResults = res.results;
            stopsChanged = this.getLandingStopResultsKey(res.results) !== prevStopsKey;
            if (dropdown) {
              this.renderSearchResults(res.results, dropdown, heroInput, this._landingSearchCombobox);
            }
          }
        } catch (err) {
          if (err && err.name === 'AbortError') return;
          console.error('[LandingSearch] Search error:', err);
        }
        if (seq === this._landingSearchSeq && (stopsChanged || this.landingCatalogDebounceTimer)) {
          clearTimeout(this.landingCatalogDebounceTimer);
          this.landingCatalogDebounceTimer = null;
          this.renderLandingLines();
        }
      }, 180);
    });

    heroInput?.addEventListener('focus', () => {
      if (heroInput.value.trim().length >= 1 && this.landingSearchResults && dropdown) {
        this.renderSearchResults(this.landingSearchResults, dropdown, heroInput, this._landingSearchCombobox);
      }
    });

    clearBtn?.addEventListener('click', (e) => {
      e.preventDefault();
      this.cancelLandingSearch();
      this._landingSearchSeq = (this._landingSearchSeq || 0) + 1;
      if (heroInput) {
        heroInput.value = '';
        heroInput.focus();
      }
      if (dropdown) {
        dropdown.innerHTML = '';
        if (this._landingSearchCombobox) this._landingSearchCombobox.close({ clearStatus: true });
        else dropdown.classList.remove('active');
      }
      clearBtn.style.display = 'none';
      this.landingSearch = '';
      this.landingSearchResults = null;
      this.landingGroupLimits?.clear();
      this.renderLandingLines();
    });

    // The dock is rebuilt from the catalog (renderLandingFilterTabs), so one
    // delegated listener. The pills filter the network map, not the line
    // cards: the grid is the full catalogue and every line stays one click away.
    filterDock?.addEventListener('click', (e) => {
      const rowToggleBtn = e.target.closest('[data-op-row-toggle]');
      if (rowToggleBtn) {
        e.preventDefault();
        e.stopPropagation();
        const nextExpanded = !this.landingOpRowExpanded;
        if (nextExpanded) {
          window.TransitUtils?.OverlayCoordinator?.dismissAll?.('landing-op-row');
        }
        this.landingOpRowExpanded = nextExpanded;
        this.renderLandingFilterTabs({ focusToggle: true });
        return;
      }
      const toggleBtn = e.target.closest('[data-op-lines-toggle]');
      if (toggleBtn) {
        e.preventDefault();
        this.landingOpLinesExpanded = !this.landingOpLinesExpanded;
        this.renderLandingFilterTabs();
        return;
      }
      const tab = e.target.closest('[data-filter]');
      if (!tab) return;
      e.preventDefault();
      if (this.landingOpRowExpanded) {
        this.landingOpRowExpanded = false;
      }
      const next = tab.getAttribute('data-filter') || 'all';
      const prevOp = this.landingFilterOpKey?.(this.landingFilter);
      const nextOp = this.landingFilterOpKey?.(next);
      if (prevOp !== nextOp) {
        this.landingOpLineQuery = '';
        this.landingOpLinesExpanded = false;
      }
      this.landingFilter = next;
      this.renderLandingFilterTabs();
      this.renderLandingLines();
      this.applyLandingFilterToNetworkMap();
    });

    filterDock?.addEventListener('input', (e) => {
      const inp = e.target.closest('[data-op-line-filter]');
      if (!inp) return;
      this.landingOpLineQuery = inp.value || '';
      this.updateLandingOpLinePills();
    });

    // Action buttons: Nearby Stops GPS & Mataró Zones
    document.getElementById('btn-hero-geo')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.handleNearbyStopsRequest();
    });

    document.getElementById('btn-hero-zones')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.openZonePicker();
    });

    document.getElementById('btn-nearby-change-zone')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.openZonePicker();
    });

    document.getElementById('btn-nearby-close')?.addEventListener('click', (e) => {
      e.preventDefault();
      const sec = document.getElementById('landing-nearby-section');
      if (sec) sec.style.display = 'none';
    });

    document.getElementById('btn-header-favorites')?.addEventListener('click', (e) => {
      e.preventDefault();
      if (this.activeLineId) this.navigateToLanding();
      const favLinesSection = document.getElementById('landing-favorite-lines-section');
      const favSection = document.getElementById('landing-favorites-section');
      if (favLinesSection && this.favoriteLines?.length > 0) favLinesSection.scrollIntoView({ behavior: 'smooth', block: 'center' });
      else if (favSection) favSection.scrollIntoView({ behavior: 'smooth', block: 'center' });
      else this.openZonePicker();
    });

    document.getElementById('btn-active-line-fav')?.addEventListener('click', (e) => {
      e.preventDefault();
      if (this.activeLineId) {
        this.toggleFavoriteLine(this.activeLineId);
      }
    });

    favLinesGrid?.addEventListener('click', (e) => {
      const removeBtn = e.target.closest('.btn-fav-line-remove');
      if (removeBtn) {
        e.stopPropagation();
        e.preventDefault();
        const lineId = removeBtn.getAttribute('data-fav-line-id');
        if (lineId) this.toggleFavoriteLine(lineId);
        return;
      }

      const card = e.target.closest('.landing-fav-line-card');
      if (card) {
        e.preventDefault();
        const lineId = card.getAttribute('data-line-id');
        if (lineId) this.switchLine(lineId);
      }
    });

    document.getElementById('zone-picker-close-btn')?.addEventListener('click', (e) => {
      e.preventDefault();
      this.closeZonePicker();
    });

    document.getElementById('zone-picker-modal-backdrop')?.addEventListener('click', (e) => {
      if (e.target.id === 'zone-picker-modal-backdrop') {
        this.closeZonePicker();
      }
    });

    // Favorites Grid Event Delegation
    favGrid?.addEventListener('click', (e) => {
      if (this.handleFavoritesGridAction?.(e)) return;
      const removeBtn = e.target.closest('.btn-fav-remove');
      if (removeBtn) {
        e.stopPropagation();
        e.preventDefault();
        const stopId = removeBtn.getAttribute('data-stop-id');
        this.toggleFavoriteStop(stopId);
        return;
      }

      const card = e.target.closest('.landing-fav-card');
      if (card) {
        e.preventDefault();
        const lineId = card.getAttribute('data-line-id');
        const stopId = card.getAttribute('data-stop-id');
        const stopName = card.getAttribute('data-stop-name');
        if (lineId && lineId.includes(':')) {
          this.switchLine(lineId);
          if (stopId) { this.setTargetStop(stopId); this.inspectStop(stopId, stopName); }
          return;
        }
        if (stopId) this.inspectStop(stopId, stopName);
      }
    });
    favGrid?.addEventListener('keydown', (e) => {
      const inp = e.target.closest?.('.landing-fav-alias-input');
      if (!inp) return;
      if (e.key === 'Enter') { e.preventDefault(); const sid = inp.getAttribute('data-stop-id'); const v = String(inp.value || '').trim(); this.setFavoriteStopAlias?.(sid, v ? { alias: v, aliasType: 'custom' } : { alias: '', aliasType: '' }); }
      else if (e.key === 'Escape') { e.preventDefault(); this._editingFavAliasStopId = null; this.renderLandingFavorites({ reuseCache: true }); }
    });

    // Nearby Grid Event Delegation
    nearbyGrid?.addEventListener('click', (e) => {
      const favBtn = e.target.closest('.btn-stop-card-fav');
      if (favBtn) { e.preventDefault(); e.stopPropagation(); this.handleSearchFavToggle?.(favBtn); return; }
      const lineBtn = e.target.closest('[data-nearby-line-id]');
      if (lineBtn) {
        e.preventDefault();
        e.stopPropagation();
        const lineId = lineBtn.getAttribute('data-nearby-line-id');
        if (lineId) this.switchLine(lineId);
        return;
      }
      const card = e.target.closest('.landing-nearby-card');
      if (card) {
        e.preventDefault();
        const lineId = card.getAttribute('data-line-id');
        const stopId = card.getAttribute('data-stop-id');
        const stopName = card.getAttribute('data-stop-name');
        if (lineId && lineId.includes(':')) {
          this.switchLine(lineId);
          if (stopId) { this.setTargetStop(stopId); this.inspectStop(stopId, stopName); }
          return;
        }
        if (stopId) this.inspectStop(stopId, stopName);
      }
    });

    // Single delegated click listener on container (eliminates thousands of closure allocations)
    container?.addEventListener('click', (e) => {
      const stopCard = e.target.closest('.landing-stop-card');
      if (stopCard) {
        e.preventDefault();
        const lineId = stopCard.getAttribute('data-line-id') || '1';
        const stopId = stopCard.getAttribute('data-stop-id');
        const stopName = stopCard.getAttribute('data-stop-name');
        const coords = window.TransitUtils.parseCoordPair(stopCard.getAttribute('data-lat'), stopCard.getAttribute('data-lon'));
        if (dropdown) dropdown.classList.remove('active');
        this.switchLine(lineId);
        if (stopId) {
          this.setTargetStop(stopId);
          if (coords) {
            this.mapController.focusTargetStop(coords.lat, coords.lon);
          }
          this.inspectStop(stopId, stopName);
        }
        return;
      }

      const favBtn = e.target.closest('.btn-line-card-fav');
      if (favBtn) {
        e.preventDefault();
        e.stopPropagation();
        const lineId = favBtn.getAttribute('data-fav-line-id');
        if (lineId) this.toggleFavoriteLine(lineId);
        return;
      }

      const card = e.target.closest('.landing-line-card');
      if (card) {
        e.preventDefault();
        const lineId = card.getAttribute('data-line-id');
        if (lineId) {
          if (dropdown) dropdown.classList.remove('active');
          this.switchLine(lineId);
        }
        return;
      }

      const expandBtn = e.target.closest('.btn-expand-landing-group');
      if (expandBtn) {
        e.preventDefault();
        const gId = expandBtn.getAttribute('data-group-id');
        if (gId) {
          const GROUP_BATCH_SIZE = 40;
          const expandedGroups = this.expandedGroups || (this.expandedGroups = new Set());
          const groupLimits = this.landingGroupLimits || (this.landingGroupLimits = new Map());
          const q = this._foldSearchText
            ? this._foldSearchText((this.landingSearch || '').trim())
            : (this.landingSearch || '').trim();
          if (q.length < 2 && !expandedGroups.has(gId)) {
            expandedGroups.add(gId);
            groupLimits.set(gId, Math.max(groupLimits.get(gId) || 0, GROUP_BATCH_SIZE));
          } else {
            const current = groupLimits.get(gId) || GROUP_BATCH_SIZE;
            groupLimits.set(gId, current + GROUP_BATCH_SIZE);
          }
          this.renderLandingLines();
        }
      }
    });
  },

  cancelLandingSearch() {
    clearTimeout(this.landingSearchDebounceTimer);
    this.landingSearchDebounceTimer = null;
    clearTimeout(this.landingCatalogDebounceTimer);
    this.landingCatalogDebounceTimer = null;
    this._landingSearchReq?.cancel();
  },

  cancelGlobalSearch() {
    clearTimeout(this.searchDebounceTimer);
    this.searchDebounceTimer = null;
    this._globalSearchReq?.cancel();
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
    const raw = q ? q.split(/\s+/).filter(Boolean) : [];
    const tokens = raw.filter(t => t !== 'linia' && t !== 'linea' && t !== 'line');
    const tokList = tokens.length ? tokens : raw;
    const index = this._lineSearchIndex;
    const tokMatch = (k, t) => {
      const tc = t.replace(/[^a-z0-9]/g, '');
      if (k.code === t || (tc && (k.codeCompact === tc || k.id === t || k.idCompact === tc || (tc.length === 1 && k.codeCompact === 'l' + tc)))) return true;
      return !/^[a-z]{0,2}\d+[a-z]?$/.test(tc) && (k.code.includes(t) || (tc && k.codeCompact.includes(tc)) || k.name.includes(t) || k.agency.includes(t));
    };
    const matches = (l) => {
      if (!q) return true;
      const k = (index && l && typeof l === 'object' ? index.get(l) : null) || this._computeLineSearchKeys(l);
      return k.code.includes(q) || (qCompact && k.codeCompact.includes(qCompact)) || k.name.includes(q) || k.agency.includes(q) || ('linia ' + k.code).includes(q) || (tokList.length > 1 && tokList.every(t => tokMatch(k, t)));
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
        if (!this._globalSearchReq) this._globalSearchReq = this._createRequest();
        try {
          const res = await this._globalSearchReq.json(`/api/search/stops?q=${encodeURIComponent(q)}`);
          if (seq !== this._globalSearchSeq || input.value.trim() !== q) return;
          if (res.success && Array.isArray(res.results)) {
            this.globalSearchResults = res.results;
            this.renderSearchResults(res.results, dropdown, input, this._globalSearchCombobox);
          }
        } catch (e) {
          if (e && e.name === 'AbortError') return;
          console.error('Search error:', e);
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

    const normalizeDisplayName = (s) => String(s || '')
      .replace(/\bSant Vicenc\b/g, 'Sant Vicenç')
      .replace(/\bCircuït\b/g, 'Circuit')
      .replace(/\s+-(?=\S)/g, ' – ');

    const renderLineItem = (r) => {
      const color = safeColor(r.lineColor);
      const ink = window.TransitUtils?.contrastInk?.(color) || '#ffffff';
      const favBtn = this.renderSearchFavButton ? this.renderSearchFavButton('line', r) : '';
      return `
        <div class="search-result-item line-item" data-type="line" data-line-id="${this.esc(r.lineId)}" style="border-left:3px solid ${this.esc(color)};">
          <div class="search-result-left">
            <span class="search-result-badge" style="background:${this.esc(color)};color:${this.esc(ink)};">${this.esc(r.lineCode)}</span>
            <div class="search-result-info">
              <div class="search-result-name">${this.esc(normalizeDisplayName(r.lineName))}</div>
              <div class="search-result-zone">${this.esc(r.zone || r.agency || window.TransitUtils.t('app.searchLineFallback'))}</div>
            </div>
          </div>
          <div class="search-result-right">${favBtn}<span class="search-result-action">${this.esc(window.TransitUtils.t(this.activeLineId ? 'app.searchSwitch' : 'app.searchView'))}</span></div>
        </div>`;
    };

    const stopPinSvg = '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 22s7-6.2 7-12a7 7 0 1 0-14 0c0 5.8 7 12 7 12Z"/><circle cx="12" cy="10" r="2.5"/></svg>';

    const renderStopItem = (r) => {
      const color = safeColor(r.lineColor);
      const ink = window.TransitUtils?.contrastInk?.(color) || '#ffffff';
      const zoneText = String(r.zone || '');
      const lineCode = String(r.lineCode || '').trim();
      const zoneHasCode = lineCode && new RegExp(`(^|[^a-zA-Z0-9])${lineCode.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}([^a-zA-Z0-9]|$)`, 'i').test(zoneText);
      const miniBadge = (lineCode && !zoneHasCode) ? `<span class="search-result-mini-badge" style="background:${this.esc(color)};color:${this.esc(ink)};">${this.esc(lineCode)}</span> ` : '';
      const favBtn = this.renderSearchFavButton ? this.renderSearchFavButton('stop', r) : '';
      return `
        <div class="search-result-item stop-item" data-type="stop" data-line-id="${this.esc(r.lineId)}" data-stop-id="${this.esc(r.stopId)}" data-name="${this.esc(r.stopName || '')}" data-lat="${this.esc(window.TransitUtils.formatCoordAttr(r.lat))}" data-lon="${this.esc(window.TransitUtils.formatCoordAttr(r.lon))}">
          <div class="search-result-left">
            <span class="search-result-stop-icon" aria-hidden="true">${stopPinSvg}</span>
            <div class="search-result-info">
              <div class="search-result-name">${this.esc(r.stopName)}</div>
              <div class="search-result-zone">${miniBadge}${this.esc(zoneText)}${r.code && !r.isTrain ? ` • ${this.esc(window.TransitUtils.t('app.searchCode', { code: r.code }))}` : ''}</div>
            </div>
          </div>
          <div class="search-result-right">${favBtn}<span class="search-result-action">${this.esc(window.TransitUtils.t('app.searchView'))}</span></div>
        </div>`;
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
    if (!dropdown._hasFavDelegation) {
      dropdown._hasFavDelegation = true;
      dropdown.addEventListener('click', (e) => {
        const favBtn = e.target.closest?.('.btn-search-fav');
        if (favBtn) { e.preventDefault(); e.stopPropagation(); this.handleSearchFavToggle?.(favBtn); }
      });
    }

    if (combobox) {
      combobox.open({ announce: true });
    } else {
      dropdown.classList.add('active');
      if (!dropdown._hasItemDelegation) {
        dropdown._hasItemDelegation = true;
        dropdown.addEventListener('click', (e) => {
          if (e.target.closest?.('.btn-search-fav')) return;
          const item = e.target.closest('.search-result-item');
          if (item) this.selectSearchResultItem(item, input);
        });
      }
    }
  }
  });
})();
