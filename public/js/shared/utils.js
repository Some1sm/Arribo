/**
 * Thin facade assembling window.TransitUtils from window.__ArriboShared modules.
 * Preserves 100% of the legacy TransitUtils public API and exports shared DRY helpers.
 */
(function (global) {
  'use strict';

  const s = global.__ArriboShared || {};

  function bindAccessibleTooltip(triggerEl, tooltipEl, overlayId, text) {
    if (!triggerEl) return;
    triggerEl.removeAttribute('data-tooltip');
    if (tooltipEl && text !== undefined) tooltipEl.textContent = text;
    if (!tooltipEl || triggerEl.dataset?.bound) return;
    if (triggerEl.dataset) triggerEl.dataset.bound = '1';

    const doc = global.document;
    const coordinator = s.OverlayCoordinator || global.TransitUtils?.OverlayCoordinator;
    let pointerOnTrigger = false;
    let pointerOnTooltip = false;
    let suppressHoverUntilLeave = false;

    const isInside = (node) => Boolean(
      node && (
        node === triggerEl
        || node === tooltipEl
        || triggerEl.contains?.(node)
        || tooltipEl.contains?.(node)
      )
    );

    const close = () => {
      pointerOnTooltip = false;
      tooltipEl.hidden = true;
    };

    const open = () => {
      coordinator?.dismissAll?.(overlayId);
      tooltipEl.hidden = false;
    };

    if (overlayId) {
      coordinator?.register?.(overlayId, {
        isOpen: () => !tooltipEl.hidden,
        close
      });
    }

    triggerEl.addEventListener('mouseenter', () => {
      pointerOnTrigger = true;
      if (suppressHoverUntilLeave) return;
      open();
    });

    triggerEl.addEventListener('mouseleave', (e) => {
      pointerOnTrigger = false;
      if (isInside(e?.relatedTarget) || pointerOnTooltip) return;
      suppressHoverUntilLeave = false;
      if (doc?.activeElement !== triggerEl) close();
    });

    triggerEl.addEventListener('focus', () => {
      suppressHoverUntilLeave = false;
      open();
    });

    triggerEl.addEventListener('blur', (e) => {
      if (isInside(e?.relatedTarget)) return;
      close();
    });

    triggerEl.addEventListener('click', (e) => {
      e?.stopPropagation?.();
      suppressHoverUntilLeave = false;
      open();
    });

    tooltipEl.addEventListener('mouseenter', () => {
      pointerOnTooltip = true;
    });

    tooltipEl.addEventListener('mouseleave', (e) => {
      pointerOnTooltip = false;
      if (isInside(e?.relatedTarget) || pointerOnTrigger) return;
      suppressHoverUntilLeave = false;
      if (doc?.activeElement !== triggerEl) close();
    });

    tooltipEl.addEventListener('click', (e) => {
      e?.stopPropagation?.();
    });

    if (typeof doc?.addEventListener === 'function') {
      doc.addEventListener('click', (e) => {
        if (tooltipEl.hidden || isInside(e?.target)) return;
        close();
      });

      doc.addEventListener('keydown', (e) => {
        if (e.key !== 'Escape' || tooltipEl.hidden || e.defaultPrevented) return;
        e.preventDefault?.();
        if (pointerOnTrigger) suppressHoverUntilLeave = true;
        close();
      });
    }
  }

  const TransitUtils = {
    THEME_STORAGE_KEY: s.THEME_STORAGE_KEY || 'arribo_theme',
    MOTION_STORAGE_KEY: s.MOTION_STORAGE_KEY || 'arribo_motion',
    NERD_STORAGE_KEY: s.NERD_STORAGE_KEY || 'arribo_nerd_mode',

    // Theme, motion, nerd-mode & header/footer chrome
    renderFooterSources: s.renderFooterSources,
    getStoredTheme: s.getStoredTheme,
    setStoredTheme: s.setStoredTheme,
    initThemeToggle: s.initThemeToggle,
    initStaticPageShell: s.initStaticPageShell,
    getStoredMotion: s.getStoredMotion,
    setStoredMotion: s.setStoredMotion,
    getReducedMotion: s.getReducedMotion,
    setReducedMotion: s.setReducedMotion,
    prefersReducedMotion: s.prefersReducedMotion,
    toggleReducedMotion: s.toggleReducedMotion,
    syncMotionToggleButtons: s.syncMotionToggleButtons,
    getStoredNerdMode: s.getStoredNerdMode,
    getNerdMode: s.getNerdMode,
    applyNerdMode: s.applyNerdMode,
    setNerdMode: s.setNerdMode,
    toggleNerdMode: s.toggleNerdMode,
    syncNerdToggleButtons: s.syncNerdToggleButtons,
    initHeaderSettingsMenu: s.initHeaderSettingsMenu,

    // Accessibility & overlay coordination
    announceStatus: s.announceStatus,
    syncStickyHeaderOffset: s.syncStickyHeaderOffset,
    OverlayCoordinator: s.OverlayCoordinator,
    ModalFocusManager: s.ModalFocusManager,
    syncDisclosureButton: s.syncDisclosureButton,
    disclosureAttrs: s.disclosureAttrs,
    bindAccessibleTooltip,
    refreshMarkerPopup: s.refreshMarkerPopup,
    clearMarkerPopupState: s.clearMarkerPopupState,
    renderScrollableRegion: s.renderScrollableRegion,

    // Combobox
    attachCombobox: s.attachCombobox,

    // Formatting, coordinates, colors & freshness
    t: s.t,
    esc: s.esc,
    safeUrl: s.safeUrl,
    safeCssColor: s.safeCssColor,
    chipTextColor: s.chipTextColor,
    contrastInk: s.contrastInk,
    isRailLineId: s.isRailLineId,
    lineKey: s.lineKey,
    applyLineColors: s.applyLineColors,
    parseCoord: s.parseCoord,
    pickCoord: s.pickCoord,
    parseCoordPair: s.parseCoordPair,
    formatCoordAttr: s.formatCoordAttr,
    freshness: s.freshness,
    timeStringToSeconds: s.timeStringToSeconds,
    formatTimeHHMM: s.formatTimeHHMM,
    formatSignedDelay: s.formatSignedDelay,
    formatPct: s.formatPct,
    resolveDirection: s.resolveDirection,
    isEstimatedVehicle: s.isEstimatedVehicle,
    formatFriendlyBusLabel: s.formatFriendlyBusLabel,
    allEstimatedVehicles: s.allEstimatedVehicles,
    normalizeDisplayLineName: s.normalizeDisplayLineName,

    // Fetch cache, service area, season provenance, tiles & lazy Leaflet
    fetchSharedJson: s.fetchSharedJson,
    fetchLines: s.fetchLines,
    fetchMoventisSummary: s.fetchMoventisSummary,
    serviceArea: s.serviceArea,
    seasonProvenance: s.seasonProvenance,
    showSeasonPill: s.showSeasonPill,
    getTileLayerUrl: s.getTileLayerUrl,
    ensureLeafletLoaded: s.ensureLeafletLoaded,
    bindMapPopupHandlers: s.bindMapPopupHandlers,

    // Clipboard
    copyTextWithFeedback: s.copyTextWithFeedback,

    // Error recovery & contextual report drawer
    setLastError: s.setLastError,
    getLastError: s.getLastError,
    clearLastError: s.clearLastError,
    buildErrorStateHtml: s.buildErrorStateHtml,
    renderErrorState: s.renderErrorState,
    showErrorBanner: s.showErrorBanner,
    clearErrorBanner: s.clearErrorBanner,
    collectReportDiagnostics: s.collectReportDiagnostics,
    formatReportDiagnostics: s.formatReportDiagnostics,
    openReportDrawer: s.openReportDrawer,
    closeReportDrawer: s.closeReportDrawer,
    initReportDrawer: s.initReportDrawer
  };

  global.TransitUtils = Object.freeze(TransitUtils);
})(typeof window !== 'undefined' ? window : globalThis);
