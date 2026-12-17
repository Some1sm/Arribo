'use strict';

/**
 * scripts/lib/frontend_manifest.js
 *
 * Canonical ordered manifest of frontend JS and CSS assets for all five HTML
 * shells (`index.html`, `plan.html`, `dades.html`, `fonts.html`, `sobre.html`).
 * Shared by Node `vm` test loaders (`test/helpers/frontendLoader.cjs`) and
 * HTML-to-loader / HTML-to-service-worker parity checks.
 *
 * CommonJS, no dependencies.
 */

const SHARED_UTILS_FILES = [
  'public/js/shared/formatters.js',
  'public/js/shared/fetchCache.js',
  'public/js/shared/theme.js',
  'public/js/shared/clipboard.js',
  'public/js/shared/statusViews.js',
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

const OBSERVATORI_CORE_FILES = [
  'public/js/screens/observatori/obs-core.js',
  'public/js/screens/observatori/obs-health.js',
  'public/js/screens/observatori/obs-gps-gaps.js',
  'public/js/screens/observatori/obs-gps-gaps-render.js',
  'public/js/screens/observatori/obs-adapters.js',
  'public/js/screens/observatori/obs-report.js',
  'public/js/screens/observatori/obs-report-render.js',
  'public/js/screens/observatori/obs-heatmap.js',
  'public/js/screens/observatori/obs-termometre.js',
  'public/js/screens/observatori/obs-incidents.js',
  'public/js/screens/observatori/obs-incidents-export.js',
  'public/js/screens/observatori/obs-drilldown.js',
  'public/js/screens/observatori/obs-monthly.js'
];

const OBSERVATORI_BOOT_FILE = 'public/js/screens/observatori/obs-boot.js';

const PLANNER_CORE_FILES = [
  'public/js/screens/planner/planner-core.js',
  'public/js/screens/planner/planner-bindings.js',
  'public/js/screens/planner/planner-form.js',
  'public/js/screens/planner/planner-results.js',
  'public/js/screens/planner/planner-polling.js',
  'public/js/screens/planner/planner-guide.js'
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
  'public/js/screens/main/planner-modal.js',
  'public/js/screens/main/network-controls.js',
  'public/js/screens/main/network-lifecycle.js',
  'public/js/screens/main/network-filters.js'
];

const MAIN_APP_BOOT_FILE = 'public/js/screens/main/main-boot.js';

const STORAGE_FILE = 'public/js/shared/storage.js';
const REQUESTS_FILE = 'public/js/shared/requests.js';
const PWA_FILE = 'public/js/shared/pwa.js';
const I18N_ENGINE_FILE = 'public/js/i18n/i18n.js';
const I18N_LOCALE_FILE = (lang) => `public/js/i18n/${lang}.js`;
const STOP_FEATURES_FILE = 'public/js/features/stops/stopFeatures.js';
const JOURNEYS_FILE = 'public/js/features/journeys/journeys.js';
const JOURNEY_CONTROLS_FILE = 'public/js/features/journeys/journeyControls.js';
const OPERATORS_FILE = 'public/js/screens/observatori/operators.js';
const SOURCES_FILE = 'public/js/screens/sources/sources.js';
const ABOUT_FILE = 'public/js/screens/about/about.js';

const BASE_CSS_FILE = 'public/css/base.css';
const PLAN_CSS_FILE = 'public/css/plan.css';
const DADES_CSS_FILE = 'public/css/dades.css';

const PWA_SHELL_ASSETS = [
  '/manifest.webmanifest',
  '/icons/icon-192.png',
  '/icons/icon-512.png'
];

const COMMON_BOOT_JS = [
  ...SHARED_UTILS_FILES,
  I18N_LOCALE_FILE('ca'),
  I18N_ENGINE_FILE,
  STORAGE_FILE
];

const SHELL_MANIFESTS = {
  'public/index.html': {
    html: 'public/index.html',
    route: '/index.html',
    css: [BASE_CSS_FILE],
    js: [
      ...COMMON_BOOT_JS,
      REQUESTS_FILE,
      PWA_FILE,
      STOP_FEATURES_FILE,
      JOURNEYS_FILE,
      JOURNEY_CONTROLS_FILE,
      ...MAP_FILES,
      ...NETWORK_MAP_FILES,
      ...MAIN_APP_CORE_FILES,
      MAIN_APP_BOOT_FILE
    ]
  },
  'public/plan.html': {
    html: 'public/plan.html',
    route: '/plan.html',
    css: [BASE_CSS_FILE, PLAN_CSS_FILE],
    js: [
      ...COMMON_BOOT_JS,
      REQUESTS_FILE,
      PWA_FILE,
      STOP_FEATURES_FILE,
      JOURNEYS_FILE,
      JOURNEY_CONTROLS_FILE,
      ...MAP_FILES,
      ...PLANNER_CORE_FILES,
      PLANNER_BOOT_FILE
    ]
  },
  'public/dades.html': {
    html: 'public/dades.html',
    route: '/dades.html',
    css: [BASE_CSS_FILE, DADES_CSS_FILE],
    js: [
      ...COMMON_BOOT_JS,
      PWA_FILE,
      ...OBSERVATORI_CORE_FILES,
      OPERATORS_FILE,
      OBSERVATORI_BOOT_FILE
    ]
  },
  'public/fonts.html': {
    html: 'public/fonts.html',
    route: '/fonts.html',
    css: [BASE_CSS_FILE],
    js: [
      ...COMMON_BOOT_JS,
      PWA_FILE,
      SOURCES_FILE
    ]
  },
  'public/sobre.html': {
    html: 'public/sobre.html',
    route: '/sobre.html',
    css: [BASE_CSS_FILE],
    js: [
      ...COMMON_BOOT_JS,
      PWA_FILE,
      ABOUT_FILE
    ]
  }
};

function toVersionedUrl(rel, version) {
  return `/${rel.replace(/^public\//, '')}?v=${version}`;
}

function uniqueOrdered(items) {
  const seen = new Set();
  const out = [];
  for (const item of items) {
    if (seen.has(item)) continue;
    seen.add(item);
    out.push(item);
  }
  return out;
}

function getPrecacheAssets(version) {
  const shells = Object.values(SHELL_MANIFESTS);
  const htmlRoutes = shells.map(s => s.route);
  const cssAssets = uniqueOrdered(shells.flatMap(s => s.css)).map(rel => toVersionedUrl(rel, version));
  const jsAssets = uniqueOrdered(shells.flatMap(s => s.js)).map(rel => toVersionedUrl(rel, version));
  return [
    ...htmlRoutes,
    ...PWA_SHELL_ASSETS,
    ...cssAssets,
    ...jsAssets
  ];
}

module.exports = {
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
  BASE_CSS_FILE,
  PLAN_CSS_FILE,
  DADES_CSS_FILE,
  PWA_SHELL_ASSETS,
  SHELL_MANIFESTS,
  toVersionedUrl,
  getPrecacheAssets
};
