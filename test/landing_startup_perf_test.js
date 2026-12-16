const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const ROOT = path.join(__dirname, '..');
const stopFeaturesSrc = fs.readFileSync(path.join(ROOT, 'public/js/stopFeatures.js'), 'utf8');
const appSrc = fs.readFileSync(path.join(ROOT, 'public/js/app.js'), 'utf8');

const SAMPLE_LINES = [
  { id: '1', code: 'L1', name: 'Línia 1 - Circular Mataró', color: '#ff00ff', agencyId: 'mataro', group: 'mataro', directions: [{ dirId: '0', name: 'Circular' }] },
  { id: '5', code: 'L5', name: 'Línia 5 - Estació Rodalies - Hospital de Mataró', color: '#00ea00', agencyId: 'mataro', group: 'mataro', directions: [{ dirId: '0', name: 'Cap a Hospital' }, { dirId: '1', name: 'Cap a Estació' }] }
];

const SAMPLE_OPERATORS = [
  { id: 'mataro', name: 'Mataró Bus (Avanza)' }
];

function createBootHarness(opts = {}) {
  const elements = new Map();
  const docListeners = new Map();
  const winListeners = new Map();
  const storageMap = new Map();
  const consoleErrors = [];
  const fetchLog = [];

  if (opts.cachedLines) {
    storageMap.set('arribo_lines_cache', JSON.stringify(opts.cachedLines));
  }
  if (opts.cachedOperators) {
    storageMap.set('arribo_operators_cache', JSON.stringify(opts.cachedOperators));
  }
  if (opts.theme) {
    storageMap.set('arribo_theme', opts.theme);
  }

  function makeClassList() {
    const set = new Set();
    return {
      add(c) { set.add(c); },
      remove(c) { set.delete(c); },
      toggle(c, force) {
        if (force === undefined) {
          if (set.has(c)) set.delete(c);
          else set.add(c);
        } else if (force) {
          set.add(c);
        } else {
          set.delete(c);
        }
      },
      contains(c) { return set.has(c); }
    };
  }

  function makeEl(id) {
    const listeners = new Map();
    const attrs = new Map();
    return {
      id,
      value: '',
      innerHTML: '',
      textContent: '',
      hidden: false,
      style: {},
      dataset: {},
      classList: makeClassList(),
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      dispatchEvent(ev) {
        for (const fn of listeners.get(ev.type) || []) fn(ev);
      },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      removeAttribute(k) { attrs.delete(k); },
      querySelector() { return null; },
      querySelectorAll() { return []; },
      closest() { return null; },
      focus() {},
      remove() {},
      contains() { return false; },
      appendChild() {},
      insertBefore() {}
    };
  }

  let now = 0;
  let nextTimerId = 1;
  const timers = new Map();
  const intervals = new Map();

  function fakeSetTimeout(fn, delay) {
    const id = nextTimerId++;
    timers.set(id, { fn, at: now + (Number(delay) || 0) });
    return id;
  }

  function fakeClearTimeout(id) {
    timers.delete(id);
  }

  function fakeSetInterval(fn, period) {
    const id = nextTimerId++;
    const p = Math.max(1, Number(period) || 1);
    intervals.set(id, { fn, period: p, nextAt: now + p });
    return id;
  }

  function fakeClearInterval(id) {
    intervals.delete(id);
  }

  async function flushMicrotasks(rounds = 8) {
    for (let i = 0; i < rounds; i++) {
      await new Promise(resolve => setImmediate(resolve));
    }
  }

  async function advance(ms) {
    const target = now + ms;
    while (true) {
      let earliest = null;
      for (const [id, t] of timers) {
        if (t.at <= target && (!earliest || t.at < earliest.at)) {
          earliest = { kind: 'timeout', id, at: t.at, fn: t.fn };
        }
      }
      if (!earliest) break;
      now = earliest.at;
      timers.delete(earliest.id);
      earliest.fn();
      await flushMicrotasks();
    }
    now = target;
    await flushMicrotasks();
  }

  const metrics = {
    mapConstructions: [],
    geoCalls: 0,
    sseInstances: [],
    networkMapConstructions: 0,
    renderLandingLinesCalls: [],
    notFoundModals: [],
    rafCalls: 0
  };

  let observerCallback = null;
  let observedTarget = null;

  class MockIntersectionObserver {
    constructor(cb) {
      observerCallback = cb;
    }
    observe(target) {
      observedTarget = target;
    }
    disconnect() {}
  }

  class MockEventSource {
    constructor(url) {
      this.url = url;
      this.closed = false;
      this.listeners = new Map();
      metrics.sseInstances.push(this);
    }
    addEventListener(type, fn) {
      if (!this.listeners.has(type)) this.listeners.set(type, []);
      this.listeners.get(type).push(fn);
    }
    close() {
      this.closed = true;
    }
  }

  class MockNetworkMap {
    constructor(containerId) {
      this.containerId = containerId;
      this.map = { on() {}, invalidateSize() {} };
      metrics.networkMapConstructions++;
    }
    setLineCatalog() {}
    setOperatorNames() {}
    setTrainCatalog() {}
    setUserFilter() {}
    setLineFilter() {}
    setTheme() {}
    applyVehicleSnapshot() {}
    stepBusAnimation() {}
  }

  const linesDelayMs = opts.linesDelayMs ?? 3500;
  const apiLinesPayload = opts.apiLinesPayload ?? {
    success: true,
    lines: SAMPLE_LINES,
    operators: SAMPLE_OPERATORS
  };

  function fakeFetch(url, fetchOpts = {}) {
    const urlStr = String(url);
    fetchLog.push({ url: urlStr, at: now });

    if (urlStr.includes('/api/lines')) {
      return new Promise((resolve, reject) => {
        const sig = fetchOpts.signal;
        let timerId = null;
        const onAbort = () => {
          if (timerId !== null) fakeClearTimeout(timerId);
          const err = new Error('The operation was aborted.');
          err.name = 'AbortError';
          reject(err);
        };
        if (sig) sig.addEventListener('abort', onAbort, { once: true });
        timerId = fakeSetTimeout(() => {
          if (sig) sig.removeEventListener('abort', onAbort);
          resolve({ ok: true, json: async () => apiLinesPayload });
        }, linesDelayMs);
      });
    }

    if (urlStr.includes('/api/ready')) {
      return Promise.resolve({
        ok: true,
        json: async () => ({ status: 'ok', upstreamCanary: { ok: true } })
      });
    }

    if (urlStr.includes('/api/line/')) {
      return Promise.resolve({
        ok: true,
        json: async () => ({
          success: true,
          data: {
            id: '5',
            code: 'L5',
            name: 'Línia 5',
            color: '#00ea00',
            directions: [{ dirId: '0', name: 'Cap a Hospital' }],
            stops: [{ id: '101', name: 'Estació', lat: 41.53, lon: 2.44 }],
            buses: []
          }
        })
      });
    }

    return Promise.resolve({ ok: true, json: async () => ({ success: true, data: {} }) });
  }

  const documentObj = {
    title: '',
    hidden: false,
    documentElement: {
      _attrs: new Map([['data-theme', opts.theme || 'dark']]),
      setAttribute(k, v) { this._attrs.set(k, String(v)); },
      getAttribute(k) { return this._attrs.get(k) ?? null; }
    },
    body: makeEl('body'),
    getElementById(id) {
      if (!elements.has(id)) elements.set(id, makeEl(id));
      return elements.get(id);
    },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    dispatchEvent(ev) {
      for (const fn of docListeners.get(ev.type) || []) fn(ev);
    },
    createElement(tag) { return makeEl(`el-${tag}`); }
  };

  const sandbox = {
    console: {
      log() {},
      warn() {},
      error(...args) { consoleErrors.push(args.map(String).join(' ')); }
    },
    setTimeout: fakeSetTimeout,
    clearTimeout: fakeClearTimeout,
    setInterval: fakeSetInterval,
    clearInterval: fakeClearInterval,
    requestAnimationFrame() {
      metrics.rafCalls++;
      return metrics.rafCalls;
    },
    cancelAnimationFrame() {},
    AbortController,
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
    RegExp,
    Promise,
    encodeURIComponent,
    IntersectionObserver: MockIntersectionObserver,
    EventSource: MockEventSource,
    NetworkMap: MockNetworkMap,
    fetch: fakeFetch,
    localStorage: {
      getItem(k) { return storageMap.has(k) ? storageMap.get(k) : null; },
      setItem(k, v) { storageMap.set(k, String(v)); }
    },
    navigator: {
      language: 'ca',
      geolocation: {
        getCurrentPosition() { metrics.geoCalls++; }
      }
    },
    history: {
      replaceState() {},
      pushState(_state, _title, url) {
        if (typeof url === 'string') {
          sandbox.location.hash = url.startsWith('#') ? url : '';
        }
      }
    },
    location: {
      hash: opts.hash || '',
      search: opts.search || '',
      pathname: '/'
    },
    scrollTo() {},
    document: documentObj,
    window: null
  };

  class MockTransitMap {
    constructor(containerId) {
      this.containerId = containerId;
      this.themes = [];
      this.invalidateCount = 0;
      this.fitBoundsCount = 0;
      this.renderStopsCount = 0;
      this.updateBusMarkersCount = 0;
      metrics.mapConstructions.push(this);
      // Mirror real TransitMap.initMap() geolocation side effect
      sandbox.navigator.geolocation.getCurrentPosition(() => {});
    }
    setTheme(theme) { this.themes.push(theme); }
    invalidateSize() { this.invalidateCount++; }
    fitRouteBounds() { this.fitBoundsCount++; }
    clearVehicleTrail() {}
    clearAll() {}
    renderStops() { this.renderStopsCount++; }
    updateBusMarkers() { this.updateBusMarkersCount++; }
    focusTargetStop() {}
    stepBusAnimation() {}
    toggleTrafficHeatmap() {}
  }

  sandbox.TransitMap = MockTransitMap;
  sandbox.window = sandbox;
  sandbox.addEventListener = (type, fn) => {
    if (!winListeners.has(type)) winListeners.set(type, []);
    winListeners.get(type).push(fn);
  };
  sandbox.matchMedia = () => ({ matches: false, addEventListener() {} });

  vm.createContext(sandbox);
  vm.runInContext(stopFeaturesSrc, sandbox);
  vm.runInContext(`${appSrc}\nthis.__TransitApp = TransitApp;`, sandbox);

  const proto = sandbox.__TransitApp.prototype;
  const origRenderLandingLines = proto.renderLandingLines;
  proto.renderLandingLines = function (...args) {
    metrics.renderLandingLinesCalls.push({ at: now, activeLineId: this.activeLineId });
    return origRenderLandingLines.apply(this, args);
  };
  const origShowLineNotFoundModal = proto.showLineNotFoundModal;
  proto.showLineNotFoundModal = function (lineId) {
    metrics.notFoundModals.push(lineId);
    return origShowLineNotFoundModal.apply(this, [lineId]);
  };

  function triggerNetworkMapIntersection(isIntersecting) {
    assert.ok(observerCallback, 'IntersectionObserver callback must be registered');
    observerCallback([{ isIntersecting, target: observedTarget }]);
  }

  function setTabHidden(hidden) {
    documentObj.hidden = hidden;
    documentObj.dispatchEvent({ type: 'visibilitychange' });
  }

  function openSseCount() {
    return metrics.sseInstances.filter(s => !s.closed).length;
  }

  return {
    sandbox,
    metrics,
    fetchLog,
    consoleErrors,
    flushMicrotasks,
    advance,
    triggerNetworkMapIntersection,
    setTabHidden,
    openSseCount,
    boot() {
      return new sandbox.__TransitApp();
    }
  };
}

async function runTests() {
  console.log('🧪 Testing landing startup optimizations (lazy map, cache-first boot, demand-gated SSE)...');

  // 1. Warm-cache landing load with delayed /api/lines (3,500ms)
  {
    const h = createBootHarness({
      cachedLines: SAMPLE_LINES,
      cachedOperators: SAMPLE_OPERATORS,
      linesDelayMs: 3500
    });
    const app = h.boot();
    await h.flushMicrotasks();

    // Immediate render before /api/lines resolves
    assert.equal(h.metrics.renderLandingLinesCalls.length, 1, 'renderLandingLines() runs once immediately on warm cache');
    assert.equal(h.metrics.renderLandingLinesCalls[0].at, 0, 'initial landing catalog render does not stall on /api/lines');
    assert.equal(h.metrics.mapConstructions.length, 0, 'landing boot constructs zero TransitMap instances');
    assert.equal(h.metrics.geoCalls, 0, 'landing boot triggers zero geolocation prompts');
    assert.equal(h.metrics.sseInstances.length, 0, 'landing boot opens zero /api/fleet/events SSE connections');
    assert.equal(app.mapController, null, 'app.mapController remains null on landing');
    assert.ok(h.fetchLog.some(f => f.url.includes('/api/ready')), 'checkUpstreamStatus() still checks /api/ready on landing');

    // Theme toggle and animation loop are safe while mapController is null
    app.toggleTheme();
    app.startAnimationLoop();
    assert.equal(h.metrics.mapConstructions.length, 0, 'theme toggle and animation loop do not construct TransitMap on landing');

    // Resolve /api/lines with identical payload -> zero extra renders
    await h.advance(3600);
    assert.equal(h.metrics.renderLandingLinesCalls.length, 1, 'identical /api/lines payload triggers zero extra renderLandingLines() calls');
    assert.equal(h.metrics.mapConstructions.length, 0, 'still zero TransitMap instances after /api/lines');
    assert.equal(h.metrics.sseInstances.length, 0, 'still zero SSE connections after /api/lines');
    assert.equal(h.consoleErrors.length, 0, `unexpected console errors: ${h.consoleErrors.join('; ')}`);
    console.log('  ✓ warm-cache / renders once at t=0ms, 0 TransitMap, 0 geolocation, 0 SSE, 0 duplicate renders on identical /api/lines');
  }

  // 2. Warm-cache landing load where /api/lines returns updated data -> re-renders once
  {
    const updatedLines = [
      ...SAMPLE_LINES,
      { id: '8', code: 'L8', name: 'Línia 8', color: '#008040', agencyId: 'mataro', group: 'mataro', directions: [{ dirId: '0', name: 'Galícia' }] }
    ];
    const h = createBootHarness({
      cachedLines: SAMPLE_LINES,
      cachedOperators: SAMPLE_OPERATORS,
      linesDelayMs: 500,
      apiLinesPayload: { success: true, lines: updatedLines, operators: SAMPLE_OPERATORS }
    });
    h.boot();
    await h.flushMicrotasks();
    assert.equal(h.metrics.renderLandingLinesCalls.length, 1, 'initial render from cache');

    await h.advance(600);
    assert.equal(h.metrics.renderLandingLinesCalls.length, 2, 'changed /api/lines payload triggers one background re-render');
    console.log('  ✓ changed /api/lines payload updates landing catalog cleanly in background');
  }

  // 3. Deep link /#l5 present in hydrated catalog: lazy map init, theme, fitBounds, SSE open, 0 landing renders
  {
    const h = createBootHarness({
      hash: '#l5',
      theme: 'light',
      cachedLines: SAMPLE_LINES,
      cachedOperators: SAMPLE_OPERATORS,
      linesDelayMs: 3500
    });
    const app = h.boot();
    await h.flushMicrotasks();

    assert.equal(app.activeLineId, '5', 'deep link resolves activeLineId=5 before /api/lines');
    assert.equal(h.metrics.renderLandingLinesCalls.length, 0, 'deep link never calls renderLandingLines()');
    assert.equal(h.metrics.mapConstructions.length, 1, 'deep link lazily constructs TransitMap once');
    assert.equal(h.metrics.mapConstructions[0].containerId, 'map-container');
    assert.deepEqual(h.metrics.mapConstructions[0].themes, ['light'], 'lazy TransitMap receives active theme');
    assert.equal(h.metrics.sseInstances.length, 1, 'deep link opens /api/fleet/events');
    assert.equal(h.openSseCount(), 1, 'SSE stream is open on active line');

    // Advance past 350ms layout timers -> fitRouteBounds runs
    await h.advance(400);
    assert.ok(h.metrics.mapConstructions[0].fitBoundsCount >= 2, 'fitRouteBounds runs after container layout');

    // Advance past /api/lines resolution -> still 0 landing renders and still 1 TransitMap
    await h.advance(3500);
    assert.equal(h.metrics.renderLandingLinesCalls.length, 0, 'background /api/lines does not render landing on deep link');
    assert.equal(h.metrics.mapConstructions.length, 1, 'TransitMap is constructed only once');
    console.log('  ✓ warm deep link /#l5 opens immediately, lazily builds TransitMap once with theme & bounds, opens SSE, 0 landing renders');
  }

  // 4. Cold-cache deep link for a valid line missing from defaultEmergencyLines awaits /api/lines without not-found modal
  {
    const remoteLines = [
      ...SAMPLE_LINES,
      { id: 'e11.1', code: 'e11.1', name: 'Exprés e11.1 Mataró - Barcelona', color: '#1d4ed8', agencyId: 'moventis', group: 'moventis', directions: [{ dirId: '0', name: 'Barcelona' }] }
    ];
    const h = createBootHarness({
      hash: '#le11.1',
      linesDelayMs: 1200,
      apiLinesPayload: { success: true, lines: remoteLines, operators: SAMPLE_OPERATORS }
    });
    const app = h.boot();
    await h.flushMicrotasks();

    assert.equal(h.metrics.notFoundModals.length, 0, 'does not show not-found modal before /api/lines resolves');
    assert.equal(h.metrics.mapConstructions.length, 0, 'waits for /api/lines before opening uncached line');

    await h.advance(1300);
    assert.equal(h.metrics.notFoundModals.length, 0, 'valid uncached line does not trigger showLineNotFoundModal()');
    assert.equal(app.activeLineId, 'e11.1', 'uncached line opens after /api/lines resolves');
    assert.equal(h.metrics.mapConstructions.length, 1, 'TransitMap lazily created once uncached line opens');
    assert.equal(h.metrics.renderLandingLinesCalls.length, 0, 'uncached deep link never calls renderLandingLines()');
    console.log('  ✓ cold-cache deep link for valid non-emergency line awaits /api/lines and opens without not-found modal');
  }

  // 5. Unknown deep link awaits /api/lines, shows not-found modal, falls back to landing with SSE closed
  {
    const h = createBootHarness({
      hash: '#l999',
      linesDelayMs: 600,
      apiLinesPayload: { success: true, lines: SAMPLE_LINES, operators: SAMPLE_OPERATORS }
    });
    const app = h.boot();
    await h.flushMicrotasks();
    assert.equal(h.metrics.notFoundModals.length, 0, 'waits for /api/lines before declaring line not found');

    await h.advance(700);
    assert.deepEqual(h.metrics.notFoundModals, ['999'], 'shows not-found modal for genuinely unknown line');
    assert.equal(app.activeLineId, null, 'falls back to landing view');
    assert.equal(h.metrics.mapConstructions.length, 0, 'never constructs TransitMap for invalid line');
    assert.equal(h.openSseCount(), 0, 'keeps SSE closed after fallback to landing');
    console.log('  ✓ unknown deep link awaits /api/lines, shows not-found modal, and falls back cleanly');
  }

  // 6. Demand-gated SSE lifecycle: network map scroll in/out, switchLine -> navigateToLanding, tab hide/show
  {
    const h = createBootHarness({
      cachedLines: SAMPLE_LINES,
      cachedOperators: SAMPLE_OPERATORS,
      linesDelayMs: 100
    });
    const app = h.boot();
    await h.flushMicrotasks();
    assert.equal(h.openSseCount(), 0, 'SSE closed initially on landing');

    // Scroll below-the-fold network map into view -> opens SSE and builds NetworkMap
    h.triggerNetworkMapIntersection(true);
    assert.equal(h.metrics.networkMapConstructions, 1, 'NetworkMap initialized on scroll into view');
    assert.equal(h.openSseCount(), 1, 'SSE opens when network map scrolls into view');

    // Hide tab -> closes SSE
    h.setTabHidden(true);
    assert.equal(h.openSseCount(), 0, 'SSE closes when tab is hidden');

    // Return to tab while network map is in view -> reopens SSE
    h.setTabHidden(false);
    assert.equal(h.openSseCount(), 1, 'SSE reopens on tab return when network map is in view');

    // Scroll network map out of view -> closes SSE
    h.triggerNetworkMapIntersection(false);
    assert.equal(h.openSseCount(), 0, 'SSE closes when network map scrolls out of view');

    // Hide & show tab while on landing with network map out of view -> SSE stays closed!
    h.setTabHidden(true);
    h.setTabHidden(false);
    assert.equal(h.openSseCount(), 0, 'tab return on landing with network map out of view does NOT open SSE');

    // Open a line from catalog -> constructs TransitMap once and opens SSE
    app.switchLine('5');
    assert.equal(h.metrics.mapConstructions.length, 1, 'switchLine lazily constructs TransitMap once');
    assert.equal(h.openSseCount(), 1, 'switchLine opens SSE');

    // Navigate back to landing with network map out of view -> closes SSE
    app.navigateToLanding();
    assert.equal(app.activeLineId, null);
    assert.equal(h.openSseCount(), 0, 'navigateToLanding closes SSE when network map is out of view');
    console.log('  ✓ demand-gated SSE opens/closes cleanly across network map visibility, line navigation, and tab switches');
  }

  console.log('🎉 ALL LANDING STARTUP PERFORMANCE & SSE LIFECYCLE TESTS PASSED!');
}

runTests().catch(err => {
  console.error('❌ Test failed:', err);
  process.exit(1);
});
