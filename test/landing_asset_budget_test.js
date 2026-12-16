/**
 * test/landing_asset_budget_test.js
 *
 * Regression test for landing-page asset splitting and classic-script lazy loading:
 *  1. public/index.html does not eagerly load Leaflet CSS/JS, map.js, networkMap.js,
 *     journeys.js, or journeyControls.js.
 *  2. Multi-page HTML files (plan.html, dades.html, fonts.html) retain all required
 *     scripts and split stylesheets with aligned ?v= versions.
 *  3. Total initial landing CSS + JS payload stays under 400 KB raw and 95 KB gzip (level 9).
 *  4. All split CSS/JS files live flat directly under public/css/*.css and public/js/*.js.
 *  5. public/js/assetLoader.js propagates ?v=, deduplicates in-flight loads, enforces
 *     dependency order (Leaflet -> map.js -> networkMap.js -> appNetworkMap.js),
 *     and allows retry after transient load error.
 *  6. TransitApp.init() on landing (no hash) does not construct TransitMap or request
 *     Leaflet/map/active-line assets.
 */

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const zlib = require('node:zlib');

const ROOT = path.join(__dirname, '..');
const read = rel => fs.readFileSync(path.join(ROOT, rel), 'utf8').replace(/\r\n/g, '\n');
const ok = msg => console.log(`  ✓ ${msg}`);

console.log('🧪 Testing landing asset budget, HTML exclusions, and lazy assetLoader...');

const swSrc = read('public/sw.js');
const swVer = /const VERSION = '([^']+)';/.exec(swSrc)?.[1];
assert.ok(swVer, 'public/sw.js declares VERSION');

// 1. public/index.html must not eagerly load Leaflet, map.js, networkMap.js, journeys.js, journeyControls.js
{
  const indexHtml = read('public/index.html');
  for (const forbidden of [
    'leaflet.css',
    'leaflet.js',
    '/js/map.js',
    '/js/networkMap.js',
    '/js/journeys.js',
    '/js/journeyControls.js',
    '/js/appLineView.js',
    '/js/appStopModal.js',
    '/js/appLinePicker.js',
    '/js/appDisruptions.js',
    '/js/appNetworkMap.js',
    '/js/appPlanner.js',
    '/css/line-view.css',
    '/css/modals.css',
    '/css/map.css',
    '/css/planner-inline.css',
    '/css/observatori-base.css'
  ]) {
    assert.ok(!indexHtml.includes(forbidden), `public/index.html must not eagerly include ${forbidden}`);
  }
  assert.ok(indexHtml.includes(`/css/base.css?v=${swVer}`), `index.html loads /css/base.css?v=${swVer}`);
  assert.ok(indexHtml.includes(`/js/assetLoader.js?v=${swVer}`), `index.html loads /js/assetLoader.js?v=${swVer}`);
  assert.ok(indexHtml.includes(`/js/app.js?v=${swVer}`), `index.html loads /js/app.js?v=${swVer}`);
  assert.ok(
    indexHtml.indexOf('/js/assetLoader.js') < indexHtml.indexOf('/js/app.js'),
    'assetLoader.js must load before app.js'
  );
  ok('public/index.html excludes Leaflet, map/networkMap, unused planner scripts, and lazy split modules');
}

// 2. Multi-page HTML files preserve required scripts and split CSS
{
  const planHtml = read('public/plan.html');
  for (const req of [
    'leaflet.css',
    'leaflet.js',
    `/css/base.css?v=${swVer}`,
    `/css/line-view.css?v=${swVer}`,
    `/css/modals.css?v=${swVer}`,
    `/css/map.css?v=${swVer}`,
    `/css/planner-inline.css?v=${swVer}`,
    `/css/plan.css?v=${swVer}`,
    `/js/journeys.js?v=${swVer}`,
    `/js/journeyControls.js?v=${swVer}`,
    `/js/map.js?v=${swVer}`
  ]) {
    assert.ok(planHtml.includes(req), `public/plan.html must include ${req}`);
  }

  const dadesHtml = read('public/dades.html');
  for (const req of [
    `/css/base.css?v=${swVer}`,
    `/css/observatori-base.css?v=${swVer}`,
    `/css/modals.css?v=${swVer}`,
    `/css/map.css?v=${swVer}`,
    `/css/dades.css?v=${swVer}`
  ]) {
    assert.ok(dadesHtml.includes(req), `public/dades.html must include ${req}`);
  }

  const fontsHtml = read('public/fonts.html');
  for (const req of [
    `/css/base.css?v=${swVer}`,
    `/css/observatori-base.css?v=${swVer}`
  ]) {
    assert.ok(fontsHtml.includes(req), `public/fonts.html must include ${req}`);
  }
  ok('public/plan.html, public/dades.html, and public/fonts.html include all required scripts and split CSS');
}

// 3. Initial landing CSS + JS transfer budget (< 400 KB raw, < 95 KB gzip level 9)
{
  const indexHtml = read('public/index.html');
  const localAssets = [];
  for (const m of indexHtml.matchAll(/(?:href|src)="(\/(?:css|js)\/[^"?]+\.(?:css|js))(?:\?[^"]*)?"/g)) {
    localAssets.push(m[1]);
  }
  assert.ok(localAssets.length > 0, 'found local CSS/JS assets in index.html');

  let totalRaw = 0;
  let totalGz = 0;
  for (const rel of localAssets) {
    const buf = fs.readFileSync(path.join(ROOT, 'public', rel));
    totalRaw += buf.length;
    totalGz += zlib.gzipSync(buf, { level: 9 }).length;
  }

  const rawKB = totalRaw / 1024;
  const gzKB = totalGz / 1024;
  assert.ok(rawKB < 400, `Initial landing local CSS+JS raw size (${rawKB.toFixed(1)} KB) must be < 400 KB`);
  assert.ok(gzKB < 95, `Initial landing local CSS+JS gzip size (${gzKB.toFixed(1)} KB) must be < 95 KB`);
  ok(`initial landing local CSS+JS payload is ${rawKB.toFixed(1)} KB raw / ${gzKB.toFixed(1)} KB gzip (< 400 KB / < 95 KB)`);
}

// 4. Flat directory invariant for minify_public.js and sw.js
{
  for (const sub of ['public/css', 'public/js']) {
    const entries = fs.readdirSync(path.join(ROOT, sub), { withFileTypes: true });
    const dirs = entries.filter(e => e.isDirectory()).map(e => e.name);
    assert.deepEqual(dirs, [], `${sub} must remain flat (no nested directories)`);
  }
  ok('public/css and public/js remain flat directories for minify_public.js and sw.js');
}

// 5. Unit test public/js/assetLoader.js deduplication, ?v= propagation, ordering, and error retry
async function testAssetLoader() {
  const appended = [];
  const loadOrder = [];
  let failOnce = true;

  function makeNode(tag) {
    const listeners = new Map();
    return {
      tagName: tag.toUpperCase(),
      rel: '',
      href: '',
      src: '',
      integrity: '',
      crossOrigin: undefined,
      async: true,
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      _trigger(type) {
        if (type === 'load' && typeof this.onload === 'function') this.onload();
        if (type === 'error' && typeof this.onerror === 'function') this.onerror();
        for (const fn of listeners.get(type) || []) fn();
      }
    };
  }

  const sandbox = {
    console,
    Promise,
    Map,
    Set,
    document: {
      currentScript: { getAttribute: () => `/js/assetLoader.js?v=${swVer}` },
      head: {
        appendChild(node) {
          appended.push(node);
          const url = node.src || node.href;
          setImmediate(() => {
            if (url.includes('retry-me.js') && failOnce) {
              failOnce = false;
              node._trigger('error');
              return;
            }
            loadOrder.push(url);
            if (url.includes('leaflet.js')) sandbox.L = { map() {} };
            if (url.includes('/js/map.js')) sandbox.TransitMap = function TransitMap() {};
            if (url.includes('/js/networkMap.js')) sandbox.NetworkMap = function NetworkMap() {};
            if (url.includes('/js/appNetworkMap.js')) {
              sandbox.TransitApp = sandbox.TransitApp || { prototype: {} };
              sandbox.TransitApp.prototype._networkMapControllerLoaded = true;
            }
            node._trigger('load');
          });
          return node;
        }
      },
      createElement: (tag) => makeNode(tag),
      querySelector: () => null
    }
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;

  const ctx = vm.createContext(sandbox);
  vm.runInContext(read('public/js/assetLoader.js'), ctx, { filename: 'public/js/assetLoader.js' });
  const assets = sandbox.TransitAssets;
  assert.ok(assets, 'window.TransitAssets exported');
  assert.equal(assets.versionQuery, `?v=${swVer}`, 'detects ?v= version query');
  assert.equal(assets.versionedUrl('/js/map.js'), `/js/map.js?v=${swVer}`, 'appends ?v= to local assets');

  // Concurrent ensureNetworkMap() calls deduplicate and enforce Leaflet -> map.js -> networkMap.js -> appNetworkMap.js
  const [ok1, ok2] = await Promise.all([assets.ensureNetworkMap(), assets.ensureNetworkMap()]);
  assert.equal(ok1, true);
  assert.equal(ok2, true);

  const scriptLoads = loadOrder.filter(u => u.endsWith('.js') || u.includes('.js?'));
  const idxLeaflet = scriptLoads.findIndex(u => u.includes('leaflet.js'));
  const idxMap = scriptLoads.findIndex(u => u.includes('/js/map.js'));
  const idxNet = scriptLoads.findIndex(u => u.includes('/js/networkMap.js'));
  const idxCtrl = scriptLoads.findIndex(u => u.includes('/js/appNetworkMap.js'));
  assert.ok(idxLeaflet >= 0 && idxMap > idxLeaflet && idxNet > idxMap && idxCtrl > idxNet,
    `Strict dependency order preserved: ${JSON.stringify(scriptLoads)}`);

  const mapAppends = appended.filter(n => n.src && n.src.includes('/js/map.js'));
  assert.equal(mapAppends.length, 1, 'concurrent ensureNetworkMap() loads map.js only once');

  const styleAppends = appended.filter(n => n.href && n.href.includes('/css/map.css'));
  assert.equal(styleAppends.length, 1, 'concurrent ensureNetworkMap() loads map.css only once');

  // Retry after error
  const firstTry = await assets.loadScript('/js/retry-me.js');
  assert.equal(firstTry, false, 'failed script load resolves false');
  const secondTry = await assets.loadScript('/js/retry-me.js');
  assert.equal(secondTry, true, 'retry after failed script load succeeds');

  ok('assetLoader.js propagates ?v=, deduplicates concurrent loads, enforces dependency order, and recovers from errors');
}

// 6. TransitApp.init() on landing without hash must not construct TransitMap or invoke lazy map loaders
async function testLandingBootNoMap() {
  let transitMapConstructed = 0;
  let assetLoaderCalls = [];
  const storage = new Map();

  const sandbox = {
    console,
    URLSearchParams,
    AbortController,
    Map,
    Set,
    Date,
    Math,
    JSON,
    setTimeout: () => 1,
    clearTimeout: () => {},
    setInterval: () => 1,
    clearInterval: () => {},
    requestAnimationFrame: () => 1,
    cancelAnimationFrame: () => {},
    localStorage: {
      getItem: k => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v))
    },
    navigator: { language: 'ca' },
    location: { hash: '', pathname: '/', search: '' },
    history: { pushState() {}, replaceState() {} },
    matchMedia: () => ({ matches: false, addEventListener() {} }),
    fetch: () => Promise.resolve({ ok: true, json: () => Promise.resolve({ success: true, lines: [], operators: [] }) }),
    EventSource: undefined,
    IntersectionObserver: function MockIO() { this.observe = () => {}; },
    TransitMap: function MockTransitMap() { transitMapConstructed++; },
    TransitAssets: {
      ensureLeaflet: () => { assetLoaderCalls.push('ensureLeaflet'); return Promise.resolve(true); },
      ensureLineMap: () => { assetLoaderCalls.push('ensureLineMap'); return Promise.resolve(true); },
      ensureLineView: () => { assetLoaderCalls.push('ensureLineView'); return Promise.resolve(true); },
      ensureNetworkMap: () => { assetLoaderCalls.push('ensureNetworkMap'); return Promise.resolve(true); }
    },
    TransitStopFeatures: {
      loadFavoriteStops: () => [],
      loadFavoriteLines: () => [],
      updateHeaderFavoritesBadge: () => {}
    },
    TransitPwa: { init() {} },
    document: {
      hidden: false,
      documentElement: { setAttribute() {} },
      getElementById: () => null,
      querySelector: () => null,
      querySelectorAll: () => [],
      addEventListener: () => {}
    }
  };
  sandbox.window = sandbox;
  sandbox.addEventListener = () => {};

  const ctx = vm.createContext(sandbox);
  vm.runInContext(read('public/js/app.js'), ctx, { filename: 'public/js/app.js' });
  const app = vm.runInContext('new TransitApp()', ctx);
  await new Promise(resolve => setImmediate(resolve));
  await new Promise(resolve => setImmediate(resolve));

  assert.equal(transitMapConstructed, 0, 'TransitApp.init() on landing must not construct TransitMap');
  assert.equal(app.mapController, null, 'app.mapController stays null on landing boot');
  assert.deepEqual(assetLoaderCalls, [], 'TransitApp.init() on landing must not trigger lazy map/line loaders');
  ok('TransitApp.init() on landing does not construct TransitMap or request lazy map/line assets');
}

(async () => {
  await testAssetLoader();
  await testLandingBootNoMap();
  console.log('🎉 ALL LANDING ASSET BUDGET & LAZY LOADING TESTS PASSED!');
})().catch(err => {
  console.error(err);
  process.exit(1);
});
