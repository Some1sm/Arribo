import { TransitUtils } from '../../shared/utils.js';
import { handleLangChange } from './landing-lang.js';
import { renderSearchResults } from './landing-search-render.js';

export function setupLandingControls() {
  const heroInput = document.getElementById('landing-hero-search-input');
  const clearBtn = document.getElementById('btn-landing-search-clear');
  const filterDock = document.getElementById('landing-filter-tabs');
  document.addEventListener('arribo:lang', () => {
    handleLangChange.call(this);
  });
  const container = document.getElementById('landing-lines-container');
  const favLinesGrid = document.getElementById('landing-favorite-lines-grid');
  const favGrid = document.getElementById('landing-favorites-grid');
  const nearbyGrid = document.getElementById('landing-nearby-grid');
  const zoneGrid = document.getElementById('zone-picker-grid');
  const dropdown = document.getElementById('landing-search-results-dropdown');
  this._landingSearchCombobox = (heroInput && dropdown && TransitUtils?.attachCombobox)
    ? TransitUtils.attachCombobox({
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
      this.renderLandingLines();
      return;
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
    this.renderLandingLines();
  });

  filterDock?.addEventListener('click', (e) => {
    const rowToggleBtn = e.target.closest('[data-op-row-toggle]');
    if (rowToggleBtn) {
      e.preventDefault();
      e.stopPropagation();
      const nextExpanded = !this.landingOpRowExpanded;
      if (nextExpanded) {
        TransitUtils?.OverlayCoordinator?.dismissAll?.('landing-op-row');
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
    this.applyLandingFilterToNetworkMap();
    this.renderLandingLines();
  });

  filterDock?.addEventListener('input', (e) => {
    const inp = e.target.closest('[data-op-line-filter]');
    if (!inp) return;
    this.landingOpLineQuery = inp.value || '';
    this.updateLandingOpLinePills();
  });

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

  zoneGrid?.addEventListener('click', (e) => {
    const card = e.target.closest('.zone-card');
    if (card) {
      e.preventDefault();
      const lat = parseFloat(card.getAttribute('data-lat'));
      const lon = parseFloat(card.getAttribute('data-lon'));
      const name = card.getAttribute('data-name');
      if (!isNaN(lat) && !isNaN(lon)) {
        this.closeZonePicker();
        this.loadNearbyStops(lat, lon, name);
      }
    }
  });

  container?.addEventListener('click', (e) => {
    const stopCard = e.target.closest('.landing-stop-card');
    if (stopCard) {
      e.preventDefault();
      const lineId = stopCard.getAttribute('data-line-id') || '1';
      const stopId = stopCard.getAttribute('data-stop-id');
      const stopName = stopCard.getAttribute('data-stop-name');
      const coords = TransitUtils.parseCoordPair(stopCard.getAttribute('data-lat'), stopCard.getAttribute('data-lon'));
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
        this.expandedGroups.add(gId);
        this.renderLandingLines();
      }
    }
  });
}

export function cancelLandingSearch() {
  clearTimeout(this.landingSearchDebounceTimer);
  this.landingSearchDebounceTimer = null;
  clearTimeout(this.landingCatalogDebounceTimer);
  this.landingCatalogDebounceTimer = null;
  if (this._landingSearchAbort) {
    this._landingSearchAbort.abort();
    this._landingSearchAbort = null;
  }
}

export function cancelGlobalSearch() {
  clearTimeout(this.searchDebounceTimer);
  this.searchDebounceTimer = null;
  if (this._globalSearchAbort) {
    this._globalSearchAbort.abort();
    this._globalSearchAbort = null;
  }
}

export function getLandingStopResultsKey(results) {
  if (!Array.isArray(results)) return '';
  let stops = results.filter(r => !r.isLine && (r.type === 'stop' || r.stopId));
  if (!this.showTrainsInUI) {
    stops = stops.filter(r => !(r.isTrain || r.mode === 'rail'));
  }
  return stops.map(s => `${s.stopId || s.code || ''}:${s.lineId || ''}:${s.stopName || s.name || ''}`).join('|');
}

export function _buildLineSearchMatcher(rawQuery) {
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
}

export function setupGlobalSearch() {
  const input = document.getElementById('global-search-input');
  const dropdown = document.getElementById('search-results-dropdown');
  if (!input || !dropdown) return;
  this._globalSearchSeq = 0;
  this._landingSearchSeq = this._landingSearchSeq || 0;
  this._globalSearchCombobox = TransitUtils?.attachCombobox
    ? TransitUtils.attachCombobox({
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
}

export function selectSearchResultItem(item, input) {
  if (!item) return;
  this.cancelLandingSearch();
  this.cancelGlobalSearch();
  const type = item.getAttribute('data-type');
  const lineId = item.getAttribute('data-line-id');
  if (input) input.value = '';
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

  if (type === 'line') {
    this.switchLine(lineId);
    return;
  }

  const stopId = item.getAttribute('data-stop-id');
  const stopName = item.getAttribute('data-name');
  const coords = TransitUtils.parseCoordPair(item.getAttribute('data-lat'), item.getAttribute('data-lon'));

  this.switchLine(lineId);
  if (stopId) {
    this.setTargetStop(stopId);
    if (coords) this.mapController.focusTargetStop(coords.lat, coords.lon);
    this.inspectStop(stopId, stopName);
  }
}

export const landingSearchMethods = {
  setupLandingControls, cancelLandingSearch, cancelGlobalSearch, getLandingStopResultsKey,
  _buildLineSearchMatcher, setupGlobalSearch, selectSearchResultItem, renderSearchResults
};
