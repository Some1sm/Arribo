'use strict';

/**
 * test/fetch_cache_service_area_test.js
 *
 * Offline vm.runInContext tests for public/js/shared/fetchCache.js:
 *  - serviceArea() bounding-box aggregation, single-operator vs multi-operator
 *    center/zoom selection, invalid/non-trackable filtering, and contains(lat, lon)
 *  - ensureLeafletLoaded() SRI CSS/JS injection, promise deduplication,
 *    load/error resolution, and existing <script> reuse without duplicating nodes
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

function createMockDocument({ withHead = true, existingCss = false, existingScript = null } = {}) {
  const appended = [];
  const head = withHead ? {
    appendChild(node) {
      appended.push(node);
      return node;
    }
  } : null;

  function makeTag(tag) {
    const listeners = new Map();
    return {
      tagName: tag.toUpperCase(),
      rel: '',
      href: '',
      src: '',
      integrity: '',
      crossOrigin: null,
      onload: null,
      onerror: null,
      addEventListener(ev, fn, opts) {
        if (!listeners.has(ev)) listeners.set(ev, []);
        listeners.get(ev).push({ fn, opts });
      },
      dispatch(ev) {
        for (const entry of listeners.get(ev) || []) entry.fn();
      },
      _listeners: listeners
    };
  }

  const doc = {
    head,
    documentElement: {
      getAttribute() { return 'dark'; }
    },
    createElement(tag) { return makeTag(tag); },
    querySelector(sel) {
      if (existingCss && sel.startsWith('link[href=')) return { tagName: 'LINK' };
      if (existingScript && sel.startsWith('script[src=')) return existingScript;
      return null;
    },
    addEventListener() {},
    _appended: appended
  };

  return { doc, makeTag };
}

function createFetchCacheHarness({ operatorsCache = null, rawStorage = null, docOpts = {}, hasL = false } = {}) {
  const storageMap = new Map();
  if (rawStorage !== null) {
    storageMap.set('arribo_operators_cache', rawStorage);
  } else if (operatorsCache !== null) {
    storageMap.set('arribo_operators_cache', JSON.stringify(operatorsCache));
  }

  const { doc, makeTag } = createMockDocument(docOpts);

  const sandbox = {
    console,
    Date,
    Math,
    Number,
    String,
    Array,
    Object,
    Boolean,
    Map,
    Set,
    JSON,
    Promise,
    setTimeout,
    clearTimeout,
    AbortController,
    DOMException,
    document: doc,
    localStorage: {
      getItem(k) { return storageMap.has(k) ? storageMap.get(k) : null; },
      setItem(k, v) { storageMap.set(k, String(v)); },
      removeItem(k) { storageMap.delete(k); }
    }
  };
  if (hasL) sandbox.L = { version: '1.9.4' };
  sandbox.window = sandbox;
  sandbox.self = sandbox;
  sandbox.globalThis = sandbox;

  const ctx = vm.createContext(sandbox);
  fl.loadSharedUtils(ctx);

  return { ctx, sandbox, doc, makeTag, storageMap };
}

function testServiceAreaEdgeCases() {
  // Missing / corrupt / empty / non-trackable / invalid bounds -> null
  assert.equal(createFetchCacheHarness().sandbox.TransitUtils.serviceArea(), null);
  assert.equal(createFetchCacheHarness({ rawStorage: '{bad json' }).sandbox.TransitUtils.serviceArea(), null);
  assert.equal(createFetchCacheHarness({ operatorsCache: { not: 'an array' } }).sandbox.TransitUtils.serviceArea(), null);
  assert.equal(
    createFetchCacheHarness({
      operatorsCache: [{ id: 'op1', trackable: false, bounds: { minLat: 10, maxLat: 11, minLon: 20, maxLon: 21 } }]
    }).sandbox.TransitUtils.serviceArea(),
    null
  );
  assert.equal(
    createFetchCacheHarness({
      operatorsCache: [{ id: 'op1', trackable: true, bounds: { minLat: 10, maxLat: 'bad', minLon: 20, maxLon: 21 } }]
    }).sandbox.TransitUtils.serviceArea(),
    null
  );

  // Single trackable operator preserves operator center & zoom
  const singleHarness = createFetchCacheHarness({
    operatorsCache: [
      {
        id: 'op-alpha',
        trackable: true,
        center: [10.4, 20.6],
        zoom: 12,
        bounds: { minLat: 10.0, maxLat: 11.0, minLon: 20.0, maxLon: 21.0 }
      },
      {
        id: 'op-ignored',
        trackable: false,
        center: [50.0, 60.0],
        zoom: 7,
        bounds: { minLat: 49.0, maxLat: 51.0, minLon: 59.0, maxLon: 61.0 }
      }
    ]
  });
  const singleArea = singleHarness.sandbox.TransitUtils.serviceArea();
  assert.ok(singleArea);
  assert.deepStrictEqual(JSON.parse(JSON.stringify(singleArea.center)), [10.4, 20.6]);
  assert.equal(singleArea.zoom, 12);
  assert.deepStrictEqual(JSON.parse(JSON.stringify(singleArea.bounds)), [[10.0, 20.0], [11.0, 21.0]]);
  assert.equal(singleArea.contains(10.5, 20.5), true);
  assert.equal(singleArea.contains(10.0, 20.0), true);
  assert.equal(singleArea.contains(11.5, 20.5), false);

  // Multi-operator aggregates bounding box, uses midpoint center & default zoom 9,
  // and contains() checks individual operator boxes (rejecting gaps between disjoint boxes)
  const multiHarness = createFetchCacheHarness({
    operatorsCache: [
      {
        id: 'op-a',
        trackable: true,
        center: [10.5, 20.5],
        zoom: 13,
        bounds: { minLat: 10.0, maxLat: 11.0, minLon: 20.0, maxLon: 21.0 }
      },
      {
        id: 'op-b',
        trackable: true,
        center: [14.5, 24.5],
        zoom: 11,
        bounds: { minLat: 14.0, maxLat: 15.0, minLon: 24.0, maxLon: 25.0 }
      }
    ]
  });
  const multiArea = multiHarness.sandbox.TransitUtils.serviceArea();
  assert.ok(multiArea);
  assert.deepStrictEqual(JSON.parse(JSON.stringify(multiArea.center)), [12.5, 22.5]);
  assert.equal(multiArea.zoom, 9);
  assert.deepStrictEqual(JSON.parse(JSON.stringify(multiArea.bounds)), [[10.0, 20.0], [15.0, 25.0]]);
  assert.equal(multiArea.contains(10.5, 20.5), true, 'inside first operator box');
  assert.equal(multiArea.contains(14.5, 24.5), true, 'inside second operator box');
  assert.equal(multiArea.contains(12.5, 22.5), false, 'gap between disjoint boxes is outside contains()');

  ok('serviceArea aggregates bounds, applies single vs multi-operator center/zoom, and checks contains()');
}

async function testEnsureLeafletLoaded() {
  // Already loaded global L resolves immediately without touching head
  const loadedH = createFetchCacheHarness({ hasL: true });
  await loadedH.sandbox.TransitUtils.ensureLeafletLoaded();
  assert.equal(loadedH.doc._appended.length, 0);

  // Missing document.head resolves cleanly
  const noHeadH = createFetchCacheHarness({ docOpts: { withHead: false } });
  await noHeadH.sandbox.TransitUtils.ensureLeafletLoaded();

  // Injects SRI stylesheet + script, deduplicates concurrent calls, and resolves on onload
  const freshH = createFetchCacheHarness();
  const p1 = freshH.sandbox.TransitUtils.ensureLeafletLoaded();
  const p2 = freshH.sandbox.TransitUtils.ensureLeafletLoaded();
  assert.strictEqual(p1, p2, 'concurrent ensureLeafletLoaded() calls share one promise');
  assert.equal(freshH.doc._appended.length, 2, 'appends link and script once');

  const [linkEl, scriptEl] = freshH.doc._appended;
  assert.equal(linkEl.tagName, 'LINK');
  assert.equal(linkEl.rel, 'stylesheet');
  assert.equal(linkEl.href, 'https://unpkg.com/leaflet@1.9.4/dist/leaflet.css');
  assert.equal(linkEl.integrity, 'sha256-p4NxAoJBhIIN+hmNHrzRCf9tD/miZyoHS5obTRR9BMY=');
  assert.equal(linkEl.crossOrigin, '');

  assert.equal(scriptEl.tagName, 'SCRIPT');
  assert.equal(scriptEl.src, 'https://unpkg.com/leaflet@1.9.4/dist/leaflet.js');
  assert.equal(scriptEl.integrity, 'sha256-20nQCchB9co0qIjJZRGuk2/Z9VM+kNiyxNV1lvTlZBo=');
  assert.equal(scriptEl.crossOrigin, '');

  scriptEl.onload();
  await p1;

  // Resolves cleanly on onerror as well
  const errH = createFetchCacheHarness();
  const pErr = errH.sandbox.TransitUtils.ensureLeafletLoaded();
  const errScript = errH.doc._appended.find((el) => el.tagName === 'SCRIPT');
  errScript.onerror();
  await pErr;

  // Reuses existing <script> and <link> without duplicating DOM nodes
  const { makeTag } = createMockDocument();
  const existingScript = makeTag('script');
  existingScript.src = 'https://unpkg.com/leaflet@1.9.4/dist/leaflet.js';
  const reuseH = createFetchCacheHarness({ docOpts: { existingCss: true, existingScript } });
  const pReuse = reuseH.sandbox.TransitUtils.ensureLeafletLoaded();
  assert.equal(reuseH.doc._appended.length, 0, 'does not append duplicate link or script');
  assert.equal(existingScript._listeners.get('load')?.length, 1);
  assert.equal(existingScript._listeners.get('error')?.length, 1);
  assert.equal(existingScript._listeners.get('load')[0].opts?.once, true);
  existingScript.dispatch('load');
  await pReuse;

  ok('ensureLeafletLoaded injects SRI assets, deduplicates promises, handles load/error, and reuses existing tags');
}

(async () => {
  console.log('Running fetchCache serviceArea & ensureLeafletLoaded tests...');
  testServiceAreaEdgeCases();
  await testEnsureLeafletLoaded();
  console.log('All fetchCache serviceArea & ensureLeafletLoaded tests passed.');
})();
