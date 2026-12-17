import { TransitMap } from '../../features/map/map-core.js';
import { TransitStopFeatures } from '../../features/stops/stopFeatures.js';
import { ArriboI18n } from '../../i18n/i18n.js';
import { TransitPwa } from '../../shared/pwa.js';
import { ensureScreenStore } from '../../shared/screenStore.js';
import { TransitUtils } from '../../shared/utils.js';
import { appRoutingMethods } from './app-routing.js';
import { APP_STATE_KEYS, createAppStore } from './app-store.js';
import { appViewsMethods } from './app-views.js';
import { departuresMethods } from './departures.js';
import { fleetRealtimeMethods } from './fleet-realtime.js';
import { landingCatalogMethods } from './landing-catalog.js';
import { landingFavoritesMethods } from './landing-favorites.js';
import { landingFiltersMethods } from './landing-filters.js';
import { landingSearchMethods } from './landing-search.js';
import { lineAlertsMethods } from './line-alerts.js';
import { lineBannerMethods } from './line-banner.js';
import { linePickerMethods } from './line-picker.js';
import { renderRailPanel } from './line-rail-panel.js';
import { lineScheduleMethods } from './line-schedule.js';
import { lineStatusMethods } from './line-status.js';
import { mapResizeMethods } from './map-resize.js';
import { networkControlsMethods } from './network-controls.js';
import { networkFeedsMethods } from './network-feeds.js';
import { networkFiltersMethods } from './network-filters.js';
import { networkLifecycleMethods } from './network-lifecycle.js';
import { plannerAlarmMethods } from './planner-alarm.js';
import { plannerModalMethods } from './planner-modal.js';
import { stopModalMethods } from './stop-modal.js';
import { stopsBrowserMethods } from './stops-browser.js';
import { stopsSchematicRenderMethods } from './stops-schematic-render.js';
import { stopsSchematicMethods } from './stops-schematic.js';
import { stopsShareMethods } from './stops-share.js';
import { telemetryTimelineMethods } from './telemetry-timeline.js';
import { workspaceReorderMethods } from './workspace-reorder.js';

export class TransitApp {
  constructor() {
    this._ensureStore();
    this.favoriteStops = this.loadFavoriteStops();
    this.favoriteLines = this.loadFavoriteLines();
    this.currentTheme = this.getInitialTheme();
    this.initTheme();
    this.registerServiceWorker();
    this.init();
  }

  _ensureStore() {
    return ensureScreenStore(this, createAppStore, APP_STATE_KEYS);
  }

  get store() { return this._ensureStore(); }

  registerServiceWorker() { TransitPwa?.init?.(); }

  ensureViewModeControlsExist() {
    const headerRow = document.querySelector('.stops-card-header-row');
    if (headerRow && !document.getElementById('stops-view-mode-pills')) {
      const pillsDiv = document.createElement('div');
      pillsDiv.className = 'stops-view-mode-pills';
      pillsDiv.id = 'stops-view-mode-pills';
      pillsDiv.setAttribute('role', 'tablist');
      pillsDiv.setAttribute('aria-label', 'Mode de visualització de parades');
      pillsDiv.innerHTML = `
        <button type="button" class="btn-map-control btn-stops-view-mode ${this.stopsViewMode === 'schematic' ? 'active' : ''}" id="btn-stops-mode-schematic" data-mode="schematic" role="tab" aria-selected="${this.stopsViewMode === 'schematic'}" title="Veure termòmetre esquemàtic estil metro amb posició de busos en viu">
          <span>🚇 Termòmetre</span>
        </button>
        <button type="button" class="btn-map-control btn-stops-view-mode ${this.stopsViewMode === 'list' ? 'active' : ''}" id="btn-stops-mode-list" data-mode="list" role="tab" aria-selected="${this.stopsViewMode === 'list'}" title="Veure llista detallada de parades">
          <span>📋 Llista</span>
        </button>
      `;
      pillsDiv.addEventListener('click', (e) => {
        const btn = e.target.closest('.btn-stops-view-mode');
        if (!btn) return;
        e.preventDefault();
        this.setStopsViewMode(btn.getAttribute('data-mode') || 'schematic');
      });
      const dirPills = document.getElementById('stops-card-dir-pills');
      if (dirPills) headerRow.insertBefore(pillsDiv, dirPills);
      else headerRow.appendChild(pillsDiv);
    }

    const browserCard = document.querySelector('.stops-browser-card');
    if (browserCard && !document.getElementById('stops-schematic-scroll')) {
      const schematicDiv = document.createElement('div');
      schematicDiv.className = 'stops-schematic-scroll';
      schematicDiv.id = 'stops-schematic-scroll';
      schematicDiv.style.display = this.stopsViewMode === 'schematic' ? 'block' : 'none';
      browserCard.appendChild(schematicDiv);
    }
  }

  loadFavoriteStops(...a) { return TransitStopFeatures.loadFavoriteStops.apply(this, a); }
  saveFavoriteStops(...a) { return TransitStopFeatures.saveFavoriteStops.apply(this, a); }
  isFavoriteStop(...a) { return TransitStopFeatures.isFavoriteStop.apply(this, a); }
  toggleFavoriteStop(...a) { return TransitStopFeatures.toggleFavoriteStop.apply(this, a); }
  updateHeaderFavoritesBadge(...a) { return TransitStopFeatures.updateHeaderFavoritesBadge.apply(this, a); }
  loadFavoriteLines(...a) { return TransitStopFeatures.loadFavoriteLines.apply(this, a); }
  saveFavoriteLines(...a) { return TransitStopFeatures.saveFavoriteLines.apply(this, a); }
  resolveFavoriteLineKey(...a) { return TransitStopFeatures.resolveFavoriteLineKey.apply(this, a); }
  isFavoriteLine(...a) { return TransitStopFeatures.isFavoriteLine.apply(this, a); }
  toggleFavoriteLine(...a) { return TransitStopFeatures.toggleFavoriteLine.apply(this, a); }

  setLineCache(key, data) {
    if (this.lineCache.has(key)) this.lineCache.delete(key);
    else if (this.lineCache.size >= 8) this.lineCache.delete(this.lineCache.keys().next().value);
    this.lineCache.set(key, data);
  }

  setTargetEtaCache(key, data) {
    if (this.targetEtaCache.has(key)) this.targetEtaCache.delete(key);
    else if (this.targetEtaCache.size >= 32) this.targetEtaCache.delete(this.targetEtaCache.keys().next().value);
    this.targetEtaCache.set(key, { ts: Date.now(), data });
  }

  getInitialTheme() {
    if (TransitUtils && typeof TransitUtils.getStoredTheme === 'function') return TransitUtils.getStoredTheme();
    const saved = localStorage.getItem('arribo_theme') || localStorage.getItem('bad_amb_theme');
    if (saved === 'light' || saved === 'dark') return saved;
    if (window.matchMedia && window.matchMedia('(prefers-color-scheme: light)').matches) return 'light';
    return 'dark';
  }

  initTheme() {
    document.documentElement.setAttribute('data-theme', this.currentTheme);
    this.updateThemeButton();
    if (window.matchMedia) {
      window.matchMedia('(prefers-color-scheme: dark)').addEventListener('change', (e) => {
        const hasSaved = localStorage.getItem('arribo_theme') || localStorage.getItem('bad_amb_theme');
        if (!hasSaved) this.setTheme(e.matches ? 'dark' : 'light', false);
      });
    }
  }

  setTheme(theme, save = true) {
    this.currentTheme = theme;
    if (save && TransitUtils && typeof TransitUtils.setStoredTheme === 'function') {
      TransitUtils.setStoredTheme(theme);
    } else {
      document.documentElement.setAttribute('data-theme', theme);
      if (save) {
        localStorage.setItem('arribo_theme', theme);
        localStorage.setItem('bad_amb_theme', theme);
      }
    }
    this.updateThemeButton();
    this.mapController?.setTheme(theme);
    this.networkMap?.setTheme(theme);
  }

  toggleTheme() { this.setTheme(this.currentTheme === 'dark' ? 'light' : 'dark'); }

  updateThemeButton() {
    const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
    const btn = document.getElementById('btn-theme-toggle');
    if (btn) {
      const key = this.currentTheme === 'dark' ? 'index.themeToLight' : 'index.themeToDark';
      const label = t(key);
      if (label !== key) {
        btn.setAttribute('aria-label', label);
        btn.setAttribute('title', label);
      }
    }
  }

  getContrastColor(hex) {
    if (!hex) return '#ffffff';
    let c = hex.replace('#', '');
    if (c.length === 3) c = c.split('').map(x => x + x).join('');
    const r = parseInt(c.substring(0, 2), 16) || 0;
    const g = parseInt(c.substring(2, 4), 16) || 0;
    const b = parseInt(c.substring(4, 6), 16) || 0;
    return ((r * 299 + g * 587 + b * 114) / 1000) >= 160 ? '#0f172a' : '#ffffff';
  }

  async init() {
    console.log('🚀 Initializing Arribo! Multi-Line Universal Engine...');
    try {
      this.mapController = new TransitMap('map-container');
      this.mapController.setTheme(this.currentTheme);

      const linesPromise = this.fetchLines();
      this.setupEventListeners();
      this.setupLandingControls();
      this.setupAudio();
      this.setupNetworkMapObserver();
      this.startAnimationLoop();
      this.setupFleetStream();

      await linesPromise;
      this.parseUrlHash();

      if (this.activeLineId) {
        const railLine = this.railCatalogLine(this.activeLineId);
        const lineObj = (railLine && railLine.openable ? railLine : null) || (railLine ? null : this.availableLines.find(l =>
          String(l.id).toLowerCase() === String(this.activeLineId).toLowerCase() ||
          String(l.code).toLowerCase() === String(this.activeLineId).toLowerCase()
        ));
        if (!lineObj) {
          this.showLineNotFoundModal(this.activeLineId);
          this.activeLineId = null;
          this.showLandingView();
          this.renderLandingLines();
        } else {
          this.showActiveLineView();
          this.updateActiveLineFavButton();
          this.updateHeaderFavoritesBadge();
          this.syncSchedulePlacement();
          if (!this.isMapWidthExpanded() || this.stopsViewMode === 'schedule') this.loadLineSchedule();
          await this.refreshAllData(true);
        }
      } else {
        this.showLandingView();
        this.renderLandingLines();
      }

      this.checkUpstreamStatus();
      this.startAutoRefresh();
    } catch (err) {
      console.error('Fatal initialization error:', err);
    }
  }

  parseUrlHash(...a) { return appRoutingMethods.parseUrlHash.apply(this, a); }
  _getLineNotFoundCopy(...a) { return appRoutingMethods._getLineNotFoundCopy.apply(this, a); }
  _syncLineNotFoundModal(...a) { return appRoutingMethods._syncLineNotFoundModal.apply(this, a); }
  showLineNotFoundModal(...a) { return appRoutingMethods.showLineNotFoundModal.apply(this, a); }
  fetchLines(...a) { return appRoutingMethods.fetchLines.apply(this, a); }

  showLandingView(...a) { return appViewsMethods.showLandingView.apply(this, a); }
  showActiveLineView(...a) { return appViewsMethods.showActiveLineView.apply(this, a); }
  _preferredScrollBehavior(...a) { return appViewsMethods._preferredScrollBehavior.apply(this, a); }
  scrollToLandingTop(...a) { return appViewsMethods.scrollToLandingTop.apply(this, a); }
  navigateToLanding(...a) { return appViewsMethods.navigateToLanding.apply(this, a); }
  switchLine(...a) { return appViewsMethods.switchLine.apply(this, a); }
  switchDirection(...a) { return appViewsMethods.switchDirection.apply(this, a); }
  renderMapDirectionLegend(...a) { return appViewsMethods.renderMapDirectionLegend.apply(this, a); }

  renderTargetCardLoading(...a) { return departuresMethods.renderTargetCardLoading.apply(this, a); }
  getCurrentTargetStop(...a) { return departuresMethods.getCurrentTargetStop.apply(this, a); }
  renderTargetCard(...a) { return departuresMethods.renderTargetCard.apply(this, a); }
  updateTargetFavButton(...a) { return departuresMethods.updateTargetFavButton.apply(this, a); }
  renderEtaDisplay(...a) { return departuresMethods.renderEtaDisplay.apply(this, a); }
  buildDepartureRowsHtml(...a) { return departuresMethods.buildDepartureRowsHtml.apply(this, a); }
  renderDeparturesInto(...a) { return departuresMethods.renderDeparturesInto.apply(this, a); }

  setupFleetStream(...a) { return fleetRealtimeMethods.setupFleetStream.apply(this, a); }
  closeFleetStream(...a) { return fleetRealtimeMethods.closeFleetStream.apply(this, a); }
  applyFleetSnapshot(...a) { return fleetRealtimeMethods.applyFleetSnapshot.apply(this, a); }
  startFleetPolling(...a) { return fleetRealtimeMethods.startFleetPolling.apply(this, a); }
  stopFleetPolling(...a) { return fleetRealtimeMethods.stopFleetPolling.apply(this, a); }
  startAutoRefresh(...a) { return fleetRealtimeMethods.startAutoRefresh.apply(this, a); }
  updateCountdownLabel(...a) { return fleetRealtimeMethods.updateCountdownLabel.apply(this, a); }
  updateActiveBusesCount(...a) { return fleetRealtimeMethods.updateActiveBusesCount.apply(this, a); }
  setupAudio(...a) { return fleetRealtimeMethods.setupAudio.apply(this, a); }
  toggleSound(...a) { return fleetRealtimeMethods.toggleSound.apply(this, a); }
  updateSoundIcons(...a) { return fleetRealtimeMethods.updateSoundIcons.apply(this, a); }
  playChime(...a) { return fleetRealtimeMethods.playChime.apply(this, a); }
  checkArrivalAlerts(...a) { return fleetRealtimeMethods.checkArrivalAlerts.apply(this, a); }

  _foldSearchText(...a) { return landingCatalogMethods._foldSearchText.apply(this, a); }
  _computeLineSearchKeys(...a) { return landingCatalogMethods._computeLineSearchKeys.apply(this, a); }
  _rebuildCatalogCaches(...a) { return landingCatalogMethods._rebuildCatalogCaches.apply(this, a); }
  catalogOperators(...a) { return landingCatalogMethods.catalogOperators.apply(this, a); }
  invalidateNetworkMapFilterCatalog(...a) { return landingCatalogMethods.invalidateNetworkMapFilterCatalog.apply(this, a); }
  getNetworkMapFilterCatalog(...a) { return landingCatalogMethods.getNetworkMapFilterCatalog.apply(this, a); }
  linesByOperator(...a) { return landingCatalogMethods.linesByOperator.apply(this, a); }
  pickerLines(...a) { return landingCatalogMethods.pickerLines.apply(this, a); }
  railCatalogLine(...a) { return landingCatalogMethods.railCatalogLine.apply(this, a); }
  catalogLine(...a) { return landingCatalogMethods.catalogLine.apply(this, a); }
  lineAttr(...a) { return landingCatalogMethods.lineAttr.apply(this, a); }
  renderLandingHeader(...a) { return landingCatalogMethods.renderLandingHeader.apply(this, a); }
  catalogLineTotal(...a) { return landingCatalogMethods.catalogLineTotal.apply(this, a); }
  renderLandingFeatures(...a) { return landingCatalogMethods.renderLandingFeatures.apply(this, a); }
  applyCatalog(...a) { return landingCatalogMethods.applyCatalog.apply(this, a); }
  loadNetworkRailRoutes(...a) { return landingCatalogMethods.loadNetworkRailRoutes.apply(this, a); }
  renderLandingLines(...a) { return landingCatalogMethods.renderLandingLines.apply(this, a); }

  syncLandingLineFavButtons(...a) { return landingFavoritesMethods.syncLandingLineFavButtons.apply(this, a); }
  updateActiveLineFavButton(...a) { return landingFavoritesMethods.updateActiveLineFavButton.apply(this, a); }
  renderLandingFavoriteLines(...a) { return landingFavoritesMethods.renderLandingFavoriteLines.apply(this, a); }
  renderLandingFavorites(...a) { return landingFavoritesMethods.renderLandingFavorites.apply(this, a); }
  renderFavArrivals(...a) { return landingFavoritesMethods.renderFavArrivals.apply(this, a); }
  cancelFavArrivalBatchRequests(...a) { return landingFavoritesMethods.cancelFavArrivalBatchRequests.apply(this, a); }
  fetchAndRenderFavArrivalsBatch(...a) { return landingFavoritesMethods.fetchAndRenderFavArrivalsBatch.apply(this, a); }
  fetchAndRenderFavArrivals(...a) { return landingFavoritesMethods.fetchAndRenderFavArrivals.apply(this, a); }

  landingFilterOpKey(...a) { return landingFiltersMethods.landingFilterOpKey.apply(this, a); }
  renderLandingOpLinePillsHtml(...a) { return landingFiltersMethods.renderLandingOpLinePillsHtml.apply(this, a); }
  updateLandingOpLinePills(...a) { return landingFiltersMethods.updateLandingOpLinePills.apply(this, a); }
  syncLandingOpRowOverflow(...a) { return landingFiltersMethods.syncLandingOpRowOverflow.apply(this, a); }
  renderLandingFilterTabs(...a) { return landingFiltersMethods.renderLandingFilterTabs.apply(this, a); }

  setupLandingControls(...a) { return landingSearchMethods.setupLandingControls.apply(this, a); }
  cancelLandingSearch(...a) { return landingSearchMethods.cancelLandingSearch.apply(this, a); }
  cancelGlobalSearch(...a) { return landingSearchMethods.cancelGlobalSearch.apply(this, a); }
  getLandingStopResultsKey(...a) { return landingSearchMethods.getLandingStopResultsKey.apply(this, a); }
  _buildLineSearchMatcher(...a) { return landingSearchMethods._buildLineSearchMatcher.apply(this, a); }
  setupGlobalSearch(...a) { return landingSearchMethods.setupGlobalSearch.apply(this, a); }
  selectSearchResultItem(...a) { return landingSearchMethods.selectSearchResultItem.apply(this, a); }
  renderSearchResults(...a) { return landingSearchMethods.renderSearchResults.apply(this, a); }

  platformChip(...a) { return lineAlertsMethods.platformChip.apply(this, a); }
  accessibleChip(...a) { return lineAlertsMethods.accessibleChip.apply(this, a); }
  turnaroundDelayChip(...a) { return lineAlertsMethods.turnaroundDelayChip.apply(this, a); }
  stopRestrictionChip(...a) { return lineAlertsMethods.stopRestrictionChip.apply(this, a); }
  esc(...a) { return lineAlertsMethods.esc.apply(this, a); }
  timeStringToSeconds(...a) { return lineAlertsMethods.timeStringToSeconds.apply(this, a); }
  formatTimeHHMM(...a) { return lineAlertsMethods.formatTimeHHMM.apply(this, a); }
  safeUrl(...a) { return lineAlertsMethods.safeUrl.apply(this, a); }
  decodeHtml(...a) { return lineAlertsMethods.decodeHtml.apply(this, a); }
  renderDisruptionsBanner(...a) { return lineAlertsMethods.renderDisruptionsBanner.apply(this, a); }
  renderRailAlertsBanner(...a) { return lineAlertsMethods.renderRailAlertsBanner.apply(this, a); }
  renderUpstreamOutageBanner(...a) { return lineAlertsMethods.renderUpstreamOutageBanner.apply(this, a); }
  checkUpstreamStatus(...a) { return lineAlertsMethods.checkUpstreamStatus.apply(this, a); }
  isDisruptionActive(...a) { return lineAlertsMethods.isDisruptionActive.apply(this, a); }
  _openModalBackdrop(...a) { return lineAlertsMethods._openModalBackdrop.apply(this, a); }
  _closeModalBackdrop(...a) { return lineAlertsMethods._closeModalBackdrop.apply(this, a); }
  openDisruptionsModal(...a) { return lineAlertsMethods.openDisruptionsModal.apply(this, a); }
  renderDisruptionsList(...a) { return lineAlertsMethods.renderDisruptionsList.apply(this, a); }
  openJournalismModal(...a) { return lineAlertsMethods.openJournalismModal.apply(this, a); }

  updateHeaderBrand(...a) { return lineBannerMethods.updateHeaderBrand.apply(this, a); }
  renderLineBanner(...a) { return lineBannerMethods.renderLineBanner.apply(this, a); }
  renderLineDelayStats(...a) { return lineBannerMethods.renderLineDelayStats.apply(this, a); }
  getDirectionsForLine(...a) { return lineBannerMethods.getDirectionsForLine.apply(this, a); }
  localizeDirName(...a) { return lineBannerMethods.localizeDirName.apply(this, a); }
  renderDirectionButtons(...a) { return lineBannerMethods.renderDirectionButtons.apply(this, a); }

  cancelLinePickerDebounce(...a) { return linePickerMethods.cancelLinePickerDebounce.apply(this, a); }
  openLinePicker(...a) { return linePickerMethods.openLinePicker.apply(this, a); }
  renderPickerFilterTabs(...a) { return linePickerMethods.renderPickerFilterTabs.apply(this, a); }
  renderLinePickerHeader(...a) { return linePickerMethods.renderLinePickerHeader.apply(this, a); }
  closeLinePicker(...a) { return linePickerMethods.closeLinePicker.apply(this, a); }
  renderLinePicker(...a) { return linePickerMethods.renderLinePicker.apply(this, a); }
  setupLinePicker(...a) { return linePickerMethods.setupLinePicker.apply(this, a); }

  renderRailPanel(...a) { return renderRailPanel.apply(this, a); }

  isMapWidthExpanded(...a) { return lineScheduleMethods.isMapWidthExpanded.apply(this, a); }
  getActiveScheduleContainer(...a) { return lineScheduleMethods.getActiveScheduleContainer.apply(this, a); }
  syncSchedulePlacement(...a) { return lineScheduleMethods.syncSchedulePlacement.apply(this, a); }
  loadLineSchedule(...a) { return lineScheduleMethods.loadLineSchedule.apply(this, a); }
  renderLineSchedule(...a) { return lineScheduleMethods.renderLineSchedule.apply(this, a); }

  handleNearbyStopsRequest(...a) { return lineStatusMethods.handleNearbyStopsRequest.apply(this, a); }
  openZonePicker(...a) { return lineStatusMethods.openZonePicker.apply(this, a); }
  closeZonePicker(...a) { return lineStatusMethods.closeZonePicker.apply(this, a); }
  loadNearbyStops(...a) { return lineStatusMethods.loadNearbyStops.apply(this, a); }
  resolveBusForDeparture(...a) { return lineStatusMethods.resolveBusForDeparture.apply(this, a); }
  focusBusOnMap(...a) { return lineStatusMethods.focusBusOnMap.apply(this, a); }
  _cancelRailStationRequest(...a) { return lineStatusMethods._cancelRailStationRequest.apply(this, a); }
  _createRequest(...a) { return lineStatusMethods._createRequest.apply(this, a); }
  refreshAllData(...a) { return lineStatusMethods.refreshAllData.apply(this, a); }
  maybeAutoPickActiveDirection(...a) { return lineStatusMethods.maybeAutoPickActiveDirection.apply(this, a); }

  setupMapResizeControls(...a) { return mapResizeMethods.setupMapResizeControls.apply(this, a); }
  setupEventListeners(...a) { return networkControlsMethods.setupEventListeners.apply(this, a); }
  setupDisruptionsModal(...a) { return networkControlsMethods.setupDisruptionsModal.apply(this, a); }

  networkTrainsUrl(...a) { return networkFeedsMethods.networkTrainsUrl.apply(this, a); }
  networkBusesUrl(...a) { return networkFeedsMethods.networkBusesUrl.apply(this, a); }
  _fetchNetworkFeedDeduped(...a) { return networkFeedsMethods._fetchNetworkFeedDeduped.apply(this, a); }
  refreshNetworkTrains(...a) { return networkFeedsMethods.refreshNetworkTrains.apply(this, a); }
  refreshNetworkMap(...a) { return networkFeedsMethods.refreshNetworkMap.apply(this, a); }
  applyLandingFilterToNetworkMap(...a) { return networkFeedsMethods.applyLandingFilterToNetworkMap.apply(this, a); }
  updateNetworkMapBadge(...a) { return networkFeedsMethods.updateNetworkMapBadge.apply(this, a); }

  readNetworkMapFilter(...a) { return networkFiltersMethods.readNetworkMapFilter.apply(this, a); }
  saveNetworkMapFilter(...a) { return networkFiltersMethods.saveNetworkMapFilter.apply(this, a); }
  renderNetworkTrainToggle(...a) { return networkFiltersMethods.renderNetworkTrainToggle.apply(this, a); }
  _cancelNetworkMapFilterSearchTimer(...a) { return networkFiltersMethods._cancelNetworkMapFilterSearchTimer.apply(this, a); }
  _scheduleNetworkMapFilterSearch(...a) { return networkFiltersMethods._scheduleNetworkMapFilterSearch.apply(this, a); }
  updateNetworkMapFilterHeader(...a) { return networkFiltersMethods.updateNetworkMapFilterHeader.apply(this, a); }
  syncNetworkMapFilterCheckboxes(...a) { return networkFiltersMethods.syncNetworkMapFilterCheckboxes.apply(this, a); }
  syncNetworkMapFilterOpsToggleAll(...a) { return networkFiltersMethods.syncNetworkMapFilterOpsToggleAll.apply(this, a); }
  renderNetworkMapFilter(...a) { return networkFiltersMethods.renderNetworkMapFilter.apply(this, a); }
  openNetworkMapFilter(...a) { return networkFiltersMethods.openNetworkMapFilter.apply(this, a); }
  closeNetworkMapFilter(...a) { return networkFiltersMethods.closeNetworkMapFilter.apply(this, a); }
  renderNetworkMapFilterBody(...a) { return networkFiltersMethods.renderNetworkMapFilterBody.apply(this, a); }

  setupPageVisibility(...a) { return networkLifecycleMethods.setupPageVisibility.apply(this, a); }
  wakeAnimationLoop(...a) { return networkLifecycleMethods.wakeAnimationLoop.apply(this, a); }
  startAnimationLoop(...a) { return networkLifecycleMethods.startAnimationLoop.apply(this, a); }
  setupNetworkMapObserver(...a) { return networkLifecycleMethods.setupNetworkMapObserver.apply(this, a); }
  ensureNetworkMap(...a) { return networkLifecycleMethods.ensureNetworkMap.apply(this, a); }
  setLandingForegroundInert(...a) { return networkLifecycleMethods.setLandingForegroundInert.apply(this, a); }
  setupNetworkMapFullscreen(...a) { return networkLifecycleMethods.setupNetworkMapFullscreen.apply(this, a); }
  setupLandingMapCollapse(...a) { return networkLifecycleMethods.setupLandingMapCollapse.apply(this, a); }
  startNetworkMapTimer(...a) { return networkLifecycleMethods.startNetworkMapTimer.apply(this, a); }
  stopNetworkMapTimer(...a) { return networkLifecycleMethods.stopNetworkMapTimer.apply(this, a); }
  pauseNetworkMap(...a) { return networkLifecycleMethods.pauseNetworkMap.apply(this, a); }
  resumeNetworkMap(...a) { return networkLifecycleMethods.resumeNetworkMap.apply(this, a); }
  openLineFromNetwork(...a) { return networkLifecycleMethods.openLineFromNetwork.apply(this, a); }

  setupTrafficEvents(...a) { return plannerAlarmMethods.setupTrafficEvents.apply(this, a); }
  setupProximityAlarmEvents(...a) { return plannerAlarmMethods.setupProximityAlarmEvents.apply(this, a); }
  toggleProximityAlarm(...a) { return plannerAlarmMethods.toggleProximityAlarm.apply(this, a); }
  calculateDistMeters(...a) { return plannerAlarmMethods.calculateDistMeters.apply(this, a); }
  triggerProximityAlert(...a) { return plannerAlarmMethods.triggerProximityAlert.apply(this, a); }
  dismissProximityAlert(...a) { return plannerAlarmMethods.dismissProximityAlert.apply(this, a); }
  clearProximityAlarm(...a) { return plannerAlarmMethods.clearProximityAlarm.apply(this, a); }

  cancelPlannerRequests(...a) { return plannerModalMethods.cancelPlannerRequests.apply(this, a); }
  closePlannerModal(...a) { return plannerModalMethods.closePlannerModal.apply(this, a); }
  setupPlannerEvents(...a) { return plannerModalMethods.setupPlannerEvents.apply(this, a); }
  setupPlannerAutocomplete(...a) { return plannerModalMethods.setupPlannerAutocomplete.apply(this, a); }
  renderPlannerResults(...a) { return plannerModalMethods.renderPlannerResults.apply(this, a); }

  rtSourceKey(...a) { return stopModalMethods.rtSourceKey.apply(this, a); }
  inspectStop(...a) { return stopModalMethods.inspectStop.apply(this, a); }
  renderModalDepartures(...a) { return stopModalMethods.renderModalDepartures.apply(this, a); }
  closeStopModal(...a) { return stopModalMethods.closeStopModal.apply(this, a); }
  loadModalHubConnections(...a) { return stopModalMethods.loadModalHubConnections.apply(this, a); }

  populateSelect(...a) { return stopsBrowserMethods.populateSelect.apply(this, a); }
  setStopsViewMode(...a) { return stopsBrowserMethods.setStopsViewMode.apply(this, a); }
  filterSchematicStops(...a) { return stopsBrowserMethods.filterSchematicStops.apply(this, a); }
  filterListStops(...a) { return stopsBrowserMethods.filterListStops.apply(this, a); }
  _renderStopRow(...a) { return stopsBrowserMethods._renderStopRow.apply(this, a); }
  _buildStopsListFingerprint(...a) { return stopsBrowserMethods._buildStopsListFingerprint.apply(this, a); }
  renderStopsBrowser(...a) { return stopsBrowserMethods.renderStopsBrowser.apply(this, a); }
  setTargetStop(...a) { return stopsBrowserMethods.setTargetStop.apply(this, a); }

  _buildSchematicStopCoords(...a) { return stopsSchematicRenderMethods._buildSchematicStopCoords.apply(this, a); }
  _findClosestSchematicStop(...a) { return stopsSchematicRenderMethods._findClosestSchematicStop.apply(this, a); }
  _placeSchematicVehicles(...a) { return stopsSchematicRenderMethods._placeSchematicVehicles.apply(this, a); }
  _assignSchematicVehiclesToDirs(...a) { return stopsSchematicRenderMethods._assignSchematicVehiclesToDirs.apply(this, a); }
  _renderSchematicActiveCountHtml(...a) { return stopsSchematicRenderMethods._renderSchematicActiveCountHtml.apply(this, a); }
  renderSingleSchematicTrack(...a) { return stopsSchematicRenderMethods.renderSingleSchematicTrack.apply(this, a); }
  _renderSchematicBusChip(...a) { return stopsSchematicRenderMethods._renderSchematicBusChip.apply(this, a); }
  _renderSchematicHeader(...a) { return stopsSchematicRenderMethods._renderSchematicHeader.apply(this, a); }

  _buildSchematicTopologyFingerprint(...a) { return stopsSchematicMethods._buildSchematicTopologyFingerprint.apply(this, a); }
  _buildSchematicVehiclesFingerprint(...a) { return stopsSchematicMethods._buildSchematicVehiclesFingerprint.apply(this, a); }
  _buildSchematicFingerprint(...a) { return stopsSchematicMethods._buildSchematicFingerprint.apply(this, a); }
  _captureSchematicPatchState(...a) { return stopsSchematicMethods._captureSchematicPatchState.apply(this, a); }
  _isSchematicPatchStateValid(...a) { return stopsSchematicMethods._isSchematicPatchStateValid.apply(this, a); }
  _patchSchematicVehiclesInPlace(...a) { return stopsSchematicMethods._patchSchematicVehiclesInPlace.apply(this, a); }
  renderSchematicThermometer(...a) { return stopsSchematicMethods.renderSchematicThermometer.apply(this, a); }

  shareLiveBus(...a) { return stopsShareMethods.shareLiveBus.apply(this, a); }
  copyToClipboard(...a) { return stopsShareMethods.copyToClipboard.apply(this, a); }
  fallbackCopyText(...a) { return stopsShareMethods.fallbackCopyText.apply(this, a); }
  showToast(...a) { return stopsShareMethods.showToast.apply(this, a); }
  processPendingSharedFocus(...a) { return stopsShareMethods.processPendingSharedFocus.apply(this, a); }
  highlightSchematicBus(...a) { return stopsShareMethods.highlightSchematicBus.apply(this, a); }

  renderTelemetryCockpit(...a) { return telemetryTimelineMethods.renderTelemetryCockpit.apply(this, a); }
  setTelemetryExpanded(...a) { return telemetryTimelineMethods.setTelemetryExpanded.apply(this, a); }
  renderTelemetryFields(...a) { return telemetryTimelineMethods.renderTelemetryFields.apply(this, a); }
  _computeTimelineStopState(...a) { return telemetryTimelineMethods._computeTimelineStopState.apply(this, a); }
  _filterTimelineBusesForDirection(...a) { return telemetryTimelineMethods._filterTimelineBusesForDirection.apply(this, a); }
  _patchTimelineTrack(...a) { return telemetryTimelineMethods._patchTimelineTrack.apply(this, a); }
  _buildTimelineTrackWrapperHtml(...a) { return telemetryTimelineMethods._buildTimelineTrackWrapperHtml.apply(this, a); }
  renderRouteTimeline(...a) { return telemetryTimelineMethods.renderRouteTimeline.apply(this, a); }
  updateTimelineScrollButtons(...a) { return telemetryTimelineMethods.updateTimelineScrollButtons.apply(this, a); }

  setupWorkspaceCardOrder(...a) { return workspaceReorderMethods.setupWorkspaceCardOrder.apply(this, a); }
}
