import { ArriboI18n } from '../../i18n/i18n.js';

export function handleLangChange() {
  const t = (k, v) => (ArriboI18n ? ArriboI18n.t(k, v) : k);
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
      chipCount.textContent = t('banner.notices');
    }
  }
  const disruptionsModal = document.getElementById('disruptions-modal-backdrop');
  if (disruptionsModal?.classList.contains('active') && Array.isArray(this._lastDisruptions)) {
    const q = document.getElementById('disruptions-search-input')?.value || '';
    this.renderDisruptionsList(this._lastDisruptions, q);
  }
  this._syncLineNotFoundModal?.();
  const plannerModal = document.getElementById('planner-modal-backdrop');
  if (plannerModal?.classList.contains('active') && Array.isArray(this._lastPlannedItineraries)) {
    this.renderPlannerResults(this._lastPlannedItineraries, this._lastPlannerOrigin, this._lastPlannerDest);
  }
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
  const stopModal = document.getElementById('stop-modal-backdrop');
  if (stopModal?.classList.contains('active') && this._inspectArgs) this.inspectStop(...this._inspectArgs);
}
