'use strict';

/**
 * test/helpers/frontendLoader.cjs
 *
 * Shared CommonJS helper for Node `vm` tests so suites load modular frontend
 * scripts and bundled stylesheets without hardcoding individual slice paths.
 */

const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { bundleCss } = require('../../scripts/lib/css_bundle');

const ROOT = path.resolve(__dirname, '..', '..');

const SHARED_UTILS_FILES = [
  'public/js/shared/formatters.js',
  'public/js/shared/fetchCache.js',
  'public/js/shared/theme.js',
  'public/js/shared/clipboard.js',
  'public/js/shared/a11y.js',
  'public/js/shared/combobox.js',
  'public/js/shared/utils.js'
];

const MAP_FILES = [
  'public/js/features/map/map-helpers.js',
  'public/js/features/map/map-core.js',
  'public/js/features/map/map-stops.js',
  'public/js/features/map/map-vehicles.js'
];

const NETWORK_MAP_FILES = [
  'public/js/features/map/network-core.js',
  'public/js/features/map/network-routes.js',
  'public/js/features/map/network-vehicles.js'
];

const PLANNER_CORE_FILES = [
  'public/js/screens/planner/planner-core.js',
  'public/js/screens/planner/planner-bindings.js',
  'public/js/screens/planner/planner-form.js',
  'public/js/screens/planner/planner-guide.js',
  'public/js/screens/planner/planner-polling.js',
  'public/js/screens/planner/planner-results.js'
];

const PLANNER_BOOT_FILE = 'public/js/screens/planner/planner-boot.js';

const MAIN_APP_CORE_FILES = [
  'public/js/screens/main/app-core.js',
  'public/js/screens/main/fleet-realtime.js',
  'public/js/screens/main/landing-catalog.js',
  'public/js/screens/main/landing-favorites.js',
  'public/js/screens/main/landing-search.js',
  'public/js/screens/main/line-status.js',
  'public/js/screens/main/line-alerts.js',
  'public/js/screens/main/departures.js',
  'public/js/screens/main/telemetry-timeline.js',
  'public/js/screens/main/stops-browser.js',
  'public/js/screens/main/stops-schematic.js',
  'public/js/screens/main/stop-modal.js',
  'public/js/screens/main/traffic-overlay.js',
  'public/js/screens/main/proximity-alarm.js',
  'public/js/screens/main/network-controls.js',
  'public/js/screens/main/network-lifecycle.js',
  'public/js/screens/main/line-desktop.js',
  'public/js/screens/main/line-mobile.js',
  'public/js/screens/main/network-filters.js'
];

const MAIN_APP_BOOT_FILE = 'public/js/screens/main/main-boot.js';

const STORAGE_FILE = 'public/js/shared/storage.js';
const REQUESTS_FILE = 'public/js/shared/requests.js';
const PWA_FILE = 'public/js/shared/pwa.js';
const I18N_ENGINE_FILE = 'public/js/i18n/i18n.js';
const I18N_NAMESPACES = ['common', 'main', 'plan', 'static'];
const I18N_NAMESPACE_FILE = (ns, lang) => `public/js/i18n/${ns}/${lang}.js`;
const I18N_LOCALE_FILES = (lang, namespaces = I18N_NAMESPACES) => namespaces.map((ns) => I18N_NAMESPACE_FILE(ns, lang));
const STOP_FEATURES_FILE = 'public/js/features/stops/stopFeatures.js';
const JOURNEYS_FILE = 'public/js/features/journeys/journeys.js';
const JOURNEY_CONTROLS_FILE = 'public/js/features/journeys/journeyControls.js';
const SOURCES_FILE = 'public/js/screens/sources/sources.js';
const ABOUT_FILE = 'public/js/screens/about/about.js';

const HTML_PAGE_MANIFEST = [
  {
    file: 'public/index.html',
    canonicalRoute: '/index.html',
    aliases: ['/', '/index.html'],
    minI18nKeys: 90
  },
  {
    file: 'public/plan.html',
    canonicalRoute: '/plan.html',
    aliases: ['/plan', '/plan.html', '/com-anar-hi', '/itinerari', '/rutes'],
    minI18nKeys: 40
  },
  {
    file: 'public/fonts.html',
    canonicalRoute: '/fonts.html',
    aliases: ['/fonts', '/fonts.html', '/sources', '/fuentes'],
    minI18nKeys: 25,
    staticInitScript: SOURCES_FILE
  },
  {
    file: 'public/sobre.html',
    canonicalRoute: '/sobre.html',
    aliases: ['/sobre', '/sobre.html', '/about', '/info', '/contacte', '/contacto'],
    minI18nKeys: 25,
    staticInitScript: ABOUT_FILE
  }
];

const HTML_PAGE_FILES = HTML_PAGE_MANIFEST.map(p => p.file);
const STATIC_PAGE_INIT_SCRIPTS = HTML_PAGE_MANIFEST
  .filter(p => p.staticInitScript)
  .map(p => ({ page: p.file, route: p.canonicalRoute, script: p.staticInitScript }));

function read(rel) {
  return fs.readFileSync(path.resolve(ROOT, rel), 'utf8');
}

const CSS_IMPORT_RE = /^[ \t]*@import[ \t]+(?:url\([ \t]*)?(?:"([^"]+)"|'([^']+)')[ \t]*\)?[ \t]*;[ \t]*$/gm;

// /dades is built from web/: its entry stylesheet and slices live only there. The other
// entries of web/src/styles are copies of public/css (web/test/build.test.ts).
const DADES_CSS_ENTRY = 'web/src/styles/dades.css';

/** The folder an entry stylesheet lives in. */
function cssDirOf(name, root = ROOT) {
  return path.join(root, name === 'dades.css' ? 'web/src/styles' : 'public/css');
}

/** Every stylesheet the pages use, once: all of public/css and /dades's own. */
function listCssFiles(root = ROOT) {
  const under = (dir) => (fs.existsSync(dir)
    ? fs.readdirSync(dir, { recursive: true }).filter((f) => f.endsWith('.css')).map((f) => path.join(dir, f)).sort()
    : []);
  const own = path.join(root, DADES_CSS_ENTRY);
  return [...under(path.join(root, 'public/css')), ...(fs.existsSync(own) ? [own] : []), ...under(path.join(root, 'web/src/styles/dades'))];
}

function readAllCss() {
  const seen = new Set();
  const chunks = [];
  for (const entry of ['public/css/base.css', 'public/css/index.css', 'public/css/plan.css', DADES_CSS_ENTRY]) {
    const absEntry = path.resolve(ROOT, entry);
    const src = fs.readFileSync(absEntry, 'utf8');
    const dir = path.dirname(absEntry);
    const imports = [...src.matchAll(CSS_IMPORT_RE)].map((m) => m[1] ?? m[2]);
    if (imports.length === 0) {
      if (!seen.has(absEntry)) {
        seen.add(absEntry);
        chunks.push(src);
      }
      continue;
    }
    for (const spec of imports) {
      let target = path.resolve(dir, spec.split('?')[0]);
      // A shared slice is read once, from public/css.
      const twin = path.join(ROOT, 'public/css', path.relative(path.join(ROOT, 'web/src/styles'), target));
      if (entry === DADES_CSS_ENTRY && fs.existsSync(twin)) target = twin;
      if (seen.has(target)) continue;
      seen.add(target);
      chunks.push(bundleCss(target));
    }
  }
  return chunks.join('\n');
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

function listHtmlFiles() {
  const publicRoot = path.join(ROOT, 'public');
  const out = [];
  function walk(dir) {
    const entries = fs.readdirSync(dir, { withFileTypes: true })
      .sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
    for (const entry of entries) {
      const abs = path.join(dir, entry.name);
      if (entry.isDirectory()) walk(abs);
      else if (entry.isFile() && entry.name.endsWith('.html')) {
        out.push(path.relative(ROOT, abs).split(path.sep).join('/'));
      }
    }
  }
  walk(publicRoot);
  return out;
}

function readConcat(files) {
  return files.map(read).join('\n');
}

function ensureTransitRequest(target) {
  if (!target) return;
  if (typeof target.AbortController !== 'function') target.AbortController = AbortController;
  if (typeof target.DOMException !== 'function') target.DOMException = DOMException;
  if (typeof target.setTimeout !== 'function') target.setTimeout = setTimeout;
  if (typeof target.clearTimeout !== 'function') target.clearTimeout = clearTimeout;
  const hasReq = typeof target.TransitRequest === 'function'
    || (target.window && typeof target.window.TransitRequest === 'function');
  if (!hasReq) {
    vm.runInContext(read(REQUESTS_FILE), target, { filename: REQUESTS_FILE });
  }
}

function runFilesInContext(files, ctx) {
  const target = ctx && vm.isContext(ctx) ? ctx : vm.createContext(ctx || {});
  if (files.some(f => f.startsWith('public/js/screens/') || f.startsWith('public/js/features/'))) {
    ensureTransitRequest(target);
  }
  for (const rel of files) {
    vm.runInContext(read(rel), target, { filename: rel });
  }
  return target;
}

function loadSharedUtils(ctx) {
  const target = runFilesInContext(SHARED_UTILS_FILES, ctx);
  ensureTransitRequest(target);
  return target;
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
  cssDirOf,
  listCssFiles,
  listJsFiles,
  listHtmlFiles,
  HTML_PAGE_MANIFEST,
  HTML_PAGE_FILES,
  STATIC_PAGE_INIT_SCRIPTS,
  SHARED_UTILS_FILES,
  MAP_FILES,
  NETWORK_MAP_FILES,
  PLANNER_CORE_FILES,
  PLANNER_BOOT_FILE,
  MAIN_APP_CORE_FILES,
  MAIN_APP_BOOT_FILE,
  STORAGE_FILE,
  REQUESTS_FILE,
  PWA_FILE,
  I18N_ENGINE_FILE,
  I18N_NAMESPACES,
  I18N_NAMESPACE_FILE,
  I18N_LOCALE_FILES,
  STOP_FEATURES_FILE,
  JOURNEYS_FILE,
  JOURNEY_CONTROLS_FILE,
  SOURCES_FILE,
  ABOUT_FILE,
  readConcat,
  runFilesInContext,
  loadSharedUtils,
  loadMap,
  loadNetworkMap,
  loadPlanner,
  loadMainApp
};
