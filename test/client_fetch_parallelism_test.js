'use strict';

/**
 * test/client_fetch_parallelism_test.js
 *
 * Regression tests for client-side fetch parallelization and in-flight request reuse:
 * 1. Initial network map reveal (default 'all' filter) launches /api/trains and
 *    /api/moventis concurrently with bus geometry & vehicles, and applies each
 *    viewport feed independently as soon as it settles (guarded by seq checks).
 * 2. Non-default network map filter fits to filtered geometry before launching
 *    viewport feeds against the fitted bounds.
 * 3. Deep-link init() launches /api/line/:id/stats concurrently with /api/line/:id.
 * 4. Interactive switchLine() deduplicates in-flight /api/line/:id/stats (0 aborts)
 *    while switching to a different line still aborts the previous stats request.
 * 5. Auto-picking an active direction hydrates from the probed payload with at most
 *    2 /api/line/:id requests while still fetching /api/line/:id/target-eta.
 */

const assert = require('node:assert/strict');
const vm = require('node:vm');
const fl = require('./helpers/frontendLoader.cjs');

const ok = (msg) => console.log(`  ✓ ${msg}`);

function deferred() {
  let resolve, reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

async function flushMicrotasks(rounds = 10) {
  for (let i = 0; i < rounds; i++) {
    await new Promise(r => setImmediate(r));
  }
}

function createHarness() {
  const elements = new Map();
  const pendingFetches = [];

  function makeClassList(initial = []) {
    const set = new Set(initial);
    return {
      add(...cs) { cs.forEach(c => set.add(c)); },
      remove(...cs) { cs.forEach(c => set.delete(c)); },
      toggle(c, force) {
        if (force === undefined) {
          if (set.has(c)) set.delete(c);
          else set.add(c);
        } else if (force) {
          set.add(c);
        } else {
          set.delete(c);
        }
        return set.has(c);
      },
      contains(c) { return set.has(c); }
    };
  }

  function makeEl(id, extra = {}) {
    return {
      id,
      tagName: extra.tagName || 'DIV',
      value: '',
      innerHTML: '',
      textContent: '',
      title: '',
      hidden: false,
      style: {},
      dataset: {},
      children: [],
      classList: makeClassList(extra.classes || []),
      addEventListener() {},
      setAttribute() {},
      getAttribute() { return null; },
      removeAttribute() {},
      appendChild(c) { this.children.push(c); return c; },
      replaceChildren() { this.children = []; },
      querySelector() { return null; },
      querySelectorAll() { return []; },
      closest() { return null; }
    };
  }

  function fakeFetch(url, opts = {}) {
    const d = deferred();
    const sig = opts.signal || null;
    const record = {
      url: String(url),
      aborted: false,
      settled: false,
      resolveJson(body, { ok: isOk = true, status = 200 } = {}) {
        if (record.settled) return;
        record.settled = true;
        d.resolve({ ok: isOk, status, json: async () => body });
      },
      rejectWith(err) {
        if (record.settled) return;
        record.settled = true;
        d.reject(err);
      }
    };
    pendingFetches.push(record);
    if (sig) {
      const onAbort = () => {
        record.aborted = true;
        if (!record.settled) {
          record.settled = true;
          d.reject(new DOMException('The operation was aborted.', 'AbortError'));
        }
      };
      if (sig.aborted) onAbort();
      else sig.addEventListener('abort', onAbort, { once: true });
    }
    return d.promise;
  }

  const documentObj = {
    title: '',
    hidden: false,
    documentElement: makeEl('html'),
    body: makeEl('body'),
    getElementById(id) {
      if (!elements.has(id)) elements.set(id, makeEl(id));
      return elements.get(id);
    },
    createElement(tag) { return makeEl(`el-${tag}`, { tagName: tag.toUpperCase() }); },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    addEventListener() {}
  };

  const sandbox = {
    console: { log() {}, warn() {}, error() {} },
    setTimeout,
    clearTimeout,
    setInterval,
    clearInterval,
    AbortController,
    DOMException,
    URLSearchParams,
    Map,
    Set,
    Date,
    Math,
    JSON,
    Array,
    Object,
    String,
    Number,
    Boolean,
    RegExp,
    Promise,
    Error,
    TypeError,
    encodeURIComponent,
    decodeURIComponent,
    fetch: fakeFetch,
    localStorage: { getItem: () => null, setItem: () => {}, removeItem: () => {} },
    navigator: { language: 'ca', onLine: true },
    history: { replaceState() {}, pushState() {} },
    location: { hash: '', search: '', pathname: '/' },
    scrollTo() {},
    requestAnimationFrame: () => 1,
    cancelAnimationFrame() {},
    document: documentObj,
    TransitMap: class TransitMap {
      setTheme() {}
      clearAll() {}
      clearVehicleTrail() {}
      renderStops() {}
      updateBusMarkers() {}
      highlightBus() {}
      invalidateSize() {}
      toggleTrafficHeatmap() {}
    }
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  sandbox.addEventListener = () => {};
  sandbox.matchMedia = () => ({ matches: false, addEventListener() {} });

  vm.createContext(sandbox);
  fl.loadSharedUtils(sandbox);
  sandbox.TransitUtils = {
    ...sandbox.TransitUtils,
    isRailLineId: (id) => typeof id === 'string' && id.includes(':'),
    contrastInk: () => '#ffffff',
    t: (k) => k
  };
  fl.runFilesInContext([fl.REQUESTS_FILE], sandbox);
  fl.loadMainApp(sandbox);
  vm.runInContext('this.__TransitApp = TransitApp;', sandbox);

  function createApp(overrides = {}) {
    const app = Object.create(sandbox.__TransitApp.prototype);
    app.isTabVisible = true;
    app.activeLineId = null;
    app.activeDirection = '0';
    app.activeLineData = null;
    app.activeBuses = [];
    app.allStops = [];
    app.availableLines = [];
    app.catalogAllLines = [];
    app.targetStopsByLine = {};
    app.favoriteStops = [];
    app.favoriteLines = [];
    app.lineCache = new Map();
    app.targetEtaCache = new Map();
    app.TARGET_ETA_TTL_MS = 60000;
    app.activeRequestSeq = 0;
    app.networkMapSeq = 0;
    app.networkTrainsSeq = 0;
    app.pollInterval = 20;
    app.sseRestRefreshSec = 30;
    app.secondsRemaining = 20;
    app.fleetStreamOk = false;
    app.stopsViewMode = 'schematic';
    app.selectedVehicleId = null;
    app.mapController = new sandbox.TransitMap();
    app.showActiveLineView = () => {};
    app.showLandingView = () => {};
    app.renderLandingLines = () => {};
    app.updateActiveLineFavButton = () => {};
    app.updateHeaderFavoritesBadge = () => {};
    app.syncSchedulePlacement = () => {};
    app.isMapWidthExpanded = () => true;
    app.loadLineSchedule = () => {};
    app.updateHeaderBrand = () => {};
    app.renderDisruptionsBanner = () => {};
    app.renderDirectionButtons = () => {};
    app.populateSelect = () => {};
    app.renderTelemetryCockpit = () => {};
    app.renderRouteTimeline = () => {};
    app.renderStopsBrowser = () => {};
    app.updateActiveBusesCount = () => {};
    app.renderMapDirectionLegend = () => {};
    app.processPendingSharedFocus = () => {};
    app.renderTargetCard = () => {};
    app.renderTargetCardLoading = () => {};
    app.checkArrivalAlerts = () => {};
    app.startAnimationLoop = () => {};
    app.wakeAnimationLoop = () => {};
    app.updateCountdownLabel = () => {};
    app.setLineCache = (k, v) => app.lineCache.set(k, v);
    app.setTargetEtaCache = (k, v) => app.targetEtaCache.set(k, { ts: Date.now(), data: v });
    app.railCatalogLine = (id) => app.catalogAllLines.find(
      l => String(l.lineRef || '').toLowerCase() === String(id).toLowerCase()
    ) || null;
    app.esc = (s) => String(s ?? '');
    app.safeUrl = (u) => String(u ?? '');
    Object.assign(app, overrides);
    return app;
  }

  return { sandbox, elements, pendingFetches, createApp };
}

function makeMockBounds(s, w, n, e) {
  return {
    getSouth: () => s,
    getWest: () => w,
    getNorth: () => n,
    getEast: () => e,
    pad: () => makeMockBounds(s, w, n, e)
  };
}

async function testNetworkMapInitialParallelismAndIndependentSettlement() {
  const h = createHarness();
  const events = [];
  let currentBounds = makeMockBounds(41.52, 2.42, 41.56, 2.46);
  const mockNetworkMap = {
    mapFilter: { kind: 'all' },
    map: { getBounds: () => currentBounds },
    fitToNetwork() {
      events.push('fitToNetwork');
      currentBounds = makeMockBounds(40.52, 0.16, 42.86, 3.33);
    },
    loadLineGeometry(code) { events.push(`geom:${code}`); },
    applyLineVehicles(code) { events.push(`veh:${code}`); },
    applyTrains(d) { events.push(`trains:${d?.trains?.length ?? 0}`); },
    applyMoventis(d) { events.push(`mov:${d?.vehicles?.length ?? 0}`); },
    fleetCounts: () => ({ live: 1, estimated: 0, total: 1 }),
    trainCounts: () => ({ total: 1, inView: true, stale: 0 })
  };

  let toggleCount = 0;
  let badgeCount = 0;
  const app = h.createApp({
    networkMap: mockNetworkMap,
    availableLines: [{ id: '1', code: 'L1' }],
    renderNetworkTrainToggle() { toggleCount++; events.push('toggle'); },
    updateNetworkMapBadge() { badgeCount++; events.push('badge'); }
  });

  const refreshPromise = app.refreshNetworkMap(true);
  await flushMicrotasks();

  // All 4 requests must be in flight concurrently before bus-routes resolves.
  const urls = h.pendingFetches.map(f => f.url);
  assert.ok(urls.some(u => u === '/api/network/bus-routes?enc=1'), 'bus-routes started');
  assert.ok(urls.some(u => u === '/api/network/vehicles'), 'vehicles started');
  const trainsFetch = h.pendingFetches.find(f => uStartsWith(f.url, '/api/trains'));
  const movFetch = h.pendingFetches.find(f => uStartsWith(f.url, '/api/moventis'));
  assert.ok(trainsFetch, '/api/trains started concurrently with bus-routes');
  assert.ok(movFetch, '/api/moventis started concurrently with bus-routes');
  assert.ok(trainsFetch.url.includes('40.5200,0.1600,42.8600,3.3300'), 'trains uses fitted Catalonia bounds');

  // Resolve /api/moventis while /api/trains and /api/network/bus-routes are still pending.
  movFetch.resolveJson({ enabled: true, vehicles: [{ id: 'm1' }] });
  await flushMicrotasks();
  assert.ok(events.includes('mov:1'), 'applyMoventis runs immediately when /api/moventis resolves');
  assert.ok(!events.some(e => e.startsWith('trains:')), 'applyTrains has not run yet');
  assert.equal(toggleCount, 1, 'renderNetworkTrainToggle ran on moventis resolution');
  assert.equal(badgeCount, 1, 'updateNetworkMapBadge ran on moventis resolution');

  // Resolve bus-routes & vehicles, then /api/trains.
  h.pendingFetches.find(f => f.url === '/api/network/bus-routes?enc=1')
    .resolveJson({ success: true, lines: [{ id: '1', code: 'L1' }] });
  h.pendingFetches.find(f => f.url === '/api/network/vehicles')
    .resolveJson({ success: true, lines: [{ id: '1', code: 'L1', activeBuses: [{ vehicleId: 'b1' }] }] });
  trainsFetch.resolveJson({ enabled: true, trains: [{ id: 't1' }, { id: 't2' }] });
  await refreshPromise;

  assert.ok(events.includes('trains:2'), 'applyTrains runs when /api/trains resolves');
  assert.equal(toggleCount, 2, 'renderNetworkTrainToggle ran for both moventis and trains');
  assert.ok(badgeCount >= 3, 'updateNetworkMapBadge updated for moventis, bus reveal, and trains');
  ok('default all-filter initial reveal launches viewport feeds concurrently and applies moventis before trains');

  // Stale trainSeq guard: bumping networkTrainsSeq discards late trains response.
  const h2 = createHarness();
  let staleTrainsApplied = false;
  const app2 = h2.createApp({
    networkMap: {
      mapFilter: { kind: 'all' },
      map: { getBounds: () => makeMockBounds(40.52, 0.16, 42.86, 3.33) },
      fitToNetwork() {},
      loadLineGeometry() {},
      applyLineVehicles() {},
      applyTrains() { staleTrainsApplied = true; },
      applyMoventis() {},
      fleetCounts: () => ({ live: 0, estimated: 0, total: 0 }),
      trainCounts: () => ({ total: 0, inView: false, stale: 0 })
    },
    renderNetworkTrainToggle() {},
    updateNetworkMapBadge() {}
  });
  const p2 = app2.refreshNetworkMap(true);
  await flushMicrotasks();
  app2.networkTrainsSeq++;
  h2.pendingFetches.forEach(f => f.resolveJson({ success: true, lines: [], trains: [{ id: 'stale' }], vehicles: [] }));
  await p2;
  assert.equal(staleTrainsApplied, false, 'stale networkTrainsSeq prevents applyTrains');
  ok('stale sequence guards prevent outdated viewport feed renders');
}

function uStartsWith(url, prefix) {
  return String(url).startsWith(prefix);
}

async function testNonDefaultFilterWaitsForFittedBounds() {
  const h = createHarness();
  let currentBounds = makeMockBounds(40.52, 0.16, 42.86, 3.33);
  const mockNetworkMap = {
    mapFilter: { kind: 'bus', code: 'L3' },
    map: { getBounds: () => currentBounds },
    fitToNetwork() {
      currentBounds = makeMockBounds(41.53, 2.43, 41.55, 2.45);
    },
    loadLineGeometry() {},
    applyLineVehicles() {},
    applyTrains() {},
    applyMoventis() {},
    fleetCounts: () => ({ live: 0, estimated: 0, total: 0 }),
    trainCounts: () => ({ total: 0, inView: false, stale: 0 })
  };

  const app = h.createApp({
    networkMap: mockNetworkMap,
    availableLines: [{ id: '3', code: 'L3' }],
    renderNetworkTrainToggle() {},
    updateNetworkMapBadge() {}
  });

  const p = app.refreshNetworkMap(true);
  await flushMicrotasks();

  // Before bus-routes finishes, non-default filter must NOT have launched viewport feeds yet.
  assert.equal(h.pendingFetches.filter(f => uStartsWith(f.url, '/api/trains')).length, 0, 'non-default filter waits for geometry fit');
  assert.equal(h.pendingFetches.filter(f => uStartsWith(f.url, '/api/moventis')).length, 0, 'non-default filter waits for geometry fit');

  h.pendingFetches.find(f => f.url === '/api/network/bus-routes?enc=1')
    .resolveJson({ success: true, lines: [{ id: '3', code: 'L3' }] });
  h.pendingFetches.find(f => f.url === '/api/network/vehicles')
    .resolveJson({ success: true, lines: [] });
  await flushMicrotasks();

  const trainFetch = h.pendingFetches.find(f => uStartsWith(f.url, '/api/trains'));
  const movFetch = h.pendingFetches.find(f => uStartsWith(f.url, '/api/moventis'));
  assert.ok(trainFetch && trainFetch.url.includes('41.5300,2.4300,41.5500,2.4500'), 'trains uses L3 fitted bounds');
  assert.ok(movFetch && movFetch.url.includes('41.5300,2.4300,41.5500,2.4500'), 'moventis uses L3 fitted bounds');

  trainFetch.resolveJson({ enabled: true, trains: [] });
  movFetch.resolveJson({ enabled: true, vehicles: [] });
  await p;
  ok('non-default filter fits geometry first and refreshes viewport feeds against fitted bounds');
}

async function testDeepLinkInitParallelizesStatsWithLineDetails() {
  const h = createHarness();
  h.sandbox.location.hash = '#lfgc:L6';
  const railLine = { id: 'L6', code: 'L6', lineRef: 'fgc:L6', name: 'Sarrià', openable: true, directions: [{ dirId: '0', name: 'Anada' }] };

  const app = h.createApp({
    catalogAllLines: [railLine],
    fetchLines: async () => {},
    setupEventListeners: () => {},
    setupLandingControls: () => {},
    setupAudio: () => {},
    setupNetworkMapObserver: () => {},
    setupFleetStream: () => {},
    checkUpstreamStatus: () => {},
    startAutoRefresh: () => {}
  });

  const initPromise = app.init();
  await flushMicrotasks();

  const lineFetch = h.pendingFetches.find(f => f.url.startsWith('/api/line/fgc%3AL6?'));
  const statsFetches = h.pendingFetches.filter(f => f.url === '/api/line/fgc%3AL6/stats');
  assert.ok(lineFetch, 'deep-link starts /api/line/fgc:L6');
  assert.equal(statsFetches.length, 1, 'deep-link starts /api/line/fgc:L6/stats concurrently before /api/line resolves');

  // Resolve line details (with delayStats: null) before /stats resolves -> must reuse in-flight /stats.
  lineFetch.resolveJson({ success: true, data: { ...railLine, delayStats: null, stops: [], activeBuses: [] } });
  await flushMicrotasks();

  const allStatsFetches = h.pendingFetches.filter(f => f.url === '/api/line/fgc%3AL6/stats');
  assert.equal(allStatsFetches.length, 1, 'second renderLineBanner reuses in-flight /stats request');
  assert.equal(allStatsFetches[0].aborted, false, 'in-flight /stats request is never aborted');

  allStatsFetches[0].resolveJson({ success: true, stats: { totalVisits: 50, latePct: 14, avgDelayMins: 2 } });
  await initPromise;
  await flushMicrotasks();
  assert.equal(h.elements.get('line-stat-delay-val').textContent, '14%', 'delay stats rendered after resolution');
  ok('deep-link init starts /api/line/:id/stats in parallel with /api/line/:id and zero aborts');
}

async function testSwitchLineStatsDedupAndCrossLineCancel() {
  const h = createHarness();
  const r1 = { id: 'R1', code: 'R1', lineRef: 'rodalies:R1', name: 'R1', openable: true, directions: [{ dirId: '0', name: 'Anada' }] };
  const l6 = { id: 'L6', code: 'L6', lineRef: 'fgc:L6', name: 'L6', openable: true, directions: [{ dirId: '0', name: 'Anada' }] };
  const app = h.createApp({ catalogAllLines: [r1, l6] });

  app.switchLine('rodalies:R1', '0');
  await flushMicrotasks();

  const r1Line = h.pendingFetches.find(f => f.url.startsWith('/api/line/rodalies%3AR1?'));
  const r1Stats = h.pendingFetches.find(f => f.url === '/api/line/rodalies%3AR1/stats');
  assert.ok(r1Line && r1Stats, 'switchLine starts both line details and stats');

  // Line resolves first with delayStats: null -> must NOT abort or restart /stats.
  r1Line.resolveJson({ success: true, data: { ...r1, delayStats: null, stops: [], activeBuses: [] } });
  await flushMicrotasks();

  const r1StatsAll = h.pendingFetches.filter(f => f.url === '/api/line/rodalies%3AR1/stats');
  assert.equal(r1StatsAll.length, 1, 'exactly one /stats request issued for rodalies:R1');
  assert.equal(r1Stats.aborted, false, 'in-flight /stats request is not aborted on second banner render');

  // Switching to a different line MUST cancel the previous line's in-flight /stats request.
  app.switchLine('fgc:L6', '0');
  await flushMicrotasks();
  assert.equal(r1Stats.aborted, true, 'switching to fgc:L6 aborts in-flight rodalies:R1 /stats request');

  const l6Stats = h.pendingFetches.find(f => f.url === '/api/line/fgc%3AL6/stats');
  assert.ok(l6Stats && !l6Stats.aborted, 'fgc:L6 stats request is active');
  l6Stats.resolveJson({ success: true, stats: { totalVisits: 30, latePct: 9, avgDelayMins: 1 } });
  await flushMicrotasks();
  assert.equal(h.elements.get('line-stat-delay-val').textContent, '9%', 'fgc:L6 stats rendered');
  ok('interactive switchLine deduplicates same-line /stats (0 aborts) and cancels on cross-line switch');
}

async function testAutoPickActiveDirectionReusesProbedPayloadAndFetchesEta() {
  const h = createHarness();
  const targetCards = [];
  const line3 = {
    id: '3',
    code: 'L3',
    name: 'Línia 3',
    directions: [{ dirId: '0', name: 'Camí Ral' }, { dirId: '1', name: 'Vista Alegre' }]
  };
  const app = h.createApp({
    availableLines: [line3],
    catalogAllLines: [line3],
    renderTargetCard(eta, line) { targetCards.push({ eta, line }); }
  });

  app.switchLine('3');
  await flushMicrotasks();

  // Default direction 0 returns 0 active buses -> triggers maybeAutoPickActiveDirection probe for dir 1.
  const dir0Line = h.pendingFetches.find(f => f.url === '/api/line/3?direction=0');
  const dir0Eta = h.pendingFetches.find(f => f.url.startsWith('/api/line/3/target-eta?direction=0'));
  assert.ok(dir0Line && dir0Eta, 'initial switchLine fetches dir 0 details and target-eta');

  dir0Line.resolveJson({
    success: true,
    data: { ...line3, direction: '0', delayStats: { totalVisits: 40, latePct: 5, avgDelayMins: 1 }, stops: [{ id: '301', name: 'S1' }], activeBuses: [] }
  });
  await flushMicrotasks();

  const dir1Probe = h.pendingFetches.find(f => f.url === '/api/line/3?direction=1');
  assert.ok(dir1Probe, 'maybeAutoPickActiveDirection probes dir 1');

  const dir1Payload = {
    ...line3,
    direction: '1',
    delayStats: { totalVisits: 40, latePct: 5, avgDelayMins: 1 },
    stops: [{ id: '310', name: 'Vista Alegre' }],
    activeBuses: [{ vehicleId: '2670', stale: false, lat: 41.54, lon: 2.44 }]
  };
  dir1Probe.resolveJson({ success: true, data: dir1Payload });
  await flushMicrotasks();

  // Must have switched to dir 1 using probed payload with ZERO third /api/line/3 request!
  const lineFetches = h.pendingFetches.filter(f => f.url.startsWith('/api/line/3?direction='));
  assert.equal(lineFetches.length, 2, `expected at most 2 /api/line/3 fetches (dir 0 + probe dir 1), got ${lineFetches.length}`);
  assert.equal(app.activeDirection, '1', 'switched to active direction 1');
  assert.equal(app.activeLineData.stops[0].id, '310', 'hydrated activeLineData from probed payload');
  assert.equal(app.activeBuses.length, 1, 'hydrated activeBuses from probed payload');

  // Target ETA for dir 1 MUST still be fetched for non-rail lines.
  const dir1Eta = h.pendingFetches.find(f => f.url.startsWith('/api/line/3/target-eta?direction=1'));
  assert.ok(dir1Eta, 'still fetches /api/line/3/target-eta?direction=1 after auto-picking direction');
  dir1Eta.resolveJson({ success: true, data: { targetStop: { id: '310' }, nextBus: { minutes: 4 } } });
  await flushMicrotasks();
  assert.equal(targetCards.at(-1).eta.targetStop.id, '310', 'target card rendered for auto-picked direction');
  ok('auto-pick active direction executes 2 /api/line/:id fetches (0 redundant refetch) and still fetches target-eta');
}

(async () => {
  console.log('🧪 Testing client fetch parallelization and in-flight request reuse...');
  await testNetworkMapInitialParallelismAndIndependentSettlement();
  await testNonDefaultFilterWaitsForFittedBounds();
  await testDeepLinkInitParallelizesStatsWithLineDetails();
  await testSwitchLineStatsDedupAndCrossLineCancel();
  await testAutoPickActiveDirectionReusesProbedPayloadAndFetchesEta();
  console.log('🎉 ALL CLIENT FETCH PARALLELISM TESTS PASSED!');
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
