'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const ROOT = path.join(__dirname, '..');
const lifecycleSrc = fs.readFileSync(path.join(ROOT, 'public/js/lifecycle.js'), 'utf8');
const pwaSrc = fs.readFileSync(path.join(ROOT, 'public/js/pwa.js'), 'utf8');
const stopFeaturesSrc = fs.readFileSync(path.join(ROOT, 'public/js/stopFeatures.js'), 'utf8');
const appSrc = fs.readFileSync(path.join(ROOT, 'public/js/app.js'), 'utf8');
const obsSrc = fs.readFileSync(path.join(ROOT, 'public/js/observatori.js'), 'utf8');

function createVirtualEnv(options = {}) {
  let now = 1000000;
  let nextTimerId = 1;
  let nextRafId = 1;
  const timeouts = new Map();
  const intervals = new Map();
  const rafs = new Map();

  function fakeSetTimeout(fn, delay) {
    const id = nextTimerId++;
    timeouts.set(id, { fn, at: now + Math.max(0, Number(delay) || 0) });
    return id;
  }
  function fakeClearTimeout(id) {
    timeouts.delete(id);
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
  function fakeRequestAnimationFrame(fn) {
    const id = nextRafId++;
    rafs.set(id, fn);
    return id;
  }
  function fakeCancelAnimationFrame(id) {
    rafs.delete(id);
  }

  async function flushMicrotasks(rounds = 6) {
    for (let i = 0; i < rounds; i++) {
      await new Promise(resolve => setImmediate(resolve));
    }
  }

  async function advance(ms) {
    const target = now + ms;
    while (true) {
      let earliest = null;
      for (const [id, t] of timeouts) {
        if (t.at <= target && (!earliest || t.at < earliest.at)) {
          earliest = { kind: 'timeout', id, at: t.at, fn: t.fn };
        }
      }
      for (const [id, it] of intervals) {
        if (it.nextAt <= target && (!earliest || it.nextAt < earliest.at)) {
          earliest = { kind: 'interval', id, at: it.nextAt, fn: it.fn, it };
        }
      }
      if (!earliest) break;
      now = earliest.at;
      if (earliest.kind === 'timeout') {
        timeouts.delete(earliest.id);
      } else {
        earliest.it.nextAt += earliest.it.period;
      }
      earliest.fn();
      await flushMicrotasks();
    }
    now = target;
    await flushMicrotasks();
  }

  const FakeDate = class extends Date {
    constructor(...args) {
      if (args.length === 0) super(now);
      else super(...args);
    }
    static now() { return now; }
  };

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

  function makeEl(id = '') {
    const listeners = new Map();
    const attrs = new Map();
    return {
      id,
      className: '',
      type: '',
      value: '',
      innerHTML: '',
      textContent: '',
      hidden: false,
      style: {},
      dataset: {},
      children: [],
      classList: makeClassList(),
      appendChild(child) { this.children.push(child); return child; },
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      removeEventListener(type, fn) {
        const list = listeners.get(type);
        if (!list) return;
        const idx = list.indexOf(fn);
        if (idx >= 0) list.splice(idx, 1);
      },
      dispatchEvent(ev) {
        for (const fn of [...(listeners.get(ev.type) || [])]) fn(ev);
      },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      removeAttribute(k) { attrs.delete(k); },
      querySelector() { return null; },
      querySelectorAll() { return []; },
      focus() {},
      contains() { return false; }
    };
  }

  const docListeners = new Map();
  const winListeners = new Map();
  const elements = new Map();
  const body = makeEl('body');
  const documentElement = makeEl('html');

  const document = {
    hidden: false,
    readyState: 'complete',
    body,
    documentElement,
    createElement(tag) { return makeEl(tag); },
    getElementById(id) {
      return elements.get(id) || null;
    },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    removeEventListener(type, fn) {
      const list = docListeners.get(type);
      if (!list) return;
      const idx = list.indexOf(fn);
      if (idx >= 0) list.splice(idx, 1);
    },
    dispatchEvent(ev) {
      for (const fn of [...(docListeners.get(ev.type) || [])]) fn(ev);
    }
  };

  const navigator = { onLine: true };

  // Mock EventSource that records creation/close order and lets tests emit events.
  const eventSources = [];
  const sseOrderLog = [];
  class MockEventSource {
    constructor(url) {
      this.id = eventSources.length + 1;
      this.url = url;
      this.closed = false;
      this.readyState = 1;
      this._listeners = new Map();
      this.onerror = null;
      eventSources.push(this);
      sseOrderLog.push(`open:${this.id}`);
    }
    addEventListener(type, fn) {
      if (!this._listeners.has(type)) this._listeners.set(type, []);
      this._listeners.get(type).push(fn);
    }
    emit(type, payload) {
      if (this.closed) return;
      const ev = typeof payload === 'string' ? { type, data: payload } : { type, data: JSON.stringify(payload) };
      for (const fn of [...(this._listeners.get(type) || [])]) fn(ev);
    }
    close() {
      if (this.closed) return;
      this.closed = true;
      this.readyState = 2;
      sseOrderLog.push(`close:${this.id}`);
    }
  }

  // Configurable fetch mock
  const fetchCalls = [];
  let fetchHandler = options.fetchHandler || ((url, opts) => {
    const rec = { url, opts, aborted: false, resolve: null, reject: null };
    fetchCalls.push(rec);
    return new Promise((resolve, reject) => {
      rec.resolve = resolve;
      rec.reject = reject;
      const onAbort = () => {
        rec.aborted = true;
        reject(new DOMException('Aborted', 'AbortError'));
      };
      if (opts?.signal?.aborted) {
        onAbort();
      } else {
        opts?.signal?.addEventListener?.('abort', onAbort, { once: true });
      }
    });
  });

  function setFetchHandler(fn) {
    fetchHandler = fn;
  }

  const consoleErrors = [];
  const storageMap = new Map();
  const sandbox = {
    console: {
      log() {},
      warn() {},
      error(...args) { consoleErrors.push(args.map(String).join(' ')); }
    },
    Date: FakeDate,
    setTimeout: fakeSetTimeout,
    clearTimeout: fakeClearTimeout,
    setInterval: fakeSetInterval,
    clearInterval: fakeClearInterval,
    requestAnimationFrame: fakeRequestAnimationFrame,
    cancelAnimationFrame: fakeCancelAnimationFrame,
    AbortController,
    DOMException,
    EventSource: MockEventSource,
    document,
    navigator,
    localStorage: {
      getItem(k) { return storageMap.has(k) ? storageMap.get(k) : null; },
      setItem(k, v) { storageMap.set(k, String(v)); },
      removeItem(k) { storageMap.delete(k); }
    },
    location: { hash: '', pathname: '/', search: '', origin: 'https://arribo.test', reload() {} },
    history: { replaceState() {}, pushState() {} },
    fetch: (url, opts) => fetchHandler(url, opts),
    addEventListener(type, fn) {
      if (!winListeners.has(type)) winListeners.set(type, []);
      winListeners.get(type).push(fn);
    },
    removeEventListener(type, fn) {
      const list = winListeners.get(type);
      if (!list) return;
      const idx = list.indexOf(fn);
      if (idx >= 0) list.splice(idx, 1);
    },
    dispatchEvent(ev) {
      for (const fn of [...(winListeners.get(ev.type) || [])]) fn(ev);
    },
    URL,
    URLSearchParams,
    encodeURIComponent,
    decodeURIComponent,
    Number,
    String,
    Boolean,
    Array,
    Object,
    Map,
    Set,
    Math,
    JSON,
    Promise,
    Error,
    RegExp
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  sandbox.self = sandbox;

  vm.createContext(sandbox);
  vm.runInContext(lifecycleSrc, sandbox, { filename: 'public/js/lifecycle.js' });

  return {
    sandbox,
    document,
    navigator,
    elements,
    makeEl,
    eventSources,
    sseOrderLog,
    fetchCalls,
    setFetchHandler,
    consoleErrors,
    timeouts,
    intervals,
    rafs,
    advance,
    flushMicrotasks,
    getNow: () => now,
    hideTab() {
      document.hidden = true;
      document.dispatchEvent({ type: 'visibilitychange' });
    },
    showTab() {
      document.hidden = false;
      document.dispatchEvent({ type: 'visibilitychange' });
    },
    firePageHide(persisted = true) {
      sandbox.dispatchEvent({ type: 'pagehide', persisted });
    },
    firePageShow(persisted = true) {
      sandbox.dispatchEvent({ type: 'pageshow', persisted });
    },
    goOffline() {
      navigator.onLine = false;
      sandbox.dispatchEvent({ type: 'offline' });
    },
    goOnline() {
      navigator.onLine = true;
      sandbox.dispatchEvent({ type: 'online' });
    }
  };
}

function createTransitApp(env) {
  vm.runInContext(stopFeaturesSrc, env.sandbox, { filename: 'public/js/stopFeatures.js' });
  vm.runInContext(pwaSrc, env.sandbox, { filename: 'public/js/pwa.js' });
  const appClassOnly = appSrc.replace(/document\.addEventListener\('DOMContentLoaded'[\s\S]*$/, '');
  vm.runInContext(`${appClassOnly}\nthis.TransitApp = TransitApp;`, env.sandbox, { filename: 'public/js/app.js' });

  const app = Object.create(env.sandbox.TransitApp.prototype);
  app.activeLineId = '1';
  app.activeDirection = '1';
  app.availableLines = [{ id: '1', code: 'L1', color: '#009485', directions: [] }];
  app.activeLineData = null;
  app.targetStopsByLine = {};
  app.favoriteStops = [
    { id: '101', name: 'Pl. Tereses', lines: ['1'] },
    { id: '102', name: 'Hospital', lines: ['1', '2'] }
  ];
  app.favoriteLines = [];
  app.lineCache = new Map();
  app.stopDeparturesCache = new Map();
  app.targetEtaCache = new Map();
  app.activeRequestSeq = 0;
  app.allStops = [];
  app.activeBuses = [];
  app.selectedVehicleId = null;
  app.pollInterval = 20;
  app.sseRestRefreshSec = 30;
  app.secondsRemaining = 20;
  app.pollTimer = null;
  app.fleetPollTimer = null;
  app.fleetSource = null;
  app.fleetStreamOk = false;
  app.lastFleetEventAt = null;
  app._fleetWatchdog = null;
  app.landingFavRefreshSec = 60;
  app._landingFavRefreshElapsed = 0;
  app.isTabVisible = true;
  app.animFrameId = null;
  app.networkMap = null;
  app.networkMapInView = false;
  app.networkMapTimer = null;
  app.networkMapSeq = 0;
  app.networkTrainsSeq = 0;
  app.networkRefreshSec = 30;
  app._isRefreshingData = false;
  app._isRefreshingNetwork = false;
  app._lifecycleRequests = env.sandbox.TransitLifecycle.createRequestTracker();
  app._activeDataRefreshCycle = null;
  app._activeNetworkRefreshCycle = null;
  app._lifecycleDispose = null;

  // Minimal UI stubs so refreshAllData / refreshNetworkMap / applyFleetSnapshot execute cleanly.
  app.updateCountdownLabel = () => {};
  app.updateHeaderBrand = () => {};
  app.renderLineBanner = () => {};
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
  app.checkArrivalAlerts = () => {};
  app.checkUpstreamStatus = () => {};
  app.renderUpstreamOutageBanner = () => {};
  app.renderNetworkTrainToggle = () => {};
  app.updateNetworkMapBadge = () => {};
  app.mapController = {
    renderStops() {},
    updateBusMarkers() {},
    highlightBus() {},
    animateVehicles() {},
    toggleTrafficHeatmap() {}
  };

  // Register favorite stop arrival DOM elements so fetchAndRenderFavArrivals runs.
  for (const s of app.favoriteStops) {
    env.elements.set(`fav-arrivals-${s.id}`, env.makeEl(`fav-arrivals-${s.id}`));
  }

  env.sandbox.transitApp = app;
  env.sandbox.TransitPwa.init();
  app.setupPageVisibility();
  return app;
}

function makeMockNetworkMap() {
  return {
    map: null,
    loadLineGeometry() {},
    applyLineVehicles() {},
    applyTrains() {},
    applyMoventis() {},
    applyVehicleSnapshot() {},
    fitToNetwork() {},
    animateVehicles() {}
  };
}

async function run() {
  console.log('🧪 Testing shared client lifecycle coordinator for sleep, bfcache, connectivity, and SSE recovery...');

  // 1. HTML script order and SW precache inclusion
  {
    const indexHtml = fs.readFileSync(path.join(ROOT, 'public/index.html'), 'utf8');
    const dadesHtml = fs.readFileSync(path.join(ROOT, 'public/dades.html'), 'utf8');
    const swSrc = fs.readFileSync(path.join(ROOT, 'public/sw.js'), 'utf8');

    const idxLifecycle = indexHtml.indexOf('/js/lifecycle.js');
    const idxPwa = indexHtml.indexOf('/js/pwa.js');
    const idxApp = indexHtml.indexOf('/js/app.js');
    assert.ok(idxLifecycle > 0 && idxLifecycle < idxPwa && idxPwa < idxApp, 'index.html must load lifecycle.js before pwa.js and app.js');

    const dadesLifecycle = dadesHtml.indexOf('/js/lifecycle.js');
    const dadesPwa = dadesHtml.indexOf('/js/pwa.js');
    const dadesObs = dadesHtml.indexOf('/js/observatori.js');
    assert.ok(dadesLifecycle > 0 && dadesLifecycle < dadesPwa && dadesPwa < dadesObs, 'dades.html must load lifecycle.js before pwa.js and observatori.js');

    assert.ok(swSrc.includes("'lifecycle'"), 'sw.js STATIC_SHELL_ASSETS must include lifecycle');
    console.log('  ✓ HTML script loading order and sw.js STATIC_SHELL_ASSETS verified');
  }

  // 2. Suspend aborts in-flight refreshAllData & refreshNetworkMap, releases locks, and wake refresh runs immediately
  {
    const env = createVirtualEnv();
    const app = createTransitApp(env);

    // 2a. refreshAllData
    const p1 = app.refreshAllData(false);
    assert.equal(app._isRefreshingData, true, '_isRefreshingData must be true while fetch is in flight');
    assert.equal(env.fetchCalls.length, 2, 'refreshAllData starts line + target-eta fetches');

    // Suspend while fetches are unresolved
    env.hideTab();
    assert.equal(env.fetchCalls[0].aborted, true, 'suspend must abort in-flight line fetch');
    assert.equal(env.fetchCalls[1].aborted, true, 'suspend must abort in-flight target-eta fetch');
    assert.equal(app._isRefreshingData, false, 'suspend must reset _isRefreshingData to false immediately');

    // Wake immediately before/while old promise settles: new refresh must start and keep its lock
    env.showTab();
    assert.equal(app._isRefreshingData, true, 'wake-up refreshAllData must execute immediately without hitting wedged lock');
    assert.equal(env.fetchCalls.length, 4, 'wake-up must issue fresh line + target-eta fetches');
    await p1;
    await env.flushMicrotasks();
    assert.equal(app._isRefreshingData, true, 'aborted cycle finally must not clear newer active cycle lock');

    // Resolve the fresh wake-up fetches
    env.fetchCalls[2].resolve({ ok: true, json: async () => ({ success: true, data: { id: '1', code: 'L1', stops: [], activeBuses: [] } }) });
    env.fetchCalls[3].resolve({ ok: true, json: async () => ({ success: false }) });
    await env.flushMicrotasks();
    assert.equal(app._isRefreshingData, false, 'fresh refreshAllData clears lock on completion');

    // 2b. refreshNetworkMap
    app.activeLineId = null;
    app.networkMap = makeMockNetworkMap();
    app.networkMapInView = true;
    const beforeNet = env.fetchCalls.length;
    const np1 = app.refreshNetworkMap(false);
    assert.equal(app._isRefreshingNetwork, true, '_isRefreshingNetwork must be true while fetch is in flight');
    const netCalls = env.fetchCalls.slice(beforeNet);
    assert.equal(netCalls.length, 3, 'refreshNetworkMap starts trains, moventis, and /api/network/vehicles fetches');

    env.hideTab();
    assert.ok(netCalls.every(c => c.aborted), 'suspend must abort all in-flight network map fetches');
    assert.equal(app._isRefreshingNetwork, false, 'suspend must reset _isRefreshingNetwork to false');

    const beforeWakeNet = env.fetchCalls.length;
    env.showTab();
    assert.equal(app._isRefreshingNetwork, true, 'wake-up refreshNetworkMap must execute immediately');
    await np1;
    await env.flushMicrotasks();
    assert.equal(app._isRefreshingNetwork, true, 'aborted network cycle finally must not clear newer active lock');
    assert.ok(env.fetchCalls.length > beforeWakeNet, 'wake-up issued fresh network map fetches');
    console.log('  ✓ suspend aborts in-flight refreshAllData and refreshNetworkMap, releasing locks cleanly');
  }

  // 3. Stalled fetches time out after 15 s and release locks
  {
    const env = createVirtualEnv();
    const app = createTransitApp(env);

    // 3a. refreshAllData 15s timeout
    const p = app.refreshAllData(false);
    assert.equal(app._isRefreshingData, true);
    await env.advance(14999);
    assert.equal(app._isRefreshingData, true, 'must not time out before 15s');
    await env.advance(1);
    await p;
    assert.equal(env.fetchCalls[0].aborted, true, 'stalled line fetch must abort at 15s');
    assert.equal(app._isRefreshingData, false, '_isRefreshingData must release after 15s timeout');

    // 3b. refreshNetworkMap 15s timeout
    app.activeLineId = null;
    app.networkMap = makeMockNetworkMap();
    app.networkMapInView = true;
    const startIdx = env.fetchCalls.length;
    const np = app.refreshNetworkMap(false);
    assert.equal(app._isRefreshingNetwork, true);
    await env.advance(15000);
    await np;
    assert.ok(env.fetchCalls.slice(startIdx).every(c => c.aborted), 'stalled network fetches must abort at 15s');
    assert.equal(app._isRefreshingNetwork, false, '_isRefreshingNetwork must release after 15s timeout');
    console.log('  ✓ 15 s bounded timeout aborts stalled fetches and releases locks');
  }

  // 4. Hidden tab stops pollTimer, fleetPollTimer, networkMapTimer, RAF, and fleetSource (0 background ticks)
  {
    const env = createVirtualEnv();
    env.setFetchHandler((url) => {
      env.fetchCalls.push({ url });
      return Promise.resolve({ ok: true, json: async () => ({ success: true, data: { id: '1', code: 'L1', stops: [], activeBuses: [], departures: [] }, lines: [] }) });
    });
    const app = createTransitApp(env);
    app.activeLineId = '1';
    app.startAnimationLoop();
    app.startAutoRefresh();
    app.startFleetPolling();
    app.setupFleetStream();

    assert.ok(app.pollTimer !== null, 'pollTimer active while visible');
    assert.ok(app.fleetPollTimer !== null, 'fleetPollTimer active while visible');
    assert.ok(app.animFrameId !== null, 'RAF active while visible');
    assert.ok(app.fleetSource !== null, 'fleetSource open while visible');

    env.hideTab();
    assert.equal(app.pollTimer, null, 'hide must clear pollTimer');
    assert.equal(app.fleetPollTimer, null, 'hide must clear fleetPollTimer');
    assert.equal(app.networkMapTimer, null, 'hide must clear networkMapTimer');
    assert.equal(app.animFrameId, null, 'hide must cancel RAF');
    assert.equal(app.fleetSource, null, 'hide must close fleetSource');
    assert.equal(env.eventSources[0].closed, true, 'underlying EventSource must be closed');
    assert.equal(env.intervals.size, 0, 'zero intervals should remain active while hidden');

    const fetchesWhileHiddenBefore = env.fetchCalls.length;
    await env.advance(120000);
    assert.equal(env.fetchCalls.length, fetchesWhileHiddenBefore, 'hidden tab must execute zero background fetches');
    assert.equal(env.eventSources.length, 1, 'hidden tab must not reopen EventSource');

    // Wake on active line view
    env.showTab();
    assert.ok(app.pollTimer !== null, 'wake must restart pollTimer');
    assert.ok(app.animFrameId !== null, 'wake must restart RAF');
    assert.ok(app.fleetSource !== null, 'wake must reopen fleetSource');
    assert.ok(env.fetchCalls.some(c => c.url.includes('/api/line/1')), 'wake must refresh active line');

    // Switch to landing view and verify hide/wake refreshes network map + favorite stops
    app.activeLineId = null;
    app.networkMap = makeMockNetworkMap();
    app.networkMapInView = true;
    app.startNetworkMapTimer();
    env.hideTab();
    assert.equal(app.networkMapTimer, null, 'hide must clear networkMapTimer on landing view');
    assert.equal(app.pollTimer, null, 'hide must clear pollTimer on landing view');

    const beforeLandingWake = env.fetchCalls.length;
    env.showTab();
    await env.flushMicrotasks();
    const wakeUrls = env.fetchCalls.slice(beforeLandingWake).map(c => c.url);
    assert.ok(app.networkMapTimer !== null, 'wake must restart networkMapTimer on landing view');
    assert.ok(app.pollTimer !== null, 'wake must restart pollTimer on landing view');
    assert.ok(wakeUrls.includes('/api/network/vehicles'), 'landing wake must refresh network map');
    assert.ok(wakeUrls.includes('/api/mataro/stop/101/departures'), 'landing wake must refresh favorite stop 101');
    assert.ok(wakeUrls.includes('/api/mataro/stop/102/departures'), 'landing wake must refresh favorite stop 102');
    console.log('  ✓ hidden tab pauses all timers/RAF/SSE with zero ticks; wake restores active line or landing view + favorites');
  }

  // 5. SSE staleness watchdog: 45s silence -> fallback polling, close-before-reopen, bounded backoff [5s, 15s, 30s]
  {
    const env = createVirtualEnv();
    env.setFetchHandler((url) => {
      env.fetchCalls.push({ url });
      return Promise.resolve({ ok: true, json: async () => ({ success: true, data: { id: '1', code: 'L1', stops: [], activeBuses: [] } }) });
    });
    const app = createTransitApp(env);
    app.activeLineId = '1';
    app.setupFleetStream();

    assert.equal(env.eventSources.length, 1);
    const es1 = env.eventSources[0];
    es1.emit('fleet', { vehicles: [] });
    assert.equal(app.fleetStreamOk, true, 'fleet event sets fleetStreamOk true');
    assert.equal(app.lastFleetEventAt, env.getNow(), 'fleet event updates lastFleetEventAt');

    // 40s of silence: still within 45s threshold
    await env.advance(40000);
    assert.equal(app.fleetStreamOk, true, 'must stay ok before 45s');
    assert.equal(es1.closed, false, 'must not close before 45s');

    // Reach 45s of silence -> watchdog triggers stale recovery
    const fetchesBeforeStale = env.fetchCalls.length;
    await env.advance(5000);
    assert.equal(app.fleetStreamOk, false, '45s silence must set fleetStreamOk false');
    assert.equal(es1.closed, true, 'stale EventSource must be closed immediately');
    assert.equal(app.fleetSource, null, 'fleetSource cleared before reconnect');
    assert.ok(app.fleetPollTimer !== null, 'fallback polling must start on SSE stall');
    assert.ok(env.fetchCalls.length > fetchesBeforeStale, 'immediate REST fallback refresh must run');
    assert.equal(env.eventSources.length, 1, 'replacement EventSource waits for 5s backoff');

    // 1st reconnect after 5s backoff
    await env.advance(5000);
    assert.equal(env.eventSources.length, 2, '1st reconnect opens after 5s backoff');
    assert.deepEqual(env.sseOrderLog.slice(0, 3), ['open:1', 'close:1', 'open:2'], 'must close old EventSource before opening replacement');

    // 2nd silence (45s) -> 2nd reconnect must back off 15s (not 5s)
    await env.advance(45000);
    assert.equal(env.eventSources[1].closed, true, '2nd silent EventSource closed at 45s');
    await env.advance(5000);
    assert.equal(env.eventSources.length, 2, '2nd reconnect must not fire at 5s');
    await env.advance(10000);
    assert.equal(env.eventSources.length, 3, '2nd reconnect opens after 15s backoff');
    assert.deepEqual(env.sseOrderLog.slice(0, 5), ['open:1', 'close:1', 'open:2', 'close:2', 'open:3']);

    // 3rd silence (45s) -> 3rd reconnect backs off 30s
    await env.advance(45000);
    assert.equal(env.eventSources[2].closed, true);
    await env.advance(15000);
    assert.equal(env.eventSources.length, 3, '3rd reconnect must not fire at 15s');
    await env.advance(15000);
    assert.equal(env.eventSources.length, 4, '3rd reconnect opens after 30s backoff');

    // Receiving 'waiting' event resets backoff and marks stream healthy
    env.eventSources[3].emit('waiting', {});
    assert.equal(app.fleetStreamOk, true, 'waiting event marks fleetStreamOk true');
    await env.advance(45000);
    assert.equal(env.eventSources[3].closed, true);
    await env.advance(5000);
    assert.equal(env.eventSources.length, 5, 'backoff reset to 5s after healthy waiting event');

    // Must never reconnect while hidden or offline
    env.goOffline();
    await env.advance(60000);
    assert.equal(env.eventSources.length, 5, 'must never reconnect SSE while offline');
    console.log('  ✓ SSE staleness watchdog detects 45 s silence, closes before reopen, triggers fallback polling, and applies bounded backoff');
  }

  // 6. Online/offline recovery for line view and landing view (and no pwa.js duplicate refresh)
  {
    const env = createVirtualEnv();
    env.setFetchHandler((url, opts) => {
      const rec = { url, aborted: false };
      env.fetchCalls.push(rec);
      if (opts?.signal) {
        opts.signal.addEventListener('abort', () => { rec.aborted = true; }, { once: true });
      }
      return Promise.resolve({ ok: true, json: async () => ({ success: true, data: { id: '1', code: 'L1', stops: [], activeBuses: [], departures: [] }, lines: [] }) });
    });
    const app = createTransitApp(env);
    app.activeLineId = '1';
    app.setupFleetStream();

    // Offline closes stream
    env.goOffline();
    assert.equal(app.fleetSource, null, 'offline must close fleetSource');
    assert.equal(env.eventSources[0].closed, true);

    // Online on visible line view reopens stream and refreshes active line ONCE
    const beforeOnlineLine = env.fetchCalls.length;
    env.goOnline();
    await env.flushMicrotasks();
    assert.ok(app.fleetSource !== null, 'online must reopen fleetSource');
    assert.ok(app.pollTimer !== null, 'online must ensure pollTimer is running');
    const lineCalls = env.fetchCalls.slice(beforeOnlineLine).filter(c => c.url.startsWith('/api/line/1?'));
    assert.equal(lineCalls.length, 1, 'online on line view must refresh line exactly once (no pwa.js duplicate)');

    // Online on visible landing view reopens stream, refreshes network map, starts timer, and refreshes favorite stops
    app.activeLineId = null;
    app.networkMap = makeMockNetworkMap();
    app.networkMapInView = true;
    env.goOffline();
    app.stopNetworkMapTimer();
    const beforeOnlineLanding = env.fetchCalls.length;
    env.goOnline();
    await env.flushMicrotasks();
    const landingUrls = env.fetchCalls.slice(beforeOnlineLanding).map(c => c.url);
    assert.ok(app.fleetSource !== null, 'online on landing view must reopen fleetSource');
    assert.ok(app.networkMapTimer !== null, 'online on landing view must start networkMapTimer');
    assert.ok(landingUrls.includes('/api/network/vehicles'), 'online on landing view must refresh network map');
    assert.ok(landingUrls.includes('/api/mataro/stop/101/departures'), 'online on landing view must refresh favorite stop 101');
    assert.ok(landingUrls.includes('/api/mataro/stop/102/departures'), 'online on landing view must refresh favorite stop 102');

    // Online while hidden must NOT open EventSource or refresh
    env.hideTab();
    env.goOffline();
    const sourcesBeforeHiddenOnline = env.eventSources.length;
    const fetchesBeforeHiddenOnline = env.fetchCalls.length;
    env.goOnline();
    await env.flushMicrotasks();
    assert.equal(env.eventSources.length, sourcesBeforeHiddenOnline, 'online while hidden must not open EventSource');
    assert.equal(env.fetchCalls.length, fetchesBeforeHiddenOnline, 'online while hidden must not refresh');
    console.log('  ✓ offline/online recovery works for both line and landing views without duplicate refreshes');
  }

  // 7. bfcache pageshow (persisted: true) recovery and deduplication in app.js
  {
    const env = createVirtualEnv();
    env.setFetchHandler((url) => {
      env.fetchCalls.push({ url });
      return Promise.resolve({ ok: true, json: async () => ({ success: true, data: { id: '1', code: 'L1', stops: [], activeBuses: [] } }) });
    });
    const app = createTransitApp(env);
    app.activeLineId = '1';
    app.startAutoRefresh();
    app.setupFleetStream();

    // Non-persisted pageshow (initial load) must NOT trigger wake refresh
    const fetchesBeforeNonPersisted = env.fetchCalls.length;
    env.firePageShow(false);
    await env.flushMicrotasks();
    assert.equal(env.fetchCalls.length, fetchesBeforeNonPersisted, 'pageshow with persisted=false must not trigger wake refresh');

    // pagehide suspends app
    env.firePageHide(true);
    assert.equal(app.pollTimer, null, 'pagehide must stop pollTimer');
    assert.equal(app.fleetSource, null, 'pagehide must close fleetSource');

    // Rapid pageshow(persisted=true) + visibilitychange(visible) must wake and refresh ONCE
    const fetchesBeforeBfcache = env.fetchCalls.length;
    env.firePageShow(true);
    env.showTab();
    await env.flushMicrotasks();
    assert.ok(app.pollTimer !== null, 'pageshow(persisted) must restore pollTimer');
    assert.ok(app.fleetSource !== null, 'pageshow(persisted) must reopen fleetSource');
    const wakeLineCalls = env.fetchCalls.slice(fetchesBeforeBfcache).filter(c => c.url.startsWith('/api/line/1?'));
    assert.equal(wakeLineCalls.length, 1, 'pageshow followed immediately by visibilitychange must deduplicate wake refresh');
    console.log('  ✓ pageshow(persisted=true) wakes TransitApp cleanly and deduplicates visibilitychange');
  }

  // 8. bfcache pageshow (persisted: true) recovery in observatori.js
  {
    const env = createVirtualEnv();
    env.document.body.dataset.dadesScope = 'est';
    const moventisRequests = [];
    env.setFetchHandler((url, opts) => {
      const rec = { url, aborted: false };
      moventisRequests.push(rec);
      return new Promise((resolve, reject) => {
        rec.resolve = resolve;
        const onAbort = () => {
          rec.aborted = true;
          reject(new DOMException('Aborted', 'AbortError'));
        };
        if (opts?.signal?.aborted) onAbort();
        else opts?.signal?.addEventListener?.('abort', onAbort, { once: true });
      });
    });

    const obsClassOnly = obsSrc.replace(/document\.addEventListener\('DOMContentLoaded'[\s\S]*$/, '');
    vm.runInContext(`${obsClassOnly}\nthis.ObservatoriApp = ObservatoriApp;`, env.sandbox, { filename: 'public/js/observatori.js' });

    const obs = Object.create(env.sandbox.ObservatoriApp.prototype);
    obs.currentHours = 24;
    obs.currentTab = 'journalism';
    obs.currentReport = null;
    obs._moventisTimer = null;
    obs._moventisAbort = null;
    obs._moventisInFlight = false;
    obs._incidentRetryTimer = null;
    obs.renderMovHealth = () => {};
    obs.renderMoventisScope = () => {};
    obs.renderJournalismReport = () => {};
    obs.onLangChange = () => {};
    obs.onScopeChange = () => {};

    obs.bindEvents();
    assert.ok(obs._moventisTimer !== null, 'bindEvents starts _moventisTimer');

    // Trigger one in-flight Moventis fetch via interval tick
    await env.advance(60000);
    assert.equal(moventisRequests.length, 1, 'Moventis timer fetches /api/moventis after 60s');
    assert.equal(obs._moventisInFlight, true);

    // pagehide stops timer and aborts in-flight Moventis fetch
    env.firePageHide(true);
    assert.equal(obs._moventisTimer, null, 'pagehide must clear _moventisTimer');
    assert.equal(moventisRequests[0].aborted, true, 'pagehide must abort in-flight _moventisAbort');
    assert.equal(obs._moventisInFlight, false, 'pagehide resets _moventisInFlight');

    // pageshow(persisted=true) + visibilitychange restores timer and triggers ONE immediate refresh
    env.firePageShow(true);
    env.showTab();
    await env.flushMicrotasks();
    assert.ok(obs._moventisTimer !== null, 'pageshow(persisted) must restore _moventisTimer');
    assert.equal(moventisRequests.length, 2, 'pageshow(persisted) must trigger immediate Moventis refresh without duplicate on visibilitychange');
    moventisRequests[1].resolve({ ok: true, json: async () => ({ ok: true }) });
    await env.flushMicrotasks();
    assert.equal(obs._moventisInFlight, false);

    // Subsequent 60s interval tick continues running after restore
    await env.advance(60000);
    assert.equal(moventisRequests.length, 3, 'restored _moventisTimer continues periodic polling');
    console.log('  ✓ pageshow(persisted=true) restores _moventisTimer and refreshes observatori.js without duplicates');
  }

  console.log('🎉 ALL CLIENT LIFECYCLE & SSE RECOVERY TESTS PASSED!');
}

run().catch((err) => {
  console.error('❌ Client lifecycle recovery test failed:', err);
  process.exit(1);
});
