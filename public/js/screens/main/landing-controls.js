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
      this.updateThemeButton();
      this.updateHeaderFavoritesBadge?.();
      this.renderLandingFavoriteLines?.();
      this.renderLandingFavorites?.({ reuseCache: true });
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
        for (const code of this.networkMap.busesByLine?.keys?.() || []) {
          this.networkMap.redrawLineBuses(code);
        }
        this.wakeAnimationLoop();
      }
      if (this.activeLineId) {
        this.renderDirectionButtons?.(this.activeLineData?.directions, this.activeDirection);
        if (this._scheduleData) this.renderLineSchedule?.();
      }
      if (!this.activeLineId) {
        const chipCount = document.getElementById('incidents-count-text');
        if (chipCount && !/\d/.test(chipCount.textContent || '')) {
          chipCount.textContent = window.TransitUtils.t('banner.notices');
        }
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
        this._applyMapExpandLabels?.();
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
      if (clearBtn) clearBtn.style.display = rawVal ? 'block' : 'none';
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
        const controller = new AbortController();
        this._landingSearchAbort = controller;
        const prevStopsKey = this.getLandingStopResultsKey(this.landingSearchResults);
        let stopsChanged = false;
        try {
          const res = await fetch(`/api/search/stops?q=${encodeURIComponent(q)}`, { signal: controller.signal }).then(r => r.json());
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
        } finally {
          if (this._landingSearchAbort === controller) this._landingSearchAbort = null;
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
      // Rebuilt rather than toggled: picking an operator adds its line pills.
      this.renderLandingFilterTabs();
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
      if (this.activeLineId) {
        this.navigateToLanding();
      }
      const favLinesSection = document.getElementById('landing-favorite-lines-section');
      const favSection = document.getElementById('landing-favorites-section');
      if (favLinesSection && this.favoriteLines?.length > 0) {
        favLinesSection.scrollIntoView({ behavior: 'smooth', block: 'center' });
      } else if (favSection && this.favoriteStops.length > 0) {
        favSection.scrollIntoView({ behavior: 'smooth', block: 'center' });
      } else {
        this.openZonePicker();
      }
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
        const stopId = card.getAttribute('data-stop-id');
        const stopName = card.getAttribute('data-stop-name');
        if (stopId) {
          this.inspectStop(stopId, stopName);
        }
      }
    });

    // Nearby Grid Event Delegation
    nearbyGrid?.addEventListener('click', (e) => {
      const lineBtn = e.target.closest('[data-nearby-line-id]');
      if (lineBtn) {
        e.preventDefault();
        e.stopPropagation();
        const lineId = lineBtn.getAttribute('data-nearby-line-id');
        if (lineId) {
          this.switchLine(lineId);
        }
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
          if (stopId) {
            this.setTargetStop(stopId);
            this.inspectStop(stopId, stopName);
          }
          return;
        }
        if (stopId) {
          this.inspectStop(stopId, stopName);
        }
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
  }
  });
})();
