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
const { parseLocalScriptPaths } = require('../../scripts/lib/html_scripts');

const ROOT = path.resolve(__dirname, '..', '..');

const OBSERVATORI_BOOT_FILE = 'public/js/screens/observatori/obs-boot.js';
const PLANNER_BOOT_FILE = 'public/js/screens/planner/planner-boot.js';
const MAIN_APP_BOOT_FILE = 'public/js/screens/main/main-boot.js';

const STORAGE_FILE = 'public/js/shared/storage.js';
const REQUESTS_FILE = 'public/js/shared/requests.js';
const PWA_FILE = 'public/js/shared/pwa.js';
const I18N_ENGINE_FILE = 'public/js/i18n/i18n.js';
const I18N_NAMESPACES = ['common', 'main', 'dades', 'plan', 'static'];
const I18N_NAMESPACE_FILE = (ns, lang) => `public/js/i18n/${ns}/${lang}.js`;
const I18N_LOCALE_FILES = (lang, namespaces = I18N_NAMESPACES) => namespaces.map((ns) => I18N_NAMESPACE_FILE(ns, lang));
const STOP_FEATURES_FILE = 'public/js/features/stops/stopFeatures.js';
const JOURNEYS_FILE = 'public/js/features/journeys/journeys.js';
const JOURNEY_CONTROLS_FILE = 'public/js/features/journeys/journeyControls.js';
const OPERATORS_FILE = 'public/js/screens/observatori/operators.js';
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
    file: 'public/dades.html',
    canonicalRoute: '/dades.html',
    aliases: ['/dades', '/dades.html', '/observatori', '/analytics'],
    minI18nKeys: 30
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

const HTML_PAGE_SCRIPTS = Object.freeze(
  Object.fromEntries(
    HTML_PAGE_FILES.map((pageFile) => [pageFile, Object.freeze(parseLocalScriptPaths(read(pageFile)))])
  )
);

function getPageScripts(pageFile) {
  if (!Object.hasOwn(HTML_PAGE_SCRIPTS, pageFile)) {
    throw new Error(`Unknown HTML page in HTML_PAGE_SCRIPTS: ${pageFile}`);
  }
  return [...HTML_PAGE_SCRIPTS[pageFile]];
}

const NON_UTIL_SHARED_FILES = new Set([STORAGE_FILE, PWA_FILE, REQUESTS_FILE]);

const SHARED_UTILS_FILES = HTML_PAGE_SCRIPTS['public/index.html'].filter(
  (file) => file.startsWith('public/js/shared/') && !NON_UTIL_SHARED_FILES.has(file)
);

const MAP_FILES = HTML_PAGE_SCRIPTS['public/index.html'].filter(
  (file) => file.startsWith('public/js/features/map/map-')
);

const NETWORK_MAP_FILES = HTML_PAGE_SCRIPTS['public/index.html'].filter(
  (file) => file.startsWith('public/js/features/map/network-')
);

const OBSERVATORI_CORE_FILES = HTML_PAGE_SCRIPTS['public/dades.html'].filter(
  (file) => file.startsWith('public/js/screens/observatori/obs-') && file !== OBSERVATORI_BOOT_FILE
);

const PLANNER_CORE_FILES = HTML_PAGE_SCRIPTS['public/plan.html'].filter(
  (file) => file.startsWith('public/js/screens/planner/') && file !== PLANNER_BOOT_FILE
);

const MAIN_APP_CORE_FILES = HTML_PAGE_SCRIPTS['public/index.html'].filter(
  (file) => file.startsWith('public/js/screens/main/') && file !== MAIN_APP_BOOT_FILE
);

const CSS_IMPORT_RE = /^[ \t]*@import[ \t]+(?:url\([ \t]*)?(?:"([^"]+)"|'([^']+)')[ \t]*\)?[ \t]*;[ \t]*$/gm;

function readAllCss() {
  const seen = new Set();
  const chunks = [];
  for (const entry of ['public/css/base.css', 'public/css/index.css', 'public/css/plan.css', 'public/css/dades.css']) {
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
      const target = path.resolve(dir, spec.split('?')[0]);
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
  listHtmlFiles,
  HTML_PAGE_MANIFEST,
  HTML_PAGE_FILES,
  HTML_PAGE_SCRIPTS,
  getPageScripts,
  STATIC_PAGE_INIT_SCRIPTS,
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
  I18N_NAMESPACES,
  I18N_NAMESPACE_FILE,
  I18N_LOCALE_FILES,
  STOP_FEATURES_FILE,
  JOURNEYS_FILE,
  JOURNEY_CONTROLS_FILE,
  OPERATORS_FILE,
  SOURCES_FILE,
  ABOUT_FILE,
  readConcat,
  runFilesInContext,
  loadSharedUtils,
  loadMap,
  loadNetworkMap,
  loadObservatori,
  loadPlanner,
  loadMainApp
};
