/**
 * Shared utility facade assembling TransitUtils from modular ES shared helpers.
 */
import * as formatters from './formatters.js';
import * as fetchCache from './fetchCache.js';
import * as theme from './theme.js';
import * as clipboard from './clipboard.js';
import * as statusViews from './statusViews.js';
import * as a11y from './a11y.js';
import { attachCombobox } from './combobox.js';

export const TransitUtils = Object.freeze({
  THEME_STORAGE_KEY: theme.THEME_STORAGE_KEY,
  MOTION_STORAGE_KEY: theme.MOTION_STORAGE_KEY,
  NERD_STORAGE_KEY: theme.NERD_STORAGE_KEY,

  // Theme, motion, nerd-mode & header/footer chrome
  renderFooterSources: theme.renderFooterSources,
  getStoredTheme: theme.getStoredTheme,
  setStoredTheme: theme.setStoredTheme,
  initThemeToggle: theme.initThemeToggle,
  getStoredMotion: theme.getStoredMotion,
  setStoredMotion: theme.setStoredMotion,
  getReducedMotion: theme.getReducedMotion,
  setReducedMotion: theme.setReducedMotion,
  prefersReducedMotion: theme.prefersReducedMotion,
  toggleReducedMotion: theme.toggleReducedMotion,
  syncMotionToggleButtons: theme.syncMotionToggleButtons,
  getStoredNerdMode: theme.getStoredNerdMode,
  getNerdMode: theme.getNerdMode,
  applyNerdMode: theme.applyNerdMode,
  setNerdMode: theme.setNerdMode,
  toggleNerdMode: theme.toggleNerdMode,
  syncNerdToggleButtons: theme.syncNerdToggleButtons,
  initHeaderSettingsMenu: theme.initHeaderSettingsMenu,

  // Accessibility & overlay coordination
  announceStatus: a11y.announceStatus,
  syncStickyHeaderOffset: a11y.syncStickyHeaderOffset,
  OverlayCoordinator: a11y.OverlayCoordinator,
  ModalFocusManager: a11y.ModalFocusManager,

  // Combobox
  attachCombobox,

  // Formatting, coordinates, colors & freshness
  esc: formatters.esc,
  safeUrl: formatters.safeUrl,
  safeCssColor: formatters.safeCssColor,
  chipTextColor: formatters.chipTextColor,
  contrastInk: formatters.contrastInk,
  isRailLineId: formatters.isRailLineId,
  lineKey: formatters.lineKey,
  applyLineColors: formatters.applyLineColors,
  parseCoord: formatters.parseCoord,
  pickCoord: formatters.pickCoord,
  parseCoordPair: formatters.parseCoordPair,
  formatCoordAttr: formatters.formatCoordAttr,
  freshness: formatters.freshness,
  timeStringToSeconds: formatters.timeStringToSeconds,
  formatTimeHHMM: formatters.formatTimeHHMM,
  formatSignedDelay: formatters.formatSignedDelay,
  formatPct: formatters.formatPct,

  // Fetch cache, service area, season provenance, tiles & lazy Leaflet
  fetchSharedJson: fetchCache.fetchSharedJson,
  fetchLines: fetchCache.fetchLines,
  fetchMoventisSummary: fetchCache.fetchMoventisSummary,
  serviceArea: fetchCache.serviceArea,
  seasonProvenance: fetchCache.seasonProvenance,
  showSeasonPill: fetchCache.showSeasonPill,
  getTileLayerUrl: fetchCache.getTileLayerUrl,
  ensureLeafletLoaded: fetchCache.ensureLeafletLoaded,

  // Clipboard & status view builders
  copyTextWithFeedback: clipboard.copyTextWithFeedback,
  renderLoadingState: statusViews.renderLoadingState,
  renderErrorState: statusViews.renderErrorState
});

export default TransitUtils;
