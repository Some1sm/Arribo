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
const manifest = require('../../scripts/lib/frontend_manifest');

const ROOT = path.resolve(__dirname, '..', '..');

const {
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
  JOURNEYS_FILE,
  JOURNEY_CONTROLS_FILE,
  OPERATORS_FILE,
  SOURCES_FILE,
  ABOUT_FILE,
  PWA_SHELL_ASSETS,
  SHELL_MANIFESTS,
  getPrecacheAssets
} = manifest;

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

function runFilesInContext(files, ctx) {
  const target = ctx && vm.isContext(ctx) ? ctx : vm.createContext(ctx || {});
  for (const rel of files) {
    vm.runInContext(read(rel), target, { filename: rel });
  }
  return target;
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

function loadObservatori(ctx, opts = {}) {
  const includeBoot = Boolean(opts && (opts.includeBoot ?? opts.boot));
  const files = includeBoot
    ? [...OBSERVATORI_CORE_FILES, OPERATORS_FILE, OBSERVATORI_BOOT_FILE]
    : OBSERVATORI_CORE_FILES;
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
  JOURNEYS_FILE,
  JOURNEY_CONTROLS_FILE,
  OPERATORS_FILE,
  SOURCES_FILE,
  ABOUT_FILE,
  PWA_SHELL_ASSETS,
  SHELL_MANIFESTS,
  getPrecacheAssets,
  readConcat,
  runFilesInContext,
  loadSharedUtils,
  loadMap,
  loadNetworkMap,
  loadObservatori,
  loadPlanner,
  loadMainApp
};
