'use strict';

/**
 * test/helpers/frontendLoader.cjs
 *
 * Shared CommonJS helper for Node `vm` tests so suites load modular frontend
 * scripts and bundled stylesheets without hardcoding individual slice paths.
 */

const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const vm = require('node:vm');
const { bundleCss } = require('../../scripts/lib/css_bundle');
const { bundleForVm } = require('../../scripts/lib/js_bundle');

const ROOT = path.resolve(__dirname, '..', '..');

const SHARED_UTILS_FILES = [
  'public/js/shared/formatters.js',
  'public/js/shared/fetchCache.js',
  'public/js/shared/theme.js',
  'public/js/shared/clipboard.js',
  'public/js/shared/statusViews.js',
  'public/js/shared/a11y.js',
  'public/js/shared/combobox.js',
  'public/js/shared/screenStore.js',
  'public/js/shared/utils.js'
];

const MAP_FILES = [
  'public/js/features/map/map-helpers.js',
  'public/js/features/map/map-store.js',
  'public/js/features/map/map-core.js',
  'public/js/features/map/map-stops.js',
  'public/js/features/map/map-itinerary.js',
  'public/js/features/map/map-camera.js',
  'public/js/features/map/map-vehicle-popups.js',
  'public/js/features/map/map-vehicles.js'
];

const NETWORK_MAP_FILES = [
  'public/js/features/map/network-store.js',
  'public/js/features/map/network-helpers.js',
  'public/js/features/map/network-core.js',
  'public/js/features/map/network-routes.js',
  'public/js/features/map/network-popups.js',
  'public/js/features/map/network-vehicles.js'
];

const OBSERVATORI_CORE_FILES = [
  'public/js/screens/observatori/obs-store.js',
  'public/js/screens/observatori/obs-format.js',
  'public/js/screens/observatori/obs-core.js',
  'public/js/screens/observatori/obs-bindings.js',
  'public/js/screens/observatori/obs-health.js',
  'public/js/screens/observatori/obs-gps-gaps.js',
  'public/js/screens/observatori/obs-gps-gaps-detail.js',
  'public/js/screens/observatori/obs-gps-gaps-render.js',
  'public/js/screens/observatori/obs-adapters.js',
  'public/js/screens/observatori/obs-report.js',
  'public/js/screens/observatori/obs-report-tables.js',
  'public/js/screens/observatori/obs-report-sections.js',
  'public/js/screens/observatori/obs-report-render.js',
  'public/js/screens/observatori/obs-heatmap.js',
  'public/js/screens/observatori/obs-termometre.js',
  'public/js/screens/observatori/obs-incidents.js',
  'public/js/screens/observatori/obs-incidents-render.js',
  'public/js/screens/observatori/obs-incidents-export.js',
  'public/js/screens/observatori/obs-drilldown.js',
  'public/js/screens/observatori/obs-drilldown-helpers.js',
  'public/js/screens/observatori/obs-monthly.js'
];

const OBSERVATORI_BOOT_FILE = 'public/js/screens/observatori/obs-boot.js';

const PLANNER_CORE_FILES = [
  'public/js/screens/planner/planner-store.js',
  'public/js/screens/planner/planner-core.js',
  'public/js/screens/planner/planner-bindings.js',
  'public/js/screens/planner/planner-form.js',
  'public/js/screens/planner/planner-guide.js',
  'public/js/screens/planner/planner-polling.js',
  'public/js/screens/planner/planner-itinerary-render.js',
  'public/js/screens/planner/planner-results.js'
];

const PLANNER_BOOT_FILE = 'public/js/screens/planner/planner-boot.js';

const MAIN_APP_CORE_FILES = [
  'public/js/screens/main/app-store.js',
  'public/js/screens/main/app-core.js',
  'public/js/screens/main/app-routing.js',
  'public/js/screens/main/app-views.js',
  'public/js/screens/main/fleet-realtime.js',
  'public/js/screens/main/landing-catalog.js',
  'public/js/screens/main/landing-filters.js',
  'public/js/screens/main/landing-lang.js',
  'public/js/screens/main/line-picker.js',
  'public/js/screens/main/landing-favorites.js',
  'public/js/screens/main/landing-search.js',
  'public/js/screens/main/landing-search-render.js',
  'public/js/screens/main/line-status.js',
  'public/js/screens/main/line-banner.js',
  'public/js/screens/main/line-rail-panel.js',
  'public/js/screens/main/line-alerts.js',
  'public/js/screens/main/departures.js',
  'public/js/screens/main/departures-rows.js',
  'public/js/screens/main/telemetry-timeline.js',
  'public/js/screens/main/stops-browser.js',
  'public/js/screens/main/line-schedule.js',
  'public/js/screens/main/stops-share.js',
  'public/js/screens/main/stops-schematic.js',
  'public/js/screens/main/stops-schematic-render.js',
  'public/js/screens/main/stop-modal.js',
  'public/js/screens/main/planner-modal.js',
  'public/js/screens/main/planner-modal-render.js',
  'public/js/screens/main/planner-alarm.js',
  'public/js/screens/main/network-controls.js',
  'public/js/screens/main/workspace-reorder.js',
  'public/js/screens/main/network-lifecycle.js',
  'public/js/screens/main/map-resize.js',
  'public/js/screens/main/network-filters.js',
  'public/js/screens/main/network-feeds.js'
];

const MAIN_APP_BOOT_FILE = 'public/js/screens/main/main-boot.js';

const STORAGE_FILE = 'public/js/shared/storage.js';
const REQUESTS_FILE = 'public/js/shared/requests.js';
const PWA_FILE = 'public/js/shared/pwa.js';
const I18N_ENGINE_FILE = 'public/js/i18n/i18n.js';
const I18N_LOCALE_FILE = (lang) => `public/js/i18n/${lang}.js`;
const STOP_FEATURES_FILE = 'public/js/features/stops/stopFeatures.js';
const STOP_FEATURES_FILES = [
  'public/js/features/stops/stopFeatures.js',
  'public/js/features/stops/zonePicker.js'
];
const JOURNEYS_FILE = 'public/js/features/journeys/journeys.js';
const JOURNEY_CONTROLS_FILE = 'public/js/features/journeys/journeyControls.js';
const OPERATORS_FILE = 'public/js/screens/observatori/operators.js';
const SOURCES_FILE = 'public/js/screens/sources/sources.js';
const ABOUT_FILE = 'public/js/screens/about/about.js';

function read(rel) {
  return fs.readFileSync(path.resolve(ROOT, rel), 'utf8');
}

function readAllCss() {
  return ['public/css/base.css', 'public/css/plan.css', 'public/css/dades.css']
    .map(bundleCss)
    .join('\n');
}

function listJsFiles() {
  const jsRoot = path.join(ROOT, 'public', 'js');
  const out = [];
  function walk(dir) {
    const entries = fs.readdirSync(dir, { withFileTypes: true })
      .sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
    for (const entry of entries) {
      const abs = path.join(dir, entry.name);
      if (entry.isDirectory()) walk(abs);
      else if (entry.isFile() && entry.name.endsWith('.js')) {
        out.push(path.relative(ROOT, abs).split(path.sep).join('/'));
      }
    }
  }
  walk(jsRoot);
  return out;
}

function readConcat(files) {
  return files.map(read).join('\n');
}

function isFrontendEsmFile(rel) {
  const norm = rel.split(path.sep).join('/');
  return norm.startsWith('public/js/') && norm.endsWith('.js');
}

function exposeExportsToContext(target, exportsObj) {
  if (!exportsObj || typeof exportsObj !== 'object') return;
  for (const [k, v] of Object.entries(exportsObj)) {
    if (k === 'default') continue;
    try { target[k] = v; } catch {}
    if (target.window && target.window !== target) {
      try { target.window[k] = v; } catch {}
    }
  }
}

const KNOWN_SANDBOX_MODULES = [
  { rel: 'public/js/i18n/i18n.js', globalName: 'ArriboI18n', exports: ['ArriboI18n', 'default'] },
  { rel: 'public/js/shared/utils.js', globalName: 'TransitUtils', exports: ['TransitUtils', 'default'] },
  { rel: 'public/js/shared/storage.js', globalName: 'TransitStorage', exports: ['TransitStorage', 'default'] },
  { rel: 'public/js/shared/requests.js', globalName: 'TransitRequest', exports: ['TransitRequest', 'default'] },
  { rel: 'public/js/shared/pwa.js', globalName: 'TransitPwa', exports: ['TransitPwa', 'default'] },
  { rel: 'public/js/shared/a11y.js', globalName: 'ModalFocusManager', exports: ['ModalFocusManager', 'LiveAnnouncer', 'initStickyHeaderOffset', 'TransitA11y'] },
  { rel: 'public/js/shared/combobox.js', globalName: 'ComboboxController', exports: ['ComboboxController', 'default'] },
  { rel: 'public/js/shared/statusViews.js', globalName: 'TransitStatusViews', exports: ['TransitStatusViews', 'default'] },
  { rel: 'public/js/shared/theme.js', globalName: 'TransitTheme', exports: ['TransitTheme', 'default'] },
  { rel: 'public/js/shared/clipboard.js', globalName: 'TransitClipboard', exports: ['TransitClipboard', 'default'] },
  { rel: 'public/js/shared/fetchCache.js', globalName: 'TransitFetchCache', exports: ['TransitFetchCache', 'default'] },
  { rel: 'public/js/shared/formatters.js', globalName: 'TransitFormatters', exports: ['TransitFormatters', 'default'] },
  { rel: 'public/js/features/stops/stopFeatures.js', globalName: 'TransitStopFeatures', exports: ['TransitStopFeatures', 'default'] },
  { rel: 'public/js/features/journeys/journeys.js', globalName: 'TransitJourneys', exports: ['TransitJourneys', 'default'] },
  { rel: 'public/js/features/journeys/journeyControls.js', globalName: 'JourneyControls', exports: ['JourneyControls', 'default'] },
  { rel: 'public/js/features/map/map-core.js', globalName: 'TransitMap', exports: ['TransitMap', 'default'] },
  { rel: 'public/js/features/map/network-core.js', globalName: 'NetworkMap', exports: ['NetworkMap', 'default'] }
];

function collectExternalGlobals(esmFiles, target) {
  const included = new Set(esmFiles.map((f) => path.normalize(path.resolve(ROOT, f))));
  const externalGlobals = new Map();
  for (const mod of KNOWN_SANDBOX_MODULES) {
    const abs = path.normalize(path.resolve(ROOT, mod.rel));
    if (included.has(abs)) continue;
    const val = target[mod.globalName] ?? target.window?.[mod.globalName];
    if (val !== undefined) {
      if (target[mod.globalName] === undefined) target[mod.globalName] = val;
      externalGlobals.set(abs, { exports: mod.exports, defaultGlobal: mod.globalName });
    }
  }
  return externalGlobals;
}

function runFilesInContext(files, ctx) {
  const target = ctx && vm.isContext(ctx) ? ctx : vm.createContext(ctx || {});
  const esmFiles = [];
  const classicFiles = [];
  for (const rel of files) {
    if (isFrontendEsmFile(rel)) esmFiles.push(rel);
    else classicFiles.push(rel);
  }
  if (esmFiles.length > 0) {
    const externalGlobals = collectExternalGlobals(esmFiles, target);
    const bundled = bundleForVm(esmFiles, { externalGlobals });
    vm.runInContext(bundled, target, { filename: esmFiles[esmFiles.length - 1] });
    exposeExportsToContext(target, target.__arriboVmExports);
    delete target.__arriboVmExports;
  }
  for (const rel of classicFiles) {
    vm.runInContext(read(rel), target, { filename: rel });
  }
  return target;
}

/**
 * Import a frontend ES module directly via Node's native dynamic import().
 */
function importModule(rel) {
  const abs = path.isAbsolute(rel) ? rel : path.resolve(ROOT, rel);
  return import(pathToFileURL(abs).href);
}

function loadSharedUtils(ctx) {
  return runFilesInContext(SHARED_UTILS_FILES, ctx);
}

function loadMap(ctx) {
  return runFilesInContext(MAP_FILES, ctx);
}

function loadNetworkMap(ctx) {
  return runFilesInContext(NETWORK_MAP_FILES, ctx);
}

function loadScreen(coreFiles, bootFile, ctx, opts = {}) {
  const includeBoot = Boolean(opts && (opts.includeBoot ?? opts.boot));
  const files = includeBoot ? [...coreFiles, bootFile] : coreFiles;
  return runFilesInContext(files, ctx);
}

function loadObservatori(ctx, opts) {
  return loadScreen(OBSERVATORI_CORE_FILES, OBSERVATORI_BOOT_FILE, ctx, opts);
}

function loadPlanner(ctx, opts) {
  return loadScreen(PLANNER_CORE_FILES, PLANNER_BOOT_FILE, ctx, opts);
}

function loadMainApp(ctx, opts) {
  return loadScreen(MAIN_APP_CORE_FILES, MAIN_APP_BOOT_FILE, ctx, opts);
}

module.exports = {
  ROOT,
  read,
  bundleCss,
  readAllCss,
  listJsFiles,
  SHARED_UTILS_FILES,
  MAP_FILES,
  NETWORK_MAP_FILES,
  OBSERVATORI_CORE_FILES,
  OBSERVATORI_BOOT_FILE,
  PLANNER_CORE_FILES,
  PLANNER_BOOT_FILE,
  MAIN_APP_CORE_FILES,
  MAIN_APP_BOOT_FILE,
  STORAGE_FILE,
  REQUESTS_FILE,
  PWA_FILE,
  I18N_ENGINE_FILE,
  I18N_LOCALE_FILE,
  STOP_FEATURES_FILE,
  STOP_FEATURES_FILES,
  JOURNEYS_FILE,
  JOURNEY_CONTROLS_FILE,
  OPERATORS_FILE,
  SOURCES_FILE,
  ABOUT_FILE,
  readConcat,
  runFilesInContext,
  importModule,
  loadSharedUtils,
  loadMap,
  loadNetworkMap,
  loadObservatori,
  loadPlanner,
  loadMainApp
};
