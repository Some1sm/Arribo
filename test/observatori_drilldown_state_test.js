/**
 * test/observatori_drilldown_state_test.js
 *
 * Offline Node VM behavioral test suite for public/js/screens/observatori/:
 *  1. URL hydration & serialization (initUrlState, updateUrl) across h, tab, view,
 *     month, linia, q, grouped, stops, and xarxa
 *  2. GPS Gaps flows (syncGpsGapScope, loadGpsGaps, syncGpsGapControls, renderGpsGaps,
 *     selectGpsGapCell, gpsGapDetailHtml, clearGpsGapSelection, showGpsGapPaths):
 *     60s caching, 429 Retry-After handling, min-loss filtering, unsupported agency hiding,
 *     and path selection highlighting (synthetic coordinates and stop names only)
 *  3. Data Health loading & rendering (fetchDataHealth, renderDataHealth):
 *     aria-busy, AbortController race guards, circuit-open danger states, fleet gap reasons,
 *     null-payload fallbacks, and scope delegation
 *  4. Termometre scorecard (loadTermometre, renderTermometreScorecard, _renderTermometreNoData):
 *     populated grade badges, share & SVG download handlers, zero-trip honest no-data state,
 *     caching, and request race guards
 *  5. Monthly report & clipboard exports (loadMonthlyReport, renderMonthlyReport,
 *     copyEdgeCases, copyAnomaliesReport, copyInvestigationReport):
 *     month picker reloads, print button, error states, TSV/text formatting, and prompt fallback
 */
'use strict';

const assert = require('node:assert/strict');
const fl = require('./helpers/frontendLoader.cjs');

const ok = msg => console.log(`  ✓ ${msg}`);

function makeEventTarget() {
  const listeners = new Map();
  return {
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, new Set());
      listeners.get(type).add(fn);
    },
    removeEventListener(type, fn) {
      listeners.get(type)?.delete(fn);
    },
    dispatchEvent(ev) {
      const set = listeners.get(ev.type);
      if (set) {
        for (const fn of [...set]) fn(ev);
      }
      return true;
    }
  };
}

function makeEl(id = '', extra = {}) {
  const et = makeEventTarget();
  const attrs = new Map();
  const classes = new Set();
  const el = {
    id,
    innerHTML: '',
    textContent: '',
    value: '',
    hidden: false,
    style: {},
    dataset: {},
    isConnected: true,
    clicked: 0,
    focused: 0,
    ...et,
    click() { el.clicked++; el.dispatchEvent({ type: 'click', target: el, currentTarget: el, preventDefault() {} }); },
    focus() { el.focused++; },
    scrollIntoView() {},
    appendChild: child => child,
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    hasAttribute(k) { return attrs.has(k); },
    removeAttribute(k) { attrs.delete(k); },
    querySelector: () => null,
    querySelectorAll: () => [],
    closest: () => null,
    contains: () => false,
    classList: {
      add(c) { classes.add(c); },
      remove(c) { classes.delete(c); },
      toggle(c, f) {
        if (f === undefined) {
          if (classes.has(c)) classes.delete(c); else classes.add(c);
        } else if (f) classes.add(c);
        else classes.delete(c);
      },
      contains(c) { return classes.has(c); }
    },
    ...extra
  };
  return el;
}

function makeFakeDate(initialNow) {
  let nowMs = initialNow;
  const RealDate = Date;
  class FakeDate extends RealDate {
    constructor(...args) {
      if (args.length === 0) super(nowMs);
      else super(...args);
    }
    static now() { return nowMs; }
    static advance(ms) { nowMs += ms; }
    static setNow(ms) { nowMs = ms; }
  }
  return FakeDate;
}

function makeMockLeaflet() {
  class LayerGroup {
    constructor() { this.layers = []; this.cleared = 0; this.added = 0; this.removed = 0; }
    addTo(map) { this._map = map; return this; }
    addLayer(layer) {
      if (!this.layers.includes(layer)) {
        this.layers.push(layer);
        this.added++;
      }
      return this;
    }
    removeLayer(layer) {
      const idx = this.layers.indexOf(layer);
      if (idx >= 0) {
        this.layers.splice(idx, 1);
        this.removed++;
      }
      return this;
    }
    hasLayer(layer) { return this.layers.includes(layer); }
    clearLayers() { this.layers = []; this.cleared++; return this; }
  }

  class Polyline {
    constructor(latlngs, opts = {}) {
      this.latlngs = latlngs;
      this.options = { ...opts };
      this.styles = [{ ...opts }];
      this.frontCalls = 0;
    }
    addTo(group) { group.addLayer(this); return this; }
    setStyle(st) { this.options = { ...this.options, ...st }; this.styles.push({ ...st }); return this; }
    bringToFront() { this.frontCalls++; return this; }
  }

  class CircleMarker {
    constructor(latlng, opts = {}) {
      this.latlng = latlng;
      this.options = { ...opts };
      this.styles = [{ ...opts }];
      this.frontCalls = 0;
      this.handlers = new Map();
    }
    addTo(group) { group.addLayer(this); return this; }
    setStyle(st) { this.options = { ...this.options, ...st }; this.styles.push({ ...st }); return this; }
    bringToFront() { this.frontCalls++; return this; }
    getLatLng() { return this.latlng; }
    on(ev, fn) { this.handlers.set(ev, fn); return this; }
  }

  const maps = [];
  const L = {
    CircleMarker,
    Polyline,
    LayerGroup,
    DomEvent: { stopPropagation() {} },
    latLng(lat, lon) {
      return {
        lat: Number(lat),
        lng: Number(lon),
        distanceTo(other) {
          const dLat = (Number(lat) - other.lat) * 111000;
          const dLon = (Number(lon) - other.lng) * 85000;
          return Math.hypot(dLat, dLon);
        }
      };
    },
    latLngBounds(pts) {
      return { pts };
    },
    map(_el, opts = {}) {
      const m = {
        opts,
        center: null,
        zoom: null,
        invalidated: 0,
        fitBoundsCalls: [],
        handlers: new Map(),
        boundsContains: true,
        setView(center, zoom) { this.center = center; this.zoom = zoom; return this; },
        invalidateSize() { this.invalidated++; return this; },
        fitBounds(bounds, fitOpts) { this.fitBoundsCalls.push({ bounds, fitOpts }); return this; },
        getBounds() {
          return {
            pad: () => ({ contains: () => m.boundsContains })
          };
        },
        on(ev, fn) { this.handlers.set(ev, fn); return this; }
      };
      maps.push(m);
      return m;
    },
    tileLayer(url, opts) {
      return {
        url,
        opts,
        addTo() { return this; },
        setUrl(u) { this.url = u; }
      };
    },
    layerGroup() { return new LayerGroup(); },
    polyline(latlngs, opts) { return new Polyline(latlngs, opts); },
    circleMarker(latlng, opts) { return new CircleMarker(latlng, opts); }
  };
  return { L, maps };
}

function createObservatoriEnv({
  search = '',
  fetchImpl = async () => ({ ok: true, status: 200, json: async () => ({ success: true }) }),
  initialNow = Date.UTC(2026, 9, 15, 10, 0, 0),
  withLeaflet = false,
  clipboard = undefined,
  immediateSmallTimeouts = false,
  manualRaf = false
} = {}) {
  const elements = new Map();
  const register = (id, extra) => {
    const el = makeEl(id, extra);
    elements.set(id, el);
    return el;
  };

  const docBody = makeEl('body');
  const docEl = makeEl('html');
  const locationObj = {
    pathname: '/dades',
    search,
    href: `http://localhost/dades${search}`
  };
  const replaceStateCalls = [];
  const promptCalls = [];
  const createdElements = [];
  const blobCalls = [];
  const objectUrls = [];
  const revokedUrls = [];
  let printCalls = 0;

  const FakeDate = makeFakeDate(initialNow);
  const timers = [];
  const clearedTimeouts = [];

  const documentObj = {
    activeElement: null,
    head: makeEl('head'),
    body: docBody,
    documentElement: docEl,
    getElementById: id => elements.get(id) || null,
    querySelector: () => null,
    querySelectorAll: () => [],
    createElement(tag) {
      const el = makeEl(tag);
      createdElements.push({ tag, el });
      return el;
    }
  };

  const i18n = {
    lang: 'ca',
    t(key, vars) {
      if (!vars || !Object.keys(vars).length) return key;
      const pairs = Object.keys(vars).sort().map(k => `${k}=${vars[k]}`).join(',');
      return `${key}[${pairs}]`;
    }
  };

  const windowObj = {
    addEventListener() {},
    location: locationObj,
    document: documentObj,
    ArriboI18n: i18n,
    print() { printCalls++; },
    history: {
      replaceState(_s, _t, u) {
        replaceStateCalls.push(String(u));
        const parsed = new URL(String(u), 'http://localhost');
        locationObj.pathname = parsed.pathname;
        locationObj.search = parsed.search;
        locationObj.href = parsed.href;
      }
    }
  };

  class FakeBlob {
    constructor(parts, opts) {
      this.parts = parts;
      this.opts = opts;
      blobCalls.push({ parts, opts });
    }
  }

  const mutationObservers = [];
  class FakeMutationObserver {
    constructor(cb) { this.cb = cb; mutationObservers.push(this); }
    observe() {}
    disconnect() {}
  }

  const URLProxy = {
    createObjectURL(blob) {
      const u = `blob:synthetic/${objectUrls.length + 1}`;
      objectUrls.push({ url: u, blob });
      return u;
    },
    revokeObjectURL(u) {
      revokedUrls.push(u);
    }
  };

  const leafletCtx = withLeaflet ? makeMockLeaflet() : null;
  let computedStyleCalls = 0;
  let rafSeq = 0;
  const rafQueue = new Map();
  let canceledRafs = 0;
  const flushRaf = () => {
    const entries = [...rafQueue.entries()];
    rafQueue.clear();
    for (const [, fn] of entries) fn();
  };
  const sandbox = {
    window: windowObj,
    document: documentObj,
    navigator: clipboard === undefined ? {} : { clipboard },
    prompt(msg, text) { promptCalls.push({ msg, text }); return text; },
    getComputedStyle: () => {
      computedStyleCalls++;
      const isLight = docEl.getAttribute('data-theme') === 'light';
      return {
        getPropertyValue(prop) {
          const vars = {
            '--text-primary': isLight ? '#0f172a' : '#f8fafc',
            '--bg-surface': '#12131a',
            '--line-1': '#1976d2',
            '--line-2': '#e53935',
            '--status-estimated': '#f59e0b'
          };
          return vars[prop] || '';
        }
      };
    },
    MutationObserver: FakeMutationObserver,
    Blob: FakeBlob,
    URL: URLProxy,
    URLSearchParams,
    AbortController,
    fetch: fetchImpl,
    console,
    requestAnimationFrame: manualRaf
      ? (fn) => { const id = ++rafSeq; rafQueue.set(id, fn); return id; }
      : (fn) => fn(),
    cancelAnimationFrame: (id) => {
      if (rafQueue.delete(id)) canceledRafs++;
    },
    setTimeout: (fn, ms) => {
      const id = timers.length + 1;
      const entry = { id, fn, ms, cleared: false };
      timers.push(entry);
      if (immediateSmallTimeouts && ms <= 250) {
        Promise.resolve().then(() => { if (!entry.cleared) fn(); });
      }
      return id;
    },
    clearTimeout: (id) => {
      clearedTimeouts.push(id);
      const entry = timers.find(t => t.id === id);
      if (entry) entry.cleared = true;
    },
    setInterval: () => 1,
    clearInterval: () => {},
    Date: FakeDate,
    Intl, Math, JSON, Object, Array, String, Number, Boolean, Promise, RegExp, Map, Set, Error, isNaN, parseInt, parseFloat, encodeURIComponent
  };
  if (leafletCtx) {
    sandbox.L = leafletCtx.L;
    windowObj.L = leafletCtx.L;
  }
  sandbox.globalThis = sandbox;
  windowObj.globalThis = sandbox;

  fl.loadSharedUtils(sandbox);
  fl.loadObservatori(sandbox);

  const app = Object.create(sandbox.ObservatoriApp.prototype);
  app.currentHours = 24;
  app.currentTab = 'journalism';
  app.currentView = 'overview';
  app.filterText = '';
  app.lineCode = '';
  app.groupByLine = false;
  app.stopFilterMode = 'bottlenecks';
  app.availableLines = [];
  app._termometreCache = new Map();
  app._monthlyCache = new Map();
  app._incidentCache = new Map();

  return {
    app,
    sandbox,
    windowObj,
    documentObj,
    elements,
    register,
    locationObj,
    replaceStateCalls,
    promptCalls,
    createdElements,
    blobCalls,
    objectUrls,
    revokedUrls,
    getPrintCalls: () => printCalls,
    FakeDate,
    timers,
    clearedTimeouts,
    leafletCtx,
    mutationObservers,
    getComputedStyleCalls: () => computedStyleCalls,
    resetComputedStyleCalls: () => { computedStyleCalls = 0; },
    getCanceledRafs: () => canceledRafs,
    rafQueue,
    flushRaf
  };
}

async function flushMicrotasks(n = 15) {
  for (let i = 0; i < n; i++) await Promise.resolve();
}

function jsonRes(payload, { ok: isOk = true, status = 200, headers = {} } = {}) {
  return Promise.resolve({
    ok: isOk,
    status,
    headers: { get: k => headers[k] ?? headers[k.toLowerCase()] ?? null },
    json: async () => payload
  });
}

(async () => {
  console.log('🧪 Testing public/js/screens/observatori/ offline VM behavioral suite...');

  // ── 1. URL hydration & serialization: initUrlState and updateUrl ──
  {
    const env = createObservatoriEnv({
      search: '?h=168&view=rankings&month=2026-09&linia=l2&q=Placa&grouped=1&stops=all&xarxa=mataro'
    });
    const searchInput = env.register('journalism-search-input');
    const contentPanel = env.register('journalism-content-container');

    env.app.initUrlState();

    assert.equal(env.app.currentHours, 168, 'initUrlState hydrates h=168');
    assert.equal(env.app.currentTab, 'journalism', 'initUrlState keeps journalism tab when tab param absent');
    assert.equal(env.app.currentView, 'rankings', 'initUrlState hydrates view=rankings');
    assert.equal(env.app._currentMonthlyMonth, '2026-09', 'initUrlState hydrates valid YYYY-MM month');
    assert.equal(env.app.lineCode, 'L2', 'initUrlState uppercases valid linia');
    assert.equal(env.app.filterText, 'Placa', 'initUrlState hydrates q filterText');
    assert.equal(searchInput.value, 'Placa', 'initUrlState writes q into #journalism-search-input');
    assert.equal(env.app.groupByLine, true, 'initUrlState hydrates grouped=1');
    assert.equal(env.app.stopFilterMode, 'all', 'initUrlState hydrates stops=all');
    assert.equal(contentPanel.getAttribute('aria-labelledby'), 'tab-dades-rankings', 'syncToolbarUi updates aria-labelledby for rankings');

    // updateUrl in journalism tab with active bus scope preserves xarxa and all journalism params
    env.documentObj.body.dataset.dadesScope = 'bus';
    env.app.updateUrl();
    const qs1 = new URLSearchParams(env.locationObj.search);
    assert.equal(qs1.get('xarxa'), 'mataro');
    assert.equal(qs1.get('view'), 'rankings');
    assert.equal(qs1.get('h'), '168');
    assert.equal(qs1.get('q'), 'Placa');
    assert.equal(qs1.get('linia'), 'L2');
    assert.equal(qs1.get('grouped'), '1');
    assert.equal(qs1.get('stops'), 'all');

    // When scope is rail, isLineFilterActive() is false -> linia is omitted from URL
    env.documentObj.body.dataset.dadesScope = 'rail';
    env.app.currentHours = 24;
    env.app.currentView = 'overview';
    env.app.stopFilterMode = 'bottlenecks';
    env.app.groupByLine = false;
    env.app.filterText = '';
    env.app.updateUrl();
    const qs2 = new URLSearchParams(env.locationObj.search);
    assert.equal(qs2.get('xarxa'), 'mataro');
    assert.equal(qs2.get('linia'), null, 'linia omitted when line filter inactive');
    assert.equal(qs2.get('h'), null, 'default h=24 omitted');
    assert.equal(qs2.get('view'), null, 'default view=overview omitted');
    assert.equal(qs2.get('stops'), null, 'default stops=bottlenecks omitted');

    // Tab serialization: termometre, incidents (with line), monthly (with month)
    env.app.currentTab = 'termometre';
    env.app.updateUrl();
    assert.equal(env.locationObj.search, '?xarxa=mataro&tab=termometre');

    env.app.currentTab = 'incidents';
    env.app._currentIncidentLine = 'L3';
    env.app.updateUrl();
    assert.equal(env.locationObj.search, '?xarxa=mataro&tab=incidents&line=L3');

    env.app.currentTab = 'monthly';
    env.app._currentMonthlyMonth = '2026-10';
    env.app.updateUrl();
    assert.equal(env.locationObj.search, '?xarxa=mataro&tab=monthly&month=2026-10');

    // Invalid params are safely ignored / fall back to defaults
    const badEnv = createObservatoriEnv({
      search: '?h=999&view=invalid&month=2026-130&linia=INVALID_LONG&stops=bogus'
    });
    badEnv.app.initUrlState();
    assert.equal(badEnv.app.currentHours, 24, 'invalid h falls back to 24');
    assert.equal(badEnv.app.currentView, 'overview', 'invalid view falls back to overview');
    assert.equal(badEnv.app._currentMonthlyMonth, undefined, 'invalid month ignored');
    assert.equal(badEnv.app.lineCode, '', 'invalid linia ignored');
    assert.equal(badEnv.app.stopFilterMode, 'bottlenecks', 'invalid stops falls back to bottlenecks');

    // Tab hydration: tab=monthly sets both currentTab and currentView
    const tabEnv = createObservatoriEnv({ search: '?tab=monthly&month=2026-08' });
    tabEnv.app.initUrlState();
    assert.equal(tabEnv.app.currentTab, 'monthly');
    assert.equal(tabEnv.app.currentView, 'monthly');
    assert.equal(tabEnv.app._currentMonthlyMonth, '2026-08');

    ok('URL hydration (initUrlState) and serialization (updateUrl) verified across all params');
  }

  // ── 2. GPS Gaps flows: syncGpsGapScope, loadGpsGaps, syncGpsGapControls, renderGpsGaps, select/clear, showGpsGapPaths ──
  {
    const gpsFetches = [];
    let nextGpsMode = 'ok';

    // Strictly synthetic coordinates & stop names
    const syntheticGpsPayload = {
      success: true,
      agency: 'mataro',
      days: 1,
      signalMode: 'gps',
      availableAgencies: [
        { id: 'mataro', name: 'Mataró Bus', supportsStopMode: false },
        { id: 'moventis', name: 'Moventis', supportsStopMode: true },
        { id: 'fgc', name: 'FGC', supportsStopMode: false }
      ],
      totals: { mapped: 5, vehicles: 3, medianGapSec: 185, recurrentShare: 80, atTerminal: 2, feedWide: 1 },
      hidden: ['2699'],
      fleet: { inService: 18, withoutLoss: 15 },
      buses: [
        { vehicleId: '2601', gaps: 4, visits: 80, per100: 5.0, ratio: 2.5, sharedPct: 40, verdict: 'suspect', lines: ['L1'] },
        { vehicleId: '2699', gaps: 1, visits: 40, per100: 2.5, ratio: 1.0, sharedPct: 100, verdict: 'normal', lines: ['L2'] }
      ],
      cells: [
        {
          lat: 41.5001, lon: 2.4001, regainedLat: 41.5011, regainedLon: 2.4011,
          count: 4, vehicles: 2, recurrent: true, medianGapSec: 210, maxGapSec: 360,
          stopName: 'Stop Alpha', lines: ['L1', 'L2'], gapIds: [101, 102, 103], lastTs: Date.UTC(2026, 9, 15, 9, 30)
        },
        {
          lat: 41.5050, lon: 2.4050, regainedLat: 41.5060, regainedLon: 2.4060,
          count: 1, vehicles: 1, recurrent: false, medianGapSec: 120, maxGapSec: 120,
          stopName: 'Stop Beta', lines: ['L2'], gapIds: [104], lastTs: Date.UTC(2026, 9, 15, 8, 15)
        }
      ],
      gaps: [
        { cell: 0, lostLat: 41.5001, lostLon: 2.4001, regainedLat: 41.5011, regainedLon: 2.4011 },
        { cell: 1, lostLat: 41.5050, lostLon: 2.4050, regainedLat: 41.5060, regainedLon: 2.4060 }
      ]
    };

    const syntheticPathsPayload = {
      success: true,
      paths: [
        {
          id: 101, lineCode: 'L1', vehicleId: '2601', lostTs: Date.UTC(2026, 9, 15, 9, 20), gapSec: 210, lengthM: 320,
          path: [[41.5001, 2.4001], [41.5006, 2.4006], [41.5011, 2.4011]]
        },
        {
          id: 102, lineCode: 'L2', vehicleId: '2602', lostTs: Date.UTC(2026, 9, 15, 9, 25), gapSec: 180, lengthM: 280,
          path: [[41.5001, 2.4001], [41.5008, 2.4008]]
        },
        {
          id: 103, lineCode: 'L1', vehicleId: '2603', lostTs: Date.UTC(2026, 9, 15, 9, 10), gapSec: 110, lengthM: 12,
          path: [[41.5001, 2.4001], [41.50015, 2.40015]] // < 25m -> stopped, not drawn as polyline
        }
      ]
    };

    const fetchImpl = (url, opts) => {
      const u = String(url);
      gpsFetches.push({ url: u, signal: opts?.signal || null });
      if (u.startsWith('/api/analytics/gps-gaps/paths?')) {
        return jsonRes(syntheticPathsPayload);
      }
      if (u.startsWith('/api/analytics/gps-gaps/passes?')) {
        return jsonRes({ success: true, totals: { buses: 0 } });
      }
      if (u.startsWith('/api/analytics/gps-gaps?')) {
        if (nextGpsMode === '429') {
          return jsonRes({ success: false }, { ok: false, status: 429, headers: { 'Retry-After': '15' } });
        }
        if (nextGpsMode === '404') {
          return jsonRes({ success: false }, { ok: false, status: 404 });
        }
        return jsonRes(syntheticGpsPayload);
      }
      return jsonRes({ success: true });
    };

    const env = createObservatoriEnv({
      search: '',
      fetchImpl,
      withLeaflet: true,
      immediateSmallTimeouts: true
    });

    const section = env.register('gps-gaps-section');
    const summary = env.register('gps-gaps-summary');
    const list = env.register('gps-gaps-list');
    const empty = env.register('gps-gaps-empty');
    env.register('gps-gaps-map');
    const agWrap = env.register('gps-gaps-agency');
    const modeWrap = env.register('gps-gaps-mode', {
      _btns: [makeEl('', { dataset: { gpsMode: 'gps' } }), makeEl('', { dataset: { gpsMode: 'stop' } })],
      querySelectorAll(sel) { return sel === '[data-gps-mode]' ? this._btns : []; }
    });
    const titleEl = env.register('gps-gaps-title');
    const hideWrap = env.register('gps-gaps-hide');
    const linesWrap = env.register('gps-gaps-lines');
    const minGroup = env.register('gps-gaps-min-group');
    const minInput = env.register('gps-gaps-min');
    const minValue = env.register('gps-gaps-min-value');
    const busesBlock = env.register('gps-gaps-buses-block');
    const busesList = env.register('gps-gaps-buses');
    env.register('gps-gaps-buses-foot');

    // Detail panel with synthetic sub-elements for [data-gps-route], [data-gps-passes], .gps-gaps-popup-lines
    const pathBtn101 = makeEl('', { dataset: { gpsPath: '101' } });
    const pathBtn102 = makeEl('', { dataset: { gpsPath: '102' } });
    const routeBox = makeEl('', {
      querySelectorAll: sel => (sel === '[data-gps-path]' ? [pathBtn101, pathBtn102] : [])
    });
    const passesBox = makeEl('');
    const chipsBox = makeEl('');
    const detail = env.register('gps-gaps-detail', {
      hidden: true,
      querySelector(sel) {
        if (sel === '[data-gps-route]') return routeBox;
        if (sel === '[data-gps-passes]') return passesBox;
        if (sel === '.gps-gaps-popup-lines') return chipsBox;
        return null;
      }
    });

    const listRow0 = makeEl('', { dataset: { gpsCell: '0' } });
    env.documentObj.querySelector = sel => (sel === '#gps-gaps-list [data-gps-cell="0"]' ? listRow0 : null);
    env.documentObj.querySelectorAll = sel => (sel === '#gps-gaps-list [data-gps-cell].active' ? [listRow0] : []);

    const { app } = env;
    app.gpsGapDays = 1;
    app.gpsGapAgency = 'mataro';
    app.gpsGapMode = 'gps';
    app.gpsGapLine = 'all';
    app.gpsGapVehicle = '';
    app.gpsGapHide = '';
    app.gpsGapMin = 1;
    app.gpsGapMarkers = [];

    // 2a. loadGpsGaps fetches, caches for 60s, and renders markers + controls + buses
    await app.loadGpsGaps();
    assert.equal(gpsFetches.length, 1, 'initial loadGpsGaps fetches once');
    assert.equal(app.gpsGapMarkers.length, 2, 'renders 2 circle markers for 2 synthetic cells');
    assert.equal(agWrap.hidden, false, 'agency switcher shown when unlocked and multiple agencies');
    assert.equal(modeWrap.hidden, true, 'stop mode hidden for mataro');
    assert.equal(hideWrap.hidden, false, 'hide suspect control visible for mataro');
    assert.ok(linesWrap.innerHTML.includes('data-gps-line="L1"'), 'Mataró line pills populated');
    assert.equal(minGroup.hidden, false, 'min slider visible when max cell count >= 2');
    assert.equal(minInput.max, '4', 'min slider max matches busiest cell');
    assert.equal(minValue.textContent, '1+');
    assert.equal(busesBlock.hidden, false, 'bus ranking block visible');
    assert.ok(list.innerHTML.includes('Stop Alpha') && list.innerHTML.includes('data-gps-cell="0"'), 'hotspot list renders Stop Alpha row');
    assert.ok(busesList.innerHTML.includes('2601'), 'bus ranking lists synthetic vehicle 2601');
    assert.ok(summary.innerHTML.includes('2699'), 'summary notes hidden bus 2699');

    // Second call within 60s reuses cached response (zero extra fetch)
    env.FakeDate.advance(30 * 1000);
    await app.loadGpsGaps();
    assert.equal(gpsFetches.length, 1, 'loadGpsGaps reuses 60-second response cache');

    // 2b. Minimum-loss filtering (gpsGapMin = 2) filters out single-loss cell and its polyline
    app.gpsGapMin = 2;
    app.renderGpsGaps(app._gpsGapData, { fit: false });
    assert.equal(app.gpsGapCells.length, 1, 'gpsGapMin=2 filters cells to count >= 2');
    assert.equal(app.gpsGapMarkers.length, 1, 'only 1 marker drawn after min-loss filter');
    assert.equal(minValue.textContent, '2+');
    assert.ok(summary.innerHTML.includes('dades.gpsSliderSingle[min=2,total=2]'), 'summary displays slider filter note');
    const polylinesAfterFilter = app.gpsGapLayer.layers.filter(l => l instanceof env.leafletCtx.L.Polyline);
    assert.equal(polylinesAfterFilter.length, 1, 'dashed gap polylines filtered to visible cells');

    // 2c. selectGpsGapCell + gpsGapDetailHtml + showGpsGapPaths + path highlight toggle + clearGpsGapSelection
    app.gpsGapMap.boundsContains = false; // force fitBounds check
    app.selectGpsGapCell(0);
    await flushMicrotasks(20);

    assert.equal(app.gpsGapSelected, 0, 'selectGpsGapCell sets gpsGapSelected');
    assert.equal(detail.hidden, false, 'detail panel becomes visible');
    assert.equal(listRow0.classList.contains('active'), true, 'selected list row gets active class');
    assert.equal(app.gpsGapMarkers[0].frontCalls, 1, 'selected marker brought to front');
    assert.ok(detail.innerHTML.includes('Stop Alpha') && detail.innerHTML.includes('dades.gpsTagRecurrent'), 'gpsGapDetailHtml renders stop name and recurrent tag');
    assert.ok(detail.innerHTML.includes('dades.gpsRegainsM[m='), 'gpsGapDetailHtml computes regain distance via L.latLng.distanceTo');
    assert.equal(chipsBox.hidden, true, 'showGpsGapPaths hides duplicate line chips when path rows render');
    assert.ok(routeBox.innerHTML.includes('data-gps-path="101"') && routeBox.innerHTML.includes('data-gps-path="102"'), 'drawn paths >= 25m render interactive buttons');
    assert.ok(!routeBox.innerHTML.includes('data-gps-path="103"') && routeBox.innerHTML.includes('dades.gpsPathStopped'), '< 25m stopped gap is not drawn as clickable path');
    assert.equal(app.gpsGapPathParts.has(101) && app.gpsGapPathParts.has(102), true, 'path parts tracked for drawn paths');
    assert.equal(app.gpsGapPathParts.has(103), false, 'stopped path excluded from map path parts');
    assert.ok(app.gpsGapMap.fitBoundsCalls.length >= 1, 'showGpsGapPaths fits map bounds when path is outside viewport');

    // Click path 101 to highlight it and dim path 102 to 0.12
    routeBox.onclick({ target: { closest: sel => (sel === '[data-gps-path]' ? pathBtn101 : null) } });
    assert.equal(app._gpsGapPathPicked, 101);
    assert.equal(pathBtn101.classList.contains('active'), true);
    assert.equal(pathBtn102.classList.contains('active'), false);
    const dimLayers102 = app.gpsGapPathParts.get(102);
    assert.ok(dimLayers102.every(l => l.options.opacity === 0.12), 'non-selected path layers dim to 0.12 opacity');
    const hiLayers101 = app.gpsGapPathParts.get(101);
    assert.ok(hiLayers101.every(l => l.frontCalls >= 1), 'selected path layers brought to front');

    // Click path 101 again to clear highlight and restore all layers
    routeBox.onclick({ target: { closest: sel => (sel === '[data-gps-path]' ? pathBtn101 : null) } });
    assert.equal(app._gpsGapPathPicked, null);
    assert.ok(dimLayers102.every(l => l.options.opacity > 0.5), 'toggling path off restores full opacity');

    // clearGpsGapSelection cleans up detail, path layers, and list highlight
    app.clearGpsGapSelection();
    assert.equal(app.gpsGapSelected, null);
    assert.equal(detail.hidden, true);
    assert.equal(detail.innerHTML, '');
    assert.equal(app.gpsGapPathLayer.layers.length, 0, 'clearGpsGapSelection clears path layers');
    assert.equal(listRow0.classList.contains('active'), false, 'clearGpsGapSelection removes active class from list row');

    // 2d. 429 Retry-After keeps previous map on screen and schedules retry timer
    env.FakeDate.advance(65 * 1000); // expire 60s cache
    nextGpsMode = '429';
    const timersBefore429 = env.timers.length;
    await app.loadGpsGaps();
    assert.ok(summary.innerHTML.includes('dades.gpsRateLimited[kept=dades.gpsKeptPrev,s=15]'), '429 shows rate-limited message with Retry-After=15 and keptPrev');
    const retryTimer = env.timers.slice(timersBefore429).find(t => t.ms === 15000);
    assert.ok(retryTimer, '429 schedules retry timer for 15000ms');

    // 2e. syncGpsGapControls for rail (fgc) & moventis stop mode
    app.gpsGapAgency = 'fgc';
    app.syncGpsGapControls({ agency: 'fgc', lines: ['S1', 'S2'], availableAgencies: syntheticGpsPayload.availableAgencies });
    assert.equal(titleEl.textContent, 'dades.gpsTitleRail', 'rail agency updates title to gpsTitleRail');
    assert.equal(hideWrap.hidden, true, 'hide-suspect control hidden for non-Mataró agency');
    assert.ok(linesWrap.classList.contains('is-dynamic-lines') && linesWrap.innerHTML.includes('data-gps-line="S1"'), 'rail agency renders dynamic line pills');

    app.gpsGapAgency = 'moventis';
    app.gpsGapMode = 'stop';
    app.syncGpsGapControls({ agency: 'moventis', signalMode: 'stop', lines: ['C-10'], availableAgencies: syntheticGpsPayload.availableAgencies });
    assert.equal(modeWrap.hidden, false, 'stop-mode switcher visible for Moventis');

    // 2f. syncGpsGapScope hides section for unsupported agency (?xarxa=tmb)
    env.locationObj.search = '?xarxa=tmb';
    const reqBeforeUnsupported = app._gpsGapReq;
    app.syncGpsGapScope();
    assert.equal(section.style.display, 'none', 'unsupported agency hides #gps-gaps-section');
    assert.equal(app.gpsGapAgency, 'tmb');
    assert.ok(app._gpsGapReq > reqBeforeUnsupported, 'unsupported agency bumps _gpsGapReq to cancel in-flight fetch');
    assert.equal(empty.hidden, false, 'empty state rendered for unsupported agency');

    // 2g. Layer pooling, zero unselected getComputedStyle, skipped control/layout writes, rAF coalescing & change refit
    {
      const perfEnv = createObservatoriEnv({ withLeaflet: true, manualRaf: true });
      const pSection = perfEnv.register('gps-gaps-section');
      perfEnv.register('gps-gaps-summary');
      perfEnv.register('gps-gaps-list');
      perfEnv.register('gps-gaps-empty');
      perfEnv.register('gps-gaps-map');
      const pAgWrap = perfEnv.register('gps-gaps-agency');
      const pLinesWrap = perfEnv.register('gps-gaps-lines');
      perfEnv.register('gps-gaps-min-group');
      const pMinInput = perfEnv.register('gps-gaps-min');
      perfEnv.register('gps-gaps-min-value');
      perfEnv.register('gps-gaps-buses-block');
      perfEnv.register('gps-gaps-buses');
      perfEnv.register('gps-gaps-buses-foot');
      perfEnv.register('gps-gaps-detail', { hidden: true });

      let agencyWrites = 0;
      let linesWrites = 0;
      let agHtml = '';
      let linesHtml = '';
      Object.defineProperty(pAgWrap, 'innerHTML', {
        get: () => agHtml,
        set: (v) => { agHtml = String(v); agencyWrites++; }
      });
      Object.defineProperty(pLinesWrap, 'innerHTML', {
        get: () => linesHtml,
        set: (v) => { linesHtml = String(v); linesWrites++; }
      });

      const perfApp = perfEnv.app;
      perfApp.currentHours = 168;
      perfApp.loadGpsGaps = () => {};
      perfApp.initGpsGaps();

      // 10 synthetic cells (counts 10..1) so visible list count stays capped at 8 across min=1..3
      const perfCells = [];
      const perfGaps = [];
      for (let i = 0; i < 10; i++) {
        const count = 10 - i;
        perfCells.push({
          lat: 41.51 + i * 0.001, lon: 2.41 + i * 0.001,
          regainedLat: 41.511 + i * 0.001, regainedLon: 2.411 + i * 0.001,
          count, vehicles: Math.min(count, 3), recurrent: count >= 3,
          medianGapSec: 150, maxGapSec: 240,
          stopName: `Pool Stop ${i + 1}`, lines: ['L1'], gapIds: [200 + i], lastTs: Date.UTC(2026, 9, 15, 9, 0)
        });
        perfGaps.push({
          cell: i,
          lostLat: 41.51 + i * 0.001, lostLon: 2.41 + i * 0.001,
          regainedLat: 41.511 + i * 0.001, regainedLon: 2.411 + i * 0.001
        });
      }
      const perfPayload = {
        success: true,
        agency: 'mataro',
        days: 7,
        signalMode: 'gps',
        availableAgencies: [
          { id: 'mataro', name: 'Mataró Bus', supportsStopMode: false },
          { id: 'moventis', name: 'Moventis', supportsStopMode: true }
        ],
        totals: { mapped: 10, vehicles: 5, medianGapSec: 150, recurrentShare: 80 },
        buses: [],
        cells: perfCells,
        gaps: perfGaps
      };

      // Initial render: creates 10 markers + 10 polylines, 0 getComputedStyle calls for unselected markers
      perfEnv.resetComputedStyleCalls();
      perfApp.renderGpsGaps(perfPayload);
      assert.equal(perfEnv.getComputedStyleCalls(), 0, 'unselected markers make zero getComputedStyle calls');
      assert.equal(perfApp.gpsGapMarkers.length, 10);
      assert.equal(agencyWrites, 1, 'initial render writes agency controls once');
      assert.equal(linesWrites, 1, 'initial render writes line controls once');
      const origMarkers = [...perfApp.gpsGapMarkers];
      const origPolylines = perfApp.gpsGapLayer.layers.filter(l => l instanceof perfEnv.leafletCtx.L.Polyline);
      const clearedAfterInit = perfApp.gpsGapLayer.cleared;
      const invalidatedAfterInit = perfApp.gpsGapMap.invalidated;
      const fitAfterInit = perfApp.gpsGapMap.fitBoundsCalls.length;

      // Rapid slider input ticks coalesce via rAF (cancelAnimationFrame cancels superseded ticks)
      let renderCount = 0;
      const baseRender = perfApp.renderGpsGaps.bind(perfApp);
      perfApp.renderGpsGaps = (...args) => { renderCount++; return baseRender(...args); };

      pMinInput.value = '2';
      pMinInput.dispatchEvent({ type: 'input' });
      pMinInput.value = '3';
      pMinInput.dispatchEvent({ type: 'input' });
      assert.equal(renderCount, 0, 'input ticks defer rendering to requestAnimationFrame');
      assert.equal(perfEnv.getCanceledRafs(), 1, 'second input tick cancels prior pending animation frame');

      perfEnv.flushRaf();
      assert.equal(renderCount, 1, 'coalesced input ticks trigger a single renderGpsGaps on rAF');
      assert.equal(perfApp.gpsGapCells.length, 8, 'min=3 keeps 8 cells (counts 10..3)');
      assert.equal(perfApp.gpsGapLayer.cleared, clearedAfterInit, 'refilter does not call gpsGapLayer.clearLayers()');
      assert.equal(perfApp.gpsGapMarkers[0], origMarkers[0], 'pooled CircleMarker instance is reused across refilter');
      assert.equal(perfApp.gpsGapLayer.hasLayer(origMarkers[8]), false, 'hidden cell marker removed from layer group');
      assert.equal(perfApp.gpsGapLayer.hasLayer(origPolylines[8]), false, 'hidden cell polyline removed from layer group');
      assert.equal(perfApp.gpsGapLayer.hasLayer(origPolylines[0]), true, 'visible cell polyline remains in layer group');
      assert.equal(perfEnv.getComputedStyleCalls(), 0, 'refilter makes zero getComputedStyle calls');
      assert.equal(agencyWrites, 1, 'refilter skips rewriting #gps-gaps-agency');
      assert.equal(linesWrites, 1, 'refilter skips rewriting #gps-gaps-lines');
      assert.equal(perfApp.gpsGapMap.invalidated, invalidatedAfterInit, 'invalidateSize skipped when visible list count stays at 8');

      // Release slider (change) after rAF already applied min=3: calls fitBounds without re-rendering
      pMinInput.dispatchEvent({ type: 'change' });
      assert.equal(renderCount, 1, 'change after already-applied input does not re-run renderGpsGaps');
      assert.equal(perfApp.gpsGapMap.fitBoundsCalls.length, fitAfterInit + 1, 'change refits map bounds to visible cells');

      // Keyboard/programmatic change without prior input applies filter and refits
      pMinInput.value = '6';
      pMinInput.dispatchEvent({ type: 'change' });
      assert.equal(renderCount, 2, 'change without prior input applies filter once');
      assert.equal(perfApp.gpsGapCells.length, 5, 'min=6 keeps 5 cells (counts 10..6)');
      assert.equal(perfApp.gpsGapMap.invalidated, invalidatedAfterInit + 1, 'invalidateSize runs when visible list count drops from 8 to 5');
      assert.equal(perfApp.gpsGapMap.fitBoundsCalls.length, fitAfterInit + 2, 'programmatic change refits bounds');

      // Marker click maps through filtered gpsGapCells.indexOf(c) and caches --text-primary per theme
      const clickedMarker = perfApp.gpsGapMarkers[2];
      clickedMarker.handlers.get('click')({});
      assert.equal(perfApp.gpsGapSelected, 2, 'pooled marker click selects current filtered index');
      assert.equal(perfEnv.getComputedStyleCalls(), 1, 'selecting a marker reads --text-primary once');
      assert.equal(clickedMarker.options.color, '#f8fafc', 'selected marker uses dark theme ring color');
      perfApp.selectGpsGapCell(1);
      assert.equal(perfEnv.getComputedStyleCalls(), 1, 'second selection in same theme reuses cached ring color');

      // Theme change invalidates ring cache and restyles currently selected marker
      perfEnv.documentObj.documentElement.setAttribute('data-theme', 'light');
      const themeObs = perfEnv.mutationObservers[perfEnv.mutationObservers.length - 1];
      themeObs.cb();
      assert.equal(perfEnv.getComputedStyleCalls(), 2, 'theme mutation invalidates ring cache and re-reads --text-primary');
      assert.equal(perfApp.gpsGapMarkers[1].options.color, '#0f172a', 'active marker restyled on data-theme change');

      // Lowering min back down re-adds pooled layers and brings visible markers to front smallest-to-largest
      const frontOrder = [];
      for (const m of origMarkers) {
        const origBring = m.bringToFront.bind(m);
        m.bringToFront = () => { frontOrder.push(origMarkers.indexOf(m)); return origBring(); };
      }
      pMinInput.value = '4';
      pMinInput.dispatchEvent({ type: 'input' });
      perfEnv.flushRaf();
      assert.equal(perfApp.gpsGapCells.length, 7);
      assert.equal(perfApp.gpsGapMarkers[6], origMarkers[6], 're-shown marker reuses original pooled instance');
      assert.deepEqual(frontOrder, [6, 5, 4, 3, 2, 1, 0], 're-shown refilter brings visible markers to front smallest-to-largest');

      // forceBuses: true (used by onLangChange) re-runs syncGpsGapControls
      perfApp.renderGpsGaps(perfPayload, { fit: false, forceBuses: true });
      assert.equal(agencyWrites, 2, 'forceBuses: true re-syncs agency controls');
      assert.equal(linesWrites, 2, 'forceBuses: true re-syncs line controls');

      // Null and empty (!t.mapped) payloads clear gpsGapLayer and reset pool
      perfApp.renderGpsGaps(null);
      assert.equal(perfApp.gpsGapLayer.layers.length, 0, 'null payload clears gpsGapLayer');
      assert.equal(perfApp._gpsGapPool, null, 'null payload resets layer pool');
      perfApp.renderGpsGaps(perfPayload);
      assert.equal(perfApp.gpsGapMarkers.length, 10);
      perfApp.renderGpsGaps({ agency: 'mataro', days: 7, totals: { mapped: 0 }, cells: [], gaps: [] });
      assert.equal(perfApp.gpsGapLayer.layers.length, 0, 'empty (!t.mapped) payload clears gpsGapLayer');
      assert.equal(perfApp._gpsGapPool, null, 'empty (!t.mapped) payload resets layer pool');
      assert.ok(pSection, 'perf section registered');
    }

    ok('GPS Gaps (syncGpsGapScope, loadGpsGaps cache & 429, controls, min-loss filter, layer pooling, rAF slider, selection, showGpsGapPaths) verified');
  }

  // ── 3. Data Health loading & rendering: fetchDataHealth and renderDataHealth ──
  {
    const pendingHealth = [];
    const env = createObservatoriEnv({
      fetchImpl: (url, opts) => new Promise((resolve, reject) => {
        pendingHealth.push({ url: String(url), signal: opts?.signal || null, resolve, reject });
        opts?.signal?.addEventListener('abort', () => {
          const err = new Error('aborted');
          err.name = 'AbortError';
          reject(err);
        }, { once: true });
      })
    });
    const grid = env.register('data-health-grid');
    const ts = env.register('data-health-timestamp');
    const { app } = env;
    app.availableLines = [{ agencyId: 'mataro', code: 'L1', color: '#1976d2' }];

    // 3a. fetchDataHealth sets aria-busy=true, aborts prior request, and ignores stale response
    const p1 = app.fetchDataHealth();
    assert.equal(grid.getAttribute('aria-busy'), 'true', 'fetchDataHealth sets aria-busy=true');
    const p2 = app.fetchDataHealth();
    assert.equal(pendingHealth.length, 2);
    assert.equal(pendingHealth[0].signal.aborted, true, 'second fetchDataHealth aborts first via AbortController');
    assert.equal(pendingHealth[1].signal.aborted, false);

    await p1; // aborted first call settles cleanly
    assert.equal(grid.getAttribute('aria-busy'), 'true', 'aborted first call does not clear aria-busy while second is active');

    // Resolve second request with degraded + circuit-open + fleet gap reasons payload
    pendingHealth[1].resolve({
      json: async () => ({
        success: true,
        upstreamCanary: { ok: false, error: 'HTTP 503' },
        upstreamKnown: true,
        lastError: 'timeout',
        lastErrorAt: Date.UTC(2026, 9, 15, 9, 58, 0),
        circuitOpen: true,
        fleetAnomaly: { detected: true, message: 'Drop in GPS' },
        fleet: {
          totalLiveGps: 4,
          totalEstimated: 2,
          totalScheduledBuses: 10,
          complete: false,
          lines: [
            {
              lineCode: 'L1',
              liveGpsVehicles: 2,
              estimatedVehicles: 1,
              scheduledBuses: 6,
              notDrawn: { colocated: 2, no_position: 1, terminal_bus: 4 }
            },
            { lineCode: 'L2', available: false }
          ]
        },
        scheduleDrift: { drift: true, differencesCount: 3 },
        season: { seasonKnown: false, season: 'winter' },
        seasonOutlook: { warning: 'Summer window soon' },
        holidaysKnownForYear: false,
        holidayCoverage: { warning: 'Missing local holiday' },
        reportFreshness: [{ name: 'daily', fresh: false }]
      })
    });
    await p2;

    assert.equal(grid.getAttribute('aria-busy'), 'false', 'fetchDataHealth clears aria-busy after finish');
    assert.ok(ts.textContent.length > 0, 'renderDataHealth populates timestamp');
    assert.ok(grid.innerHTML.includes('dh-summary dh-bad'), 'circuitOpen + failed canary sets summary tone dh-bad');
    assert.ok(grid.innerHTML.includes('status-danger') && grid.innerHTML.includes('dades.dhConnCircuitBadge'), 'circuitOpen renders danger circuit badge');
    assert.ok(grid.innerHTML.includes('dades.dhCanaryFail'), 'failed canary renders danger badge');
    assert.ok(grid.innerHTML.includes('Drop in GPS'), 'fleetAnomaly message rendered');
    assert.ok(grid.innerHTML.includes('2+1/6'), 'fleet line chip renders live+est/scheduled');
    assert.ok(grid.innerHTML.includes('dades.dhReasonColocated ×2') && grid.innerHTML.includes('dades.dhReasonNoPos'), 'fleet gap reasons include ×n multiplier and localized labels');
    assert.ok(!grid.innerHTML.includes('terminal_bus'), 'terminal_bus is excluded from notDrawn gap reasons');
    assert.ok(grid.innerHTML.includes('dades.dhFleetLineNoData'), 'unavailable line renders no-data label');
    assert.ok(grid.innerHTML.includes('dades.dhDriftWarnBadge'), 'schedule drift warning rendered');
    assert.ok(grid.innerHTML.includes('dades.dhSeasonUnverifiedBadge'), 'unverified season warning rendered');
    assert.ok(grid.innerHTML.includes('dades.dhFreshWarnBadge'), 'stale report freshness warning rendered');

    // 3b. Null payload fallback renders all checks as status-neutral with dhSummaryNone
    app.renderDataHealth(null);
    assert.ok(grid.innerHTML.includes('dh-summary dh-none') && grid.innerHTML.includes('dades.dhSummaryNone'), 'null payload renders dhSummaryNone');
    assert.ok(!grid.innerHTML.includes('status-danger') && !grid.innerHTML.includes('status-success'), 'null payload uses only neutral badges');

    // 3c. Scope delegation: est -> renderMovHealth, rail -> renderRailHealth
    let movHealthCalled = 0;
    let railHealthCalled = 0;
    app.renderMovHealth = () => { movHealthCalled++; };
    app.renderRailHealth = () => { railHealthCalled++; };
    env.documentObj.body.dataset.dadesScope = 'est';
    app.renderDataHealth({ success: true });
    assert.equal(movHealthCalled, 1, 'est scope delegates renderDataHealth to renderMovHealth');

    env.documentObj.body.dataset.dadesScope = 'rail';
    app.railOpInScope = () => ({ id: 'rodalies' });
    app.renderDataHealth({ success: true });
    assert.equal(railHealthCalled, 1, 'rail scope delegates renderDataHealth to renderRailHealth');

    ok('Data Health (fetchDataHealth aria-busy/AbortController, circuit-open, fleet gap reasons, null fallback, scope delegation) verified');
  }

  // ── 4. Termometre scorecard: loadTermometre, renderTermometreScorecard, _renderTermometreNoData ──
  {
    const pendingTerm = [];
    const clipboardWrites = [];
    let rejectClipboard = false;

    const env = createObservatoriEnv({
      fetchImpl: (url, opts) => new Promise((resolve, reject) => {
        pendingTerm.push({ url: String(url), signal: opts?.signal || null, resolve, reject });
        opts?.signal?.addEventListener('abort', () => {
          const err = new Error('aborted');
          err.name = 'AbortError';
          reject(err);
        }, { once: true });
      }),
      clipboard: {
        writeText(text) {
          if (rejectClipboard) return Promise.reject(new Error('denied'));
          clipboardWrites.push(text);
          return Promise.resolve();
        }
      }
    });

    const termContainer = env.register('journalism-termometre-container');
    const contentContainer = env.register('journalism-content-container');
    const shareSpan = makeEl('span', { textContent: 'Share' });
    const shareBtn = env.register('btn-termometre-share', { querySelector: () => shareSpan });
    const downloadBtn = env.register('btn-termometre-download');
    const { app } = env;

    // 4a. Race guard: start 24h load, immediately start 48h load -> 24h aborted & ignored
    const t1 = app.loadTermometre(24);
    assert.equal(termContainer.getAttribute('aria-busy'), 'true');
    assert.equal(contentContainer.style.display, 'none', 'loadTermometre hides journalism content container');
    const t2 = app.loadTermometre(48);
    assert.equal(pendingTerm.length, 2);
    assert.equal(pendingTerm[0].signal.aborted, true, 'first Termometre fetch aborted by second');

    await t1;
    pendingTerm[1].resolve({
      ok: true,
      json: async () => ({
        success: true,
        termometre: {
          grade: 'A',
          timeframeHours: 48,
          totalTripsAnalyzed: 1240,
          punctualityPct: 91.5,
          networkAvgDelay: 1.2,
          championLine: { code: 'L1', onTimePct: 95.2, avgDelay: 0.5 },
          worstBottleneck: { stopName: 'Stop Central', lineCode: 'L3', avgDelay: 6.4 },
          peakHour: '08:00-09:00',
          peakHourDelay: 4.1
        }
      })
    });
    await t2;

    assert.equal(termContainer.getAttribute('aria-busy'), 'false', 'loadTermometre clears aria-busy');
    assert.ok(termContainer.innerHTML.includes('class="termometre-grade-letter" style="color:var(--accent-live);">A<'), 'Grade A uses var(--accent-live)');
    assert.ok(termContainer.innerHTML.includes('Stop Central') && termContainer.innerHTML.includes('L1'), 'populated scorecard renders champion and bottleneck');

    // Share button writes to clipboard and updates button span
    shareBtn.click();
    await flushMicrotasks(5);
    assert.equal(clipboardWrites.length, 1, 'share button writes text to clipboard');
    assert.ok(clipboardWrites[0].includes('grade=A') && clipboardWrites[0].includes('champ=L1'), 'share text includes scorecard metrics');
    assert.equal(shareSpan.textContent, '✓', 'share button shows checkmark feedback');

    // Share button falls back to prompt when clipboard rejects
    rejectClipboard = true;
    shareBtn.click();
    await flushMicrotasks(5);
    assert.equal(env.promptCalls.length, 1, 'share button falls back to prompt on clipboard error');

    // Download SVG button creates SVG Blob, triggers anchor download, and revokes URL
    downloadBtn.click();
    assert.equal(env.blobCalls.length, 1, 'download creates SVG Blob');
    assert.equal(env.blobCalls[0].opts.type, 'image/svg+xml');
    assert.ok(env.blobCalls[0].parts[0].includes('<svg') && env.blobCalls[0].parts[0].includes('#10b981'), 'SVG uses standalone hex grade color');
    const anchor = env.createdElements.find(c => c.tag === 'a')?.el;
    assert.ok(anchor && anchor.download === 'termometre-bus-mataro-48h.svg' && anchor.clicked === 1, 'download clicks <a download="termometre-bus-mataro-48h.svg">');
    assert.equal(env.revokedUrls.length, 1, 'download revokes object URL');

    // 4b. Cache hit within 45s skips fetch
    await app.loadTermometre(48);
    assert.equal(pendingTerm.length, 2, 'loadTermometre reuses 45-second cache');

    // 4c. Zero-trip / noData payload renders honest _renderTermometreNoData without share/download buttons
    app.renderTermometreScorecard({ grade: 'A', totalTripsAnalyzed: 0, timeframeHours: 24 });
    assert.ok(termContainer.innerHTML.includes('dades.termNoDataTitle'), 'zero-trip scorecard renders honest no-data notice');
    assert.ok(termContainer.innerHTML.includes('>—<'), 'no-data scorecard renders em-dash grade');
    assert.ok(!termContainer.innerHTML.includes('btn-termometre-share') && !termContainer.innerHTML.includes('btn-termometre-download'), 'no-data scorecard withholds share and download buttons');

    // 4d. Error response renders role="alert" with termGenError + working retry button
    let termRetryClick = null;
    termContainer.querySelector = sel => (sel === '[data-observatori-retry]'
      ? { addEventListener(type, fn) { if (type === 'click') termRetryClick = fn; } }
      : null);
    const tErr = app.loadTermometre(168, true);
    pendingTerm[2].resolve({ ok: true, json: async () => ({ success: false }) });
    await tErr;
    assert.ok(termContainer.innerHTML.includes('role="alert"'), 'failed Termometre response renders role="alert"');
    assert.ok(termContainer.innerHTML.includes('dades.termGenError'), 'failed Termometre response renders termGenError');
    assert.equal(typeof termRetryClick, 'function', 'failed Termometre renders retry button');

    // Timeout rejection maps to common.errTimeout without leaking raw err.message, and retry replays 168h
    const tTimeout = app.loadTermometre(168, true);
    const timeoutErr = new Error('timed out raw');
    timeoutErr.name = 'TimeoutError';
    pendingTerm[3].reject(timeoutErr);
    await tTimeout;
    assert.ok(termContainer.innerHTML.includes('common.errTimeout'), 'Termometre TimeoutError maps to common.errTimeout');
    assert.ok(!termContainer.innerHTML.includes('timed out raw'), 'Termometre never leaks raw err.message');

    termRetryClick();
    assert.equal(pendingTerm.length, 5, 'Termometre retry triggers fresh request');
    assert.equal(pendingTerm[4].url, '/api/analytics/termometre?hours=168', 'Termometre retry replays last hours parameter');
    pendingTerm[4].resolve({
      ok: true,
      json: async () => ({
        success: true,
        grade: 'A',
        onTimePct: 92,
        totalTripsAnalyzed: 120,
        timeframeHours: 168,
        champion: { lineCode: 'L1', avgDelayMins: 0.4 },
        worstStop: { stopName: 'Stop Central', lineCode: 'L1', avgDelayMins: 2.1 }
      })
    });
    await flushMicrotasks(6);
    assert.ok(!termContainer.innerHTML.includes('role="alert"'), 'Termometre retry recovers scorecard');
    termContainer.querySelector = () => null;

    ok('Termometre scorecard (populated grades, share/SVG download, honest no-data state, error recovery, cache & race guard) verified');
  }

  // ── 5. Monthly report & clipboard exports: loadMonthlyReport, renderMonthlyReport, copy* ──
  {
    const pendingMonthly = [];
    const clipboardWrites = [];
    let rejectClipboard = false;

    const env = createObservatoriEnv({
      fetchImpl: (url, opts) => new Promise((resolve, reject) => {
        pendingMonthly.push({ url: String(url), signal: opts?.signal || null, resolve, reject });
        opts?.signal?.addEventListener('abort', () => {
          const err = new Error('aborted');
          err.name = 'AbortError';
          reject(err);
        }, { once: true });
      }),
      clipboard: {
        writeText(text) {
          if (rejectClipboard) return Promise.reject(new Error('clipboard blocked'));
          clipboardWrites.push(text);
          return Promise.resolve();
        }
      }
    });

    const monthlyContainer = env.register('journalism-monthly-container');
    const monthInput = env.register('monthly-report-month-input');
    const printBtn = env.register('btn-print-monthly-report');
    const edgeCopyBtn = env.register('btn-copy-edge-cases', { textContent: 'Copy' });
    const anomCopyBtn = env.register('btn-copy-anomalies-report', { innerHTML: '<span>Copy Anom</span>' });
    const invCopyBtn = env.register('btn-copy-investigation-report', { innerHTML: '<span>Copy Inv</span>' });
    const { app } = env;

    // 5a. loadMonthlyReport race guard & rendering
    const m1 = app.loadMonthlyReport('2026-08');
    assert.equal(monthlyContainer.getAttribute('aria-busy'), 'true');
    const m2 = app.loadMonthlyReport('2026-09');
    assert.equal(pendingMonthly.length, 2);
    assert.equal(pendingMonthly[0].signal.aborted, true, 'first monthly fetch aborted by second');

    await m1;
    pendingMonthly[1].resolve({
      ok: true,
      json: async () => ({
        success: true,
        month: '2026-09',
        dataVersion: 'v3.0',
        generationTimestamp: Date.UTC(2026, 9, 1, 8, 0),
        summary: { totalVisits: 5200, basis: 'stop_visits', onTimePct: 86, earlyPct: 4, latePct: 8, severeLatePct: 2 },
        dataCoverage: { coveragePct: 98, activeFeedHours: 510, scheduledServiceHours: 520 },
        linesPunctuality: [{ lineCode: 'L1', visitCount: 1200, onTimePct: 90, earlyPct: 3, latePct: 6, severeLatePct: 1, avgDelayMins: 1.4, maxDelayMins: 12 }],
        hourlyPunctuality: [{ hourLabel: '08:00', visitCount: 400, onTimePct: 80, earlyPct: 2, latePct: 15, severeLatePct: 3, avgDelayMins: 2.8 }],
        worstStops: [],
        methodology: 'Consolidated stop visits methodology.'
      })
    });
    await m2;

    assert.equal(monthlyContainer.getAttribute('aria-busy'), 'false');
    assert.ok(monthlyContainer.innerHTML.includes('2026-09') && monthlyContainer.innerHTML.includes('dades.mWorstEmpty'), 'renderMonthlyReport renders month metadata and empty worst-stops message');
    assert.ok(monthlyContainer.innerHTML.includes('Consolidated stop visits methodology.'), 'renderMonthlyReport renders methodology');

    // Month picker change to valid YYYY-MM updates URL and triggers loadMonthlyReport
    monthInput.dispatchEvent({ type: 'change', target: { value: '2026-10' } });
    assert.equal(app._currentMonthlyMonth, '2026-10', 'month picker updates _currentMonthlyMonth');
    assert.ok(env.locationObj.search.includes('month=2026-10'), 'month picker syncs URL');
    assert.equal(pendingMonthly.length, 3, 'month picker triggers reload for 2026-10');
    assert.ok(pendingMonthly[2].url.includes('month=2026-10'));

    // Error state on monthly report failure
    pendingMonthly[2].resolve({ ok: true, json: async () => ({ success: false, error: 'No archive' }) });
    await flushMicrotasks(15);
    assert.ok(monthlyContainer.innerHTML.includes('dades.mLoadError[err=No archive]'), 'monthly API failure renders mLoadError');

    // Print button calls window.print()
    printBtn.click();
    assert.equal(env.getPrintCalls(), 1, 'print button invokes window.print()');

    // 5b. Clipboard exports: copyEdgeCases, copyAnomaliesReport, copyInvestigationReport
    app._currentIncidentHours = 48;
    app._currentIncidentLine = 'L1';
    app.lastIncidentData = {
      snapshotRetentionHours: 6,
      edgeCases: [
        {
          kind: 'relink',
          lineCode: 'L1',
          vehicleId: '2601',
          fromTs: Date.UTC(2026, 9, 15, 8, 0),
          toTs: Date.UTC(2026, 9, 15, 8, 12),
          fromStop: 'Stop Alpha',
          toStop: 'Stop Beta',
          delayBefore: 24,
          delayAfter: 0,
          detail: { samples: 6, stops: 3 },
          gpsPoints: 14,
          signal: 'lost',
          signalGapSec: 180
        }
      ],
      telemetryAnomalies: [
        {
          lineCode: 'L1',
          formattedDate: '15/10 08:10',
          stopName: 'Stop Alpha',
          delayMins: 35,
          anomalyType: 'trip_relink',
          diagnosticBadge: 'Relink',
          vehicleId: 'mataro_bus_2601',
          isRealTime: true
        },
        {
          lineCode: 'L2',
          formattedDate: '15/10 05:20',
          stopName: 'Depot',
          delayMins: 42,
          anomalyType: 'maintenance',
          vehicleId: 'Bus',
          isRealTime: false
        }
      ],
      investigationIncidents: [
        {
          lineCode: 'L1',
          formattedDate: '15/10 09:05',
          stopName: 'Stop Gamma',
          delayMins: 28,
          vehicleId: 'mataro_bus_2672',
          isRealTime: true
        }
      ]
    };

    app.copyEdgeCases();
    await flushMicrotasks(5);
    assert.equal(clipboardWrites.length, 1);
    const tsv = clipboardWrites[0];
    assert.ok(tsv.startsWith('dades.ecTsvHeaders\n'), 'copyEdgeCases includes TSV header row');
    assert.ok(tsv.includes('\tL1\t2601\t') && tsv.includes('Stop Alpha\tStop Beta\t24\t0\t'), 'copyEdgeCases formats tab-separated columns');
    assert.equal(edgeCopyBtn.textContent, 'dades.copied', 'copyEdgeCases updates button label');

    app.copyAnomaliesReport();
    await flushMicrotasks(5);
    assert.equal(clipboardWrites.length, 2);
    const anomText = clipboardWrites[1];
    assert.ok(anomText.includes('dades.repAnomHead') && anomText.includes('Bus #2601'), 'copyAnomaliesReport strips mataro_bus_ prefix');
    assert.ok(anomText.includes('dades.repAnomMaint') && !anomText.includes('Bus #Bus'), 'copyAnomaliesReport omits placeholder Bus tag and marks maintenance');
    assert.ok(anomCopyBtn.innerHTML.includes('dades.copiedClip'), 'copyAnomaliesReport updates button feedback');

    app.copyInvestigationReport();
    await flushMicrotasks(5);
    assert.equal(clipboardWrites.length, 3);
    const invText = clipboardWrites[2];
    assert.ok(invText.includes('dades.repInvHead') && invText.includes('Bus #2672') && invText.includes('Stop Gamma'), 'copyInvestigationReport formats investigation items');
    assert.ok(invCopyBtn.innerHTML.includes('dades.copiedClip'), 'copyInvestigationReport updates button feedback');

    // Clipboard write rejection falls back to prompt for all three copy methods
    rejectClipboard = true;
    app.copyEdgeCases();
    app.copyAnomaliesReport();
    app.copyInvestigationReport();
    await flushMicrotasks(10);
    assert.equal(env.promptCalls.length, 3, 'all three copy helpers fall back to prompt when clipboard.writeText rejects');
    assert.equal(env.promptCalls[0].msg, 'dades.copyTablePrompt');
    assert.equal(env.promptCalls[1].msg, 'dades.copyAnomPrompt');
    assert.equal(env.promptCalls[2].msg, 'dades.copyInvPrompt');

    ok('Monthly report (loadMonthlyReport, renderMonthlyReport, month picker, print) and clipboard exports (+ prompt fallback) verified');
  }

  // ═════════════════════════════════════════════════════════════════════════
  // 6. Inline Incident Drilldown Accessibility Lifecycle (WCAG 2.1.2/2.4.3/4.1.2)
  // ═════════════════════════════════════════════════════════════════════════
  {
    const env = createObservatoriEnv({});
    const { sandbox } = env;
    const document = sandbox.document;
    Object.assign(document, makeEventTarget());
    fl.runFilesInContext(['public/js/screens/observatori/obs-boot.js'], sandbox);

    const app = Object.create(sandbox.ObservatoriApp.prototype);
    app.t = (k) => k;
    app.esc = (s) => String(s ?? '');
    app.initObservatoriTableScrolls = () => {};

    const triggerBtn = makeEl('btn-inspect-row-1');
    const activeSubTab = makeEl('tab-incidents-top');
    activeSubTab.classList.add('incident-view-mode-tab');
    activeSubTab.classList.add('active');
    activeSubTab.setAttribute('aria-selected', 'true');

    const titleEl = makeEl('incident-drilldown-title');
    const closeBtn = makeEl('btn-close-incident-drilldown');
    const contentEl = makeEl('drilldown-content');
    const summaryEl = makeEl('drilldown-summary');
    const panelEl = makeEl('incident-drilldown-panel', { hidden: true });
    panelEl.classList.add('drilldown-panel');
    panelEl.classList.add('u-hidden');
    panelEl.contains = (node) => node === panelEl || node === titleEl || node === closeBtn;

    const containerEl = makeEl('journalism-incidents-container');
    containerEl.querySelector = (sel) => (sel.includes('incident-view-mode-tab') ? activeSubTab : null);

    const byId = new Map([
      ['incident-drilldown-panel', panelEl],
      ['incident-drilldown-title', titleEl],
      ['btn-close-incident-drilldown', closeBtn],
      ['drilldown-content', contentEl],
      ['drilldown-summary', summaryEl],
      ['journalism-incidents-container', containerEl],
      ['btn-inspect-row-1', triggerBtn],
      ['tab-incidents-top', activeSubTab]
    ]);
    document.getElementById = (id) => byId.get(id) || null;
    document.querySelector = (sel) => (sel.includes('incident-view-mode-tab') ? activeSubTab : null);

    let activeEl = triggerBtn;
    Object.defineProperty(document, 'activeElement', {
      configurable: true,
      get: () => activeEl,
      set: (v) => { activeEl = v; }
    });
    for (const el of [triggerBtn, activeSubTab, titleEl, closeBtn]) {
      const origFocus = el.focus.bind(el);
      el.focus = () => { origFocus(); activeEl = el; };
    }

    // Initial closed state via u-hidden + hidden
    assert.equal(app.isIncidentDrilldownOpen(panelEl), false, 'panel with u-hidden + hidden starts closed');

    // Mock TransitRequest so openIncidentDrilldown resolves cleanly
    let cancelCalls = 0;
    app._inspectReq = {
      cancel() { cancelCalls++; },
      async json() { return { found: true, episode: { distinctVehicles: ['2601'], run: { stops: [], trips: [], summary: {} } } }; }
    };

    // First open captures trigger focus and clears u-hidden + hidden
    await app.openIncidentDrilldown('L1', 'Pl. Tereses', 1700000000, '2601');
    assert.equal(app.isIncidentDrilldownOpen(panelEl), true, 'openIncidentDrilldown opens panel consistently');
    assert.equal(panelEl.hidden, false);
    assert.equal(panelEl.classList.contains('u-hidden'), false);
    assert.equal(panelEl.style.display, 'block');
    assert.equal(document.activeElement, titleEl, 'opening moves focus to drilldown title');

    // First close returns focus to original trigger and restores u-hidden + hidden + display:none
    app.closeIncidentDrilldown();
    assert.equal(app.isIncidentDrilldownOpen(panelEl), false, 'closeIncidentDrilldown closes panel consistently');
    assert.equal(panelEl.hidden, true);
    assert.equal(panelEl.classList.contains('u-hidden'), true);
    assert.equal(panelEl.style.display, 'none');
    assert.equal(document.activeElement, triggerBtn, 'first close restores focus to trigger');
    assert.ok(cancelCalls >= 1, 'close cancels in-flight inspect request');

    // Language switch re-render preserves focus inside drilldown, and close falls back to active sub-tab if trigger detached
    triggerBtn.focus();
    await app.openIncidentDrilldown('L1', 'Pl. Tereses', 1700000000, '2601');
    closeBtn.focus();
    app.lastIncidentData = { summary: {}, topIncidents: [] };
    app.renderDelayIncidentsView = () => {
      // Simulate full container innerHTML replacement detaching original trigger
      triggerBtn.isConnected = false;
    };
    app._rerenderIncidentsOnLangChange();
    assert.equal(document.activeElement, closeBtn, 'language switch re-render preserves focus on close button inside drilldown');

    app.closeIncidentDrilldown();
    assert.equal(document.activeElement, activeSubTab, 'closing after trigger detach falls back safely to active sub-tab');

    // Sub-tab switch cancels pending _inspectReq and bumps _inspectSeq
    const tabPanel = makeEl('incident-tab-panel');
    byId.set('incident-tab-panel', tabPanel);
    const seqBefore = app._inspectSeq || 0;
    const cancelBefore = cancelCalls;
    app.switchIncidentSubTab('investigation');
    assert.equal(cancelCalls, cancelBefore + 1, 'switchIncidentSubTab cancels _inspectReq');
    assert.ok(app._inspectSeq > seqBefore, 'switchIncidentSubTab bumps _inspectSeq');

    // Escape guard: ignored when closed or behind an open modal, closes when open and no modal active
    let modalOpen = true;
    sandbox.window.TransitUtils = {
      ...(sandbox.window.TransitUtils || {}),
      ModalFocusManager: { isOpen: () => modalOpen }
    };
    app.bindEvents();

    // Closed panel: Escape does nothing
    const closedBefore = cancelCalls;
    document.dispatchEvent({ type: 'keydown', key: 'Escape', defaultPrevented: false, preventDefault() {} });
    assert.equal(cancelCalls, closedBefore, 'Escape ignored when drilldown is closed');

    // Open panel behind modal: Escape ignored
    triggerBtn.isConnected = true;
    triggerBtn.focus();
    await app.openIncidentDrilldown('L1', 'Pl. Tereses', 1700000000, '2601');
    document.dispatchEvent({ type: 'keydown', key: 'Escape', defaultPrevented: false, preventDefault() {} });
    assert.equal(app.isIncidentDrilldownOpen(panelEl), true, 'Escape ignored when a modal is open');

    // Open panel with no modal: Escape closes panel
    modalOpen = false;
    document.dispatchEvent({ type: 'keydown', key: 'Escape', defaultPrevented: false, preventDefault() {} });
    assert.equal(app.isIncidentDrilldownOpen(panelEl), false, 'Escape closes open non-modal drilldown when no modal is open');

    ok('Incident drilldown visibility, trigger focus return, language re-render focus preservation, Escape guard, and request cancellation verified');
  }

  // ── 7. Scope switch bus-only tab preservation, inline notice, and return-to-bus restore ──
  {
    const env = createObservatoriEnv({
      fetchImpl: async () => ({ ok: true, json: async () => ({ success: true, report: { hours: 24, summary: {}, rankingMostDelayed: [], allStopDelays: [] }, operators: [] }) })
    });
    const scopeNotice = env.register('dades-scope-notice', { hidden: true });
    const { app, documentObj: document } = env;
    app.loadActiveTab = () => {};
    app.loadJournalismReport = () => {};
    app.loadTermometre = () => {};
    app.loadMonthlyReport = () => {};
    app.openDelayIncidentsView = () => {};
    app.renderJournalismReport = () => {};
    app.loadOperators = () => {};
    app.renderSignalLoss = () => {};
    app.updateUrl = () => {};

    for (const tab of ['termometre', 'incidents', 'monthly']) {
      document.body.dataset.dadesScope = 'bus';
      app.setView(tab);
      assert.equal(app.currentView, tab, `enters bus-only tab ${tab}`);
      assert.equal(scopeNotice.hidden, true, `notice hidden on bus scope for ${tab}`);

      // Switch to rail -> falls back to overview, saves tab, shows notice
      document.body.dataset.dadesScope = 'rail';
      app.onScopeChange('rail');
      assert.equal(app.currentView, 'overview', `${tab} falls back to overview on rail scope`);
      assert.equal(app._savedBusOnlyTab, tab, `saves ${tab} before switching to overview`);
      assert.equal(scopeNotice.hidden, false, `shows scope notice when leaving ${tab}`);
      assert.ok(scopeNotice.innerHTML.includes('common.scopeBusOnlyNotice'), 'notice uses localized scopeBusOnlyNotice');
      assert.ok(scopeNotice.innerHTML.includes('data-scope-return-bus'), 'notice includes quick return-to-bus button');
      assert.ok(scopeNotice.innerHTML.includes('data-scope-notice-dismiss'), 'notice includes dismiss button');

      // Return to bus without manually picking another tab -> restores saved tab and clears notice
      document.body.dataset.dadesScope = 'bus';
      app.onScopeChange('bus');
      assert.equal(app.currentView, tab, `returning to bus restores ${tab}`);
      assert.equal(app._savedBusOnlyTab, null, 'clears _savedBusOnlyTab after restore');
      assert.equal(scopeNotice.hidden, true, 'hides notice after returning to bus');
    }

    // Picking another view manually while in rail clears saved tab and notice so returning to bus stays on that view
    document.body.dataset.dadesScope = 'bus';
    app.setView('incidents');
    document.body.dataset.dadesScope = 'rail';
    app.onScopeChange('rail');
    assert.equal(app._savedBusOnlyTab, 'incidents');
    app.setView('rankings');
    assert.equal(app._savedBusOnlyTab, null, 'manual setView clears _savedBusOnlyTab');
    assert.equal(scopeNotice.hidden, true, 'manual setView dismisses scope notice');
    document.body.dataset.dadesScope = 'bus';
    app.onScopeChange('bus');
    assert.equal(app.currentView, 'rankings', 'returning to bus respects manually chosen view');

    ok('Scope switch saves/restores Mataró-only tabs (termometre, incidents, monthly), renders notice, and clears on manual view change');
  }

  console.log('🎉 ALL OBSERVATORI DRILLDOWN STATE TESTS PASSED!');
})().catch(err => {
  console.error('❌ Test failed:', err);
  process.exit(1);
});
